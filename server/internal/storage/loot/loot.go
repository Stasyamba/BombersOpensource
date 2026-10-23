// Package loot persists a world-confirmed loot recipient through the shared
// durable-operation kernel.
package loot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/jackc/pgx/v5"
)

var (
	// ErrAlreadyClaimed means another durable claim owns the match entity.
	ErrAlreadyClaimed = errors.New("loot entity is already claimed")
	// ErrMatchNotRunning means a new claim cannot be recorded after a terminal
	// match transition. A replay of a durable claim must still succeed.
	ErrMatchNotRunning = errors.New("loot claim requires a running match")
)

// ClaimInput is trusted server-side input. The world selects the recipient and
// amount before this boundary; browser coordinates and client-provided amounts
// are not accepted here.
type ClaimInput struct {
	OperationKey       string
	RequestHash        []byte
	ExpectedGeneration int64
	// ExpectedProfileVersion is the actual recipient version observed when the
	// world accepted this claim; it must never be replaced by a test constant.
	ExpectedProfileVersion int64
	MatchID                string
	EntityID               int64
	ProfileID              string
	Kind                   string
	Amount                 int64
	ClaimedAtMS            int64
}

// Receipt is the durable fact returned for the original claim and every
// same-key replay. Operation exposes the D03 version/outbox receipt without
// opening a second transaction or retry loop.
type Receipt struct {
	MatchID     string
	EntityID    int64
	ProfileID   string
	Kind        string
	Amount      int64
	ClaimedAtMS int64
	Operation   operation.EffectReceipt
}

// Store delegates transaction ownership, locks, idempotency, versions, outbox,
// retries, and COMMIT resolution to D03's ExecuteEffect kernel.
type Store struct{ operations *operation.Store }

// New constructs the D10 boundary over the accepted D03 operation store.
func New(operations *operation.Store) *Store { return &Store{operations: operations} }

// Claim records a trusted world claim through one D03 effect. Same-key replays
// are resolved by D03 before the match-state check, so their original durable
// receipt remains available after the match becomes terminal.
func (s *Store) Claim(ctx context.Context, input ClaimInput) (Receipt, error) {
	if err := validInput(input); err != nil {
		return Receipt{}, err
	}
	matchID := input.MatchID
	profileID := input.ProfileID
	effectReceipt, err := s.operations.ExecuteEffect(ctx, operation.EffectInput{
		OperationKey:       input.OperationKey,
		RequestHash:        append([]byte(nil), input.RequestHash...),
		Kind:               "loot.claim",
		ExpectedGeneration: input.ExpectedGeneration,
		ExistingMatchID:    &matchID,
		RequestProfileID:   &profileID,
		ExistingProfiles: []operation.ProfileExpectation{{
			ProfileID:       input.ProfileID,
			ExpectedVersion: input.ExpectedProfileVersion,
		}},
	}, claimEffect{input: input})
	if err != nil {
		return Receipt{}, err
	}
	return receiptFromEffect(effectReceipt)
}

type claimEffect struct{ input ClaimInput }

func (e claimEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	var state string
	if err := tx.QueryRow(ctx, "SELECT state FROM matches WHERE id=$1", e.input.MatchID).Scan(&state); err != nil {
		return operation.EffectResult{}, fmt.Errorf("read locked match state: %w", err)
	}
	if state != "running" {
		return operation.EffectResult{}, ErrMatchNotRunning
	}

	var claimed bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM loot_claims WHERE match_id=$1 AND entity_id=$2)", e.input.MatchID, e.input.EntityID).Scan(&claimed); err != nil {
		return operation.EffectResult{}, fmt.Errorf("read existing loot claim: %w", err)
	}
	if claimed {
		return operation.EffectResult{}, ErrAlreadyClaimed
	}

	if _, err := tx.Exec(ctx, "INSERT INTO loot_claims (match_id,entity_id,profile_id,kind,amount,operation_id,claimed_at_ms) VALUES ($1,$2,$3,$4,$5,$6,$7)", e.input.MatchID, e.input.EntityID, e.input.ProfileID, e.input.Kind, e.input.Amount, effect.OperationID, e.input.ClaimedAtMS); err != nil {
		return operation.EffectResult{}, fmt.Errorf("insert loot claim: %w", err)
	}

	currency := currencyForKind(e.input.Kind)
	var balance int64
	if err := tx.QueryRow(ctx, "UPDATE wallets SET balance=balance+$1 WHERE profile_id=$2 AND currency=$3 RETURNING balance", e.input.Amount, e.input.ProfileID, currency).Scan(&balance); err != nil {
		return operation.EffectResult{}, fmt.Errorf("increase loot wallet: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO wallet_entries (operation_id,profile_id,currency,delta,balance_after,reason,created_at) VALUES ($1,$2,$3,$4,$5,'arena_loot_claim',$6)", effect.OperationID, e.input.ProfileID, currency, e.input.Amount, balance, effect.Now); err != nil {
		return operation.EffectResult{}, fmt.Errorf("insert loot wallet journal: %w", err)
	}

	outcome, err := json.Marshal(claimOutcome{
		MatchID:     e.input.MatchID,
		EntityID:    e.input.EntityID,
		ProfileID:   e.input.ProfileID,
		Kind:        e.input.Kind,
		Amount:      e.input.Amount,
		ClaimedAtMS: e.input.ClaimedAtMS,
	})
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("encode loot outcome: %w", err)
	}
	payload, err := json.Marshal(walletPayload{Currency: currency, Delta: e.input.Amount, Source: "loot"})
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("encode loot outbox payload: %w", err)
	}
	version := e.input.ExpectedProfileVersion + 1
	return operation.EffectResult{
		Outcome: outcome,
		VersionWrites: []operation.VersionWrite{{
			ProfileID:       e.input.ProfileID,
			ExpectedVersion: e.input.ExpectedProfileVersion,
			Version:         version,
		}},
		Outbox: []operation.OutboxDescriptor{{
			ProfileID:      e.input.ProfileID,
			ProfileVersion: version,
			Type:           "profile.wallet.changed",
			Payload:        payload,
		}},
	}, nil
}

type claimOutcome struct {
	MatchID     string `json:"match_id"`
	EntityID    int64  `json:"entity_id"`
	ProfileID   string `json:"profile_id"`
	Kind        string `json:"kind"`
	Amount      int64  `json:"amount"`
	ClaimedAtMS int64  `json:"claimed_at_ms"`
}

type walletPayload struct {
	Currency string `json:"currency"`
	Delta    int64  `json:"delta"`
	Source   string `json:"source"`
}

func receiptFromEffect(effectReceipt operation.EffectReceipt) (Receipt, error) {
	var outcome claimOutcome
	if err := json.Unmarshal(effectReceipt.Outcome, &outcome); err != nil {
		return Receipt{}, fmt.Errorf("decode durable loot outcome: %w", err)
	}
	if outcome.MatchID == "" || outcome.ProfileID == "" || outcome.Kind == "" || outcome.Amount <= 0 || outcome.ClaimedAtMS < 0 {
		return Receipt{}, operation.ErrInvalidEffect
	}
	return Receipt{
		MatchID:     outcome.MatchID,
		EntityID:    outcome.EntityID,
		ProfileID:   outcome.ProfileID,
		Kind:        outcome.Kind,
		Amount:      outcome.Amount,
		ClaimedAtMS: outcome.ClaimedAtMS,
		Operation:   effectReceipt,
	}, nil
}

func validInput(input ClaimInput) error {
	if input.OperationKey == "" || len(input.RequestHash) != 32 || input.MatchID == "" || input.ProfileID == "" || input.Kind == "" || input.Amount <= 0 || input.ClaimedAtMS < 0 || input.ExpectedProfileVersion < 1 || currencyForKind(input.Kind) == "" {
		return operation.ErrInvalidEffect
	}
	return nil
}

func currencyForKind(kind string) string {
	if !strings.HasPrefix(kind, "resource.") {
		return ""
	}
	return strings.TrimPrefix(kind, "resource.")
}
