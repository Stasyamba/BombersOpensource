# G03 map-state contract

`mapstate.New` receives one F04 `catalog.Arena`, a versioned `uint64` seed,
and 2–4 participants. It returns concrete local arena state. One seed must
reproduce the public layout and the contents made visible after every source
crate is opened; the contract does not require two distinct seeds to differ.

`Starts` returns exactly one distinct, passable catalog spawn per participant.
`Passability` returns the complete row-major `geometry.LocalGrid` for G01;
its coordinates use the zero-based F04 arena cells and contain no callback.

Crate destruction is identified by an effect ID. `CompleteCrateDestruction`
returns `applied=false` for an obsolete completion, including one superseded
by `PlaceDeadlyWall`; a deadly wall remains non-passable and publicly visible.

Effects have explicit logical microsecond end times. `AdvanceTo` expires each
due effect independently and does not read a clock. `PublicSnapshot` includes
only visible cells, effects, and starts. Its initial cells exactly reflect the
public floor/crate/hard-wall arena geometry and have no visible bonus category.
When a crate opens, the cell is passable and becomes either floor or a visible
bonus with one of the accepted capacity/power/speed/heal/gold categories. It
excludes the seed, crate bonus contents, and hidden bonus quota/category data
until a crate is opened.

The test-only `api_stub_test.go` declares this boundary and returns only
`ErrUnimplemented`. G03-C replaces it with production source; it must not
retain the stub to make tests pass.
