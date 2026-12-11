"""Negative controls for the acceptance receipt, independent of game behavior."""
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import time
import unittest
from unittest.mock import patch

from ci_matrix import quality_matrix
from ci_summary import (distribution_integration, failure_details, feature_browser_failure,
                        l01_check_diagnostics, narrow_feature_geometry, playwright_failure)
from run import (BROWSER_SHARDS, ROOT, browser_cases, capture, executable, go_cases, go_inventory,
                 require_cases, require_inventory, required_playable_suites, unit_cases, validate_browser_shards)

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / 'smoothness'))
import gate


class ReceiptTests(unittest.TestCase):
    def setUp(self):
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        self.path = Path(self.directory.name) / 'result.json'

    def go(self, events):
        self.path.write_text('\n'.join(json.dumps(event) for event in events))
        return go_cases(self.path)

    def test_go_counts_leaf_cases_and_ignores_packages_without_tests(self):
        result = self.go([
            {'Package': 'empty', 'Action': 'skip'},
            {'Package': 'game', 'Test': 'TestWorld/a', 'Action': 'pass'},
            {'Package': 'game', 'Test': 'TestWorld/b', 'Action': 'pass'},
            {'Package': 'game', 'Test': 'TestWorld', 'Action': 'pass'},
            {'Package': 'game', 'Action': 'pass'},
        ])
        self.assertEqual(result['passed_leaf'], 2)

    def test_go_rejects_empty_skipped_and_failed_sets(self):
        passed = {'Package': 'game', 'Test': 'TestWorld', 'Action': 'pass'}
        for events in [[], [passed, {'Package': 'other', 'Action': 'fail'}],
                       [passed, {'Package': 'game', 'Test': 'TestFault', 'Action': 'skip'}]]:
            with self.subTest(events=events), self.assertRaises(RuntimeError):
                self.go(events)

    def test_browser_rejects_truncated_set_and_global_failure(self):
        for report in [{'stats': {'expected': 1}}, {'stats': {'expected': 2}, 'errors': ['teardown failed']},
                       {'stats': {'expected': 2, 'flaky': 1}}, {'stats': {'expected': 2, 'skipped': 1}}]:
            self.path.write_text(json.dumps(report))
            with self.subTest(report=report), self.assertRaises(RuntimeError):
                browser_cases(self.path, 2)
        self.path.write_text(json.dumps({'stats': {'expected': 2}, 'errors': []}))
        self.assertEqual(browser_cases(self.path, 2)['passed'], 2)

    def test_playable_registry_rejects_missing_or_unrecorded_mandatory_suites(self):
        manifest = {'checks': {'browser-components': [], 'browser-quick': ['quick required test']}}
        quick = {'mode': 'bundled', 'ci_minimum': 2}
        diagnostics = {'test_match': 'playable/diagnostics.spec.ts'}
        self.assertEqual(required_playable_suites({'quick': quick, 'diagnostics': diagnostics}, manifest),
                         {'quick': 2})
        with self.assertRaisesRegex(RuntimeError, 'missing=.*quick'):
            required_playable_suites({'quick': {'mode': 'bundled'}}, manifest)
        with self.assertRaisesRegex(RuntimeError, 'extra=.*diagnostics'):
            required_playable_suites({'quick': quick, 'diagnostics': quick}, manifest)
        with self.assertRaisesRegex(RuntimeError, 'Invalid required playable suite'):
            required_playable_suites({'quick': {**quick, 'ci_minimum': 0}}, manifest)

    def test_browser_matrix_runs_every_registered_suite_once(self):
        suites = json.loads((ROOT / 'web/tests/playable/suites.json').read_text())
        manifest = json.loads((ROOT / 'tools/servercheck/manifest.json').read_text())
        matrix = quality_matrix(suites, manifest)
        self.assertEqual(len(matrix['include']), 7)
        self.assertEqual([job['scope'] for job in matrix['include'] if job['scope'].startswith('browser-')],
                         list(BROWSER_SHARDS))
        mandatory = required_playable_suites(suites, manifest)
        for shards in [{'only-part': ('components',)}, {'all-with-duplicate': ('components', *mandatory, 'quick')},
                       {**BROWSER_SHARDS, 'extra-empty-shard': ()}]:
            with self.subTest(shards=shards), self.assertRaisesRegex(RuntimeError, 'cover every required suite once'):
                validate_browser_shards(mandatory, shards)

    def test_unit_rejects_pending_even_when_exit_is_success(self):
        self.path.write_text(json.dumps({'success': True, 'numPassedTests': 239, 'numPendingTests': 1}))
        with self.assertRaises(RuntimeError):
            unit_cases(self.path)

    def test_manifest_allows_go_package_moves_but_rejects_missing_behavior(self):
        manifest = {'checks': {'go-unit': ['old/package::TestWorld/a', 'old/package::TestWorld/b']}}
        require_cases('go-unit', {'tests': ['new/package::TestWorld/a', 'new/package::TestWorld/b']}, manifest)
        with self.assertRaises(RuntimeError):
            require_cases('go-unit', {'tests': ['new/package::TestWorld/a', 'new/package::TestNew']}, manifest)

    def test_inventory_rejects_a_name_filter_that_omits_registered_integration(self):
        events = [{'Action': 'output', 'Package': 'game', 'Output': name + '\n'} for name in
                  ['TestIntegrationFirst', 'TestFinalReviewIntegration', 'FuzzInput', 'ExampleSnapshot', 'BenchmarkStep']]
        self.path.write_text('\n'.join(json.dumps(event) for event in events))
        inventory = go_inventory(self.path)
        self.assertEqual(len(inventory), 4)
        with self.assertRaises(RuntimeError):
            require_inventory(inventory, {'tests': ['game::TestIntegrationFirst']})
        require_inventory(inventory, {'tests': ['game::TestIntegrationFirst', 'game::TestFinalReviewIntegration',
                                              'game::FuzzInput/seed#0', 'game::ExampleSnapshot']})

    def test_executable_preserves_dispatch_symlink(self):
        directory = Path(self.directory.name)
        wrapper = directory / 'pg_wrapper'
        wrapper.write_text('#!/bin/sh\nprintf "%s\\n" "${0##*/}"\n')
        wrapper.chmod(0o700)
        alias = directory / 'psql'
        alias.symlink_to(wrapper)
        with patch.dict(os.environ, {'PATH': str(directory)}):
            located = executable('psql')
        self.assertEqual(subprocess.check_output([located], text=True).strip(), 'psql')

    def test_web_failure_summary_excludes_auth_and_secret_payloads(self):
        source = self.path.parent
        file = 'tests/component/f02/bootstrap.release.test.ts'
        title = 'F02 release contracts F02-K03: excludes server and test sentinels from a production bundle'
        (source / 'web-unit.json').write_text(json.dumps({'testResults': [{
            'name': '/home/runner/web/' + file,
            'status': 'failed',
            'assertionResults': [
                {'status': 'failed', 'fullName': title, 'failureMessages': [
                    'AssertionError: Authorization: Bearer UNPREFIXED_AUTH_VALUE\n'
                    'npm error command failed PASSWORD="QUOTED MULTIWORD SECRET"\n'
                    'F02_SERVER_SECRET=F02_FIXTURE_VALUE\n'
                    'npm error code ERESOLVE\n'
                    'npm error code UNRECOGNIZED_TOKEN_VALUE',
                ]},
                {'status': 'failed', 'fullName': 'credential disguised as an unregistered test title',
                 'failureMessages': ['Authorization: Basic ANOTHER_SECRET']},
            ],
        }]}))
        self.assertEqual(failure_details(source, 'web-unit'),
                         [f'{file}: {title}', 'npm ERESOLVE', f'{file}: assertion #2'])

    def test_web_build_failure_summary_keeps_location_and_error_code_only(self):
        source = self.path.parent
        (source / 'web-build-stderr.log').write_text(
            'src/main.tsx(20,4): error TS2322: Authorization: Bearer RAW_TOKEN\n'
            'src/nonexistent.tsx(1,2): error TS1234: F02_SERVER_SECRET=secret\n'
            'error during build: arbitrary raw text\n')
        self.assertEqual(failure_details(source, 'web-build'), ['src/main.tsx:20:4 TS2322', 'Vite build error'])

        (source / 'web-unit.json').write_text('{"interrupted":')
        (source / 'web-unit-stderr.log').write_text('npm error code E404\n' +
                                                   'Authorization: Bearer TOKEN_FROM_TRUNCATED_SUITE\n')
        self.assertEqual(failure_details(source, 'web-unit'), ['npm E404'])

    def test_browser_failure_summary_keeps_only_verified_source_location(self):
        source = self.path.parent
        (source / 'components.json').write_text(json.dumps({
            'errors': [{'message': 'Authorization: Bearer RAW_GLOBAL_SECRET'}],
            'suites': [{'title': 'fake suite title', 'specs': [{
                'title': 'F02_SERVER_SECRET=PRIVATE_TEST_TITLE', 'file': 'f02/bootstrap.smoke.spec.ts', 'line': 32,
                'tests': [{'status': 'unexpected', 'results': [{'error': {'message': 'RAW_ASSERTION'}}]}],
            }]}],
        }))
        self.assertEqual(failure_details(source, 'browser-components'),
                         ['Playwright global errors: 1', 'tests/component/f02/bootstrap.smoke.spec.ts:32: unexpected'])

    def test_browser_summary_reports_safe_matcher_and_helper_coordinates(self):
        source = self.path.parent
        (source / 'components.json').write_text(json.dumps({
            'suites': [{'title': 'f02/bootstrap.smoke.spec.ts', 'specs': [{
                'title': 'credential disguised as a test title', 'file': 'f02/bootstrap.smoke.spec.ts', 'line': 32,
                'tests': [{'status': 'unexpected', 'results': [{
                    'errorLocation': {'file': '/runner/web/tests/playable/ui-helpers.ts', 'line': 6},
                    'errors': [{'message': 'Error: expect(locator).toHaveText(expected) failed\n'
                                          'Timeout: Timed out 5000ms waiting SECRET_TEXT\n'
                                          'Received: Authorization: Bearer RAW_TOKEN'}],
                }]}],
            }]}],
        }))
        self.assertEqual(failure_details(source, 'browser-components'), [
            'tests/component/f02/bootstrap.smoke.spec.ts:32: unexpected',
            'Playwright action or assertion timeout',
            'Playwright assertion: toHaveText',
            'Assertion at web/tests/playable/ui-helpers.ts:6',
        ])

    def test_p2_timing_summary_only_exposes_marked_numeric_metrics(self):
        def summary(label, matcher, expected, received, include=True):
            lines = f'Error: {label}\n\nexpect(received).{matcher}(expected)\n\nExpected: {expected}\nReceived:   {received}'
            return list(playwright_failure({'errors': [{'message': lines}]}, include_p2_timings=include))

        for label, matcher, expected, received in [
            ('P2 first render timing', 'toBeLessThan', '< 200', '231.5'),
            ('P2 confirmation delay timing', 'toBeGreaterThanOrEqual', '>= 199', '197.2'),
            ('P2 confirmation delay timing', 'toBeCloseTo', '200', '239.5'),
        ]:
            with self.subTest(matcher=matcher):
                self.assertEqual(summary(label, matcher, expected, received), [
                    f'Playwright assertion: {matcher}', f'P2 timing in ms: expected {expected}, received {received}',
                ])
                self.assertEqual(summary(label, matcher, expected, received, include=False), [f'Playwright assertion: {matcher}'])

        for label, received in [
            ('P2 first render timing', '231.5 Authorization: Bearer RAW_TOKEN'),
            ('P2 first render timing', '\"1234\"'),
            ('P2 first render timing', '123456789'),
            ('P2 first render timing', 'Infinity'),
            ('Inventory profile identifier', '231.5'),
        ]:
            with self.subTest(label=label, received=received):
                self.assertEqual(summary(label, 'toBeLessThan', '< 200', received), ['Playwright assertion: toBeLessThan'])

    def test_l01_summary_keeps_only_registered_evidence_checks_and_fixture_ids(self):
        annotations = [{'type': 'l01-check', 'description': code} for code in (
            'input-raf-channel', 'constant-rtt-native-causality:c-reverse-left',
            'input-rebase-replay:constant-start-right', 'delivery-delay:RAW_TOKEN', 'RAW_CODE',
            'delivery-delay:c-reverse-left\nAuthorization: Bearer RAW_TOKEN',
        )]
        annotations.extend({'type': 'l01-native-offset', 'description': offset} for offset in (
            'c-reverse-left 169.60', 'c-reverse-left -31.10',
            'c-reverse-left 31.10 RAW_TOKEN', 'c-unregistered 31.10', 'c-turn-down 123456789.00',
        ))
        annotations.extend({'type': 'l01-frame-clock', 'description': clock} for clock in (
            'hero-b interpolate timeline-mismatch 200', 'hero-a correction frame-reversal 131',
            'hero-a prediction render-before-callback 12', 'hero-b recovery callback-order 15',
            'hero-a hold timeline-mismatch invalid-clock', 'hero-a interpolate timeline-mismatch 220 RAW_TOKEN',
            'hero-c hold timeline-mismatch 110', 'hero-b unknown-mode timeline-mismatch 200', 'hero-a hold timeline-mismatch 123456789',
        ))
        self.assertEqual(list(l01_check_diagnostics({'annotations': annotations}, {})), [
            'L01 evidence check: input-raf-channel',
            'L01 evidence check: constant-rtt-native-causality:c-reverse-left',
            'L01 evidence check: input-rebase-replay:constant-start-right',
            'L01 native input c-reverse-left: offset 169.60 ms',
            'L01 native input c-reverse-left: offset -31.10 ms',
            'L01 hero-b interpolate timeline-mismatch: 200 us',
            'L01 hero-a correction frame-reversal: 131 us',
            'L01 hero-a prediction render-before-callback: 12 us',
            'L01 hero-b recovery callback-order: 15 us',
            'L01 hero-a hold timeline-mismatch: invalid-clock',
        ])

    def test_playwright_summary_reports_bounded_numeric_attempt_duration(self):
        self.assertEqual(list(playwright_failure({'status': 'timedOut', 'duration': 90_001})), [
            'Playwright test timeout', 'Playwright attempt duration: 90001 ms',
        ])
        for duration in ('RAW_TOKEN', -1, 600_001, True):
            self.assertEqual(list(playwright_failure({'duration': duration})), [])

    def test_feature_browser_summary_keeps_only_public_phase_and_source_line(self):
        test = {'annotations': [{'type': 'feature-phase', 'description': 'RAW_TOKEN'}]}
        result = {
            'status': 'timedOut',
            'annotations': [{'type': 'feature-phase', 'description': 'guest-preview-after-refresh'}],
            'errorLocation': {'file': '/private/credentials/RAW_TOKEN', 'line': 1, 'column': 1},
            'errors': [{
                'message': 'TimeoutError: Timeout 30000ms exceeded. invite_token=RAW_TOKEN',
                'location': {'file': '/runner/web/tests/playable/items-friend-invites.spec.ts', 'line': 62, 'column': 20},
            }],
        }
        self.assertEqual(list(feature_browser_failure(test, result)), [
            'Feature phase: guest-preview-after-refresh',
            'Playwright test timeout',
            'Playwright action or assertion timeout',
            'Assertion at web/tests/playable/items-friend-invites.spec.ts:62',
        ])

    def test_narrow_geometry_excludes_unregistered_fields_and_non_numeric_values(self):
        geometry = {
            'viewport': 333, 'body': 320, 'documentScroll': 333, 'headerRight': 304,
            'profileRight': 333, 'roomRight': 304, 'rosterRight': 304, 'footerRight': 304,
            'invite_token': 'RAW_TOKEN',
        }
        annotation = {'type': 'feature-narrow-geometry', 'description': json.dumps(geometry)}
        report = narrow_feature_geometry([annotation])
        self.assertIn('profileRight=333', report)
        self.assertNotIn('RAW_TOKEN', report)
        geometry['profileRight'] = 'RAW_TOKEN'
        annotation['description'] = json.dumps(geometry)
        self.assertIsNone(narrow_feature_geometry([annotation]))

    def test_playable_startup_summary_keeps_only_allowed_stage(self):
        source = self.path.parent
        (source / 'browser-api-stderr.log').write_text(
            'Authorization: Bearer DO_NOT_PUBLISH_THE_TOKEN\n'
            'Playable startup failure: offline-activation\n'
            'Playable startup failure: unexpected-payload\n')
        self.assertEqual(failure_details(source, 'browser-api'), ['Playable startup failure: offline-activation'])

    def test_browser_build_diagnostics_keep_only_go_location(self):
        source = self.path.parent
        (source / 'go-build-browser-stderr.log').write_text(
            'internal/playable/main.go:30:5: internal compiler message could include private paths\n')
        self.assertEqual(failure_details(source, 'go-build-browser'),
                         ['internal/playable/main.go:30:5 (go-build-browser)'])

    def test_l01_diagnostics_report_safe_nested_error_categories(self):
        source = self.path.parent
        (source / 'go-integration.log').write_text(json.dumps({
            'Package': 'github.com/Stasyamba/BombersOpensource/server/tests/contract/l01',
            'Test': 'TestIntegrationL01TwoBrowserAB', 'Action': 'fail',
        }))
        (source / 'l01-browser.json').write_text(json.dumps({
            'suites': [{'title': 'l01-movement-lab.spec.ts', 'specs': [{
                'title': 'synthetic unsupported test title', 'file': 'l01-movement-lab.spec.ts', 'line': 48,
                'tests': [{'status': 'unexpected', 'results': [{'status': 'failed', 'errors': [{
                    'message': 'native input clock calibration exceeded the fixed budget: SECRET',
                }]}]}],
            }]}],
        }))
        self.assertEqual(failure_details(source, 'go-integration'), [
            'tests/contract/l01::TestIntegrationL01TwoBrowserAB',
            'tests/component/l01/l01-movement-lab.spec.ts:48: unexpected',
            'L01 native clock calibration exceeded its budget',
        ])

    def test_timeout_retains_logs_and_stops_descendant_that_ignores_term(self):
        heartbeat = Path(self.directory.name) / 'heartbeat'
        child = ("import signal,time; from pathlib import Path; "
                 "signal.signal(signal.SIGTERM, signal.SIG_IGN); "
                 f"p=Path({str(heartbeat)!r}); "
                 "\nwhile True: p.write_text(str(time.monotonic_ns())); time.sleep(.01)")
        parent = ("import subprocess,sys,time; "
                  f"subprocess.Popen([sys.executable,'-c',{child!r}], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL); "
                  "print('owned child launched',flush=True); time.sleep(30)")
        code, stdout, _, timed_out = capture([sys.executable, '-c', parent], self.directory.name, os.environ, 2, grace=.2)
        self.assertTrue(timed_out)
        self.assertNotEqual(code, 0)
        self.assertIn('owned child launched', stdout)
        value = heartbeat.read_text()
        time.sleep(.1)
        self.assertEqual(heartbeat.read_text(), value, 'grandchild kept running after timeout cleanup')

    def test_screenshot_failure_preserves_completed_browser_observation(self):
        helper = Path(__file__).resolve().parents[1] / 'loadlab/browser-artifacts.mjs'
        script = """
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';
const { saveBrowserObservation } = await import(pathToFileURL(process.argv[1]));
const output = process.argv[2];
const report = { quality: { samples_complete: true }, pages: [{ snapshots: 600, events: [1, 2, 3] }] };
await assert.rejects(saveBrowserObservation(output, report, async () => {
  assert.deepEqual(JSON.parse(await readFile(output, 'utf8')), report);
  throw new Error('forced screenshot failure');
}), /forced screenshot failure/);
assert.deepEqual(JSON.parse(await readFile(output, 'utf8')), { ...report, artifact_error: 'forced screenshot failure' });
"""
        result = subprocess.run(['node', '--input-type=module', '-e', script, str(helper), str(self.path)],
                                capture_output=True, text=True, timeout=10)
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_distribution_integration_summary_publishes_only_named_statuses(self):
        source = self.path.parent
        path = source / 'go-integration.log'
        crossplay, payments = distribution_integration(source)
        self.assertEqual(distribution_integration(source), {crossplay: 'not run', payments: 'not run'})
        path.write_text('\n'.join(json.dumps({
            'Test': name, 'Action': action,
            'Package': 'github.com/Stasyamba/BombersOpensource/server/internal/app/room',
            'Output': 'PAYMENT_RAW_PROOF',
        }) for name, action in [(crossplay, 'run'), (crossplay, 'pass'), (payments, 'run'),
                                ('private_unrelated_case', 'fail'), (payments + '/part', 'fail')]))
        self.assertEqual(distribution_integration(source), {crossplay: 'pass', payments: 'started without result'})

    def test_smoothness_failure_summary_keeps_only_phase_and_numeric_evidence(self):
        source = self.path.parent
        inner = source / 'smoothness'
        inner.mkdir()
        self.assertEqual(failure_details(source, 'smoothness'), ['Smoothness gate receipt missing'])
        receipt = inner / 'receipt.json'
        receipt.write_text(json.dumps({
            'error': 'Bearer RAW_TOKEN', 'cleanup_error': '/private/RAW_PATH',
            'failure': {'phase': 'metrics-http', 'kind': 'http', 'http_status': 503},
            'stored_records_before_restart': 18, 'stored_records_after_restart': 33,
            'cohorts': 'RAW_TOKEN',
        }))
        self.assertEqual(failure_details(source, 'smoothness'), [
            'Smoothness phase: metrics-http (http 503)',
            'Smoothness counts: stored_records_before_restart=18, stored_records_after_restart=33',
        ])
        receipt.write_text(json.dumps({'failure': {'phase': 'raw-secret', 'kind': 'raw-token'}}))
        self.assertEqual(failure_details(source, 'smoothness'), ['Smoothness failure phase unavailable'])

    def test_smoothness_fingerprint_includes_content_fixtures_and_tools(self):
        root = Path(self.directory.name)
        subprocess.run(['git', 'init', '-q', str(root)], check=True)
        subprocess.run(['git', '-c', 'user.name=Test', '-c', 'user.email=test@example.invalid',
                        'commit', '-q', '--allow-empty', '-m', 'fixture'], cwd=root, check=True)
        with patch('servercheck.run.ROOT', root):
            before = gate.source_version()
            for name in ('content/map.json', 'tests/fixtures/world.json', 'tools/check.py'):
                path = root / name
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_text('first')
                added = gate.source_version()
                self.assertNotEqual(before, added, name)
                path.write_text('second')
                self.assertNotEqual(added, gate.source_version(), name)
                path.unlink()
                self.assertEqual(before, gate.source_version())

    def test_smoothness_termination_cleans_owned_project_after_log_timeout(self):
        root = Path(self.directory.name)
        executable = root / 'fake-tool'
        executable.write_text(f'#!{sys.executable}\n' + """
import os, sys, time
from pathlib import Path
name = Path(sys.argv[0]).name
if name == 'npm' and 'config' in sys.argv:
    print('null')
if name == 'docker':
    env_file = Path(sys.argv[sys.argv.index('--env-file') + 1])
    project = next(line for line in env_file.read_text().splitlines() if line.startswith('COMPOSE_PROJECT_NAME='))
    marker = Path(os.environ['GATE_TEST_MARKER'])
    if 'up' in sys.argv and 'app' in sys.argv:
        assert 'bots' in sys.argv
        marker.write_text(project)
        time.sleep(60)
    if 'logs' in sys.argv:
        print('log command started', flush=True)
        time.sleep(60)
    if 'down' in sys.argv:
        assert '--volumes' in sys.argv and '--remove-orphans' in sys.argv
        marker.with_suffix('.removed').write_text(project)
""")
        executable.chmod(0o700)
        for name in ('docker', 'npm', 'go'):
            (root / name).symlink_to(executable)
        marker = root / 'started'
        output = root / 'output'
        # Exercise the real signal/child-process/receipt path. Only external
        # tools are fakes; shorten the log timeout so this failure is bounded.
        launcher = """
import runpy, sys
sys.path[:0] = [sys.argv[1], sys.argv[2]]
import servercheck.run as checks
capture = checks.capture
def short_logs(command, cwd, env, timeout, grace=5):
    return capture(command, cwd, env, .2 if 'logs' in command else timeout, grace=.2)
checks.capture = short_logs
sys.argv = [sys.argv[3], '--output', sys.argv[4]]
runpy.run_path(sys.argv[0], run_name='__main__')
"""
        tools = Path(__file__).resolve().parents[1]
        process = subprocess.Popen([sys.executable, '-c', launcher, str(tools), str(tools/'smoothness'),
                                    str(tools/'smoothness/gate.py'), str(output)],
                                   env={**os.environ, 'PATH': str(root)+os.pathsep+os.environ['PATH'],
                                        'GATE_TEST_MARKER': str(marker)},
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        try:
            deadline = time.monotonic() + 10
            while not marker.exists() and process.poll() is None and time.monotonic() < deadline:
                time.sleep(.02)
            self.assertTrue(marker.exists(), 'fake application did not start')
            process.send_signal(signal.SIGTERM)
            stdout, stderr = process.communicate(timeout=10)
        finally:
            if process.poll() is None:
                process.kill()
                process.communicate(timeout=5)
        self.assertNotEqual(process.returncode, 0, stdout + stderr)
        receipt = json.loads((output/'receipt.json').read_text())
        self.assertEqual(receipt['status'], 'FAIL')
        self.assertIn('interrupted by signal', receipt['error'])
        self.assertIn('timed out', receipt['application_logs_error'])
        self.assertTrue(receipt['owned_project_removed'])
        self.assertEqual(marker.read_text(), marker.with_suffix('.removed').read_text())
        self.assertIn('log command started', (output/'application-logs.log').read_text())


if __name__ == '__main__':
    unittest.main()
