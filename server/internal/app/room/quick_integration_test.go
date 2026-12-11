//go:build integration

package room

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/matchmaking"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/botassignments"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/quicksearch"
	"github.com/Stasyamba/BombersOpensource/server/internal/transport"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestBotAssignedPurchaseUsesOrdinaryHTTPAndOperationIdempotency(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	bots, err := runtime.sessions.ProvisionBots(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	botID := bots[0].ID
	// This is a test fixture balance; the action under test uses the public
	// purchase API with the ordinary bot cookie and no storage shortcut.
	if _, err := db.conn.Exec(ctx, `UPDATE wallets SET balance=10 WHERE profile_id=$1 AND currency='gold'`, botID); err != nil {
		t.Fatal(err)
	}
	assignmentID := uuid.NewString()
	profile, err := runtime.readProfile(ctx, botID)
	if err != nil {
		t.Fatal(err)
	}
	directive := runtime.botPostMatchPurchase(profile, assignmentID)
	if directive == nil || directive.Kind != "item" || directive.Code != "small-medkit" || directive.ExpectedPriceGold != 10 {
		t.Fatalf("wrong game-owned purchase directive: %+v", directive)
	}
	bot, err := runtime.sessions.LoginBot(ctx, botID)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(directive)
	if err != nil {
		t.Fatal(err)
	}
	for replay := 0; replay < 2; replay++ {
		req := httptest.NewRequest(http.MethodPost, "/api/purchase", bytes.NewReader(encoded))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "bombers_playable", Value: base64.RawURLEncoding.EncodeToString(bot.Token)})
		response := httptest.NewRecorder()
		runtime.Handler().ServeHTTP(response, req)
		if response.Code != http.StatusOK {
			t.Fatalf("ordinary bot purchase replay %d: status=%d body=%s", replay, response.Code, response.Body.String())
		}
	}
	var gold, uses int
	if err := db.conn.QueryRow(ctx, `SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'`, botID).Scan(&gold); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, `SELECT owned_uses FROM profile_items WHERE profile_id=$1 AND item_code='small-medkit'`, botID).Scan(&uses); err != nil {
		t.Fatal(err)
	}
	var entries, delta int
	if err := db.conn.QueryRow(ctx, `SELECT count(*),COALESCE(sum(delta),0) FROM wallet_entries WHERE profile_id=$1 AND reason='catalog_item_purchase'`, botID).Scan(&entries, &delta); err != nil {
		t.Fatal(err)
	}
	if gold != 0 || uses != 1 || entries != 1 || delta != -10 {
		t.Fatalf("ordinary purchase was not idempotent: gold=%d uses=%d entries=%d delta=%d", gold, uses, entries, delta)
	}
}

func TestQuickOriginAndFourHumanStartAreDurable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	bots, err := runtime.sessions.ProvisionBots(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 8)}
	runtime.mu.Lock()
	runtime.botProfiles, runtime.bots = bots, dispatch
	runtime.quickPolicy.FirstBotDelay = time.Hour
	for _, bot := range bots {
		runtime.botHeld[bot.ID] = "other quick room"
	}
	runtime.mu.Unlock()
	var humans []session.LoginResult
	for i := 0; i < 4; i++ {
		login, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: fmt.Sprintf("Origin Human %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		humans = append(humans, login)
		if err := runtime.StartQuick(ctx, login.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			room, present := runtime.rooms.Current(login.Profile.ID)
			if !present {
				t.Fatal("first human could not open a quick room with an occupied bot pool")
			}
			runtime.mu.Lock()
			quick := runtime.quickRooms[room.ID]
			openedAt := quick.openedAt
			quick.openedAt = openedAt.Add(-time.Hour)
			quick.nextBotAt = runtime.clock.Now()
			runtime.mu.Unlock()
			runtime.advanceQuick()
			if got := runtime.QuickBotShortfalls(); got != 1 {
				t.Fatalf("shortfall count = %d, want 1", got)
			}
			state, err := runtime.LobbyState(ctx, login.Token)
			if err != nil || state.QuickSearch == nil || state.QuickSearch.Status != "searching" {
				t.Fatalf("solo search past old deadline = %+v, %v", state.QuickSearch, err)
			}
			runtime.mu.Lock()
			quick.openedAt = openedAt
			runtime.mu.Unlock()
		}
	}
	room, ok := runtime.rooms.Current(humans[0].Profile.ID)
	if !ok || room.Kind != "quick" || len(room.Members) != 4 {
		t.Fatalf("quick room without four humans: %+v", room)
	}
	select {
	case assignment := <-dispatch.assignments:
		t.Fatalf("assigned bot despite occupied pool: %+v", assignment)
	default:
	}
	var matchID, kind string
	if err := db.conn.QueryRow(ctx, `SELECT id,room_kind FROM matches WHERE room_id=$1`, room.ID).Scan(&matchID, &kind); err != nil || kind != "quick" {
		t.Fatalf("quick match origin: id=%q kind=%q err=%v", matchID, kind, err)
	}
	var linked int
	if err := db.conn.QueryRow(ctx, `SELECT COUNT(*) FROM quick_search_attempts WHERE room_id=$1 AND match_id=$2`, room.ID, matchID).Scan(&linked); err != nil || linked != 4 {
		t.Fatalf("four human links: count=%d err=%v", linked, err)
	}
	readyBy := time.Now().Add(8 * time.Second)
	for time.Now().Before(readyBy) {
		var state string
		if err := db.conn.QueryRow(ctx, `SELECT state FROM matches WHERE id=$1`, matchID).Scan(&state); err != nil {
			t.Fatal(err)
		}
		if state == "running" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	var startedAt time.Time
	if err := db.conn.QueryRow(ctx, `SELECT started_at FROM matches WHERE id=$1 AND state='running'`, matchID).Scan(&startedAt); err != nil {
		t.Fatal(err)
	}
	var startedLinks int
	if err := db.conn.QueryRow(ctx, `SELECT COUNT(*) FROM quick_search_attempts WHERE match_id=$1 AND playing_at=$2`, matchID, startedAt).Scan(&startedLinks); err != nil || startedLinks != 4 {
		t.Fatalf("four human actual-start timestamps: count=%d err=%v", startedLinks, err)
	}
	friendLogin, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Origin Friend"})
	if err != nil {
		t.Fatal(err)
	}
	friend, err := runtime.CreateRoom(ctx, friendLogin.Token, application.CreateRoomCommand{LocationCode: "fields", Capacity: 4})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.ReadyProfile(ctx, friendLogin.Token); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, `SELECT room_kind FROM matches WHERE room_id=$1`, friend.ID).Scan(&kind); err != nil || kind != "friend" {
		t.Fatalf("friend match origin: kind=%q err=%v", kind, err)
	}
}

func TestQuickFallbackStartsTwoHumansWhenBotServiceIsDisabled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	runtime.Coordinator.mu.Lock()
	runtime.Coordinator.quickPolicy = matchmaking.Config{FirstBotDelay: 100 * time.Millisecond, NextBotInterval: time.Second, FallbackWait: 300 * time.Millisecond, MaximumLevelGap: 3}
	runtime.Coordinator.mu.Unlock()
	for _, name := range []string{"Fallback Human One", "Fallback Human Two"} {
		login, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: name})
		if err != nil {
			t.Fatal(err)
		}
		if err := runtime.StartQuick(ctx, login.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(9 * time.Second)
	for time.Now().Before(deadline) {
		var count int
		if err := db.conn.QueryRow(ctx, `SELECT COUNT(*) FROM matches m WHERE m.room_kind='quick' AND m.state='running' AND (SELECT COUNT(*) FROM match_participants mp WHERE mp.match_id=m.id)=2`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("two eligible humans did not start after fallback wait with bot service disabled")
}

func TestQuickPreviewCancelRepreparesSurvivorWithoutManualReady(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	runtime.Coordinator.mu.Lock()
	runtime.Coordinator.quickPolicy = matchmaking.Config{FirstBotDelay: 100 * time.Millisecond, NextBotInterval: time.Second, FallbackWait: 300 * time.Millisecond, MaximumLevelGap: 3}
	runtime.Coordinator.mu.Unlock()
	var players []session.LoginResult
	var ids []string
	for _, name := range []string{"Preview Human One", "Preview Human Two"} {
		login, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: name})
		if err != nil {
			t.Fatal(err)
		}
		id := uuid.NewString()
		if err := runtime.StartQuick(ctx, login.Token, application.QuickCommand{LocationCode: "fields", SearchID: id}); err != nil {
			t.Fatal(err)
		}
		players = append(players, login)
		ids = append(ids, id)
	}
	previewBy := time.Now().Add(6 * time.Second)
	for time.Now().Before(previewBy) {
		state, err := runtime.LobbyState(ctx, players[0].Token)
		if err != nil {
			t.Fatal(err)
		}
		if state.Phase == "countdown" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	state, err := runtime.LobbyState(ctx, players[0].Token)
	if err != nil || state.Phase != "countdown" {
		t.Fatalf("preview did not begin: phase=%q err=%v", state.Phase, err)
	}
	if err := runtime.CancelQuick(ctx, players[0].Token, ids[0]); err != nil {
		t.Fatal(err)
	}
	readyBy := time.Now().Add(3 * time.Second)
	for time.Now().Before(readyBy) {
		state, err := runtime.LobbyState(ctx, players[1].Token)
		if err != nil {
			t.Fatal(err)
		}
		if state.ProfileReady {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	state, err = runtime.LobbyState(ctx, players[1].Token)
	if err != nil || !state.ProfileReady || state.QuickSearch == nil {
		t.Fatalf("survivor did not auto-reprepare: state=%+v err=%v", state, err)
	}
	var reserved int
	if err := db.conn.QueryRow(ctx, `SELECT reserved_units FROM profile_energy WHERE profile_id=$1`, players[1].Profile.ID).Scan(&reserved); err != nil || reserved != 3 {
		t.Fatalf("survivor reservation=%d err=%v", reserved, err)
	}
	if err := runtime.CancelQuick(ctx, players[1].Token, ids[1]); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, `SELECT reserved_units FROM profile_energy WHERE profile_id=$1`, players[1].Profile.ID).Scan(&reserved); err != nil || reserved != 0 {
		t.Fatalf("final refund=%d err=%v", reserved, err)
	}
}

func TestDepartedBotReassignedWithNewTicketAndOldCookieFenced(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	bots, err := runtime.sessions.ProvisionBots(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 8)}
	runtime.mu.Lock()
	runtime.botProfiles = bots
	runtime.bots = dispatch
	runtime.quickPolicy.FirstBotDelay = 100 * time.Millisecond
	runtime.quickPolicy.NextBotInterval = time.Second
	runtime.quickPolicy.FallbackWait = 10 * time.Second
	runtime.mu.Unlock()
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Bot Replacement"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
		t.Fatal(err)
	}
	var first botcontrol.Assignment
	select {
	case first = <-dispatch.assignments:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	oldToken, err := runtime.AdmitBot(ctx, first.ID, first.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.LeaveRoom(ctx, oldToken, true); err != nil {
		t.Fatal(err)
	}
	runtime.advanceQuick()
	var replacement botcontrol.Assignment
	select {
	case replacement = <-dispatch.assignments:
	case <-ctx.Done():
		t.Fatal("replacement assignment missing")
	}
	if replacement.ID == first.ID || replacement.ProfileID != first.ProfileID {
		t.Fatalf("replacement identity: first=%+v replacement=%+v", first, replacement)
	}
	if _, err := runtime.sessions.ResumeActivity(ctx, oldToken); !errors.Is(err, session.ErrExpired) {
		t.Fatalf("old bot cookie still active: %v", err)
	}
	newToken, err := runtime.AdmitBot(ctx, replacement.ID, replacement.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	if string(newToken) == string(oldToken) {
		t.Fatal("replacement reused stale bot cookie")
	}
	if err := runtime.LeaveRoom(ctx, oldToken, true); err == nil {
		t.Fatal("old delayed leave affected replacement")
	}
	room, ok := runtime.rooms.Current(bots[0].ID)
	if !ok || room.ID != replacement.RoomID {
		t.Fatalf("replacement lost room after old leave: %+v", room)
	}
}

func TestBotReadyLostCommitResolvesBeforeAdmission(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	bots, err := runtime.sessions.ProvisionBots(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 4)}
	runtime.mu.Lock()
	runtime.botProfiles = bots
	runtime.bots = dispatch
	runtime.quickPolicy.FirstBotDelay = 100 * time.Millisecond
	runtime.mu.Unlock()
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Unknown Bot Ready"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
		t.Fatal(err)
	}
	var job botcontrol.Assignment
	select {
	case job = <-dispatch.assignments:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var commits atomic.Int32
	ops := operation.NewForIntegrationTests(runtime.pool, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error {
		if commits.Add(1) == 1 {
			return operation.ErrCommitResponseLost
		}
		return nil
	}})
	runtime.mu.Lock()
	runtime.preparation = preparation.New(ops, energy.New(ops))
	runtime.mu.Unlock()
	token, err := runtime.AdmitBot(ctx, job.ID, job.Ticket)
	if err != nil || len(token) == 0 {
		t.Fatalf("bot Ready receipt was not resolved: token=%d err=%v", len(token), err)
	}
	var reserved int
	if err := db.conn.QueryRow(ctx, `SELECT reserved_units FROM profile_energy WHERE profile_id=$1`, bots[0].ID).Scan(&reserved); err != nil || reserved != 3 {
		t.Fatalf("bot reservation=%d err=%v", reserved, err)
	}
	room, ok := runtime.rooms.Current(bots[0].ID)
	if !ok || room.ID != job.RoomID {
		t.Fatalf("bot admission abandoned membership: %+v", room)
	}
}

type failOnceQuickLink struct {
	QuickAttemptStore
	failed bool
}

type failAlwaysQuickLink struct{ QuickAttemptStore }

func (s failAlwaysQuickLink) Link(context.Context, string, string, string, string, time.Time) error {
	return errors.New("persistent link failure")
}

func (s *failOnceQuickLink) Link(ctx context.Context, profileID, searchID, roomID, matchID string, at time.Time) error {
	if !s.failed {
		s.failed = true
		return errors.New("injected link failure")
	}
	return s.QuickAttemptStore.Link(ctx, profileID, searchID, roomID, matchID, at)
}

func TestFailedQuickLinkRetainsReservationUntilRetryOrRefund(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	store := &failOnceQuickLink{QuickAttemptStore: quicksearch.New(runtime.pool)}
	runtime.mu.Lock()
	runtime.quickAttempts = store
	runtime.mu.Unlock()
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Failed Link Human"})
	if err != nil {
		t.Fatal(err)
	}
	searchID := uuid.NewString()
	if err := runtime.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: searchID}); !errors.Is(err, application.ErrBusy) {
		t.Fatalf("Link failure should retain accepted search: %v", err)
	}
	room, ok := runtime.rooms.Current(human.Profile.ID)
	if !ok {
		t.Fatal("member removed before reservation could be refunded")
	}
	var reserved int
	if err := db.conn.QueryRow(ctx, `SELECT reserved_units FROM profile_energy WHERE profile_id=$1`, human.Profile.ID).Scan(&reserved); err != nil || reserved != 3 {
		t.Fatalf("reservation=%d err=%v", reserved, err)
	}
	runtime.advanceQuick()
	runtime.mu.Lock()
	q := runtime.quickByProfile[human.Profile.ID]
	pending := q != nil && q.linkPending
	runtime.mu.Unlock()
	if q == nil || pending {
		t.Fatalf("durable link not retried: present=%v pending=%v", q != nil, pending)
	}
	var linked string
	if err := db.conn.QueryRow(ctx, `SELECT room_id FROM quick_search_attempts WHERE profile_id=$1 AND search_id=$2`, human.Profile.ID, searchID).Scan(&linked); err != nil || linked != room.ID {
		t.Fatalf("durable room link=%q err=%v", linked, err)
	}
	if err := runtime.CancelQuick(ctx, human.Token, searchID); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, `SELECT reserved_units FROM profile_energy WHERE profile_id=$1`, human.Profile.ID).Scan(&reserved); err != nil || reserved != 0 {
		t.Fatalf("refund=%d err=%v", reserved, err)
	}
}

func TestPersistentQuickLinkFailureRetriesUnknownRefundBeforeRemovingMember(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	runtime.mu.Lock()
	runtime.quickAttempts = failAlwaysQuickLink{QuickAttemptStore: quicksearch.New(runtime.pool)}
	runtime.mu.Unlock()
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Link Refund Unknown"})
	if err != nil {
		t.Fatal(err)
	}
	searchID := uuid.NewString()
	if err := runtime.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: searchID}); !errors.Is(err, application.ErrBusy) {
		t.Fatalf("persistent Link must retain accepted search: %v", err)
	}
	var commits atomic.Int32
	ops := operation.NewForIntegrationTests(runtime.pool, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error {
		if commits.Add(1) == 1 {
			return operation.ErrCommitResponseLost
		}
		return nil
	}})
	runtime.mu.Lock()
	runtime.preparation = preparation.New(ops, energy.New(ops))
	runtime.mu.Unlock()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		var reserved int
		var status string
		err1 := db.conn.QueryRow(ctx, `SELECT reserved_units FROM profile_energy WHERE profile_id=$1`, human.Profile.ID).Scan(&reserved)
		err2 := db.conn.QueryRow(ctx, `SELECT status FROM quick_search_attempts WHERE profile_id=$1 AND search_id=$2`, human.Profile.ID, searchID).Scan(&status)
		_, member := runtime.rooms.Current(human.Profile.ID)
		if err1 == nil && err2 == nil && reserved == 0 && status == "failed" && !member {
			if commits.Load() < 1 {
				t.Fatal("refund fault was not exercised")
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("persistent Link failure did not resolve unknown refund and terminalize the search")
}

func TestPrestartSessionExpiryTerminalizesQuickAndRefunds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	clock := &httpActivityClock{}
	clock.Set(time.Now().Add(-31 * time.Second))
	runtime, err := newRuntimeFixtureWith(ctx, db.url, "../../../..", clock, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	runtime.mu.Lock()
	runtime.quickAttempts = quicksearch.New(runtime.pool)
	runtime.quickPolicy.FallbackWait = time.Hour
	runtime.mu.Unlock()
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Expired Quick"})
	if err != nil {
		t.Fatal(err)
	}
	searchID := uuid.NewString()
	if err := runtime.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: searchID}); err != nil {
		t.Fatal(err)
	}
	clock.Set(time.Now())
	expired, err := runtime.sessions.ExpireForLobby(ctx)
	if err != nil || len(expired) != 1 {
		t.Fatalf("session did not expire: events=%+v err=%v", expired, err)
	}
	runtime.expireRoomMember(expired[0])
	if _, occupied := runtime.rooms.Current(human.Profile.ID); occupied {
		t.Fatal("expired human retained room")
	}
	runtime.mu.Lock()
	q := runtime.quickByProfile[human.Profile.ID]
	runtime.mu.Unlock()
	if q != nil {
		t.Fatal("expired quick state retained")
	}
	var reserved int
	var status string
	if err := db.conn.QueryRow(ctx, `SELECT reserved_units FROM profile_energy WHERE profile_id=$1`, human.Profile.ID).Scan(&reserved); err != nil || reserved != 0 {
		t.Fatalf("expired reservation=%d err=%v", reserved, err)
	}
	if err := db.conn.QueryRow(ctx, `SELECT status FROM quick_search_attempts WHERE profile_id=$1 AND search_id=$2`, human.Profile.ID, searchID).Scan(&status); err != nil || status != "cancelled" {
		t.Fatalf("durable expired status=%q err=%v", status, err)
	}
}

func TestRolledBackUnknownReadyCanCancelAfterProfileVersionChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Negative Ready Retry"})
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var fault atomic.Bool
	fault.Store(true)
	ops := operation.NewForIntegrationTests(runtime.pool, operation.IntegrationFaults{BeforeCommit: func(context.Context, pgx.Tx, int) error {
		if calls.Add(1) > 1 && fault.Load() {
			return operation.ErrOutcomeUnknown
		}
		return nil
	}})
	runtime.mu.Lock()
	runtime.preparation = preparation.New(ops, energy.New(ops))
	runtime.quickAttempts = quicksearch.New(runtime.pool)
	runtime.mu.Unlock()
	oldID := uuid.NewString()
	if err := runtime.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: oldID}); !errors.Is(err, application.ErrBusy) {
		t.Fatalf("expected unresolved Ready, got %v", err)
	}
	view, ok := runtime.rooms.Current(human.Profile.ID)
	if !ok {
		t.Fatal("unresolved intent lost room ownership")
	}
	if _, err := runtime.profilesOwner.SelectCharacterProfile(ctx, human.Token, application.CharacterCommand{OperationID: uuid.NewString(), Code: human.Profile.SelectedCharacterCode}); err != nil {
		t.Fatal(err)
	}
	fault.Store(false)
	if err := runtime.CancelQuick(ctx, human.Token, oldID); err != nil {
		t.Fatalf("cancel of definitely uncommitted Ready: %v", err)
	}
	if _, member := runtime.rooms.Current(human.Profile.ID); member {
		t.Fatal("cancel retained room membership")
	}
	runtime.mu.Lock()
	attempt := runtime.attempts[view.ID]
	pending := 0
	if attempt != nil {
		pending = len(attempt.pendingReady)
	}
	runtime.mu.Unlock()
	if pending != 0 {
		t.Fatalf("stale Ready intent retained: %d", pending)
	}
	var reserved int
	var status string
	if err := db.conn.QueryRow(ctx, `SELECT reserved_units FROM profile_energy WHERE profile_id=$1`, human.Profile.ID).Scan(&reserved); err != nil || reserved != 0 {
		t.Fatalf("energy reservation=%d err=%v", reserved, err)
	}
	if err := db.conn.QueryRow(ctx, `SELECT status FROM quick_search_attempts WHERE profile_id=$1 AND search_id=$2`, human.Profile.ID, oldID).Scan(&status); err != nil || status != "cancelled" {
		t.Fatalf("durable search status=%q err=%v", status, err)
	}
	nextID := uuid.NewString()
	if err := runtime.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: nextID}); err != nil {
		t.Fatalf("new search after negative Ready: %v", err)
	}
	if err := runtime.CancelQuick(ctx, human.Token, nextID); err != nil {
		t.Fatal(err)
	}
}

func TestOneHumanOneBotStartsAtFallbackWhenExtraSeatsUnavailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	bots, err := runtime.sessions.ProvisionBots(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 8)}
	runtime.mu.Lock()
	runtime.botProfiles = bots
	runtime.bots = dispatch
	runtime.quickPolicy.FirstBotDelay = 100 * time.Millisecond
	runtime.quickPolicy.NextBotInterval = 100 * time.Millisecond
	runtime.quickPolicy.FallbackWait = 3 * time.Second
	runtime.mu.Unlock()
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Viable Fallback Pair"})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
		t.Fatal(err)
	}
	var job botcontrol.Assignment
	select {
	case job = <-dispatch.assignments:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := runtime.AdmitBot(ctx, job.ID, job.Ticket); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1200 * time.Millisecond)
	state, err := runtime.LobbyState(ctx, human.Token)
	if err != nil || state.QuickSearch == nil || state.QuickSearch.Status == "failed" || len(state.Players) != 2 {
		t.Fatalf("extra-seat shortage cancelled a healthy pair: state=%+v err=%v", state, err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var count int
		if err := db.conn.QueryRow(ctx, `SELECT COUNT(*) FROM matches m WHERE m.room_kind='quick' AND m.state='running' AND (SELECT COUNT(*) FROM match_participants mp WHERE mp.match_id=m.id)=2`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count == 1 {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("healthy human and bot pair did not start at fallback")
}

type captureBotDispatcher struct{ assignments chan botcontrol.Assignment }

func (d captureBotDispatcher) Assign(_ context.Context, a botcontrol.Assignment) error {
	d.assignments <- a
	return nil
}
func (d captureBotDispatcher) Cancel(context.Context, string) error { return nil }

type lostQuickReserveResponse struct {
	QuickAttemptStore
	searchID string
	cancel   context.CancelFunc
	fail     atomic.Bool
	aborts   atomic.Int32
}

func (s *lostQuickReserveResponse) Reserve(
	ctx context.Context, profileID, searchID string, generation int64, at time.Time,
) (bool, error) {
	created, err := s.QuickAttemptStore.Reserve(ctx, profileID, searchID, generation, at)
	if err != nil || !created || searchID != s.searchID {
		return created, err
	}
	s.cancel()
	return false, fmt.Errorf("%w: %w", quicksearch.ErrReserveOutcomeUnknown, context.Canceled)
}

func (s *lostQuickReserveResponse) AbortUnlinked(
	ctx context.Context, intent quicksearch.ReserveIntent, reason string, now time.Time,
) error {
	if s.aborts.Add(1) == 1 || s.fail.Load() {
		return errors.New("fixture: quick reserve cleanup temporarily unavailable")
	}
	return s.QuickAttemptStore.AbortUnlinked(ctx, intent, reason, now)
}

func TestQuickReserveResponseLossRetiresOnlyUnlinkedAttempt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Uncertain Quick Reserve"})
	if err != nil {
		t.Fatal(err)
	}
	lost := application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}
	requestCtx, cancelRequest := context.WithCancel(ctx)
	defer cancelRequest()
	store := quicksearch.New(runtime.pool)
	fault := &lostQuickReserveResponse{QuickAttemptStore: store, searchID: lost.SearchID, cancel: cancelRequest}
	fault.fail.Store(true)
	runtime.mu.Lock()
	runtime.quickAttempts = fault
	runtime.mu.Unlock()
	if err := runtime.StartQuick(requestCtx, human.Token, lost); !errors.Is(err, application.ErrRoomUnavailable) {
		t.Fatalf("lost Reserve reply = %v, want room unavailable", err)
	}
	if _, occupied := runtime.rooms.Current(human.Profile.ID); occupied {
		t.Fatal("abandoned Reserve admitted a room member")
	}
	var abandonedStatus string
	if err := db.conn.QueryRow(ctx, `SELECT status FROM quick_search_attempts
		WHERE profile_id=$1 AND search_id=$2 AND room_id IS NULL AND match_id IS NULL`,
		human.Profile.ID, lost.SearchID).Scan(&abandonedStatus); err != nil || abandonedStatus != "active" {
		t.Fatalf("fault did not leave an unlinked active row: status=%q err=%v", abandonedStatus, err)
	}
	if err := runtime.StartQuick(ctx, human.Token, lost); !errors.Is(err, application.ErrQuickStale) {
		t.Fatalf("unresolved ID reused: %v", err)
	}

	current := application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}
	if err := runtime.StartQuick(ctx, human.Token, current); err != nil {
		t.Fatalf("unrelated ID after uncertain Reserve = %v", err)
	}
	for fault.aborts.Load() == 0 && ctx.Err() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	if ctx.Err() != nil {
		t.Fatal("initial abort was not attempted")
	}
	fault.fail.Store(false)
	for ctx.Err() == nil {
		if err := db.conn.QueryRow(ctx, `SELECT status FROM quick_search_attempts WHERE profile_id=$1 AND search_id=$2`,
			human.Profile.ID, lost.SearchID).Scan(&abandonedStatus); err != nil {
			t.Fatal(err)
		}
		if abandonedStatus == "failed" {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if abandonedStatus != "failed" || fault.aborts.Load() < 2 {
		t.Fatalf("abandoned reserve after retry = %q, abort calls = %d", abandonedStatus, fault.aborts.Load())
	}

	intent := quicksearch.ReserveIntent{ProfileID: human.Profile.ID, SearchID: current.SearchID}
	var roomID string
	if err := db.conn.QueryRow(ctx, `SELECT owner_generation,started_at,room_id FROM quick_search_attempts
		WHERE profile_id=$1 AND search_id=$2`, human.Profile.ID, current.SearchID).
		Scan(&intent.Generation, &intent.StartedAt, &roomID); err != nil {
		t.Fatal(err)
	}
	if err := store.AbortUnlinked(ctx, intent, "must not overwrite an admitted search", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	var active, abandoned int
	if err := db.conn.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status='active' AND room_id=$2),
		count(*) FILTER (WHERE status='active' AND room_id IS NULL)
		FROM quick_search_attempts WHERE profile_id=$1`, human.Profile.ID, roomID).Scan(&active, &abandoned); err != nil {
		t.Fatal(err)
	}
	if active != 1 || abandoned != 0 {
		t.Fatalf("active linked = %d, active unlinked = %d; want 1 and 0", active, abandoned)
	}
	if err := runtime.CancelQuick(ctx, human.Token, current.SearchID); err != nil {
		t.Fatal(err)
	}
}

func TestQuickSearchIDsSurviveReorderedRequestsAndGenerationChange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	login, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: "Quick Durable"})
	if err != nil {
		t.Fatal(err)
	}
	store := quicksearch.New(app.pool)
	profileID := login.Profile.ID
	generation := app.owner.Snapshot().Generation
	first, priorCancelled := uuid.NewString(), uuid.NewString()
	now := time.Now().UTC()
	if err := store.Cancel(ctx, profileID, priorCancelled, generation, now); err != nil {
		t.Fatal(err)
	}
	if created, err := store.Reserve(ctx, profileID, priorCancelled, generation, now.Add(time.Second)); err != nil || created {
		t.Fatalf("cancel-before-start must fence start: created=%v err=%v", created, err)
	}
	if created, err := store.Reserve(ctx, profileID, first, generation, now.Add(2*time.Second)); err != nil || !created {
		t.Fatalf("first reserve: created=%v err=%v", created, err)
	}
	if created, err := store.Reserve(ctx, profileID, first, generation, now.Add(3*time.Second)); err != nil || created {
		t.Fatalf("duplicate reserve must not create second attempt: created=%v err=%v", created, err)
	}
	if err := store.Recover(ctx, generation+1, now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	latest, found, err := store.Latest(ctx, profileID)
	if err != nil || !found || latest.SearchID != first || latest.Status != "failed" {
		t.Fatalf("restart recovery: %+v found=%v err=%v", latest, found, err)
	}
	if created, err := store.Reserve(ctx, profileID, first, generation+1, now.Add(5*time.Second)); err != nil || created {
		t.Fatalf("old ID reused after restart: created=%v err=%v", created, err)
	}
	if err := store.Cancel(ctx, profileID, first, generation+1, now.Add(6*time.Second)); err != nil {
		t.Fatal(err)
	}
	latest, found, err = store.Latest(ctx, profileID)
	if err != nil || !found || latest.Status != "cancelled" {
		t.Fatalf("failed search dismissal: %+v found=%v err=%v", latest, found, err)
	}
}

func TestBotProfilesArePersistentAndPublicNicknameLoginIsRefused(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	first, err := app.sessions.ProvisionBots(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	second, err := app.sessions.ProvisionBots(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	for i := range first {
		if !first[i].IsBot || first[i].ID != second[i].ID || first[i].Energy.Units != second[i].Energy.Units {
			t.Fatalf("provision reset profile %d: first=%+v second=%+v", i, first[i], second[i])
		}
		if _, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: first[i].Nickname.Display}); !errors.Is(err, session.ErrBotAccount) {
			t.Fatalf("public bot login %d: %v", i, err)
		}
	}
	bot, err := app.sessions.LoginBot(ctx, first[0].ID)
	if err != nil || bot.Profile.ID != first[0].ID {
		t.Fatalf("trusted bot login: %+v err=%v", bot, err)
	}
	if _, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: first[0].Nickname.Display}); !errors.Is(err, session.ErrBotAccount) {
		t.Fatalf("public login of active bot: %v", err)
	}
	if again, err := app.sessions.LoginBot(ctx, first[0].ID); err != nil || string(again.Token) != string(bot.Token) {
		t.Fatalf("trusted session continuity: %+v err=%v", again, err)
	}
	human, err := app.sessions.Login(ctx, session.LoginRequest{Nickname: "Private Friend"})
	if err != nil {
		t.Fatal(err)
	}
	friend, err := app.CreateRoom(ctx, human.Token, application.CreateRoomCommand{LocationCode: "fields", Capacity: 4})
	if err != nil {
		t.Fatal(err)
	}
	if err := app.JoinRoom(ctx, bot.Token, application.JoinRoomCommand{RoomID: friend.ID}); !errors.Is(err, application.ErrRoomKind) {
		t.Fatalf("bot joined manual friend room: %v", err)
	}
}

func TestBotProvisioningPreservesHumanWithPreferredDisplayName(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Игрок 0001"})
	if err != nil {
		t.Fatal(err)
	}
	bots, err := runtime.sessions.ProvisionBots(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(bots) != 1 || !bots[0].IsBot || bots[0].ID == human.Profile.ID || bots[0].Nickname.Key == human.Profile.Nickname.Key || bots[0].BotSlot == nil || *bots[0].BotSlot != 1 {
		t.Fatalf("bot slot replaced human: human=%+v bots=%+v", human.Profile, bots)
	}
	again, err := runtime.sessions.ProvisionBots(ctx, 1)
	if err != nil || again[0].ID != bots[0].ID {
		t.Fatalf("bot slot changed across provisioning: again=%+v err=%v", again, err)
	}
	fresh, err := runtime.profileReader.Read(ctx, human.Profile.ID)
	if err != nil || fresh.IsBot || fresh.BotSlot != nil {
		t.Fatalf("human profile changed: %+v err=%v", fresh, err)
	}
}

func TestCancelAfterBotAdmissionReturnsBothReservations(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	bots, err := runtime.sessions.ProvisionBots(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	dispatcher := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 1)}
	runtime.Coordinator.mu.Lock()
	runtime.Coordinator.botProfiles = bots
	runtime.Coordinator.bots = dispatcher
	runtime.Coordinator.assignmentStore = botassignments.New(runtime.pool)
	runtime.Coordinator.quickPolicy = matchmaking.Config{FirstBotDelay: 100 * time.Millisecond, NextBotInterval: time.Second, FallbackWait: 20 * time.Second, MaximumLevelGap: 3}
	runtime.Coordinator.mu.Unlock()
	human, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Quick Refund"})
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	if err := runtime.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: id}); err != nil {
		t.Fatal(err)
	}
	var assigned botcontrol.Assignment
	select {
	case assigned = <-dispatcher.assignments:
	case <-ctx.Done():
		t.Fatal("bot assignment did not arrive")
	}
	admitHTTP := transport.NewBotAdmitHandler(runtime.Coordinator, "game-secret")
	admitRequest := func(auth, ticket string) int {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"assignment_id": assigned.ID, "ticket": ticket})
		req := httptest.NewRequest(http.MethodPost, "/internal/bots/admit", bytes.NewReader(body))
		if auth != "" {
			req.Header.Set("Authorization", auth)
		}
		response := httptest.NewRecorder()
		admitHTTP(response, req)
		return response.Code
	}
	if got := admitRequest("", assigned.Ticket); got != http.StatusForbidden {
		t.Fatalf("missing service identity=%d", got)
	}
	if got := admitRequest("Bearer wrong", assigned.Ticket); got != http.StatusForbidden {
		t.Fatalf("wrong service identity=%d", got)
	}
	if got := admitRequest("Bearer game-secret", "forged-ticket"); got != http.StatusConflict {
		t.Fatalf("forged ticket HTTP=%d", got)
	}
	if _, err := runtime.AdmitBot(ctx, assigned.ID, "forged-ticket"); !errors.Is(err, application.ErrRoomKind) {
		t.Fatalf("forged ticket admitted: %v", err)
	}
	runtime.Coordinator.mu.Lock()
	runtime.Coordinator.botAssignments[assigned.ID].value.Generation++
	runtime.Coordinator.mu.Unlock()
	if _, err := runtime.AdmitBot(ctx, assigned.ID, assigned.Ticket); !errors.Is(err, application.ErrRoomKind) {
		t.Fatalf("wrong generation admitted: %v", err)
	}
	runtime.Coordinator.mu.Lock()
	runtime.Coordinator.botAssignments[assigned.ID].value.Generation--
	runtime.Coordinator.botAssignments[assigned.ID].value.ProfileID = human.Profile.ID
	runtime.Coordinator.mu.Unlock()
	if got := admitRequest("Bearer game-secret", assigned.Ticket); got != http.StatusConflict {
		t.Fatalf("wrong profile binding HTTP=%d", got)
	}
	runtime.Coordinator.mu.Lock()
	runtime.Coordinator.botAssignments[assigned.ID].value.ProfileID = assigned.ProfileID
	runtime.Coordinator.botAssignments[assigned.ID].value.Deadline = time.Now().Add(-time.Second)
	runtime.Coordinator.mu.Unlock()
	if got := admitRequest("Bearer game-secret", assigned.Ticket); got != http.StatusConflict {
		t.Fatalf("expired admission HTTP=%d", got)
	}
	runtime.Coordinator.mu.Lock()
	runtime.Coordinator.botAssignments[assigned.ID].value.Deadline = assigned.Deadline
	runtime.Coordinator.mu.Unlock()
	if got := admitRequest("Bearer game-secret", assigned.Ticket); got != http.StatusOK {
		t.Fatalf("valid service admission HTTP=%d", got)
	}
	var status, policy, reason, behavior string
	if err := db.conn.QueryRow(ctx, `SELECT status,policy_version,reason,behavior FROM bot_assignments WHERE id=$1`, assigned.ID).Scan(&status, &policy, &reason, &behavior); err != nil || status != "admitted" || policy != "quick-v1" || reason != "staggered_shortfall" || behavior != "greedy-v1" {
		t.Fatalf("audited admission: status=%q policy=%q reason=%q behavior=%q err=%v", status, policy, reason, behavior, err)
	}
	if err := runtime.CancelQuick(ctx, human.Token, id); err != nil {
		t.Fatal(err)
	}
	if got := admitRequest("Bearer game-secret", assigned.Ticket); got != http.StatusConflict {
		t.Fatalf("revoked admission HTTP=%d", got)
	}
	if err := db.conn.QueryRow(ctx, `SELECT status FROM bot_assignments WHERE id=$1`, assigned.ID).Scan(&status); err != nil || status != "cancelled" {
		t.Fatalf("audited cancellation: status=%q err=%v", status, err)
	}
	for _, profileID := range []string{human.Profile.ID, bots[0].ID} {
		var reserved int
		if err := db.conn.QueryRow(ctx, `SELECT reserved_units FROM profile_energy WHERE profile_id=$1`, profileID).Scan(&reserved); err != nil {
			t.Fatal(err)
		}
		if reserved != 0 {
			t.Fatalf("profile %s leaked %d reserved energy", profileID, reserved)
		}
	}
}
