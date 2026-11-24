// Package session owns durable session creation and timeout transitions. It
// delegates idempotency, runtime fencing, version/outbox journals and unknown
// commit resolution to the shared operation kernel.
package session

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrActive          = errors.New("session is already active")
	ErrProfileMismatch = errors.New("timed out session profile does not match manager state")
	ErrInvalidInput    = errors.New("storage session input is invalid")
)

type Store struct {
	operations *operation.Store
	profiles   *profilestore.Store
}

func New(operations *operation.Store, profiles *profilestore.Store) *Store {
	return &Store{operations: operations, profiles: profiles}
}

type FirstLoginInput struct {
	OperationKey       string
	RequestHash        []byte
	Kind               string
	ExpectedGeneration int64
	ProfileID          string
	SessionID          string
	Nickname           nickname.Normalized
	TokenHash          [sha256.Size]byte
	Generation         int64
	Starter            catalog.StarterProfile
	IsBot              bool
	BotSlot            int
	BotStarterColor    string
}

type KnownLoginInput struct {
	OperationKey       string
	RequestHash        []byte
	Kind               string
	ExpectedGeneration int64
	ProfileID          string
	SessionID          string
	TokenHash          [sha256.Size]byte
	Generation         int64
}

type TimeoutInput struct {
	OperationKey       string
	RequestHash        []byte
	Kind               string
	ExpectedGeneration int64
	SessionID          string
	ProfileID          string
}

type LoginReceipt struct {
	Profile   domain.Snapshot
	Operation operation.EffectReceipt
}

func (s *Store) FirstLogin(ctx context.Context, input FirstLoginInput) (LoginReceipt, error) {
	if s == nil || s.operations == nil || s.profiles == nil || !validFirstLogin(input) {
		return LoginReceipt{}, ErrInvalidInput
	}
	effect := &firstLoginEffect{store: s.profiles, input: input}
	receipt, err := s.operations.ExecuteEffect(ctx, operation.EffectInput{
		OperationKey: input.OperationKey, RequestHash: input.RequestHash, Kind: input.Kind,
		ExpectedGeneration: input.ExpectedGeneration, RequestProfileID: &input.ProfileID,
	}, effect)
	if err != nil {
		return LoginReceipt{}, err
	}
	return LoginReceipt{Profile: effect.profile, Operation: receipt}, nil
}

func (s *Store) KnownLogin(ctx context.Context, input KnownLoginInput) (operation.EffectReceipt, error) {
	if s == nil || s.operations == nil || !validKnownLogin(input) {
		return operation.EffectReceipt{}, ErrInvalidInput
	}
	return s.operations.ExecuteEffect(ctx, operation.EffectInput{
		OperationKey: input.OperationKey, RequestHash: input.RequestHash, Kind: input.Kind,
		ExpectedGeneration: input.ExpectedGeneration,
	}, knownLoginEffect{input: input})
}

func (s *Store) Timeout(ctx context.Context, input TimeoutInput) (operation.EffectReceipt, error) {
	if s == nil || s.operations == nil || !validTimeout(input) {
		return operation.EffectReceipt{}, ErrInvalidInput
	}
	return s.operations.ExecuteEffect(ctx, operation.EffectInput{
		OperationKey: input.OperationKey, RequestHash: input.RequestHash, Kind: input.Kind,
		ExpectedGeneration: input.ExpectedGeneration,
	}, timeoutEffect{input: input})
}

func validFirstLogin(input FirstLoginInput) bool {
	return input.OperationKey != "" && len(input.RequestHash) == sha256.Size && input.Kind != "" && input.ProfileID != "" && input.SessionID != "" && input.Nickname.Key != "" && input.Nickname.Display != "" && input.Generation > 0 && input.ExpectedGeneration > 0 && input.Starter.SelectedCharacter != ""
}
func validKnownLogin(input KnownLoginInput) bool {
	return input.OperationKey != "" && len(input.RequestHash) == sha256.Size && input.Kind != "" && input.ProfileID != "" && input.SessionID != "" && input.Generation > 0 && input.ExpectedGeneration > 0
}
func validTimeout(input TimeoutInput) bool {
	return input.OperationKey != "" && len(input.RequestHash) == sha256.Size && input.Kind != "" && input.SessionID != "" && input.ProfileID != "" && input.ExpectedGeneration > 0
}

type firstLoginEffect struct {
	store   *profilestore.Store
	input   FirstLoginInput
	profile domain.Snapshot
}

func (effect *firstLoginEffect) Apply(ctx context.Context, tx pgx.Tx, op operation.EffectContext) (operation.EffectResult, error) {
	profile, created, err := effect.store.CreateOrLoad(ctx, tx, domain.CreateInput{
		ProfileID: effect.input.ProfileID, Nickname: effect.input.Nickname, Starter: effect.input.Starter,
		Now: op.Now, IsBot: effect.input.IsBot, BotSlot: effect.input.BotSlot, BotStarterColor: effect.input.BotStarterColor,
	}, op.OperationID)
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("create login profile: %w", err)
	}
	if !created {
		return operation.EffectResult{}, ErrActive
	}
	if effect.input.IsBot {
		_, err = tx.Exec(ctx, `INSERT INTO sessions (id,profile_id,token_hash,owner_generation,created_at,ended_at,end_reason) VALUES ($1,$2,$3,$4,$5,$5,'timeout')`, effect.input.SessionID, profile.ID, effect.input.TokenHash[:], effect.input.Generation, op.Now)
	} else {
		err = insertSession(ctx, tx, effect.input.SessionID, profile.ID, effect.input.TokenHash[:], effect.input.Generation, op.Now)
	}
	if err != nil {
		return operation.EffectResult{}, err
	}
	effect.profile = profile
	outcome, err := json.Marshal(map[string]string{"status": "created", "profile_id": profile.ID, "session_id": effect.input.SessionID})
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("encode login outcome: %w", err)
	}
	payload, err := json.Marshal(map[string]string{"profile_id": profile.ID})
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("encode profile created event: %w", err)
	}
	return operation.EffectResult{Outcome: outcome, VersionWrites: []operation.VersionWrite{{ProfileID: profile.ID, Version: 1, Created: true}}, Outbox: []operation.OutboxDescriptor{{ProfileID: profile.ID, ProfileVersion: 1, Type: "profile.created", Payload: payload}}}, nil
}

type knownLoginEffect struct{ input KnownLoginInput }

func (effect knownLoginEffect) Apply(ctx context.Context, tx pgx.Tx, op operation.EffectContext) (operation.EffectResult, error) {
	if err := insertSession(ctx, tx, effect.input.SessionID, effect.input.ProfileID, effect.input.TokenHash[:], effect.input.Generation, op.Now); err != nil {
		return operation.EffectResult{}, err
	}
	outcome, err := json.Marshal(map[string]string{"status": "created", "profile_id": effect.input.ProfileID, "session_id": effect.input.SessionID})
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("encode known login outcome: %w", err)
	}
	return operation.EffectResult{Outcome: outcome}, nil
}

type timeoutEffect struct{ input TimeoutInput }

func (effect timeoutEffect) Apply(ctx context.Context, tx pgx.Tx, op operation.EffectContext) (operation.EffectResult, error) {
	var profileID string
	err := tx.QueryRow(ctx, `UPDATE sessions SET ended_at=$1,end_reason='timeout' WHERE id=$2 AND ended_at IS NULL RETURNING profile_id`, op.Now, effect.input.SessionID).Scan(&profileID)
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("end timed out session: %w", err)
	}
	if profileID != effect.input.ProfileID {
		return operation.EffectResult{}, ErrProfileMismatch
	}
	outcome, err := json.Marshal(map[string]string{"status": "timeout", "profile_id": profileID, "session_id": effect.input.SessionID})
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("encode timeout outcome: %w", err)
	}
	return operation.EffectResult{Outcome: outcome}, nil
}

func insertSession(ctx context.Context, tx pgx.Tx, sessionID, profileID string, tokenHash []byte, generation int64, now time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO sessions (id,profile_id,token_hash,owner_generation,created_at,ended_at,end_reason) VALUES ($1,$2,$3,$4,$5,NULL,NULL)`, sessionID, profileID, tokenHash, generation, now)
	if err == nil {
		return nil
	}
	var databaseError *pgconn.PgError
	if errors.As(err, &databaseError) && databaseError.Code == "23505" {
		return ErrActive
	}
	return fmt.Errorf("insert session: %w", err)
}
