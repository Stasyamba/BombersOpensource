# W06 opponent interpolation contract

`opponent-interpolation-contract.ts` is independent expected data for the pure
client-side opponent snapshot buffer. It uses W01's exact world geometry:
coordinates are `bigint` world units (`40000` per cell) and logical time is
integer microseconds. It is neither an HTTP/WS payload nor a production rate,
delay, acknowledgement, threshold, or buffer-policy decision.

The public seam is `web/src/game/interpolation/opponentInterpolation.ts`:
`createSnapshotBuffer(config)`, `ingestSnapshot(state, snapshot)`,
`reconfigureSnapshotBuffer(state, config, nowUS)`, and
`renderOpponent(state, nowUS)`. Each test supplies `bufferPolicy`,
`renderDelayUS`, `maxExtrapolationUS`, and `maxSnapshots` explicitly.
`geometryCandidate`, `recoveryCandidate`, `fixedBufferCandidate`, and
`adaptiveBufferCandidate` are alternatives for L01 measurement; they do not
select a production configuration.

Snapshots are local normalized objects with an ordered sequence, exact logical
time, position, and supplied axis-aligned path segments. They deliberately do
not define a network snapshot schema. A later transport adapter owns decoding
and sequence epochs. A buffer accepts a gap, rejects stale input, treats an
identical sequence/time replay as `duplicate`, and an equal-sequence data
conflict as `conflict`. It preserves nondecreasing effective render time and
retains only the last `maxSnapshots` accepted snapshots. Capacity one is the
valid minimum; zero and fractional capacities are invalid.

The expected diagnostics are an explicit W09 boundary. Every request beyond
the newest authoritative snapshot exposes raw requested, extrapolated, and held
durations, including a request that is held because the local clock regressed.
Every authoritative return and experimental reconfiguration exposes a
trajectory correction with independent endpoint positions and logical time.
W06 does not aggregate or export those metrics.

The straight, corner, and bomb-stop cases retain every path endpoint and sample
time. The corner samples force two axis segments rather than a diagonal chord;
the bomb-stop sample reaches `19999`, the safe side of the next cell boundary,
and stays there on a request strictly after the `200000` snapshot. The recovery
case includes a dropped sequence, duplicate replay, equal-sequence conflict,
late stale sequence, exact extrapolation boundary, one extra hold interval, a
regressing local clock, and authoritative recovery. The candidate-transition
case fills capacity two, changes to capacity three on the same render sequence,
observes the visible correction, then proves capacity one retains only the last
snapshot after an N+1 ingest. Invalid configuration, diagonal path, and
negative logical time have separately fixed public error codes and fields.

Before W06-C, the declaration-only placeholder returns
`interpolation_unavailable` at `W06-C`. That makes the behavioral cases a
meaningful expected red without claiming that an absent module compiled or an
environment failure was a game test. W06-C replaces the placeholder without
weakening these expected values.
