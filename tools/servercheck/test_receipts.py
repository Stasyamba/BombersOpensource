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

from run import browser_cases, capture, go_cases, go_inventory, require_cases, require_inventory, unit_cases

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
