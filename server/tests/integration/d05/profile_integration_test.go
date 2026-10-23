//go:build integration

package d05_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	storagepool "github.com/Stasyamba/BombersOpensource/server/internal/storage/pool"
	profilestore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	databaseURLEnv    = "TEST_DATABASE_URL"
	databasePrefix    = "bombers_d05_"
	runtimeGeneration = int64(7)
)

type fixture struct {
	Version          string `json:"version"`
	Timeout          string `json:"timeout"`
	CleanupTimeout   string `json:"cleanup_timeout"`
	CatalogReleaseID string `json:"catalog_release_id"`
	Nickname         struct {
		Display string `json:"display"`
		Key     string `json:"key"`
	} `json:"nickname"`
	Starter struct {
		Experience        int64    `json:"experience"`
		Level             int16    `json:"level"`
		Gold              int64    `json:"gold"`
		Crystal           int64    `json:"crystal"`
		Premium           int64    `json:"premium"`
		Energy            int64    `json:"energy"`
		OwnedCharacters   []string `json:"owned_characters"`
		SelectedCharacter string   `json:"selected_character"`
		AdditionalUses    int64    `json:"additional_uses"`
	} `json:"starter"`
	AboveJavaScriptSafeInteger int64 `json:"above_javascript_safe_integer"`
	ReadConsistency            struct {
		RequiredIsolation string `json:"required_isolation"`
		MissingProfileErr string `json:"missing_profile_error"`
	} `json:"read_consistency"`
	CreateOrLoadConsistency struct {
		CallerIsolation string `json:"caller_isolation"`
		Result          string `json:"result"`
	} `json:"create_or_load_consistency"`
}

type temporaryDatabase struct {
	admin *pgx.Conn
	conn  *pgx.Conn
	name  string
	url   string
}

func TestIntegrationD05K01_CreateFullStarterProfile(t *testing.T) {
	f, ctx, database, release := setup(t)
	tx := begin(t, ctx, database.conn)
	input := createInput(t, f, release, profileID(1), "Бомбер")
	got, created := mustCreateOrLoad(t, ctx, tx, input, operationID(1))
	if !created {
		t.Fatal("new nickname reported an existing profile")
	}
	assertStarterSnapshot(t, got, f, input)
	assertProfileInvisibleOutsideTransaction(t, ctx, database.url, input.ProfileID)
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit caller-owned profile transaction: %v", err)
	}
	assertStarterRows(t, ctx, database.conn, input, operationID(1), f)

	tx = begin(t, ctx, database.conn)
	mustExec(t, ctx, tx, "UPDATE wallets SET balance=$1 WHERE profile_id=$2 AND currency='gold'", f.AboveJavaScriptSafeInteger, input.ProfileID)
	mustExec(t, ctx, tx, "UPDATE profile_energy SET units=$1, reserved_units=0, regen_anchor_at=NULL WHERE profile_id=$2", f.AboveJavaScriptSafeInteger, input.ProfileID)
	exact, err := profilestore.New().Read(ctx, tx, input.ProfileID)
	if err != nil {
		t.Fatalf("read profile with int64 counters: %v", err)
	}
	if exact.Wallets.Gold != f.AboveJavaScriptSafeInteger || exact.Energy.Units != f.AboveJavaScriptSafeInteger {
		t.Fatalf("Read rounded durable int64 counters: gold=%d energy=%d want %d", exact.Wallets.Gold, exact.Energy.Units, f.AboveJavaScriptSafeInteger)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback int64 observation transaction: %v", err)
	}
}

func TestIntegrationD05K02_ReplayCollisionAndRollback(t *testing.T) {
	t.Run("d03_lost_commit_resolve_and_same_key_replay", func(t *testing.T) {
		f, ctx, database, release := setup(t)
		input := createInput(t, f, release, profileID(2), "Бомбер")
		operationInput := freshOperationInput(input.ProfileID, "d05:lost-commit")
		effect := &profileCreationEffect{input: input}
		lost := true
		afterCommit := 0
		store := operation.NewForIntegrationTests(openOperationPool(t, ctx, database.url, 2), operation.IntegrationFaults{AfterCommit: func(context.Context, int) error {
			afterCommit++
			if lost {
				lost = false
				return operation.ErrCommitResponseLost
			}
			return nil
		}})
		if _, err := store.ExecuteEffect(ctx, operationInput, effect); !errors.Is(err, operation.ErrOutcomeUnknown) {
			t.Fatalf("lost D03 COMMIT error=%v, want ErrOutcomeUnknown", err)
		}
		resolved, err := store.ResolveEffect(ctx, operationInput.OperationKey)
		if err != nil {
			t.Fatalf("ResolveEffect after lost D03 COMMIT: %v", err)
		}
		replayed, err := store.ExecuteEffect(ctx, operationInput, &profileCreationEffect{input: input})
		if err != nil || !replayed.Replay {
			t.Fatalf("same-key ExecuteEffect replay=(%+v,%v), want durable replay", replayed, err)
		}
		if afterCommit != 2 || effect.applications != 1 {
			t.Fatalf("D03 lost-response calls=(afterCommit=%d effect=%d), want 2 and 1", afterCommit, effect.applications)
		}
		assertSameReceipt(t, resolved, replayed)
		assertD03CreationReceipt(t, ctx, database.conn, operationInput, resolved, input)
		assertStarterRows(t, ctx, database.conn, input, resolved.OperationID, f)
	})

	t.Run("materially_changed_profile_repeat_preserves_return_and_rows", func(t *testing.T) {
		f, ctx, database, release := setup(t)
		input := createInput(t, f, release, profileID(3), "Бомбер")
		tx := begin(t, ctx, database.conn)
		created, wasCreated := mustCreateOrLoad(t, ctx, tx, input, operationID(3))
		if !wasCreated {
			t.Fatal("first creation reported replay")
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit profile before material change: %v", err)
		}
		want := mutateProfile(t, ctx, database.conn, input, created, operationID(3), f)

		retry := begin(t, ctx, database.conn)
		retryInput := createInput(t, f, release, profileID(4), "бомбер")
		replayed, replayedCreated, err := profilestore.New().CreateOrLoad(ctx, retry, retryInput, operationID(3))
		if err != nil {
			t.Fatalf("CreateOrLoad materially changed existing profile: %v", err)
		}
		if replayedCreated {
			t.Fatal("existing canonical nickname reported a new profile")
		}
		assertSnapshot(t, replayed, want)
		read, err := profilestore.New().Read(ctx, retry, input.ProfileID)
		if err != nil {
			t.Fatalf("Read materially changed profile: %v", err)
		}
		assertSnapshot(t, read, want)
		if err := retry.Commit(ctx); err != nil {
			t.Fatalf("commit existing-profile read transaction: %v", err)
		}
		assertMaterializedSnapshot(t, ctx, database.conn, input.ProfileID, want)
		assertCharactersAcquiredBy(t, ctx, database.conn, input.ProfileID, operationID(3), want.OwnedCharacters)
	})

	t.Run("concurrent_canonical_nickname_collision", func(t *testing.T) {
		f, ctx, database, release := setup(t)
		start := make(chan struct{})
		type reply struct {
			snapshot domain.Snapshot
			input    domain.CreateInput
			created  bool
			err      error
		}
		replies := make(chan reply, 2)
		inputs := []domain.CreateInput{
			createInput(t, f, release, profileID(10), "Бомбер"),
			createInput(t, f, release, profileID(11), "бомбер"),
		}
		var ready sync.WaitGroup
		ready.Add(2)
		for index, input := range inputs {
			go func(index int, input domain.CreateInput) {
				ready.Done()
				connection, err := pgx.Connect(ctx, database.url)
				if err != nil {
					replies <- reply{input: input, err: fmt.Errorf("open concurrent connection: %w", err)}
					return
				}
				defer func(close func(context.Context) error) { _ = close(context.Background()) }(connection.Close)
				tx, err := connection.Begin(ctx)
				if err != nil {
					replies <- reply{input: input, err: fmt.Errorf("begin concurrent transaction: %w", err)}
					return
				}
				defer func(close func(context.Context) error) { _ = close(context.Background()) }(tx.Rollback)
				<-start
				snapshot, created, err := createOrLoad(ctx, tx, input, operationID(10+index))
				if err == nil {
					err = tx.Commit(ctx)
				}
				replies <- reply{snapshot: snapshot, input: input, created: created, err: err}
			}(index, input)
		}
		ready.Wait()
		close(start)
		first, second := <-replies, <-replies
		for _, got := range []reply{first, second} {
			if got.err != nil {
				t.Fatalf("concurrent nickname creation: %v", got.err)
			}
		}
		if first.created == second.created || first.snapshot.ID != second.snapshot.ID {
			t.Fatalf("collision results=(%+v,%+v), want one creator and one shared durable profile", first, second)
		}
		winner := first
		if second.created {
			winner = second
		}
		assertStarterSnapshot(t, winner.snapshot, f, winner.input)
		assertSnapshot(t, first.snapshot, second.snapshot)
		assertProfileCardinality(t, ctx, database.conn, 1, 2, 3, 1)
	})

	t.Run("caller_rollback_leaves_no_partial_profile", func(t *testing.T) {
		f, ctx, database, release := setup(t)
		input := createInput(t, f, release, profileID(4), "Откат")
		tx := begin(t, ctx, database.conn)
		mustCreateOrLoad(t, ctx, tx, input, operationID(4))
		if err := tx.Rollback(ctx); err != nil {
			t.Fatalf("rollback caller-owned profile transaction: %v", err)
		}
		assertProfileCardinality(t, ctx, database.conn, 0, 0, 0, 0)
	})
}

func TestIntegrationD05K03_SelectedHeroOwnedAndUsesDurable(t *testing.T) {
	t.Run("unowned_selected_character_is_rejected_without_commit", func(t *testing.T) {
		f, ctx, database, release := setup(t)
		input := createInput(t, f, release, profileID(5), "Запрет")
		starter := input.Starter
		starter.SelectedCharacter = "zombie"
		starter.OwnedCharacterCodes = []string{"joe", "r2-d3"}
		input.Starter = starter
		tx := begin(t, ctx, database.conn)
		_, _, err := createOrLoad(ctx, tx, input, operationID(5))
		if err == nil {
			if err := tx.Commit(ctx); err == nil {
				t.Fatal("factory committed an unowned selected character")
			}
		} else if rollbackErr := tx.Rollback(ctx); rollbackErr != nil {
			t.Fatalf("rollback rejected selected-character transaction: %v", rollbackErr)
		}
		assertProfileCardinality(t, ctx, database.conn, 0, 0, 0, 0)
	})

	t.Run("match_local_use_does_not_change_owned_uses", func(t *testing.T) {
		f, ctx, database, release := setup(t)
		input := createInput(t, f, release, profileID(6), "Комплект")
		tx := begin(t, ctx, database.conn)
		got, _ := mustCreateOrLoad(t, ctx, tx, input, operationID(6))
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit starter profile: %v", err)
		}
		mustExec(t, ctx, database.conn, "INSERT INTO profile_items (profile_id,item_code,owned_uses) VALUES ($1,'dynamite',3)", input.ProfileID)

		tx = begin(t, ctx, database.conn)
		loaded, err := profilestore.New().Read(ctx, tx, input.ProfileID)
		if err != nil {
			t.Fatalf("read saved profile: %v", err)
		}
		if got.SelectedCharacterCode != "joe" || !contains(loaded.OwnedCharacters, loaded.SelectedCharacterCode) {
			t.Fatalf("selected hero=%q owned=%v, want durable ownership", loaded.SelectedCharacterCode, loaded.OwnedCharacters)
		}
		matchUses := append([]domain.OwnedItem(nil), loaded.OwnedItems...)
		for index := range matchUses {
			if matchUses[index].Code == "dynamite" {
				matchUses[index].OwnedUses--
			}
		}
		if gotUses, ok := ownedUses(matchUses, "dynamite"); !ok || gotUses != 2 {
			t.Fatalf("match-local dynamite uses=(%d,%t), want 2 true", gotUses, ok)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatalf("commit match-local copy read transaction: %v", err)
		}
		reReadTx := begin(t, ctx, database.conn)
		durable, err := profilestore.New().Read(ctx, reReadTx, input.ProfileID)
		if err != nil {
			t.Fatalf("reread durable uses: %v", err)
		}
		if gotUses, ok := ownedUses(durable.OwnedItems, "dynamite"); !ok || gotUses != 3 {
			t.Fatalf("durable dynamite uses=(%d,%t), want 3 true after match-local copy mutation", gotUses, ok)
		}
		if err := reReadTx.Commit(ctx); err != nil {
			t.Fatalf("commit durable reread: %v", err)
		}
	})
}

func TestIntegrationD05ReadMissingProfileReturnsNoRowsAndKeepsTransactionUsable(t *testing.T) {
	_, ctx, database, _ := setup(t)
	tx := begin(t, ctx, database.conn)
	_, err := profilestore.New().Read(ctx, tx, profileID(99))
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("Read missing profile error=%v, want pgx.ErrNoRows", err)
	}
	var one int
	if err := tx.QueryRow(ctx, "SELECT 1").Scan(&one); err != nil || one != 1 {
		t.Fatalf("caller transaction unusable after missing Read: value=%d error=%v", one, err)
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatalf("rollback missing-profile transaction: %v", err)
	}
}

func TestIntegrationD05ReadRepeatableReadSnapshotSurvivesConcurrentCommit(t *testing.T) {
	f, ctx, database, release := setup(t)
	input := createInput(t, f, release, profileID(7), "Снимок")
	tx := begin(t, ctx, database.conn)
	created, _ := mustCreateOrLoad(t, ctx, tx, input, operationID(7))
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit profile for repeatable-read control: %v", err)
	}
	before := mutateProfile(t, ctx, database.conn, input, created, operationID(7), f)
	reader, err := database.conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatalf("begin caller repeatable-read transaction: %v", err)
	}
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(reader.Rollback)
	var version int64
	if err := reader.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", input.ProfileID).Scan(&version); err != nil || version != before.Version {
		t.Fatalf("establish repeatable-read snapshot: version=%d error=%v", version, err)
	}
	writer, err := pgx.Connect(ctx, database.url)
	if err != nil {
		t.Fatalf("open concurrent profile writer: %v", err)
	}
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(writer.Close)
	mutateProfileAfterSnapshot(t, ctx, writer, input.ProfileID, before, f)
	got, err := profilestore.New().Read(ctx, reader, input.ProfileID)
	if err != nil {
		t.Fatalf("Read repeatable-read snapshot: %v", err)
	}
	assertSnapshot(t, got, before)
	if err := reader.Commit(ctx); err != nil {
		t.Fatalf("commit caller repeatable-read transaction: %v", err)
	}
	assertProfileVersion(t, ctx, database.conn, input.ProfileID, before.Version+1)
}

func TestIntegrationD05CreateOrLoadReadCommittedReturnsOneCommittedState(t *testing.T) {
	f, ctx, database, release := setup(t)
	input := createInput(t, f, release, profileID(8), "Целый снимок")
	before := seedConsistencySnapshot(t, ctx, database.conn, input, operationID(8), f)
	preservedBefore := cloneSnapshot(before)
	after := snapshotAfterConcurrentCommit(before, f)
	assertConcurrentSnapshotsSeparated(t, before, preservedBefore, after)
	retryInput := createInput(t, f, release, profileID(9), "целый снимок")
	outcome := runReadCommittedSnapshotGate(t, ctx, database, input.ProfileID, before, after, func(ctx context.Context, tx pgx.Tx) observedSnapshotResult {
		snapshot, created, err := profilestore.New().CreateOrLoad(ctx, tx, retryInput, operationID(8))
		return observedSnapshotResult{snapshot: snapshot, created: created, err: err}
	})
	if outcome.result.created {
		t.Fatal("existing profile returned created=true during read-committed control")
	}
	if !isWholeCommittedSnapshot(outcome.result.snapshot, before, after) {
		t.Fatalf("CreateOrLoad mixed committed states\n got: %+v\nbefore: %+v\n after: %+v", outcome.result.snapshot, before, after)
	}
	if outcome.writerBlocked && !sameSnapshot(outcome.result.snapshot, before) {
		t.Fatalf("writer was blocked by reader, but reader snapshot was not the complete pre-commit state")
	}
}

func TestIntegrationD05SnapshotObservationCalibration(t *testing.T) {
	tests := []struct {
		name           string
		nickname       string
		read           func(context.Context, pgx.Tx, string) (domain.Snapshot, error)
		wantBlocked    bool
		wantConsistent bool
	}{
		{name: "positive_single_statement_snapshot", nickname: "Калибровка Один", read: readCalibrationSingleStatement, wantConsistent: true},
		{name: "positive_root_lock_multi_query_snapshot", nickname: "Калибровка Два", read: readCalibrationRootLocked, wantBlocked: true, wantConsistent: true},
		{name: "negative_unprotected_multi_query_is_rejected", nickname: "Калибровка Три", read: readCalibrationUnprotected},
	}
	for index, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			f, ctx, database, release := setup(t)
			input := createInput(t, f, release, profileID(20+index), test.nickname)
			before := seedConsistencySnapshot(t, ctx, database.conn, input, operationID(20+index), f)
			preservedBefore := cloneSnapshot(before)
			after := snapshotAfterConcurrentCommit(before, f)
			assertConcurrentSnapshotsSeparated(t, before, preservedBefore, after)
			outcome := runReadCommittedSnapshotGate(t, ctx, database, input.ProfileID, before, after, func(ctx context.Context, tx pgx.Tx) observedSnapshotResult {
				snapshot, err := test.read(ctx, tx, input.ProfileID)
				return observedSnapshotResult{snapshot: snapshot, err: err}
			})
			observedState := "mixed"
			if sameSnapshot(outcome.result.snapshot, before) {
				observedState = "before"
			} else if sameSnapshot(outcome.result.snapshot, after) {
				observedState = "after"
			}
			t.Logf("gate observed state=%s writer_blocked=%t", observedState, outcome.writerBlocked)
			consistent := isWholeCommittedSnapshot(outcome.result.snapshot, before, after)
			if consistent != test.wantConsistent {
				t.Fatalf("calibration consistency=%t, want %t\n got: %+v\nbefore: %+v\n after: %+v", consistent, test.wantConsistent, outcome.result.snapshot, before, after)
			}
			if outcome.writerBlocked != test.wantBlocked {
				t.Fatalf("calibration writerBlocked=%t, want %t", outcome.writerBlocked, test.wantBlocked)
			}
			if outcome.writerBlocked && !sameSnapshot(outcome.result.snapshot, before) {
				t.Fatalf("blocked calibration returned a state other than the complete before snapshot: %+v", outcome.result.snapshot)
			}
			if !test.wantConsistent {
				wantMixed := cloneSnapshot(after)
				wantMixed.ID = before.ID
				wantMixed.Nickname = before.Nickname
				wantMixed.SelectedCharacterCode = before.SelectedCharacterCode
				wantMixed.Experience = before.Experience
				wantMixed.Level = before.Level
				wantMixed.Version = before.Version
				wantMixed.CreatedAt = before.CreatedAt
				wantMixed.UpdatedAt = before.UpdatedAt
				assertSnapshot(t, outcome.result.snapshot, wantMixed)
				return
			}
			committedReader := begin(t, ctx, database.conn)
			committed, err := test.read(ctx, committedReader, input.ProfileID)
			if err != nil {
				t.Fatalf("read complete after-state calibration: %v", err)
			}
			if err := committedReader.Commit(ctx); err != nil {
				t.Fatalf("commit complete after-state calibration reader: %v", err)
			}
			if !sameSnapshot(committed, after) || !isWholeCommittedSnapshot(committed, before, after) {
				t.Fatalf("complete after-state oracle rejected a valid snapshot\n got: %+v\nwant: %+v", committed, after)
			}
			t.Log("whole-after oracle branch accepted the committed PostgreSQL state")
		})
	}
}

type observedSnapshotResult struct {
	snapshot domain.Snapshot
	created  bool
	err      error
}

type snapshotGateOutcome struct {
	result        observedSnapshotResult
	writerBlocked bool
}

func runReadCommittedSnapshotGate(t *testing.T, ctx context.Context, database *temporaryDatabase, profileID string, before, after domain.Snapshot, read func(context.Context, pgx.Tx) observedSnapshotResult) snapshotGateOutcome {
	t.Helper()
	reader := begin(t, ctx, database.conn) // D03-compatible default READ COMMITTED.
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(reader.Rollback)
	releaseReader := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseReader) }) }
	t.Cleanup(release)
	stateObserved := make(chan struct{})
	observedTx := &snapshotObservationTx{Tx: reader, afterStateRead: func() {
		close(stateObserved)
		<-releaseReader
	}}
	readerResults := make(chan observedSnapshotResult, 1)
	go func() { readerResults <- read(ctx, observedTx) }()

	select {
	case result := <-readerResults:
		t.Fatalf("snapshot reader returned before the semantic state-read boundary: %+v", result)
	case <-stateObserved:
	}

	writer, err := pgx.Connect(ctx, database.url)
	if err != nil {
		t.Fatalf("open concurrent read-committed writer: %v", err)
	}
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(writer.Close)
	writerStarted, writerDone := startConcurrentProfileCommit(ctx, writer, profileID, after)
	writerPID := <-writerStarted
	blocked := waitForWriterBlock(t, ctx, database.url, writerPID, writerDone)
	release()
	result := <-readerResults
	if result.err != nil {
		t.Fatalf("read-committed snapshot control: %v", result.err)
	}
	if err := reader.Commit(ctx); err != nil {
		t.Fatalf("commit caller read-committed transaction: %v", err)
	}
	if err := <-writerDone; err != nil {
		t.Fatalf("concurrent profile writer: %v", err)
	}
	assertMaterializedSnapshot(t, ctx, database.conn, profileID, after)
	return snapshotGateOutcome{result: result, writerBlocked: blocked}
}

// snapshotObservationTx is test-only. The reader explicitly announces its
// first logical profile-state read through the semantic hook declared by the
// profile storage boundary; the wrapper never inspects SQL text.
type snapshotObservationTx struct {
	pgx.Tx
	afterStateRead func()
	once           sync.Once
}

func (tx *snapshotObservationTx) D05SnapshotReadBoundaryForTesting() {
	tx.once.Do(tx.afterStateRead)
}

func readCalibrationSingleStatement(ctx context.Context, tx pgx.Tx, profileID string) (domain.Snapshot, error) {
	var got domain.Snapshot
	var itemCodes []string
	var itemUses []int64
	got.ID = profileID
	err := tx.QueryRow(ctx, `SELECT
		p.nickname_display,p.nickname_key,p.selected_character_code,p.experience,p.level,p.version,p.created_at,p.updated_at,
		(SELECT balance FROM wallets WHERE profile_id=p.id AND currency='gold'),
		(SELECT balance FROM wallets WHERE profile_id=p.id AND currency='crystal'),
		(SELECT balance FROM wallets WHERE profile_id=p.id AND currency='premium'),
		e.units,e.reserved_units,e.regen_anchor_at,
		ARRAY(SELECT character_code FROM profile_characters WHERE profile_id=p.id ORDER BY character_code),
		ARRAY(SELECT item_code FROM profile_items WHERE profile_id=p.id ORDER BY item_code),
		ARRAY(SELECT owned_uses::bigint FROM profile_items WHERE profile_id=p.id ORDER BY item_code)
		FROM public.profiles AS p
		JOIN public.profile_energy AS e ON e.profile_id=p.id
		WHERE p.id=$1`, profileID).Scan(
		&got.Nickname.Display, &got.Nickname.Key, &got.SelectedCharacterCode, &got.Experience, &got.Level, &got.Version, &got.CreatedAt, &got.UpdatedAt,
		&got.Wallets.Gold, &got.Wallets.Crystal, &got.Wallets.Premium,
		&got.Energy.Units, &got.Energy.ReservedUses, &got.Energy.RegenAnchorAt,
		&got.OwnedCharacters, &itemCodes, &itemUses,
	)
	if err != nil {
		return domain.Snapshot{}, err
	}
	if len(itemCodes) != len(itemUses) {
		return domain.Snapshot{}, fmt.Errorf("single-statement item columns differ: codes=%d uses=%d", len(itemCodes), len(itemUses))
	}
	got.OwnedItems = make([]domain.OwnedItem, len(itemCodes))
	for index := range itemCodes {
		got.OwnedItems[index] = domain.OwnedItem{Code: itemCodes[index], OwnedUses: itemUses[index]}
	}
	profilestore.SnapshotReadBoundaryForTesting(tx)
	return got, nil
}

func readCalibrationRootLocked(ctx context.Context, tx pgx.Tx, profileID string) (domain.Snapshot, error) {
	return readCalibrationMultiStatement(ctx, tx, profileID, true)
}

func readCalibrationUnprotected(ctx context.Context, tx pgx.Tx, profileID string) (domain.Snapshot, error) {
	return readCalibrationMultiStatement(ctx, tx, profileID, false)
}

func readCalibrationMultiStatement(ctx context.Context, tx pgx.Tx, profileID string, lockRoot bool) (domain.Snapshot, error) {
	var got domain.Snapshot
	got.ID = profileID
	query := `SELECT nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at
		FROM public.profiles WHERE id=$1`
	if lockRoot {
		query += " FOR UPDATE"
	}
	if err := tx.QueryRow(ctx, query, profileID).Scan(&got.Nickname.Display, &got.Nickname.Key, &got.SelectedCharacterCode, &got.Experience, &got.Level, &got.Version, &got.CreatedAt, &got.UpdatedAt); err != nil {
		return domain.Snapshot{}, err
	}
	profilestore.SnapshotReadBoundaryForTesting(tx)
	if err := tx.QueryRow(ctx, `SELECT
		max(balance) FILTER (WHERE currency='gold'),
		max(balance) FILTER (WHERE currency='crystal'),
		max(balance) FILTER (WHERE currency='premium')
		FROM public.wallets WHERE profile_id=$1`, profileID).Scan(&got.Wallets.Gold, &got.Wallets.Crystal, &got.Wallets.Premium); err != nil {
		return domain.Snapshot{}, err
	}
	if err := tx.QueryRow(ctx, "SELECT units,reserved_units,regen_anchor_at FROM public.profile_energy WHERE profile_id=$1", profileID).Scan(&got.Energy.Units, &got.Energy.ReservedUses, &got.Energy.RegenAnchorAt); err != nil {
		return domain.Snapshot{}, err
	}
	characters, err := tx.Query(ctx, "SELECT character_code FROM public.profile_characters WHERE profile_id=$1 ORDER BY character_code", profileID)
	if err != nil {
		return domain.Snapshot{}, err
	}
	got.OwnedCharacters, err = pgx.CollectRows(characters, pgx.RowTo[string])
	if err != nil {
		return domain.Snapshot{}, err
	}
	items, err := tx.Query(ctx, "SELECT item_code,owned_uses::bigint FROM public.profile_items WHERE profile_id=$1 ORDER BY item_code", profileID)
	if err != nil {
		return domain.Snapshot{}, err
	}
	got.OwnedItems, err = pgx.CollectRows(items, pgx.RowToStructByPos[domain.OwnedItem])
	if err != nil {
		return domain.Snapshot{}, err
	}
	return got, nil
}

func startConcurrentProfileCommit(ctx context.Context, conn *pgx.Conn, profileID string, after domain.Snapshot) (<-chan uint32, chan error) {
	started := make(chan uint32, 1)
	done := make(chan error, 1)
	go func() {
		tx, err := conn.Begin(ctx)
		if err != nil {
			done <- fmt.Errorf("begin concurrent writer: %w", err)
			return
		}
		defer func(close func(context.Context) error) { _ = close(context.Background()) }(tx.Rollback)
		started <- conn.PgConn().PID()
		if _, err := tx.Exec(ctx, "UPDATE profiles SET experience=$1,level=$2,version=$3,updated_at=$4 WHERE id=$5", after.Experience, after.Level, after.Version, after.UpdatedAt, profileID); err != nil {
			done <- fmt.Errorf("update concurrent profile root: %w", err)
			return
		}
		for _, wallet := range []struct {
			currency string
			balance  int64
		}{{"gold", after.Wallets.Gold}, {"crystal", after.Wallets.Crystal}, {"premium", after.Wallets.Premium}} {
			if _, err := tx.Exec(ctx, "UPDATE wallets SET balance=$1 WHERE profile_id=$2 AND currency=$3", wallet.balance, profileID, wallet.currency); err != nil {
				done <- fmt.Errorf("update concurrent %s wallet: %w", wallet.currency, err)
				return
			}
		}
		if _, err := tx.Exec(ctx, "UPDATE profile_energy SET units=$1,reserved_units=$2,regen_anchor_at=$3 WHERE profile_id=$4", after.Energy.Units, after.Energy.ReservedUses, after.Energy.RegenAnchorAt, profileID); err != nil {
			done <- fmt.Errorf("update concurrent energy: %w", err)
			return
		}
		for _, item := range after.OwnedItems {
			if _, err := tx.Exec(ctx, "UPDATE profile_items SET owned_uses=$1 WHERE profile_id=$2 AND item_code=$3", item.OwnedUses, profileID, item.Code); err != nil {
				done <- fmt.Errorf("update concurrent item %s: %w", item.Code, err)
				return
			}
		}
		if err := tx.Commit(ctx); err != nil {
			done <- fmt.Errorf("commit concurrent profile state: %w", err)
			return
		}
		done <- nil
	}()
	return started, done
}

func waitForWriterBlock(t *testing.T, ctx context.Context, dsn string, writerPID uint32, done chan error) bool {
	t.Helper()
	observer, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("open writer-block observer: %v", err)
	}
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(observer.Close)
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("concurrent writer before reader release: %v", err)
			}
			done <- nil
			return false
		case <-deadline.C:
			t.Fatal("concurrent writer neither committed nor blocked on profile reader")
		case <-ticker.C:
			var blockers []int32
			if err := observer.QueryRow(ctx, "SELECT pg_blocking_pids($1)", int32(writerPID)).Scan(&blockers); err != nil {
				t.Fatalf("observe concurrent writer blockers: %v", err)
			}
			if len(blockers) > 0 {
				return true
			}
		}
	}
}

func snapshotAfterConcurrentCommit(before domain.Snapshot, f fixture) domain.Snapshot {
	after := cloneSnapshot(before)
	after.Experience++
	after.Level = 4
	after.Version++
	after.UpdatedAt = before.UpdatedAt.Add(time.Hour)
	after.Wallets.Gold++
	after.Wallets.Crystal++
	after.Wallets.Premium++
	after.Energy.Units = f.AboveJavaScriptSafeInteger - 5
	after.Energy.ReservedUses = 3
	for index := range after.OwnedItems {
		after.OwnedItems[index].OwnedUses++
	}
	return after
}

func cloneSnapshot(source domain.Snapshot) domain.Snapshot {
	clone := source
	clone.OwnedCharacters = append([]string(nil), source.OwnedCharacters...)
	clone.OwnedItems = append([]domain.OwnedItem(nil), source.OwnedItems...)
	if source.Energy.RegenAnchorAt != nil {
		regenAnchor := *source.Energy.RegenAnchorAt
		clone.Energy.RegenAnchorAt = &regenAnchor
	}
	return clone
}

func assertConcurrentSnapshotsSeparated(t *testing.T, before, preservedBefore, after domain.Snapshot) {
	t.Helper()
	if !sameSnapshot(before, preservedBefore) {
		t.Fatalf("building the after-state mutated the before-state oracle\n got: %+v\nwant: %+v", before, preservedBefore)
	}
	if before.Experience == after.Experience || before.Level == after.Level || before.Version == after.Version || before.UpdatedAt.Equal(after.UpdatedAt) || before.Wallets.Gold == after.Wallets.Gold || before.Wallets.Crystal == after.Wallets.Crystal || before.Wallets.Premium == after.Wallets.Premium || before.Energy.Units == after.Energy.Units || before.Energy.ReservedUses == after.Energy.ReservedUses {
		t.Fatalf("before/after roots, wallets, and energy must differ: before=%+v after=%+v", before, after)
	}
	if len(before.OwnedItems) != len(after.OwnedItems) || len(before.OwnedItems) == 0 {
		t.Fatalf("before/after item fixtures are not comparable: before=%v after=%v", before.OwnedItems, after.OwnedItems)
	}
	for index := range before.OwnedItems {
		if before.OwnedItems[index].Code != after.OwnedItems[index].Code || before.OwnedItems[index].OwnedUses == after.OwnedItems[index].OwnedUses {
			t.Fatalf("before/after item %d was not deliberately changed: before=%+v after=%+v", index, before.OwnedItems[index], after.OwnedItems[index])
		}
	}
	if &before.OwnedItems[0] == &after.OwnedItems[0] || len(before.OwnedCharacters) > 0 && &before.OwnedCharacters[0] == &after.OwnedCharacters[0] {
		t.Fatal("before/after snapshots share mutable slice storage")
	}
}

func seedConsistencySnapshot(t *testing.T, ctx context.Context, conn *pgx.Conn, input domain.CreateInput, operation string, f fixture) domain.Snapshot {
	t.Helper()
	before := domain.Snapshot{
		ID:                    input.ProfileID,
		Nickname:              input.Nickname,
		SelectedCharacterCode: "zombie",
		Experience:            275,
		Level:                 3,
		Version:               f.AboveJavaScriptSafeInteger + 17,
		Wallets:               domain.Wallets{Gold: 88, Crystal: 89, Premium: f.AboveJavaScriptSafeInteger - 9},
		Energy:                domain.Energy{Units: f.AboveJavaScriptSafeInteger - 7, ReservedUses: 0},
		OwnedCharacters:       []string{"joe", "r2-d3", "zombie"},
		OwnedItems:            []domain.OwnedItem{{Code: "dynamite", OwnedUses: 3}, {Code: "smoke", OwnedUses: 4}},
		CreatedAt:             input.Now,
		UpdatedAt:             input.Now.Add(2 * time.Hour),
	}
	tx := begin(t, ctx, conn)
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(tx.Rollback)
	mustExec(t, ctx, tx, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,$2,'profile.create',$3,'{}'::jsonb,$4)", operation, "profile:calibration:"+operation, hash(0x5c), input.Now)
	mustExec(t, ctx, tx, `INSERT INTO profiles (id,nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, before.ID, before.Nickname.Display, before.Nickname.Key, before.SelectedCharacterCode, before.Experience, before.Level, before.Version, before.CreatedAt, before.UpdatedAt)
	for _, code := range before.OwnedCharacters {
		mustExec(t, ctx, tx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,$2,$3,$4)", before.ID, code, operation, before.CreatedAt)
	}
	for _, wallet := range []struct {
		currency string
		balance  int64
	}{{"gold", before.Wallets.Gold}, {"crystal", before.Wallets.Crystal}, {"premium", before.Wallets.Premium}} {
		mustExec(t, ctx, tx, "INSERT INTO wallets (profile_id,currency,balance) VALUES ($1,$2,$3)", before.ID, wallet.currency, wallet.balance)
	}
	mustExec(t, ctx, tx, "INSERT INTO profile_energy (profile_id,units,reserved_units,regen_anchor_at) VALUES ($1,$2,$3,$4)", before.ID, before.Energy.Units, before.Energy.ReservedUses, before.Energy.RegenAnchorAt)
	for _, item := range before.OwnedItems {
		mustExec(t, ctx, tx, "INSERT INTO profile_items (profile_id,item_code,owned_uses) VALUES ($1,$2,$3)", before.ID, item.Code, item.OwnedUses)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit consistency fixture: %v", err)
	}
	assertMaterializedSnapshot(t, ctx, conn, before.ID, before)
	return before
}

func setup(t *testing.T) (fixture, context.Context, *temporaryDatabase, catalog.Release) {
	t.Helper()
	f := loadFixture(t)
	timeout, err := time.ParseDuration(f.Timeout)
	if err != nil || timeout <= 0 {
		t.Fatalf("invalid fixture timeout: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	t.Cleanup(cancel)
	release := loadRelease(t, f)
	database := migratedDatabase(t, ctx)
	seedCatalog(t, ctx, database.conn, release)
	mustExec(t, ctx, database.conn, "INSERT INTO runtime_control (id,generation,instance_id,started_at,state) VALUES (1,$1,$2,$3,'serving')", runtimeGeneration, profileID(700), time.Now().UTC())
	return f, ctx, database, release
}

func loadFixture(t *testing.T) fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(serverRoot(t), "..", "tests", "fixtures", "D05", "profile-contract.json"))
	if err != nil {
		t.Fatalf("read D05 fixture: %v", err)
	}
	var f fixture
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatalf("decode D05 fixture: %v", err)
	}
	if f.Version != "d05-profile/v1" || f.CatalogReleaseID != "content-01" || f.Starter.Premium != 100 || f.Starter.Energy != 40 || f.AboveJavaScriptSafeInteger <= 9_007_199_254_740_991 || f.ReadConsistency.RequiredIsolation != "repeatable_read" || f.ReadConsistency.MissingProfileErr != "pgx.ErrNoRows" || f.CreateOrLoadConsistency.CallerIsolation != "read_committed" || f.CreateOrLoadConsistency.Result != "one_committed_state" {
		t.Fatal("invalid D05 fixture")
	}
	return f
}

func loadRelease(t *testing.T, f fixture) catalog.Release {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(serverRoot(t), "..", "content", "releases", "content-01.json"))
	if err != nil {
		t.Fatalf("read accepted F04 catalog: %v", err)
	}
	release, err := catalog.LoadRelease(data)
	if err != nil {
		t.Fatalf("load accepted F04 catalog: %v", err)
	}
	if release.ID() != f.CatalogReleaseID {
		t.Fatalf("catalog release=%q, want fixture %q", release.ID(), f.CatalogReleaseID)
	}
	starter := release.Manifest().Starter
	if starter.Experience != int(f.Starter.Experience) || starter.Level != int(f.Starter.Level) || starter.Gold != int(f.Starter.Gold) || starter.Crystals != int(f.Starter.Crystal) || starter.Premium != int(f.Starter.Premium) || starter.Energy != int(f.Starter.Energy) || starter.SelectedCharacter != f.Starter.SelectedCharacter || starter.AdditionalUses != int(f.Starter.AdditionalUses) || !sameStrings(starter.OwnedCharacterCodes, f.Starter.OwnedCharacters) {
		t.Fatalf("accepted F04 starter catalog differs from independent D05 fixture")
	}
	return release
}

func createInput(t *testing.T, _ fixture, release catalog.Release, id, rawNickname string) domain.CreateInput {
	t.Helper()
	normalized, err := nickname.Normalize(rawNickname)
	if err != nil {
		t.Fatalf("normalize D05 test nickname %q: %v", rawNickname, err)
	}
	return domain.CreateInput{ProfileID: id, Nickname: normalized, Starter: release.Manifest().Starter, Now: time.Date(2026, time.September, 11, 12, 0, 0, 0, time.UTC)}
}

func mustCreateOrLoad(t *testing.T, ctx context.Context, tx pgx.Tx, input domain.CreateInput, operation string) (domain.Snapshot, bool) {
	t.Helper()
	snapshot, created, err := createOrLoad(ctx, tx, input, operation)
	if err != nil {
		t.Fatalf("CreateOrLoad profile: %v", err)
	}
	return snapshot, created
}

func createOrLoad(ctx context.Context, tx pgx.Tx, input domain.CreateInput, operation string) (domain.Snapshot, bool, error) {
	// This direct path tests D05's caller-owned transaction boundary only. D03
	// composition is separately exercised through profileCreationEffect below.
	if _, err := tx.Exec(ctx, "INSERT INTO operations (id,operation_key,kind,request_hash,result,created_at) VALUES ($1,$2,'profile.create',$3,'{}'::jsonb,$4)", operation, "profile:create:"+operation, hash(0x05), input.Now); err != nil {
		return domain.Snapshot{}, false, fmt.Errorf("stage caller-owned D03 operation: %w", err)
	}
	return profilestore.New().CreateOrLoad(ctx, tx, input, operation)
}

type profileCreationEffect struct {
	input        domain.CreateInput
	snapshot     domain.Snapshot
	created      bool
	applications int
}

func (effect *profileCreationEffect) Apply(ctx context.Context, tx pgx.Tx, operationContext operation.EffectContext) (operation.EffectResult, error) {
	effect.applications++
	input := effect.input
	input.Now = operationContext.Now
	snapshot, created, err := profilestore.New().CreateOrLoad(ctx, tx, input, operationContext.OperationID)
	if err != nil {
		return operation.EffectResult{}, err
	}
	if !created {
		return operation.EffectResult{}, operation.ErrInvalidEffect
	}
	payload, err := json.Marshal(map[string]string{"profile_id": input.ProfileID})
	if err != nil {
		return operation.EffectResult{}, err
	}
	effect.snapshot, effect.created = snapshot, created
	return operation.EffectResult{
		Outcome: json.RawMessage(fmt.Sprintf(`{"profile_id":%q,"status":"created"}`, input.ProfileID)),
		VersionWrites: []operation.VersionWrite{{
			ProfileID: input.ProfileID,
			Version:   1,
			Created:   true,
		}},
		Outbox: []operation.OutboxDescriptor{{
			ProfileID:      input.ProfileID,
			ProfileVersion: 1,
			Type:           "profile.created",
			Payload:        payload,
		}},
	}, nil
}

func freshOperationInput(profileID, key string) operation.EffectInput {
	return operation.EffectInput{
		OperationKey:       key,
		RequestHash:        hash(0x5d),
		Kind:               "profile.create",
		ExpectedGeneration: runtimeGeneration,
		RequestProfileID:   &profileID,
	}
}

func openOperationPool(t *testing.T, ctx context.Context, dsn string, maxConns int32) *storagepool.Pool {
	t.Helper()
	pool, err := storagepool.Open(ctx, storagepool.Config{
		ConnectionString:      dsn,
		MaxConns:              maxConns,
		MaxConnIdleTime:       time.Minute,
		MaxConnLifetime:       2 * time.Minute,
		MaxConnLifetimeJitter: 0,
		AcquireTimeout:        time.Second,
		SQLTimeout:            time.Second,
	})
	if err != nil {
		t.Fatalf("open accepted D02 operation pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func assertSameReceipt(t *testing.T, left, right operation.EffectReceipt) {
	t.Helper()
	left.Replay, right.Replay = false, false
	leftBytes, leftErr := json.Marshal(left)
	rightBytes, rightErr := json.Marshal(right)
	if leftErr != nil || rightErr != nil || !bytes.Equal(leftBytes, rightBytes) {
		t.Fatalf("D03 receipts differ: left=%s right=%s errors=(%v,%v)", leftBytes, rightBytes, leftErr, rightErr)
	}
}

func assertD03CreationReceipt(t *testing.T, ctx context.Context, conn *pgx.Conn, input operation.EffectInput, receipt operation.EffectReceipt, create domain.CreateInput) {
	t.Helper()
	if receipt.Format != operation.EffectReceiptFormat || receipt.Replay || len(receipt.Profiles) != 1 || receipt.Profiles[0].ProfileID != create.ProfileID || receipt.Profiles[0].Version != 1 || len(receipt.Profiles[0].Outboxes) != 1 || receipt.Profiles[0].Outboxes[0].Type != "profile.created" {
		t.Fatalf("incomplete D03 profile creation receipt: %+v", receipt)
	}
	var requester, operationID string
	var stored json.RawMessage
	if err := conn.QueryRow(ctx, "SELECT request_profile_id,id,result FROM operations WHERE operation_key=$1", input.OperationKey).Scan(&requester, &operationID, &stored); err != nil {
		t.Fatalf("read D03 creation operation: %v", err)
	}
	if requester != create.ProfileID || operationID != receipt.OperationID {
		t.Fatalf("D03 operation requester/id=%q/%q, want %q/%q", requester, operationID, create.ProfileID, receipt.OperationID)
	}
	var durable operation.EffectReceipt
	if err := json.Unmarshal(stored, &durable); err != nil {
		t.Fatalf("decode D03 durable receipt: %v", err)
	}
	assertSameReceipt(t, durable, receipt)
	var outboxes int
	if err := conn.QueryRow(ctx, "SELECT count(*) FROM outbox_events WHERE operation_id=$1 AND profile_id=$2 AND profile_version=1 AND type='profile.created'", receipt.OperationID, create.ProfileID).Scan(&outboxes); err != nil || outboxes != 1 {
		t.Fatalf("D03 profile-created outbox count=%d error=%v, want 1/nil", outboxes, err)
	}
}

func assertStarterSnapshot(t *testing.T, got domain.Snapshot, f fixture, input domain.CreateInput) {
	t.Helper()
	if got.ID != input.ProfileID || got.Nickname != input.Nickname || got.SelectedCharacterCode != f.Starter.SelectedCharacter || got.Experience != f.Starter.Experience || got.Level != f.Starter.Level || got.Version != 1 || got.Wallets != (domain.Wallets{Gold: f.Starter.Gold, Crystal: f.Starter.Crystal, Premium: f.Starter.Premium}) || got.Energy.Units != f.Starter.Energy || got.Energy.ReservedUses != 0 || got.Energy.RegenAnchorAt != nil || !sameStrings(got.OwnedCharacters, f.Starter.OwnedCharacters) || len(got.OwnedItems) != 0 || !got.CreatedAt.Equal(input.Now) || !got.UpdatedAt.Equal(input.Now) {
		t.Fatalf("starter snapshot differs from D05 contract: %+v", got)
	}
}

func mutateProfile(t *testing.T, ctx context.Context, conn *pgx.Conn, input domain.CreateInput, created domain.Snapshot, acquisitionOperation string, f fixture) domain.Snapshot {
	t.Helper()
	updatedAt := input.Now.Add(2 * time.Hour)
	version := f.AboveJavaScriptSafeInteger + 17
	if _, err := conn.Exec(ctx, "INSERT INTO profile_characters (profile_id,character_code,acquired_operation_id,acquired_at) VALUES ($1,'zombie',$2,$3)", input.ProfileID, acquisitionOperation, updatedAt); err != nil {
		t.Fatalf("add acquired zombie: %v", err)
	}
	mustExec(t, ctx, conn, "UPDATE profiles SET selected_character_code='zombie',experience=275,level=3,version=$1,updated_at=$2 WHERE id=$3", version, updatedAt, input.ProfileID)
	mustExec(t, ctx, conn, "UPDATE wallets SET balance=88 WHERE profile_id=$1 AND currency='gold'", input.ProfileID)
	mustExec(t, ctx, conn, "UPDATE wallets SET balance=89 WHERE profile_id=$1 AND currency='crystal'", input.ProfileID)
	mustExec(t, ctx, conn, "UPDATE wallets SET balance=63 WHERE profile_id=$1 AND currency='premium'", input.ProfileID)
	mustExec(t, ctx, conn, "UPDATE profile_energy SET units=$1,reserved_units=0,regen_anchor_at=NULL WHERE profile_id=$2", f.AboveJavaScriptSafeInteger-7, input.ProfileID)
	mustExec(t, ctx, conn, "INSERT INTO profile_items (profile_id,item_code,owned_uses) VALUES ($1,'dynamite',3),($1,'smoke',4)", input.ProfileID)
	return domain.Snapshot{
		ID:                    input.ProfileID,
		Nickname:              input.Nickname,
		SelectedCharacterCode: "zombie",
		Experience:            275,
		Level:                 3,
		Version:               version,
		Wallets:               domain.Wallets{Gold: 88, Crystal: 89, Premium: 63},
		Energy:                domain.Energy{Units: f.AboveJavaScriptSafeInteger - 7, ReservedUses: 0},
		OwnedCharacters:       []string{"joe", "r2-d3", "zombie"},
		OwnedItems:            []domain.OwnedItem{{Code: "dynamite", OwnedUses: 3}, {Code: "smoke", OwnedUses: 4}},
		CreatedAt:             created.CreatedAt,
		UpdatedAt:             updatedAt,
	}
}

func mutateProfileAfterSnapshot(t *testing.T, ctx context.Context, conn *pgx.Conn, profileID string, before domain.Snapshot, f fixture) {
	t.Helper()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin concurrent writer: %v", err)
	}
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(tx.Rollback)
	updatedAt := before.UpdatedAt.Add(time.Hour)
	if _, err := tx.Exec(ctx, "UPDATE profiles SET experience=experience+1,version=$1,updated_at=$2 WHERE id=$3", before.Version+1, updatedAt, profileID); err != nil {
		t.Fatalf("write concurrent profile version: %v", err)
	}
	if _, err := tx.Exec(ctx, "UPDATE wallets SET balance=$1 WHERE profile_id=$2 AND currency='premium'", before.Wallets.Premium+1, profileID); err != nil {
		t.Fatalf("write concurrent premium: %v", err)
	}
	if _, err := tx.Exec(ctx, "UPDATE profile_energy SET units=$1,reserved_units=0,regen_anchor_at=NULL WHERE profile_id=$2", f.AboveJavaScriptSafeInteger-6, profileID); err != nil {
		t.Fatalf("write concurrent energy: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit concurrent profile update: %v", err)
	}
}

func assertSnapshot(t *testing.T, got, want domain.Snapshot) {
	t.Helper()
	if !sameSnapshot(got, want) {
		t.Fatalf("profile snapshot differs\n got: %+v\nwant: %+v", got, want)
	}
}

func sameSnapshot(got, want domain.Snapshot) bool {
	return got.ID == want.ID && got.Nickname == want.Nickname && got.SelectedCharacterCode == want.SelectedCharacterCode && got.Experience == want.Experience && got.Level == want.Level && got.Version == want.Version && got.Wallets == want.Wallets && got.Energy.Units == want.Energy.Units && got.Energy.ReservedUses == want.Energy.ReservedUses && sameTime(got.Energy.RegenAnchorAt, want.Energy.RegenAnchorAt) && sameStrings(got.OwnedCharacters, want.OwnedCharacters) && sameItems(got.OwnedItems, want.OwnedItems) && got.CreatedAt.Equal(want.CreatedAt) && got.UpdatedAt.Equal(want.UpdatedAt)
}

func isWholeCommittedSnapshot(got, before, after domain.Snapshot) bool {
	return sameSnapshot(got, before) || sameSnapshot(got, after)
}

func assertMaterializedSnapshot(t *testing.T, ctx context.Context, conn *pgx.Conn, profileID string, want domain.Snapshot) {
	t.Helper()
	var got domain.Snapshot
	got.ID = profileID
	if err := conn.QueryRow(ctx, `SELECT nickname_display,nickname_key,selected_character_code,experience,level,version,created_at,updated_at
		FROM profiles WHERE id=$1`, profileID).Scan(&got.Nickname.Display, &got.Nickname.Key, &got.SelectedCharacterCode, &got.Experience, &got.Level, &got.Version, &got.CreatedAt, &got.UpdatedAt); err != nil {
		t.Fatalf("read durable profile root: %v", err)
	}
	if err := conn.QueryRow(ctx, `SELECT max(balance) FILTER (WHERE currency='gold'),max(balance) FILTER (WHERE currency='crystal'),max(balance) FILTER (WHERE currency='premium')
		FROM wallets WHERE profile_id=$1`, profileID).Scan(&got.Wallets.Gold, &got.Wallets.Crystal, &got.Wallets.Premium); err != nil {
		t.Fatalf("read durable wallets: %v", err)
	}
	if err := conn.QueryRow(ctx, "SELECT units,reserved_units,regen_anchor_at FROM profile_energy WHERE profile_id=$1", profileID).Scan(&got.Energy.Units, &got.Energy.ReservedUses, &got.Energy.RegenAnchorAt); err != nil {
		t.Fatalf("read durable energy: %v", err)
	}
	characterRows, err := conn.Query(ctx, "SELECT character_code FROM profile_characters WHERE profile_id=$1 ORDER BY character_code", profileID)
	if err != nil {
		t.Fatalf("read durable ownership: %v", err)
	}
	defer characterRows.Close()
	for characterRows.Next() {
		var code string
		if err := characterRows.Scan(&code); err != nil {
			t.Fatalf("scan durable ownership: %v", err)
		}
		got.OwnedCharacters = append(got.OwnedCharacters, code)
	}
	if err := characterRows.Err(); err != nil {
		t.Fatalf("iterate durable ownership: %v", err)
	}
	itemRows, err := conn.Query(ctx, "SELECT item_code,owned_uses FROM profile_items WHERE profile_id=$1 ORDER BY item_code", profileID)
	if err != nil {
		t.Fatalf("read durable items: %v", err)
	}
	defer itemRows.Close()
	for itemRows.Next() {
		var item domain.OwnedItem
		if err := itemRows.Scan(&item.Code, &item.OwnedUses); err != nil {
			t.Fatalf("scan durable item: %v", err)
		}
		got.OwnedItems = append(got.OwnedItems, item)
	}
	if err := itemRows.Err(); err != nil {
		t.Fatalf("iterate durable items: %v", err)
	}
	assertSnapshot(t, got, want)
}

func assertProfileVersion(t *testing.T, ctx context.Context, conn *pgx.Conn, profileID string, want int64) {
	t.Helper()
	var got int64
	if err := conn.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", profileID).Scan(&got); err != nil || got != want {
		t.Fatalf("durable profile version=%d error=%v, want %d/nil", got, err, want)
	}
}

func assertCharactersAcquiredBy(t *testing.T, ctx context.Context, conn *pgx.Conn, profileID, operationID string, want []string) {
	t.Helper()
	rows, err := conn.Query(ctx, "SELECT character_code,acquired_operation_id FROM profile_characters WHERE profile_id=$1 ORDER BY character_code", profileID)
	if err != nil {
		t.Fatalf("read durable character acquisitions: %v", err)
	}
	defer rows.Close()
	got := make([]string, 0, len(want))
	for rows.Next() {
		var code, acquiredBy string
		if err := rows.Scan(&code, &acquiredBy); err != nil {
			t.Fatalf("scan durable character acquisition: %v", err)
		}
		if acquiredBy != operationID {
			t.Fatalf("character %q acquired_operation_id=%q, want preserved %q", code, acquiredBy, operationID)
		}
		got = append(got, code)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate durable character acquisitions: %v", err)
	}
	if !sameStrings(got, want) {
		t.Fatalf("durable acquired characters=%v, want %v", got, want)
	}
}

func assertStarterRows(t *testing.T, ctx context.Context, conn *pgx.Conn, input domain.CreateInput, operation string, f fixture) {
	t.Helper()
	var display, key, selected string
	var experience, version, gold, crystal, premium, energy int64
	var level int16
	var regenAnchor *time.Time
	if err := conn.QueryRow(ctx, `SELECT p.nickname_display,p.nickname_key,p.selected_character_code,p.experience,p.level,p.version,
		w_gold.balance,w_crystal.balance,w_premium.balance,e.units,e.regen_anchor_at
		FROM profiles p
		JOIN wallets w_gold ON w_gold.profile_id=p.id AND w_gold.currency='gold'
		JOIN wallets w_crystal ON w_crystal.profile_id=p.id AND w_crystal.currency='crystal'
		JOIN wallets w_premium ON w_premium.profile_id=p.id AND w_premium.currency='premium'
		JOIN profile_energy e ON e.profile_id=p.id
		WHERE p.id=$1`, input.ProfileID).Scan(&display, &key, &selected, &experience, &level, &version, &gold, &crystal, &premium, &energy, &regenAnchor); err != nil {
		t.Fatalf("read full durable starter state: %v", err)
	}
	if display != input.Nickname.Display || key != input.Nickname.Key || selected != f.Starter.SelectedCharacter || experience != f.Starter.Experience || level != f.Starter.Level || version != 1 || gold != f.Starter.Gold || crystal != f.Starter.Crystal || premium != f.Starter.Premium || energy != f.Starter.Energy || regenAnchor != nil {
		t.Fatalf("durable starter state differs from D05 contract: display=%q key=%q selected=%q exp=%d level=%d version=%d gold=%d crystal=%d premium=%d energy=%d regen=%v", display, key, selected, experience, level, version, gold, crystal, premium, energy, regenAnchor)
	}
	rows, err := conn.Query(ctx, "SELECT character_code,acquired_operation_id FROM profile_characters WHERE profile_id=$1 ORDER BY character_code", input.ProfileID)
	if err != nil {
		t.Fatalf("read starter character ownership: %v", err)
	}
	defer rows.Close()
	owned := make([]string, 0, 2)
	for rows.Next() {
		var code, acquiredOperation string
		if err := rows.Scan(&code, &acquiredOperation); err != nil {
			t.Fatalf("scan starter character ownership: %v", err)
		}
		if acquiredOperation != operation {
			t.Fatalf("starter character %q acquired_operation_id=%q, want caller D03 operation %q", code, acquiredOperation, operation)
		}
		owned = append(owned, code)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate starter character ownership: %v", err)
	}
	if !sameStrings(owned, f.Starter.OwnedCharacters) {
		t.Fatalf("durable starter ownership=%v, want %v", owned, f.Starter.OwnedCharacters)
	}
	assertCount(t, ctx, conn, "profile_items", "SELECT count(*) FROM profile_items", 0)
	assertProfileCardinality(t, ctx, conn, 1, 2, 3, 1)
}

func assertProfileCardinality(t *testing.T, ctx context.Context, conn *pgx.Conn, profiles, characters, wallets, energy int) {
	t.Helper()
	for _, check := range []struct {
		name  string
		query string
		want  int
	}{
		{"profiles", "SELECT count(*) FROM profiles", profiles},
		{"starter characters", "SELECT count(*) FROM profile_characters", characters},
		{"wallets", "SELECT count(*) FROM wallets", wallets},
		{"energy rows", "SELECT count(*) FROM profile_energy", energy},
	} {
		var got int
		if err := conn.QueryRow(ctx, check.query).Scan(&got); err != nil {
			t.Fatalf("count %s: %v", check.name, err)
		}
		if got != check.want {
			t.Fatalf("%s=%d, want %d", check.name, got, check.want)
		}
	}
}

func assertCount(t *testing.T, ctx context.Context, conn *pgx.Conn, name, query string, want int) {
	t.Helper()
	var got int
	if err := conn.QueryRow(ctx, query).Scan(&got); err != nil {
		t.Fatalf("count %s: %v", name, err)
	}
	if got != want {
		t.Fatalf("%s=%d, want %d", name, got, want)
	}
}

func assertProfileInvisibleOutsideTransaction(t *testing.T, ctx context.Context, dsn, id string) {
	t.Helper()
	observer, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("open transaction observer: %v", err)
	}
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(observer.Close)
	var count int
	if err := observer.QueryRow(ctx, "SELECT count(*) FROM profiles WHERE id=$1", id).Scan(&count); err != nil {
		t.Fatalf("observe uncommitted profile: %v", err)
	}
	if count != 0 {
		t.Fatalf("profile became visible before caller COMMIT: count=%d", count)
	}
}

func begin(t *testing.T, ctx context.Context, conn *pgx.Conn) pgx.Tx {
	t.Helper()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatalf("begin profile transaction: %v", err)
	}
	return tx
}

func migratedDatabase(t *testing.T, ctx context.Context) *temporaryDatabase {
	t.Helper()
	database := newTemporaryDatabase(t, ctx)
	applyMigrations(t, ctx, database.url)
	return database
}

func newTemporaryDatabase(t *testing.T, ctx context.Context) *temporaryDatabase {
	t.Helper()
	baseURL := os.Getenv(databaseURLEnv)
	if baseURL == "" {
		t.Fatalf("%s is required for D05 PostgreSQL integration tests", databaseURLEnv)
	}
	admin, err := pgx.Connect(ctx, baseURL)
	if err != nil {
		t.Fatalf("connect to %s: %v", databaseURLEnv, err)
	}
	name := databasePrefix + randomSuffix(t)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = admin.Close(ctx)
		t.Fatalf("create isolated D05 database: %v", err)
	}
	dsn := databaseURLWithName(t, baseURL, name)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		_, _ = admin.Exec(ctx, "DROP DATABASE "+pgx.Identifier{name}.Sanitize())
		_ = admin.Close(ctx)
		t.Fatalf("connect to isolated D05 database: %v", err)
	}
	database := &temporaryDatabase{admin: admin, conn: conn, name: name, url: dsn}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), cleanupDuration(t))
		defer cancel()
		if err := database.conn.Close(cleanup); err != nil {
			t.Errorf("close isolated D05 database connection: %v", err)
		}
		if _, err := database.admin.Exec(cleanup, "DROP DATABASE "+pgx.Identifier{database.name}.Sanitize()); err != nil {
			t.Errorf("drop isolated D05 database: %v", err)
		}
		if err := database.admin.Close(cleanup); err != nil {
			t.Errorf("close D05 database administrator connection: %v", err)
		}
	})
	return database
}

func applyMigrations(t *testing.T, ctx context.Context, dsn string) {
	t.Helper()
	goose := os.Getenv("GOOSE_BIN")
	if goose == "" {
		goose = "goose"
	}
	command := exec.CommandContext(ctx, goose, "-dir", filepath.Join(serverRoot(t), "db", "migrations"), "postgres", "up")
	command.Env = gooseEnvironment(dsn)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("apply D05 migrations: %v\n%s", err, redactDSN(string(output), dsn))
	}
}

func seedCatalog(t *testing.T, ctx context.Context, conn *pgx.Conn, release catalog.Release) {
	t.Helper()
	manifest := release.Manifest()
	for _, character := range manifest.Characters {
		mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code,kind) VALUES ($1,'character')", character.Code)
	}
	for _, item := range manifest.Items {
		mustExec(t, ctx, conn, "INSERT INTO catalog_entities (code,kind) VALUES ($1,'item')", item.Code)
	}
}

func mustExec(t *testing.T, ctx context.Context, db interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(ctx, query, args...); err != nil {
		t.Fatalf("SQL: %v", err)
	}
}

func cleanupDuration(t *testing.T) time.Duration {
	t.Helper()
	f := loadFixture(t)
	duration, err := time.ParseDuration(f.CleanupTimeout)
	if err != nil || duration <= 0 {
		t.Fatalf("invalid fixture cleanup timeout: %v", err)
	}
	return duration
}

func databaseURLWithName(t *testing.T, base, name string) string {
	t.Helper()
	parsed, err := url.Parse(base)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		t.Fatalf("%s must be a PostgreSQL URL", databaseURLEnv)
	}
	parsed.Path = "/" + name
	parsed.RawPath = ""
	return parsed.String()
}

func gooseEnvironment(dsn string) []string {
	environment := make([]string, 0, len(os.Environ())+1)
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "GOOSE_DBSTRING=") {
			environment = append(environment, item)
		}
	}
	return append(environment, "GOOSE_DBSTRING="+dsn)
}

func redactDSN(value, dsn string) string {
	return strings.ReplaceAll(value, dsn, "[TEST_DATABASE_URL]")
}

func randomSuffix(t *testing.T) string {
	t.Helper()
	bytes := make([]byte, 8)
	if _, err := rand.Read(bytes); err != nil {
		t.Fatalf("generate isolated database suffix: %v", err)
	}
	return hex.EncodeToString(bytes)
}

func serverRoot(t *testing.T) string {
	t.Helper()
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatalf("get test working directory: %v", err)
	}
	return filepath.Clean(filepath.Join(workingDirectory, "../../.."))
}

func profileID(n int) string { return fmt.Sprintf("00000000-0000-0000-0000-%012x", 500+n) }

func operationID(n int) string { return fmt.Sprintf("10000000-0000-0000-0000-%012x", 500+n) }

func hash(value byte) []byte { return bytes.Repeat([]byte{value}, 32) }

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func ownedUses(items []domain.OwnedItem, code string) (int64, bool) {
	for _, item := range items {
		if item.Code == code {
			return item.OwnedUses, true
		}
	}
	return 0, false
}

func sameStrings(left, right []string) bool {
	left = append([]string(nil), left...)
	right = append([]string(nil), right...)
	sort.Strings(left)
	sort.Strings(right)
	return strings.Join(left, "\x00") == strings.Join(right, "\x00")
}

func sameItems(left, right []domain.OwnedItem) bool {
	left = append([]domain.OwnedItem(nil), left...)
	right = append([]domain.OwnedItem(nil), right...)
	sort.Slice(left, func(i, j int) bool { return left[i].Code < left[j].Code })
	sort.Slice(right, func(i, j int) bool { return right[i].Code < right[j].Code })
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func sameTime(left, right *time.Time) bool {
	if left == nil || right == nil {
		return left == right
	}
	return left.Equal(*right)
}
