package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"
)

func serveHTTP(ctx context.Context, server *http.Server, listener net.Listener, app *supervisor) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				app.recover(ctx)
			}
		}
	}()
	shutdownDone := make(chan error, 1)
	go func() {
		<-ctx.Done()
		grace, stop := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer stop()
		err := server.Shutdown(grace)
		if err != nil {
			// A deadline is a shutdown failure, not a successful drain. Closing
			// remaining HTTP connections cancels their request contexts.
			err = errors.Join(err, server.Close())
		}
		shutdownDone <- err
	}()

	err := server.Serve(listener)
	// Serve also returns on unexpected accept errors. Both background owners
	// must exit on that path, and main must run its remaining deferred cleanup.
	cancel()
	shutdownErr := <-shutdownDone
	app.close()
	<-monitorDone
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return errors.Join(err, shutdownErr)
}
