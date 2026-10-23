#!/usr/bin/env python3
"""Summarize saved load runs without contacting or modifying a deployment."""
import argparse
import gzip
import json
from pathlib import Path


def read(path):
    if path.exists():
        return json.loads(path.read_text())
    compressed = path.with_suffix(path.suffix+'.gz')
    if compressed.exists():
        with gzip.open(compressed, 'rt') as stream:
            return json.load(stream)
    return {}


def summary(path):
    run = read(path/'run.json')
    protocol = read(path/'protocol.json')
    browser = read(path/'browser.json')
    rows = [json.loads(line) for line in (path/'resources.jsonl').read_text().splitlines()]
    observed = [row for row in rows if row['phase'] == 'observation' and not row.get('error')]
    quality = browser.get('quality', {})
    browser_ok = all(quality.get(key) is True for key in (
        'all_connected_alive', 'all_received_snapshots', 'all_moved',
        'all_visible', 'samples_complete')) and not any((
            quality.get('unexpected_ws_closes'), quality.get('http_errors'), browser.get('errors')))
    okay = bool(run.get('exit_codes')) and not any(run['exit_codes'].values()) and not run.get('runner_error') and not run.get('resource_errors')
    if run.get('protocol_players'):
        okay = okay and protocol.get('data_quality', {}).get('acceptable') is True and protocol.get('protocol', {}).get('working_requested') is True
    if run.get('browser_players'):
        okay = okay and browser_ok
    resources = {}
    for service in ('app', 'db'):
        records = [container for row in observed for container in row.get('docker', []) if container['Name'].endswith('-'+service+'-1')]
        cpu = [float(record['CPUPerc'].rstrip('%')) for record in records]
        resources[service] = {
            'samples': len(records), 'cpu_percent_peak': max(cpu, default=None),
            'cpu_percent_mean': sum(cpu)/len(cpu) if cpu else None,
            'memory_samples': sorted({record['MemUsage'].split(' / ')[0] for record in records}),
        }
    for client in ('protocol', 'browser'):
        records = [row['clients'][client] for row in observed if client in row.get('clients', {})]
        resources[client] = {
            'samples': len(records),
            'cpu_percent_peak': max((record['cpu_percent_sum'] for record in records), default=None),
            'rss_kib_peak': max((record['rss_kib_sum'] for record in records), default=None),
        }
    if run.get('protocol_container'):
        records = [container for row in observed for container in row.get('docker', []) if container['Name'] == run['protocol_container']]
        cpu = [float(record['CPUPerc'].rstrip('%')) for record in records]
        resources['protocol_docker'] = {
            'samples': len(records), 'cpu_percent_peak': max(cpu, default=None),
            'cpu_percent_mean': sum(cpu)/len(cpu) if cpu else None,
            'memory_samples': sorted({record['MemUsage'].split(' / ')[0] for record in records}),
            'network_counters_shared_with_app': True,
        }
    return {
        'run': path.name, 'players': run.get('players'), 'match_size': run.get('match_size'),
        'protocol_players': run.get('protocol_players'), 'browser_players': run.get('browser_players'),
        'measurement_valid': bool(okay), 'runner_error': run.get('runner_error'),
        'profiling_enabled': run.get('profiling_enabled', False),
        'protocol_placement': run.get('protocol_placement', 'mac-host'),
        'profile_errors': run.get('profile_errors', []),
        'runtime_source': run.get('source_label'), 'server_sha256': run.get('server_sha256'),
        'requested_seconds': run.get('requested_seconds'), 'timing': protocol.get('timing'),
        'protocol_active': protocol.get('active'), 'protocol_quality': protocol.get('data_quality'),
        'protocol_errors': protocol.get('protocol'), 'world_progress': protocol.get('world_progress'),
        'http': protocol.get('http', {}).get('observation'),
        'websocket': protocol.get('websocket', {}).get('observation'),
        'commands': protocol.get('commands', {}).get('observation'),
        'browser_quality': quality, 'browser_metrics': browser.get('metrics'),
        'browser_input_coverage': {
            'pressed_inputs': sum(page.get('pressed_inputs', 0) for page in browser.get('pages', [])),
            'dom_resolved_inputs': sum(page.get('dom_resolved_inputs', 0) for page in browser.get('pages', [])),
            'movement_sent': sum(page.get('movement_sent', 0) for page in browser.get('pages', [])),
            'movement_confirmed': sum(page.get('movement_confirmed', 0) for page in browser.get('pages', [])),
            'pending_inputs': sum(page.get('pending_inputs', 0) for page in browser.get('pages', [])),
            'dom_latency_is_conditional_on_resolution_before_keyup': True,
        },
        'motion_trace_enabled': run.get('motion_trace_enabled', False),
        'browser_error': browser.get('setup_or_execution_error'),
        'durable_before': run.get('durable_before'), 'durable_after': run.get('durable_after'),
        'resources': resources,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('runs', type=Path, nargs='+')
    parser.add_argument('--output', type=Path)
    args = parser.parse_args()
    result = {'schema_version': 1, 'runs': [summary(path) for path in args.runs],
              'limitations': ['Measurement validity is a data-quality check, not SLA acceptance.',
                              'Resource means are arithmetic means of irregular samples.',
                              'Protocol percentiles may use the reported bounded reservoir.',
                              'Browser metrics preserve their own sample counts and units.']}
    body = json.dumps(result, indent=2)+'\n'
    if args.output:
        args.output.write_text(body)
    else:
        print(body, end='')


if __name__ == '__main__':
    main()
