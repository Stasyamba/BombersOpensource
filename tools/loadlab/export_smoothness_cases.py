#!/usr/bin/env python3
"""Select reproducible browser trace ranges; does not diagnose prediction errors."""
import argparse
import hashlib
import json
from pathlib import Path

from trace_summary import read_json


def trace_case(base, case_id, run_name, purpose, focus='start', page_index=0):
    path = base/run_name
    browser = read_json(path/'browser.json')
    run = read_json(path/'run.json')
    pages = browser['pages']
    gap = None
    if focus == 'largest_snapshot_gap':
        gaps = []
        for index, page in enumerate(pages):
            trace = page['motion_trace']
            events = [event for event in trace['events'] if event['kind'] == 'snapshot'
                      and trace['observation_start_ms'] <= event['at_ms'] <= trace['observation_end_ms']]
            gaps.extend((b['at_ms']-a['at_ms'], index, a, b) for a,b in zip(events, events[1:])
                        if a['frame']['match_id'] == b['frame']['match_id'])
        if not gaps:
            raise ValueError('No snapshot pairs in '+run_name)
        _, page_index, before, after = max(gaps, key=lambda value:value[0])
        gap = {'arrival_gap_ms': after['at_ms']-before['at_ms'],
               'world_delta_ms': (after['frame']['at_us']-before['frame']['at_us'])/1000,
               'sequence_before': before['frame']['sequence'], 'sequence_after': after['frame']['sequence'],
               'before_ms': before['at_ms'], 'after_ms': after['at_ms']}
    page = pages[page_index]
    trace = page['motion_trace']
    if trace['dropped_events']:
        raise ValueError('Trace is truncated: '+run_name)
    start, end = trace['observation_start_ms'], trace['observation_end_ms']
    if gap:
        focus_start = max(start, gap['before_ms']-500)
        focus_end = min(end, gap['after_ms']+1500)
    else:
        focus_start, focus_end = start, min(end, start+8000)
    events = trace['events']
    first = next(i for i,event in enumerate(events) if event['at_ms'] >= focus_start)
    stop = next((i for i,event in enumerate(events) if event['at_ms'] > focus_end), len(events))
    initial = next(i for i,event in enumerate(events) if event['kind']=='snapshot')
    protocol = read_json(path/'protocol.json') if run['protocol_players'] else {}
    summary = next(item for item in read_json(base/'summary.json')['runs'] if item['run'] == run_name)
    browser_start = 0
    for captured in pages:
        timeline = captured['motion_trace']
        first_snapshot = next((event for event in timeline['events'] if event['kind'] == 'snapshot'
                               and event['at_ms'] >= timeline['observation_start_ms']), None)
        if first_snapshot:
            browser_start += any(player['name'] == captured['nickname'] and player['alive']
                                 for player in first_snapshot['frame']['players'])
    browser_end = sum(captured.get('own_alive') is True and captured.get('connection') == 'connected'
                      for captured in pages)
    active = protocol.get('active', {})
    return {'case_id':case_id, 'purpose':purpose, 'run':run_name,
            'runtime_source':run['source_label'], 'harness_source':run['harness_source'],
            'requested_players':run['players'], 'protocol_players':run['protocol_players'],
            'browser_players':run['browser_players'], 'measurement_valid':summary['measurement_valid'],
            'observed_connected_alive_players_start':active.get('alive_players_at_start', 0)+browser_start,
            'observed_connected_alive_players_end':active.get('alive_players_at_end', 0)+browser_end,
            'observed_count_note':'Go uses generator freshness/connection checks; browser uses its observed living hero and connected state. Quality is reported separately.',
            'match_size':run['match_size'], 'protocol_placement':run['protocol_placement'],
            'run_exit_codes':run['exit_codes'], 'protocol_quality':protocol.get('data_quality'),
            'protocol_active':protocol.get('active'), 'browser_quality':browser['quality'],
            'trace_file':run_name+'/browser.json.gz', 'page_index':page_index,
            'nickname':page['nickname'], 'trace_schema_version':trace['schema_version'],
            'clock':trace['clock'], 'position_unit':trace['position_unit'],
            'initialization_event_range_exclusive_end':[initial,first],
            'focus_event_range_exclusive_end':[first,stop],
            'focus_window_ms':[focus_start,focus_end], 'observation_window_ms':[start,end],
            'trigger':gap, 'trace_dropped_events':0,
            'dom_input_coverage':{'resolved':page['dom_resolved_inputs'],'pressed':page['pressed_inputs'],
                                  'latency_conditional_on_resolution_before_keyup':True},
            'replay_rule':'Initialize from the full prefix before the focus. Preserve event order, server time, sequence and input cursor. Do not directly subtract DOM and latest server positions.'}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('archive',type=Path)
    args=parser.parse_args()
    cases=[
        trace_case(args.archive,'baseline','2-browser-trace-20260917-01','Client reference without a mass Go generator.'),
        trace_case(args.archive,'steady-duel','250-duels-trace-20260917-02','Normal duel condition; first250 run is an independent same-level reference.'),
        trace_case(args.archive,'transient-snapshot-gap','500-duels-trace-20260917-01','Recorded end-to-end degradation on shared Mac/VM; not a stable500-player threshold.','largest_snapshot_gap'),
        trace_case(args.archive,'same-load-control','500-duels-trace-20260917-02','Same configured load as transient case, but successful; retain to prevent capacity/causality overclaims.'),
        trace_case(args.archive,'four-player-view','500-quartets-trace-20260917-01','Three visible opponents and slower profile HTTP with fast combat ACK; topology differs from duel.'),
    ]
    manifest=json.loads((args.archive/'archive-manifest.json').read_text())
    hashes={row['run']:row['browser_gzip_sha256'] for row in manifest['runs']}
    for case in cases:
        data=(args.archive/case['trace_file']).read_bytes()
        if hashlib.sha256(data).hexdigest()!=hashes[case['run']]:
            raise ValueError('Archive hash mismatch: '+case['run'])
        case['trace_gzip_sha256']=hashes[case['run']]
    result={'schema_version':1,'purpose':'Inputs to the next smoothness task, not acceptance/capacity targets.',
            'capacity_target':None,'steady_reference_runs':['250-duels-trace-20260917-01','250-duels-trace-20260917-02'],
            'transient_reproducibility':'Same concurrency did not reproduce degradation immediately; use the preserved delivery trace as the reproducible input.',
            'cases':cases,'next_measurements':[
                'Capture actual model comparison time+cursor and its unknown/rejection classification at reconciliation.',
                'Capture render time, pre/post rebase and opponent underflow/extrapolation/hold at the runtime boundary.',
                'Replay the long gap and recovery with held/released input, keeping displayed error separate from model error.',
                'Compare browser frame opportunities, applied DOM progression and authoritative ACK; do not use rAF p99 alone.',
                'Report resolved/pressed input coverage and all trace/metric drops alongside latency percentiles.']}
    (args.archive/'smoothness-inputs.json').write_text(json.dumps(result,indent=2)+'\n')
    print(json.dumps({'cases':len(cases),'transient_trigger':cases[2]['trigger']}))


if __name__=='__main__':
    main()
