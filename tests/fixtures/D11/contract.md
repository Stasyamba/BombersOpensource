# D11-T terminal result contract

`Finish` and `Cancel` take one trusted, 32-byte-hashed operation request and
all current participant profile versions.  D11 locks the existing match first
through D03, then D03 locks profiles in UUID order.  A match changes from
`running` to `finished` only once; a terminal retry resolves its first D03
`operation-effect-v1` envelope instead of applying XP, level rewards, or
energy again.

`Finish` maps the already resolved participant place ranges with D08, writes
the terminal participant facts and applies D08 progression in the same D03
transaction.  The fixture's winner crosses level 2 at 50 XP: `45 + 20 = 65`,
one 25-gold level award, and D06's level-minimum energy change.

`Cancel` has no XP.  In `preparing`, it releases only live `reserved` 3-energy
rows.  In `running`, it refunds exactly one already `committed` 3-energy entry
to every paid participant, including a `dead` participant; it must preserve
confirmed D10 loot.  The terminal match state, result facts, D06 rows, D08
rows, D03 operation/version/outbox rows all commit together.
