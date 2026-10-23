# W09 client movement-metrics contract

This fixture set defines a pure client-side observation boundary.  It consumes
world-anchor positions in `world_units` (40,000 units per cell), logical times
in microseconds, and browser monotonic timestamps in milliseconds.  Distances
emitted by the component are in cells.  It does not define a network DTO,
server tick, interpolation delay, frame budget, sampling rate, delivery window,
or production threshold.

Every `MovementObservation` has an `actorId` and an `updateId`. Raw prediction
comparison/rebase, rendered-world-anchor/path/topology/context, W06
underflow/recovery, rAF, input-to-first-rAF and network observations are fed to
`observe()`. Measurements that compare positions must state a shared
`renderTimeUS`, or a shared `comparison` reference containing both `atUS` and
processed `inputCursor`. When those values cannot be compared, the snapshot
records `unknown` with an explicit reason; it must not emit a zero
`prediction_error_cells` value or diagnose a physics defect.

The collector owns metric aggregation, classification and incident coalescing
only; `snapshot()` exposes all three. A caller owns authoritative history,
prediction/rebase data, actual renderer transforms, path topology, rAF/input
timestamps, network estimates and interpolation-state diagnostics. A
renderer/camera adapter must pass the world anchor, without its camera, resize,
scale, or decorative animation offset. It must not pass a ready-made
`pathViolation` or a ready-made legal/illegal verdict.

`allowedPath` is one connected movement polyline. A straight render chord may
span adjacent collinear segments when their combined run covers the complete
chord. A diagonal chord between the endpoints of an L-shaped path remains a
path violation even when every topology cell is passable.

`input_pending_ms` is `observedAtMS - pendingInputSinceMS`, the age of one
still-unacknowledged input, not a record count. ACK and RTT are both local
monotonic-clock durations. Snapshot age includes an offset/uncertainty estimate
and a connection epoch; samples from different epochs are not joined. No
observation interprets one-way delay as RTT divided by two.

An ACKed input and a still-pending input use distinct cursors. A positive LoAF
observation contributes its own millisecond histogram when available; its
absence does not suppress the base rAF frame measurement.

Each detected event increments its count and contributes its magnitude to the
matching histogram even when its detail is sampled out or detail capacity is
exhausted.  Detectors observing the same visible jump in the same update of the
same hero share an incident ID and one `visible_jump_total`; distinct updates
remain distinct incidents even if their details are rate-limited.  `input_to_render_ms`
ends at the first rAF-local render hand-off.  It is a programmatic input-to-rAF
proxy, never a claim about physical pixels on a display.

Sampling and capacity are separate controls: a sampling-only fixture gives the
three distinct incidents a `stored, suppressed, stored` detail pattern while
capacity exceeds all three. The cap fixture separately gives `stored,
suppressed, suppressed`. Both retain every counter and detector histogram.

The declaration-only W09 placeholder accepts `observe()` then raises
`movement_metrics_unavailable` from `snapshot()`. It contains no collector
logic, but makes every detector case a meaningful behavioral RED rather than
an import or constructor failure. W09-C must replace it without weakening
these fixtures; W12 owns export/delivery and MET-07.

`observeBatch({actorId, updateId, observations})` is one complete measured
update: nested identities match and duplicate kinds reject before mutation.
Those failures are `invalid_observation` at `batch.observations.identity` and
`batch.observations.kind`, respectively.
`observe` is the one-observation batch convenience. The caller supplies
`maxRetainedSummaries`; incident and classification summaries are independently
capped by it. Their separate eviction counts, stored detail count, sampling
suppression count and capacity-drop count are visible in retention metadata,
while counters and histograms remain complete.

All state retained between calls is bounded independently of the number of
observed batches: metric and counter maps have fixed schema cardinality,
`renderCorrections` has at most the four `own/opponent × smooth/snap` entries,
and incident/classification state has at most `maxRetainedSummaries` entries in
each collection. Identity, kind and detector sets may exist only while one
batch is validated and reduced. The collector must not retain lifetime
actor/update/detector key maps, input-proportional queues, observation history,
clocks or timers. This support-state constraint is checked by implementation
source review together with the 1,000/2,000-input bounded-output test; it does
not add a diagnostic or reflection API to production.

`snapshot` is nondestructive. `takeWindow` returns exactly the complete bounded
snapshot, then clears histograms, counters, correction breakdowns, incidents,
classifications, eviction/detail accounting and batch deduplication state. It
advances only the window sequence. Reusing the same actor/update IDs in the
next window counts again, and detail sampling and capacity start from their
initial positions.

Render correction is explicit same-time `{from,to,mode,ownership}` data.
`renderCorrections` exposes a fixed, at-most-four aggregate breakdown with the
same name/unit/bounds/non-cumulative buckets/count/sum/max fields as the total
`render_correction_cells` histogram. The total histogram and
`render_correction_total` remain the compatibility totals across all four
groups. Legacy `authoritativeCorrectionApplied=true` without
`renderCorrection` is `invalid_observation` at `renderCorrection`.
A comparable `PredictionComparisonObservation.correction` is an `own`
correction in its supplied `smooth` or `snap` mode and contributes to that same
four-way breakdown as well as to the compatibility totals.
