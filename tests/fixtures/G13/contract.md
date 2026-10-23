# G13 world-step contract, revision 6

`world.Step(Request)` receives a finite canonical aggregate at an explicit
match-relative integer microsecond and advances it to `UntilUS`. Commands are
typed raw intentions: direction transitions, ordinary-bomb placement with an
identity and target cell, and accepted equipment select/use requests. The
caller supplies only `SessionTimeout` as a ready external fact and a finite
draw for an exact D-24 mine/pickup tie. It cannot supply a ray, fire contact,
mine outcome, heal outcome, gold result, spiral death, time source, callback,
provider, lock, channel, or random generator.

The aggregate retains the accepted movement, bomb, damage, equipment, pickup,
mine, smoke, spiral, and round state. Canonical ownership is explicit:

- `movement.State` owns position/carry/held/escape cells.
- `damage.State` owns HP/alive/immunity and its applied-moment cursor.
- `equipment.State` owns stock, action receipts, capacity, available ordinary
  charges, base range, speed, and personal effects.
- `pickup.State` owns open bonuses, pickup receipts, and power-bonus cells.
- `bomb.MatchState` is a transient placement/activation adapter from equipment
  charges plus pickup power; `pickup.Player.Equipment` is a transient adapter
  from the canonical equipment state.

Before any simulation, divergent HP/alive/immunity, charges, speed/range, or
effects in an adapter input are rejected atomically. After every group the
world rebuilds adapters from their owners; power modifies ordinary and
dynamite range, capacity pickup grants one real charge, and speed changes the
next G02 movement. A world implementation adapts G02–G12 without copying an
algorithm.

Ordinary placement at `0us` becomes ready at `2_000_000us` and activates on
the `2_400_000us` global pulse. Its fire and crate destruction expire at
`3_400_000us`; a damaged survivor has G06 immunity through `5_400_000us`.
Ordinary fire is 5 damage; a mine contact is 15. Prepared ordinary and
dynamite fire retain their exact 1-second and 1.5-second lifetimes after their
source bombs are removed. Damage is
the maximum ordinary contact first, then healing; immunity is half-open.
Snapshots are made after the entire same-time group, including deaths and
place ranges, while G03's public map projection keeps concealed crate content
hidden. Gold emits exactly one deferred `IntentGoldCredit` with its pickup
event ID, owner, and amount; an identical replay emits none and a conflict is
atomic. The world derives a pickup/mining contact ID from match/round scope,
contact kind, object ID, and exact entry microsecond. It never uses fixture ID,
winner, input slice order, or a client command identity.

For the fixture's round-1 gold contact, the exact durable ID is
`match-1/round-1/pickup/gold-1/2200001`; resetting to `round-2` changes only
the round scope segment for the otherwise identical contact.

`State.Scope` has stable match and round IDs; `State.Rewards` is the immutable
prepared catalog reward table. A simultaneous final defeat returns the exact
prepared `SimultaneousFinalDefeat` value; the grouped fixture supplies 7.
`ActiveFire` owns source/kind/damage/cells/expiry after bomb removal, allowing
late entry without parsing IDs or catalog I/O.

An accepted prepared dynamite use creates `world.Dynamite` with its action ID,
owner, placement cell/time, and the exact `equipment.DynamiteResult`; ordinary
bomb charge accounting remains in `bomb.MatchState`. G13 schedules the fuse and
passes the prepared kind/range/damage to G05 without adding numeric defaults.

`State.PendingDestructions` retains complete `blast.CrateDestruction` values,
including copied `SourceIDs` and their exact expiry. Destruction scheduling is
independent of any individual fire expiry: a mixed group keeps the maximum G05
lifetime. At expiry G13 passes the opaque `(Cell, ID)` directly to
`mapstate.CompleteCrateDestruction`; neither fire nor destruction IDs are
parsed for mechanics. A superseded G03 destruction completion is a no-op and
cannot open the newer layer. `PendingDestructions` retains at most the current
descriptor for one cell; a newly prepared descriptor replaces the obsolete
one after `mapstate.StartCrateDestruction` installs the same current ID.

G13 consumes every exact G02 movement segment. Fire quarter-band and centre
entry contacts use the first reached microsecond within that segment in all
four axial directions; a later endpoint cannot erase a crossed contact.
Partitioning the same route across `Step` calls preserves its absolute contact
time.

Successful G07 prepared dynamite, mine, and smoke actions debit their separate
item stock and create match-local world objects from the accepted result. Mine
and smoke use the existing G08/G09 state. A full-health medkit with no
same-time damage remains `ErrHealthFull`; G13 does not fabricate damage to
consume it.

G10 capacity, speed, and healing results update their canonical G13 owners
before adapter rebuilding. Replacement state, public snapshot, adapters, and
the next step all retain the accepted delta. The existing same-time
damage-before-healing behavior is unchanged.

One prepared occupancy view covers bombs, mines, visible bonuses, and other
placed items. It rejects bomb placement on an occupied cell and supplies bomb
blockers to G02. A hero already inside a newly placed bomb cell may leave it;
after fully leaving, re-entry is blocked until the bomb disappears.

The same occupancy rule covers prepared `State.Dynamites`: an ordinary bomb
cannot be placed on their cell, an existing occupant keeps only the initial
exit exemption, and a later re-entry is blocked until the dynamite activates.
Every successful `Step` returns its own `Dynamites` slice, detached from the
input even when the pending values are unchanged before the fuse.

At dynamite activation G13 passes `Dynamite.Weapon.BaseRangeCells` unchanged to
G05. The observable fire cells, crate blocker, damage, and expiry therefore
come from the complete accepted `blast.Resolve` result; retaining the field in
state without using it does not satisfy the contract.

At each boundary G13 selects the minimum next pulse over every ordinary bomb.
With `NowUS=500_000`, placements at `0` and `500_000` are both valid history;
their next pulses are `2_400_000` and `3_200_000` regardless of bomb slice
order.

Contacts inside one requested interval are chronological boundaries rather
than post-processing on a committed endpoint. At each earliest contact G13
stores the exact contact position, settles damage or pickup state and rebuilds
canonical adapters, then replans only the remaining duration from the updated
alive, speed, and occupancy state. A speed pickup at `200_000us` therefore
changes both the final position and a later contact time; lethal fire at
`100_000us` stops movement there. Splitting a request at the contact produces
the same authoritative state as one larger request. Events from the discarded
continuation of a dead trajectory do not create later damage moments, pickup
receipts, or item effects.

`mapstate.State` currently has no public lossless clone/restore/full-state API
for concealed bonuses, destroying-crate ownership, effects, or internal time.
G13 therefore cannot satisfy replacement-state purity for its map pointer
until G03 provides that narrow API. This is a reported dependency gap, not a
license to reimplement map state or mutate the input pointer.

The static G13-K02 guard checks reachable local simulation imports,
channel/goroutine declarations, and public function-provider fields. Every
external direct import must be on a short pure-package allowlist; `io/fs` and
`fmt` are allowed only on the already accepted catalog edge. Direct `io`, DB,
network, synchronization, diagnostics, and every other unclassified external
edge are rejected. This static guard is not a substitute for future NB-01…NB-06
real DB/socket/queue runtime acceptance.
