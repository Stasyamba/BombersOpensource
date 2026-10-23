package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// The service and its prepared router are published and replaced together.
type runningApp struct {
	service interface {
		Close()
		Health() error
	}
	handler http.Handler
}

// Recovery construction and shutdown share one publication lock. Shutdown
// cancels construction, rejects any late result, and joins its cleanup.
type supervisor struct {
	mu             sync.RWMutex
	app            *runningApp
	closed         bool
	recovering     bool
	newApp         func(context.Context) (*runningApp, error)
	recoveryCancel context.CancelFunc
	recovery       sync.WaitGroup
	closeOnce      sync.Once
}

// create uses its context for construction; the returned service owns the
// running generation's lifetime until Close.
func startSupervisor(ctx context.Context, create func(context.Context) (*runningApp, error)) (*supervisor, error) {
	app, err := create(ctx)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		app.service.Close()
		return nil, err
	}
	return &supervisor{app: app, newApp: create}, nil
}

func (s *supervisor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.RLock()
	app := s.app
	s.mu.RUnlock()
	if app == nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": "Сервер восстанавливает соединение с игрой."})
		return
	}
	app.handler.ServeHTTP(w, r)
}

func (s *supervisor) close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		app, cancel := s.app, s.recoveryCancel
		s.app = nil
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if app != nil {
			app.service.Close()
		}
		s.recovery.Wait()
	})
}

func (s *supervisor) recover(ctx context.Context) {
	s.mu.Lock()
	old := s.app
	if s.closed || s.recovering || old == nil || old.service.Health() == nil {
		s.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	s.recovering = true
	s.recoveryCancel = cancel
	// Add under the publication lock, before close can begin waiting.
	s.recovery.Add(1)
	s.app = nil
	s.mu.Unlock()
	defer s.recovery.Done()
	defer cancel()
	defer func() {
		s.mu.Lock()
		s.recoveryCancel = nil
		s.recovering = false
		s.mu.Unlock()
	}()
	old.service.Close()
	for ctx.Err() == nil {
		app, err := s.newApp(ctx)
		if err == nil {
			s.mu.Lock()
			publish := !s.closed && ctx.Err() == nil
			if publish {
				s.app = app
			}
			s.mu.Unlock()
			if !publish {
				app.service.Close()
			}
			return
		}
		timer := time.NewTimer(250 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
