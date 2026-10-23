package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
)

type supervisorTestService struct {
	lost         bool
	closes       int
	closeStarted chan struct{}
	closeRelease <-chan struct{}
}

func (s *supervisorTestService) Health() error {
	if s.lost {
		return errors.New("ownership lost")
	}
	return nil
}
func (s *supervisorTestService) Close() {
	s.closes++
	if s.closeStarted != nil {
		close(s.closeStarted)
	}
	if s.closeRelease != nil {
		<-s.closeRelease
	}
}

func testRunningApp(service *supervisorTestService) *runningApp {
	return &runningApp{service: service, handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})}
}

func assertSupervisorStatus(t *testing.T, s *supervisor, want int) {
	t.Helper()
	r := httptest.NewRecorder()
	s.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/api/state", nil))
	if r.Code != want {
		t.Fatalf("response=%d, want %d", r.Code, want)
	}
}

func assertStillRunning(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
		t.Fatal("shutdown returned before owned cleanup completed")
	default:
	}
}

func TestSupervisorCloseJoinsRecoveryConstruction(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old := &supervisorTestService{lost: true}
		constructed := make(chan struct{})
		constructionStarted := make(chan context.Context, 1)
		lateClosed := make(chan struct{})
		t.Cleanup(func() {
			for _, ch := range []chan struct{}{constructed, lateClosed} {
				select {
				case <-ch:
				default:
					close(ch)
				}
			}
		})
		late := &supervisorTestService{closeStarted: make(chan struct{}), closeRelease: lateClosed}
		calls := 0
		s, err := startSupervisor(t.Context(), func(ctx context.Context) (*runningApp, error) {
			calls++
			if calls == 1 {
				return testRunningApp(old), nil
			}
			constructionStarted <- ctx
			<-constructed // A resource finishes construction despite cancellation.
			return testRunningApp(late), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		recovered := make(chan struct{})
		go func() { s.recover(t.Context()); close(recovered) }()
		constructionContext := <-constructionStarted
		closed := make(chan struct{})
		go func() { s.close(); close(closed) }()
		synctest.Wait()
		if constructionContext.Err() != context.Canceled {
			t.Fatal("shutdown did not cancel recovery construction")
		}
		assertStillRunning(t, closed)
		assertSupervisorStatus(t, s, http.StatusServiceUnavailable)
		close(constructed)
		<-late.closeStarted
		synctest.Wait()
		assertStillRunning(t, closed)
		assertSupervisorStatus(t, s, http.StatusServiceUnavailable)
		close(lateClosed)
		<-closed
		<-recovered
		s.recover(t.Context())
		s.close()
		if old.closes != 1 || late.closes != 1 || calls != 2 {
			t.Fatalf("old closes=%d late closes=%d constructions=%d", old.closes, late.closes, calls)
		}
		assertSupervisorStatus(t, s, http.StatusServiceUnavailable)
	})
}

func TestSupervisorConcurrentCloseJoinsPublishedGeneration(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		release := make(chan struct{})
		service := &supervisorTestService{closeStarted: make(chan struct{}), closeRelease: release}
		s, err := startSupervisor(t.Context(), func(context.Context) (*runningApp, error) {
			return testRunningApp(service), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		done := []chan struct{}{make(chan struct{}), make(chan struct{})}
		go func() { s.close(); close(done[0]) }()
		<-service.closeStarted
		synctest.Wait()
		assertStillRunning(t, done[0])
		assertSupervisorStatus(t, s, http.StatusServiceUnavailable)
		// A mutex wait in sync.Once is not a durable synctest block. Join the
		// concurrent caller directly after releasing the owned resource.
		go func() { s.close(); close(done[1]) }()
		close(release)
		for _, ch := range done {
			<-ch
		}
		if service.closes != 1 {
			t.Fatalf("published generation closed %d times", service.closes)
		}
	})
}

func TestSupervisorConcurrentRecoveryPublishesOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		old, replacement := &supervisorTestService{lost: true}, &supervisorTestService{}
		started, release := make(chan struct{}), make(chan struct{})
		calls := 0
		s, err := startSupervisor(t.Context(), func(context.Context) (*runningApp, error) {
			calls++
			if calls == 1 {
				return testRunningApp(old), nil
			}
			close(started)
			<-release
			return testRunningApp(replacement), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		defer s.close()
		for range 8 {
			go s.recover(t.Context())
		}
		<-started
		synctest.Wait()
		assertSupervisorStatus(t, s, http.StatusServiceUnavailable)
		close(release)
		synctest.Wait()
		assertSupervisorStatus(t, s, http.StatusNoContent)
		if calls != 2 || old.closes != 1 || replacement.closes != 0 {
			t.Fatalf("constructions=%d old closes=%d replacement closes=%d", calls, old.closes, replacement.closes)
		}
		s.close()
		if replacement.closes != 1 {
			t.Fatalf("replacement closed %d times", replacement.closes)
		}
	})
}

func TestSupervisorInitialCancellationClosesCreatedGeneration(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	service := &supervisorTestService{}
	s, err := startSupervisor(ctx, func(context.Context) (*runningApp, error) {
		cancel()
		return testRunningApp(service), nil
	})
	if s != nil || !errors.Is(err, context.Canceled) || service.closes != 1 {
		t.Fatalf("supervisor=%v err=%v closes=%d", s, err, service.closes)
	}
}
