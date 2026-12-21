package operation

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	maxAttempts     = 3
	rollbackTimeout = 2 * time.Second
)

type kernelRequest struct {
	input      EffectInput
	effect     Effect
	encode     func(EffectReceipt) (json.RawMessage, error)
	legacy     bool
	replayOnly bool
}

type operationRecord struct {
	id          string
	requestHash []byte
	result      json.RawMessage
	profiles    []ProfileReceipt
}

type kernelResult struct {
	record operationRecord
	replay bool
}

// executeKernel is the only D03 transaction loop. Both exported write
// entrypoints adapt their inputs to it; effects receive only the live pgx.Tx
// for domain rows and journals.
func (s *Store) executeKernel(ctx context.Context, request kernelRequest) (kernelResult, error) {
	input, err := normalizeInput(request.input)
	if err != nil {
		return kernelResult{}, err
	}
	request.input = input
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		result, committed, unknown, err := s.executeKernelAttempt(ctx, request, attempt)
		if err == nil {
			return result, nil
		}
		if committed || unknown {
			return kernelResult{}, fmt.Errorf("%w: %v", ErrOutcomeUnknown, err)
		}
		if isOperationKeyViolation(err) {
			existing, found, readErr := s.readOperation(ctx, input.OperationKey)
			if readErr == nil && found {
				if bytes.Equal(input.RequestHash, existing.requestHash) {
					return kernelResult{record: existing, replay: true}, nil
				}
				return kernelResult{}, ErrConflict
			}
		}
		if !isRetryable(err) || attempt == maxAttempts {
			return kernelResult{}, err
		}
		if err := waitRetry(ctx, attempt); err != nil {
			return kernelResult{}, err
		}
	}
	return kernelResult{}, ErrOutcomeUnknown
}

func (s *Store) executeKernelAttempt(ctx context.Context, request kernelRequest, attempt int) (kernelResult, bool, bool, error) {
	lease, err := s.pool.Acquire(ctx)
	if err != nil {
		return kernelResult{}, false, false, err
	}
	defer lease.Release()

	tx, err := lease.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return kernelResult{}, false, false, err
	}
	finished := false
	defer func() {
		if !finished {
			rollback(tx)
		}
	}()

	if err := callAfterBegin(ctx, s.faults.AfterBegin, tx, attempt); err != nil {
		return kernelResult{}, false, false, err
	}
	var generation int64
	if err := tx.QueryRow(ctx, "SELECT generation FROM runtime_control WHERE id=1 FOR SHARE").Scan(&generation); err != nil {
		return kernelResult{}, false, false, err
	}
	if generation != request.input.ExpectedGeneration {
		return kernelResult{}, false, false, ErrStaleGeneration
	}
	if err := callAfterFence(ctx, s.faults.AfterFence, tx, generation, attempt); err != nil {
		return kernelResult{}, false, false, err
	}

	if existing, found, err := readOperationFrom(ctx, tx, request.input.OperationKey); err != nil {
		return kernelResult{}, false, false, err
	} else if found {
		if !bytes.Equal(request.input.RequestHash, existing.requestHash) {
			return kernelResult{}, false, false, ErrConflict
		}
		if err := tx.Commit(ctx); err != nil {
			return kernelResult{}, false, !isRetryable(err), err
		}
		finished = true
		if err := callAfterCommit(ctx, s.faults.AfterCommit, attempt); err != nil {
			return kernelResult{}, true, false, err
		}
		return kernelResult{record: existing, replay: true}, true, false, nil
	}
	if request.replayOnly {
		return kernelResult{}, false, false, ErrReplayNotFound
	}

	if err := lockExistingMatch(ctx, tx, request.input.ExistingMatchID); err != nil {
		return kernelResult{}, false, false, err
	}
	locked, err := lockExistingProfiles(ctx, tx, request.input)
	if err != nil {
		return kernelResult{}, false, false, err
	}
	fresh, err := checkFreshRequester(ctx, tx, request.input)
	if err != nil {
		return kernelResult{}, false, false, err
	}

	operationID, err := newUUID()
	if err != nil {
		return kernelResult{}, false, false, err
	}
	now := time.Now().UTC()
	requester := request.input.RequestProfileID
	if fresh {
		requester = nil
	}
	if _, err := tx.Exec(ctx, "INSERT INTO operations (id,operation_key,kind,request_profile_id,request_hash,result,created_at) VALUES ($1,$2,$3,$4,$5,'{}'::jsonb,$6)", operationID, request.input.OperationKey, request.input.Kind, requester, request.input.RequestHash, now); err != nil {
		return kernelResult{}, false, false, err
	}
	if request.effect == nil {
		return kernelResult{}, false, false, ErrInvalidEffect
	}
	effectResult, err := request.effect.Apply(ctx, tx, EffectContext{OperationID: operationID, Now: now})
	if err != nil {
		return kernelResult{}, false, false, err
	}
	receipt, err := validateAndWriteEffect(ctx, tx, request, locked, fresh, operationID, now, effectResult)
	if err != nil {
		return kernelResult{}, false, false, err
	}
	stored, err := request.encode(receipt)
	if err != nil {
		return kernelResult{}, false, false, err
	}
	if _, err := tx.Exec(ctx, "UPDATE operations SET result=$1 WHERE id=$2", stored, operationID); err != nil {
		return kernelResult{}, false, false, err
	}
	if fresh {
		if _, err := tx.Exec(ctx, "UPDATE operations SET request_profile_id=$1 WHERE id=$2", *request.input.RequestProfileID, operationID); err != nil {
			return kernelResult{}, false, false, err
		}
	}
	if err := callBeforeCommit(ctx, s.faults.BeforeCommit, tx, attempt); err != nil {
		return kernelResult{}, false, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return kernelResult{}, false, !isRetryable(err), err
	}
	finished = true
	if err := callAfterCommit(ctx, s.faults.AfterCommit, attempt); err != nil {
		return kernelResult{}, true, false, err
	}
	return kernelResult{record: operationRecord{id: operationID, requestHash: append([]byte(nil), request.input.RequestHash...), result: append(json.RawMessage(nil), stored...), profiles: receipt.Profiles}}, true, false, nil
}

func normalizeInput(input EffectInput) (EffectInput, error) {
	input.RequestHash = append([]byte(nil), input.RequestHash...)
	input.ExistingProfiles = append([]ProfileExpectation(nil), input.ExistingProfiles...)
	sort.Slice(input.ExistingProfiles, func(i, j int) bool {
		return input.ExistingProfiles[i].ProfileID < input.ExistingProfiles[j].ProfileID
	})
	for index, profile := range input.ExistingProfiles {
		if profile.ProfileID == "" || (index > 0 && profile.ProfileID == input.ExistingProfiles[index-1].ProfileID) {
			return EffectInput{}, ErrInvalidEffect
		}
	}
	if input.RequestProfileID != nil {
		if *input.RequestProfileID == "" {
			return EffectInput{}, ErrInvalidEffect
		}
		if len(input.ExistingProfiles) > 0 && !containsProfile(input.ExistingProfiles, *input.RequestProfileID) {
			return EffectInput{}, ErrInvalidEffect
		}
	}
	return input, nil
}

func containsProfile(profiles []ProfileExpectation, id string) bool {
	index := sort.Search(len(profiles), func(index int) bool { return profiles[index].ProfileID >= id })
	return index < len(profiles) && profiles[index].ProfileID == id
}

func lockExistingMatch(ctx context.Context, tx pgx.Tx, matchID *string) error {
	if matchID == nil {
		return nil
	}
	var locked string
	return tx.QueryRow(ctx, "SELECT id FROM matches WHERE id=$1 FOR UPDATE", *matchID).Scan(&locked)
}

func lockExistingProfiles(ctx context.Context, tx pgx.Tx, input EffectInput) (map[string]int64, error) {
	locked := make(map[string]int64, len(input.ExistingProfiles))
	for _, expected := range input.ExistingProfiles {
		var version int64
		if err := tx.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1 FOR UPDATE", expected.ProfileID).Scan(&version); err != nil {
			return nil, err
		}
		if expected.ExpectedVersion > 0 && version != expected.ExpectedVersion {
			return nil, ErrInvalidEffect
		}
		locked[expected.ProfileID] = version
	}
	return locked, nil
}

func checkFreshRequester(ctx context.Context, tx pgx.Tx, input EffectInput) (bool, error) {
	if input.RequestProfileID == nil || len(input.ExistingProfiles) != 0 {
		return false, nil
	}
	var existing string
	err := tx.QueryRow(ctx, "SELECT id FROM profiles WHERE id=$1 FOR KEY SHARE", *input.RequestProfileID).Scan(&existing)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, ErrInvalidEffect
}

func validateAndWriteEffect(ctx context.Context, tx pgx.Tx, request kernelRequest, locked map[string]int64, fresh bool, operationID string, now time.Time, effect EffectResult) (EffectReceipt, error) {
	if !json.Valid(effect.Outcome) {
		return EffectReceipt{}, ErrInvalidEffect
	}
	if effect.NoOp && (fresh || len(effect.VersionWrites) != 0 || len(effect.Outbox) != 0 || len(locked) == 0) {
		return EffectReceipt{}, ErrInvalidEffect
	}
	versions, err := validateVersionWrites(ctx, tx, request, locked, fresh, effect.VersionWrites, effect.NoOp, now)
	if err != nil {
		return EffectReceipt{}, err
	}
	outboxes, err := writeOutboxes(ctx, tx, operationID, now, versions, effect.Outbox, request.legacy)
	if err != nil {
		return EffectReceipt{}, err
	}
	profiles := make([]ProfileReceipt, 0, len(versions))
	for id, version := range versions {
		profiles = append(profiles, ProfileReceipt{ProfileID: id, Version: version, Outboxes: outboxes[id]})
	}
	sort.Slice(profiles, func(i, j int) bool { return profiles[i].ProfileID < profiles[j].ProfileID })
	return EffectReceipt{Format: EffectReceiptFormat, OperationID: operationID, Outcome: append(json.RawMessage(nil), effect.Outcome...), Profiles: profiles}, nil
}

func validateVersionWrites(ctx context.Context, tx pgx.Tx, request kernelRequest, locked map[string]int64, fresh bool, writes []VersionWrite, noOp bool, now time.Time) (map[string]int64, error) {
	if noOp {
		return map[string]int64{}, nil
	}
	if fresh {
		if len(writes) != 1 || !writes[0].Created || request.input.RequestProfileID == nil || writes[0].ProfileID != *request.input.RequestProfileID || writes[0].Version < 1 {
			return nil, ErrInvalidEffect
		}
		var version int64
		if err := tx.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", writes[0].ProfileID).Scan(&version); err != nil || version != writes[0].Version {
			return nil, ErrInvalidEffect
		}
		return map[string]int64{writes[0].ProfileID: version}, nil
	}
	if len(writes) != len(locked) {
		return nil, ErrInvalidEffect
	}
	versions := make(map[string]int64, len(writes))
	for _, write := range writes {
		lockedVersion, ok := locked[write.ProfileID]
		if !ok || write.Created {
			return nil, ErrInvalidEffect
		}
		if request.legacy && write.ExpectedVersion == 0 {
			write.ExpectedVersion = lockedVersion
		}
		if request.legacy && write.Version == 0 {
			write.Version = lockedVersion + 1
		}
		if write.ExpectedVersion != lockedVersion || write.Version < 1 || write.Version <= lockedVersion {
			return nil, ErrInvalidEffect
		}
		if _, duplicate := versions[write.ProfileID]; duplicate {
			return nil, ErrInvalidEffect
		}
		var actual int64
		err := tx.QueryRow(ctx, "UPDATE profiles SET version=$1,updated_at=$2 WHERE id=$3 AND version=$4 RETURNING version", write.Version, now, write.ProfileID, lockedVersion).Scan(&actual)
		if err != nil || actual != write.Version {
			return nil, ErrInvalidEffect
		}
		versions[write.ProfileID] = actual
	}
	return versions, nil
}

func writeOutboxes(ctx context.Context, tx pgx.Tx, operationID string, now time.Time, versions map[string]int64, descriptors []OutboxDescriptor, legacy bool) (map[string][]OutboxReceipt, error) {
	descriptors = append([]OutboxDescriptor(nil), descriptors...)
	sort.Slice(descriptors, func(i, j int) bool {
		if descriptors[i].ProfileID != descriptors[j].ProfileID {
			return descriptors[i].ProfileID < descriptors[j].ProfileID
		}
		return descriptors[i].Type < descriptors[j].Type
	})
	outboxes := make(map[string][]OutboxReceipt, len(versions))
	for _, descriptor := range descriptors {
		version, ok := versions[descriptor.ProfileID]
		if !ok || descriptor.Type == "" || !json.Valid(descriptor.Payload) {
			return nil, ErrInvalidEffect
		}
		if legacy && descriptor.ProfileVersion == 0 {
			descriptor.ProfileVersion = version
		}
		if descriptor.ProfileVersion != version {
			return nil, ErrInvalidEffect
		}
		id, err := newUUID()
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO outbox_events (id,operation_id,profile_id,profile_version,type,payload,created_at,delivered_at,attempts) VALUES ($1,$2,$3,$4,$5,$6,$7,NULL,0)", id, operationID, descriptor.ProfileID, version, descriptor.Type, descriptor.Payload, now); err != nil {
			return nil, err
		}
		outboxes[descriptor.ProfileID] = append(outboxes[descriptor.ProfileID], OutboxReceipt{ID: id, Type: descriptor.Type, Payload: append(json.RawMessage(nil), descriptor.Payload...)})
	}
	for profileID := range outboxes {
		sort.Slice(outboxes[profileID], func(i, j int) bool {
			if outboxes[profileID][i].Type != outboxes[profileID][j].Type {
				return outboxes[profileID][i].Type < outboxes[profileID][j].Type
			}
			return outboxes[profileID][i].ID < outboxes[profileID][j].ID
		})
	}
	return outboxes, nil
}

func encodeEffectReceipt(receipt EffectReceipt) (json.RawMessage, error) {
	encoded, err := json.Marshal(receipt)
	if err != nil {
		return nil, err
	}
	return json.RawMessage(encoded), nil
}

func decodeEffectReceipt(result kernelResult) (EffectReceipt, error) {
	var receipt EffectReceipt
	if err := json.Unmarshal(result.record.result, &receipt); err != nil {
		return EffectReceipt{}, fmt.Errorf("decode operation effect receipt: %w", err)
	}
	if receipt.Format != EffectReceiptFormat || receipt.OperationID != result.record.id || !json.Valid(receipt.Outcome) {
		return EffectReceipt{}, ErrInvalidEffect
	}
	receipt.Replay = result.replay
	return receipt, nil
}

func legacyResult(result kernelResult) Result {
	profileVersion := int64(0)
	if len(result.record.profiles) > 0 {
		profileVersion = result.record.profiles[0].Version
	}
	return Result{OperationID: result.record.id, Outcome: append(json.RawMessage(nil), result.record.result...), ProfileVersion: profileVersion, Replay: result.replay}
}

func (s *Store) readOperation(ctx context.Context, operationKey string) (operationRecord, bool, error) {
	lease, err := s.pool.Acquire(ctx)
	if err != nil {
		return operationRecord{}, false, err
	}
	defer lease.Release()
	return readOperationFrom(ctx, lease, operationKey)
}

type operationQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

func readOperationFrom(ctx context.Context, q operationQuerier, operationKey string) (operationRecord, bool, error) {
	var record operationRecord
	err := q.QueryRow(ctx, "SELECT id,request_hash,result FROM operations WHERE operation_key=$1", operationKey).Scan(&record.id, &record.requestHash, &record.result)
	if errors.Is(err, pgx.ErrNoRows) {
		return operationRecord{}, false, nil
	}
	if err != nil {
		return operationRecord{}, false, err
	}
	rows, err := q.Query(ctx, "SELECT profile_id,profile_version,id,type,payload FROM outbox_events WHERE operation_id=$1 ORDER BY profile_id,type,id", record.id)
	if err != nil {
		return operationRecord{}, false, err
	}
	defer rows.Close()
	profiles := make(map[string]*ProfileReceipt)
	for rows.Next() {
		var profileID, outboxID, outboxType string
		var version int64
		var payload json.RawMessage
		if err := rows.Scan(&profileID, &version, &outboxID, &outboxType, &payload); err != nil {
			return operationRecord{}, false, err
		}
		profile := profiles[profileID]
		if profile == nil {
			profile = &ProfileReceipt{ProfileID: profileID, Version: version}
			profiles[profileID] = profile
		}
		profile.Outboxes = append(profile.Outboxes, OutboxReceipt{ID: outboxID, Type: outboxType, Payload: append(json.RawMessage(nil), payload...)})
	}
	if err := rows.Err(); err != nil {
		return operationRecord{}, false, err
	}
	for _, profile := range profiles {
		record.profiles = append(record.profiles, *profile)
	}
	sort.Slice(record.profiles, func(i, j int) bool { return record.profiles[i].ProfileID < record.profiles[j].ProfileID })
	return record, true, nil
}

type legacyWalletEffect struct{ request Request }

func (e legacyWalletEffect) Apply(ctx context.Context, tx pgx.Tx, effect EffectContext) (EffectResult, error) {
	var balance int64
	if err := tx.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency=$2 FOR UPDATE", e.request.ProfileID, e.request.Currency).Scan(&balance); err != nil {
		return EffectResult{}, err
	}
	newBalance := balance + e.request.Delta
	if (e.request.Delta > 0 && newBalance < balance) || (e.request.Delta < 0 && newBalance > balance) ||
		newBalance < 0 || (e.request.MaxBalance > 0 && newBalance > e.request.MaxBalance) {
		return EffectResult{}, fmt.Errorf("wallet balance would become invalid")
	}
	if _, err := tx.Exec(ctx, "UPDATE wallets SET balance=$1 WHERE profile_id=$2 AND currency=$3", newBalance, e.request.ProfileID, e.request.Currency); err != nil {
		return EffectResult{}, err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO wallet_entries (operation_id,profile_id,currency,delta,balance_after,reason,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7)", effect.OperationID, e.request.ProfileID, e.request.Currency, e.request.Delta, newBalance, e.request.Reason, effect.Now); err != nil {
		return EffectResult{}, err
	}
	return EffectResult{
		Outcome:       append(json.RawMessage(nil), e.request.Outcome...),
		VersionWrites: []VersionWrite{{ProfileID: e.request.ProfileID}},
		Outbox:        []OutboxDescriptor{{ProfileID: e.request.ProfileID, Type: e.request.OutboxType, Payload: append(json.RawMessage(nil), e.request.OutboxPayload...)}},
	}, nil
}

func rollback(tx pgx.Tx) {
	ctx, cancel := context.WithTimeout(context.Background(), rollbackTimeout)
	defer cancel()
	_ = tx.Rollback(ctx)
}

func isRetryable(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && (pgErr.Code == "40001" || pgErr.Code == "40P01")
}

func isOperationKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "operations_operation_key_key"
}

func waitRetry(ctx context.Context, attempt int) error {
	var random [1]byte
	if _, err := rand.Read(random[:]); err != nil {
		return err
	}
	delay := time.Duration(attempt*2+int(random[0]%3)) * time.Millisecond
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func newUUID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", raw[0:4], raw[4:6], raw[6:8], raw[8:10], raw[10:16]), nil
}

func callAfterBegin(ctx context.Context, hook func(context.Context, pgx.Tx, int) error, tx pgx.Tx, attempt int) error {
	if hook == nil {
		return nil
	}
	return hook(ctx, tx, attempt)
}

func callAfterFence(ctx context.Context, hook func(context.Context, pgx.Tx, int64, int) error, tx pgx.Tx, generation int64, attempt int) error {
	if hook == nil {
		return nil
	}
	return hook(ctx, tx, generation, attempt)
}

func callBeforeCommit(ctx context.Context, hook func(context.Context, pgx.Tx, int) error, tx pgx.Tx, attempt int) error {
	if hook == nil {
		return nil
	}
	return hook(ctx, tx, attempt)
}

func callAfterCommit(ctx context.Context, hook func(context.Context, int) error, attempt int) error {
	if hook == nil {
		return nil
	}
	return hook(ctx, attempt)
}
