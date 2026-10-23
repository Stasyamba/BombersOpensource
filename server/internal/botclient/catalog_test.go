package botclient

import (
	"bytes"
	"encoding/json"
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/google/uuid"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestOrdinaryCatalogAssignmentRenewalAndRestart(t *testing.T) {
	if _, err := NewOfflineController("profile", "match", botcontrol.BehaviorCatalog, "nickname"); err == nil {
		t.Fatal("legacy constructor accepted catalog marker without binding")
	}
	c, err := botbehavior.LoadOrdinaryCatalog("../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	for slot := 1; slot <= 3; slot++ {
		t.Run(string(rune('0'+slot)), func(t *testing.T) {
			binding, _ := c.Binding(slot, false)
			now := time.Now()
			a := botcontrol.Assignment{ID: uuid.NewString(), Generation: 1, ProfileID: uuid.NewString(), RoomID: uuid.NewString(), SearchID: uuid.NewString(), MatchID: uuid.NewString(), NotBefore: now.Add(-time.Second), Deadline: now.Add(8 * time.Second), LeaseUntil: now.Add(10 * time.Second), Ticket: "ticket", Behavior: botcontrol.BehaviorCatalog, Catalog: &binding}
			request := func(s *Service, a botcontrol.Assignment) int {
				t.Helper()
				raw, _ := json.Marshal(a)
				r := httptest.NewRequest(http.MethodPut, "/assignments/"+a.ID, bytes.NewReader(raw))
				r.Header.Set("Authorization", "Bearer control")
				w := httptest.NewRecorder()
				s.Handler().ServeHTTP(w, r)
				return w.Code
			}
			newService := func(catalog *botbehavior.OrdinaryCatalog) *Service {
				t.Helper()
				s, err := New(Config{GameBaseURL: "http://127.0.0.1:1", ControlToken: "control", GameToken: "game", Capacity: 24, Catalog: catalog})
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			s := newService(c)
			if got := request(s, a); got != 202 {
				t.Fatal(got)
			}
			s.mu.Lock()
			worker := s.active[a.ID]
			s.mu.Unlock()
			id, err := worker.previewFacts.InstalledModelID()
			if err != nil || id != binding.ModelID {
				t.Fatal(id, err)
			}
			renew := a
			renew.LeaseUntil = now.Add(20 * time.Second)
			if got := request(s, renew); got != 202 {
				t.Fatal("renew", got)
			}
			s.mu.Lock()
			same := s.active[a.ID] == worker
			s.mu.Unlock()
			if !same {
				t.Fatal("renew replaced controller")
			}
			bad := a
			other, _ := c.Binding(slot%3+1, false)
			bad.Catalog = &other
			if got := request(s, bad); got != 409 {
				t.Fatal("model swap", got)
			}
			missing := a
			missing.Catalog = nil
			if got := request(s, missing); got != 409 {
				t.Fatal("missing mode", got)
			}
			for _, mutate := range []func(*botcontrol.Assignment){func(x *botcontrol.Assignment) { x.SearchID = uuid.NewString() }, func(x *botcontrol.Assignment) { x.NotBefore = x.NotBefore.Add(time.Millisecond) }, func(x *botcontrol.Assignment) { x.Reason = "changed" }, func(x *botcontrol.Assignment) {
				x.PostMatchPurchase = &botcontrol.Purchase{OperationID: uuid.NewString(), Kind: "item", Code: "mine", ExpectedPriceGold: 1}
			}} {
				changed := a
				mutate(&changed)
				if got := request(s, changed); got != 409 {
					t.Fatal("immutable assignment mutation", got)
				}
			}
			s.Close()
			s = newService(c)
			if got := request(s, renew); got != 202 {
				t.Fatal("restart", got)
			}
			s.Close()
			s = newService(nil)
			if got := request(s, missing); got != 409 {
				t.Fatal("disabled catalog request without binding", got)
			}
			if got := request(s, a); got != 409 {
				t.Fatal("config mismatch", got)
			}
			s.Close()
		})
	}
}

func TestOrdinaryShutdownPreservesAssignmentButCancelAndExpiryForfeit(t *testing.T) {
	c, err := botbehavior.LoadOrdinaryCatalog("../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"shutdown", "cancel", "expiry", "legacy-shutdown"} {
		t.Run(mode, func(t *testing.T) {
			admitted := make(chan struct{}, 1)
			var forfeits atomic.Int32
			game := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/internal/bots/admit":
					w.WriteHeader(200)
				case "/api/state":
					select {
					case admitted <- struct{}{}:
					default:
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"phase":"searching","room":{"id":"room"}}`))
				case "/api/rooms/leave":
					forfeits.Add(1)
					w.WriteHeader(200)
				default:
					w.WriteHeader(404)
				}
			}))
			defer game.Close()
			config := Config{GameBaseURL: game.URL, ControlToken: "control", GameToken: "game", Capacity: 24, Catalog: c}
			binding, _ := c.Binding(2, false)
			now := time.Now()
			a := botcontrol.Assignment{ID: uuid.NewString(), Generation: 1, ProfileID: uuid.NewString(), RoomID: uuid.NewString(), SearchID: uuid.NewString(), MatchID: uuid.NewString(), NotBefore: now.Add(-time.Second), Deadline: now.Add(8 * time.Second), LeaseUntil: now.Add(10 * time.Second), Ticket: "ticket", Behavior: botcontrol.BehaviorCatalog, Catalog: &binding}
			if mode == "legacy-shutdown" {
				config.Catalog = nil
				a.Catalog = nil
				a.Behavior = botcontrol.BehaviorGreedyV1
			}
			s, err := New(config)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			raw, _ := json.Marshal(a)
			r := httptest.NewRequest(http.MethodPut, "/assignments/"+a.ID, bytes.NewReader(raw))
			r.Header.Set("Authorization", "Bearer control")
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			if w.Code != 202 {
				t.Fatal(w.Code)
			}
			select {
			case <-admitted:
			case <-time.After(3 * time.Second):
				t.Fatal("never admitted")
			}
			switch mode {
			case "shutdown", "legacy-shutdown":
				s.Close()
			case "cancel":
				r := httptest.NewRequest(http.MethodDelete, "/assignments/"+a.ID, nil)
				r.Header.Set("Authorization", "Bearer control")
				s.Handler().ServeHTTP(httptest.NewRecorder(), r)
			case "expiry":
				s.mu.Lock()
				s.active[a.ID].leaseUntil.Store(0)
				s.mu.Unlock()
			}
			if mode == "shutdown" {
				if forfeits.Load() != 0 {
					t.Fatal("service shutdown forfeited game assignment")
				}
				return
			}
			deadline := time.Now().Add(2 * time.Second)
			for forfeits.Load() == 0 && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			if forfeits.Load() != 1 {
				t.Fatal("explicit cancel/expiry/legacy cleanup lost", forfeits.Load())
			}
		})
	}
}

func TestOrdinaryDelayedDynamiteHasNoSafeWindow(t *testing.T) {
	c, err := botbehavior.LoadOrdinaryCatalog("../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	for slot := 1; slot <= 3; slot++ {
		for _, upgrade := range []int{0, 3} {
			for _, deliveryAt := range []int64{2000000, 2100000, 2400000, 2800000} {
				binding, _ := c.Binding(slot, false)
				facts, _ := c.Resolve(binding)
				control := newPlayControl(botcontrol.Assignment{ProfileID: "self", MatchID: "match", Behavior: botcontrol.BehaviorCatalog, Catalog: &binding})
				control.previewFacts = &facts
				// The public frame has no fuse timestamps. It is received late at the
				// worst2.8s envelope phase; AtUS remains the actual old snapshot time.
				frame := PublicFrame{MatchID: "match", AtUS: 1, Sequence: 1, ServerEpochID: "epoch"}
				frame.Players = []PublicPlayer{{Name: "self", Character: "joe", X: 6, Y: 1, Alive: true, Health: 15, MaxHealth: 15, Speed: 2500, Charges: 1, OrdinaryPowerCells: 1 + upgrade}}
				frame.Bombs = []PublicBomb{{X: 1, Y: 1, Kind: "dynamite", Owner: "other"}}
				for y := 0; y < 11; y++ {
					for x := 0; x < 17; x++ {
						frame.Tiles = append(frame.Tiles, PublicTile{X: x, Y: y, Kind: "floor"})
					}
				}
				_, decided, urgent := control.onSnapshot(frame, time.UnixMicro(deliveryAt), "self")
				if control.compatibilityError != nil || !decided || !urgent {
					t.Fatal("delayed old dynamite frame became safe", slot, upgrade, deliveryAt, control.compatibilityError)
				}
			}
		}
	}
}
