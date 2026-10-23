#!/usr/bin/env python3
"""Validate L02 evidence and render a compact deterministic report.

Command strings in evidence are provenance only. This CLI never executes them.
"""

from __future__ import annotations

import argparse
import json
import math
import re
import sys
from collections import defaultdict
from pathlib import Path
from typing import Any


EVIDENCE_SCHEMA = "bombers.acceptance-evidence/v1"
REPORT_SCHEMA = "bombers.acceptance-report/v1"
SHA_RE = re.compile(r"^[0-9a-fA-F]{40}$")
PROVENANCE_FIELDS = (
    "command", "exit_code", "base_commit", "candidate_commit", "test_revision",
    "source_revision", "seed", "device", "parameters", "artifact_links",
)
CASE_STATUSES = {"PASS", "FAIL", "SKIP", "N/A"}


def compact_json(value: Any) -> str:
    return json.dumps(value, ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def markdown_cell(value: str) -> str:
    """Keep supplied text in one Markdown table cell without changing JSON provenance."""
    return (
        value.replace("\r\n", "\n").replace("\r", "\n")
        .replace("&", "&amp;").replace("<", "&lt;").replace(">", "&gt;")
        .replace("\\", "\\\\").replace("|", "\\|").replace("\n", "<br>")
    )


def is_int(value: Any) -> bool:
    return isinstance(value, int) and not isinstance(value, bool)


def is_number(value: Any) -> bool:
    if is_int(value):
        try:
            return math.isfinite(float(value))
        except OverflowError:
            return False
    return isinstance(value, float) and math.isfinite(value)


def is_sha(value: Any) -> bool:
    return isinstance(value, str) and bool(SHA_RE.fullmatch(value))


def required_provenance_errors(run: Any) -> list[str]:
    """Return every absent or wrongly typed required provenance field."""
    if not isinstance(run, dict):
        return list(PROVENANCE_FIELDS)
    checks = {
        "command": lambda value: isinstance(value, str) and bool(value),
        "exit_code": is_int,
        "base_commit": is_sha,
        "candidate_commit": is_sha,
        "test_revision": is_sha,
        "source_revision": is_sha,
        "seed": lambda value: value is None or (isinstance(value, str) and value.isdecimal()),
        "device": lambda value: isinstance(value, dict),
        "parameters": lambda value: isinstance(value, dict),
        "artifact_links": lambda value: isinstance(value, list) and all(isinstance(item, str) for item in value),
    }
    return [field for field in PROVENANCE_FIELDS if field not in run or not checks[field](run[field])]


def run_id_of(run: Any, index: int) -> str:
    if isinstance(run, dict) and isinstance(run.get("run_id"), str):
        return run["run_id"]
    return f"<invalid-run-{index}>"


def valid_histogram(histogram: Any) -> bool:
    if not isinstance(histogram, dict):
        return False
    if not isinstance(histogram.get("name"), str) or not histogram["name"]:
        return False
    if not isinstance(histogram.get("unit"), str) or not histogram["unit"]:
        return False
    bounds, counts = histogram.get("bounds"), histogram.get("bucket_counts")
    if not isinstance(bounds, list) or not all(is_number(bound) for bound in bounds):
        return False
    if any(bounds[index] >= bounds[index + 1] for index in range(len(bounds) - 1)):
        return False
    if not isinstance(counts, list) or len(counts) != len(bounds) + 1:
        return False
    if any(not is_int(count) or count < 0 for count in counts):
        return False
    if not is_number(histogram.get("sum")):
        return False
    return histogram.get("max") is None or is_number(histogram["max"])


def valid_proposal(proposal: Any) -> bool:
    if not isinstance(proposal, dict) or proposal.get("kind") not in {"ab_variant", "numeric_threshold"}:
        return False
    if not isinstance(proposal.get("id"), str) or not proposal["id"]:
        return False
    if proposal.get("state") != "proposed" or "value" not in proposal:
        return False
    if proposal["kind"] == "ab_variant":
        return isinstance(proposal["value"], str) and bool(proposal["value"])
    return is_number(proposal["value"])


def run_structure_errors(run: dict[str, Any]) -> list[str]:
    errors: list[str] = []
    if not isinstance(run.get("run_id"), str) or not run["run_id"]:
        errors.append("run_id")
    cases = run.get("cases")
    if not isinstance(cases, list) or any(
        not isinstance(case, dict) or not isinstance(case.get("id"), str) or not case["id"]
        or case.get("status") not in CASE_STATUSES for case in cases
    ):
        errors.append("cases")
    coverage = run.get("coverage")
    if not isinstance(coverage, dict) or any(
        not is_int(coverage.get(field)) or coverage[field] < 0
        for field in ("client_windows", "unknown_time_mappings", "incomplete_client_windows")
    ):
        errors.append("coverage")
    if not isinstance(run.get("histograms"), list) or any(not valid_histogram(item) for item in run["histograms"]):
        errors.append("histograms")
    if not isinstance(run.get("decision_proposals"), list) or any(not valid_proposal(item) for item in run["decision_proposals"]):
        errors.append("decision_proposals")
    return errors


def normalize_run(run: dict[str, Any]) -> dict[str, Any]:
    """Copy all public evidence fields without inferring missing provenance."""
    return {
        "run_id": run["run_id"], "command": run["command"], "exit_code": run["exit_code"],
        "base_commit": run["base_commit"], "candidate_commit": run["candidate_commit"],
        "test_revision": run["test_revision"], "source_revision": run["source_revision"],
        "seed": run["seed"], "device": run["device"], "parameters": run["parameters"],
        "artifact_links": run["artifact_links"],
    }


def case_summary(required_ids: list[str], runs: list[dict[str, Any]]) -> tuple[dict[str, list[str]], list[str], bool]:
    statuses: dict[str, set[str]] = defaultdict(set)
    order: list[str] = []
    for run in runs:
        for case in run["cases"]:
            if case["id"] not in statuses:
                order.append(case["id"])
            statuses[case["id"]].add(case["status"])
    passed: list[str] = []
    failed: list[str] = []
    not_passed: list[str] = []
    blockers: list[str] = []
    has_failure = False
    for case_id in order:
        status = statuses[case_id]
        if "FAIL" in status:
            failed.append(case_id)
            has_failure = True
            blockers.append(("required_case_not_passed:" if case_id in required_ids else "case_failed:") + case_id)
        elif status == {"PASS"}:
            passed.append(case_id)
        else:
            not_passed.append(case_id)
            blockers.append(("required_case_not_passed:" if case_id in required_ids else "case_not_passed:") + case_id)
    for case_id in required_ids:
        if case_id not in statuses:
            not_passed.append(case_id)
            blockers.append(f"required_case_missing:{case_id}")
    return {"passed": passed, "failed": failed, "not_passed": not_passed}, blockers, has_failure


def summarize_coverage(required_windows: int, runs: list[dict[str, Any]]) -> tuple[dict[str, Any], list[str]]:
    received = sum(run["coverage"]["client_windows"] for run in runs)
    unknown = sum(run["coverage"]["unknown_time_mappings"] for run in runs)
    incomplete = sum(run["coverage"]["incomplete_client_windows"] for run in runs)
    complete = received >= required_windows and unknown == 0 and incomplete == 0
    blockers: list[str] = []
    if received < required_windows:
        blockers.append("client_windows_incomplete")
    if unknown:
        blockers.append("unknown_time_mappings")
    if incomplete:
        blockers.append("incomplete_client_windows")
    return {
        "required_client_windows": required_windows, "received_client_windows": received,
        "unknown_time_mappings": unknown, "incomplete_client_windows": incomplete, "complete": complete,
    }, blockers


def aggregate_histograms(runs: list[dict[str, Any]]) -> tuple[list[dict[str, Any]], list[dict[str, Any]], list[str]]:
    """Sum compatible buckets and preserve incompatible source series unmerged."""
    by_name: dict[str, list[tuple[str, dict[str, Any]]]] = defaultdict(list)
    for run in runs:
        for histogram in run["histograms"]:
            by_name[histogram["name"]].append((run["run_id"], histogram))
    merged: list[dict[str, Any]] = []
    incompatible: list[dict[str, Any]] = []
    blockers: list[str] = []
    for name, series in by_name.items():
        units = {histogram["unit"] for _, histogram in series}
        bounds = {tuple(histogram["bounds"]) for _, histogram in series}
        if len(units) > 1 or len(bounds) > 1:
            reason = "unit" if len(units) > 1 else "bounds"
            blockers.append(f"incompatible_histogram_{reason}:{name}")
            incompatible.append({
                "name": name, "reason": reason,
                "series": [{"run_id": run_id, "unit": histogram["unit"], "bounds": histogram["bounds"], "bucket_counts": histogram["bucket_counts"]} for run_id, histogram in series],
            })
            continue
        first = series[0][1]
        counts = [0] * len(first["bucket_counts"])
        total_sum: int | float = 0
        maximum: int | float | None = None
        any_zero = False
        for _, histogram in series:
            any_zero = any_zero or sum(histogram["bucket_counts"]) == 0
            counts = [left + right for left, right in zip(counts, histogram["bucket_counts"], strict=True)]
            total_sum += histogram["sum"]
            if histogram["max"] is not None:
                maximum = histogram["max"] if maximum is None else max(maximum, histogram["max"])
        if any_zero:
            blockers.append(f"zero_samples:{name}")
        if sum(counts) == 0:
            merged.append({"name": name, "bucket_counts": counts, "sample_count": 0})
        else:
            merged.append({
                "name": name, "unit": first["unit"], "bounds": first["bounds"], "bucket_counts": counts,
                "sum": total_sum, "max": maximum, "sample_count": sum(counts),
            })
    return merged, incompatible, blockers


def validate_document(document: Any) -> tuple[dict[str, Any] | None, list[str]]:
    if not isinstance(document, dict):
        return None, ["document"]
    errors: list[str] = []
    if document.get("schema_version") != EVIDENCE_SCHEMA:
        errors.append("schema_version")
    if not isinstance(document.get("task_id"), str) or not document["task_id"]:
        errors.append("task_id")
    required = document.get("required")
    if not isinstance(required, dict):
        errors.append("required")
    else:
        for field in ("candidate_commit", "test_revision", "source_revision"):
            if not is_sha(required.get(field)):
                errors.append(f"required.{field}")
        case_ids = required.get("case_ids")
        if not isinstance(case_ids, list) or not all(isinstance(case_id, str) and case_id for case_id in case_ids) or len(set(case_ids)) != len(case_ids):
            errors.append("required.case_ids")
        if not is_int(required.get("client_windows")) or required["client_windows"] < 0:
            errors.append("required.client_windows")
    if not isinstance(document.get("evidence"), list):
        errors.append("evidence")
    return (document, errors) if not errors else (None, errors)


def build_report(document: Any) -> dict[str, Any]:
    """Build a result exclusively from the supplied parsed document."""
    validated, document_errors = validate_document(document)
    if validated is None:
        return {
            "schema_version": REPORT_SCHEMA, "verdict": "INVALID_EVIDENCE",
            "blockers": [f"invalid_document:{error}" for error in document_errors],
            "runs": [], "diagnostic_runs": [], "cases": {"passed": [], "failed": [], "not_passed": []},
            "coverage": {"required_client_windows": 0, "received_client_windows": 0, "unknown_time_mappings": 0, "incomplete_client_windows": 0, "complete": False},
            "histograms": [], "incompatible_histograms": [], "decision_proposals": [], "artifact_links": [],
            "diagnostic_raw_records": [],
        }
    required, evidence = validated["required"], validated["evidence"]
    ids: dict[str, int] = defaultdict(int)
    for index, run in enumerate(evidence):
        ids[run_id_of(run, index)] += 1
    accepted: list[dict[str, Any]] = []
    normalized: list[dict[str, Any]] = []
    diagnostics: list[dict[str, Any]] = []
    diagnostic_raw_records: list[Any] = []
    blockers: list[str] = []
    seen: set[str] = set()

    def block(value: str) -> None:
        if value not in seen:
            seen.add(value)
            blockers.append(value)

    for index, raw_run in enumerate(evidence):
        run_id = run_id_of(raw_run, index)
        if ids[run_id] > 1:
            block(f"duplicate_run_id:{run_id}")
            diagnostics.append({"diagnostic": True, "run_id": run_id})
            diagnostic_raw_records.append(raw_run)
            continue
        provenance_errors = required_provenance_errors(raw_run)
        if provenance_errors:
            for field in provenance_errors:
                block(f"missing_provenance:{field}")
            diagnostics.append({"diagnostic": True, "run_id": run_id})
            diagnostic_raw_records.append(raw_run)
            continue
        assert isinstance(raw_run, dict)
        structure_errors = run_structure_errors(raw_run)
        if structure_errors:
            for field in structure_errors:
                block(f"invalid_evidence:{field}")
            diagnostics.append({"diagnostic": True, "run_id": run_id})
            diagnostic_raw_records.append(raw_run)
            continue
        accepted.append(raw_run)
        normalized.append(normalize_run(raw_run))
    for run in accepted:
        if run["exit_code"] != 0:
            block(f"command_failed:{run['run_id']}")
        for field in ("candidate_commit", "test_revision", "source_revision"):
            if run[field] != required[field]:
                block(f"{field}_mismatch")
    cases, case_blockers, case_failed = case_summary(required["case_ids"], accepted)
    coverage, coverage_blockers = summarize_coverage(required["client_windows"], accepted)
    histograms, incompatible, histogram_blockers = aggregate_histograms(accepted)
    # An invalid raw record is diagnostic-only. Its missing leafs and coverage
    # are represented by empty normalized values, not duplicate blocker claims.
    if not diagnostics:
        for value in case_blockers:
            block(value)
        for value in coverage_blockers:
            block(value)
        for value in histogram_blockers:
            block(value)
    else:
        cases = {"passed": [], "failed": [], "not_passed": []}
    proposals = [proposal for run in accepted for proposal in run["decision_proposals"]]
    artifacts = [link for run in accepted for link in run["artifact_links"]]
    for proposal in proposals:
        block(f"decision_pending:{proposal['id']}")
    if not evidence:
        block("zero_evidence")
    invalid = bool(diagnostics) or bool(incompatible)
    command_failed = any(value.startswith("command_failed:") for value in blockers)
    incomplete = any(value.startswith(("required_case_missing:", "required_case_not_passed:", "case_not_passed:", "candidate_commit_mismatch", "test_revision_mismatch", "source_revision_mismatch", "client_windows_incomplete", "unknown_time_mappings", "incomplete_client_windows", "zero_samples:", "zero_evidence")) for value in blockers)
    pending = any(value.startswith("decision_pending:") for value in blockers)
    verdict = "INVALID_EVIDENCE" if invalid else "FAIL" if command_failed or case_failed else "INCOMPLETE" if incomplete else "WAITING_DECISION" if pending else "PASS"
    return {
        "schema_version": REPORT_SCHEMA, "verdict": verdict, "blockers": blockers, "cases": cases,
        "coverage": coverage, "histograms": histograms, "incompatible_histograms": incompatible,
        "runs": normalized, "diagnostic_runs": diagnostics, "decision_proposals": proposals, "artifact_links": artifacts,
        "diagnostic_raw_records": diagnostic_raw_records,
    }


def markdown_report(report: dict[str, Any]) -> str:
    """Render canonical pipe-delimited provenance rows in evidence order."""
    lines = ["# L02 acceptance report", "", f"Verdict: {report['verdict']}", "", "## Blockers", ""]
    lines.extend(f"- {blocker}" for blocker in report["blockers"])
    if not report["blockers"]:
        lines.append("- none")
    lines.extend(["", "## Provenance", "", "| run_id | command | exit_code | base_commit | candidate_commit | test_revision | source_revision | seed | device_json | parameters_json | artifact_links |", "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |"])
    for run in report["runs"]:
        lines.append("| {run_id} | {command} | {exit_code} | {base_commit} | {candidate_commit} | {test_revision} | {source_revision} | {seed} | {device} | {parameters} | {artifacts} |".format(
            run_id=markdown_cell(run["run_id"]), command=markdown_cell(run["command"]),
            exit_code=run["exit_code"], base_commit=markdown_cell(run["base_commit"]),
            candidate_commit=markdown_cell(run["candidate_commit"]),
            test_revision=markdown_cell(run["test_revision"]), source_revision=markdown_cell(run["source_revision"]),
            seed=markdown_cell("null" if run["seed"] is None else run["seed"]),
            device=markdown_cell(compact_json(run["device"])),
            parameters=markdown_cell(compact_json(run["parameters"])),
            artifacts=markdown_cell(",".join(run["artifact_links"])),
        ))
    lines.extend(["", "## Coverage", "", compact_json(report["coverage"]), "", "## Histograms", ""])
    lines.extend(compact_json(histogram) for histogram in report["histograms"])
    if not report["histograms"]:
        lines.append("none")
    if report["incompatible_histograms"]:
        lines.extend(["", "## Incompatible histograms", ""])
        lines.extend(compact_json(item) for item in report["incompatible_histograms"])
    if report["decision_proposals"]:
        lines.extend(["", "## Pending decisions", ""])
        lines.extend(compact_json(item) for item in report["decision_proposals"])
    return "\n".join(lines) + "\n"


def main(argv: list[str]) -> int:
    parser = argparse.ArgumentParser(description="Build an L02 report from supplied acceptance evidence")
    parser.add_argument("--input", required=True, help="evidence JSON document")
    parser.add_argument("--format", choices=("json", "markdown"), default="json")
    args = parser.parse_args(argv)
    try:
        document = json.loads(Path(args.input).read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as error:
        print(json.dumps({"schema_version": REPORT_SCHEMA, "error": {"code": "invalid_input", "message": str(error)}}, sort_keys=True))
        return 2
    report = build_report(document)
    if args.format == "markdown":
        print(markdown_report(report), end="")
    else:
        print(json.dumps(report, ensure_ascii=False, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
