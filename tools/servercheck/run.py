#!/usr/bin/env python3
"""Verify the retained server and playable slice against an owned PostgreSQL."""
import argparse
from collections import Counter
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import subprocess
import tempfile
import time

ROOT = Path(__file__).resolve().parents[2]
ITEMS_INVITES_SUITE = 'items-friend-invites'
# Each CI job gets a separate runner, services and database.
BROWSER_SHARDS = {
    'browser-quick': ('quick', 'content', ITEMS_INVITES_SUITE, 'api'),
    'browser-rooms': ('rooms', 'economy', 'p4'),
    'browser-recovery': ('recovery', 'notifications', 'visuals', 'p2'),
    'browser-interface': ('components', 'p1', 'transport', 'gear', 'hud', 'home', 'results', 'io', 'quick-recovery'),
}


def required_playable_suites(suites, manifest):
    minimums = {name: suite['ci_minimum'] for name, suite in suites.items() if 'ci_minimum' in suite}
    recorded = {key.removeprefix('browser-') for key in manifest['checks']
                if key.startswith('browser-') and key != 'browser-components'}
    if minimums.keys() != recorded:
        raise RuntimeError(
            f'Playable suites differ from test manifest: missing={sorted(recorded - minimums.keys())}, '
            f'extra={sorted(minimums.keys() - recorded)}'
        )
    for name, minimum in minimums.items():
        if type(minimum) is not int or minimum < 1 or suites[name].get('mode') not in ('bundled', 'vite'):
            raise RuntimeError(f'Invalid required playable suite: {name}')
    return minimums


def validate_browser_shards(required_suites, shards=BROWSER_SHARDS):
    expected = Counter(['components', *required_suites])
    actual = Counter(suite for suites in shards.values() for suite in suites)
    if actual != expected or any(not suites for suites in shards.values()):
        raise RuntimeError(f'Browser shards must cover every required suite once: '
                           f'missing={dict(expected - actual)}, extra={dict(actual - expected)}')


def go_cases(path):
    events = []
    for line in path.read_text().splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue  # testcount's human-readable summary
        if isinstance(event, dict):
            events.append(event)
    outcomes = {(e['Package'], e['Test']): e['Action'] for e in events
                if e.get('Test') and e.get('Action') in ('pass', 'fail', 'skip')}
    leaves = {key: value for key, value in outcomes.items()
              if not any(p == key[0] and t.startswith(key[1] + '/') for p, t in outcomes)}
    failed = [e for e in events if e.get('Action') == 'fail']
    skipped = [key for key, value in outcomes.items() if value == 'skip']
    passed = sum(value == 'pass' for value in leaves.values())
    if not passed or failed or skipped:
        raise RuntimeError(f'{path.name}: passed={passed}, failures={len(failed)}, skipped tests={len(skipped)}')
    return {'passed_leaf': passed, 'failed': 0, 'skipped_tests': 0,
            'tests': sorted('::'.join(key) for key in leaves)}


def go_inventory(path):
    tests = []
    for line in path.read_text().splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        name = event.get('Output', '').strip()
        if event.get('Action') == 'output' and re.fullmatch(r'(?:Test|Fuzz|Example)\S*', name):
            tests.append(event['Package'] + '::' + name)
    if not tests:
        raise RuntimeError('Go test registration inventory is empty')
    return tests


def require_inventory(inventory, cases):
    executed = {name.split('::')[0] + '::' + name.split('::')[1].split('/')[0] for name in cases['tests']}
    missing = set(inventory) - executed
    if missing:
        raise RuntimeError(f'Registered Go tests were not executed: {sorted(missing)}')


def browser_cases(path, minimum):
    result = json.loads(path.read_text())
    stats = result['stats']
    if stats.get('expected', 0) < minimum or any(stats.get(k) for k in ('unexpected', 'skipped', 'flaky')) or result.get('errors'):
        raise RuntimeError(f'{path.name}: browser set failed, skipped, empty, flaky, or had global errors')
    def titles(suites, parents=()):
        for suite in suites:
            prefix = (*parents, suite['title'])
            for spec in suite.get('specs', []):
                for test in spec.get('tests', []):
                    yield ' / '.join((*prefix, spec['title'], test.get('projectName', ''))).rstrip(' /')
            yield from titles(suite.get('suites', []), prefix)
    return {'passed': stats['expected'], 'failed': 0, 'skipped': 0, 'global_errors': 0,
            'tests': sorted(titles(result.get('suites', [])))}


def unit_cases(path):
    result = json.loads(path.read_text())
    if not result.get('success') or not result.get('numPassedTests') or any(
            result.get(key) for key in ('numFailedTests', 'numPendingTests', 'numTodoTests')):
        raise RuntimeError('Web unit set failed, skipped, or empty')
    return {'passed': result['numPassedTests'], 'failed': 0, 'skipped': 0,
            'tests': sorted(test['fullName'] for suite in result['testResults'] for test in suite['assertionResults'])}


def require_cases(name, cases, manifest):
    expected = manifest['checks'][name]
    actual = cases['tests']
    if name.startswith('go-'):
        # A package move is expected during the refactor. Preserve test/subtest
        # identities and multiplicity, while the receipt retains full packages.
        expected = [value.split('::', 1)[1] for value in expected]
        actual = [value.split('::', 1)[1] for value in actual]
    missing = Counter(expected) - Counter(actual)
    if missing:
        raise RuntimeError(f'{name}: required cases missing: {dict(missing)}')


def source_state():
    revision = subprocess.check_output(['git', 'rev-parse', 'HEAD'], cwd=ROOT, text=True).strip()
    diff = subprocess.check_output(['git', 'diff', '--binary', 'HEAD'], cwd=ROOT)
    untracked = subprocess.check_output(['git', 'ls-files', '--others', '--exclude-standard', '-z'], cwd=ROOT).split(b'\0')
    digest = hashlib.sha256(diff)
    for name in sorted(filter(None, untracked)):
        digest.update(name + b'\0')
        digest.update((ROOT / os.fsdecode(name)).read_bytes())
    return {'revision': revision, 'content_sha256': digest.hexdigest(),
            'clean': not diff and not any(untracked)}


def executable(value):
    result = shutil.which(value)
    if not result:
        raise RuntimeError(f'Required executable unavailable: {value}')
    # Preserve dispatch names such as Debian/Ubuntu's psql -> pg_wrapper.
    return str(Path(result).absolute())


def capture(command, cwd, env, timeout, grace=5):
    process = subprocess.Popen(command, cwd=cwd, env=env, stdout=subprocess.PIPE,
                               stderr=subprocess.PIPE, text=True, start_new_session=True)
    try:
        stdout, stderr = process.communicate(timeout=timeout)
        return process.returncode, stdout, stderr, False
    except BaseException as error:
        # Every command owns its process group, including go/npm/bash children.
        # communicate can time out even after the leader exited if a descendant
        # still holds its pipes; kill that group too, then reap the leader.
        try:
            os.killpg(process.pid, signal.SIGTERM)
        except ProcessLookupError:
            pass
        try:
            stdout, stderr = process.communicate(timeout=grace)
        except subprocess.TimeoutExpired:
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            try:
                stdout, stderr = process.communicate(timeout=grace)
            except subprocess.TimeoutExpired as pending:
                # An escaped descendant may still hold inherited pipes. Do not
                # turn a command timeout into an unbounded wait for pipe EOF.
                stdout = pending.output or b''
                stderr = pending.stderr or b''
                stdout = stdout.decode(errors='replace') if isinstance(stdout, bytes) else stdout
                stderr = stderr.decode(errors='replace') if isinstance(stderr, bytes) else stderr
                process.stdout.close()
                process.stderr.close()
                process.wait(timeout=grace)
        finally:
            # A descendant can redirect its pipes and survive the leader's
            # exit, so successful communicate is not proof the group is gone.
            try:
                os.killpg(process.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
        if not isinstance(error, subprocess.TimeoutExpired):
            raise
        return process.returncode, stdout, stderr, True


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', type=Path, required=True, help='New private output directory; use .local/')
    parser.add_argument('--scope', choices=('server', 'full', 'go', 'web', 'browser', 'smoothness', ITEMS_INVITES_SUITE, *BROWSER_SHARDS),
                        default='full')
    parser.add_argument('--allow-dirty', action='store_true', help='Exploratory checks only; final acceptance requires a clean commit')
    parser.add_argument('--go', default='go')
    parser.add_argument('--goose', default='goose')
    parser.add_argument('--psql', default='psql')
    parser.add_argument('--linter', default='golangci-lint')
    parser.add_argument('--vulncheck', default='govulncheck')
    args = parser.parse_args()
    check_go = args.scope in ('server', 'full', 'go')
    check_web = args.scope in ('server', 'full', 'web')
    browser_shard = BROWSER_SHARDS.get(args.scope)
    check_browser = args.scope in ('full', 'browser') or browser_shard is not None
    check_components = check_browser and (browser_shard is None or 'components' in browser_shard)
    check_focused = args.scope == ITEMS_INVITES_SUITE
    check_playable = check_browser or check_focused
    check_build = check_playable or args.scope == 'server'
    check_smoothness = args.scope in ('full', 'smoothness')
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=False)
    os.chmod(output, 0o700)
    receipt = {'status': 'RUNNING', 'scope': args.scope, 'checks': [], 'production_slo_acceptance': False}
    owned = None
    owner_token = secrets.token_hex(12)
    protected = []

    def run(name, command, cwd=ROOT, env=None, timeout=900, grace=5):
        print(name, flush=True)
        started = time.monotonic()
        code, stdout, stderr, timed_out = capture(command, cwd, env, timeout, grace=grace)
        for secret in protected:
            stdout, stderr = stdout.replace(secret, '<redacted>'), stderr.replace(secret, '<redacted>')
        (output / (name + '.log')).write_text(stdout)
        (output / (name + '-stderr.log')).write_text(stderr)
        receipt['checks'].append({'name': name, 'exit_code': code, 'timed_out': timed_out,
                                  'seconds': round(time.monotonic() - started, 3)})
        if timed_out:
            raise RuntimeError(f'{name} timed out; see private output logs and cleanup receipt')
        if code:
            raise RuntimeError(f'{name} failed; see private output logs')
        return stdout.strip()

    try:
        go = executable(args.go)
        env = {**os.environ, 'GOTOOLCHAIN': 'local', 'GO_BIN': go}
        env.pop('GOROOT', None)
        env.pop('PLAYABLE_GREP', None)
        env.pop('R1_UPDATE_BASELINE', None)
        env['PATH'] = str(Path(go).parent) + os.pathsep + os.environ['PATH']
        env.setdefault('GOLANGCI_LINT_CACHE', str(ROOT / '.local/cache/golangci-lint'))
        version = run('go-version', [go, 'version'], env=env)
        required = re.search(r'^go (\S+)$', (ROOT / 'server/go.mod').read_text(), re.M)[1]
        if f'go{required} ' not in version:
            raise RuntimeError(f'Expected Go {required}; choose the matching SDK with --go')
        receipt['source'] = source_state()
        manifest_path = ROOT / 'tools/servercheck/manifest.json'
        manifest = json.loads(manifest_path.read_text())
        receipt['manifest_sha256'] = hashlib.sha256(manifest_path.read_bytes()).hexdigest()
        receipt['source_revision'] = receipt['source']['revision']
        if not receipt['source']['clean'] and not args.allow_dirty:
            raise RuntimeError('Commit the candidate before acceptance, or use --allow-dirty for exploratory checks')
        tool_versions = []
        if check_go or check_playable:
            goose, psql = executable(args.goose), executable(args.psql)
            env.update(GOOSE_BIN=goose, PSQL_BIN=psql)
            tool_versions.append(('goose-version', [goose, '--version'], 'v3.27.3'))
        if check_go or check_web or check_build or check_smoothness:
            node, npm = executable('node'), executable('npm')
            tool_versions.extend([
                ('node-version', [node, '--version'], 'v22.20.0'),
                ('npm-version', [npm, '--version'], '10.9.3'),
            ])
        if check_go:
            linter, vulncheck = executable(args.linter), executable(args.vulncheck)
            tool_versions.extend([
                ('linter-version', [linter, '--version'], '2.12.2'),
                ('vulncheck-version', [vulncheck, '-version'], 'v1.8.0'),
            ])
        for label, command, expected in tool_versions:
            if expected not in run(label, command, env=env):
                raise RuntimeError(f'{label}: expected accepted version {expected}')
        if check_go:
            run('compile', [go, 'test', '-p', '1', '-run', '^$', './...'], ROOT / 'server', env)
            run('go-unit-inventory', [go, 'test', '-p', '1', '-list', '.', '-json', './...'], ROOT / 'server', env)
            unit_inventory = go_inventory(output / 'go-unit-inventory.log')
            for label, extra in [('go-unit', []), ('go-race', ['-race'])]:
                run(label, [go, 'run', './tools/testcount', '-kind', 'test', '-go', go, '--',
                            'test', '-p', '1', '-count=1', '-json', *extra, './...'], ROOT / 'server', env)
                receipt['checks'][-1]['cases'] = go_cases(output / (label + '.log'))
                require_cases('go-unit', receipt['checks'][-1]['cases'], manifest)
                require_inventory(unit_inventory, receipt['checks'][-1]['cases'])
            run('go-vet', [go, 'vet', './...'], ROOT / 'server', env)
            run('go-lint', [linter, 'run', './...'], ROOT / 'server', env)
            run('go-vulnerability', [vulncheck, './...'], ROOT / 'server', env)
        if check_go or check_playable:
            with tempfile.TemporaryDirectory(prefix='bombers-servercheck-') as temporary:
                password = secrets.token_hex(24)
                protected.append(password)
                private = Path(temporary) / 'postgres.env'
                private.write_text(f'POSTGRES_USER=bombers\nPOSTGRES_DB=postgres\nPOSTGRES_PASSWORD={password}\n')
                private.chmod(0o600)
                name = 'bombers-servercheck-' + secrets.token_hex(6)
                image = re.search(r'image: (postgres:\S+)', (ROOT / 'deploy/compose.yml').read_text())[1]
                owned = name  # Also permits verified cleanup if docker created it but its CLI failed.
                owned = run('database-create', ['docker', 'run', '-d', '--name', name, '--label',
                            'bombers.owner=servercheck', '--label', 'bombers.run=' + owner_token,
                            '-p', '127.0.0.1::5432', '--env-file', str(private), image], env=env)
                for _ in range(120):
                    ready = subprocess.run(['docker', 'exec', owned, 'pg_isready', '-h', '127.0.0.1', '-U', 'bombers', '-d', 'postgres'], capture_output=True)
                    if ready.returncode == 0:
                        break
                    time.sleep(.25)
                else:
                    raise RuntimeError('Owned test database did not become ready')
                address = run('database-address', ['docker', 'port', owned, '5432/tcp'], env=env)
                if not address.startswith('127.0.0.1:'):
                    raise RuntimeError('Test database is not bound to loopback')
                env['TEST_DATABASE_URL'] = f'postgres://bombers:{password}@{address}/postgres?sslmode=disable'
                env['BOMBERS_TEST_DATABASE_CONTAINER'] = owned
        if check_go:
            env['BOMBERS_L01_REPORT'] = str(output / 'l01-browser.json')
            run('go-integration-inventory', [go, 'test', '-p', '1', '-tags=integration', '-list', '.', '-json', './...'], ROOT / 'server', env)
            run('go-integration', [go, 'run', './tools/testcount', '-kind', 'integration', '-go', go, '--',
                'test', '-p', '1', '-count=1', '-tags=integration', '-json', './...'], ROOT / 'server', env)
            receipt['checks'][-1]['cases'] = go_cases(output / 'go-integration.log')
            require_cases('go-integration', receipt['checks'][-1]['cases'], manifest)
            require_inventory(go_inventory(output / 'go-integration-inventory.log'), receipt['checks'][-1]['cases'])
            ordinary = next(check['cases']['tests'] for check in receipt['checks'] if check['name'] == 'go-unit')
            additional = Counter(receipt['checks'][-1]['cases']['tests']) - Counter(ordinary)
            receipt['checks'][-1]['cases']['additional_integration_leaf'] = sum(additional.values())
            run('economy-balance', ['python3', 'tools/economy/balance.py', '--check', '--output', str(output / 'economy-balance.json')], env=env)
        if check_web:
            run('web-typecheck', [npm, '--prefix', 'web', 'run', 'typecheck'], env=env)
            run('web-unit', [npm, '--prefix', 'web', 'run', 'test:unit', '--', '--reporter=json',
                '--outputFile=' + str(output / 'web-unit.json')], env=env)
            receipt['checks'][-1]['cases'] = unit_cases(output / 'web-unit.json')
            require_cases('web-unit', receipt['checks'][-1]['cases'], manifest)
        if check_build and not check_playable:
            run('web-build', [npm, '--prefix', 'web', 'run', 'build'], env=env)
        if check_playable:
            suite_registry = json.loads((ROOT / 'web/tests/playable/suites.json').read_text())
            required_suites = required_playable_suites(suite_registry, manifest)
            validate_browser_shards(required_suites)
            if check_focused:
                required_suites = {ITEMS_INVITES_SUITE: required_suites[ITEMS_INVITES_SUITE]}
            if browser_shard is not None:
                required_suites = {suite: minimum for suite, minimum in required_suites.items() if suite in browser_shard}
            # Every suite launches fresh services and migrates its own database;
            # the build inputs are common to the whole acceptance revision.
            with tempfile.TemporaryDirectory(prefix='bombers-browser-build-') as temporary:
                run('web-build', [npm, '--prefix', 'web', 'run', 'build', '--',
                                  '--outDir', str(Path(temporary) / 'web')], env=env)
                run('go-build-browser', [go, 'build', '-o', temporary + os.sep,
                                         './cmd/playable', './cmd/bots', './cmd/offline-activate'],
                    ROOT / 'server', {**env, 'GOPROXY': env.get('GOPROXY') or 'off'})
                browser_failures = []
                if check_components:
                    try:
                        run('browser-components', [npm, 'run', 'test:browser', '--', '--workers=1',
                            '--timeout=60000', '--forbid-only', '--reporter=json', '--output=' + str(output / 'components-artifacts')],
                            ROOT / 'web', {**env, 'PLAYWRIGHT_JSON_OUTPUT_FILE': str(output / 'components.json')})
                        receipt['checks'][-1]['cases'] = browser_cases(output / 'components.json', 40)
                        require_cases('browser-components', receipt['checks'][-1]['cases'], manifest)
                    except Exception:
                        receipt['checks'][-1]['validation_failed'] = True
                        browser_failures.append('browser-components')
                for suite, minimum in required_suites.items():
                    label = 'browser-' + suite
                    try:
                        text = run(label, ['bash', 'web/scripts/test-playable.sh', suite, '--build-dir', temporary],
                                   env=env)
                        paths = re.findall(r'^Smoke report: (.+)$', text, re.M)
                        if len(paths) != 1:
                            raise RuntimeError(label + ': missing or ambiguous report')
                        raw = Path(paths[0])
                        receipt['checks'][-1]['cases'] = browser_cases(raw, minimum)
                        require_cases(label, receipt['checks'][-1]['cases'], manifest)
                        shutil.copytree(raw.parent, output / label)
                    except Exception:
                        receipt['checks'][-1]['validation_failed'] = True
                        browser_failures.append(label)
                if browser_failures:
                    raise RuntimeError('Browser checks failed: ' + ', '.join(browser_failures))
        if check_smoothness:
            run('smoothness', ['python3', 'tools/smoothness/gate.py', '--go', go,
                '--output', str(output / 'smoothness')], env=env, grace=120)
            gate = json.loads((output / 'smoothness/receipt.json').read_text())
            if gate['status'] != 'PASS' or gate['source_revision'] != receipt['source_revision']:
                raise RuntimeError('Smoothness gate failed or checked another source')
        if source_state() != receipt['source']:
            raise RuntimeError('Source files changed during checks')
        receipt['status'] = 'PASS'
    except (Exception, KeyboardInterrupt) as error:
        receipt.update(status='FAIL', error=str(error))
    finally:
        if owned:
            try:
                label = subprocess.run(['docker', 'inspect', '--format', '{{json .Config.Labels}}', owned], capture_output=True, text=True, timeout=30)
                labels = json.loads(label.stdout) if label.returncode == 0 else {}
                if labels.get('bombers.owner') == 'servercheck' and labels.get('bombers.run') == owner_token:
                    cleanup = subprocess.run(['docker', 'rm', '-f', '-v', owned], capture_output=True, text=True, timeout=30)
                    receipt['database_cleanup'] = cleanup.returncode == 0
            except Exception as error:
                receipt['database_cleanup_error'] = str(error)
            if not receipt.get('database_cleanup'):
                receipt.update(status='FAIL', error='Owned database cleanup failed')
        (output / 'receipt.json').write_text(json.dumps(receipt, indent=2) + '\n')
    print(json.dumps({'status': receipt['status'], 'scope': args.scope, 'receipt': str(output / 'receipt.json')}), flush=True)
    return 0 if receipt['status'] == 'PASS' else 1


if __name__ == '__main__':
    def interrupted(_signal, _frame):
        raise KeyboardInterrupt('verification interrupted')
    signal.signal(signal.SIGTERM, interrupted)
    raise SystemExit(main())
