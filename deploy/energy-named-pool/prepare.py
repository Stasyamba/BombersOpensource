#!/usr/bin/env python3
"""Prepare this release's explicit install/rollback commands; never runs Docker."""
import argparse
import hashlib
import json
from pathlib import Path
import re
import shlex
import subprocess

ROOT = Path(__file__).resolve().parents[2]
OLD_REVISION = '195b86c468dac879a8eb985c7e8e9b8f202d888b'
OLD_APP = 'sha256:3f81f8eab3113134d7e5febc663ec33a48be57849beea71b741df40a94fcd0ae'
OLD_BOTS = 'sha256:268c12e83b4b409cbceb1fa2678d1214b701308150c9e7b0f4f2f06bf5884f95'
MANIFEST = 'fc4b28e69f1161db5d53707b0f792c3a40de09c9cd1c2cc66fd419ba48870b34'


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--candidate-app-image', required=True)
    p.add_argument('--candidate-bots-image', required=True)
    p.add_argument('--env-file', type=Path, required=True)
    p.add_argument('--project', required=True)
    p.add_argument('--output', type=Path, required=True)
    args = p.parse_args()
    for value in (args.candidate_app_image, args.candidate_bots_image):
        if not re.fullmatch(r'sha256:[a-f0-9]{64}', value):
            p.error('images must be immutable local SHA256 image IDs')
    if not re.fullmatch(r'[a-z0-9][a-z0-9_-]*', args.project):
        p.error('invalid compose project name')
    environment = args.env_file.resolve(strict=True)
    revision = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=ROOT, text=True).strip()
    if subprocess.check_output(['git', 'status', '--porcelain'], cwd=ROOT, text=True).strip():
        p.error('commit the candidate before preparing an installation')
    manifest = ROOT/'server/internal/botpool/names.json'
    if hashlib.sha256(manifest.read_bytes()).hexdigest() != MANIFEST:
        p.error('accepted names manifest changed')
    output = args.output.resolve()
    output.mkdir(mode=0o700, parents=True, exist_ok=False)

    def write(name, text, executable=False):
        target = output/name
        target.write_text(text)
        target.chmod(0o700 if executable else 0o600)

    def override(app, bots, count):
        return f'''services:
  app:
    image: {app}
    build: !reset null
    pull_policy: never
    environment:
      BOMBERS_BOT_POOL_SIZE: "{count}"
  bots:
    image: {bots}
    build: !reset null
    pull_policy: never
'''
    write('candidate.yml', override(args.candidate_app_image, args.candidate_bots_image, 306))
    write('rollback-195b.yml', override(OLD_APP, OLD_BOTS, 24))
    prefix = ['docker', 'compose', '-p', args.project, '--env-file', str(environment),
              '-f', str(ROOT/'deploy/compose.yml')]
    candidate = shlex.join(prefix + ['-f', str(output/'candidate.yml')])
    rollback = shlex.join(prefix + ['-f', str(output/'rollback-195b.yml')])
    helper = candidate + ' run --rm --no-deps --pull never --entrypoint /usr/local/bin/offline-activate app'
    preflight = '#!/bin/sh\nset -eu\n'
    for image in dict.fromkeys((args.candidate_app_image, args.candidate_bots_image, OLD_APP, OLD_BOTS)):
        pin = shlex.quote(image)
        preflight += ('actual=$(docker image inspect ' + pin + ' --format ' + shlex.quote('{{.Id}}') + ') || { echo "Required exact local image is missing; no build/pull allowed" >&2; exit 1; }\n'
                      + '[ "$actual" = ' + pin + ' ] || { echo "Local image identity mismatch" >&2; exit 1; }\n')
    write('preflight.sh', preflight, True)
    header = '#!/bin/sh\nset -eu\nsh ' + shlex.quote(str(output/'preflight.sh')) + '\n'
    write('inspect.sh', header + helper + ' --inspect\n', True)
    write('schema.sh', header + candidate + ' run --rm --no-deps --pull never --entrypoint /usr/local/bin/bombers-entrypoint app schema-only\n', True)
    write('stop.sh', header + candidate + ' stop app bots\n', True)
    write('activate.sh', header + '[ "$#" -eq 2 ] || { echo "usage: activate.sh EXPECTED_REVISION EXPECTED_OLD_SLOT_SHA256" >&2; exit 2; }\n' +
          helper + ' --interval 180 --expected-revision "$1" --retire-old-pool --expected-slot-sha256 "$2"\n', True)
    start = ' up -d --no-deps --no-build --pull never --wait app bots\n'
    write('start.sh', header + candidate + start, True)
    # Reverse helper refuses incomplete/mismatched306 before the old image is
    # started. It atomically moves energy policy to60; no schema/down or dump.
    write('rollback-195b.sh', header + '[ "$#" -eq 1 ] || { echo "usage: rollback-195b.sh EXPECTED_REVISION (app/bots already stopped)" >&2; exit 2; }\n' +
          helper + ' --interval 60 --expected-revision "$1"\n' + rollback + start, True)
    write('forward.sh', header + '[ "$#" -eq 1 ] || { echo "usage: forward.sh EXPECTED_REVISION (app/bots already stopped)" >&2; exit 2; }\n' +
          helper + ' --interval 180 --expected-revision "$1"\n' + candidate + start, True)
    descriptor = {'source_revision': revision, 'schema': 14, 'candidate_app_image': args.candidate_app_image,
                  'candidate_bots_image': args.candidate_bots_image, 'rollback_revision': OLD_REVISION,
                  'rollback_app_image': OLD_APP, 'rollback_bots_image': OLD_BOTS, 'manifest_sha256': MANIFEST,
                  'candidate_pool': 306, 'rollback_pool': 24, 'rollback_castle_bots_available': False,
                  'rollback_requires_full_306': True, 'compose_project': args.project,
                  'env_file': str(environment), 'prepared_only': True}
    write('descriptor.json', json.dumps(descriptor, indent=2)+'\n')
    print(json.dumps({'prepared_only': True, 'directory': str(output), 'source_revision': revision}))


if __name__ == '__main__':
    main()
