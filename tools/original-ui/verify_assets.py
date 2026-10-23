#!/usr/bin/env python3
"""Verify exact UI assets against the pinned original checkout, without modifying it."""
import hashlib
import json
from pathlib import Path
import subprocess

root = Path(__file__).resolve().parents[2]
original = root.parent / 'reference/Bombers-Client-New'
manifest = json.loads((root/'web/public/original/manifest.json').read_text())
revision = subprocess.check_output(['git', '-C', str(original), 'rev-parse', 'HEAD'], text=True).strip()
if revision != manifest['source_revision']:
    raise SystemExit('Reference revision differs from the asset manifest')
for asset in manifest['assets']:
    for path in (original/asset['source_path'], root/'web/public'/asset['path'].lstrip('/')):
        if hashlib.sha256(path.read_bytes()).hexdigest() != asset['sha256']:
            raise SystemExit(f'Asset checksum mismatch: {path.name}')
for source in manifest['source_ui']:
    if hashlib.sha256((original/source['path']).read_bytes()).hexdigest() != source['sha256']:
        raise SystemExit(f'Source layout checksum mismatch: {source["path"]}')
print(json.dumps({'status': 'PASS', 'assets': len(manifest['assets']), 'source_revision': revision, 'transformation': 'none'}))
