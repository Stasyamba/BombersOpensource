// Package botclient owns external protocol clients for game-issued bot assignments.
package botclient

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/legacybotbehavior"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

type Config struct {
	GameBaseURL, ControlToken, GameToken string
	Capacity                             int
	PreviewServerBuild                   string
	PrivateRoleQA                        bool
	Catalog                              *botbehavior.OrdinaryCatalog
}
type Service struct {
	config    Config
	mu        sync.Mutex
	active    map[string]*worker
	byProfile map[string]string
	revoked   map[string]struct{}
	closed    bool
	workers   sync.WaitGroup
}
type worker struct {
	assignment   botcontrol.Assignment
	cancel       context.CancelFunc
	leaseUntil   atomic.Int64
	terminal     atomic.Bool
	previewFacts *botbehavior.PreviewFacts
}

func (w *worker) expired() bool {
	if w.terminal.Load() {
		return true
	}
	if time.Now().UnixNano() >= w.leaseUntil.Load() {
		w.terminal.Store(true)
		return true
	}
	return false
}

func New(config Config) (*Service, error) {
	if config.PrivateRoleQA && (!botcontrol.ResearchRolesAvailable() || config.PreviewServerBuild == "") {
		return nil, botcontrol.ErrPreviewIncompatible
	}
	u, err := url.Parse(config.GameBaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("invalid game URL")
	}
	if config.ControlToken == "" || config.GameToken == "" || config.Capacity < 1 || config.Capacity > 128 {
		return nil, errors.New("invalid bot service credentials or capacity")
	}
	return &Service{config: config, active: map[string]*worker{}, byProfile: map[string]string{}, revoked: map[string]struct{}{}}, nil
}

func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.HandleFunc("PUT /assignments/{id}", s.assign)
	mux.HandleFunc("DELETE /assignments/{id}", s.cancel)
	return mux
}

func (s *Service) authorized(r *http.Request) bool {
	header := r.Header.Get("Authorization")
	if !strings.HasPrefix(header, "Bearer ") {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(header, "Bearer ")), []byte(s.config.ControlToken)) == 1
}

func (s *Service) assign(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	var assignment botcontrol.Assignment
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&assignment) != nil || decoder.Decode(&struct{}{}) != io.EOF || assignment.ID != r.PathValue("id") || uuid.Validate(assignment.ID) != nil || uuid.Validate(assignment.ProfileID) != nil || uuid.Validate(assignment.RoomID) != nil || uuid.Validate(assignment.MatchID) != nil || assignment.Generation < 1 || assignment.Ticket == "" || !botcontrol.SupportedBehavior(assignment.Behavior) || assignment.NotBefore.IsZero() || !assignment.Deadline.After(assignment.NotBefore) || time.Now().After(assignment.Deadline) || !assignment.LeaseUntil.After(time.Now()) || assignment.LeaseUntil.After(time.Now().Add(30*time.Second)) || assignment.PostMatchPurchase != nil && (uuid.Validate(assignment.PostMatchPurchase.OperationID) != nil || assignment.PostMatchPurchase.Kind != "item" || assignment.PostMatchPurchase.Code == "") {
		http.Error(w, "invalid assignment", http.StatusBadRequest)
		return
	}
	var previewFacts *botbehavior.PreviewFacts
	if assignment.Behavior == botcontrol.BehaviorCatalog || assignment.Catalog != nil || s.config.Catalog != nil {
		if assignment.Catalog == nil || assignment.Preview != nil || !botcontrol.CatalogBehavior(assignment.Behavior, *assignment.Catalog) {
			http.Error(w, "catalog mode mismatch", http.StatusConflict)
			return
		}
		facts, err := s.config.Catalog.Resolve(*assignment.Catalog)
		actual, idErr := facts.InstalledModelID()
		safety, safetyErr := facts.InstalledSafetyVersion()
		if err != nil || idErr != nil || safetyErr != nil || actual != assignment.Catalog.ModelID || safety != assignment.Catalog.Safety {
			http.Error(w, "catalog model mismatch", http.StatusConflict)
			return
		}
		previewFacts = &facts
	} else if botcontrol.PreviewBehavior(assignment.Behavior) {
		s.mu.Lock()
		_, failed := s.revoked[assignment.ID]
		s.mu.Unlock()
		if failed {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]string{"code": "preview_failed"})
			return
		}
		facts, err := s.observePreview(r.Context(), &http.Client{Timeout: 3 * time.Second}, assignment.Behavior, assignment.Preview)
		if err != nil {
			log.Printf("bot assignment %s preview binding failed: %v", assignment.ID, err)
			w.Header().Set("Content-Type", "application/json")
			if errors.Is(err, botcontrol.ErrPreviewUnavailable) {
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(map[string]string{"code": "preview_unavailable"})
			} else {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]string{"code": "preview_incompatible"})
			}
			return
		}
		previewFacts = &facts
	} else if assignment.Preview != nil {
		http.Error(w, "unexpected preview binding", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		http.Error(w, "stopped", http.StatusServiceUnavailable)
		return
	}
	if _, done := s.revoked[assignment.ID]; done {
		s.mu.Unlock()
		http.Error(w, "stale assignment", http.StatusConflict)
		return
	}
	if existing := s.active[assignment.ID]; existing != nil {
		same := sameAssignmentConfig(existing.assignment, assignment) && existing.assignment.ProfileID == assignment.ProfileID && existing.assignment.RoomID == assignment.RoomID && existing.assignment.Generation == assignment.Generation && subtle.ConstantTimeCompare([]byte(existing.assignment.Ticket), []byte(assignment.Ticket)) == 1
		if same && existing.expired() {
			existing.cancel()
			s.mu.Unlock()
			http.Error(w, "expired assignment", http.StatusConflict)
			return
		}
		if same {
			existing.leaseUntil.Store(assignment.LeaseUntil.UnixNano())
		}
		s.mu.Unlock()
		if !same {
			http.Error(w, "conflicting assignment", http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusAccepted)
		return
	}
	if len(s.active) >= s.config.Capacity || s.byProfile[assignment.ProfileID] != "" {
		s.mu.Unlock()
		http.Error(w, "capacity exhausted", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	wk := &worker{assignment: assignment, cancel: cancel, previewFacts: previewFacts}
	wk.leaseUntil.Store(assignment.LeaseUntil.UnixNano())
	s.active[assignment.ID] = wk
	s.byProfile[assignment.ProfileID] = assignment.ID
	s.workers.Add(1)
	s.mu.Unlock()
	go func() {
		defer s.workers.Done()
		s.run(ctx, wk)
		wk.terminal.Store(true)
		s.mu.Lock()
		delete(s.active, assignment.ID)
		if s.byProfile[assignment.ProfileID] == assignment.ID {
			delete(s.byProfile, assignment.ProfileID)
		}
		s.mu.Unlock()
	}()
	w.WriteHeader(http.StatusAccepted)
}

func sameAssignmentConfig(a, b botcontrol.Assignment) bool {
	if a.SearchID != b.SearchID || !a.NotBefore.Equal(b.NotBefore) || a.Reason != b.Reason || (a.PostMatchPurchase == nil) != (b.PostMatchPurchase == nil) || a.PostMatchPurchase != nil && *a.PostMatchPurchase != *b.PostMatchPurchase {
		return false
	}
	if (a.Catalog == nil) != (b.Catalog == nil) || a.Catalog != nil && *a.Catalog != *b.Catalog || a.Behavior != b.Behavior || a.MatchID != b.MatchID || (a.Preview == nil) != (b.Preview == nil) {
		return false
	}
	return a.Preview == nil || *a.Preview == *b.Preview
}

func (s *Service) cancel(w http.ResponseWriter, r *http.Request) {
	if !s.authorized(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	s.mu.Lock()
	s.revoked[r.PathValue("id")] = struct{}{}
	existing := s.active[r.PathValue("id")]
	if existing != nil {
		existing.terminal.Store(true)
		existing.cancel()
	}
	s.mu.Unlock()
	w.WriteHeader(http.StatusOK)
}

func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	for _, w := range s.active {
		w.terminal.Store(true)
		w.cancel()
	}
	s.mu.Unlock()
	s.workers.Wait()
}

type gameState struct {
	Phase   string `json:"phase"`
	Profile struct {
		Nickname string `json:"nickname"`
	} `json:"profile"`
	Room *struct {
		ID string `json:"id"`
	} `json:"room"`
	LastResult *struct {
		MatchID string `json:"match_id"`
		State   string `json:"state"`
	} `json:"last_result"`
}

func (s *Service) run(ctx context.Context, worker *worker) {
	a := worker.assignment
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 3 * time.Second}
	admitted := false
	for !admitted && time.Now().Before(a.Deadline) {
		if ctx.Err() != nil || worker.expired() {
			return
		}
		callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := s.admit(callCtx, client, a)
		cancel()
		if err == nil {
			admitted = true
			log.Printf("bot assignment %s profile %s admitted to room %s", a.ID, a.ProfileID, a.RoomID)
			break
		}
		if errors.Is(err, botcontrol.ErrPreviewIncompatible) {
			log.Printf("bot assignment %s preview rejected before join/reserve", a.ID)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(250 * time.Millisecond):
		}
	}
	if !admitted {
		log.Printf("bot assignment %s admission expired", a.ID)
		return
	}
	defer func() {
		// Ordinary assignments belong to the game. A service shutdown must
		// leave them available for re-delivery after restart, not forfeit them.
		s.mu.Lock()
		preserve := a.Catalog != nil && s.closed
		s.mu.Unlock()
		if preserve {
			return
		}
		if ctx.Err() != nil || worker.expired() {
			background, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			_ = s.call(background, client, http.MethodPost, "/api/rooms/leave", map[string]bool{"forfeit": true}, nil, "")
		}
	}()
	control := newPlayControl(a)
	control.previewFacts = worker.previewFacts
	if a.Catalog != nil {
		actual, err := control.previewFacts.InstalledModelID()
		if err != nil || actual != a.Catalog.ModelID {
			return
		}
		log.Printf("bot catalog activated assignment=%s variant=%s requested=%s actual=%s catalog=%s facts=%s", a.ID, a.Catalog.Variant, a.Catalog.ModelID, actual, a.Catalog.Catalog, a.Catalog.LiveFacts)
	}
	terminal := false
	for {
		if ctx.Err() != nil || worker.expired() {
			return
		}
		var state gameState
		if err := s.call(ctx, client, http.MethodGet, "/api/state", nil, &state, ""); err == nil {
			if state.Phase == "playing" && state.Profile.Nickname != "" && !terminal {
				log.Printf("bot assignment %s connecting to match", a.ID)
				terminal = s.play(ctx, client, state.Profile.Nickname, control, worker)
				if control.compatibilityError != nil {
					cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
					cleanupErr := s.call(cleanupCtx, client, http.MethodPost, "/api/rooms/leave", map[string]bool{"forfeit": true}, nil, "")
					cleanupCancel()
					s.mu.Lock()
					s.revoked[a.ID] = struct{}{}
					s.mu.Unlock()
					if cleanupErr == nil {
						log.Printf("bot assignment %s preview infrastructure failure; forfeited: %v", a.ID, control.compatibilityError)
					} else {
						log.Printf("bot assignment %s preview infrastructure failure; forfeit unavailable: %v", a.ID, cleanupErr)
					}
					return
				}
				if !terminal {
					log.Printf("bot assignment %s socket ended; reconnecting", a.ID)
				}
			}
			if state.Room == nil {
				if a.PostMatchPurchase != nil && state.LastResult != nil && state.LastResult.MatchID == a.MatchID && state.LastResult.State == "finished" {
					purchaseCtx, purchaseCancel := context.WithTimeout(ctx, 3*time.Second)
					err := s.call(purchaseCtx, client, http.MethodPost, "/api/purchase", a.PostMatchPurchase, nil, "")
					purchaseCancel()
					if err != nil {
						log.Printf("bot assignment %s ordinary purchase unavailable: %v", a.ID, err)
					}
					for attempt := 0; attempt < 3; attempt++ {
						completeCtx, completeCancel := context.WithTimeout(ctx, 2*time.Second)
						completeErr := s.call(completeCtx, client, http.MethodPost, "/internal/bots/complete", map[string]string{"assignment_id": a.ID, "ticket": a.Ticket}, nil, s.config.GameToken)
						completeCancel()
						if completeErr == nil {
							break
						}
						if attempt == 2 {
							log.Printf("bot assignment %s completion unavailable: %v", a.ID, completeErr)
						}
						select {
						case <-ctx.Done():
							return
						case <-time.After(250 * time.Millisecond):
						}
					}
				}
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(300 * time.Millisecond):
		}
	}
}

func (s *Service) admit(ctx context.Context, client *http.Client, a botcontrol.Assignment) error {
	input := map[string]any{"assignment_id": a.ID, "ticket": a.Ticket}
	if a.Catalog != nil {
		input["catalog"] = a.Catalog
	} else if botcontrol.PreviewBehavior(a.Behavior) {
		if _, err := s.observePreview(ctx, client, a.Behavior, a.Preview); err != nil {
			return err
		}
		input["preview"] = a.Preview
	}
	return s.call(ctx, client, http.MethodPost, "/internal/bots/admit", input, nil, s.config.GameToken)
}

func (s *Service) observePreview(ctx context.Context, client *http.Client, behavior string, binding *botcontrol.PreviewBinding) (botbehavior.PreviewFacts, error) {
	if binding != nil && binding.SchemaVersion == 2 && !s.config.PrivateRoleQA {
		return botbehavior.PreviewFacts{}, botcontrol.ErrPreviewIncompatible
	}
	if binding == nil || !binding.ValidFor(behavior) || s.config.PreviewServerBuild == "" || binding.ServerBuild != s.config.PreviewServerBuild ||
		binding.RulesID != botbehavior.PreviewRulesID || binding.EngineContract != botbehavior.PreviewEngineContract {
		return botbehavior.PreviewFacts{}, botcontrol.ErrPreviewIncompatible
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.config.GameBaseURL, "/")+"/api/bot-preview", nil)
	if err != nil {
		return botbehavior.PreviewFacts{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return botbehavior.PreviewFacts{}, fmt.Errorf("%w: %v", botcontrol.ErrPreviewUnavailable, err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusRequestTimeout || response.StatusCode == http.StatusTooManyRequests || response.StatusCode >= 500 {
			return botbehavior.PreviewFacts{}, botcontrol.ErrPreviewUnavailable
		}
		return botbehavior.PreviewFacts{}, botcontrol.ErrPreviewIncompatible
	}
	limit := int64(4096)
	if binding.SchemaVersion == 2 {
		limit = 32768
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return botbehavior.PreviewFacts{}, fmt.Errorf("%w: %v", botcontrol.ErrPreviewUnavailable, err)
	}
	if int64(len(raw)) > limit {
		return botbehavior.PreviewFacts{}, botcontrol.ErrPreviewIncompatible
	}
	var descriptor botbehavior.PreviewDescriptor
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&descriptor) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return botbehavior.PreviewFacts{}, botcontrol.ErrPreviewIncompatible
	}
	if binding.SchemaVersion == 2 {
		registry, err := botbehavior.NewRolePreviewRegistryBound(descriptor, s.config.PreviewServerBuild, binding.PairAdmissionSHA)
		if err != nil {
			return botbehavior.PreviewFacts{}, botcontrol.ErrPreviewIncompatible
		}
		facts, err := registry.Resolve(*binding)
		if err != nil || verifyInstalledRole(facts, *binding) != nil {
			return botbehavior.PreviewFacts{}, botcontrol.ErrPreviewIncompatible
		}
		return facts, nil
	}
	registry, err := botbehavior.NewPreviewRegistry(descriptor, s.config.PreviewServerBuild)
	if err != nil {
		return botbehavior.PreviewFacts{}, botcontrol.ErrPreviewIncompatible
	}
	facts, err := registry.Resolve(binding.Policy, binding.UtilityVersion, binding.UtilityID)
	if err != nil {
		return botbehavior.PreviewFacts{}, botcontrol.ErrPreviewIncompatible
	}
	return facts, nil
}

func (s *Service) call(ctx context.Context, client *http.Client, method, path string, input, output any, token string) error {
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.config.GameBaseURL, "/")+path, body)
	if err != nil {
		return err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode/100 != 2 {
		var failure struct {
			Code string `json:"code"`
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&failure) == nil && failure.Code == "preview_incompatible" {
			return botcontrol.ErrPreviewIncompatible
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("game status %d", resp.StatusCode)
	}
	if output != nil {
		return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(output)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	return nil
}

type wireSnapshot = PublicFrame

type playControl struct {
	legacy               bool
	legacyMemory         legacybotbehavior.Memory
	preparedTrace        func(botbehavior.AdaptiveFrame)
	matchID              string
	preview              bool
	previewFacts         *botbehavior.PreviewFacts
	adaptiveMemory       botbehavior.AdaptiveMemory
	adaptiveDiagnostics  botbehavior.AdaptiveDiagnostics
	compatibilityError   error
	decide               func(botbehavior.Observation, botbehavior.Memory, botbehavior.Profile) (botbehavior.Intent, botbehavior.Memory)
	cursor               uint64
	memory               botbehavior.Memory
	profile              botbehavior.Profile
	profileID            string
	lastSequence         uint64
	lastAtUS             int64
	epoch                string
	previousDirection    string
	resetHeld            bool
	lastDecision         time.Time
	adaptiveDecisionHook func(botbehavior.AdaptiveFrame, botbehavior.AdaptiveMemory) botbehavior.AdaptiveResult
}

type botCommand struct {
	kind, direction, item string
	pressed               bool
	cursor                uint64
}

func (command botCommand) wire() map[string]any {
	switch command.kind {
	case "move":
		return map[string]any{"type": "move", "direction": command.direction, "pressed": command.pressed, "cursor": command.cursor}
	case "use_item":
		return map[string]any{"type": "use_item", "item": command.item, "cursor": command.cursor}
	default:
		return map[string]any{"type": command.kind, "cursor": command.cursor}
	}
}

func newPlayControl(assignment botcontrol.Assignment) *playControl {
	profile := botbehavior.BasicV1
	switch assignment.Behavior {
	case botcontrol.BehaviorStandardV1:
		profile = botbehavior.StandardV1
	case botcontrol.BehaviorAdvancedV1:
		profile = botbehavior.AdvancedV1
	}
	adaptiveMemory := botbehavior.NewAdaptiveMemory(assignment.ProfileID, assignment.MatchID)
	if assignment.Catalog != nil {
		adaptiveMemory = botbehavior.NewOrdinaryAdaptiveMemory(assignment.ProfileID, assignment.MatchID)
	}
	return &playControl{legacy: assignment.Catalog == nil && assignment.Behavior == botcontrol.BehaviorGreedyV1, legacyMemory: legacybotbehavior.NewMemory(assignment.ProfileID, assignment.MatchID), matchID: assignment.MatchID, preview: assignment.Catalog != nil || botcontrol.PreviewBehavior(assignment.Behavior),
		adaptiveMemory: adaptiveMemory,
		memory:         botbehavior.NewMemory(assignment.ProfileID, assignment.MatchID), profile: profile,
		profileID: assignment.ProfileID, resetHeld: true}
}

func (control *playControl) resetForConnection() {
	control.lastSequence, control.lastAtUS = 0, 0
	control.epoch = ""
	control.memory = botbehavior.ResetAfterRecovery(control.memory)
	control.adaptiveMemory = botbehavior.ResetAdaptiveMemory(control.adaptiveMemory)
	control.compatibilityError = nil
	control.previousDirection = ""
	control.resetHeld = true
	control.lastDecision = time.Time{}
}

// onSnapshot is shared by the live WebSocket client and the virtual league.
// Both see the same decoded public frame, cadence and cursor transitions.
func (control *playControl) onSnapshot(snapshot wireSnapshot, decisionAt time.Time, self string) ([]botCommand, bool, bool) {
	if snapshot.ServerEpochID != control.epoch {
		control.epoch = snapshot.ServerEpochID
		control.lastSequence, control.lastAtUS = 0, 0
		control.memory = botbehavior.ResetAfterRecovery(control.memory)
		control.adaptiveMemory = botbehavior.ResetAdaptiveMemory(control.adaptiveMemory)
		control.resetHeld = true
		control.lastDecision = time.Time{}
	}
	if (snapshot.Sequence <= control.lastSequence && control.lastSequence != 0) || snapshot.AtUS < control.lastAtUS {
		return nil, false, false
	}
	control.lastSequence, control.lastAtUS = snapshot.Sequence, snapshot.AtUS
	for _, player := range snapshot.Players {
		if player.Name != self {
			continue
		}
		control.cursor = max(control.cursor, player.Cursor, player.AppliedCursor)
		break
	}
	observation := observationFromSnapshot(snapshot, self, control.profileID)
	var adaptiveFrame botbehavior.AdaptiveFrame
	if control.preview {
		if snapshot.MatchID != control.matchID {
			control.compatibilityError = botbehavior.ErrPreviewCompatibility
			return nil, false, false
		}
		if control.previewFacts == nil {
			control.compatibilityError = botbehavior.ErrPreviewCompatibility
			return nil, false, false
		}
		var err error
		adaptiveFrame, err = control.previewFacts.PrepareAdaptive(observation)
		if err != nil {
			control.compatibilityError = err
			return nil, false, false
		}
	}
	if control.preview {
		control.adaptiveMemory = adaptiveFrame.ObservePublicFire(control.adaptiveMemory)
	}
	if control.preparedTrace != nil && control.preview {
		control.preparedTrace(adaptiveFrame)
	}
	commands := make([]botCommand, 0, 7)
	if control.resetHeld {
		for _, direction := range []string{"up", "right", "down", "left"} {
			control.cursor++
			commands = append(commands, botCommand{kind: "move", direction: direction, cursor: control.cursor})
		}
		control.resetHeld = false
		control.previousDirection = ""
	}
	if control.legacy {
		if !control.lastDecision.IsZero() && decisionAt.Sub(control.lastDecision) < 180*time.Millisecond {
			return commands, false, false
		}
		control.lastDecision = decisionAt
		next, decided, urgent := control.legacyDecision(snapshot, self)
		return append(commands, next...), decided, urgent
	}
	urgent := false
	if control.preview {
		urgent = adaptiveFrame.NeedsFreshDecision(control.adaptiveMemory)
	} else {
		urgent = botbehavior.Urgent(observation, control.memory)
	}
	if !control.lastDecision.IsZero() && decisionAt.Sub(control.lastDecision) < 180*time.Millisecond && !urgent {
		return commands, false, false
	}
	control.lastDecision = decisionAt
	var intent botbehavior.Intent
	if control.preview {
		var result botbehavior.AdaptiveResult
		if control.adaptiveDecisionHook == nil {
			result = adaptiveFrame.Decide(control.adaptiveMemory)
		} else {
			result = control.adaptiveDecisionHook(adaptiveFrame, control.adaptiveMemory)
		}
		intent, control.adaptiveMemory, control.adaptiveDiagnostics = result.Intent, result.Memory, result.Diagnostics
	} else {
		decide := control.decide
		if decide == nil {
			decide = botbehavior.DecideProfile
		}
		var next botbehavior.Memory
		intent, next = decide(observation, control.memory, control.profile)
		control.memory = next
	}
	if intent.Direction != control.previousDirection {
		if control.previousDirection != "" {
			control.cursor++
			commands = append(commands, botCommand{kind: "move", direction: control.previousDirection, cursor: control.cursor})
		}
		if intent.Direction != "" {
			control.cursor++
			commands = append(commands, botCommand{kind: "move", direction: intent.Direction, pressed: true, cursor: control.cursor})
		}
		control.previousDirection = intent.Direction
	}
	if intent.Bomb {
		control.cursor++
		commands = append(commands, botCommand{kind: "bomb", cursor: control.cursor})
	}
	if intent.Item != "" {
		control.cursor++
		commands = append(commands, botCommand{kind: "use_item", item: intent.Item, cursor: control.cursor})
	}
	return commands, true, urgent
}

func (s *Service) play(ctx context.Context, client *http.Client, self string, control *playControl, worker *worker) bool {
	if control.preview && worker.assignment.Catalog == nil {
		facts, err := s.observePreview(ctx, client, worker.assignment.Behavior, worker.assignment.Preview)
		if err != nil {
			if errors.Is(err, botcontrol.ErrPreviewUnavailable) {
				log.Printf("bot preview declaration temporarily unavailable before WS: %v", err)
				return false
			}
			log.Printf("bot preview infrastructure incompatibility before WS: %v", err)
			control.compatibilityError = botcontrol.ErrPreviewIncompatible
			return true
		}
		control.previewFacts = &facts
	}
	// A new connection starts from its own first authoritative frame. Sequence
	// numbers can restart after owner recovery; the retained strategy memory is
	// checked against that frame before any movement is resumed.
	control.resetForConnection()
	u, _ := url.Parse(s.config.GameBaseURL)
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = "/ws"
	options := &websocket.DialOptions{HTTPClient: client}
	if botcontrol.ResearchRolesAvailable() && os.Getenv("BOMBERS_PRIVATE_ROLE_QA") == "1" {
		options.HTTPHeader = http.Header{}
		options.HTTPHeader.Set("X-Bombers-QA-Actor", worker.assignment.ProfileID)
	}
	conn, _, err := websocket.Dial(ctx, u.String(), options)
	if err != nil {
		return false
	}
	defer func() { _ = conn.CloseNow() }()
	var roleCounters RoleCounters
	var observe func(RuntimeFrame, PlannedFrame, RuntimeTiming) error
	if worker.assignment.Preview != nil && worker.assignment.Preview.SchemaVersion == 2 {
		observe = func(_ RuntimeFrame, frame PlannedFrame, _ RuntimeTiming) error { roleCounters.Add(frame); return nil }
	}
	result := RunPublicConnection(ctx, conn, RuntimeOptions{
		Controller: func(RuntimeFrame) (*OfflineController, error) {
			return &OfflineController{control: control, self: self}, nil
		},
		LeaseExpired: worker.expired,
		Observe:      observe,
	})
	if worker.assignment.Preview != nil && worker.assignment.Preview.SchemaVersion == 2 {
		activation, activationErr := (&OfflineController{control: control, self: self}).ActivatedRole(*worker.assignment.Preview)
		if activationErr != nil {
			control.compatibilityError = botcontrol.ErrPreviewIncompatible
		} else {
			receipt := struct {
				ProfileID, AssignmentID, MatchID string
				Activation                       RoleActivation
				Counters                         RoleCounters
				Scope                            string
			}{worker.assignment.ProfileID, worker.assignment.ID, worker.assignment.MatchID, activation, roleCounters, "actual connection; aggregate repeated connections by same UUID/role; not strength"}
			if raw, err := json.Marshal(receipt); err == nil {
				log.Printf("ROLE_ACTIVATION_RECEIPT %s", raw)
			}
		}
	}
	if control.compatibilityError != nil {
		log.Printf("bot preview infrastructure incompatibility: %v", control.compatibilityError)
		return true
	}
	return result.Err == nil
}

func observationFromSnapshot(snapshot wireSnapshot, nickname, profileID string) botbehavior.Observation {
	o := botbehavior.Observation{Self: nickname, SelfProfileID: profileID, AtUS: snapshot.AtUS,
		SpiralStartsAtUS: snapshot.Spiral.StartsAtUS, SpiralActive: snapshot.Spiral.Active}
	// Exact-size public input copies remove repeated append growth. Keep nil for
	// empty collections, matching the former append-to-nil result. All arrays
	// remain owned by this observation; no scratch aliases escape across frames.
	if len(snapshot.Players) > 0 {
		o.Players = make([]botbehavior.Player, len(snapshot.Players))
	}
	for i, p := range snapshot.Players {
		o.Players[i] = botbehavior.Player{Name: p.Name, X: p.X, Y: p.Y, Alive: p.Alive, Held: append([]string(nil), p.Held...),
			Health: p.Health, MaxHealth: p.MaxHealth, Speed: p.Speed, Camouflage: p.Camouflage,
			Charges: p.Charges, OrdinaryPowerCells: p.OrdinaryPowerCells,
			Invulnerable: p.InvulnerableUntilUS > snapshot.AtUS, Character: p.Character}
	}
	if len(snapshot.Bombs) > 0 {
		o.Bombs = make([]botbehavior.Bomb, len(snapshot.Bombs))
	}
	for i, b := range snapshot.Bombs {
		o.Bombs[i] = botbehavior.Bomb{X: b.X, Y: b.Y, Kind: b.Kind, Owner: b.Owner}
	}
	if len(snapshot.Fires) > 0 {
		o.Fires = make([]botbehavior.Cell, len(snapshot.Fires))
	}
	for i, f := range snapshot.Fires {
		o.Fires[i] = botbehavior.Cell{X: f.X, Y: f.Y}
	}
	if len(snapshot.Tiles) > 0 {
		o.Tiles = make([]botbehavior.Tile, len(snapshot.Tiles))
	}
	for i, tile := range snapshot.Tiles {
		o.Tiles[i] = botbehavior.Tile{X: tile.X, Y: tile.Y, Kind: tile.Kind, Bonus: tile.Bonus}
	}
	if len(snapshot.Mines) > 0 {
		o.Mines = make([]botbehavior.Cell, len(snapshot.Mines))
	}
	for i, mine := range snapshot.Mines {
		o.Mines[i] = botbehavior.Cell{X: mine.X, Y: mine.Y}
	}
	if len(snapshot.Smoke) > 0 {
		o.Smoke = make([]botbehavior.Smoke, len(snapshot.Smoke))
	}
	for i, smoke := range snapshot.Smoke {
		o.Smoke[i] = botbehavior.Smoke{X: smoke.X, Y: smoke.Y, ExpiresAtUS: smoke.ExpiresAtUS}
	}
	if len(snapshot.Equipment.Items) > 0 {
		o.Items = make([]botbehavior.Item, len(snapshot.Equipment.Items))
	}
	for i, item := range snapshot.Equipment.Items {
		o.Items[i] = botbehavior.Item{Code: item.Code, Uses: item.Uses}
	}
	return o
}
