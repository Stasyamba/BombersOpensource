#!/usr/bin/env python3
"""Build the GitHub Actions matrix from the full acceptance inventory."""
import json

from run import BROWSER_SHARDS, ROOT, required_playable_suites, validate_browser_shards


def quality_matrix(suites, manifest):
    validate_browser_shards(required_playable_suites(suites, manifest))
    jobs = [
        ('go', 'Go and PostgreSQL', 35, True),
        ('web', 'Web unit and typecheck', 15, False),
        ('smoothness', 'smoothness and replay', 30, False),
    ]
    jobs.extend((scope, 'Web build and Chrome gameplay · ' + scope.removeprefix('browser-'), 22, True)
                for scope in BROWSER_SHARDS)
    return {'include': [dict(scope=scope, label=label, timeout=timeout, database=database)
                        for scope, label, timeout, database in jobs]}


if __name__ == '__main__':
    suites = json.loads((ROOT / 'web/tests/playable/suites.json').read_text())
    manifest = json.loads((ROOT / 'tools/servercheck/manifest.json').read_text())
    print(json.dumps(quality_matrix(suites, manifest), ensure_ascii=False))
