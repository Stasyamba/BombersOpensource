// Package round resolves a match's eliminations into participant places and a
// terminal result. It is deliberately isolated from the world owner, storage,
// transport, and callbacks: callers pass one already-collected simultaneous
// batch and receive a replacement state.
package round

import (
	"errors"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
)

var (
	// ErrDuplicateParticipantInBatch rejects an invalid world batch before any
	// result changes. G13 supplies one canonical elimination per participant,
	// so this package does not choose a cause precedence within one batch.
	ErrDuplicateParticipantInBatch = errors.New("duplicate participant in elimination batch")
)

// ResultStatus tells a caller whether a round can still accept elimination
// batches, has one final outcome, or was canceled after an unrecoverable game
// failure.
type ResultStatus string

const (
	InProgress ResultStatus = "in_progress"
	Finished   ResultStatus = "finished"
	Canceled   ResultStatus = "canceled"
)

// ParticipantStatus is the player-visible result of one participant.
type ParticipantStatus string

const (
	Alive               ParticipantStatus = "alive"
	Defeat              ParticipantStatus = "defeat"
	TechnicalDefeat     ParticipantStatus = "technical_defeat"
	Winner              ParticipantStatus = "winner"
	CanceledParticipant ParticipantStatus = "canceled"
)

// EliminationCause distinguishes normal death from the two accepted defeat
// reasons that have different player-visible outcomes.
type EliminationCause string

const (
	NormalDeath      EliminationCause = "normal_death"
	TechnicalTimeout EliminationCause = "technical_timeout"
	VoluntaryLeave   EliminationCause = "voluntary_leave"
)

// PlaceRange is an inclusive, one-based place interval. Equal From and To
// denotes an individual place; a shared simultaneous elimination uses a range.
type PlaceRange struct {
	From int
	To   int
}

// Loot is an already confirmed pickup. Round resolution reports it but neither
// persists it nor changes its quantity.
type Loot struct {
	Kind   string
	Amount int64
}

// Participant is the complete pure input/output record for one match member.
// An incoming live participant has Status Alive and a zero Place. An
// elimination records the exact BatchID which assigned its place.
type Participant struct {
	ID                 string
	Status             ParticipantStatus
	Place              PlaceRange
	AwardedXP          int64
	EnergyRefund       int64
	EliminationBatchID string
	EliminationCause   EliminationCause
	ConfirmedLoot      []Loot
}

// Result is the one mutable-at-most-once match result. WinnerID is empty for a
// simultaneous final defeat and for a canceled match.
type Result struct {
	Status   ResultStatus
	WinnerID string
}

// State is a value owned by the match game. Resolve and
// CancelUnrecoverableGameFailure must not mutate the input state or its slices.
type State struct {
	Participants []Participant
	Result       Result
}

// Batch is a complete group of eliminations resolved in the same world moment.
// ID is a stable world-assigned identity, not a time chosen by this package.
type Batch struct {
	ID           string
	Eliminations []Elimination
}

// Elimination names one participant removed by a Batch.
type Elimination struct {
	ParticipantID string
	Cause         EliminationCause
}

// Resolve consumes one atomic group of eliminations using the immutable reward
// values of the content release already fixed for this match. A Batch must have
// unique ParticipantID values; duplicate IDs return
// ErrDuplicateParticipantInBatch and leave State unchanged.
func Resolve(state State, batch Batch, rewards catalog.MatchRewards) (State, error) {
	if hasDuplicateParticipant(batch) {
		return cloneState(state), ErrDuplicateParticipantInBatch
	}
	if state.Result.Status != InProgress {
		return cloneState(state), nil
	}

	resolved := cloneState(state)
	liveBefore := liveParticipants(resolved)
	if len(liveBefore) == 0 {
		return resolved, nil
	}

	eliminated := make(map[string]Elimination, len(batch.Eliminations))
	for _, elimination := range batch.Eliminations {
		if participantIsAlive(resolved.Participants, elimination.ParticipantID) {
			eliminated[elimination.ParticipantID] = elimination
		}
	}
	if len(eliminated) == 0 {
		return resolved, nil
	}

	liveAfter := len(liveBefore) - len(eliminated)
	place := PlaceRange{From: liveAfter + 1, To: len(liveBefore)}
	finalDefeat := liveAfter == 0
	for index := range resolved.Participants {
		participant := &resolved.Participants[index]
		elimination, ok := eliminated[participant.ID]
		if !ok {
			continue
		}
		participant.Status = defeatStatus(elimination.Cause, finalDefeat)
		participant.Place = place
		participant.AwardedXP = awardedXP(place, elimination.Cause, finalDefeat, rewards)
		participant.EnergyRefund = 0
		participant.EliminationBatchID = batch.ID
		participant.EliminationCause = elimination.Cause
	}

	switch liveAfter {
	case 0:
		resolved.Result = Result{Status: Finished}
	case 1:
		for index := range resolved.Participants {
			participant := &resolved.Participants[index]
			if participant.Status != Alive {
				continue
			}
			participant.Status = Winner
			participant.Place = PlaceRange{From: 1, To: 1}
			participant.AwardedXP = int64(rewards.Winner)
			participant.EnergyRefund = 0
			participant.EliminationBatchID = ""
			participant.EliminationCause = ""
			resolved.Result = Result{Status: Finished, WinnerID: participant.ID}
			break
		}
	}

	return resolved, nil
}

// CancelUnrecoverableGameFailure applies D-21 to a running match. Storage
// commits its output later.
func CancelUnrecoverableGameFailure(state State) (State, error) {
	if state.Result.Status != InProgress {
		return cloneState(state), nil
	}

	canceled := cloneState(state)
	canceled.Result = Result{Status: Canceled}
	for index := range canceled.Participants {
		participant := &canceled.Participants[index]
		participant.Status = CanceledParticipant
		participant.Place = PlaceRange{}
		participant.AwardedXP = 0
		participant.EnergyRefund = 3
		participant.EliminationBatchID = ""
		participant.EliminationCause = ""
	}
	return canceled, nil
}

func hasDuplicateParticipant(batch Batch) bool {
	participants := make(map[string]struct{}, len(batch.Eliminations))
	for _, elimination := range batch.Eliminations {
		if _, exists := participants[elimination.ParticipantID]; exists {
			return true
		}
		participants[elimination.ParticipantID] = struct{}{}
	}
	return false
}

func liveParticipants(state State) []string {
	live := make([]string, 0, len(state.Participants))
	for _, participant := range state.Participants {
		if participant.Status == Alive {
			live = append(live, participant.ID)
		}
	}
	return live
}

func participantIsAlive(participants []Participant, id string) bool {
	for _, participant := range participants {
		if participant.ID == id {
			return participant.Status == Alive
		}
	}
	return false
}

func defeatStatus(cause EliminationCause, simultaneousFinalDefeat bool) ParticipantStatus {
	if cause == TechnicalTimeout && !simultaneousFinalDefeat {
		return TechnicalDefeat
	}
	return Defeat
}

func awardedXP(place PlaceRange, cause EliminationCause, simultaneousFinalDefeat bool, rewards catalog.MatchRewards) int64 {
	if cause == TechnicalTimeout || cause == VoluntaryLeave {
		return int64(rewards.TechnicalDefeat)
	}
	if simultaneousFinalDefeat {
		return int64(rewards.SimultaneousFinalDefeat)
	}

	switch place.To {
	case 1:
		return int64(rewards.Winner)
	case 2:
		return int64(rewards.Second)
	case 3:
		return int64(rewards.Third)
	default:
		return int64(rewards.Fourth)
	}
}

func cloneState(state State) State {
	clone := state
	clone.Participants = make([]Participant, len(state.Participants))
	for index, participant := range state.Participants {
		clone.Participants[index] = participant
		clone.Participants[index].ConfirmedLoot = append([]Loot(nil), participant.ConfirmedLoot...)
	}
	return clone
}
