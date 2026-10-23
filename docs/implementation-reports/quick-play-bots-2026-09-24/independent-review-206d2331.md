# Independent review: 206d2331

Reviewer: GPT-6 Astra / high. Date: 2026-09-24.

**Verdict: PASS for independent review of exact candidate `206d2331153fa6d320cafae9f60b194f533d5be5`. No blocking findings in this routing/harness correction.** The accepted quick-play/bots code assessment carries forward the earlier reviews, subject to the new full gate and actual installed-image functional smoke. This is not a claim that the currently installed bfb5a526 image is functionally accepted.

## Scope and correctness

Reviewed the four runtime/test-harness files changed over bfb5a526, their mandatory manifest entries, applicable instruction changes, and the installation/report status. The remaining commit contents are historical evidence and documentation; earlier test runs remain attributed to their original SHAs.

`cmd/playable/withWeb` now delegates the complete `/internal/` namespace before the static-file method/path handling. This fixes the concrete 405 interception when `BOMBERS_WEB_ROOT` is enabled: bot admission and completion reach the same API handler used without the static wrapper. The wrapper does not implement or bypass authentication. The actual mux continues to register only the intended bot endpoints; their existing service-token and assignment-ticket checks remain in place, and unknown internal paths are handled by the API mux rather than by static assets.

The new regression uses a protected test mux to isolate wrapper delegation, verifies admit/complete with and without a service token, verifies unknown internal paths, and places a conflicting static `internal/bots` file to prove that static serving cannot take priority. Existing actual bot-admission authorization tests are unchanged. API/context/WS/health/telemetry routing and the previous static filesystem boundary remain covered.

Both `quick` and `quick-recovery` now build `web/dist`, set `BOMBERS_WEB_ROOT` on the main server, and give the browser the Go-server origin. Their relative API/WS requests therefore exercise the distributed static/API wrapper rather than Vite's proxy. The replacement main process in quick-recovery retains `BOMBERS_WEB_ROOT`. Vite is still launched by the shared harness, but it is not the browser origin for these two suites and cannot hide the corrected route boundary.

## Independently checked on this SHA

- `go test -run '^TestWithWeb' -count=1 -v ./cmd/playable`: **PASS**, 19 leaf scenarios across two test functions, package 0.203s.
- `bash -n web/scripts/test-playable.sh`: **PASS**.
- Inspected the stored browser JSON reports: `playable-45090_16670` and `playable-44875_14544` each report one expected PASS, zero skipped/unexpected/flaky cases. The coordinator identifies these as the bundled-web private/bot-entry and sole-bot double-restart cases. They were not rerun by this reviewer during the full gate.
- Confirmed HEAD and a clean tracked tree at review start and completion.

Command from `server/`:

```
python3 ../.local/server-refactor/with-tools.py go test -run '^TestWithWeb' -count=1 -v ./cmd/playable
```

## Evidence and acceptance boundaries

The bfb5a526 installation receipt is explicitly `FAIL` with `functional_smoke.status=FAIL` and the static-wrapper route failure recorded. The main implementation report also states that functional installation is unfinished. Healthy containers and the earlier host/Vite gate are not represented as proof of a successful installed quick match. This distinction must remain when the new receipt is added.

The earlier independent source reviews and targeted tests still apply to unchanged admission, economy, assignment, behavior and persistence paths. The previously documented uncertainty about the exact original browser-recovery failure remains unchanged; it is not reclassified here as a proven harmless flake.

The user's D-50 decision waives additional backups for the current local test data. That installation-process decision does not alter ordinary profile/economy/idempotency guarantees. This reviewer performed no live service, Docker, database or installation actions, no tracked edits, and no additional agent delegation.

Final functional acceptance requires the full exact-SHA gate and a real quick-play smoke against the newly installed image. The existing bfb5a526 live image is not covered by this PASS for the corrected candidate.
