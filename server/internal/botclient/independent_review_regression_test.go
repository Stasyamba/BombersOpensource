package botclient

import (
	"bytes"
	"encoding/json"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestIndependentReviewExpiredAdmittedLease(t *testing.T) {
	var polls atomic.Int32
	game := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/bots/admit" {
			w.WriteHeader(200)
			return
		}
		polls.Add(1)
		w.WriteHeader(401)
	}))
	defer game.Close()
	s, err := New(Config{GameBaseURL: game.URL, ControlToken: "control", GameToken: "game", Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	a := botcontrol.Assignment{ID: uuid.NewString(), Generation: 1, ProfileID: uuid.NewString(), RoomID: uuid.NewString(), MatchID: uuid.NewString(), SearchID: uuid.NewString(), NotBefore: now.Add(-time.Second), Deadline: now.Add(time.Second), LeaseUntil: now.Add(400 * time.Millisecond), Behavior: botcontrol.BehaviorGreedyV1, Ticket: "ticket"}
	raw, _ := json.Marshal(a)
	req := httptest.NewRequest("PUT", "/assignments/"+a.ID, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer control")
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, req)
	if rec.Code != 202 {
		t.Fatal(rec.Code)
	}
	time.Sleep(1300 * time.Millisecond)
	s.mu.Lock()
	active := len(s.active)
	held := s.byProfile[a.ProfileID]
	s.mu.Unlock()
	t.Logf("state401_polls=%d active_after_expiry=%d profile_still_held=%v", polls.Load(), active, held != "")
	if active != 0 || held != "" {
		t.Error("expired admitted worker must exit and release capacity")
	}
}
