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
	"github.com/Stasyamba/BombersOpensource/server/internal/identity"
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
	ErrExternalAccount = errors.New("profile requires its verified external identity")
	ErrNicknameTaken   = errors.New("external profile nickname is already taken")
	ErrExternalBound   = errors.New("external identity is already bound")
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
	External           *identity.External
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
	External           *identity.External
}

// LoginOutcomeKey identifies one original login operation and its expected row.
type LoginOutcomeKey struct {
	OperationKey string
	ProfileID    string
	SessionID    string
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
	if s == nil || s.operations == nil || s.profiles == nil || !validFirstLogin(input) ||
		(input.External != nil && (!input.External.Valid() || input.IsBot)) {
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
	if s == nil || s.operations == nil || !validKnownLogin(input) || (input.External != nil && !input.External.Valid()) {
		return operation.EffectReceipt{}, ErrInvalidInput
	}
	return s.operations.ExecuteEffect(ctx, operation.EffectInput{
		OperationKey: input.OperationKey, RequestHash: input.RequestHash, Kind: input.Kind,
		ExpectedGeneration: input.ExpectedGeneration,
	}, knownLoginEffect{input: input})
}

func (s *Store) ResolveLogin(ctx context.Context, key LoginOutcomeKey) error {
	if s == nil || s.operations == nil || key.OperationKey == "" || key.ProfileID == "" || key.SessionID == "" {
		return ErrInvalidInput
	}
	receipt, err := s.operations.ResolveEffect(ctx, key.OperationKey)
	if err != nil {
		return err
	}
	var outcome struct {
		Status    string `json:"status"`
		ProfileID string `json:"profile_id"`
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(receipt.Outcome, &outcome); err != nil {
		return fmt.Errorf("decode login outcome: %w", err)
	}
	if outcome.Status != "created" || outcome.ProfileID != key.ProfileID || outcome.SessionID != key.SessionID {
		return ErrInvalidInput
	}
	return nil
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
		if effect.input.External != nil {
			return operation.EffectResult{}, ErrNicknameTaken
		}
		return operation.EffectResult{}, ErrActive
	}
	if key := effect.input.External; key != nil {
		if _, err := tx.Exec(ctx, `UPDATE profiles SET login_kind='external' WHERE id=$1`, profile.ID); err != nil {
			return operation.EffectResult{}, fmt.Errorf("mark externally authenticated profile: %w", err)
		}
		tag, err := tx.Exec(ctx, `INSERT INTO external_identities (provider,subject,profile_id) VALUES ($1,$2,$3)
			ON CONFLICT (provider,subject) DO NOTHING`, key.Provider, key.Subject, profile.ID)
		if err != nil {
			return operation.EffectResult{}, fmt.Errorf("bind external profile: %w", err)
		}
		if tag.RowsAffected() != 1 {
			return operation.EffectResult{}, ErrExternalBound
		}
	}
	if effect.input.IsBot {
		_, err = tx.Exec(ctx, `INSERT INTO sessions (id,profile_id,token_hash,owner_generation,created_at,ended_at,end_reason) VALUES ($1,$2,$3,$4,$5,$5,'timeout')`, effect.input.SessionID, profile.ID, effect.input.TokenHash[:], effect.input.Generation, op.Now)
	} else {
		err = insertSession(ctx, tx, effect.input.SessionID, profile.ID, effect.input.TokenHash[:], effect.input.Generation, op.Now, effect.input.External != nil)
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
	var allowed bool
	var err error
	if key := effect.input.External; key != nil {
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM external_identities
			WHERE profile_id=$1 AND provider=$2 AND subject=$3)`, effect.input.ProfileID, key.Provider, key.Subject).Scan(&allowed)
	} else {
		err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM profiles WHERE id=$1 AND login_kind='nickname')`,
			effect.input.ProfileID).Scan(&allowed)
	}
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("verify login authority: %w", err)
	}
	if !allowed {
		return operation.EffectResult{}, ErrExternalAccount
	}
	if err := insertSession(ctx, tx, effect.input.SessionID, effect.input.ProfileID, effect.input.TokenHash[:], effect.input.Generation, op.Now, effect.input.External != nil); err != nil {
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

func insertSession(ctx context.Context, tx pgx.Tx, sessionID, profileID string, tokenHash []byte, generation int64, now time.Time, external bool) error {
	kind := "nickname"
	if external {
		kind = "external"
	}
	_, err := tx.Exec(ctx, `INSERT INTO sessions (id,profile_id,token_hash,owner_generation,created_at,login_kind)
		VALUES ($1,$2,$3,$4,$5,$6)`, sessionID, profileID, tokenHash, generation, now, kind)
	if err == nil {
		return nil
	}
	var databaseError *pgconn.PgError
	if errors.As(err, &databaseError) && databaseError.Code == "23505" {
		return ErrActive
	}
	return fmt.Errorf("insert session: %w", err)
}
