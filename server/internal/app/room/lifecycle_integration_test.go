//go:build integration

package room

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestIntegrationLifecycle_CloseWaitsForRegisteredWorker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)

	started := make(chan struct{})
	release := make(chan struct{})
	var releaseOnce sync.Once
	t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
	app.mu.Lock()
	app.startLifecycleLocked(func() {
		close(started)
		<-release
	})
	app.mu.Unlock()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("registered lifecycle worker did not start")
	}

	closed := make(chan struct{})
	go func() {
		app.Close()
		close(closed)
	}()
	select {
	case <-app.done:
	case <-time.After(time.Second):
		t.Fatal("Close did not begin shutdown")
	}
	select {
	case <-closed:
		t.Fatal("Close returned before the registered worker completed")
	case <-time.After(100 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(release) })
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not return after the registered worker completed")
	}
}
