# G12 round-result fixtures

`server/internal/simulation/round/testdata/round_result_scenarios.json` is the
executable fixture used by the G12-T unit tests. This directory records its
source map without duplicating an alternate format:

- `END-01`…`END-08`: `specs/10-acceptance-scenarios.md`, rows 117–124.
- places, terminal outcome, and D-21: `specs/02-lobby-and-match.md`, sections
  6–7.
- XP and confirmed-loot expectations: `specs/07-economy-and-progression.md`,
  section 6; D-19 values are supplied through `catalog.MatchRewards`.
- one result after a full same-moment group: `specs/tech/implementation.md`,
  section 10.5.

`Batch.ID` is the exact world-assigned simultaneous-group identity. It is not
a timestamp, transport sequence, or database operation key.

A batch contains each participant ID at most once. `G12-SHARED-2-3` tests the
accepted non-final shared-range minimum XP; the duplicate-ID rejection belongs
to the pure API so G12 never selects ordinary-versus-technical precedence.
