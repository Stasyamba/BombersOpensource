package botcontrol

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestClientSendsAuthenticatedBoundedAssignmentAndCancellation(t *testing.T) {
	if _, err := NewClient("file:///tmp/bots", "secret"); err == nil {
		t.Fatal("accepted non-HTTP control endpoint")
	}
	if _, err := NewClient("http://127.0.0.1:1", ""); err == nil {
		t.Fatal("accepted missing control secret")
	}
	id := uuid.NewString()
	seen := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret" || r.URL.Path != "/assignments/"+id {
			t.Errorf("wrong control request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method == http.MethodPut {
			var a Assignment
			if err := json.NewDecoder(r.Body).Decode(&a); err != nil || a.ID != id || a.Behavior != BehaviorGreedyV1 {
				t.Errorf("wrong assignment payload: %+v err=%v", a, err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			seen <- "put"
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if r.Method == http.MethodDelete {
			seen <- "delete"
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	defer server.Close()
	client, err := NewClient(server.URL, "secret")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	a := Assignment{ID: id, Generation: 1, ProfileID: uuid.NewString(), RoomID: uuid.NewString(), SearchID: uuid.NewString(), MatchID: uuid.NewString(), NotBefore: now, Deadline: now.Add(8 * time.Second), LeaseUntil: now.Add(10 * time.Second), Behavior: BehaviorGreedyV1, Ticket: "ticket"}
	if err := client.Assign(context.Background(), a); err != nil {
		t.Fatal(err)
	}
	if err := client.Cancel(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if first, second := <-seen, <-seen; first != "put" || second != "delete" {
		t.Fatalf("control order %q,%q", first, second)
	}
}
