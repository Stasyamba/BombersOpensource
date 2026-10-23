#!/usr/bin/env python3
"""Derive small, pseudonymized replay inputs from the preserved load archives."""
from pathlib import Path
import gzip
import hashlib
import json

ROOT = Path(__file__).resolve().parents[2]
SOURCE = ROOT / 'docs/implementation-reports/lean-pvp/load-for-smoothness-2026-09-17'
TARGET = ROOT / 'tests/fixtures/smoothness/load-cases.json.gz'


def extract():
    cases = []
    for case in json.loads((SOURCE / 'smoothness-inputs.json').read_text())['cases']:
        archive = (SOURCE / case['trace_file']).read_bytes()
        assert hashlib.sha256(archive).hexdigest() == case['trace_gzip_sha256']
        page = json.loads(gzip.decompress(archive))['pages'][case['page_index']]
        aliases = {page['nickname']: 'p0'}
        grids, events = [], []
        for event in page['motion_trace']['events'][:case['focus_event_range_exclusive_end'][1]]:
            if event['kind'] == 'snapshot':
                frame = event['frame']
                grid = [[tile['x'], tile['y'], tile['kind']] for tile in frame['tiles']]
                if grid not in grids:
                    grids.append(grid)
                players = []
                for player in frame['players']:
                    name = aliases.setdefault(player['name'], f'p{len(aliases)}')
                    players.append([name, player['x'], player['y'], player['speed'], player['cursor'], player['held'], player['alive'], player['carry']])
                events.append({'kind': 'snapshot', 'at_ms': event['at_ms'], 'sequence': frame['sequence'], 'at_us': frame['at_us'],
                               'grid': grids.index(grid), 'players': players, 'bombs': [[b['x'], b['y']] for b in frame['bombs']]})
            elif event['kind'] == 'input' and event.get('type') == 'move':
                events.append({'kind': 'input', 'at_ms': event['at_ms'], 'direction': event['direction'], 'pressed': event['pressed'], 'cursor': event['cursor']})
            elif event['kind'] == 'render':
                events.append({'kind': 'render', 'at_ms': event['at_ms']})
        cases.append({'case_id': case['case_id'], 'source_archive': case['trace_file'], 'source_sha256': case['trace_gzip_sha256'],
                      'focus_window_ms': case['focus_window_ms'], 'grids': grids, 'events': events})
    payload = json.dumps({'schema_version': 1, 'meaning': 'External input replay, not physical FPS or reconstruction of unrecorded old internals.', 'cases': cases}, separators=(',', ':')).encode()
    TARGET.write_bytes(gzip.compress(payload, mtime=0))
    print(f'{len(cases)} cases, {sum(len(case["events"]) for case in cases)} events, {len(payload)} bytes -> {TARGET.stat().st_size} bytes')


if __name__ == '__main__':
    extract()
