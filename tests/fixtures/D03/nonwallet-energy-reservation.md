# D03 non-wallet energy-reservation fixture

This is a D03 contract fixture, not D06 gameplay implementation. Each future
integration leaf creates a private `bombers_d03_` database, applies accepted
D01 migrations, and seeds one owned profile at version 1 with
`profile_energy(units=40, reserved_units=0, regen_anchor_at=NULL)`.

It also seeds `runtime_control.generation=2`, a valid content release, one
`preparing` match, and that profile as a `ready` match participant at revision
7. The typed D03 domain effect may reserve exactly 3 energy: energy stays 40,
reserved energy becomes 3, one open `energy_reservations` row and one
`energy_entries` row are recorded, and the profile version/outbox/operation
receipt are committed in the same D03 transaction. It creates no wallet or
wallet-entry row.

The JSON fixture is the independent oracle for the request hash size and byte,
operation kind and outcome, profile versions, reservation and energy-journal
fields, and outbox type and payload. Tests derive the requester and relational
IDs from their isolated seed and compare every stored relationship with the
versioned `operation-effect-v1` envelope.

The eventual D03 amendment must prove this non-wallet effect has the same
generation fence, key/hash replay-conflict behavior, three-attempt whole
transaction retry, rollback, unknown-COMMIT resolution, and atomic durable
receipt guarantees as the accepted wallet workload. The fixture selects no D06
regen, start, release, return, or gameplay rule beyond its accepted storage
preconditions.
