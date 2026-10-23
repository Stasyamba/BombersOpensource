#!/usr/bin/env python3
"""Inspect saved browser timelines without attributing renderer deltas to bugs."""
import argparse
from collections import Counter
import gzip
import json
import math
from pathlib import Path


def read_json(path):
    if path.exists():
        return json.loads(path.read_text())
    with gzip.open(path.with_suffix(path.suffix+'.gz'), 'rt') as stream:
        return json.load(stream)


def distribution(values):
    values = sorted(values)
    def rank(q):
        return values[min(len(values)-1, math.ceil(len(values)*q)-1)] if values else None
    return {'count': len(values), 'min': values[0] if values else None,
            'p50': rank(.5), 'p95': rank(.95), 'p99': rank(.99),
            'max': values[-1] if values else None}


def inspect_page(page):
    trace = page.get('motion_trace', {})
    events = trace.get('events', [])
    start, end = trace.get('observation_start_ms'), trace.get('observation_end_ms')
    issues = []
    if start is None or end is None or end <= start:
        issues.append('missing_observation_window')
    if not events:
        issues.append('missing_trace')
    if trace.get('dropped_events'):
        issues.append('trace_limit_exceeded')
    if any(b['at_ms'] < a['at_ms'] for a, b in zip(events, events[1:])):
        issues.append('nonmonotonic_observation_clock')
    if issues:
        return {'nickname': page.get('nickname'), 'trace_valid': False, 'issues': issues,
                'events': len(events), 'dropped': trace.get('dropped_events')}
    observed = [event for event in events if start <= event['at_ms'] <= end]
    snapshots = [event for event in observed if event['kind'] == 'snapshot']
    renders = [event for event in observed if event['kind'] == 'render']
    pairs = [(a, b) for a, b in zip(snapshots, snapshots[1:])
             if a['frame']['match_id'] == b['frame']['match_id']]
    if len(snapshots) != page.get('snapshots'):
        issues.append('snapshot_counter_mismatch')
    if any(b['frame']['sequence'] <= a['frame']['sequence'] or b['frame']['at_us'] < a['frame']['at_us'] for a, b in pairs):
        issues.append('nonmonotonic_snapshot_stream')
    move_inputs = [event for event in observed if event['kind'] == 'input' and event['type'] == 'move']
    if len(move_inputs) != page.get('movement_sent'):
        issues.append('input_counter_mismatch')
    largest_steps = []
    steps = {'own': [], 'opponent': []}
    for before, after in zip(renders, renders[1:]):
        if before['match_id'] != after['match_id']:
            continue
        earlier = {player['name']: player for player in before['players']}
        for player in after['players']:
            prior = earlier.get(player['name'])
            if prior is None:
                continue
            distance = abs(player['x'] - prior['x']) + abs(player['y'] - prior['y'])
            role = 'own' if player['name'] == page['nickname'] else 'opponent'
            steps[role].append(distance)
            if distance:
                largest_steps.append({'role': role, 'name': player['name'], 'delta_l1_cells': distance,
                                      'from_ms': before['at_ms'], 'to_ms': after['at_ms'],
                                      'elapsed_ms': after['at_ms'] - before['at_ms'],
                                      'from': {'x': prior['x'], 'y': prior['y']},
                                      'to': {'x': player['x'], 'y': player['y']},
                                      'server_sequence_before': before['snapshot_sequence'],
                                      'server_sequence_after': after['snapshot_sequence']})
    largest_steps.sort(key=lambda value: value['delta_l1_cells'], reverse=True)
    world = None
    if len(snapshots) > 1 and snapshots[-1]['at_ms'] > snapshots[0]['at_ms']:
        first, last = snapshots[0], snapshots[-1]
        if first['frame']['match_id'] == last['frame']['match_id']:
            world = (last['frame']['at_us'] - first['frame']['at_us']) / ((last['at_ms'] - first['at_ms'])*1000)
    return {'nickname': page['nickname'], 'trace_valid': not issues, 'issues': issues,
            'events': len(events), 'observation_events': len(observed),
            'event_counts': dict(Counter(event['kind'] for event in observed)),
            'dropped': trace['dropped_events'], 'observed_ms': end-start,
            'simulated_over_received_wall_ratio': world,
            'snapshot_gap_ms': distribution([b['at_ms']-a['at_ms'] for a,b in pairs]),
            'snapshot_simulated_delta_ms': distribution([(b['frame']['at_us']-a['frame']['at_us'])/1000 for a,b in pairs]),
            'snapshot_sequence_gaps': sum(max(0,b['frame']['sequence']-a['frame']['sequence']-1) for a,b in pairs),
            'render_observation_ms': distribution([b['at_ms']-a['at_ms'] for a,b in zip(renders,renders[1:])]),
            'render_step_l1_cells': {role:distribution(values) for role,values in steps.items()},
            'largest_rendered_steps': largest_steps[:10]}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('runs', nargs='+', type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    runs = []
    for path in args.runs:
        browser = read_json(path/'browser.json')
        run = read_json(path/'run.json')
        pages = [inspect_page(page) for page in browser.get('pages', [])]
        runs.append({'run':path.name, 'runtime_source':run.get('source_label'),
                     'players':run.get('players'), 'match_size':run.get('match_size'),
                     'protocol_placement':run.get('protocol_placement'),
                     'all_traces_valid': bool(pages) and all(page['trace_valid'] for page in pages),
                     'pages':pages})
    result = {'schema_version':1, 'runs':runs, 'limitations':[
        'DOM displacement between callbacks is an observed step, not prediction error or a declared visual defect.',
        'Renderer sampling and authoritative snapshots use different time references; no direct position-error metric is computed.',
        'World ratio uses reception on the browser and is not a measurement of server CPU capacity.',
        'The original traces retain setup, inputs, snapshots and DOM timing for subsequent smoothness analysis.']}
    args.output.write_text(json.dumps(result, indent=2)+'\n')
    print(json.dumps({'runs':len(runs), 'all_traces_valid':all(run['all_traces_valid'] for run in runs)}))


if __name__ == '__main__':
    main()
