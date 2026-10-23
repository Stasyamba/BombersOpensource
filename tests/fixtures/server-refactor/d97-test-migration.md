# D97 test migration — 17 October 2026

The archived thirteen manual R1 scenarios and twelve generated PCG sequences,
inputs and goldens are unchanged. Their source SHAs remain those recorded in
`refactor_baseline_test.go` and `generated-world-README.md`. They describe the
former multiple-item-per-match model, not D97. No legacy runtime mode is added.

- Twelve manual scenarios still compare every observation with the exact old
  oracle. The thirteenth, `smoke_and_chameleon`, first differs at step1: the
  equipped smoke cannot become chameleon. `d97ManualExpected` explicitly expects
  rejection, retained chameleon allowance, no chameleon receipt/effect, while
  retaining the old smoke130s, map, time, movement, health and outcome. It does
  not capture current output. Its negative receipt control now mutates the
  accepted smoke receipt rather than an action D97 prohibits.
- The generated D97 variation preserves all twelve seeds, initial selected
  small medkit, PCG inputs, move/bomb/external facts and48 steps each. Foreign
  Select/Use commands must each be rejected. A formerly accepted foreign-item
  replay with a timestamp before the current step is deterministically moved
  to the current input time: there is no accepted D97 past receipt to replay.
  Its old timestamp remains in the archived input JSON.
- Each complete resulting trace is compared with the same deterministic inputs
  with foreign item commands omitted. Only those explicit rejections are
  removed from comparison: world/inventory/actions, public snapshot, movement,
  bombs, fire/expiry/destruction, pickups and outcomes must be identical.
  This is a paired no-side-effect property, **not a recaptured golden**. In the
  current inputs the first intentional old-oracle difference is step0 in all
  twelve seeds; an empty prefix is not claimed as further old-physics coverage.
  Negative controls still corrupt real movement/fire/public results and must
  be detected by the paired comparison.
- Six selected-item effect tests retain their independent lifetime/healing/
  geometry expectations; actor recovery retains smoke+bomb+first movement.
  Phase-order cases explicitly equip smoke/chameleon before the step. The
  medkit-then-foreign-item cases retain the original heal/damage expectation
  and now require rejection without foreign use/effect. Three/five capacity,
  exhaustion/replay/new-match reset have direct equipment assertions.
- `botbehavior/catalog_world_test.go` explicitly equips its human dynamite
  setup; fuse2s/fire/ray assertions are unchanged. No bot strategy changes.

Original all-unit FAIL remains in `.local/server-unit-final.log`; new checks
and source identity are recorded separately in the implementation handoff.
