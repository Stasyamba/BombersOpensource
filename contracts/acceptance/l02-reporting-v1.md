# L02 acceptance evidence and compact report, v1

This is a public, deliberately small interchange format for the L02 evidence
validator and report builder.  It applies to acceptance evidence, not to game
protocol messages.  Numeric limits, A/B variants, and production performance
claims stay outside this contract.

## Input: `bombers.acceptance-evidence/v1`

The CLI receives one JSON document with the following fields.

```json
{
  "schema_version": "bombers.acceptance-evidence/v1",
  "task_id": "L02",
  "required": {
    "candidate_commit": "40-character SHA",
    "test_revision": "40-character SHA",
    "source_revision": "40-character SHA",
    "case_ids": ["component.case"],
    "client_windows": 1
  },
  "evidence": [
    {
      "run_id": "unique-run-id",
      "command": "exact command",
      "exit_code": 0,
      "base_commit": "40-character SHA",
      "candidate_commit": "40-character SHA",
      "test_revision": "40-character SHA",
      "source_revision": "40-character SHA",
      "seed": "decimal seed or null",
      "device": {"class": "desktop", "browser": "synthetic"},
      "parameters": {"synthetic": true},
      "artifact_links": ["artifacts/example.json"],
      "cases": [{"id": "component.case", "status": "PASS"}],
      "coverage": {
        "client_windows": 1,
        "unknown_time_mappings": 0,
        "incomplete_client_windows": 0
      },
      "histograms": [{
        "name": "frame_interval_ms",
        "unit": "ms",
        "bounds": [10, 20],
        "bucket_counts": [1, 2, 0],
        "sum": 35,
        "max": 18
      }],
      "decision_proposals": []
    }
  ]
}
```

`bucket_counts` are non-cumulative counts for `(-inf, bound[0]]`, each
following adjacent interval, and `(last_bound, +inf)`. Compatible histograms
have the same name, unit, and ordered bounds. The aggregate adds bucket
counts and `sum`, and takes the maximum of `max`; it must never average input
percentiles. Different bounds and different units are separate invalid
conditions. The report exposes their unmerged source series in
`incompatible_histograms` and gives `INVALID_EVIDENCE`, never `PASS`.

Each evidence record requires and preserves its exact command, process exit
code, base and candidate commits, test and source revisions, seed, device,
parameters, and artifact links. The same complete provenance appears in JSON
and compact Markdown for every non-PASS result that has a normalized run.
Missing provenance is `INVALID_EVIDENCE` and cannot be repaired by a default
or inferred value.

The Markdown report has one canonical pipe-delimited provenance row per
normalized run, in evidence order:

```text
| run_id | command | exit_code | base_commit | candidate_commit | test_revision | source_revision | seed | device_json | parameters_json | artifact_links |
```

`device_json` and `parameters_json` use compact JSON with sorted keys. This
keeps each parameter paired with its value (for example,
`{"rtt_ms":100}`) and prevents a report from passing by mentioning a field
name and a value separately. Artifact links are comma-separated in their
input order.

`run_id` is unique within a document. A replayed ID is `INVALID_EVIDENCE`:
the normalized `runs`, leaf cases, coverage, and histograms are empty, so no
aggregate is double counted. The raw duplicate records can be retained only
under `diagnostic_runs`, marked diagnostic and excluded from normalized
counts. A missing-provenance record follows the same separation: its partial
raw value may be diagnostic data but cannot enter `runs`.

Required cases are evaluated at leaf level. `FAIL`, `SKIP`, and `N/A` are
separate visible states and none satisfies a required case. A zero histogram
sample, a non-zero command exit, absent required evidence, each candidate,
test, or source revision mismatch, missing client coverage, unknown time
mapping, or incomplete client window independently blocks `PASS`.

`decision_proposals` contain only proposed A/B choices or numeric thresholds:

```json
{"id": "movement-buffer", "kind": "ab_variant", "value": "A", "state": "proposed"}
```

The reporter may record them but cannot change `state` to approved or select a
value. A pending `ab_variant` and a pending `numeric_threshold` each
independently have verdict `WAITING_DECISION`, not `PASS`.

## Output: `bombers.acceptance-report/v1`

On a valid input document, the future implementation emits JSON and Markdown
with a verdict (`PASS`, `FAIL`, `INCOMPLETE`, `WAITING_DECISION`, or
`INVALID_EVIDENCE`), blockers, leaf-case states, coverage, merged histograms,
the preserved `runs`, decision proposals, and artifact links. Invalid input
also identifies `diagnostic_runs` and any `incompatible_histograms` separately
from the normalized result. The Markdown is a compact rendering of the same
values. It makes no runtime or gameplay claim beyond the supplied evidence.

Before L02-C, `tools/acceptance/l02_acceptance_report.py` is intentionally a
declaration-only CLI stub. It exits 2 and returns the public
`unimplemented` error. That explicit error is the only accepted RED cause for
the L02 test command.
