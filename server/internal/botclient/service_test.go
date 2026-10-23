package botclient

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/google/uuid"
)

func TestAssignmentControlAuthorizationFencingAndCapacity(t *testing.T) {
	service, err := New(Config{GameBaseURL: "http://127.0.0.1:1", ControlToken: "control-secret", GameToken: "game-secret", Capacity: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	now := time.Now()
	assignment := botcontrol.Assignment{ID: uuid.NewString(), Generation: 1, ProfileID: uuid.NewString(), RoomID: uuid.NewString(), SearchID: uuid.NewString(), MatchID: uuid.NewString(), NotBefore: now.Add(-time.Second), Deadline: now.Add(8 * time.Second), LeaseUntil: now.Add(10 * time.Second), Behavior: botcontrol.BehaviorGreedyV1, Ticket: "ticket"}
	request := func(method, id, authorization string, value any) int {
		t.Helper()
		var body []byte
		if value != nil {
			var err error
			body, err = json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, "/assignments/"+id, bytes.NewReader(body))
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		response := httptest.NewRecorder()
		service.Handler().ServeHTTP(response, req)
		return response.Code
	}
	if got := request(http.MethodPut, assignment.ID, "", assignment); got != http.StatusForbidden {
		t.Fatalf("missing token=%d", got)
	}
	if got := request(http.MethodPut, assignment.ID, "Bearer wrong", assignment); got != http.StatusForbidden {
		t.Fatalf("wrong token=%d", got)
	}
	unsupported := assignment
	unsupported.Behavior = "hard"
	if got := request(http.MethodPut, assignment.ID, "Bearer control-secret", unsupported); got != http.StatusBadRequest {
		t.Fatalf("unsupported behavior=%d", got)
	}
	expired := assignment
	expired.Deadline = now.Add(-time.Second)
	if got := request(http.MethodPut, assignment.ID, "Bearer control-secret", expired); got != http.StatusBadRequest {
		t.Fatalf("expired assignment=%d", got)
	}
	if got := request(http.MethodPut, assignment.ID, "Bearer control-secret", assignment); got != http.StatusAccepted {
		t.Fatalf("valid assignment=%d", got)
	}
	if got := request(http.MethodPut, assignment.ID, "Bearer control-secret", assignment); got != http.StatusAccepted {
		t.Fatalf("duplicate assignment=%d", got)
	}
	renewed := assignment
	renewed.LeaseUntil = now.Add(20 * time.Second)
	if got := request(http.MethodPut, assignment.ID, "Bearer control-secret", renewed); got != http.StatusAccepted {
		t.Fatalf("lease renewal=%d", got)
	}
	service.mu.Lock()
	active := service.active[assignment.ID]
	count := len(service.active)
	service.mu.Unlock()
	if count != 1 || active == nil {
		t.Fatalf("duplicate worker or missing active assignment: count=%d", count)
	}
	if active.leaseUntil.Load() != renewed.LeaseUntil.UnixNano() {
		t.Fatalf("lease=%d want=%d", active.leaseUntil.Load(), renewed.LeaseUntil.UnixNano())
	}
	conflicting := assignment
	conflicting.Ticket = "another-ticket"
	if got := request(http.MethodPut, assignment.ID, "Bearer control-secret", conflicting); got != http.StatusConflict {
		t.Fatalf("conflicting assignment=%d", got)
	}
	second := assignment
	second.ID = uuid.NewString()
	second.ProfileID = uuid.NewString()
	if got := request(http.MethodPut, second.ID, "Bearer control-secret", second); got != http.StatusServiceUnavailable {
		t.Fatalf("capacity refusal=%d", got)
	}
	if got := request(http.MethodDelete, assignment.ID, "Bearer control-secret", nil); got != http.StatusOK {
		t.Fatalf("cancel=%d", got)
	}
	if got := request(http.MethodPut, assignment.ID, "Bearer control-secret", assignment); got != http.StatusConflict {
		t.Fatalf("revoked replay=%d", got)
	}
}

func TestNewPlayControlUsesProfileAndMatchSeed(t *testing.T) {
	assignment := botcontrol.Assignment{ProfileID: "profile-a", MatchID: "match-a"}
	first := newPlayControl(assignment)
	if first.memory.RandomState == 0 || newPlayControl(assignment).memory.RandomState != first.memory.RandomState {
		t.Fatal("controller seed is not reproducible")
	}
	assignment.ProfileID = "profile-b"
	if newPlayControl(assignment).memory.RandomState == first.memory.RandomState {
		t.Fatal("profiles shared a PRNG stream")
	}
	assignment.ProfileID, assignment.MatchID = "profile-a", "match-b"
	if newPlayControl(assignment).memory.RandomState == first.memory.RandomState {
		t.Fatal("matches shared a PRNG stream")
	}
}
