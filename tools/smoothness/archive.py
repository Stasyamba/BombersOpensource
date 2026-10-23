#!/usr/bin/env python3
"""Verify, summarize and export a local smoothness archive; never serves payloads over HTTP."""
import argparse
import collections
import gzip
import hashlib
import io
import json
import math
from pathlib import Path
import shutil

MAX_DECODED = 256 * 1024


def records(root):
    root = Path(root).resolve()
    for kind in ('aggregate', 'trace'):
        for path in sorted((root / kind).glob('*.json')):
            if not path.resolve().is_relative_to(root) or path.stat().st_size > 64 * 1024:
                raise ValueError(f'unsafe manifest: {path.name}')
            manifest = json.loads(path.read_text())
            payload_path = path.with_suffix('.payload')
            if not payload_path.resolve().is_relative_to(root):
                raise ValueError('payload escaped archive root')
            raw = payload_path.read_bytes()
            if len(raw) != manifest['bytes'] or hashlib.sha256(raw).hexdigest() != manifest['sha256']:
                raise ValueError(f'archive checksum/size mismatch: {path.name}')
            if manifest['encoding'] == 'gzip':
                with gzip.GzipFile(fileobj=io.BytesIO(raw)) as stream:
                    decoded = stream.read(MAX_DECODED + 1)
            elif manifest['encoding'] == 'identity':
                decoded = raw
            else:
                raise ValueError('unknown archive encoding')
            if len(decoded) > MAX_DECODED:
                raise ValueError('decoded archive limit exceeded')
            value = json.loads(decoded)
            key = manifest['key']
            if value.get('schema_id') == 'bombers.server-timing.v1':
                if kind != 'aggregate' or value.get('source') != 'server' or key['client_run_id'] != 'server-' + value['server_epoch_id']:
                    raise ValueError(f'server archive key mismatch: {path.name}')
            elif key['kind'] != kind or key['client_run_id'] != value['client_run_id'] or key['batch_seq'] != value['batch_seq']:
                raise ValueError(f'archive key mismatch: {path.name}')
            yield {'manifest': manifest, 'value': value, 'manifest_path': path, 'payload_path': payload_path}


def quantile_upper(histogram, quantile):
    if not histogram['count']:
        return None
    target = math.ceil(histogram['count'] * quantile)
    seen = 0
    for index, count in enumerate(histogram['bucket_counts']):
        seen += count
        if seen >= target:
            return histogram['bounds'][index] if index < len(histogram['bounds']) else None
    raise ValueError('inconsistent histogram count')


def summarize(items):
    cohorts = {}
    traces = []
    server_windows = []
    runs = collections.defaultdict(list)
    for item in items:
        value = item['value']
        if value.get('schema_id') == 'bombers.server-timing.v1':
            server_windows.append({'key': item['manifest']['key'], **value})
            continue
        if item['manifest']['key']['kind'] == 'trace':
            traces.append({'key': item['manifest']['key'], 'sha256': item['manifest']['sha256'], 'incident': value['incident'],
                           'start_ms': value['start_ms'], 'end_ms': value['end_ms'], 'events': len(value['events']),
                           'dropped_events': value['dropped_events'], 'replayable': value['replayable'], 'partial': value['partial']})
            continue
        runs[value['client_run_id']].append(value['batch_seq'])
        group = {'schema_id': value['schema_id'], 'policy_id': value['policy_id'], **value['labels']}
        key = json.dumps(group, sort_keys=True)
        cohort = cohorts.setdefault(key, {'labels': group, 'windows': 0, 'quality': collections.Counter(), 'reason_counts': collections.Counter(),
                                         'counters': collections.Counter(), 'histograms': {}})
        aggregate = value['aggregate']
        quality = aggregate['quality']
        if abs(quality['good_ms'] + quality['bad_ms'] + quality['unknown_ms'] - quality['eligible_ms']) > 1e-6:
            raise ValueError('quality exposure identity failed')
        cohort['windows'] += 1
        cohort['quality'].update({key: val for key, val in quality.items() if key != 'reason_counts'})
        cohort['reason_counts'].update(quality['reason_counts'])
        cohort['counters'].update(aggregate['counters'])
        for histogram in aggregate['histograms']:
            if sum(histogram['bucket_counts']) != histogram['count']:
                raise ValueError('histogram bucket/count identity failed')
            metric_key = f'{histogram["ownership"]}.{histogram["name"]}'
            if metric_key not in cohort['histograms']:
                cohort['histograms'][metric_key] = {**histogram, 'bucket_counts': list(histogram['bucket_counts'])}
            else:
                total = cohort['histograms'][metric_key]
                if total['bounds'] != histogram['bounds'] or total['unit'] != histogram['unit']:
                    raise ValueError('incompatible histograms within one policy')
                total['bucket_counts'] = [a + b for a, b in zip(total['bucket_counts'], histogram['bucket_counts'])]
                total['count'] += histogram['count']; total['sum'] += histogram['sum']; total['max'] = max(total['max'], histogram['max'])
    for cohort in cohorts.values():
        q = cohort['quality']
        known = q['good_ms'] + q['bad_ms']
        measured = known + q['unknown_ms']
        cohort['smoothness_ratio'] = q['good_ms'] / known if known else None
        cohort['classification_coverage'] = known / measured if measured else None
        cohort['conservative_good_ratio'] = q['good_ms'] / measured if measured else None
        for histogram in cohort['histograms'].values():
            histogram['percentile_upper_bounds'] = {f'p{p}': quantile_upper(histogram, p / 100) for p in (50, 95, 99)}
    gaps = {run: sum(max(0, b-a-1) for a, b in zip(sorted(set(seq)), sorted(set(seq))[1:])) for run, seq in runs.items()}
    return {'schema_version': 1, 'cohorts': list(cohorts.values()), 'traces': traces, 'server_windows': server_windows,
            'received_runs': len(runs), 'sequence_gaps_between_received_windows': gaps,
            'limitations': ['Percentiles are histogram upper bounds; overflow is null.',
                            'Missing first/last windows and dead browser tails cannot be inferred from archive alone.',
                            'Reported ratios concern received classified exposure; they are not a production SLO verdict.',
                            'Replayable marks a checkpoint and unbroken recorded event stream, not a completed replay verification.']}


def export(root, output, run_id=None, trace_seq=None):
    items = list(records(root))
    all_items = items
    if run_id:
        items = [item for item in items if item['manifest']['key']['client_run_id'] == run_id]
    if trace_seq is not None:
        focus = [item for item in items if item['manifest']['key']['kind'] == 'trace' and item['manifest']['key']['batch_seq'] == trace_seq]
        if len(focus) != 1:
            raise ValueError('choose one run_id and one existing trace_seq')
        trace = focus[0]['value']
        items = focus + [item for item in items if item['manifest']['key']['kind'] == 'aggregate'
                         and item['value']['observed_end_ms'] >= trace['start_ms'] - 10_000
                         and item['value']['observed_start_ms'] <= trace['end_ms'] + 10_000]
    if not items:
        raise ValueError('no saved telemetry matched the selection')
    epochs = {item['value'].get('server_epoch_id') for item in items}
    for item in all_items:
        if item['value'].get('schema_id') == 'bombers.server-timing.v1' and item['value'].get('server_epoch_id') in epochs and item not in items:
            items.append(item)
    output = Path(output)
    output.mkdir(parents=True, exist_ok=False)
    files = []
    for item in items:
        directory = output / item['manifest']['key']['kind']; directory.mkdir(exist_ok=True)
        for field in ('manifest_path', 'payload_path'):
            source = item[field]; target = directory / source.name
            shutil.copyfile(source, target)
            files.append({'path': str(target.relative_to(output)), 'sha256': hashlib.sha256(target.read_bytes()).hexdigest()})
    summary = summarize(items)
    (output / 'summary.json').write_text(json.dumps(summary, indent=2) + '\n')
    (output / 'manifest.json').write_text(json.dumps({'schema_version': 1, 'files': files,
        'analysis': 'Verify source checksums, inspect summary.json and trace completeness, then replay the recorded checkpoint/events.'}, indent=2) + '\n')
    return summary


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--archive', required=True, type=Path)
    parser.add_argument('--output', type=Path)
    parser.add_argument('--run-id')
    parser.add_argument('--trace-seq', type=int)
    args = parser.parse_args()
    result = export(args.archive, args.output, args.run_id, args.trace_seq) if args.output else summarize(list(records(args.archive)))
    print(json.dumps(result if not args.output else {'output': str(args.output), 'cohorts': len(result['cohorts']), 'traces': len(result['traces'])}, indent=2))


if __name__ == '__main__':
    main()
