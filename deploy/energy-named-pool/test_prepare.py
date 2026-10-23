"""Fail-closed package regression without Docker, network or database."""
import contextlib
import io
import os
from pathlib import Path
import shlex
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch

import prepare


class MissingExactImage(unittest.TestCase):
    def test_every_entry_point_refuses_missing_image_before_mutation(self):
        with tempfile.TemporaryDirectory(prefix='energy-package-missing-') as tmp:
            root = Path(tmp)
            environment = root/'operator.env'
            environment.write_text('BOMBERS_BIND=127.0.0.1\nBOMBERS_PORT=0\n')
            output = root/'package'
            args = ['prepare.py', '--candidate-app-image', 'sha256:'+'1'*64,
                    '--candidate-bots-image', 'sha256:'+'2'*64,
                    '--env-file', str(environment), '--project', 'energy-owned-test',
                    '--output', str(output)]
            # Only SCM metadata is substituted; generation uses real code and
            # accepted manifest. Runtime commands execute a missing-image fake.
            with patch.object(sys, 'argv', args), patch.object(prepare.subprocess, 'check_output',
                    side_effect=['b23195c1f402c86811d652c7616c83bcc099dff2', '']), contextlib.redirect_stdout(io.StringIO()):
                prepare.main()
            calls = root/'docker-calls'
            docker = root/'docker'
            docker.write_text('#!/bin/sh\nprintf \'%s\\n\' "$*" >> ' + shlex.quote(str(calls))+'\nexit 1\n')
            docker.chmod(0o700)
            cases = {'inspect.sh': [], 'schema.sh': [], 'stop.sh': [], 'start.sh': [],
                     'activate.sh': ['0', 'a'*64], 'rollback-195b.sh': ['1'], 'forward.sh': ['2']}
            for name, arguments in cases.items():
                with self.subTest(script=name):
                    run = subprocess.run(['sh', str(output/name), *arguments],
                                         env={**os.environ, 'PATH': str(root)+os.pathsep+os.environ['PATH']},
                                         capture_output=True, text=True)
                    self.assertNotEqual(run.returncode, 0)
                    self.assertIn('exact local image is missing', run.stderr)
            commands = calls.read_text().splitlines()
            self.assertEqual(len(commands), len(cases))
            self.assertTrue(all(c.startswith('image inspect sha256:') for c in commands), commands)
            # No compose/stop/run/build/pull command reached the fake Docker.


if __name__ == '__main__':
    unittest.main()
