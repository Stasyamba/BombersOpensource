# R7 final independent review

Source revision: `9b37898d2637c542851540a29f859d625c6f4055`  
Candidate image: `sha256:b60f04a083f31f3ea1438497a11c52987708db76ac4fbf0e81218be1d0784c36`  
Install helper manifest SHA-256: `b4ffd7b870034b87654ad84db417c23644dfcbc658e9b736aaece7cdcef2a375`

Verdict: **PASS**

I found no concrete blocker in the final R7 source or evidence set. The repository is at the exact clean source revision above. The verdict accepts the implementation and the reviewed installation procedure within the stated scope; it does not turn diagnostic load runs into production capacity or SLO acceptance.

## Evidence consistency

- The full clean suite, smoothness gate, separate tagged PostgreSQL race run, ordinary/tagged static analysis, test migration map, fixed-budget benchmark, candidate-equivalence proof, and architecture measurements are internally consistent. The full receipt records 991 ordinary Go tests, 991 race tests, 1,227 tagged integration tests, 241 web tests, 73 browser cases, and two separate smoothness cases without failures or skips.
- The test map accounts for all 1,967 baseline rows and 249 additions; its two split targets reconcile the 2,218 candidate Go cases. The fixed benchmark budgets pass against both baseline runs, while the rejected defensive-copy experiment remains separately disclosed.
- All 84 artifacts declared by `.local/server-refactor/load-final-summary.json` were independently size- and SHA-256-verified (739,291,042 bytes total). Its helper hashes match the current `paired-load.py` and `measure-load.py` bytes.
- All 48 artifacts declared by `.local/server-refactor/profile-final-summary.json` were independently size- and SHA-256-verified (248,592,027 bytes total). All 16 CPU/heap/mutex/block top reports match the hashes in `profile-final-analysis.json`, every pprof decode exited zero, and goroutine counts and states independently reproduce the analysis.
- The fresh backup, disposable-copy restore, candidate -> actual old image -> candidate rehearsal, and old-operation replay receipts are PASS against dump `3f57e69ff95c4bcb87f57815becd85001a3d4b0d6154bc39478584faa042e083`. The restore matched all 20 tables. Rehearsal generations 151/152/153 retained all durable tables with clean shutdowns and owned cleanup. Two old-receipt replays retained the two-participant result and 10 notifications; the conflicting request returned 409 without changing persisted data.
- The four-helper manifest file independently hashes to `b4ffd7b870034b87654ad84db417c23644dfcbc658e9b736aaece7cdcef2a375`, matching the corrected independent install-script review.

## Load interpretation

The ordinary paired series is honestly `COMPLETE_WITH_FAILURES`: 9 of 12 scheduled rows pass. The three failures are baseline repeat 2 at 4P and candidate repeats 2 and 3 at 4P; each contains exactly one browser HTTP 429. Every protocol check and every browser connection, snapshot, movement, visibility, and sample-completeness check passes in all 12 rows, with no protocol HTTP failure, WebSocket error, unexpected close, or page error.

The only production Go handlers that return 429 are the aggregate and trace admission branches at `server/internal/telemetry/http.go:136,191`. That file is byte-identical between baseline and candidate (SHA-256 `24a8bd23a7e59b56e19175143410fa113dc7324b9fbad2624db23a8500d37aee`). Attribution remains an explicit inference because the browser probe records status counts, not response URLs. One baseline and two candidate failures across three repetitions per side cannot establish a changed error rate. The failures remain failures; no limiter was loosened and no all-PASS claim is made.

Resource configuration is identical in every row: Docker has 8 CPUs and 8,218,316,800 bytes, and app/db containers have no individual CPU or memory cap. The stored descriptive ranges exactly recompute from all rows, including failures. Old/new ranges overlap for app CPU, observed container memory, input-ack p95, and snapshot-gap p95 at both match sizes. This evidence neither proves a full-server performance gain nor establishes production capacity.

Received good/bad/unknown values and sequence gaps reconcile arithmetically for every row. They describe whole archived windows that can include setup exposure; they are not an exact 30-second observation denominator.

## Profiles and additional goroutines

The profile series is also honestly `COMPLETE_WITH_FAILURES`: both 2P rows pass and both 4P rows retain one 429. Gameplay and protocol checks pass, all profile capture-error lists are empty, and all profile types decode successfully. Sampled in-use heap is a point observation: baseline/candidate are 8,436,090/7,357,113 bytes at 2P and 11,078,408/8,423,645 bytes at 4P. These points include profiler effects and do not prove a memory improvement or absence of a leak.

Goroutine totals are 377 -> 477 at 2P and 316 -> 414 at 4P. Stack classification identifies exactly 100 candidate goroutines in `transport.MatchWebSocketHandler.ServeHTTP.func1` in both captures: one terminal-closer per 100 live upgraded sockets. The ordinary socket reader and writer goroutines exist on both sides under different package/function names. The 4P net delta is +98 because the baseline point capture also contains two transient stacks absent from the candidate capture (`tryLobbyLock` waiting in `select` and a read-only transaction runnable); the architectural delta is still exactly one closer per live socket.

The closer has an explicit lifecycle:

1. It starts only after socket registration and successful match connection.
2. It waits on the terminal channel or `connection.Done()`.
3. A terminal uses the bounded graceful close; a stopped connection raw-aborts and joins the socket.
4. It closes `closerDone` on return.
5. Handler teardown closes the connection, then waits for both `writerDone` and `closerDone`. `SocketRegistry.CloseAndJoin` gives terminal handlers the 11-second handshake budget, then aborts and joins survivors.

Its cardinality is therefore O(live registered sockets), not an unowned accumulating worker. The closer is absent from CPU top reports while blocked. Go 1.26 uses a 2 KiB minimum stack, so 100 newly started closer stacks imply roughly 200 KiB of base stack space plus runtime descriptors, channels, and any growth. The captures do not include `StackInuse`, so that figure is an order-of-magnitude base cost, not an exact measured total or upper bound. The additional goroutine is an accepted and disclosed lifecycle cost; a single point profile is not leak proof.

Profile app CPU means are 51.21% -> 54.09% at 2P and 54.90% -> 59.46% at 4P. Ordinary-run CPU ranges overlap, the profiles are single sequential samples with profiling overhead, and the mutex/block profiles are cumulative sampling views. No isolated causal CPU overhead, capacity gain, or capacity regression is claimed.

## Required limitations retained

- The ordinary load result is 9 PASS / 3 FAIL, and the profile workload result is 2 PASS / 2 FAIL. Neither is relabeled all-PASS.
- Production SLO, production capacity, an external deployment, a physical phone, and chat behavior are outside this acceptance.
- Runtime Go size increased from 18,453 to 21,536 physical lines (+16.7%), from 52 to 105 files, from 34 to 41 packages, and from 89 to 141 internal import edges. Package separation does not establish total complexity reduction.
- The rejected defensive error-copy measurement costs approximately +0.951/+1.229 microseconds and +9/+11 allocations for 2P/4P; it remains visible alongside the successful-step benchmark.
- The candidate intentionally adds one lifecycle-owned terminal-closer goroutine per live socket. Its base stack/resource cost and the point-profile limits remain explicit.
- Installation is a separate controlled action after this review and must still execute the manifest-pinned helper against the fresh, unchanged live facts required by the procedure.
