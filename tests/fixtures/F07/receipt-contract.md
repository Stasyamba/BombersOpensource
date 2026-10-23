# F07 native evidence amendment

This test contract closes review-3 R2A-GO, R2A-BROWSER and R3A-PROBE.
The coordinator owns the bounded test repair; the original Sol reviewer
remains independent. It adds no runner implementation or shared dependency.

Go integration artifacts retain native `go test -json` events. Count terminal
tests by `(Package, Test)`, excluding a name when the same package contains a
child name. Failed events, unfinished tests/packages and skipped mandatory
leaves cannot provide a passing receipt. Command banners outside JSON are not
test results.

Playwright artifacts retain the native JSON reporter document: configured
projects, suites/specs/tests/results, errors and summary stats. A leaf is one
spec ID and project ID, with exactly one passed initial attempt. Skips,
failures, retries, missing results, duplicate leaves and inconsistent totals
are rejected. The pinned JSON reporter omits `project.use`, so acceptance
separately loads the repository's `web/playwright.config.ts` with the pinned
Node tool and matches report project names to its actual `browserName`.
The existing unnamed Chromium project is valid; a word in arbitrary JSON is
not browser evidence. No browser run is claimed by these parser controls.

Each pin report includes `child_exit_code`, `challenge`, `probe_command` and
`evidence_source`. A successful match requires child exit zero. Controlled
wrapper probes use `test_owned_version_probe` and the exact supplied argv;
ordinary probes use `native_version_probe`, except Docker's
`docker_image_inspect`. The tests specify the native argv without installing
additional tools.

A probe artifact is a JSON capture with `run_id`, `source_revision`,
`challenge`, `pin`, `command`, `child_exit_code`, `stdout` and `stderr`.
The raw output strings are preserved; the capture binds them to the same
invocation and digest as the report. Native tool versions are parsed from
their actual output forms. Docker output must be an image-inspect array
containing the pinned repository digest; an error mentioning a version or
digest does not count. A controlled child that prints the expected version
and exits 23 must remain failed.

This capture envelope is only for version/image probes. PostgreSQL Go JSON
and Playwright JSON stay native documents, and the separate PostgreSQL
lifecycle receipt remains required. First implementation acceptance must run
the real isolated PostgreSQL and browser checks. F05 remains staged until its
actual public contract is available.
