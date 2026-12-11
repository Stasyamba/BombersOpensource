#!/usr/bin/env python3
"""Publish a compact acceptance summary without test payloads."""

from collections import Counter
import json
import os
import re
import sys
from pathlib import Path

COUNTS = (
    'passed', 'passed_leaf', 'failed', 'skipped', 'skipped_tests',
    'global_errors', 'additional_integration_leaf',
)


GO_LOCATION = re.compile(
    r'((?:[a-zA-Z0-9_.-]+/)*[a-zA-Z0-9_.-]+\.go:\d+(?::\d+)?):.*'
)
LINTER_RULE = re.compile(r'\(([a-z][a-z0-9_-]*)\)$')
GO_VULNERABILITY = re.compile(r'\bGO-[0-9]{4}-[0-9]{4,}\b')
GO_ASSERTION = re.compile(r'\s*([A-Za-z0-9_-]+_test\.go:\d+):')
SQLSTATE = re.compile(r'\bSQLSTATE ([0-9A-Z]{5})\b')
GO_PACKAGE = re.compile(r'github\.com/Stasyamba/BombersOpensource/server(?:/[a-zA-Z0-9_-]+)*')


WEB_ROOT = Path(__file__).resolve().parents[2] / 'web'
CASE_MANIFEST = Path(__file__).with_name('manifest.json')
ANSI = re.compile(r'\x1b\[[0-?]*[ -/]*[@-~]')
VITEST_FILE = re.compile(r'(?:/|^)(tests/component/(?:[A-Za-z0-9_-]+/)*[A-Za-z0-9_.-]+\.test\.tsx?)$')
TSC_DIAGNOSTIC = re.compile(
    r'^(?:web/)?((?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_.-]+\.[cm]?tsx?)'
    r'\((\d{1,6}),(\d{1,5})\): error (TS[0-9]{4,5})\b'
)
F02_RESULT = re.compile(
    r'\bF02-K02 tsc exit=(null|[0-9]{1,2}) signal=(none|SIGKILL|SIGTERM|SIGABRT|SIGSEGV) '
    r'codes=(none|TS[0-9]{4,5}(?:,TS[0-9]{4,5}){0,7})(?![A-Za-z0-9_,])'
)
NPM_CODE = re.compile(r'^\s*npm (?:ERR!|error) code ([A-Z0-9_]+)\b')
NPM_CODES = frozenset({
    'E401', 'E403', 'E404', 'EACCES', 'EAI_AGAIN', 'ECONNREFUSED', 'ECONNRESET',
    'EINTEGRITY', 'ENOENT', 'ENOSPC', 'EPERM', 'ERESOLVE', 'ETIMEDOUT', 'EUSAGE',
    'ERR_DLOPEN_FAILED', 'ERR_MODULE_NOT_FOUND',
})


def web_code(line):
    line = ANSI.sub('', line)
    f02 = F02_RESULT.search(line)
    if f02:
        return f'F02-K02 tsc exit={f02[1]} signal={f02[2]} codes={f02[3]}'
    npm = NPM_CODE.match(line)
    if npm and npm[1] in NPM_CODES:
        return 'npm ' + npm[1]
    ts = TSC_DIAGNOSTIC.match(line)
    if ts and '..' not in Path(ts[1]).parts and (WEB_ROOT / ts[1]).is_file():
        return f'{ts[1]}:{ts[2]}:{ts[3]} {ts[4]}'
    if re.match(r'^\s*Error: Test timed out\b', line):
        return 'Vitest timeout'
    if re.match(r'^\s*error during build\b', line):
        return 'Vite build error'
    return None


def safe_web_codes(messages):
    # Error text can contain nested command output, authorization headers or
    # accidental secret dumps. Emit only locations and recognized codes.
    return list(dict.fromkeys(code for message in messages if isinstance(message, str)
                              for line in message.splitlines() if (code := web_code(line))))[:8]


def web_diagnostics(source, name):
    if name == 'web-unit':
        report_path = source / 'web-unit.json'
        if report_path.is_file():
            try:
                report = json.loads(report_path.read_text(errors='replace'))
            except json.JSONDecodeError:
                report = {}
            known_cases = set(json.loads(CASE_MANIFEST.read_text())['checks']['web-unit'])
            result = []
            for suite in report.get('testResults', []) if isinstance(report, dict) else []:
                file = VITEST_FILE.search(suite.get('name', ''))
                if not file or not (WEB_ROOT / file[1]).is_file():
                    continue
                failed = False
                for index, assertion in enumerate(suite.get('assertionResults', []), 1):
                    if assertion.get('status') != 'failed':
                        continue
                    failed = True
                    title = assertion.get('fullName', '')
                    result.append(f'{file[1]}: {title if title in known_cases else f"assertion #{index}"}')
                    result.extend(safe_web_codes(assertion.get('failureMessages', [])))
                if suite.get('status') == 'failed' and not failed:
                    result.append(f'{file[1]}: suite failed before assertions')
                    result.extend(safe_web_codes([suite.get('message')]))
            if result:
                return result[:40]
    logs = [source / (name + suffix) for suffix in ('-stderr.log', '.log')]
    return safe_web_codes(path.read_text(errors='replace') for path in logs if path.is_file())


def browser_report_path(source, name):
    if name == 'browser-components':
        return source / 'components.json'
    if name == 'l01-browser':
        return source / 'l01-browser.json'
    if name == 'smoothness':
        return source / 'smoothness/browser.json'
    log = source / (name + '.log')
    if not log.is_file():
        return None
    match = re.search(r'^Smoke report: (.+)$', log.read_text(errors='replace'), re.M)
    if match:
        report = Path(match[1]).resolve()
        if (report.parent.parent == (WEB_ROOT / 'test-results').resolve()
                and re.fullmatch(r'playable-[0-9]+_[0-9]+', report.parent.name)
                and report.name == 'results.json'):
            return report
    return None


PLAYABLE_STARTUP_STAGES = frozenset({
    'setup', 'web-build', 'check-loopback-ports', 'create-database', 'migrate-database',
    'build-go-binaries', 'offline-activation', 'app-health', 'bots-health', 'web-health',
})


def playable_startup_diagnostics(source, name):
    log = source / (name + '-stderr.log')
    if not log.is_file():
        return []
    labels = re.findall(r'^Playable startup failure: ([a-z-]+)$', log.read_text(errors='replace'), re.M)
    return [f'Playable startup failure: {label}' for label in labels if label in PLAYABLE_STARTUP_STAGES][:1]


FEATURE_BROWSER_PHASES = frozenset({
    'desktop-login', 'desktop-home', 'desktop-shop', 'desktop-room-list',
    'private-room', 'share-from-empty-slots', 'guest-preview-after-refresh',
    'existing-session-and-password', 'existing-session-joins', 'guest-joins',
    'narrow-room', 'final-seat-lost',
})
PLAYWRIGHT_ASSERTION = re.compile(
    r'\bexpect(?:\.poll)?\((?:locator|received|value|actual)?\)\.(?:not\.)?'
    r'(toBe|toBeCloseTo|toBeDefined|toBeDisabled|toBeEnabled|toBeFocused|toBeGreaterThan(?:OrEqual)?|'
    r'toBeHidden|toBeLessThan(?:OrEqual)?|toBeNull|toBeTruthy|toBeVisible|toContain|toContainEqual|'
    r'toContainText|toEqual|toHaveAttribute|toHaveCount|toHaveCSS|toHaveLength|toHaveText|toHaveURL|'
    r'toMatch|toMatchObject|toStrictEqual)\('
)
P2_TIMING = re.compile(
    r'\A(?:Error: )?P2 (?:first render|confirmation delay) timing\n\n'
    r'expect\(received\)\.toBe(?:(?:Greater|Less)Than(?:OrEqual)?|CloseTo)\(expected\)\n\n'
    r'Expected: ([<>]=? )?([0-9]{1,5}(?:\.[0-9]{1,16})?)\nReceived: +([0-9]{1,5}(?:\.[0-9]{1,16})?)$', re.M
)
PLAYWRIGHT_ACTION = re.compile(
    r'^(?:TimeoutError: )?(locator\.(?:click|fill|press|tap|waitFor)|'
    r'page\.(?:goto|waitForRequest|waitForResponse)|expect\.poll):'
)
PLAYWRIGHT_TEST_FILE = re.compile(r'(?:^|/)web/(tests/(?:[A-Za-z0-9_-]+/)*[A-Za-z0-9_.-]+\.tsx?)$')

NARROW_GEOMETRY_FIELDS = (
    'viewport', 'body', 'documentScroll', 'headerRight', 'profileRight', 'roomRight', 'rosterRight', 'footerRight'
)


def narrow_feature_geometry(annotations):
    for annotation in annotations:
        if annotation.get('type') != 'feature-narrow-geometry':
            continue
        description = annotation.get('description')
        if not isinstance(description, str) or len(description) > 240:
            continue
        try:
            geometry = json.loads(description)
        except (ValueError, RecursionError):
            continue
        if not isinstance(geometry, dict):
            continue
        if all(type(geometry.get(field)) is int and 0 <= geometry[field] <= 2048 for field in NARROW_GEOMETRY_FIELDS):
            return '320px room widths and right edges: ' + ', '.join(f'{field}={geometry[field]}' for field in NARROW_GEOMETRY_FIELDS)
    return None


L01_CHECKS = frozenset({
    'ab-logical-replay', 'ack-correlation', 'browser-causal-disconnect', 'constant-rtt-native-causality',
    'constant-rtt-outbound', 'constant-rtt-track', 'constant-rtt-turn', 'constant-rtt-turn-series',
    'delivery-batch-coarrival', 'delivery-delay', 'delivery-not-sent', 'faulted-sample-link',
    'input-raf-channel', 'input-reaction-initial', 'input-reaction-model', 'input-reaction-provenance',
    'input-rebase-authority', 'input-rebase-render', 'input-rebase-replay', 'render-frame-cadence',
    'render-frame-clock', 'render-callback-order', 'server-budget-conservation', 'server-causal-disconnect', 'server-time-cap',
})


def l01_check_diagnostics(result, test):
    fixture_path = WEB_ROOT.parent / 'tests/fixtures/L01/movement-lab.input.json'
    fixture = json.loads(fixture_path.read_text())
    constant_delivery_ids = {row['id'] for row in fixture['constant_rtt']['delivery']}
    fixture_ids = constant_delivery_ids | {row['id'] for row in fixture['faulted']['delivery']}
    fixture_ids.update(value.replace('c-', 'constant-', 1) for value in tuple(fixture_ids) if value.startswith('c-'))
    fixture_ids.update(row['id'] for row in fixture['variants'])
    fixture_ids.update(('constant-rtt', 'faulted'))
    annotations = result.get('annotations', []) or test.get('annotations', [])
    for annotation in annotations:
        value = annotation.get('description')
        if not isinstance(value, str):
            continue
        if annotation.get('type') == 'l01-native-offset':
            match = re.fullmatch(r'(c-[a-z-]+) (-?[0-9]{1,5}\.[0-9]{2})', value)
            if match and match[1] in constant_delivery_ids:
                yield f'L01 native input {match[1]}: offset {match[2]} ms'
            continue
        if annotation.get('type') == 'l01-frame-clock':
            match = re.fullmatch(r'(hero-[ab]) (prediction|reconcile|correction|interpolate|extrapolate|hold|recovery) '
                                 r'(timeline-mismatch|frame-reversal|render-before-callback|callback-order) ([0-9]{1,6}|invalid-clock)', value)
            if match:
                delta = match[4] + ' us' if match[4].isdigit() else match[4]
                yield f'L01 {match[1]} {match[2]} {match[3]}: {delta}'
            continue
        if annotation.get('type') != 'l01-check':
            continue
        code, separator, identifier = value.partition(':')
        if code in L01_CHECKS and (not separator or identifier in fixture_ids):
            yield 'L01 evidence check: ' + value


def playwright_failure(result, include_p2_timings=False):
    messages = [ANSI.sub('', error['message']) for error in result.get('errors', [])
                if isinstance(error.get('message'), str)]
    if result.get('status') == 'timedOut':
        yield 'Playwright test timeout'
    duration = result.get('duration')
    if type(duration) is int and 0 <= duration <= 600_000:
        yield f'Playwright attempt duration: {duration} ms'
    if any(re.search(r'Timeout(?:Error:)? \d+ms exceeded|Timed out \d+ms waiting', message) for message in messages):
        yield 'Playwright action or assertion timeout'
    for message in messages:
        if match := PLAYWRIGHT_ASSERTION.search(message):
            yield 'Playwright assertion: ' + match[1]
            if include_p2_timings and (timing := P2_TIMING.match(message)):
                comparison = timing[1] or ''
                yield f'P2 timing in ms: expected {comparison}{timing[2]}, received {timing[3]}'
            break
        if match := PLAYWRIGHT_ACTION.match(message):
            yield 'Playwright action: ' + match[1]
            break
    errors = result.get('errors', [])
    for location in [result.get('errorLocation'), *(error.get('location') for error in errors)]:
        if not isinstance(location, dict):
            continue
        file, line = location.get('file'), location.get('line')
        if not isinstance(file, str) or type(line) is not int or not 1 <= line <= 9999:
            continue
        match = PLAYWRIGHT_TEST_FILE.search(file.replace('\\', '/'))
        if match and '..' not in Path(match[1]).parts and (WEB_ROOT / match[1]).is_file():
            yield f'Assertion at web/{match[1]}:{line}'
            break


def feature_browser_failure(test, result):
    annotations = result.get('annotations', []) or test.get('annotations', [])
    for annotation in annotations:
        phase = annotation.get('description')
        if annotation.get('type') == 'feature-phase' and phase in FEATURE_BROWSER_PHASES:
            yield 'Feature phase: ' + phase
            if phase == 'narrow-room' and (geometry := narrow_feature_geometry(annotations)):
                yield geometry
            break
    yield from playwright_failure(result)


def browser_diagnostics(source, name):
    path = browser_report_path(source, name)
    if not path or not path.is_file():
        return playable_startup_diagnostics(source, name)
    try:
        report = json.loads(path.read_text(errors='replace'))
    except json.JSONDecodeError:
        return ['Playwright report incomplete']
    if not isinstance(report, dict):
        return ['Playwright report incomplete']
    manifest_key = 'browser-components' if name == 'l01-browser' else name
    cases = json.loads(CASE_MANIFEST.read_text())['checks'].get(manifest_key, [])
    known = set(cases)
    roots = {
        'l01-browser': ('tests/component/l01',),
        'smoothness': ('tests/smoothness',),
    }.get(name, ('tests/component', 'tests'))

    listed_cases = Counter()

    def failures(suites, parents=()):
        for suite in suites:
            prefix = (*parents, suite['title'])
            for spec in suite.get('specs', []):
                relative = spec.get('file', '')
                line = spec.get('line')
                if (not re.fullmatch(r'(?:[A-Za-z0-9_.-]+/)*[A-Za-z0-9_.-]+\.spec\.ts', relative)
                        or '..' in Path(relative).parts or type(line) is not int or line < 1):
                    continue
                for root in roots:
                    if (WEB_ROOT / root / relative).is_file():
                        location = f'{root}/{relative}:{line}'
                        break
                else:
                    continue
                for test in spec.get('tests', []):
                    title = ' / '.join((*prefix, spec['title'], test.get('projectName', ''))).rstrip(' /')
                    listed_cases[title] += 1
                    status = test.get('status')
                    if status in ('unexpected', 'flaky', 'skipped'):
                        yield f'{location}: {status}' + (f' — {title}' if title in known else '')
                        if name == 'browser-items-friend-invites':
                            for result in test.get('results', []):
                                yield from feature_browser_failure(test, result)
                        elif name.startswith('browser-'):
                            for result in test.get('results', []):
                                yield from playwright_failure(
                                    result, include_p2_timings=name == 'browser-p2' and title in known
                                )
                        if title in known and relative.endswith('l01-movement-lab.spec.ts'):
                            for result in test.get('results', []):
                                yield from l01_check_diagnostics(result, test)
                        if name == 'l01-browser':
                            for result in test.get('results', []):
                                if result.get('status') == 'timedOut':
                                    yield 'L01 test timeout'
                                for error in result.get('errors', []):
                                    message = error.get('message', '')
                                    if 'native input clock calibration exceeded the fixed budget' in message:
                                        yield 'L01 native clock calibration exceeded its budget'
                                    if 'L01 lab did not accept WebSocket clients' in message:
                                        yield 'L01 lab WebSocket startup timeout'
                                    if 'L01 behavioural implementation is absent (exit ' in message:
                                        yield 'L01 Go lab exited during startup'
                                    if 'data-l01-status' in message:
                                        yield 'L01 browser did not reach the expected phase'
            yield from failures(suite.get('suites', []), prefix)

    result = []
    global_errors = report.get('errors', [])
    if global_errors:
        result.append(f'Playwright global errors: {len(global_errors)}')
        for error in global_errors:
            message = error.get('message', '') if isinstance(error, dict) else ''
            if re.search(r'Timed out waiting .* from config\.webServer', message):
                result.append('Playwright webServer startup timeout')
            if re.search(r'Process from config\.webServer was not able to start', message):
                result.append('Playwright webServer startup failure')
            if re.search(r"browserType\.launch: Executable doesn't exist", message):
                result.append('Playwright browser executable missing')
    result.extend(failures(report.get('suites', [])))
    if name.startswith('browser-') and not result:
        missing = Counter(cases) - listed_cases
        result.extend(f'Required case missing: {title}' for title in missing)
    return result[:40]


SMOOTHNESS_PHASES = frozenset({
    'setup', 'client-unit', 'server-vet', 'server-race', 'build', 'database', 'schema',
    'offline-activation', 'application', 'container', 'image', 'image-identity',
    'bots-container', 'bots-image', 'address', 'browser', 'browser-report',
    'archive-before', 'archive-before-validation', 'restart', 'ready-after-restart',
    'address-after-restart', 'archive-after', 'archive-after-validation', 'metrics-http',
    'archive-summary', 'replay-report', 'source-verification', 'cleanup',
})
SMOOTHNESS_FAILURE_KINDS = frozenset({'validation', 'command', 'timeout', 'http', 'connection', 'invalid-json', 'io'})
SMOOTHNESS_COUNTS = ('browser_cases', 'stored_records_before_restart', 'stored_records_after_restart',
                     'cohorts', 'traces', 'server_windows', 'traces_replayed')


def smoothness_diagnostics(source):
    path = source / 'smoothness/receipt.json'
    if not path.is_file():
        return ['Smoothness gate receipt missing']
    try:
        gate = json.loads(path.read_text())
    except (ValueError, OSError):
        return ['Smoothness gate receipt unreadable']
    if not isinstance(gate, dict):
        return ['Smoothness gate receipt unreadable']
    failure = gate.get('failure')
    if not isinstance(failure, dict):
        failure = {}
    phase, kind = failure.get('phase'), failure.get('kind')
    result = []
    if isinstance(phase, str) and (phase in SMOOTHNESS_PHASES or re.fullmatch(r'trace-replay-[0-9]{1,5}', phase)):
        kind = kind if isinstance(kind, str) and kind in SMOOTHNESS_FAILURE_KINDS else 'unknown'
        status = failure.get('http_status')
        status_label = f' {status}' if kind == 'http' and type(status) is int and 100 <= status <= 599 else ''
        result.append(f'Smoothness phase: {phase} ({kind}{status_label})')
    else:
        result.append('Smoothness failure phase unavailable')
    for step in gate.get('steps', []):
        name = step.get('name')
        if name == phase and (step.get('timed_out') or step.get('exit_code')):
            seconds = step.get('duration_seconds')
            if type(seconds) in (int, float) and 0 <= seconds <= 900:
                result.append(f'Failed command runtime: {seconds:.1f}s')
            break
    counts = [f'{key}={gate[key]}' for key in SMOOTHNESS_COUNTS
              if type(gate.get(key)) is int and 0 <= gate[key] <= 1_000_000]
    if counts:
        result.append('Smoothness counts: ' + ', '.join(counts))
    return result


def failure_details(source, name):
    if name in ('web-unit', 'web-typecheck', 'web-build'):
        return web_diagnostics(source, name)
    if name.startswith('browser-'):
        return browser_diagnostics(source, name)
    if name in ('go-lint', 'go-vet', 'compile', 'go-build-browser', 'go-vulnerability'):
        details = {}
        for suffix in ('.log', '-stderr.log'):
            path = source / (name + suffix)
            if not path.is_file():
                continue
            for line in path.read_text(errors='replace').splitlines():
                location = GO_LOCATION.fullmatch(line.strip())
                if location:
                    rule = LINTER_RULE.search(line)
                    details[location[1]] = rule[1] if rule else name
                if name == 'go-vulnerability':
                    for advisory in GO_VULNERABILITY.findall(line):
                        details[advisory] = 'Go vulnerability'
        return [f'{item} ({rule})' for item, rule in list(details.items())[:40]]
    if name in ('go-unit', 'go-integration', 'go-race'):
        details = set()
        assertions = {}
        with (source / (name + '.log')).open(errors='replace') as handle:
            for line in handle:
                try:
                    item = json.loads(line)
                except ValueError:
                    continue
                if not isinstance(item, dict):
                    continue
                package = item.get('Package', '')
                test = item.get('Test', '').split('/', 1)[0]
                if not GO_PACKAGE.fullmatch(package) or not re.fullmatch(r'(?:Test|Fuzz|Example)[0-9A-Za-z_]+', test):
                    continue
                key = package.removeprefix('github.com/Stasyamba/BombersOpensource/server/') + '::' + test
                if item.get('Action') == 'fail':
                    details.add(key)
                if item.get('Action') == 'output':
                    output = item.get('Output', '')
                    location = GO_ASSERTION.match(output)
                    if location:
                        sqlstate = SQLSTATE.search(output)
                        detail = location[1] + (f' SQLSTATE {sqlstate[1]}' if sqlstate else '')
                        assertions.setdefault(key, set()).add(detail)
        result = [key + (' (' + ', '.join(sorted(assertions[key])[:3]) + ')' if key in assertions else '')
                  for key in sorted(details)[:40]]
        if 'tests/contract/l01::TestIntegrationL01TwoBrowserAB' in details:
            result.extend(browser_diagnostics(source, 'l01-browser'))
        return result[:40]
    if name == 'smoothness':
        return (smoothness_diagnostics(source) + browser_diagnostics(source, name))[:40]
    return []


DISTRIBUTION_CASES = ('TestIntegrationDistributionProvidersShareMatch',
                      'TestIntegrationDistributionVerifiedProfilesAndPayments')


def distribution_integration(source):
    cases = dict.fromkeys(DISTRIBUTION_CASES, 'not run')
    path = source / 'go-integration.log'
    if not path.is_file():
        return cases
    with path.open(errors='replace') as handle:
        for line in handle:
            try:
                event = json.loads(line)
            except ValueError:
                continue
            if not isinstance(event, dict) or event.get('Package') != 'github.com/Stasyamba/BombersOpensource/server/internal/app/room':
                continue
            name, action = event.get('Test'), event.get('Action')
            if name not in DISTRIBUTION_CASES:
                continue
            if action in ('pass', 'fail', 'skip', 'run'):
                cases[name] = 'started without result' if action == 'run' else action
    return cases


def main():
    source, destination = map(Path, sys.argv[1:])
    path = source / 'receipt.json'
    receipt = json.loads(path.read_text()) if path.is_file() else {'status': 'NO_RECEIPT'}
    status = receipt.get('status')
    summary = {
        'status': status if status in ('PASS', 'FAIL') else 'NO_RECEIPT',
        'source_revision': os.environ['GITHUB_SHA'],
        'scope': receipt.get('scope', ''),
        'database_cleanup': receipt.get('database_cleanup') is True,
        'checks': [],
    }
    if receipt.get('source_revision') == summary['source_revision']:
        summary['acceptance_manifest_sha256'] = receipt['manifest_sha256']
    for check in receipt.get('checks', []):
        name = check.get('name', '')
        if not re.fullmatch(r'[a-z0-9-]+', name):
            continue
        clean = {key: check[key] for key in ('name', 'exit_code', 'timed_out', 'seconds')}
        counts = {key: check.get('cases', {}).get(key) for key in COUNTS}
        clean['counts'] = {key: value for key, value in counts.items() if type(value) is int}
        if check.get('validation_failed') is True:
            clean['validation_failed'] = True
        if clean['exit_code'] != 0 or clean.get('validation_failed'):
            clean['diagnostics'] = failure_details(source, name)
            for line in clean['diagnostics']:
                print(f'{name}: {line}')
        summary['checks'].append(clean)
    if summary['scope'] in ('go', 'server', 'full'):
        summary['distribution_integration'] = distribution_integration(source)
        for name, result in summary['distribution_integration'].items():
            print(f'{name}: {result}')
    destination.write_text(json.dumps(summary, indent=2) + '\n')
    step_summary = os.environ.get('GITHUB_STEP_SUMMARY')
    if step_summary:
        with open(step_summary, 'a') as handle:
            handle.write(f"## Quality gate — {summary['status']}\n\n")
            handle.write('| Check | Exit code | Seconds |\n| --- | ---: | ---: |\n')
            for check in summary['checks']:
                handle.write(f"| {check['name']} | {check['exit_code']} | {check['seconds']} |\n")
            for name, result in summary.get('distribution_integration', {}).items():
                handle.write(f"\n- `{name}` — {result}\n")

    if status == 'PASS' and receipt.get('source_revision') != summary['source_revision']:
        raise SystemExit('Quality receipt revision does not match the GitHub run')


if __name__ == '__main__':
    main()
