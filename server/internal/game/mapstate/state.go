// Package mapstate builds and advances the local, authoritative layers of one
// arena. It deliberately has no clock, I/O, callbacks, locks, or goroutines:
// its caller supplies logical time and publishes the returned snapshot.
package mapstate

import (
	"errors"
	"sort"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
)

var (
	ErrInvalidParticipants = errors.New("mapstate: participants must be between two and four")
	ErrInvalidArena        = errors.New("mapstate: invalid arena")
	ErrInvalidCell         = errors.New("mapstate: invalid cell")
	ErrInvalidEffect       = errors.New("mapstate: invalid effect")
	ErrInvalidTime         = errors.New("mapstate: invalid logical time")
	ErrNotCrate            = errors.New("mapstate: cell is not a crate")
)

// Config contains the catalog arena and deterministic inputs for one local
// arena. Seed affects start selection and concealed bonus placement only.
type Config struct {
	Arena        catalog.Arena
	Seed         uint64
	Participants int
}

type CellKind string

const (
	CellFloor        CellKind = "floor"
	CellCrate        CellKind = "crate"
	CellHardWall     CellKind = "hard_wall"
	CellDeadlyWall   CellKind = "deadly_wall"
	CellVisibleBonus CellKind = "visible_bonus"
)

// BonusKind is revealed only after the crate containing it opens.
type BonusKind string

const (
	BonusCapacity BonusKind = "capacity"
	BonusPower    BonusKind = "power"
	BonusSpeed    BonusKind = "speed"
	BonusHeal     BonusKind = "heal"
	BonusGold     BonusKind = "gold"
)

type PublicCell struct {
	Cell  geometry.Cell `json:"cell"`
	Kind  CellKind      `json:"kind"`
	Bonus BonusKind     `json:"bonus,omitempty"`
}

type EffectKind string

const (
	EffectFire  EffectKind = "fire"
	EffectSmoke EffectKind = "smoke"
)

// Effect uses the caller's logical microsecond timeline.
type Effect struct {
	ID       string          `json:"id"`
	Kind     EffectKind      `json:"kind"`
	Cells    []geometry.Cell `json:"cells"`
	EndsAtUS int64           `json:"ends_at_us"`
}

type VisibleEffect struct {
	ID    string          `json:"id"`
	Kind  EffectKind      `json:"kind"`
	Cells []geometry.Cell `json:"cells"`
}

// PublicSnapshot contains only data observable by a client or spectator.
type PublicSnapshot struct {
	ArenaCode string          `json:"arena_code"`
	Starts    []geometry.Cell `json:"starts"`
	Cells     []PublicCell    `json:"cells"`
	Effects   []VisibleEffect `json:"effects"`
}

type stateCell struct {
	kind           CellKind
	concealedBonus BonusKind
}

// State is owned by one world goroutine. It is intentionally not safe for
// concurrent use; synchronization belongs outside the world calculation path.
type State struct {
	arenaCode  string
	width      int64
	height     int64
	starts     []geometry.Cell
	cells      []stateCell
	destroying map[geometry.Cell]string
	effects    map[string]Effect
	nowUS      int64
}

var fixedBonusQuotas = []struct {
	kind  BonusKind
	count int
}{
	{BonusCapacity, 8},
	{BonusPower, 8},
	{BonusSpeed, 8},
	{BonusHeal, 4},
	{BonusGold, 5},
}

// New creates a seeded arena with exactly the accepted 8/8/8/4/5 hidden
// bonus quotas. It copies catalog data, so later caller mutations cannot alter
// the constructed game.
func New(config Config) (*State, error) {
	if config.Participants < 2 || config.Participants > 4 {
		return nil, ErrInvalidParticipants
	}
	if err := validateArena(config.Arena); err != nil {
		return nil, err
	}

	state := &State{
		arenaCode:  config.Arena.Code,
		width:      int64(config.Arena.Width),
		height:     int64(config.Arena.Height),
		cells:      make([]stateCell, config.Arena.Width*config.Arena.Height),
		destroying: make(map[geometry.Cell]string),
		effects:    make(map[string]Effect),
	}
	crates := make([]int, 0)
	for row, sourceRow := range config.Arena.Rows {
		for column, source := range sourceRow {
			index := state.index(geometry.Cell{Col: int64(column), Row: int64(row)})
			switch source {
			case '.':
				state.cells[index].kind = CellFloor
			case '+':
				state.cells[index].kind = CellCrate
				crates = append(crates, index)
			case '#':
				state.cells[index].kind = CellHardWall
			}
		}
	}

	rng := newPRNG(config.Seed)
	shuffleIndexes(crates, &rng)
	bonusIndex := 0
	for _, quota := range fixedBonusQuotas {
		for count := 0; count < quota.count; count++ {
			state.cells[crates[bonusIndex]].concealedBonus = quota.kind
			bonusIndex++
		}
	}

	spawnIndexes := make([]int, len(config.Arena.Spawns))
	for index := range spawnIndexes {
		spawnIndexes[index] = index
	}
	shuffleIndexes(spawnIndexes, &rng)
	state.starts = make([]geometry.Cell, config.Participants)
	for index := range state.starts {
		spawn := config.Arena.Spawns[spawnIndexes[index]]
		state.starts[index] = geometry.Cell{Col: int64(spawn.Column), Row: int64(spawn.Row)}
	}
	return state, nil
}

// Starts returns a copy of the selected passable catalog starts.
func (state *State) Starts() []geometry.Cell { return append([]geometry.Cell(nil), state.starts...) }

// Passability returns a complete row-major local grid without callback lookup.
func (state *State) Passability() geometry.LocalGrid {
	passable := make([]bool, len(state.cells))
	for index, cell := range state.cells {
		passable[index] = cell.kind == CellFloor || cell.kind == CellVisibleBonus
	}
	return geometry.LocalGrid{WidthCells: state.width, HeightCells: state.height, Passable: passable}
}

func (state *State) PublicSnapshot() PublicSnapshot {
	snapshot := PublicSnapshot{
		ArenaCode: state.arenaCode,
		Starts:    state.Starts(),
		Cells:     make([]PublicCell, len(state.cells)),
		Effects:   make([]VisibleEffect, 0, len(state.effects)),
	}
	for index, cell := range state.cells {
		public := PublicCell{Cell: state.cellAt(index), Kind: cell.kind}
		if cell.kind == CellVisibleBonus {
			public.Bonus = cell.concealedBonus
		}
		snapshot.Cells[index] = public
	}
	ids := make([]string, 0, len(state.effects))
	for id := range state.effects {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		effect := state.effects[id]
		snapshot.Effects = append(snapshot.Effects, VisibleEffect{ID: effect.ID, Kind: effect.Kind, Cells: append([]geometry.Cell(nil), effect.Cells...)})
	}
	return snapshot
}

// StartCrateDestruction records the effect that is currently allowed to open a
// crate. A later ID supersedes an earlier one for the same crate.
func (state *State) StartCrateDestruction(cell geometry.Cell, effectID string) error {
	if effectID == "" {
		return ErrInvalidEffect
	}
	index, ok := state.cellIndex(cell)
	if !ok {
		return ErrInvalidCell
	}
	if state.cells[index].kind != CellCrate {
		return ErrNotCrate
	}
	state.destroying[cell] = effectID
	return nil
}

// CompleteCrateDestruction opens a crate only when effectID is still current.
// An obsolete completion is not an error because competing world transitions
// may have legitimately replaced the source layer.
func (state *State) CompleteCrateDestruction(cell geometry.Cell, effectID string) (bool, error) {
	if effectID == "" {
		return false, ErrInvalidEffect
	}
	index, ok := state.cellIndex(cell)
	if !ok {
		return false, ErrInvalidCell
	}
	if state.destroying[cell] != effectID || state.cells[index].kind != CellCrate {
		return false, nil
	}
	delete(state.destroying, cell)
	if state.cells[index].concealedBonus == "" {
		state.cells[index].kind = CellFloor
	} else {
		state.cells[index].kind = CellVisibleBonus
	}
	return true, nil
}

// ConsumeVisibleBonus clears an opened map marker only after G10 accepted its
// collection. A replaced or already-consumed cell is a harmless stale no-op.
func (state *State) ConsumeVisibleBonus(cell geometry.Cell, expected BonusKind) (bool, error) {
	index, ok := state.cellIndex(cell)
	if !ok {
		return false, ErrInvalidCell
	}
	if state.cells[index].kind != CellVisibleBonus || state.cells[index].concealedBonus != expected {
		return false, nil
	}
	state.cells[index].kind = CellFloor
	state.cells[index].concealedBonus = ""
	return true, nil
}

// PlaceDeadlyWall replaces every non-hard layer at a valid arena cell and
// invalidates a pending crate completion for that location.
func (state *State) PlaceDeadlyWall(cell geometry.Cell) error {
	index, ok := state.cellIndex(cell)
	if !ok {
		return ErrInvalidCell
	}
	// Sudden death follows every arena cell, including existing walls.
	// Replacing a hard wall keeps it impassable and must not stop the spiral.
	state.cells[index].kind = CellDeadlyWall
	state.cells[index].concealedBonus = ""
	delete(state.destroying, cell)
	return nil
}

func (state *State) StartEffect(effect Effect) error {
	if effect.ID == "" || (effect.Kind != EffectFire && effect.Kind != EffectSmoke) || effect.EndsAtUS < state.nowUS || len(effect.Cells) == 0 {
		return ErrInvalidEffect
	}
	seen := make(map[geometry.Cell]struct{}, len(effect.Cells))
	for _, cell := range effect.Cells {
		if _, ok := state.cellIndex(cell); !ok {
			return ErrInvalidCell
		}
		if _, duplicate := seen[cell]; duplicate {
			return ErrInvalidEffect
		}
		seen[cell] = struct{}{}
	}
	if _, exists := state.effects[effect.ID]; exists {
		return ErrInvalidEffect
	}
	effect.Cells = append([]geometry.Cell(nil), effect.Cells...)
	state.effects[effect.ID] = effect
	return nil
}

// AdvanceTo expires all effects due at logical time nowUS. Time never moves
// backwards and no wall-clock source is consulted.
func (state *State) AdvanceTo(nowUS int64) error {
	if nowUS < state.nowUS {
		return ErrInvalidTime
	}
	state.nowUS = nowUS
	for id, effect := range state.effects {
		if effect.EndsAtUS <= nowUS {
			delete(state.effects, id)
		}
	}
	return nil
}

func (state *State) index(cell geometry.Cell) int { return int(cell.Row*state.width + cell.Col) }

func (state *State) cellAt(index int) geometry.Cell {
	return geometry.Cell{Col: int64(index) % state.width, Row: int64(index) / state.width}
}

func (state *State) cellIndex(cell geometry.Cell) (int, bool) {
	if cell.Col < 0 || cell.Col >= state.width || cell.Row < 0 || cell.Row >= state.height {
		return 0, false
	}
	return state.index(cell), true
}

func validateArena(arena catalog.Arena) error {
	if arena.Code == "" || arena.Width <= 0 || arena.Height <= 0 || len(arena.Rows) != arena.Height || len(arena.Spawns) < 4 || !hasFixedQuotas(arena.HiddenBonusQuotas) {
		return ErrInvalidArena
	}
	crates := 0
	for _, row := range arena.Rows {
		if len(row) != arena.Width {
			return ErrInvalidArena
		}
		for _, source := range row {
			if source != '.' && source != '+' && source != '#' {
				return ErrInvalidArena
			}
			if source == '+' {
				crates++
			}
		}
	}
	if crates < 33 {
		return ErrInvalidArena
	}
	seen := make(map[catalog.Cell]struct{}, len(arena.Spawns))
	for _, spawn := range arena.Spawns {
		if spawn.Column < 0 || spawn.Column >= arena.Width || spawn.Row < 0 || spawn.Row >= arena.Height || arena.Rows[spawn.Row][spawn.Column] != '.' {
			return ErrInvalidArena
		}
		if _, duplicate := seen[spawn]; duplicate {
			return ErrInvalidArena
		}
		seen[spawn] = struct{}{}
	}
	return nil
}

func hasFixedQuotas(quotas catalog.BonusQuotas) bool {
	return quotas.Capacity == 8 && quotas.Power == 8 && quotas.Speed == 8 && quotas.Heal == 4 && quotas.Gold == 5
}

// prng is a small deterministic generator used solely to permute local
// positions. It does not define gameplay probabilities.
type prng struct{ state uint64 }

func newPRNG(seed uint64) prng {
	if seed == 0 {
		seed = 0x9e3779b97f4a7c15
	}
	return prng{state: seed}
}

func (rng *prng) next() uint64 {
	rng.state ^= rng.state << 7
	rng.state ^= rng.state >> 9
	rng.state ^= rng.state << 8
	return rng.state
}

func shuffleIndexes(indexes []int, rng *prng) {
	for index := len(indexes) - 1; index > 0; index-- {
		other := int(rng.next() % uint64(index+1))
		indexes[index], indexes[other] = indexes[other], indexes[index]
	}
}
