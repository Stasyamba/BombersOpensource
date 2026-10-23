//go:build integration

package room

import (
	"context"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/match"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/jackc/pgx/v5"
)

// A blocked durable result must not add a fresh three-second display delay
// after COMMIT. The terminal WS window already elapsed while persistence was
// waiting; a confirmed result should become visible on HTTP promptly.
func TestTerminalGraceIncludesSlowResultPersistence(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	winner, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Slow Result Winner"})
	if err != nil {
		t.Fatal(err)
	}
	loser, err := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: "Slow Result Loser"})
	if err != nil {
		t.Fatal(err)
	}
	room, err := runtime.CreateRoom(ctx, winner.Token, app.CreateRoomCommand{LocationCode: "fields", Capacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.JoinRoom(ctx, loser.Token, app.JoinRoomCommand{RoomID: room.ID}); err != nil {
		t.Fatal(err)
	}
	for _, token := range [][]byte{winner.Token, loser.Token} {
		if err := runtime.ReadyProfile(ctx, token); err != nil {
			t.Fatal(err)
		}
	}
	runtime.mu.Lock()
	revision := runtime.attempts[room.ID].revision
	runtime.mu.Unlock()
	runtime.beginCountdown(room.ID, revision)
	runtime.mu.Lock()
	attempt := runtime.attempts[room.ID]
	if attempt.phase != "countdown" {
		runtime.mu.Unlock()
		t.Fatalf("phase=%s", attempt.phase)
	}
	countdownRevision := attempt.revision
	profiles := sortedReady(attempt.ready)
	world, err := match.NewWorldOnMap(runtime.release, attempt.matchID, attempt.arenaCode, attempt.mapSeed, profiles)
	runtime.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	runtime.commitStart(room.ID, countdownRevision, world, profiles)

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
	if _, err := lock.Exec(ctx, `SELECT id FROM profiles WHERE id=$1 FOR UPDATE`, winner.Profile.ID); err != nil {
		t.Fatal(err)
	}
	terminalRequestedAt := time.Now()
	if err := runtime.LeaveRoom(ctx, loser.Token, true); err != nil {
		t.Fatal(err)
	}
	// Keep the result transaction behind an actual PostgreSQL row lock for
	// longer than the ordinary WS terminal display period.
	remaining := terminalRequestedAt.Add(4 * time.Second).Sub(time.Now())
	if remaining > 0 {
		time.Sleep(remaining)
	}
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	locked = false
	releasedAt := time.Now()
	for time.Since(releasedAt) < 1500*time.Millisecond {
		state, err := runtime.LobbyState(ctx, winner.Token)
		if err != nil {
			t.Fatal(err)
		}
		if state.LastResult != nil && state.Phase == "lobby" {
			if state.ProfileReady || state.AutoReadyRemainingMS != nil {
				t.Fatalf("result view still reserved: %+v", state)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	var matchState string
	if err := db.conn.QueryRow(ctx, `SELECT state FROM matches WHERE room_id=$1`, room.ID).Scan(&matchState); err != nil && err != pgx.ErrNoRows {
		t.Fatal(err)
	}
	t.Fatalf("confirmed result remained hidden after delayed COMMIT; match state=%s", matchState)
}
