"""Executable acceptance contract for the future L02 report builder."""

from __future__ import annotations

import json
import subprocess
import sys
import unittest
from pathlib import Path


ROOT = Path(__file__).resolve().parents[3]
CLI = ROOT / "tools" / "acceptance" / "l02_acceptance_report.py"
FIXTURES = ROOT / "tests" / "fixtures" / "L02" / "v1"
PROVENANCE_FIELDS = (
    "command",
    "exit_code",
    "base_commit",
    "candidate_commit",
    "test_revision",
    "source_revision",
    "seed",
    "device",
    "parameters",
    "artifact_links",
)


class AcceptanceReportingContractTest(unittest.TestCase):
    maxDiff = None

    def assert_subset(self, expected: object, actual: object, path: str = "report") -> None:
        """Compare specified fixture values without reimplementing aggregation."""
        if isinstance(expected, dict):
            self.assertIsInstance(actual, dict, path)
            for key, value in expected.items():
                self.assertIn(key, actual, f"missing {path}.{key}")
                self.assert_subset(value, actual[key], f"{path}.{key}")
            return
        if isinstance(expected, list):
            self.assertEqual(expected, actual, path)
            return
        self.assertEqual(expected, actual, path)

    def assert_fixture_report(self, fixture_name: str, *, preserve_runs: bool = False) -> None:
        fixture_path = FIXTURES / fixture_name
        fixture = json.loads(fixture_path.read_text(encoding="utf-8"))
        process = subprocess.run(
            [sys.executable, str(CLI), "--input", str(fixture_path), "--format", "json"],
            cwd=ROOT,
            check=False,
            capture_output=True,
            text=True,
        )
        try:
            actual = json.loads(process.stdout)
        except json.JSONDecodeError as error:
            self.fail(f"{fixture_name}: CLI emitted invalid JSON: {error}; stderr={process.stderr!r}")

        if actual.get("error", {}).get("code") == "unimplemented":
            self.fail(
                f"{fixture_name}: explicit L02-C behavior stub is still unimplemented; "
                "this is the intentional RED result"
            )

        self.assertEqual(process.returncode, 0, f"{fixture_name}: stderr={process.stderr!r}; output={actual!r}")
        self.assert_subset(fixture["expected"]["report"], actual)
        if preserve_runs:
            self.assertEqual(len(fixture["evidence"]), len(actual["runs"]), fixture_name)
            for expected_run, actual_run in zip(fixture["evidence"], actual["runs"], strict=True):
                for field in PROVENANCE_FIELDS:
                    self.assertEqual(expected_run[field], actual_run[field], f"{fixture_name}: runs.{field}")

    def assert_fixture_markdown(self, fixture_name: str) -> None:
        fixture_path = FIXTURES / fixture_name
        fixture = json.loads(fixture_path.read_text(encoding="utf-8"))
        process = subprocess.run(
            [sys.executable, str(CLI), "--input", str(fixture_path), "--format", "markdown"],
            cwd=ROOT,
            check=False,
            capture_output=True,
            text=True,
        )
        try:
            error = json.loads(process.stdout).get("error", {}).get("code")
        except json.JSONDecodeError:
            error = None
        if error == "unimplemented":
            self.fail(
                f"{fixture_name}: explicit L02-C behavior stub is still unimplemented; "
                "this is the intentional RED result"
            )
        self.assertEqual(process.returncode, 0, f"{fixture_name}: stderr={process.stderr!r}")
        for fragment in fixture["expected"]["markdown_contains"]:
            self.assertIn(fragment, process.stdout, fixture_name)
        for row in fixture["expected"].get("markdown_provenance_rows", []):
            self.assertIn(row, process.stdout, fixture_name)

    def test_complete_evidence_merges_compatible_histograms(self) -> None:
        self.assert_fixture_report("complete-compatible-histograms.json", preserve_runs=True)

    def test_markdown_renders_compact_provenance_and_histogram(self) -> None:
        self.assert_fixture_markdown("complete-compatible-histograms.json")

    def test_zero_sample_is_incomplete(self) -> None:
        self.assert_fixture_report("zero-sample.json", preserve_runs=True)
        self.assert_fixture_markdown("zero-sample.json")

    def test_missing_required_leaf_case_is_incomplete(self) -> None:
        self.assert_fixture_report("missing-required-case.json")

    def test_incompatible_histogram_bounds_are_visible_and_invalid(self) -> None:
        self.assert_fixture_report("incompatible-histogram-bounds.json")

    def test_incompatible_histogram_units_are_visible_and_invalid(self) -> None:
        self.assert_fixture_report("incompatible-histogram-units.json")

    def test_command_failure_is_fail_and_preserves_provenance(self) -> None:
        self.assert_fixture_report("command-failure.json", preserve_runs=True)
        self.assert_fixture_markdown("command-failure.json")

    def test_required_fail_is_fail(self) -> None:
        self.assert_fixture_report("required-case-fail.json")

    def test_required_skip_is_incomplete(self) -> None:
        self.assert_fixture_report("required-case-skip.json")

    def test_required_na_is_incomplete(self) -> None:
        self.assert_fixture_report("required-case-na.json")

    def test_candidate_revision_mismatch_is_incomplete(self) -> None:
        self.assert_fixture_report("candidate-revision-mismatch.json")

    def test_test_revision_mismatch_is_incomplete(self) -> None:
        self.assert_fixture_report("test-revision-mismatch.json")

    def test_source_revision_mismatch_is_incomplete(self) -> None:
        self.assert_fixture_report("source-revision-mismatch.json")

    def test_missing_client_window_is_incomplete(self) -> None:
        self.assert_fixture_report("missing-client-window.json")

    def test_unknown_time_mapping_is_incomplete(self) -> None:
        self.assert_fixture_report("unknown-time-mapping.json")

    def test_incomplete_client_window_is_incomplete(self) -> None:
        self.assert_fixture_report("incomplete-client-window.json")

    def test_pending_ab_variant_waits_for_decision(self) -> None:
        self.assert_fixture_report("pending-ab-variant.json", preserve_runs=True)
        self.assert_fixture_markdown("pending-ab-variant.json")

    def test_pending_numeric_threshold_waits_for_decision(self) -> None:
        self.assert_fixture_report("pending-numeric-threshold.json")

    def test_replayed_run_id_is_not_double_counted(self) -> None:
        self.assert_fixture_report("replayed-run-id.json")

    def test_missing_provenance_is_invalid_and_not_normalized(self) -> None:
        self.assert_fixture_report("missing-provenance.json")

    def test_missing_command_is_invalid(self) -> None:
        self.assert_fixture_report("missing-provenance-command.json")

    def test_missing_exit_code_is_invalid(self) -> None:
        self.assert_fixture_report("missing-provenance-exit-code.json")

    def test_missing_base_commit_is_invalid(self) -> None:
        self.assert_fixture_report("missing-provenance-base-commit.json")

    def test_missing_candidate_commit_is_invalid(self) -> None:
        self.assert_fixture_report("missing-provenance-candidate-commit.json")

    def test_missing_test_revision_is_invalid(self) -> None:
        self.assert_fixture_report("missing-provenance-test-revision.json")

    def test_missing_source_revision_is_invalid(self) -> None:
        self.assert_fixture_report("missing-provenance-source-revision.json")

    def test_missing_seed_is_invalid(self) -> None:
        self.assert_fixture_report("missing-provenance-seed.json")

    def test_missing_device_is_invalid(self) -> None:
        self.assert_fixture_report("missing-provenance-device.json")

    def test_missing_parameters_are_invalid(self) -> None:
        self.assert_fixture_report("missing-provenance-parameters.json")

    def test_missing_artifact_links_are_invalid(self) -> None:
        self.assert_fixture_report("missing-provenance-artifact-links.json")


if __name__ == "__main__":
    unittest.main()
