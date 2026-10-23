// Package energy persists energy commands through the accepted D03 operation
// transaction kernel.
package energy

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	domain "github.com/Stasyamba/BombersOpensource/server/internal/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/jackc/pgx/v5"
)

// Action is the bounded D06 mutation that may be composed into a caller-owned
// D03 effect. D09/D11 retain ownership of match lifecycle and results.
type Action string

const (
	MaterializeAction  Action = "materialize"
	ReserveAction      Action = "reserve"
	CommitAction       Action = "commit"
	ReleaseAction      Action = "release"
	RefundAction       Action = "refund"
	LevelMinimumAction Action = "level_minimum"
)

// Mutation identifies one profile energy transition under profile and, where
// applicable, match locks already acquired by the accepted D03 kernel.
type Mutation struct {
	Action        Action
	ProfileID     string
	MatchID       string
	ReadyRevision int
	At            time.Time
}

// Applied is the typed result that a caller includes in its D03 outcome. The
// implementation owns the corresponding profile_energy, reservation, and
// energy_entries writes in the supplied transaction.
type Applied struct {
	State  domain.State
	Reason string
}

// Command declares one versioned profile operation. Operation must declare the
// same existing profile as ProfileID; At is the server-controlled materialize
// time used by the domain calculation.
type Command struct {
	Operation operation.EffectInput
	ProfileID string
	At        time.Time
}

// ReservationCommand additionally identifies the single current reservation
// for a match participant revision.
type ReservationCommand struct {
	Command
	MatchID       string
	ReadyRevision int
}

// Receipt contains the durable D03 receipt and the profile energy state that
// its outcome describes. Replays return that same durable outcome.
type Receipt struct {
	State     domain.State
	Operation operation.EffectReceipt
}

// Store is a consumer of D03. It must not add a second retry, transaction, or
// idempotency loop around the operation store.
type Store struct {
	operations *operation.Store
}

func New(operations *operation.Store) *Store {
	return &Store{operations: operations}
}

// Apply composes exactly one energy mutation into a caller-owned D03
// transaction. It neither starts/commits a transaction nor retries. The
// caller supplies D03's live tx and EffectContext, then owns any match,
// participant, XP, or result rows in that same transaction.
func (s *Store) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext, mutation Mutation) (Applied, error) {
	if tx == nil || mutation.ProfileID == "" || mutation.At.IsZero() || mutation.ReadyRevision < 0 {
		return Applied{}, domain.ErrInvalidState
	}
	before, err := loadState(ctx, tx, mutation.ProfileID)
	if err != nil {
		return Applied{}, err
	}

	after, reason, err := applyDomain(before, mutation)
	if err != nil {
		return Applied{}, err
	}
	if err := applyReservation(ctx, tx, effect, mutation); err != nil {
		return Applied{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE profile_energy SET units=$1,reserved_units=$2,regen_anchor_at=$3 WHERE profile_id=$4", after.Units, after.ReservedUnits, after.RegenAnchorAt, mutation.ProfileID); err != nil {
		return Applied{}, fmt.Errorf("update profile energy: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO energy_entries (operation_id,profile_id,units_delta,reserved_delta,units_after,reserved_after,reason,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)", effect.OperationID, mutation.ProfileID, after.Units-before.Units, after.ReservedUnits-before.ReservedUnits, after.Units, after.ReservedUnits, reason, effect.Now); err != nil {
		return Applied{}, fmt.Errorf("insert energy entry: %w", err)
	}
	return Applied{State: copyState(after), Reason: reason}, nil
}

func (s *Store) Materialize(ctx context.Context, command Command) (Receipt, error) {
	return s.execute(ctx, command, Mutation{Action: MaterializeAction, ProfileID: command.ProfileID, At: command.At})
}

func (s *Store) Reserve(ctx context.Context, command ReservationCommand) (Receipt, error) {
	if !validReservationCommand(command) {
		return Receipt{}, operation.ErrInvalidEffect
	}
	return s.execute(ctx, command.Command, Mutation{Action: ReserveAction, ProfileID: command.ProfileID, MatchID: command.MatchID, ReadyRevision: command.ReadyRevision, At: command.At})
}

func (s *Store) ReleaseReservation(ctx context.Context, command ReservationCommand) (Receipt, error) {
	if !validReservationCommand(command) {
		return Receipt{}, operation.ErrInvalidEffect
	}
	return s.execute(ctx, command.Command, Mutation{Action: ReleaseAction, ProfileID: command.ProfileID, MatchID: command.MatchID, ReadyRevision: command.ReadyRevision, At: command.At})
}

func (s *Store) ApplyLevelMinimum(ctx context.Context, command Command) (Receipt, error) {
	return s.execute(ctx, command, Mutation{Action: LevelMinimumAction, ProfileID: command.ProfileID, At: command.At})
}

type effect struct {
	store    *Store
	mutation Mutation
}

type outcome struct {
	ProfileID     string     `json:"profile_id"`
	Units         int64      `json:"units"`
	ReservedUnits int        `json:"reserved_units"`
	RegenAnchorAt *time.Time `json:"regen_anchor_at"`
	Reason        string     `json:"reason"`
}

func (e effect) Apply(ctx context.Context, tx pgx.Tx, effectContext operation.EffectContext) (operation.EffectResult, error) {
	var version int64
	if err := tx.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", e.mutation.ProfileID).Scan(&version); err != nil {
		return operation.EffectResult{}, fmt.Errorf("read locked profile version: %w", err)
	}
	applied, err := e.store.Apply(ctx, tx, effectContext, e.mutation)
	if err != nil {
		return operation.EffectResult{}, err
	}
	payload, err := json.Marshal(outcome{ProfileID: e.mutation.ProfileID, Units: applied.State.Units, ReservedUnits: applied.State.ReservedUnits, RegenAnchorAt: applied.State.RegenAnchorAt, Reason: applied.Reason})
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("marshal energy outcome: %w", err)
	}
	return operation.EffectResult{
		Outcome: payload,
		VersionWrites: []operation.VersionWrite{{
			ProfileID:       e.mutation.ProfileID,
			ExpectedVersion: version,
			Version:         version + 1,
		}},
		Outbox: []operation.OutboxDescriptor{{
			ProfileID:      e.mutation.ProfileID,
			ProfileVersion: version + 1,
			Type:           applied.Reason,
			Payload:        payload,
		}},
	}, nil
}

func (s *Store) execute(ctx context.Context, command Command, mutation Mutation) (Receipt, error) {
	if s == nil || s.operations == nil || !validCommand(command) {
		return Receipt{}, operation.ErrInvalidEffect
	}
	input := command.Operation
	input.ExistingProfiles = append([]operation.ProfileExpectation(nil), input.ExistingProfiles...)
	// The D03 kernel locks this profile before the effect. A wildcard outer
	// expectation lets an idempotent concurrent retry reach the operation-key
	// replay path; the effect reads that lock's exact version for its write.
	input.ExistingProfiles[0].ExpectedVersion = 0
	receipt, err := s.operations.ExecuteEffect(ctx, input, effect{store: s, mutation: mutation})
	if err != nil {
		return Receipt{}, err
	}
	if err := canonicalizeReceipt(&receipt); err != nil {
		return Receipt{}, err
	}
	var stored outcome
	if err := json.Unmarshal(receipt.Outcome, &stored); err != nil {
		return Receipt{}, fmt.Errorf("decode energy operation outcome: %w", err)
	}
	if stored.ProfileID != command.ProfileID || stored.Reason == "" {
		return Receipt{}, operation.ErrInvalidEffect
	}
	return Receipt{State: copyState(domain.State{Units: stored.Units, ReservedUnits: stored.ReservedUnits, RegenAnchorAt: stored.RegenAnchorAt}), Operation: receipt}, nil
}

func canonicalizeReceipt(receipt *operation.EffectReceipt) error {
	outcome, err := canonicalJSON(receipt.Outcome)
	if err != nil {
		return fmt.Errorf("canonicalize energy operation outcome: %w", err)
	}
	receipt.Outcome = outcome
	for profileIndex := range receipt.Profiles {
		for outboxIndex := range receipt.Profiles[profileIndex].Outboxes {
			payload, err := canonicalJSON(receipt.Profiles[profileIndex].Outboxes[outboxIndex].Payload)
			if err != nil {
				return fmt.Errorf("canonicalize energy outbox payload: %w", err)
			}
			receipt.Profiles[profileIndex].Outboxes[outboxIndex].Payload = payload
		}
	}
	return nil
}

func canonicalJSON(input json.RawMessage) (json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(input))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(encoded), nil
}

func validCommand(command Command) bool {
	if command.ProfileID == "" || command.At.IsZero() || command.Operation.RequestProfileID == nil || *command.Operation.RequestProfileID != command.ProfileID || len(command.Operation.ExistingProfiles) != 1 {
		return false
	}
	return command.Operation.ExistingProfiles[0].ProfileID == command.ProfileID
}

func validReservationCommand(command ReservationCommand) bool {
	if !validCommand(command.Command) || command.MatchID == "" || command.Operation.ExistingMatchID == nil {
		return false
	}
	return *command.Operation.ExistingMatchID == command.MatchID
}

func loadState(ctx context.Context, tx pgx.Tx, profileID string) (domain.State, error) {
	var state domain.State
	if err := tx.QueryRow(ctx, "SELECT units,reserved_units,regen_anchor_at FROM profile_energy WHERE profile_id=$1 FOR UPDATE", profileID).Scan(&state.Units, &state.ReservedUnits, &state.RegenAnchorAt); err != nil {
		return domain.State{}, fmt.Errorf("lock profile energy: %w", err)
	}
	return copyState(state), nil
}

func applyDomain(before domain.State, mutation Mutation) (domain.State, string, error) {
	switch mutation.Action {
	case MaterializeAction:
		after, err := domain.Materialize(before, mutation.At)
		return after, "energy.materialized", err
	case ReserveAction:
		after, err := domain.Reserve(before, mutation.At)
		return after, "energy.reserved", err
	case CommitAction:
		after, err := domain.CommitReservation(before, mutation.At)
		return after, "energy.committed", err
	case ReleaseAction:
		after, err := domain.ReleaseReservation(before, mutation.At)
		return after, "energy.released", err
	case RefundAction:
		after, err := domain.RefundEntry(before, mutation.At)
		return after, "energy.refunded", err
	case LevelMinimumAction:
		after, err := domain.ApplyLevelMinimum(before, mutation.At)
		return after, "energy.level_minimum", err
	default:
		return domain.State{}, "", domain.ErrInvalidState
	}
}

func applyReservation(ctx context.Context, tx pgx.Tx, effect operation.EffectContext, mutation Mutation) error {
	switch mutation.Action {
	case MaterializeAction, LevelMinimumAction:
		return nil
	case ReserveAction:
		if mutation.MatchID == "" {
			return domain.ErrInvalidState
		}
		if err := requireCurrentReadyRevision(ctx, tx, mutation); err != nil {
			return err
		}
		id, err := newUUID()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO energy_reservations (id,match_id,profile_id,ready_revision,units,state,created_at,closed_at) VALUES ($1,$2,$3,$4,$5,'reserved',$6,NULL)", id, mutation.MatchID, mutation.ProfileID, mutation.ReadyRevision, domain.EntryCost, effect.Now); err != nil {
			return fmt.Errorf("insert energy reservation: %w", err)
		}
		return nil
	case CommitAction:
		return closeReservation(ctx, tx, effect, mutation, "reserved", "committed")
	case ReleaseAction:
		return closeReservation(ctx, tx, effect, mutation, "reserved", "released")
	case RefundAction:
		return requireReservation(ctx, tx, mutation, "committed")
	default:
		return domain.ErrInvalidState
	}
}

func requireCurrentReadyRevision(ctx context.Context, tx pgx.Tx, mutation Mutation) error {
	var readyRevision int
	err := tx.QueryRow(ctx, "SELECT ready_revision FROM match_participants WHERE match_id=$1 AND profile_id=$2 FOR UPDATE", mutation.MatchID, mutation.ProfileID).Scan(&readyRevision)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrInvalidState
	}
	if err != nil {
		return fmt.Errorf("lock match participant readiness: %w", err)
	}
	if readyRevision != mutation.ReadyRevision {
		return domain.ErrInvalidState
	}
	return nil
}

func closeReservation(ctx context.Context, tx pgx.Tx, effect operation.EffectContext, mutation Mutation, from, to string) error {
	if err := requireReservation(ctx, tx, mutation, from); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE energy_reservations SET state=$1,closed_at=$2 WHERE match_id=$3 AND profile_id=$4 AND ready_revision=$5 AND state=$6", to, effect.Now, mutation.MatchID, mutation.ProfileID, mutation.ReadyRevision, from); err != nil {
		return fmt.Errorf("close energy reservation: %w", err)
	}
	return nil
}

func requireReservation(ctx context.Context, tx pgx.Tx, mutation Mutation, state string) error {
	if mutation.MatchID == "" {
		return domain.ErrNoReservation
	}
	var id string
	err := tx.QueryRow(ctx, "SELECT id FROM energy_reservations WHERE match_id=$1 AND profile_id=$2 AND ready_revision=$3 AND state=$4 FOR UPDATE", mutation.MatchID, mutation.ProfileID, mutation.ReadyRevision, state).Scan(&id)
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNoReservation
	}
	return fmt.Errorf("lock energy reservation: %w", err)
}

func copyState(state domain.State) domain.State {
	if state.RegenAnchorAt == nil {
		return domain.State{Units: state.Units, ReservedUnits: state.ReservedUnits}
	}
	anchor := *state.RegenAnchorAt
	anchor = anchor.UTC()
	return domain.State{Units: state.Units, ReservedUnits: state.ReservedUnits, RegenAnchorAt: &anchor}
}

func newUUID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate energy reservation id: %w", err)
	}
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16]), nil
}
