# W05 own-hero prediction contract

`createOwnHeroPrediction`, `applyOwnHeroInput`, and `reconcileOwnHero` are a
pure, one-own-hero boundary. Inputs and confirmations use opaque, monotonic
logical cursors and microsecond logical times; they are not HTTP/WebSocket
messages and do not choose a server tick, send cadence, snapshot cadence,
buffer size, acknowledgement wire format, or smoothing threshold.

`OwnHeroPredictionAdapter.advance` owns the mapping from a logical interval to
the accepted W01 movement model and the supplied `worldRevision`. It receives
an explicit `[fromUS, toUS]` range and returns W01's exact state and segments.
`planCorrection` owns the choice of a safe visual path or immediate correction.
W05 preserves the raw model error even when that visual path is smooth. L01
compares alternative time and transport policies; W05 must not select one.

The session owns only the named own actor's confirmed base, current local
prediction, display correction, pending inputs, and explicit rejections. A
confirmation is compared to the prediction at its own `(cursor, atUS)`, then
becomes the base. Only input cursors greater than that base are replayed.
Duplicate and older confirmations are observable no-ops. A confirmation cursor
equal to the highest known pending input is valid. An unknown future cursor is
strictly greater than every known pending cursor; it, or a confirmation after
the current logical frame, is `invalid_confirmation`. A duplicate/non-monotonic
pending cursor or time is `invalid_input`. Rejection preserves logical state
and history, appends a typed rejection, and does not call `advance`.

The historical point used for raw comparison belongs to the prediction's
pre-confirmation world revision. The newly confirmed revision applies only
after rebasing and to the replayed remainder. `advanceOwnHeroPrediction` is
also pure: each call returns a complete detached prediction and cannot mutate
its input prediction or the adapter's `AdvanceResult`.

The JSON fixture is independent expected data. It fixes exact positions and
logical boundaries for immediate response, a confirmation at the same logical
time as the next input, duplicates/out-of-order delivery, a state-changing
pending input through a revisioned blocker opening plus speed change, and a
detour around a blocked cell. It does not prescribe a production timing policy.

## Scenario boundary

- **SMO-22, partial:** W05 proves equal own-hero logical state when a caller
  supplies frequent or sparse render-time projections. It has no rendered
  frames or browser connection, so visual cadence and contact presentation are
  W06/L01 evidence.
- **SMT-03, partial:** W05 uses accepted W01 evidence for a valid corner and
  intermediate blocker. The own/other rendering comparison belongs to W06 and
  the browser lab.
- **SMT-07, partial:** W05 carries the authoritative `worldRevision` to the
  adapter and checks a known blocker/opening path. Authoritative bomb escape,
  crate lifecycle, and complete world revision production are G13/lab work.
- **SMT-08, partial:** W05 replays a state-changing input through supplied
  blocker and speed changes. Source of a speed bonus and authority for that
  change remain outside this component.
- **SMT-09, not claimed:** W05 exposes coordinate raw error and a wall-safe
  correction route only. It has no fire/contact/outcome fixture, so the
  authoritative contact result and comparable-time visual disagreement remain
  G13, W09, and lab work.
