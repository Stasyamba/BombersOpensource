// Package operation defines the durable boundary for one economic operation.
package operation

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	"github.com/jackc/pgx/v5"
)

var (
	// ErrConflict means an existing operation key has a different request hash.
	ErrConflict = errors.New("operation request conflicts with an existing key")
	// ErrReplayNotFound means a replay-only request has no committed operation.
	ErrReplayNotFound = errors.New("operation receipt was not found")
	// ErrOutcomeUnknown means COMMIT may have succeeded but its response was lost.
	ErrOutcomeUnknown = errors.New("operation outcome is unknown; resolve by key")
	// ErrStaleGeneration means a previous runtime owner attempted a write.
	ErrStaleGeneration = errors.New("operation owner generation is stale")
	// ErrCommitResponseLost is a controlled test fault after a successful COMMIT.
	ErrCommitResponseLost = errors.New("operation commit response lost")
	// ErrInvalidEffect means a trusted effect contradicted its declared profile
	// set, version writes, or outbox descriptors.
	ErrInvalidEffect = errors.New("operation effect violates declared profiles")
)

// Request is the canonical, durable input for an economic operation. RequestHash
// is exactly 32 bytes and identifies every semantically relevant request field.
type Request struct {
	OperationKey       string
	RequestHash        []byte
	Kind               string
	ProfileID          string
	ExpectedGeneration int64
	Currency           string
	Delta              int64
	MaxBalance         int64 // Optional upper bound enforced under the wallet lock.
	Reason             string
	Outcome            json.RawMessage
	OutboxType         string
	OutboxPayload      json.RawMessage
	ReplayOnly         bool // Resolve a matching receipt without applying a new effect.
}

// Result is the durable receipt returned by Execute or Resolve. Replay says
// this call reused an already committed operation; it does not alter Outcome.
type Result struct {
	OperationID    string
	Outcome        json.RawMessage
	ProfileVersion int64
	Replay         bool
}

// EffectInput is the common durable-operation input for trusted storage
// domains. ExistingMatchID declares the one existing match root, when needed;
// the kernel locks it after the generation fence and before profiles.
// ExistingProfiles are copied and sorted before their FOR UPDATE locks; every
// existing profile whose version may change must appear exactly once. An empty
// profile slice is reserved for trusted profile creation effects.
type EffectInput struct {
	OperationKey       string
	RequestHash        []byte
	Kind               string
	ExpectedGeneration int64
	// ExistingMatchID is nil for operations without an existing match and for
	// effects that create a new match. A non-nil ID must already exist; the
	// kernel locks that matches row FOR UPDATE before any profile root.
	ExistingMatchID *string
	// RequestProfileID is the nullable operations.request_profile_id. It is nil
	// for server effects. An existing requester must be one locked profile; with
	// an empty lock set it declares the one fresh profile the effect will create.
	RequestProfileID *string
	ExistingProfiles []ProfileExpectation
}

// ProfileExpectation identifies one existing locked profile and its version
// observed by the domain before it submitted the operation.
type ProfileExpectation struct {
	ProfileID       string
	ExpectedVersion int64
}

// EffectContext is supplied only by the common kernel to a trusted storage
// domain after the generation fence, receipt check, declared existing-match
// lock, and deterministic existing-profile locks. It never accepts client SQL,
// RNG, or callbacks from a world owner.
type EffectContext struct {
	OperationID string
	Now         time.Time
}

// Effect performs domain SQL and its matching domain journal rows in the same
// transaction. The common kernel owns operations, profile-version writes,
// outbox writes, retry, commit resolution, and cleanup.
type Effect interface {
	Apply(context.Context, pgx.Tx, EffectContext) (EffectResult, error)
}

// EffectResult returns typed common descriptors after the domain effect. A
// VersionWrite for an existing profile must match EffectInput.ExistingProfiles.
// Created is valid only for a RequestProfileID that the kernel confirmed did
// not exist before Apply and that the trusted effect created at Version.
type EffectResult struct {
	Outcome       json.RawMessage
	VersionWrites []VersionWrite
	Outbox        []OutboxDescriptor
	// NoOp records an unchanged decision under the operation key without a
	// profile version write or outbox event. The effect must not mutate data.
	NoOp bool
}

const EffectReceiptFormat = "operation-effect-v1"

// EffectReceipt is the deterministic multi-profile durable receipt for the
// generic path. Profiles sort by ID; each profile's outboxes sort by type then
// generated ID. The versioned envelope is stored in operations.result and is
// read by ResolveEffect without an ambiguous outbox join.
type EffectReceipt struct {
	Format      string           `json:"format"`
	OperationID string           `json:"operation_id"`
	Outcome     json.RawMessage  `json:"outcome"`
	Profiles    []ProfileReceipt `json:"profiles"`
	Replay      bool             `json:"-"`
}

type ProfileReceipt struct {
	ProfileID string          `json:"profile_id"`
	Version   int64           `json:"version"`
	Outboxes  []OutboxReceipt `json:"outboxes"`
}

type OutboxReceipt struct {
	ID      string          `json:"id"`
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload"`
}

type VersionWrite struct {
	ProfileID       string
	ExpectedVersion int64
	Version         int64
	Created         bool
}

type OutboxDescriptor struct {
	ProfileID      string
	ProfileVersion int64
	Type           string
	Payload        json.RawMessage
}

// integrationFaults are inaccessible to production callers. The integration
// build exposes a narrow constructor solely to observe real pgx transaction
// ordering; production code can only call New.
type integrationFaults struct {
	AfterBegin   func(context.Context, pgx.Tx, int) error
	AfterFence   func(context.Context, pgx.Tx, int64, int) error
	BeforeCommit func(context.Context, pgx.Tx, int) error
	AfterCommit  func(context.Context, int) error
}

// Store uses the accepted D02 storage pool. Execute and ExecuteEffect are two
// adapters over one transaction kernel: Execute supplies the legacy wallet
// effect and preserves its raw operations.result/Result contract, while
// ExecuteEffect stores and returns the versioned EffectReceipt envelope.
type Store struct {
	pool   *storagepool.Pool
	faults integrationFaults
}

// New constructs an operation store over the accepted D02 PostgreSQL pool.
func New(pool *storagepool.Pool) *Store {
	return &Store{pool: pool}
}

// Execute adapts the legacy wallet request to the common operation kernel. It
// atomically records the effect, journal, profile version, and outbox event and
// retains the legacy raw operations.result and Result shapes. A retry starts
// from the runtime fence again; no decision or lock is reused.
func (s *Store) Execute(ctx context.Context, request Request) (Result, error) {
	input := EffectInput{
		OperationKey:       request.OperationKey,
		RequestHash:        append([]byte(nil), request.RequestHash...),
		Kind:               request.Kind,
		ExpectedGeneration: request.ExpectedGeneration,
		RequestProfileID:   &request.ProfileID,
		ExistingProfiles:   []ProfileExpectation{{ProfileID: request.ProfileID}},
	}
	result, err := s.executeKernel(ctx, kernelRequest{
		input:  input,
		effect: legacyWalletEffect{request: request},
		encode: func(receipt EffectReceipt) (json.RawMessage, error) {
			return append(json.RawMessage(nil), receipt.Outcome...), nil
		},
		legacy:     true,
		replayOnly: request.ReplayOnly,
	})
	if err != nil {
		return Result{}, err
	}
	return legacyResult(result), nil
}

// ExecuteEffect is the reusable entrypoint to the same operation kernel used by
// Execute. Trusted effects own domain SQL and domain journals; the kernel owns
// the generation/match/profile root locks, operation, versions, outbox,
// retries, COMMIT resolution, and cleanup.
func (s *Store) ExecuteEffect(ctx context.Context, input EffectInput, effect Effect) (EffectReceipt, error) {
	result, err := s.executeKernel(ctx, kernelRequest{
		input:  input,
		effect: effect,
		encode: encodeEffectReceipt,
	})
	if err != nil {
		return EffectReceipt{}, err
	}
	return decodeEffectReceipt(result)
}

// ResolveEffect returns the versioned generic receipt envelope by operation
// key. It is separate from legacy Resolve so wallet callers retain Result.
func (s *Store) ResolveEffect(ctx context.Context, operationKey string) (EffectReceipt, error) {
	result, found, err := s.readOperation(ctx, operationKey)
	if err != nil {
		return EffectReceipt{}, err
	}
	if !found {
		return EffectReceipt{}, pgx.ErrNoRows
	}
	return decodeEffectReceipt(kernelResult{record: result})
}

// Resolve reads the durable receipt for a key after an unknown outcome.
func (s *Store) Resolve(ctx context.Context, operationKey string) (Result, error) {
	receipt, found, err := s.readOperation(ctx, operationKey)
	if err != nil {
		return Result{}, err
	}
	if !found {
		return Result{}, pgx.ErrNoRows
	}
	return legacyResult(kernelResult{record: receipt}), nil
}
