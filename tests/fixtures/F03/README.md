# F03 local fixture contract, v1

This is a local, versioned contract for shared Go/TypeScript test fixtures. It
does not define an HTTP or WebSocket payload.

Each scenario is JSON Schema 2020-12 and has the exact top-level fields defined
by `v1/schema.json`: `version`, `units`, `source`, `case`, `rules`, `content`,
`seed`, `phase`, and `expected`. Unknown fields are rejected. Coordinates are
integer world units (`40000` per cell); time is integer microseconds. `seed` is
a canonical decimal string so JavaScript never rounds it.

The local loader API is `Load([]byte)` in Go and `loadFixture(string)` in
TypeScript. Both return the complete `Scenario`: source, case, content, seed,
rules, phase, expected outcome, and optional control defect. Rejections use
`unsupported_version`, `invalid_units`, `unknown_field`, `schema_violation`, or
`out_of_range`; every integer coordinate or timestamp must be in the inclusive
JavaScript-safe range −9007199254740991…9007199254740991.

`Compare(expected, observed)` / `compare(expected, observed)` returns
`matches` plus ordered mismatch records. Matching results return no mismatches;
the control defect returns one `value_mismatch` at
`expected.contacts[0].first_contact_us`. Expected paths and contacts are
independent data derived from the cited rule source. The valid fixture fixes the
first contact at `375014` us; the defect uses `375013` us.

`content.movement_scene` is an optional local v1 extension. When present it
strictly contains `map` topology, initial `actor`, `bombs`, and strictly
time-increasing `inputs` of normalized effective directions with `at_us`.
Inputs are not a raw network-command journal. The complete map contains each
in-bounds cell of `width_cells × height_cells` once; actor position equals
`movement.start`; every bomb has nonempty `owner_id`, whether or not that owner
is another actor in the example. `alive` is only the state used by the supplied
round-trip scene, not the sole allowed state. Hazards, contacts, and bombs may
be empty. The extension stores scenario input only: it does not select a tick
rate, network cursor, or movement algorithm. Sources may cite either the
accepted foundation or the implementation sections that define the local input.
The
shared `negative-expectations.json` records both public error `code` and
`field` for every negative scenario. `valid-integer-lexical-form.json` fixes
the schema meaning of `1000000.0000000000000000000` as the integer `1000000`.

Before F03-C implements either function, the temporary stubs report
`harness_unavailable`; this produces a meaningful red result rather than a
compile failure. This is not an HTTP or WebSocket payload contract.
