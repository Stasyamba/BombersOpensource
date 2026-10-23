//go:build integration

package room

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/matchmaking"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/progression"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/requeue"
	"github.com/google/uuid"
)

func TestQuickLoopIntroAckDoesNotChangeReadyVersionAndOwnedResultIsAddressable(t *testing.T) {
	ctx, db, runtime := resultsApp(t)
	first := resultsLogin(t, runtime, "Intro Owner")
	other := resultsLogin(t, runtime, "Intro Other")
	token, err := base64.RawURLEncoding.DecodeString(first.cookie.Value)
	if err != nil {
		t.Fatal(err)
	}
	room, err := runtime.CreateRoom(ctx, token, application.CreateRoomCommand{LocationCode: "fields", Capacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	var before int64
	if err = db.conn.QueryRow(ctx, `SELECT version FROM profiles WHERE id=$1`, first.id).Scan(&before); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	failures := make(chan error, 2)
	go func() { defer wg.Done(); failures <- runtime.ReadyProfile(ctx, token) }()
	go func() {
		defer wg.Done()
		_, e := runtime.profilesOwner.AcknowledgeControlsIntro(ctx, token)
		failures <- e
	}()
	wg.Wait()
	close(failures)
	for e := range failures {
		if e != nil {
			t.Fatal(e)
		}
	}
	var version int64
	var acknowledged time.Time
	if err = db.conn.QueryRow(ctx, `SELECT version,controls_intro_ack FROM profiles WHERE id=$1`, first.id).Scan(&version, &acknowledged); err != nil {
		t.Fatal(err)
	}
	if version != before+1 {
		t.Fatalf("metadata changed economic version: before=%d after=%d", before, version)
	}
	again, err := runtime.profilesOwner.AcknowledgeControlsIntro(ctx, token)
	if err != nil || !again.Equal(acknowledged) {
		t.Fatalf("ack replay=%v/%v", again, err)
	}
	if err = runtime.LeaveRoom(ctx, token, false); err != nil {
		t.Fatal(err)
	}
	_ = room
	input := carryFinishInput(t, ctx, db, runtime, "content-05", first.id, other.id, 40_000_000, progression.MatchOutcome{Kind: progression.Ordinary, From: 2, To: 2}, progression.MatchOutcome{Kind: progression.Ordinary, From: 1, To: 1})
	if _, err = runtime.results.Finish(ctx, input); err != nil {
		t.Fatal(err)
	}
	var terminalRoom string
	if err = db.conn.QueryRow(ctx, `SELECT room_id FROM matches WHERE id=$1`, input.MatchID).Scan(&terminalRoom); err != nil {
		t.Fatal(err)
	}
	identity, e := runtime.sessions.ResumeIdentity(ctx, token)
	if e != nil {
		t.Fatal(e)
	}
	terminalRelease := requeue.Input{ProfileID: first.id, SessionID: identity.SessionID, RoomID: terminalRoom, MatchID: input.MatchID, ReleaseID: uuid.NewString(), Generation: runtime.owner.Snapshot().Generation, ReadyRevision: 1, EliminatedAtMS: 40000}
	if err = runtime.requeue.Release(ctx, terminalRelease, time.Now()); err != nil {
		t.Fatalf("terminal race no-op: %v", err)
	}
	if err = runtime.ReleaseQuick(ctx, token, application.ReleaseQuickCommand{RoomID: terminalRoom, MatchID: input.MatchID, ReleaseID: terminalRelease.ReleaseID}); err != nil {
		t.Fatalf("terminal replay: %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "/api/results/"+input.MatchID, nil)
	request.AddCookie(first.cookie)
	response := httptest.NewRecorder()
	runtime.Handler().ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("owned result=%d %s", response.Code, response.Body.String())
	}
	var result map[string]any
	if err = json.Unmarshal(response.Body.Bytes(), &result); err != nil || result["match_id"] != input.MatchID {
		t.Fatalf("result=%s/%v", response.Body, err)
	}
	stranger := resultsLogin(t, runtime, "Intro Stranger")
	for _, id := range []string{input.MatchID, uuid.NewString()} {
		request = httptest.NewRequest(http.MethodGet, "/api/results/"+id, nil)
		request.AddCookie(stranger.cookie)
		response = httptest.NewRecorder()
		runtime.Handler().ServeHTTP(response, request)
		if response.Code != 404 {
			t.Fatalf("foreign/pending disclosed: %d", response.Code)
		}
	}
}

type lostReleaseReply struct {
	RequeueStore
	once    sync.Once
	entered chan struct{}
	proceed chan struct{}
}

func (s *lostReleaseReply) Release(ctx context.Context, in requeue.Input, at time.Time) error {
	if s.entered != nil {
		close(s.entered)
		select {
		case <-s.proceed:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := s.RequeueStore.Release(ctx, in, at); err != nil {
		return err
	}
	var err error
	s.once.Do(func() { err = errors.New("test: committed response lost") })
	return err
}

func TestQuickLoopReleasedDeathRequeuesWhileOldMatchAndLateRewardRemainIndependent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer runtime.Close()
	runtime.mu.Lock()
	runtime.quickPolicy = matchmaking.Config{FirstBotDelay: 100 * time.Millisecond, NextBotInterval: time.Second, FallbackWait: 300 * time.Millisecond, MaximumLevelGap: 3}
	runtime.mu.Unlock()
	var people []session.LoginResult
	for _, name := range []string{"Requeue First", "Requeue Second", "Requeue Third", "Requeue Fourth", "Requeue Fifth"} {
		p, e := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: name})
		if e != nil {
			t.Fatal(e)
		}
		people = append(people, p)
	}
	if _, err = db.conn.Exec(ctx, `WITH p AS(UPDATE profiles SET selected_item_code='dynamite',version=version+1 WHERE id=$1 RETURNING id) INSERT INTO profile_items(profile_id,item_code,owned_uses) SELECT id,'dynamite',1 FROM p`, people[0].Profile.ID); err != nil {
		t.Fatal(err)
	}
	for _, person := range people[:4] {
		if err = runtime.StartQuick(ctx, person.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
			t.Fatal(err)
		}
	}
	waitPlaying := func(token []byte) application.LobbySnapshot {
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			for _, p := range people {
				_, _ = runtime.sessions.ResumeIdentity(ctx, p.Token)
			}
			s, e := runtime.LobbyState(ctx, token)
			if e == nil && s.Phase == "playing" {
				return s
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("quick did not start")
		return application.LobbySnapshot{}
	}
	old := waitPlaying(people[0].Token)
	command := application.ReleaseQuickCommand{RoomID: old.Room.ID, MatchID: old.MatchID, ReleaseID: uuid.NewString()}
	if err = runtime.ReleaseQuick(ctx, people[0].Token, command); err == nil {
		t.Fatal("alive release accepted")
	}
	admission, err := runtime.AuthorizeMatch(ctx, people[0].Token)
	if err != nil {
		t.Fatal(err)
	}
	oldConnection, err := admission.ConnectMatch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer oldConnection.Close()
	// Ordinary dynamite death, no forged alive flag or world mutation.
	time.Sleep(3 * time.Second)
	if err = oldConnection.Submit(ctx, application.MatchInput{Kind: "use_item", Item: "dynamite", Cursor: 1}); err != nil {
		t.Fatal(err)
	}
	dead := false
	deadline := time.NewTimer(7 * time.Second)
	defer deadline.Stop()
death:
	for {
		select {
		case snapshot := <-oldConnection.Snapshots():
			for _, p := range snapshot.Players {
				if p.Name == people[0].Profile.Nickname.Display && !p.Alive {
					dead = true
					break death
				}
			}
		case <-deadline.C:
			t.Fatal("ordinary death not observed")
		}
	}
	if !dead {
		t.Fatal("missing death")
	}
	slow := &lostReleaseReply{RequeueStore: runtime.requeue, entered: make(chan struct{}), proceed: make(chan struct{})}
	runtime.requeue = slow
	releasedReply := make(chan error, 1)
	go func() { releasedReply <- runtime.ReleaseQuick(ctx, people[0].Token, command) }()
	select {
	case <-slow.entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	var firstSequence uint64
	progressed := false
	for !progressed {
		select {
		case snapshot := <-oldConnection.Snapshots():
			if firstSequence == 0 {
				firstSequence = snapshot.Sequence
			} else if snapshot.Sequence >= firstSequence+4 {
				progressed = true
			}
		case <-ctx.Done():
			t.Fatal("slow release blocked snapshots")
		}
	}
	close(slow.proceed)
	if err = <-releasedReply; err == nil {
		t.Fatal("lost response was not exposed")
	}
	if err = runtime.ReleaseQuick(ctx, people[0].Token, command); err != nil {
		t.Fatalf("same release retry: %v", err)
	}
	if stale, e := admission.ConnectMatch(ctx); e == nil {
		stale.Close()
		t.Fatal("old admission reacquired a controller after release")
	}
	var released bool
	var oldState string
	if err = db.conn.QueryRow(ctx, `SELECT requeue_released_at IS NOT NULL FROM match_participants WHERE match_id=$1 AND profile_id=$2`, old.MatchID, people[0].Profile.ID).Scan(&released); err != nil || !released {
		t.Fatalf("release=%v/%v", released, err)
	}
	if err = db.conn.QueryRow(ctx, `SELECT state FROM matches WHERE id=$1`, old.MatchID).Scan(&oldState); err != nil || oldState != "running" {
		t.Fatalf("old world canceled: %s/%v", oldState, err)
	}
	friend, err := runtime.CreateRoom(ctx, people[0].Token, application.CreateRoomCommand{LocationCode: "fields", Capacity: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err = runtime.ReadyProfile(ctx, people[0].Token); err == nil {
		t.Fatal("friend bypassed old paid participation")
	}
	if err = runtime.LeaveRoom(ctx, people[0].Token, false); err != nil {
		t.Fatal(err)
	}
	_ = friend
	for _, p := range []session.LoginResult{people[0], people[4]} {
		if err = runtime.StartQuick(ctx, p.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
			t.Fatal(err)
		}
	}
	newMatch := waitPlaying(people[0].Token)
	if newMatch.MatchID == old.MatchID {
		t.Fatal("reused old match")
	}
	newAdmission, err := runtime.AuthorizeMatch(ctx, people[0].Token)
	if err != nil {
		t.Fatal(err)
	}
	newConnection, err := newAdmission.ConnectMatch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer newConnection.Close()
	if err = runtime.LeaveRoomExpected(ctx, people[0].Token, true, old.Room.ID, old.MatchID); err == nil {
		t.Fatal("stale old Leave accepted")
	}
	if stale, e := admission.ConnectMatch(ctx); e == nil {
		stale.Close()
		t.Fatal("old admission stole new participation")
	}
	epoch := runtime.sessions.ControllerEpoch(people[0].SessionID)
	oldConnection.Close()
	if err = runtime.ReleaseQuick(ctx, people[0].Token, command); err != nil {
		t.Fatal(err)
	}
	if runtime.sessions.ControllerEpoch(people[0].SessionID) != epoch {
		t.Fatal("late old close/release detached new controller")
	}
	for _, p := range people[1:3] {
		if err = runtime.LeaveRoom(ctx, p.Token, true); err != nil {
			t.Fatal(err)
		}
	}
	until := time.Now().Add(8 * time.Second)
	for {
		saved, e := runtime.ReadResult(ctx, people[0].Token, old.MatchID)
		if e == nil && saved != nil {
			if saved.Outcome != "ordinary" || saved.XP != 2 {
				t.Fatalf("old reward changed: %+v", saved)
			}
			break
		}
		if time.Now().After(until) {
			t.Fatal("old result not saved")
		}
		time.Sleep(50 * time.Millisecond)
	}
	current, e := runtime.LobbyState(ctx, people[0].Token)
	if e != nil || current.MatchID != newMatch.MatchID || current.Room.ID != newMatch.Room.ID {
		t.Fatalf("old finalize overwrote new participation: %+v/%v", current, e)
	}
	if current.Profile.Snapshot.Energy.Units != 34 {
		t.Fatalf("expected two paid entries, got %+v", current.Profile.Snapshot.Energy)
	}
}
