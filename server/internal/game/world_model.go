package game

import (
	"errors"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/blast"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/bomb"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/damage"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/equipment"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mapstate"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/mine"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/pickup"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/smoke"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/spiral"
)

var (
	// ErrInvalidStep rejects one isolated malformed command or external fact and
	// returns a deeply independent, unchanged replacement World.
	ErrInvalidStep = errors.New("world: invalid step")
)

// Player is the sole mutable combat record for one match participant. Its
// movement and loadout remain the native values consumed by the pure rule
// packages; no second world-level hero, owner, or pickup copy is retained.
type Player struct {
	ID              string
	Movement        movement.State
	Equipment       equipment.State
	PowerBonusCells int
	// MineTriggers is an observational receipt for this victim, not a rule input.
	MineTriggers uint64
}

// DamageProgress retains only the ordering receipt needed by the pure damage
// reducer. Hero state is reconstructed from Players for that short call and
// written straight back to Players afterwards.
type DamageProgress struct {
	AppliedThroughUS int64
	HasAppliedMoment bool
}

// BombState and PickupState retain world-owned objects and idempotency
// receipts. Component owner/player snapshots are ephemeral reducer adapters.
type BombState struct {
	Active bool
	Bombs  []bomb.Bomb
}

type PickupState struct {
	Active   bool
	Bonuses  []pickup.Bonus
	Receipts []pickup.Receipt
}

// SpiralProgress preserves the accepted schedule configuration and exact
// logical point already applied. It never consults a clock.
type SpiralProgress struct {
	Config     spiral.Config
	AdvancedUS int64
}

// Scope is fixed at round creation and participates in every generated contact
// identity, so a reset round cannot collide with prior receipts or intents.
type Scope struct{ MatchID, RoundID string }

// ActiveFire survives source-bomb removal. Kind and Damage are prepared G05/
// G07 facts for late FIRE-01 entry; Step never parses an ID or loads catalog.
type ActiveFire struct {
	ID, SourceID string
	Origin       geometry.Cell
	Kind         string
	Damage       int
	Cells        []geometry.Cell
	ExpiresAtUS  int64
}

// Dynamite is one accepted G07 prepared use waiting for its exact fuse. Its
// immutable combat values come from equipment.Result; G13 neither invents nor
// reloads them from a catalog.
type Dynamite struct {
	ID, OwnerID string
	Cell        geometry.Cell
	PlacedAtUS  int64
	Weapon      equipment.DynamiteResult
}

// World is the lossless aggregate of accepted component snapshots. Players are
// authoritative for all player facts; reducers receive disposable views.
// Map owns concealed bonuses and destruction history; its lossless Clone
// keeps both accepted replacements and rejected results independent.
type World struct {
	Scope               Scope
	Rewards             catalog.MatchRewards
	NowUS               int64
	Players             []Player
	Map                 *mapstate.State
	Bombs               BombState
	Damage              DamageProgress
	Pickups             PickupState
	Mines               mine.State
	Smoke               smoke.State
	Dynamites           []Dynamite
	Fires               []ActiveFire
	PendingDestructions []blast.CrateDestruction
	Spiral              SpiralProgress
	Round               round.State
	pendingIntents      []Intent
	pendingPickupDeltas []PickupDelta
	movedThisMoment     bool
}

type movementObservation struct {
	PlayerID string
	Segment  movement.Segment
}

type movementEvents struct {
	AtUS     int64
	Contacts []damage.Contact
	Mines    map[string][]mine.Entry
	Pickups  map[pickup.BonusID][]pickup.CentreEntry
}

// MoveCommand is an exact raw direction transition. The world supplies G02
// passability and blocker changes; callers cannot submit a position.
type MoveCommand struct{ Action movement.InputAction }

// PlaceBombCommand names the ordinary-bomb identity and desired cell. The
// world derives current position, occupancy, charge, pulse, kind, and range.
type PlaceBombCommand struct {
	BombID     bomb.BombID
	TargetCell geometry.Cell
}

// Command contains exactly one typed player intention at a logical time. Use
// and Select retain their accepted idempotency fields.
type Command struct {
	ID        string
	AtUS      int64
	PlayerID  string
	Move      *MoveCommand
	PlaceBomb *PlaceBombCommand
	Use       *equipment.UseRequest
	Select    *equipment.SelectRequest
}

// TieDraw supplies finite caller-owned randomness only for exact D-24 ties.
// SubjectID names the produced mine or pickup contact; callbacks and RNG are
// deliberately absent from the world calculation path.
type TieDraw struct {
	SubjectID string
	Value     uint64
}

// SessionTimeout is a genuinely external ready fact. Its caller already
// decided the session policy; world creates its technical elimination locally.
type SessionTimeout struct {
	PlayerID string
	AtUS     int64
}

// VoluntaryLeave records a confirmed player forfeit. Unlike a session timeout,
// it remains a distinct ordinary player-visible defeat; progression applies the
// accepted voluntary-leave outcome policy.
type VoluntaryLeave struct {
	PlayerID string
	AtUS     int64
}

// ExternalFacts holds bounded ready facts, not providers, queues, locks,
// channels, or callbacks. Step produces rays and contacts from World itself.
type ExternalFacts struct {
	SessionTimeouts []SessionTimeout
	VoluntaryLeaves []VoluntaryLeave
}

// Request advances from World.NowUS through UntilUS. Commands are raw player
// input; tie draws and external facts are complete finite data.
type Request struct {
	State    World
	UntilUS  int64
	Commands []Command
	TieDraws []TieDraw
	External ExternalFacts
	// ReportCommandRejections rejects unavailable actions individually while
	// preserving the same-time damage group and advancing the other players.
	// Structural errors still reject the entire request. The default remains
	// atomic for pure callers that already supply validated commands.
	ReportCommandRejections bool
}

// PublicPlayer is derived from the authoritative players. It exposes no
// second source for position, health, charges, speed, immunity, or stock.
type PublicPlayer struct {
	ID                       string
	Position                 geometry.Point
	Health                   int
	MaxHealth                int
	Alive                    bool
	InvulnerableUntilUS      int64
	OrdinaryCharges          int
	OrdinaryCapacity         int
	OrdinaryPowerCells       int
	SpeedMilliCellsPerSecond int
}

// Snapshot is the complete player-visible state after one same-time group.
// Map deliberately omits concealed crate content until G03 makes it public.
type Snapshot struct {
	AtUS    int64
	Players []PublicPlayer
	Map     mapstate.PublicSnapshot
	Bombs   []bomb.Bomb
	Fires   []mapstate.VisibleEffect
	Smoke   smoke.PublicState
	Round   round.State
}

// IntentKind distinguishes bounded persistence/transport work. Step never
// submits, waits for, or acknowledges an intent.
type IntentKind string

const (
	IntentGoldCredit  IntentKind = "gold_credit"
	IntentRoundResult IntentKind = "round_result"
)

// Intent has a stable source identity, owner, and exact whole amount.
type Intent struct {
	ID       string
	PlayerID string
	Kind     IntentKind
	Amount   int
}

// PickupDelta is the accumulated, confirmed effect of pickups for one player
// during a single Step. Values carry their actual units: capacity is charges,
// power is ordinary-bomb cells, speed is milli-cells/second, healed health is
// HP after the pickup cap, and gold is the picked-up, intended whole-resource
// amount. It is not a durable-credit acknowledgement.
type PickupDelta struct {
	PlayerID                 string
	Capacity                 int
	PowerCells               int
	SpeedMilliCellsPerSecond int
	HealedHealth             int
	Gold                     int
	Collected                PickupCollections
}

// PickupCollections counts actual consumed objects, independently of gains.
// A field heal at full HP or zero-valued gold can be collected with no gain.
// Only the five current kinds are represented; there are no object identities.
type PickupCollections struct {
	Capacity, Range, Speed, Health, Gold int
}

func (c *PickupCollections) Add(other PickupCollections) {
	c.Capacity += other.Capacity
	c.Range += other.Range
	c.Speed += other.Speed
	c.Health += other.Health
	c.Gold += other.Gold
}

// MaxPickupDeltas is fixed by the accepted maximum of four match participants.
// Step aggregates several pickups for the same player instead of returning an
// unbounded event log.
const MaxPickupDeltas = 4

// Result contains replacement state, a fully resolved snapshot, bounded
// deferred intents, and observed pickup gains.
type Result struct {
	State           World
	Snapshot        Snapshot
	Intents         []Intent
	PickupDeltas    []PickupDelta
	Rejections      []CommandRejection
	AppliedMovement MovementEvidence
}

// MaxMovementEvidenceSegments bounds one Step result independently of the
// number of internal movement turns. The evidence is observational only.
const MaxMovementEvidenceSegments = 16

// AppliedSegment is an exact axial segment actually returned by
// advanceMovement, expressed in absolute world microseconds.
type AppliedSegment struct {
	PlayerID     string
	FromUS, ToUS int64
	From, To     geometry.Point
}

// MovementEvidence is complete only when every actual segment fits the fixed
// result budget. A consumer must treat a truncated path as unknown, not infer
// a diagonal or speculative continuation.
type MovementEvidence struct {
	Segments []AppliedSegment
	Complete bool
}

type CommandRejection struct {
	CommandID string
	PlayerID  string
	Reason    string
}

// ResetRequest supplies freshly constructed canonical state. Receipts,
// effects, bombs, dynamites, mines, smoke, pending crate destructions, pickup
// history, damage cursor, and prior outcome must come from this World, never
// the previous round.
type ResetRequest struct{ State World }
