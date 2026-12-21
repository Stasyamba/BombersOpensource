// Package preparation owns durable PvP readiness and paid match start.
package preparation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	storageenergy "github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/jackc/pgx/v5"
)

const EntryEnergy = 3

var (
	ErrMatchNotPreparing = errors.New("preparation match is not preparing")
	ErrParticipation     = errors.New("preparation participation is not current")
	ErrPaidParticipation = errors.New("preparation profile already has paid participation")
	ErrStartComposition  = errors.New("preparation start composition is invalid")
	ErrSessionInactive   = errors.New("preparation participant session is inactive")
)

// Loadout is a trusted, version-bound snapshot prepared before Ready. Its
// payload is written verbatim to match_participants.loadout_snapshot; D09 does
// not call D05 Store.Read inside the D03 READ COMMITTED operation.
type Loadout struct {
	Format         string
	ProfileVersion int64
	CharacterCode  string
	Snapshot       json.RawMessage
}

// CreateInput is the durable creation of one preparing match. The caller
// supplies its already-chosen identifier and full 32-byte random seed; storage
// keeps the D03 operation and match row in the same transaction.
type CreateInput struct {
	OperationKey       string
	RequestHash        []byte
	Kind               string
	ExpectedGeneration int64
	MatchID            string
	RoomID             string
	OwnerGeneration    int64
	ReleaseID          string
	Seed               []byte
	RoomKind           string
}

// ReadyInput identifies one current participation revision and its frozen
// loadout. Operation declares the participant's existing profile and match.
type ReadyInput struct {
	Operation     operation.EffectInput
	MatchID       string
	ProfileID     string
	ReadyRevision int
	Slot          int16
	Loadout       Loadout
}

// LeaveInput releases only the reservation belonging to ReadyRevision.
type LeaveInput struct {
	Operation     operation.EffectInput
	MatchID       string
	ProfileID     string
	ReadyRevision int
}

// StartInput atomically starts the current 2--4 ready participants of MatchID.
// Operation declares the already-existing match and every current profile.
type StartInput struct {
	Operation     operation.EffectInput
	MatchID       string
	MapCode       string
	StartedAt     time.Time
	QuickSearches map[string]string // profile ID -> accepted search ID
}

type ReadyReceipt struct {
	MatchID       string
	ProfileID     string
	ReadyRevision int
	Loadout       Loadout
	Operation     operation.EffectReceipt
}

type LeaveReceipt struct {
	MatchID       string
	ProfileID     string
	ReadyRevision int
	Operation     operation.EffectReceipt
}

type StartReceipt struct {
	MatchID   string
	MapCode   string
	StartedAt time.Time
	Operation operation.EffectReceipt
}

// Store composes energy changes and match preparation in one operation
// transaction, without another transaction or retry loop.
type Store struct {
	operations *operation.Store
	energy     *storageenergy.Store
}

func New(operations *operation.Store, energy *storageenergy.Store) *Store {
	return &Store{operations: operations, energy: energy}
}

func (s *Store) Create(ctx context.Context, input CreateInput) error {
	if s == nil || s.operations == nil || !validCreateInput(input) {
		return operation.ErrInvalidEffect
	}
	input.RequestHash = append([]byte(nil), input.RequestHash...)
	input.Seed = append([]byte(nil), input.Seed...)
	_, err := s.operations.ExecuteEffect(ctx, operation.EffectInput{
		OperationKey: input.OperationKey, RequestHash: input.RequestHash, Kind: input.Kind,
		ExpectedGeneration: input.ExpectedGeneration,
	}, createEffect{input: input})
	return err
}

func (s *Store) Ready(ctx context.Context, input ReadyInput) (ReadyReceipt, error) {
	if s == nil || s.operations == nil || s.energy == nil || !validReadyInput(input) {
		return ReadyReceipt{}, operation.ErrInvalidEffect
	}
	receipt, err := s.operations.ExecuteEffect(ctx, input.Operation, readyEffect{store: s, input: input})
	if err != nil {
		return ReadyReceipt{}, err
	}
	return readyReceiptFromEffect(input, receipt)
}

// ResolveReady reads the durable receipt after an unknown COMMIT outcome.
// It does not invent another revision, reservation, or operation key.
func (s *Store) ResolveReady(ctx context.Context, input ReadyInput) (ReadyReceipt, error) {
	if s == nil || s.operations == nil || !validReadyInput(input) {
		return ReadyReceipt{}, operation.ErrInvalidEffect
	}
	receipt, err := s.operations.ResolveEffect(ctx, input.Operation.OperationKey)
	if err != nil {
		return ReadyReceipt{}, err
	}
	return readyReceiptFromEffect(input, receipt)
}

func readyReceiptFromEffect(input ReadyInput, receipt operation.EffectReceipt) (ReadyReceipt, error) {
	var outcome readyOutcome
	if err := json.Unmarshal(receipt.Outcome, &outcome); err != nil {
		return ReadyReceipt{}, fmt.Errorf("decode ready outcome: %w", err)
	}
	if outcome.MatchID != input.MatchID || outcome.ProfileID != input.ProfileID || outcome.ReadyRevision != input.ReadyRevision || !validLoadout(outcome.Loadout) {
		return ReadyReceipt{}, operation.ErrInvalidEffect
	}
	return ReadyReceipt{MatchID: outcome.MatchID, ProfileID: outcome.ProfileID, ReadyRevision: outcome.ReadyRevision, Loadout: outcome.Loadout, Operation: receipt}, nil
}

func (s *Store) Leave(ctx context.Context, input LeaveInput) (LeaveReceipt, error) {
	if s == nil || s.operations == nil || s.energy == nil || !validLeaveInput(input) {
		return LeaveReceipt{}, operation.ErrInvalidEffect
	}
	receipt, err := s.operations.ExecuteEffect(ctx, input.Operation, leaveEffect{store: s, input: input})
	if err != nil {
		return LeaveReceipt{}, err
	}
	var outcome leaveOutcome
	if err := json.Unmarshal(receipt.Outcome, &outcome); err != nil {
		return LeaveReceipt{}, fmt.Errorf("decode leave outcome: %w", err)
	}
	if outcome.MatchID != input.MatchID || outcome.ProfileID != input.ProfileID || outcome.ReadyRevision != input.ReadyRevision {
		return LeaveReceipt{}, operation.ErrInvalidEffect
	}
	return LeaveReceipt{MatchID: outcome.MatchID, ProfileID: outcome.ProfileID, ReadyRevision: outcome.ReadyRevision, Operation: receipt}, nil
}

func (s *Store) Start(ctx context.Context, input StartInput) (StartReceipt, error) {
	if s == nil || s.operations == nil || s.energy == nil || !validStartInput(input) {
		return StartReceipt{}, operation.ErrInvalidEffect
	}
	receipt, err := s.operations.ExecuteEffect(ctx, input.Operation, startEffect{store: s, input: input, versions: profileVersions(input.Operation.ExistingProfiles)})
	if err != nil {
		return StartReceipt{}, err
	}
	return startReceiptFromEffect(input, receipt)
}

// ResolveStart reads and validates the receipt for the original start intent.
func (s *Store) ResolveStart(ctx context.Context, input StartInput) (StartReceipt, error) {
	if s == nil || s.operations == nil || !validStartInput(input) {
		return StartReceipt{}, operation.ErrInvalidEffect
	}
	receipt, err := s.operations.ResolveEffect(ctx, input.Operation.OperationKey)
	if errors.Is(err, operation.ErrInvalidEffect) {
		return StartReceipt{}, fmt.Errorf("%w: invalid stored start receipt", operation.ErrOutcomeUnknown)
	}
	if err != nil {
		return StartReceipt{}, err
	}
	return startReceiptFromEffect(input, receipt)
}

func startReceiptFromEffect(input StartInput, receipt operation.EffectReceipt) (StartReceipt, error) {
	var outcome startOutcome
	if err := json.Unmarshal(receipt.Outcome, &outcome); err != nil {
		return StartReceipt{}, fmt.Errorf("%w: decode start outcome: %v", operation.ErrOutcomeUnknown, err)
	}
	if outcome.MatchID != input.MatchID || outcome.MapCode != input.MapCode || !outcome.StartedAt.Equal(input.StartedAt) {
		return StartReceipt{}, fmt.Errorf("%w: start receipt differs from original intent", operation.ErrOutcomeUnknown)
	}
	return StartReceipt{MatchID: outcome.MatchID, MapCode: outcome.MapCode, StartedAt: outcome.StartedAt, Operation: receipt}, nil
}

type createEffect struct{ input CreateInput }

func (e createEffect) Apply(ctx context.Context, tx pgx.Tx, _ operation.EffectContext) (operation.EffectResult, error) {
	kind := e.input.RoomKind
	if kind == "" {
		kind = "unknown"
	}
	_, err := tx.Exec(ctx, `INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,finish_reason,terminal_operation_id,room_kind) VALUES($1,$2,$3,$4,NULL,$5,'preparing',NULL,NULL,NULL,NULL,$6)`, e.input.MatchID, e.input.RoomID, e.input.OwnerGeneration, e.input.ReleaseID, e.input.Seed, kind)
	if err != nil {
		return operation.EffectResult{}, err
	}
	out, _ := json.Marshal(map[string]string{"match_id": e.input.MatchID})
	return operation.EffectResult{Outcome: out}, nil
}

type readyEffect struct {
	store *Store
	input ReadyInput
}

type readyOutcome struct {
	MatchID       string  `json:"match_id"`
	ProfileID     string  `json:"profile_id"`
	ReadyRevision int     `json:"ready_revision"`
	Loadout       Loadout `json:"loadout"`
}

func (e readyEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	if err := requirePreparing(ctx, tx, e.input.MatchID); err != nil {
		return operation.EffectResult{}, err
	}
	if err := requireNoOtherPaidParticipation(ctx, tx, e.input.MatchID, e.input.ProfileID); err != nil {
		return operation.EffectResult{}, err
	}
	participant, found, err := lockParticipant(ctx, tx, e.input.MatchID, e.input.ProfileID)
	if err != nil {
		return operation.EffectResult{}, err
	}
	loadout := e.input.Loadout
	if !found || participant.State == "left" {
		var validationErr error
		loadout, validationErr = validateItemLoadout(ctx, tx, e.input)
		if validationErr != nil {
			return operation.EffectResult{}, validationErr
		}
		e.input.Loadout = loadout
	}
	reserved := false
	switch {
	case !found:
		if err := insertReadyParticipant(ctx, tx, e.input); err != nil {
			return operation.EffectResult{}, err
		}
		reserved = true
	case participant.State == "left" && e.input.ReadyRevision > participant.ReadyRevision:
		if err := updateReadyParticipant(ctx, tx, e.input); err != nil {
			return operation.EffectResult{}, err
		}
		reserved = true
	case participant.State == "ready" && participant.ReadyRevision == e.input.ReadyRevision:
		loadout = participant.Loadout
	default:
		return operation.EffectResult{}, ErrParticipation
	}
	if reserved {
		if _, err := e.store.energy.Apply(ctx, tx, effect, storageenergy.Mutation{Action: storageenergy.ReserveAction, ProfileID: e.input.ProfileID, MatchID: e.input.MatchID, ReadyRevision: e.input.ReadyRevision, At: effect.Now}); err != nil {
			return operation.EffectResult{}, err
		}
	}
	outcome, err := json.Marshal(readyOutcome{MatchID: e.input.MatchID, ProfileID: e.input.ProfileID, ReadyRevision: e.input.ReadyRevision, Loadout: loadout})
	if err != nil {
		return operation.EffectResult{}, err
	}
	version, ok := profileVersions(e.input.Operation.ExistingProfiles)[e.input.ProfileID]
	if !ok {
		return operation.EffectResult{}, operation.ErrInvalidEffect
	}
	return effectResultForProfiles(outcome, map[string]int64{e.input.ProfileID: version}, "match.ready"), nil
}

type leaveEffect struct {
	store *Store
	input LeaveInput
}

type leaveOutcome struct {
	MatchID       string `json:"match_id"`
	ProfileID     string `json:"profile_id"`
	ReadyRevision int    `json:"ready_revision"`
}

func (e leaveEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	if err := requirePreparing(ctx, tx, e.input.MatchID); err != nil {
		return operation.EffectResult{}, err
	}
	participant, found, err := lockParticipant(ctx, tx, e.input.MatchID, e.input.ProfileID)
	if err != nil {
		return operation.EffectResult{}, err
	}
	if !found || participant.State != "ready" || participant.ReadyRevision != e.input.ReadyRevision {
		return operation.EffectResult{}, ErrParticipation
	}
	if _, err := e.store.energy.Apply(ctx, tx, effect, storageenergy.Mutation{Action: storageenergy.ReleaseAction, ProfileID: e.input.ProfileID, MatchID: e.input.MatchID, ReadyRevision: e.input.ReadyRevision, At: effect.Now}); err != nil {
		return operation.EffectResult{}, err
	}
	if _, err := tx.Exec(ctx, "UPDATE match_participants SET state='left',slot=NULL WHERE match_id=$1 AND profile_id=$2 AND state='ready' AND ready_revision=$3", e.input.MatchID, e.input.ProfileID, e.input.ReadyRevision); err != nil {
		return operation.EffectResult{}, fmt.Errorf("clear leaving participant slot: %w", err)
	}
	outcome, err := json.Marshal(leaveOutcome{MatchID: e.input.MatchID, ProfileID: e.input.ProfileID, ReadyRevision: e.input.ReadyRevision})
	if err != nil {
		return operation.EffectResult{}, err
	}
	version, ok := profileVersions(e.input.Operation.ExistingProfiles)[e.input.ProfileID]
	if !ok {
		return operation.EffectResult{}, operation.ErrInvalidEffect
	}
	return effectResultForProfiles(outcome, map[string]int64{e.input.ProfileID: version}, "match.left"), nil
}

type startEffect struct {
	store    *Store
	input    StartInput
	versions map[string]int64
}

type startOutcome struct {
	MatchID   string    `json:"match_id"`
	MapCode   string    `json:"map_code"`
	StartedAt time.Time `json:"started_at"`
}

func (e startEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	if err := requirePreparing(ctx, tx, e.input.MatchID); err != nil {
		return operation.EffectResult{}, err
	}
	participants, err := lockReadyParticipants(ctx, tx, e.input.MatchID)
	if err != nil {
		return operation.EffectResult{}, err
	}
	if len(participants) < 2 || len(participants) > 4 || !sameParticipantSet(participants, e.versions) {
		return operation.EffectResult{}, ErrStartComposition
	}
	for _, participant := range participants {
		if participant.Slot == nil || participant.ReadyRevision < 0 || !validLoadout(participant.Loadout) {
			return operation.EffectResult{}, ErrStartComposition
		}
		if err := requireActiveSession(ctx, tx, participant.ProfileID, e.input.Operation.ExpectedGeneration); err != nil {
			return operation.EffectResult{}, err
		}
		if _, err := e.store.energy.Apply(ctx, tx, effect, storageenergy.Mutation{Action: storageenergy.CommitAction, ProfileID: participant.ProfileID, MatchID: e.input.MatchID, ReadyRevision: participant.ReadyRevision, At: effect.Now}); err != nil {
			return operation.EffectResult{}, err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE match_participants SET state='playing',entry_energy=$1 WHERE match_id=$2 AND state='ready'", EntryEnergy, e.input.MatchID); err != nil {
		return operation.EffectResult{}, fmt.Errorf("start participants: %w", err)
	}
	updated, err := tx.Exec(ctx, "UPDATE matches SET state='running',map_code=$1,started_at=$2 WHERE id=$3 AND state='preparing'", e.input.MapCode, e.input.StartedAt, e.input.MatchID)
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("start match: %w", err)
	}
	if updated.RowsAffected() != 1 {
		return operation.EffectResult{}, ErrMatchNotPreparing
	}
	for profileID, searchID := range e.input.QuickSearches {
		linked, err := tx.Exec(ctx, `UPDATE quick_search_attempts SET match_id=$3,playing_at=$4,updated_at=$4 WHERE profile_id=$1 AND search_id=$2 AND status='active' AND match_id=$3`, profileID, searchID, e.input.MatchID, e.input.StartedAt)
		if err != nil {
			return operation.EffectResult{}, fmt.Errorf("record quick start: %w", err)
		}
		if linked.RowsAffected() != 1 {
			return operation.EffectResult{}, ErrStartComposition
		}
	}
	outcome, err := json.Marshal(startOutcome{MatchID: e.input.MatchID, MapCode: e.input.MapCode, StartedAt: e.input.StartedAt})
	if err != nil {
		return operation.EffectResult{}, err
	}
	return effectResultForProfiles(outcome, e.versions, "match.started"), nil
}

type participant struct {
	ProfileID     string
	Slot          *int16
	State         string
	ReadyRevision int
	Loadout       Loadout
}

func lockParticipant(ctx context.Context, tx pgx.Tx, matchID, profileID string) (participant, bool, error) {
	var item participant
	err := tx.QueryRow(ctx, "SELECT profile_id,slot,state,ready_revision,character_code,loadout_snapshot FROM match_participants WHERE match_id=$1 AND profile_id=$2 FOR UPDATE", matchID, profileID).Scan(&item.ProfileID, &item.Slot, &item.State, &item.ReadyRevision, &item.Loadout.CharacterCode, &item.Loadout.Snapshot)
	if errors.Is(err, pgx.ErrNoRows) {
		return participant{}, false, nil
	}
	if err != nil {
		return participant{}, false, fmt.Errorf("lock match participant: %w", err)
	}
	loadout, err := loadoutFromSnapshot(item.Loadout.CharacterCode, item.Loadout.Snapshot)
	if err != nil {
		return participant{}, false, err
	}
	item.Loadout = loadout
	return item, true, nil
}

func lockReadyParticipants(ctx context.Context, tx pgx.Tx, matchID string) ([]participant, error) {
	rows, err := tx.Query(ctx, "SELECT profile_id,slot,state,ready_revision,character_code,loadout_snapshot FROM match_participants WHERE match_id=$1 AND state='ready' ORDER BY profile_id FOR UPDATE", matchID)
	if err != nil {
		return nil, fmt.Errorf("lock ready participants: %w", err)
	}
	defer rows.Close()
	var participants []participant
	for rows.Next() {
		var item participant
		if err := rows.Scan(&item.ProfileID, &item.Slot, &item.State, &item.ReadyRevision, &item.Loadout.CharacterCode, &item.Loadout.Snapshot); err != nil {
			return nil, fmt.Errorf("scan ready participant: %w", err)
		}
		loadout, err := loadoutFromSnapshot(item.Loadout.CharacterCode, item.Loadout.Snapshot)
		if err != nil {
			return nil, err
		}
		item.Loadout = loadout
		participants = append(participants, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate ready participants: %w", err)
	}
	return participants, nil
}

func insertReadyParticipant(ctx context.Context, tx pgx.Tx, input ReadyInput) error {
	_, err := tx.Exec(ctx, "INSERT INTO match_participants (match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,eliminated_at_ms,elimination_group,death_reason,outcome,place_from,place_to,awarded_xp) VALUES ($1,$2,$3,'ready',$4,$5,$6,0,NULL,NULL,NULL,NULL,NULL,NULL,0)", input.MatchID, input.ProfileID, input.Slot, input.ReadyRevision, input.Loadout.CharacterCode, input.Loadout.Snapshot)
	if err != nil {
		return fmt.Errorf("insert ready participant: %w", err)
	}
	return nil
}

func updateReadyParticipant(ctx context.Context, tx pgx.Tx, input ReadyInput) error {
	updated, err := tx.Exec(ctx, "UPDATE match_participants SET slot=$1,state='ready',ready_revision=$2,character_code=$3,loadout_snapshot=$4,entry_energy=0 WHERE match_id=$5 AND profile_id=$6 AND state='left' AND ready_revision<$2", input.Slot, input.ReadyRevision, input.Loadout.CharacterCode, input.Loadout.Snapshot, input.MatchID, input.ProfileID)
	if err != nil {
		return fmt.Errorf("reopen ready participant: %w", err)
	}
	if updated.RowsAffected() != 1 {
		return ErrParticipation
	}
	return nil
}

func requirePreparing(ctx context.Context, tx pgx.Tx, matchID string) error {
	var state string
	if err := tx.QueryRow(ctx, "SELECT state FROM matches WHERE id=$1", matchID).Scan(&state); err != nil {
		return fmt.Errorf("read locked match: %w", err)
	}
	if state != "preparing" {
		return ErrMatchNotPreparing
	}
	return nil
}

// requireNoOtherPaidParticipation runs after D03 locked the profile root. Any
// competing Ready, Leave, or Start for this profile therefore serializes at
// that common root before this membership check observes its reservation.
func requireNoOtherPaidParticipation(ctx context.Context, tx pgx.Tx, matchID, profileID string) error {
	var exists bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (
		SELECT 1
		FROM match_participants AS participant
		JOIN matches AS m ON m.id=participant.match_id
		JOIN energy_reservations AS reservation
		  ON reservation.match_id=participant.match_id
		 AND reservation.profile_id=participant.profile_id
		 AND reservation.ready_revision=participant.ready_revision
		WHERE participant.profile_id=$1
		  AND participant.match_id<>$2
		  AND participant.state IN ('ready','playing','dead')
		  AND reservation.state IN ('reserved','committed')
		  AND m.state IN ('preparing','running')
		  AND NOT (participant.requeue_released_at IS NOT NULL AND participant.death_reason='normal_death' AND m.room_kind='quick' AND (SELECT room_kind FROM matches WHERE id=$2)='quick')
	)`, profileID, matchID).Scan(&exists)
	if err != nil {
		return fmt.Errorf("check other paid participation: %w", err)
	}
	if exists {
		return ErrPaidParticipation
	}
	return nil
}

func requireActiveSession(ctx context.Context, tx pgx.Tx, profileID string, generation int64) error {
	var active bool
	if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM sessions WHERE profile_id=$1 AND owner_generation=$2 AND ended_at IS NULL)", profileID, generation).Scan(&active); err != nil {
		return fmt.Errorf("read active session: %w", err)
	}
	if !active {
		return ErrSessionInactive
	}
	return nil
}

func validCreateInput(input CreateInput) bool {
	return input.OperationKey != "" && len(input.RequestHash) != 0 && input.Kind != "" && input.ExpectedGeneration > 0 && input.MatchID != "" && input.RoomID != "" && input.OwnerGeneration > 0 && input.ReleaseID != "" && len(input.Seed) == 32
}

func validReadyInput(input ReadyInput) bool {
	return input.MatchID != "" && input.ProfileID != "" && input.ReadyRevision >= 0 && input.Slot >= 0 && input.Slot < 4 && validLoadout(input.Loadout) && validSingleProfileOperation(input.Operation, input.MatchID, input.ProfileID)
}

func validLeaveInput(input LeaveInput) bool {
	return input.MatchID != "" && input.ProfileID != "" && input.ReadyRevision >= 0 && validSingleProfileOperation(input.Operation, input.MatchID, input.ProfileID)
}

func validStartInput(input StartInput) bool {
	if input.MatchID == "" || input.MapCode == "" || input.StartedAt.IsZero() || input.Operation.ExistingMatchID == nil || *input.Operation.ExistingMatchID != input.MatchID || input.Operation.RequestProfileID != nil || len(input.Operation.ExistingProfiles) < 2 || len(input.Operation.ExistingProfiles) > 4 {
		return false
	}
	seen := make(map[string]struct{}, len(input.Operation.ExistingProfiles))
	for _, profile := range input.Operation.ExistingProfiles {
		if profile.ProfileID == "" || profile.ExpectedVersion < 1 {
			return false
		}
		if _, duplicate := seen[profile.ProfileID]; duplicate {
			return false
		}
		seen[profile.ProfileID] = struct{}{}
	}
	return true
}

func validSingleProfileOperation(input operation.EffectInput, matchID, profileID string) bool {
	return input.ExistingMatchID != nil && *input.ExistingMatchID == matchID && input.RequestProfileID != nil && *input.RequestProfileID == profileID && len(input.ExistingProfiles) == 1 && input.ExistingProfiles[0].ProfileID == profileID && input.ExistingProfiles[0].ExpectedVersion >= 1
}

func validLoadout(loadout Loadout) bool {
	fromSnapshot, err := loadoutFromSnapshot(loadout.CharacterCode, loadout.Snapshot)
	return err == nil && fromSnapshot.Format == loadout.Format && fromSnapshot.ProfileVersion == loadout.ProfileVersion
}

func loadoutFromSnapshot(characterCode string, snapshot json.RawMessage) (Loadout, error) {
	var envelope struct {
		Format         string `json:"format"`
		ProfileVersion int64  `json:"profile_version"`
		Character      struct {
			Code string `json:"code"`
		} `json:"character"`
	}
	if characterCode == "" || len(snapshot) == 0 || !json.Valid(snapshot) || json.Unmarshal(snapshot, &envelope) != nil || envelope.Format == "" || envelope.ProfileVersion < 1 || envelope.Character.Code != characterCode {
		return Loadout{}, operation.ErrInvalidEffect
	}
	return Loadout{Format: envelope.Format, ProfileVersion: envelope.ProfileVersion, CharacterCode: characterCode, Snapshot: append(json.RawMessage(nil), snapshot...)}, nil
}

func profileVersions(profiles []operation.ProfileExpectation) map[string]int64 {
	versions := make(map[string]int64, len(profiles))
	for _, profile := range profiles {
		versions[profile.ProfileID] = profile.ExpectedVersion
	}
	return versions
}

func sameParticipantSet(participants []participant, versions map[string]int64) bool {
	if len(participants) != len(versions) {
		return false
	}
	for _, participant := range participants {
		if _, ok := versions[participant.ProfileID]; !ok {
			return false
		}
	}
	return true
}

func effectResultForProfiles(outcome json.RawMessage, versions map[string]int64, eventType string) operation.EffectResult {
	ids := make([]string, 0, len(versions))
	for profileID := range versions {
		ids = append(ids, profileID)
	}
	sort.Strings(ids)
	writes := make([]operation.VersionWrite, 0, len(ids))
	outbox := make([]operation.OutboxDescriptor, 0, len(ids))
	for _, profileID := range ids {
		version := versions[profileID]
		writes = append(writes, operation.VersionWrite{ProfileID: profileID, ExpectedVersion: version, Version: version + 1})
		outbox = append(outbox, operation.OutboxDescriptor{ProfileID: profileID, ProfileVersion: version + 1, Type: eventType, Payload: append(json.RawMessage(nil), outcome...)})
	}
	return operation.EffectResult{Outcome: outcome, VersionWrites: writes, Outbox: outbox}
}
