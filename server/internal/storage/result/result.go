// Package result persists match finish/cancel, energy and progression through
// one durable operation transaction.
package result

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/progression"
	storageenergy "github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storageprogression "github.com/Stasyamba/BombersOpensource/server/internal/storage/progression"
	"github.com/jackc/pgx/v5"
)

var (
	// ErrMatchTerminal means a different terminal operation already owns match.
	ErrMatchTerminal = errors.New("match already has a terminal result")
)

// Participant is the trusted world result for one profile. The expected
// version was observed by the world before it submitted the terminal result;
// ReadyRevision identifies the one D06 reservation for cancel handling.
type Participant struct {
	ProfileID              string
	ExpectedProfileVersion int64
	ReadyRevision          int
	Outcome                progression.MatchOutcome
	AliveCombatUS          int64
}

// FinishInput contains a resolved running-match result. Rules are read from
// the match's immutable content release inside the terminal transaction.
type FinishInput struct {
	OperationKey       string
	RequestHash        []byte
	ExpectedGeneration int64
	MatchID            string
	FinishedAt         time.Time
	FinishReason       string
	Participants       []Participant
}

// CancelInput cancels either a preparing attempt (release active reservations)
// or a running match (refund committed entries). It never asks the caller to
// choose the current match state.
type CancelInput struct {
	OperationKey       string
	RequestHash        []byte
	ExpectedGeneration int64
	MatchID            string
	CanceledAt         time.Time
	FinishReason       string
	Participants       []Participant
}

// ParticipantReceipt is the durable terminal fact returned for one profile.
type ParticipantReceipt struct {
	ProfileID             string `json:"profile_id"`
	AwardedXP             int64  `json:"awarded_xp"`
	Experience            int64  `json:"experience"`
	Level                 int    `json:"level"`
	GoldSurvival          int64  `json:"gold_survival"`
	SurvivalCarryUSBefore int64  `json:"survival_carry_us_before"`
	SurvivalCarryUSAfter  int64  `json:"survival_carry_us_after"`
	QuickMatchesCompleted int64  `json:"quick_matches_completed"`
	QuickCrystalAwarded   bool   `json:"quick_crystal_awarded"`
	MilestoneCrystals     int16  `json:"milestone_crystals"`
}

// Receipt preserves the D03 envelope and decoded terminal outcome. A replay
// is signalled by Operation.Replay and reproduces the first committed result.
type Receipt struct {
	MatchID      string               `json:"match_id"`
	State        string               `json:"state"`
	Participants []ParticipantReceipt `json:"participants"`
	Operation    operation.EffectReceipt
}

// Store binds only accepted D03/D06/D08 consumers. It owns no independent
// transaction, lock, retry or idempotency loop.
type Store struct {
	operations  *operation.Store
	energy      *storageenergy.Store
	progression *storageprogression.Store
}

func New(operations *operation.Store, energy *storageenergy.Store, progression *storageprogression.Store) *Store {
	return &Store{operations: operations, energy: energy, progression: progression}
}

// Finish durably completes one running match through the single D03 effect
// transaction. A same-key replay is resolved by D03 before the terminal-state
// check, so its original receipt remains available after the match is done.
func (s *Store) Finish(ctx context.Context, input FinishInput) (Receipt, error) {
	if s == nil || s.operations == nil || s.progression == nil || s.energy == nil || !validFinishInput(input) {
		return Receipt{}, operation.ErrInvalidEffect
	}
	receipt, err := s.operations.ExecuteEffect(ctx, effectInput(input.OperationKey, input.RequestHash, input.ExpectedGeneration, input.MatchID, input.Participants), finishEffect{input: input, store: s})
	if err != nil {
		return Receipt{}, err
	}
	return receiptFromEffect(receipt)
}

// Cancel durably cancels a preparing or running match through the single D03
// effect transaction. It derives paid participants from reservation rows under
// the locked match instead of trusting the caller to name refund recipients.
func (s *Store) Cancel(ctx context.Context, input CancelInput) (Receipt, error) {
	if s == nil || s.operations == nil || s.energy == nil || s.progression == nil || !validCancelInput(input) {
		return Receipt{}, operation.ErrInvalidEffect
	}
	receipt, err := s.operations.ExecuteEffect(ctx, effectInput(input.OperationKey, input.RequestHash, input.ExpectedGeneration, input.MatchID, input.Participants), cancelEffect{input: input, store: s})
	if err != nil {
		return Receipt{}, err
	}
	return receiptFromEffect(receipt)
}

func effectInput(key string, requestHash []byte, generation int64, matchID string, participants []Participant) operation.EffectInput {
	profiles := make([]operation.ProfileExpectation, 0, len(participants))
	for _, participant := range participants {
		profiles = append(profiles, operation.ProfileExpectation{ProfileID: participant.ProfileID, ExpectedVersion: participant.ExpectedProfileVersion})
	}
	return operation.EffectInput{
		OperationKey:       key,
		RequestHash:        append([]byte(nil), requestHash...),
		Kind:               "match.result",
		ExpectedGeneration: generation,
		ExistingMatchID:    &matchID,
		ExistingProfiles:   profiles,
	}
}

type finishEffect struct {
	input FinishInput
	store *Store
}

func (e finishEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	state, participants, versions, err := lockedMatchParticipants(ctx, tx, e.input.MatchID, e.input.Participants)
	if err != nil {
		return operation.EffectResult{}, err
	}
	if state != "running" {
		return operation.EffectResult{}, ErrMatchTerminal
	}
	manifest, releaseID, roomKind, err := matchRules(ctx, tx, e.input.MatchID)
	if err != nil {
		return operation.EffectResult{}, err
	}
	byProfile := make(map[string]Participant, len(e.input.Participants))
	for _, supplied := range e.input.Participants {
		byProfile[supplied.ProfileID] = supplied
	}

	resultParticipants := make([]ParticipantReceipt, 0, len(participants))
	for _, participant := range participants {
		profile, err := loadProgressionProfile(ctx, tx, participant.ProfileID)
		if err != nil {
			return operation.EffectResult{}, err
		}
		awardedXP, err := progression.XPForOutcome(participant.Outcome, manifest.Rewards)
		if err != nil {
			return operation.EffectResult{}, err
		}
		calculation, err := progression.ApplyXP(profile, awardedXP, manifest.Levels)
		if err != nil {
			return operation.EffectResult{}, err
		}
		if releaseID == "content-05" && awardedXP == 0 {
			// A late old-release result can raise stored XP past a new threshold
			// after the offline cutover. An excluded new match must not turn its
			// zero-XP outcome into an incidental level award.
			calculation = progression.Calculation{Experience: profile.Experience, Level: profile.Level}
		}
		if _, err := e.store.progression.Apply(ctx, tx, effect, participant.ProfileID, calculation); err != nil {
			return operation.EffectResult{}, fmt.Errorf("apply participant progression: %w", err)
		}
		aliveUS := byProfile[participant.ProfileID].AliveCombatUS
		goldSurvival, carryBefore, carryAfter := int64(0), int64(0), int64(0)
		eligible := participant.Outcome.Kind == progression.Ordinary || participant.Outcome.Kind == progression.SimultaneousFinalDefeat
		if releaseID != "content-01" {
			if manifest.Economy.SurvivalGoldCarryEnabled {
				if err := tx.QueryRow(ctx, "SELECT survival_carry_us FROM profiles WHERE id=$1", participant.ProfileID).Scan(&carryBefore); err != nil {
					return operation.EffectResult{}, fmt.Errorf("read survival carry: %w", err)
				}
				carryAfter = carryBefore
			}
			if eligible {
				goldSurvival, carryAfter, err = survivalAward(aliveUS, carryBefore, manifest.Economy)
				if err != nil {
					return operation.EffectResult{}, err
				}
				if manifest.Economy.SurvivalGoldCarryEnabled {
					if _, err := tx.Exec(ctx, "UPDATE profiles SET survival_carry_us=$1 WHERE id=$2", carryAfter, participant.ProfileID); err != nil {
						return operation.EffectResult{}, fmt.Errorf("write survival carry: %w", err)
					}
				}
			}
		}
		if goldSurvival > 0 {
			if err := awardCurrency(ctx, tx, effect, participant.ProfileID, "gold", goldSurvival, "match.survival"); err != nil {
				return operation.EffectResult{}, err
			}
		}
		quickCount, quickAwarded, err := recordQuickCompletion(ctx, tx, effect, participant.ProfileID, releaseID != "content-01" && roomKind == "quick" && eligible, manifest.Economy)
		if err != nil {
			return operation.EffectResult{}, err
		}
		milestone := int16(0)
		if quickAwarded {
			milestone = int16(manifest.Economy.QuickRewardCrystals)
		}
		if err := writeParticipantResult(ctx, tx, e.input.MatchID, participant, calculation.AwardedXP, aliveUS, goldSurvival, carryBefore, carryAfter, milestone); err != nil {
			return operation.EffectResult{}, err
		}
		resultParticipants = append(resultParticipants, ParticipantReceipt{ProfileID: participant.ProfileID, AwardedXP: calculation.AwardedXP, Experience: calculation.Experience, Level: calculation.Level, GoldSurvival: goldSurvival, SurvivalCarryUSBefore: carryBefore, SurvivalCarryUSAfter: carryAfter, QuickMatchesCompleted: quickCount, QuickCrystalAwarded: quickAwarded, MilestoneCrystals: milestone})
	}
	if err := finishMatch(ctx, tx, e.input.MatchID, "finished", e.input.FinishedAt, e.input.FinishReason, effect.OperationID); err != nil {
		return operation.EffectResult{}, err
	}
	return terminalEffectResult(e.input.MatchID, "finished", resultParticipants, versions)
}

type cancelEffect struct {
	input CancelInput
	store *Store
}

func (e cancelEffect) Apply(ctx context.Context, tx pgx.Tx, effect operation.EffectContext) (operation.EffectResult, error) {
	state, participants, versions, err := lockedMatchParticipants(ctx, tx, e.input.MatchID, e.input.Participants)
	if err != nil {
		return operation.EffectResult{}, err
	}
	if state != "preparing" && state != "running" {
		return operation.EffectResult{}, ErrMatchTerminal
	}
	if state == "running" && (len(participants) < 2 || len(participants) > 4) {
		return operation.EffectResult{}, operation.ErrInvalidEffect
	}
	var releaseID string
	if err := tx.QueryRow(ctx, "SELECT content_release_id FROM matches WHERE id=$1", e.input.MatchID).Scan(&releaseID); err != nil {
		return operation.EffectResult{}, fmt.Errorf("read canceled match release: %w", err)
	}

	reservations, err := activeReservations(ctx, tx, e.input.MatchID, state)
	if err != nil {
		return operation.EffectResult{}, err
	}
	for _, reservation := range reservations {
		action := storageenergy.ReleaseAction
		if state == "running" {
			action = storageenergy.RefundAction
		}
		if _, err := e.store.energy.Apply(ctx, tx, effect, storageenergy.Mutation{Action: action, ProfileID: reservation.ProfileID, MatchID: e.input.MatchID, ReadyRevision: reservation.ReadyRevision, At: effect.Now}); err != nil {
			return operation.EffectResult{}, fmt.Errorf("apply terminal energy transition: %w", err)
		}
	}

	resultParticipants := make([]ParticipantReceipt, 0, len(participants))
	for _, participant := range participants {
		var carry int64
		if releaseID == "content-04" || releaseID == "content-05" {
			if err := tx.QueryRow(ctx, "SELECT survival_carry_us FROM profiles WHERE id=$1", participant.ProfileID).Scan(&carry); err != nil {
				return operation.EffectResult{}, fmt.Errorf("read canceled participant carry: %w", err)
			}
		}
		if err := writeParticipantResult(ctx, tx, e.input.MatchID, participant, 0, 0, 0, carry, carry, 0); err != nil {
			return operation.EffectResult{}, err
		}
		profile, err := loadProgressionProfile(ctx, tx, participant.ProfileID)
		if err != nil {
			return operation.EffectResult{}, err
		}
		resultParticipants = append(resultParticipants, ParticipantReceipt{ProfileID: participant.ProfileID, Experience: profile.Experience, Level: profile.Level, SurvivalCarryUSBefore: carry, SurvivalCarryUSAfter: carry})
	}
	if err := finishMatch(ctx, tx, e.input.MatchID, "canceled", e.input.CanceledAt, e.input.FinishReason, effect.OperationID); err != nil {
		return operation.EffectResult{}, err
	}
	return terminalEffectResult(e.input.MatchID, "canceled", resultParticipants, versions)
}

func matchRules(ctx context.Context, tx pgx.Tx, matchID string) (catalog.Manifest, string, string, error) {
	var releaseID, roomKind string
	var encoded []byte
	if err := tx.QueryRow(ctx, `SELECT m.content_release_id,m.room_kind,r.manifest
		FROM matches m JOIN content_releases r ON r.id=m.content_release_id WHERE m.id=$1`, matchID).Scan(&releaseID, &roomKind, &encoded); err != nil {
		return catalog.Manifest{}, "", "", fmt.Errorf("read match release: %w", err)
	}
	var manifest catalog.Manifest
	if err := json.Unmarshal(encoded, &manifest); err != nil {
		return catalog.Manifest{}, "", "", fmt.Errorf("decode match release manifest: %w", err)
	}
	if len(manifest.Levels) == 0 || manifest.Levels[0].Number != 1 {
		return catalog.Manifest{}, "", "", fmt.Errorf("invalid match release levels: %w", operation.ErrInvalidEffect)
	}
	oldRewards := catalog.MatchRewards{Winner: 20, Second: 10, Third: 5}
	newRewards := catalog.MatchRewards{Winner: 20, Second: 10, Third: 5, Fourth: 2, SimultaneousFinalDefeat: 2}
	oldEconomy := catalog.EconomyRules{SurvivalGoldIntervalSeconds: 20, QuickRewardMatches: 100, QuickRewardCrystals: 1}
	newEconomy := oldEconomy
	newEconomy.SurvivalGoldCarryEnabled = true
	switch releaseID {
	case "content-01":
		if manifest.Rewards != oldRewards || manifest.Economy != (catalog.EconomyRules{}) {
			return catalog.Manifest{}, "", "", fmt.Errorf("invalid content-01 result rules: %w", operation.ErrInvalidEffect)
		}
	case "content-02", "content-03":
		if manifest.Rewards != oldRewards || manifest.Economy != oldEconomy {
			return catalog.Manifest{}, "", "", fmt.Errorf("invalid legacy result rules: %w", operation.ErrInvalidEffect)
		}
	case "content-04", "content-05":
		if manifest.Rewards != newRewards || manifest.Economy != newEconomy {
			return catalog.Manifest{}, "", "", fmt.Errorf("invalid carry result rules: %w", operation.ErrInvalidEffect)
		}
		if releaseID == "content-05" && !content05Levels(manifest.Levels) {
			return catalog.Manifest{}, "", "", fmt.Errorf("invalid content-05 level thresholds: %w", operation.ErrInvalidEffect)
		}
	default:
		return catalog.Manifest{}, "", "", fmt.Errorf("unsupported match release %q: %w", releaseID, operation.ErrInvalidEffect)
	}
	return manifest, releaseID, roomKind, nil
}

func content05Levels(levels []catalog.Level) bool {
	if len(levels) != 10 {
		return false
	}
	thresholds := [...]int{0, 30, 60, 120, 500, 800, 1200, 1700, 2300, 3000}
	for index, level := range levels {
		gold, minimumEnergy := 25, 40
		if index == 0 {
			gold, minimumEnergy = 0, 0
		}
		if level.Number != index+1 || level.RequiredXP != thresholds[index] || level.RewardGold != gold || level.MinimumEnergy != minimumEnergy {
			return false
		}
	}
	return true
}

func survivalAward(aliveUS, carryBefore int64, rules catalog.EconomyRules) (gold, carryAfter int64, err error) {
	intervalUS := int64(rules.SurvivalGoldIntervalSeconds) * 1_000_000
	if intervalUS <= 0 || aliveUS < 0 || carryBefore < 0 || carryBefore >= intervalUS ||
		!rules.SurvivalGoldCarryEnabled && carryBefore != 0 || aliveUS > math.MaxInt64-carryBefore {
		return 0, 0, operation.ErrInvalidEffect
	}
	total := aliveUS + carryBefore
	gold = total / intervalUS
	if rules.SurvivalGoldCarryEnabled {
		carryAfter = total % intervalUS
	}
	return gold, carryAfter, nil
}

type storedParticipant struct {
	ProfileID     string
	ReadyRevision int
	Outcome       progression.MatchOutcome
}

func lockedMatchParticipants(ctx context.Context, tx pgx.Tx, matchID string, supplied []Participant) (string, []storedParticipant, map[string]int64, error) {
	var state string
	if err := tx.QueryRow(ctx, "SELECT state FROM matches WHERE id=$1", matchID).Scan(&state); err != nil {
		return "", nil, nil, fmt.Errorf("read locked match state: %w", err)
	}

	// A D09 leave keeps its row for auditability, but it has released its
	// reservation and cannot be part of this attempt's terminal composition.
	// Only ready/preparing and playing/dead current participants are fenced.
	rows, err := tx.Query(ctx, "SELECT profile_id,ready_revision FROM match_participants WHERE match_id=$1 AND state IN ('ready','playing','dead') ORDER BY profile_id FOR UPDATE", matchID)
	if err != nil {
		return "", nil, nil, fmt.Errorf("lock match participants: %w", err)
	}
	defer rows.Close()
	participants := make([]storedParticipant, 0, len(supplied))
	for rows.Next() {
		var participant storedParticipant
		if err := rows.Scan(&participant.ProfileID, &participant.ReadyRevision); err != nil {
			return "", nil, nil, fmt.Errorf("scan match participant: %w", err)
		}
		participants = append(participants, participant)
	}
	if err := rows.Err(); err != nil {
		return "", nil, nil, fmt.Errorf("iterate match participants: %w", err)
	}
	if len(participants) != len(supplied) {
		return "", nil, nil, operation.ErrInvalidEffect
	}

	byProfile := make(map[string]Participant, len(supplied))
	for _, participant := range supplied {
		if _, duplicate := byProfile[participant.ProfileID]; duplicate {
			return "", nil, nil, operation.ErrInvalidEffect
		}
		byProfile[participant.ProfileID] = participant
	}
	for index := range participants {
		suppliedParticipant, ok := byProfile[participants[index].ProfileID]
		if !ok || suppliedParticipant.ReadyRevision != participants[index].ReadyRevision {
			return "", nil, nil, operation.ErrInvalidEffect
		}
		participants[index].Outcome = suppliedParticipant.Outcome
	}

	versions := make(map[string]int64, len(participants))
	for _, participant := range participants {
		var version int64
		if err := tx.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", participant.ProfileID).Scan(&version); err != nil {
			return "", nil, nil, fmt.Errorf("read locked profile version: %w", err)
		}
		versions[participant.ProfileID] = version
	}
	return state, participants, versions, nil
}

type reservation struct {
	ProfileID     string
	ReadyRevision int
}

func activeReservations(ctx context.Context, tx pgx.Tx, matchID, matchState string) ([]reservation, error) {
	state := "reserved"
	if matchState == "running" {
		state = "committed"
	}
	rows, err := tx.Query(ctx, "SELECT profile_id,ready_revision FROM energy_reservations WHERE match_id=$1 AND state=$2 ORDER BY profile_id,ready_revision FOR UPDATE", matchID, state)
	if err != nil {
		return nil, fmt.Errorf("lock active energy reservations: %w", err)
	}
	defer rows.Close()
	reservations := make([]reservation, 0)
	for rows.Next() {
		var value reservation
		if err := rows.Scan(&value.ProfileID, &value.ReadyRevision); err != nil {
			return nil, fmt.Errorf("scan active energy reservation: %w", err)
		}
		reservations = append(reservations, value)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate active energy reservations: %w", err)
	}
	return reservations, nil
}

func loadProgressionProfile(ctx context.Context, tx pgx.Tx, profileID string) (progression.Profile, error) {
	var profile progression.Profile
	if err := tx.QueryRow(ctx, "SELECT experience,level FROM profiles WHERE id=$1", profileID).Scan(&profile.Experience, &profile.Level); err != nil {
		return progression.Profile{}, fmt.Errorf("read locked profile progression: %w", err)
	}
	return profile, nil
}

func writeParticipantResult(ctx context.Context, tx pgx.Tx, matchID string, participant storedParticipant, awardedXP, aliveUS, goldSurvival, carryBefore, carryAfter int64, milestoneCrystals int16) error {
	var from, to any
	if participant.Outcome.From > 0 {
		from = participant.Outcome.From
	}
	if participant.Outcome.To > 0 {
		to = participant.Outcome.To
	}
	if _, err := tx.Exec(ctx, "UPDATE match_participants SET state='done',outcome=$1,place_from=$2,place_to=$3,awarded_xp=$4,alive_combat_us=$7,gold_survival=$8,milestone_crystals=$9,survival_carry_us_before=$10,survival_carry_us_after=$11 WHERE match_id=$5 AND profile_id=$6", string(participant.Outcome.Kind), from, to, awardedXP, matchID, participant.ProfileID, aliveUS, goldSurvival, milestoneCrystals, carryBefore, carryAfter); err != nil {
		return fmt.Errorf("write participant terminal result: %w", err)
	}
	return nil
}

func awardCurrency(ctx context.Context, tx pgx.Tx, effect operation.EffectContext, profileID, currency string, amount int64, reason string) error {
	var balance int64
	if err := tx.QueryRow(ctx, "UPDATE wallets SET balance=balance+$1 WHERE profile_id=$2 AND currency=$3 RETURNING balance", amount, profileID, currency).Scan(&balance); err != nil {
		return fmt.Errorf("award %s: %w", currency, err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO wallet_entries(operation_id,profile_id,currency,delta,balance_after,reason,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)", effect.OperationID, profileID, currency, amount, balance, reason, effect.Now); err != nil {
		return fmt.Errorf("journal %s award: %w", currency, err)
	}
	return nil
}

func recordQuickCompletion(ctx context.Context, tx pgx.Tx, effect operation.EffectContext, profileID string, eligible bool, rules catalog.EconomyRules) (int64, bool, error) {
	var count int64
	var awarded bool
	if !eligible {
		err := tx.QueryRow(ctx, "SELECT quick_matches_completed,quick_match_crystal_awarded FROM profiles WHERE id=$1", profileID).Scan(&count, &awarded)
		return count, false, err
	}
	if err := tx.QueryRow(ctx, `UPDATE profiles SET quick_matches_completed=quick_matches_completed+1,
		quick_match_crystal_awarded=quick_match_crystal_awarded OR quick_matches_completed+1 >= $2
		WHERE id=$1 RETURNING quick_matches_completed,quick_match_crystal_awarded`, profileID, rules.QuickRewardMatches).Scan(&count, &awarded); err != nil {
		return 0, false, fmt.Errorf("record quick completion: %w", err)
	}
	if count == int64(rules.QuickRewardMatches) && awarded {
		if err := awardCurrency(ctx, tx, effect, profileID, "crystal", int64(rules.QuickRewardCrystals), fmt.Sprintf("quick.%d_matches", rules.QuickRewardMatches)); err != nil {
			return 0, false, err
		}
		return count, true, nil
	}
	return count, false, nil
}

func finishMatch(ctx context.Context, tx pgx.Tx, matchID, state string, endedAt time.Time, reason, operationID string) error {
	if _, err := tx.Exec(ctx, "UPDATE matches SET state=$1,ended_at=$2,finish_reason=$3,terminal_operation_id=$4 WHERE id=$5", state, endedAt, reason, operationID, matchID); err != nil {
		return fmt.Errorf("write terminal match: %w", err)
	}
	return nil
}

func terminalEffectResult(matchID, state string, participants []ParticipantReceipt, versions map[string]int64) (operation.EffectResult, error) {
	sort.Slice(participants, func(i, j int) bool { return participants[i].ProfileID < participants[j].ProfileID })
	writes := make([]operation.VersionWrite, 0, len(versions))
	for profileID, version := range versions {
		writes = append(writes, operation.VersionWrite{ProfileID: profileID, ExpectedVersion: version, Version: version + 1})
	}
	sort.Slice(writes, func(i, j int) bool { return writes[i].ProfileID < writes[j].ProfileID })
	outcome, err := json.Marshal(terminalOutcome{MatchID: matchID, State: state, Participants: participants})
	if err != nil {
		return operation.EffectResult{}, fmt.Errorf("encode terminal outcome: %w", err)
	}
	outboxes, err := terminalOutboxes(matchID, state, writes)
	if err != nil {
		return operation.EffectResult{}, err
	}
	return operation.EffectResult{Outcome: outcome, VersionWrites: writes, Outbox: outboxes}, nil
}

type terminalOutcome struct {
	MatchID      string               `json:"match_id"`
	State        string               `json:"state"`
	Participants []ParticipantReceipt `json:"participants"`
}

// terminalOutboxPayload lets the recipient fetch its own durable participant
// result. The outbox row itself already scopes the profile; it deliberately
// contains neither another participant's result nor transient world state.
type terminalOutboxPayload struct {
	MatchID string `json:"match_id"`
	State   string `json:"state"`
}

func terminalOutboxes(matchID, state string, writes []operation.VersionWrite) ([]operation.OutboxDescriptor, error) {
	payload, err := json.Marshal(terminalOutboxPayload{MatchID: matchID, State: state})
	if err != nil {
		return nil, fmt.Errorf("encode terminal outbox payload: %w", err)
	}
	descriptors := make([]operation.OutboxDescriptor, 0, len(writes))
	for _, write := range writes {
		descriptors = append(descriptors, operation.OutboxDescriptor{
			ProfileID:      write.ProfileID,
			ProfileVersion: write.Version,
			Type:           "match." + state,
			Payload:        payload,
		})
	}
	return descriptors, nil
}

func receiptFromEffect(effectReceipt operation.EffectReceipt) (Receipt, error) {
	var outcome terminalOutcome
	if err := json.Unmarshal(effectReceipt.Outcome, &outcome); err != nil {
		return Receipt{}, fmt.Errorf("decode durable terminal outcome: %w", err)
	}
	if outcome.MatchID == "" || (outcome.State != "finished" && outcome.State != "canceled") || (outcome.State == "finished" && len(outcome.Participants) == 0) {
		return Receipt{}, operation.ErrInvalidEffect
	}
	for _, participant := range outcome.Participants {
		if participant.ProfileID == "" || participant.AwardedXP < 0 || participant.Experience < 0 || participant.Level < 1 {
			return Receipt{}, operation.ErrInvalidEffect
		}
	}
	return Receipt{MatchID: outcome.MatchID, State: outcome.State, Participants: outcome.Participants, Operation: effectReceipt}, nil
}

func validFinishInput(input FinishInput) bool {
	if !validCommonInput(input.OperationKey, input.RequestHash, input.MatchID) || input.FinishedAt.IsZero() || input.FinishReason == "" || len(input.Participants) < 2 || len(input.Participants) > 4 {
		return false
	}
	for _, participant := range input.Participants {
		if participant.ProfileID == "" || participant.ExpectedProfileVersion < 1 || participant.ReadyRevision < 0 || participant.AliveCombatUS < 0 {
			return false
		}
	}
	return true
}

func validCancelInput(input CancelInput) bool {
	if !validCommonInput(input.OperationKey, input.RequestHash, input.MatchID) || input.CanceledAt.IsZero() || input.FinishReason == "" || len(input.Participants) > 4 {
		return false
	}
	for _, participant := range input.Participants {
		if participant.ProfileID == "" || participant.ExpectedProfileVersion < 0 || participant.ReadyRevision < 0 {
			return false
		}
	}
	return true
}

func validCommonInput(key string, requestHash []byte, matchID string) bool {
	return key != "" && len(requestHash) == 32 && matchID != ""
}
