//go:build integration

package room

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestIntegrationNotifications_D12K03ActorContinuesDuringBlockedOutboxSQL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, primary, profileID, actor := notificationStartedMatch(t, ctx, db)
	defer app.Close()
	var eventID string
	if err := db.conn.QueryRow(ctx, "SELECT id FROM outbox_events WHERE profile_id=$1 AND type='profile.purchase.applied'", profileID).Scan(&eventID); err != nil {
		t.Fatal(err)
	}
	client := actor.IntegrationSubscribe(profileID)
	baseline := notificationSnapshot(t, client, 2*time.Second)
	monitor, err := pgx.Connect(ctx, db.url)
	if err != nil {
		t.Fatal(err)
	}
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(monitor.Close)

	for _, test := range []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{name: "GET", method: http.MethodGet, path: "/api/notifications?limit=1"},
		{name: "ACK", method: http.MethodPost, path: "/api/notifications/ack", body: fmt.Sprintf(`{"ids":[%q]}`, eventID)},
	} {
		t.Run(test.name, func(t *testing.T) {
			lock, err := db.conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			locked := true
			defer func() {
				if locked {
					_ = lock.Rollback(context.Background())
				}
			}()
			if _, err := lock.Exec(ctx, "LOCK TABLE outbox_events IN ACCESS EXCLUSIVE MODE"); err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body)).WithContext(ctx)
			if test.body != "" {
				request.Header.Set("Content-Type", "application/json")
			}
			request.AddCookie(primary)
			done := make(chan struct{})
			go func() {
				app.Handler().ServeHTTP(response, request)
				close(done)
			}()
			waitForOutboxLock(t, ctx, monitor)

			cursor := baseline.Sequence + 1
			if !actor.IntegrationSubmit(match.IntegrationInput{ProfileID: profileID, Kind: "move", Direction: "right", Pressed: true, Cursor: cursor}) {
				t.Fatal("actor input busy")
			}
			advanced := notificationSnapshotUntil(t, client, 2*time.Second, func(snapshot application.MatchView) bool {
				return snapshot.Sequence > baseline.Sequence && snapshot.AtUS > baseline.AtUS && notificationPlayerCursor(snapshot, actor.IntegrationName(profileID)) == cursor
			})
			baseline = advanced

			if err := lock.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			locked = false
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("notification handler remained blocked after outbox lock release")
			}
			if response.Code != http.StatusOK {
				t.Fatalf("handler status=%d body=%s", response.Code, response.Body.String())
			}
		})
	}
}

func TestIntegrationNotifications_D12K03NotificationJobLimitRejectsWithoutQueue(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	cookie := notificationLogin(t, app, "Notification limit")
	notificationPurchase(t, app, cookie, "small-gold")
	lock, err := db.conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			_ = lock.Rollback(context.Background())
		}
	}()
	if _, err := lock.Exec(ctx, "LOCK TABLE outbox_events IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	monitor, err := pgx.Connect(ctx, db.url)
	if err != nil {
		t.Fatal(err)
	}
	defer func(close func(context.Context) error) { _ = close(context.Background()) }(monitor.Close)
	done := make(chan *httptest.ResponseRecorder, notificationJobLimit)
	for range notificationJobLimit {
		go func() {
			response := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/api/notifications?limit=1", nil).WithContext(ctx)
			request.AddCookie(cookie)
			app.Handler().ServeHTTP(response, request)
			done <- response
		}()
	}
	waitForOutboxLock(t, ctx, monitor)
	started := time.Now()
	fifth := httptest.NewRecorder()
	fifthRequest := httptest.NewRequest(http.MethodGet, "/api/notifications?limit=1", nil)
	fifthRequest.AddCookie(cookie)
	app.Handler().ServeHTTP(fifth, fifthRequest)
	if fifth.Code != http.StatusServiceUnavailable || time.Since(started) > 250*time.Millisecond {
		t.Fatalf("fifth job status=%d elapsed=%s, want immediate 503", fifth.Code, time.Since(started))
	}
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	locked = false
	for range notificationJobLimit {
		select {
		case response := <-done:
			if response.Code != http.StatusOK {
				t.Fatalf("released job status=%d body=%s", response.Code, response.Body.String())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("limited notification job did not finish after SQL release")
		}
	}
	afterRelease := httptest.NewRecorder()
	afterRequest := httptest.NewRequest(http.MethodGet, "/api/notifications?limit=1", nil)
	afterRequest.AddCookie(cookie)
	app.Handler().ServeHTTP(afterRelease, afterRequest)
	if afterRelease.Code != http.StatusOK {
		t.Fatalf("job after release status=%d body=%s", afterRelease.Code, afterRelease.Body.String())
	}
}

func TestIntegrationNotifications_D12K03SlowResponseDoesNotHoldOutboxTransaction(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	cookie := notificationLogin(t, app, "Slow response")
	notificationPurchase(t, app, cookie, "small-gold")
	writer := newBlockingNotificationWriter()
	request := httptest.NewRequest(http.MethodGet, "/api/notifications?limit=1", nil)
	request.AddCookie(cookie)
	done := make(chan struct{})
	go func() {
		app.Handler().ServeHTTP(writer, request)
		close(done)
	}()
	select {
	case <-writer.wrote:
	case <-time.After(2 * time.Second):
		t.Fatal("notification response did not reach its first body write")
	}
	lockCtx, lockCancel := context.WithTimeout(ctx, time.Second)
	defer lockCancel()
	lock, err := db.conn.Begin(lockCtx)
	if err != nil {
		t.Fatal(err)
	}
	locked := true
	defer func() {
		if locked {
			_ = lock.Rollback(context.Background())
		}
	}()
	if _, err := lock.Exec(lockCtx, "LOCK TABLE outbox_events IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatalf("slow response retained notification SQL transaction: %v", err)
	}
	lease, err := app.pool.Acquire(lockCtx)
	if err != nil {
		t.Fatalf("another pool lease unavailable during slow response: %v", err)
	}
	var one int
	err = lease.QueryRow(lockCtx, "SELECT 1").Scan(&one)
	lease.Release()
	if err != nil || one != 1 {
		t.Fatalf("another SQL query during slow response: value=%d err=%v", one, err)
	}
	if err := lock.Commit(lockCtx); err != nil {
		t.Fatal(err)
	}
	locked = false
	close(writer.release)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("slow response did not finish after client release")
	}
}

func TestIntegrationNotifications_D12K02RestartKeepsUnreadAndAcknowledgedState(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	first, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	cookie := notificationLogin(t, first, "Restart notification")
	profileID := notificationProfileID(t, first, cookie)
	notificationPurchase(t, first, cookie, "small-gold")
	page := notificationPage(t, first, cookie, 1)
	if len(page.Notifications) != 1 {
		t.Fatalf("initial unread page=%+v", page)
	}
	unreadID := page.Notifications[0].ID
	var walletEntriesBefore int
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1", profileID).Scan(&walletEntriesBefore); err != nil {
		t.Fatal(err)
	}
	first.Close()

	second, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	resumedCookie := notificationLogin(t, second, "Restart notification")
	page = notificationPage(t, second, resumedCookie, 1)
	if len(page.Notifications) != 1 || page.Notifications[0].ID != unreadID || page.Notifications[0].ReadAt != nil {
		t.Fatalf("unread event was not recovered page=%+v", page)
	}
	if got := notificationAck(t, second, resumedCookie, []string{unreadID}); got != 1 {
		t.Fatalf("ack=%d", got)
	}
	var deliveredAt *time.Time
	var walletEntriesAfterAck int
	if err := db.conn.QueryRow(ctx, "SELECT delivered_at FROM outbox_events WHERE id=$1", unreadID).Scan(&deliveredAt); err != nil || deliveredAt == nil {
		t.Fatalf("durable ACK delivered_at=%v err=%v", deliveredAt, err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1", profileID).Scan(&walletEntriesAfterAck); err != nil || walletEntriesAfterAck != walletEntriesBefore {
		t.Fatalf("ACK changed economy before=%d after=%d err=%v", walletEntriesBefore, walletEntriesAfterAck, err)
	}
	second.Close()

	third, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	response := httptest.NewRecorder()
	thirdCookie := notificationLogin(t, third, "Restart notification")
	request := httptest.NewRequest(http.MethodGet, "/api/notifications?view=history&limit=1", nil)
	request.AddCookie(thirdCookie)
	third.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("history status=%d body=%s", response.Code, response.Body.String())
	}
	var history notificationHTTPPage
	if err := json.Unmarshal(response.Body.Bytes(), &history); err != nil || len(history.Notifications) != 1 || history.Notifications[0].ID != unreadID || history.Notifications[0].ReadAt == nil {
		t.Fatalf("acknowledged event not recovered history=%+v err=%v", history, err)
	}
	var walletEntriesAfterRestart int
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM wallet_entries WHERE profile_id=$1", profileID).Scan(&walletEntriesAfterRestart); err != nil || walletEntriesAfterRestart != walletEntriesBefore {
		t.Fatalf("restart changed economy before=%d after=%d err=%v", walletEntriesBefore, walletEntriesAfterRestart, err)
	}
}

func TestIntegrationNotifications_D12K02LateCommitAppearsOnNextVersionPage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	cookie := notificationLogin(t, app, "Late commit page")
	notificationPurchase(t, app, cookie, "small-gold")
	first := notificationPageWithCursor(t, app, cookie, "")
	if len(first.Notifications) != 1 || first.NextCursor == nil || first.HasMore {
		t.Fatalf("first page=%+v", first)
	}
	// This durable purchase commits only after the first Page transaction has
	// returned. The follow-up request must not reuse that old snapshot.
	notificationPurchase(t, app, cookie, "small-gold")
	second := notificationPageWithCursor(t, app, cookie, *first.NextCursor)
	if len(second.Notifications) != 1 || second.Notifications[0].ID == first.Notifications[0].ID || second.Notifications[0].ProfileVersion <= first.Notifications[0].ProfileVersion {
		t.Fatalf("late committed next page=%+v first=%+v", second, first)
	}
}

type notificationPageCursorResponse struct {
	Notifications  []notificationHTTPView `json:"notifications"`
	NextCursor     *string                `json:"next_cursor"`
	HasMore        bool                   `json:"has_more"`
	ProfileVersion string                 `json:"profile_version"`
	HasUnread      bool                   `json:"has_unread"`
}

func notificationPageWithCursor(t *testing.T, app *runtimeFixture, cookie *http.Cookie, after string) notificationPageCursorResponse {
	t.Helper()
	path := "/api/notifications?limit=1"
	if after != "" {
		path += "&after=" + after
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.AddCookie(cookie)
	app.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("page=%d body=%s", response.Code, response.Body.String())
	}
	var page notificationPageCursorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &page); err != nil {
		t.Fatal(err)
	}
	return page
}

func notificationStartedMatch(t *testing.T, ctx context.Context, db *gearDatabase) (*runtimeFixture, *http.Cookie, string, *match.Owner) {
	t.Helper()
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	first := notificationLogin(t, app, "Block First")
	profileID := notificationProfileID(t, app, first)
	notificationPurchase(t, app, first, "small-gold")
	second := notificationLogin(t, app, "Block Second")
	created := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/rooms/create", strings.NewReader(`{"location_code":"fields","capacity":2}`))
	request.Header.Set("Content-Type", "application/json")
	request.AddCookie(first)
	app.Handler().ServeHTTP(created, request)
	if created.Code != http.StatusOK {
		t.Fatalf("create room=%d body=%s", created.Code, created.Body.String())
	}
	var room struct {
		Room struct {
			ID string `json:"id"`
		} `json:"room"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &room); err != nil || room.Room.ID == "" {
		t.Fatalf("room=%s err=%v", created.Body.String(), err)
	}
	join := httptest.NewRecorder()
	joinRequest := httptest.NewRequest(http.MethodPost, "/api/rooms/join", strings.NewReader(fmt.Sprintf(`{"room_id":%q}`, room.Room.ID)))
	joinRequest.Header.Set("Content-Type", "application/json")
	joinRequest.AddCookie(second)
	app.Handler().ServeHTTP(join, joinRequest)
	if join.Code != http.StatusOK {
		t.Fatalf("join=%d body=%s", join.Code, join.Body.String())
	}
	for _, cookie := range []*http.Cookie{first, second} {
		ready := httptest.NewRecorder()
		readyRequest := httptest.NewRequest(http.MethodPost, "/api/ready", nil)
		readyRequest.AddCookie(cookie)
		app.Handler().ServeHTTP(ready, readyRequest)
		if ready.Code != http.StatusOK {
			t.Fatalf("ready=%d body=%s", ready.Code, ready.Body.String())
		}
	}
	app.mu.Lock()
	attempt := app.attempts[room.Room.ID]
	revision := attempt.revision
	app.mu.Unlock()
	app.beginCountdown(room.Room.ID, revision)
	app.mu.Lock()
	attempt = app.attempts[room.Room.ID]
	countdownRevision := attempt.revision
	state, err := match.NewWorldOnMap(app.release, attempt.matchID, attempt.arenaCode, attempt.mapSeed, sortedReady(attempt.ready))
	profiles := sortedReady(attempt.ready)
	app.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	app.commitStart(room.Room.ID, countdownRevision, state, profiles)
	app.mu.Lock()
	actor := app.attempts[room.Room.ID].actor
	app.mu.Unlock()
	if actor == nil {
		t.Fatal("real match actor did not start")
	}
	return app, first, profileID, actor
}

func waitForOutboxLock(t *testing.T, ctx context.Context, monitor *pgx.Conn) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		var waiting bool
		err := monitor.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity
			WHERE datname=current_database() AND wait_event_type='Lock'
			  AND query ILIKE '%outbox_events%'
		)`).Scan(&waiting)
		if err != nil {
			t.Fatal(err)
		}
		if waiting {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("notification SQL never reached blocked outbox table")
}

func notificationSnapshot(t *testing.T, snapshots <-chan application.MatchView, timeout time.Duration) application.MatchView {
	t.Helper()
	return notificationSnapshotUntil(t, snapshots, timeout, func(application.MatchView) bool { return true })
}

func notificationSnapshotUntil(t *testing.T, snapshots <-chan application.MatchView, timeout time.Duration, wanted func(application.MatchView) bool) application.MatchView {
	t.Helper()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		select {
		case snapshot := <-snapshots:
			if wanted(snapshot) {
				return snapshot
			}
		case <-deadline.C:
			t.Fatal("actor did not publish required snapshot")
		}
	}
}

func notificationPlayerCursor(snapshot application.MatchView, profileName string) uint64 {
	for _, player := range snapshot.Players {
		if player.Name == profileName {
			return player.AppliedCursor
		}
	}
	return 0
}

type blockingNotificationWriter struct {
	header  http.Header
	wrote   chan struct{}
	release chan struct{}
	once    sync.Once
}

func newBlockingNotificationWriter() *blockingNotificationWriter {
	return &blockingNotificationWriter{header: make(http.Header), wrote: make(chan struct{}), release: make(chan struct{})}
}
func (w *blockingNotificationWriter) Header() http.Header { return w.header }
func (w *blockingNotificationWriter) WriteHeader(int)     {}
func (w *blockingNotificationWriter) Write(value []byte) (int, error) {
	w.once.Do(func() { close(w.wrote) })
	<-w.release
	return len(value), nil
}

var _ http.ResponseWriter = (*blockingNotificationWriter)(nil)

func TestIntegrationNotifications_ResultPayloadNormalizesUUIDBeforePGQuery(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Result payload owner")
	second := resultsLogin(t, app, "Result payload other")
	matchID := persistResultFixture(t, ctx, db.conn, "finished", time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC), []resultFixtureParticipant{
		{profile: first, state: "done", outcome: "ordinary", from: 1, to: 1, xp: 20, gold: 7},
		{profile: second, state: "done", outcome: "ordinary", from: 2, to: 2, xp: 10},
	}, "")
	if _, err := db.conn.Exec(ctx, "UPDATE matches SET content_release_id='content-04' WHERE id=$1", matchID); err != nil {
		t.Fatal(err)
	}
	var terminalOperationID string
	if err := db.conn.QueryRow(ctx, "SELECT terminal_operation_id FROM matches WHERE id=$1", matchID).Scan(&terminalOperationID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE match_participants SET gold_survival=2,milestone_crystals=1,survival_carry_us_before=19000000,survival_carry_us_after=0 WHERE match_id=$1 AND profile_id=$2", matchID, first.id); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "INSERT INTO level_awards(profile_id,level,operation_id,awarded_at) VALUES($1,2,$2,now())", first.id, terminalOperationID); err != nil {
		t.Fatal(err)
	}
	normalID, invalidID := uuid.NewString(), uuid.NewString()
	for _, event := range []struct {
		id      string
		version int64
		payload string
	}{
		{id: normalID, version: 2, payload: fmt.Sprintf(`{"match_id":%q,"state":"finished"}`, "urn:uuid:"+matchID)},
		{id: invalidID, version: 3, payload: `{"match_id":"urn:uuid:not-a-match","state":"finished"}`},
	} {
		operationID := uuid.NewString()
		if _, err := db.conn.Exec(ctx, "INSERT INTO operations(id,operation_key,kind,request_profile_id,request_hash,result,created_at) VALUES($1,$2,'match.result.notification',NULL,$3,$4,clock_timestamp())", operationID, "notification-payload:"+operationID, make([]byte, 32), []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.conn.Exec(ctx, `INSERT INTO outbox_events(id,operation_id,profile_id,profile_version,type,payload,created_at,delivered_at,attempts)
VALUES($1,$2,$3,$4,'match.finished',$5,clock_timestamp(),NULL,0)`, event.id, operationID, first.id, event.version, event.payload); err != nil {
			t.Fatal(err)
		}
	}
	page := notificationPage(t, app, first.cookie, 20)
	seenNormal, seenInvalid := false, false
	for _, event := range page.Notifications {
		switch event.ID {
		case normalID:
			seenNormal = event.Type == "match_finished" && event.Result != nil && event.Result.MatchID == matchID && event.Result.Gold == 7 && event.Result.GoldSurvival == 2 && event.Result.SurvivalCarryUSBefore == 19_000_000 && event.Result.SurvivalCarryUSAfter == 0 && event.Result.MilestoneCrystals == 1 && len(event.Result.LevelAwards) == 1 && event.Result.LevelAwards[0].Gold != nil && *event.Result.LevelAwards[0].Gold == 25
		case invalidID:
			seenInvalid = event.Type == "unavailable" && event.Result == nil
		}
	}
	if !seenNormal || !seenInvalid {
		t.Fatalf("normal=%v invalid=%v page=%+v", seenNormal, seenInvalid, page)
	}
}

func TestIntegrationNotifications_MalformedPurchasePayloadsStayDeliverable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	cookie := notificationLogin(t, app, "Malformed purchase")
	profileID := notificationProfileID(t, app, cookie)
	emptyID, scalarID, selectionID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	for _, event := range []struct {
		id      string
		version int64
		payload string
	}{
		{id: emptyID, version: 2, payload: `{}`},
		{id: scalarID, version: 3, payload: `42`},
		{id: selectionID, version: 4, payload: `{"kind":"character_selection","code":"r2-d3"}`},
	} {
		operationID := uuid.NewString()
		if _, err := db.conn.Exec(ctx, "INSERT INTO operations(id,operation_key,kind,request_profile_id,request_hash,result,created_at) VALUES($1,$2,'profile.purchase.test',NULL,$3,$4,clock_timestamp())", operationID, "malformed-purchase:"+operationID, make([]byte, 32), []byte(`{}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.conn.Exec(ctx, `INSERT INTO outbox_events(id,operation_id,profile_id,profile_version,type,payload,created_at,delivered_at,attempts)
VALUES($1,$2,$3,$4,'profile.purchase.applied',$5,clock_timestamp(),NULL,0)`, event.id, operationID, profileID, event.version, event.payload); err != nil {
			t.Fatal(err)
		}
	}
	unread := notificationPage(t, app, cookie, 20)
	if !unread.HasUnread || len(unread.Notifications) != 2 {
		t.Fatalf("unread=%+v", unread)
	}
	seenEmpty, seenScalar := false, false
	for _, event := range unread.Notifications {
		if event.Type != "unavailable" || event.Purchase != nil || event.Result != nil {
			t.Fatalf("malformed event leaked payload=%+v", event)
		}
		switch event.ID {
		case emptyID:
			seenEmpty = true
		case scalarID:
			seenScalar = true
		case selectionID:
			t.Fatal("character_selection appeared in unread page")
		}
	}
	if !seenEmpty || !seenScalar {
		t.Fatalf("unread IDs empty=%v scalar=%v", seenEmpty, seenScalar)
	}
	if got := notificationAck(t, app, cookie, []string{emptyID, scalarID}); got != 2 {
		t.Fatalf("ack=%d", got)
	}
	if after := notificationPage(t, app, cookie, 20); after.HasUnread || len(after.Notifications) != 0 {
		t.Fatalf("unread after ACK=%+v", after)
	}
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/notifications?view=history&limit=20", nil)
	request.AddCookie(cookie)
	app.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("history=%d body=%s", response.Code, response.Body.String())
	}
	var history notificationHTTPPage
	if err := json.Unmarshal(response.Body.Bytes(), &history); err != nil || len(history.Notifications) != 2 {
		t.Fatalf("history=%+v err=%v", history, err)
	}
	for _, event := range history.Notifications {
		if event.Type != "unavailable" || event.ReadAt == nil || event.ID == selectionID {
			t.Fatalf("history event=%+v", event)
		}
	}
}
