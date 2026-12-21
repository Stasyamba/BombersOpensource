#!/usr/bin/env python3
"""Run the client/server development quality gate on an owned, disposable Docker project."""
import argparse
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request

from archive import records, summarize

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / 'tools'))
from servercheck.run import browser_cases, capture, source_state


def source_version():
    state = source_state()
    revision, digest = state['revision'], state['content_sha256']
    return revision, revision[:12] if state['clean'] else f'{revision[:12]}-dirty-{digest[:12]}', digest


def run_gate(output, go_binary, keep):
    output.mkdir(parents=True, exist_ok=False)
    output.chmod(0o700)
    revision, build_version, source_digest = source_version()
    receipt = {'schema_version': 1, 'status': 'RUNNING', 'source_revision': revision, 'build_version': build_version,
               'source_diff_sha256': source_digest, 'steps': [], 'production_slo_acceptance': False}
    with tempfile.TemporaryDirectory(prefix='bombers-smoothness-gate-') as temporary:
        temporary = Path(temporary)
        project = 'bombers-smoothness-gate-' + secrets.token_hex(5)
        password, token = secrets.token_hex(24), secrets.token_hex(24)
        bots_control, bots_game = secrets.token_hex(32), secrets.token_hex(32)
        ca_file = os.environ.get('BOMBERS_NPM_CA_FILE')
        if not ca_file:
            configured = subprocess.check_output(['npm', 'config', 'get', 'cafile'], cwd=ROOT/'web', text=True).strip()
            ca_file = configured if configured != 'null' and Path(configured).is_file() else str(ROOT/'deploy/empty-ca.pem')
        environment = {'COMPOSE_PROJECT_NAME': project, 'BOMBERS_BIND': '127.0.0.1', 'BOMBERS_PORT': '0',
                       'POSTGRES_PASSWORD': password, 'DATABASE_URL': '', 'BOMBERS_COOKIE_SECURE': 'false',
                       'BOMBERS_DIAGNOSTICS_TOKEN': token, 'BOMBERS_BUILD_VERSION': build_version,
                       'BOMBERS_BOTS_CONTROL_TOKEN': bots_control, 'BOMBERS_BOTS_GAME_TOKEN': bots_game,
                       'BOMBERS_NPM_CA_FILE': str(Path(ca_file).resolve())}
        env_file = temporary / 'compose.env'
        env_file.write_text(''.join(f'{key}={value}\n' for key, value in environment.items()))
        env_file.chmod(0o600)
        compose = ['docker', 'compose', '--env-file', str(env_file), '-f', str(ROOT / 'deploy/compose.yml')]
        command_env = {**os.environ, 'BUILDX_CONFIG': os.environ.get('BUILDX_CONFIG', str(temporary / 'buildx'))}
        started = False
        phase = 'setup'

        def record_failure(error):
            failure = {'phase': phase, 'kind': 'validation'}
            step = receipt['steps'][-1] if receipt['steps'] else {}
            if step.get('name') == phase and (step.get('timed_out') or step.get('exit_code')):
                failure['kind'] = 'timeout' if step['timed_out'] else 'command'
            elif isinstance(error, urllib.error.HTTPError):
                failure.update(kind='http', http_status=error.code)
            elif isinstance(error, urllib.error.URLError):
                failure['kind'] = 'connection'
            elif isinstance(error, json.JSONDecodeError):
                failure['kind'] = 'invalid-json'
            elif isinstance(error, OSError):
                failure['kind'] = 'io'
            receipt.setdefault('failure', failure)

        def run(label, command, cwd=ROOT, env=None, timeout=600, check=True):
            nonlocal phase
            phase = label
            print(label, flush=True)
            before = time.monotonic()
            code, stdout, stderr, timed_out = capture(command, cwd, env or command_env, timeout)
            text = stdout + stderr
            for secret in (password, token, bots_control, bots_game): text = text.replace(secret, '<redacted>')
            (output / f'{label}.log').write_text(text)
            receipt['steps'].append({'name': label, 'exit_code': code, 'timed_out': timed_out, 'duration_seconds': round(time.monotonic()-before, 3)})
            if timed_out:
                raise RuntimeError(f'{label} timed out; see {label}.log')
            if check and code:
                raise RuntimeError(f'{label} failed; see {label}.log')
            return stdout.strip()

        try:
            run('client-unit', ['npm', '--prefix', 'web', 'run', 'test:smoothness:unit'])
            go_env = {**command_env, 'GOTOOLCHAIN': 'local'}
            run('server-vet', [go_binary, 'vet', './internal/...', './cmd/playable'], cwd=ROOT/'server', env=go_env)
            run('server-race', [go_binary, 'test', '-race', '-count=1', './internal/...', './cmd/playable'], cwd=ROOT/'server', env=go_env)
            run('build', compose + ['build', 'app', 'bots'])
            started = True
            run('database', compose + ['--profile', 'managed-db', 'up', '-d', '--wait', 'db'])
            run('schema', compose + ['run', '--rm', '--no-deps', '--entrypoint', '/usr/local/bin/bombers-entrypoint', 'app', 'schema-only'])
            run('offline-activation', compose + ['run', '--rm', '--no-deps', '--entrypoint', '/usr/local/bin/offline-activate', 'app', '--interval', '180', '--expected-revision', '0', '--retire-old-pool', '--expected-slot-sha256', 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'])
            run('application', compose + ['up', '-d', '--no-build', '--wait', 'app', 'bots'])
            container = run('container', compose + ['ps', '-q', 'app'])
            image_id = run('image', ['docker', 'inspect', container, '--format', '{{.Image}}'])
            phase = 'image-identity'
            if not re.fullmatch(r'sha256:[a-f0-9]{64}', image_id):
                raise RuntimeError('running image identity is missing or invalid')
            receipt['image_id'] = image_id
            bots_container = run('bots-container', compose + ['ps', '-q', 'bots'])
            receipt['bots_image_id'] = run('bots-image', ['docker', 'inspect', bots_container, '--format', '{{.Image}}'])
            address = run('address', compose + ['port', 'app', '18102'])
            base = 'http://' + address
            receipt['base_url'] = base
            browser_env = {**command_env, 'PLAYABLE_BASE_URL': base, 'SMOOTHNESS_APP_CONTAINER': container,
                           'SMOOTHNESS_ARTIFACT_DIR': str(output/'browser-artifacts'), 'SMOOTHNESS_REPORT_FILE': str(output/'browser.json')}
            run('browser', ['node_modules/.bin/playwright', 'test', '--config', 'tests/smoothness/playwright.config.ts'], cwd=ROOT/'web', env=browser_env)
            phase = 'browser-report'
            browser = browser_cases(output/'browser.json', 2)
            receipt['browser_cases'] = browser['passed']
            run('archive-before', ['docker', 'cp', f'{container}:/app/telemetry', str(output/'archive-before')])
            phase = 'archive-before-validation'
            before_records = list(records(output/'archive-before'))
            receipt['stored_records_before_restart'] = len(before_records)
            if not before_records:
                raise RuntimeError('no durable telemetry archived')
            before_digests = {json.dumps(item['manifest']['key'], sort_keys=True): item['manifest']['sha256'] for item in before_records}
            run('restart', compose + ['restart', 'app'])
            run('ready-after-restart', compose + ['up', '-d', '--no-build', '--wait', 'app', 'bots'])
            base = 'http://' + run('address-after-restart', compose + ['port', 'app', '18102'])
            receipt['base_url_after_restart'] = base
            run('archive-after', ['docker', 'cp', f'{container}:/app/telemetry', str(output/'archive-after')])
            phase = 'archive-after-validation'
            after_records = list(records(output/'archive-after'))
            receipt['stored_records_after_restart'] = len(after_records)
            after_digests = {json.dumps(item['manifest']['key'], sort_keys=True): item['manifest']['sha256'] for item in after_records}
            if any(after_digests.get(key) != digest for key, digest in before_digests.items()):
                raise RuntimeError('stored telemetry did not survive restart unchanged')
            phase = 'metrics-http'
            request = urllib.request.Request(base+'/internal/telemetry/metrics', headers={'Authorization': 'Bearer '+token})
            with urllib.request.urlopen(request, timeout=10) as response:
                (output/'server-metrics.prom').write_bytes(response.read(1024*1024))
            phase = 'archive-summary'
            summary = summarize(after_records)
            receipt.update({key: len(summary[key]) for key in ('cohorts', 'traces', 'server_windows')})
            if not summary['cohorts'] or not summary['traces'] or not summary['server_windows']:
                raise RuntimeError('client aggregate, server timing or incident evidence missing')
            replayed = 0
            receipt['traces_replayed'] = 0
            for item in after_records:
                if item['manifest']['key']['kind'] != 'trace' or not item['value']['replayable']:
                    continue
                run(f'trace-replay-{replayed}', ['node', 'tools/smoothness/replay.mjs', '--trace', str(item['payload_path']),
                                              '--output', str(output/f'trace-replay-{replayed}.json')])
                replayed += 1
                receipt['traces_replayed'] = replayed
            phase = 'replay-report'
            if not replayed:
                raise RuntimeError('no complete recorded event stream was replayed')
            (output/'summary.json').write_text(json.dumps(summary, indent=2)+'\n')
            phase = 'source-verification'
            if source_version() != (revision, build_version, source_digest):
                raise RuntimeError('source changed during smoothness gate')
            receipt.update({'status': 'PASS', 'stored_bytes_verified': True,
                            'scope': 'development contract/replay/collection/durability; injected bad scenarios must be detected'})
        except Exception as error:
            record_failure(error)
            receipt.update({'status': 'FAIL', 'error': str(error)})
        finally:
            # The first termination request enters this bounded cleanup. A
            # repeated TERM/INT must not interrupt removal of our own project.
            previous = {sig: signal.signal(sig, signal.SIG_IGN) for sig in (signal.SIGTERM, signal.SIGINT)}
            if started:
                try:
                    run('application-logs', compose + ['logs', '--no-color', '--tail', '150', 'app', 'bots'], check=False, timeout=30)
                except Exception as log_error:
                    receipt['application_logs_error'] = str(log_error)
                try:
                    if not keep:
                        # Only this invocation's random project and volumes are removed.
                        run('cleanup', compose + ['--profile', 'managed-db', 'down', '--volumes', '--remove-orphans'], timeout=60)
                        receipt['owned_project_removed'] = True
                    else:
                        receipt['kept_project'] = project
                        receipt['note'] = 'Diagnostic secret excluded from artifacts; retained data is available from the local Docker volume.'
                except Exception as cleanup_error:
                    record_failure(cleanup_error)
                    receipt['cleanup_error'] = str(cleanup_error)
                    receipt['status'] = 'FAIL'
            (output/'receipt.json').write_text(json.dumps(receipt, indent=2)+'\n')
            for sig, handler in previous.items():
                signal.signal(sig, handler)
    print(json.dumps({'status': receipt['status'], 'receipt': str(output/'receipt.json')}))
    return 0 if receipt['status'] == 'PASS' else 1


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--go', default=os.environ.get('GO_BIN', 'go'))
    parser.add_argument('--keep', action='store_true', help='Keep this invocation’s isolated containers/volumes for local debugging')
    args = parser.parse_args()
    if not shutil.which('docker') or not shutil.which('npm') or not shutil.which(args.go):
        parser.error('Docker, npm and the pinned Go toolchain are required')
    return run_gate(args.output.resolve(), args.go, args.keep)


if __name__ == '__main__':
    def interrupted(signum, _frame):
        raise RuntimeError(f'interrupted by signal {signum}')
    signal.signal(signal.SIGTERM, interrupted)
    signal.signal(signal.SIGINT, interrupted)
    sys.exit(main())
