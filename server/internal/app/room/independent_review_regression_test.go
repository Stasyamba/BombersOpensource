//go:build integration

package room

import (
	"context"
	"fmt"
	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/energy"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/quicksearch"
	"github.com/google/uuid"
	"sync/atomic"
	"testing"
	"time"
)

func TestIndependentReviewUnknownReadyCommit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	a, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	human, err := a.sessions.Login(ctx, session.LoginRequest{Nickname: "Review Unknown"})
	if err != nil {
		t.Fatal(err)
	}
	var commits atomic.Int32
	ops := operation.NewForIntegrationTests(a.pool, operation.IntegrationFaults{AfterCommit: func(context.Context, int) error {
		if commits.Add(1) == 2 {
			return operation.ErrCommitResponseLost
		}
		return nil
	}})
	a.mu.Lock()
	a.preparation = preparation.New(ops, energy.New(ops))
	a.quickAttempts = quicksearch.New(a.pool)
	a.mu.Unlock()
	err = a.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()})
	var reserved int
	if e := db.conn.QueryRow(ctx, "SELECT reserved_units FROM profile_energy WHERE profile_id=$1", human.Profile.ID).Scan(&reserved); e != nil {
		t.Fatal(e)
	}
	_, member := a.rooms.Current(human.Profile.ID)
	second := a.StartQuick(ctx, human.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()})
	t.Logf("first=%v reserved=%d member=%v retry=%v", err, reserved, member, second)
	if reserved != 0 && !member {
		t.Error("unknown Ready commit abandoned a durable reservation without membership/reconciliation")
	}
}
func TestIndependentReviewForfeitClearsQuick(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	a, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	a.mu.Lock()
	a.quickAttempts = quicksearch.New(a.pool)
	a.mu.Unlock()
	humans := make([]session.LoginResult, 4)
	for i := range humans {
		humans[i], err = a.sessions.Login(ctx, session.LoginRequest{Nickname: fmt.Sprintf("Review Forfeit %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		if err = a.StartQuick(ctx, humans[i].Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
			t.Fatal(err)
		}
	}
	for {
		state, e := a.LobbyState(ctx, humans[0].Token)
		if e != nil {
			t.Fatal(e)
		}
		if state.Phase == "playing" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
	for _, h := range humans {
		if err = a.LeaveRoom(ctx, h.Token, true); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(4 * time.Second)
	state, err := a.LobbyState(ctx, humans[0].Token)
	if err != nil {
		t.Fatal(err)
	}
	next := a.StartQuick(ctx, humans[0].Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()})
	cancelErr := a.CancelQuick(ctx, humans[0].Token, "")
	t.Logf("room=%v quick=%+v new_search=%v cancel=%v", state.Room, state.QuickSearch, next, cancelErr)
	if state.QuickSearch != nil || next != nil {
		t.Error("departed quick participant remains active after terminal result")
	}
}

func TestIndependentReviewGracefulBotDeparture(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	a, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	bots, err := a.sessions.ProvisionBots(ctx, 1)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 128)}
	a.mu.Lock()
	a.botProfiles = bots
	a.bots = dispatch
	a.quickPolicy.FirstBotDelay = 100 * time.Millisecond
	a.mu.Unlock()
	h, err := a.sessions.Login(ctx, session.LoginRequest{Nickname: "Review Graceful"})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.StartQuick(ctx, h.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
		t.Fatal(err)
	}
	var job botcontrol.Assignment
	select {
	case job = <-dispatch.assignments:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	token, err := a.AdmitBot(ctx, job.ID, job.Ticket)
	if err != nil {
		t.Fatal(err)
	}
	if err = a.LeaveRoom(ctx, token, true); err != nil {
		t.Fatal(err)
	}
	a.mu.Lock()
	a.quickRooms[job.RoomID].openedAt = time.Now().Add(-time.Hour)
	a.quickRooms[job.RoomID].nextBotAt = time.Now().Add(-time.Hour)
	a.mu.Unlock()
	a.advanceQuick()
	_, readmit := a.AdmitBot(ctx, job.ID, job.Ticket)
	a.mu.Lock()
	held := a.botHeld[job.ProfileID]
	assigned := a.botAssignments[job.ID]
	a.mu.Unlock()
	state, err := a.LobbyState(ctx, h.Token)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("phase=%s members=%d assignment_still_admitted=%v held=%v readmit=%v", state.Phase, len(state.Players), assigned != nil && assigned.admitted, held != "", readmit)
	if assigned != nil && assigned.admitted && held != "" && readmit != nil {
		t.Error("departed bot remains permanently held by an unrecoverable admitted assignment")
	}
}
func TestIndependentReviewDisabledSoloIsBounded(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	a, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h, err := a.sessions.Login(ctx, session.LoginRequest{Nickname: "Review Disabled"})
	if err != nil {
		t.Fatal(err)
	}
	if err = a.StartQuick(ctx, h.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
		t.Logf("rejected correctly: %v", err)
		return
	}
	view, _ := a.rooms.Current(h.Profile.ID)
	a.mu.Lock()
	a.quickRooms[view.ID].openedAt = time.Now().Add(-time.Hour)
	a.quickRooms[view.ID].nextBotAt = time.Now().Add(-time.Hour)
	a.quickByProfile[h.Profile.ID].startedAt = time.Now().Add(-time.Hour)
	a.mu.Unlock()
	for i := 0; i < 4; i++ {
		a.advanceQuick()
	}
	state, err := a.LobbyState(ctx, h.Token)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("after_one_hour_attempt phase=%s search=%+v ready=%v", state.Phase, state.QuickSearch, state.ProfileReady)
	if state.QuickSearch != nil && state.QuickSearch.Status == "searching" {
		t.Error("disabled executor keeps admitted solo searching with energy reserved indefinitely")
	}
}
