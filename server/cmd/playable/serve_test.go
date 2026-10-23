package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestServerShutdownDrainsRequestBeforeClosingGeneration(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = listener.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	service := &supervisorTestService{closeStarted: make(chan struct{})}
	app := &supervisor{app: testRunningApp(service)}
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		select {
		case <-release:
		case <-service.closeStarted:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})}
	defer func() { _ = server.Close() }()
	shutdownStarted := make(chan struct{})
	server.RegisterOnShutdown(func() { close(shutdownStarted) })
	served := make(chan error, 1)
	go func() { served <- serveHTTP(ctx, server, listener, app) }()
	client := &http.Client{Timeout: 5 * time.Second}
	type response struct {
		status int
		err    error
	}
	responded := make(chan response, 1)
	go func() {
		r, err := client.Get("http://" + listener.Addr().String() + "/")
		if err != nil {
			responded <- response{err: err}
			return
		}
		_, readErr := io.Copy(io.Discard, r.Body)
		closeErr := r.Body.Close()
		responded <- response{status: r.StatusCode, err: errors.Join(readErr, closeErr)}
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("HTTP request did not reach handler")
	}
	cancel()
	<-shutdownStarted
	select {
	case <-service.closeStarted:
		t.Fatal("generation closed while an admitted HTTP request was still running")
	case err := <-served:
		t.Fatalf("server returned before request drain: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	release <- struct{}{}
	result := <-responded
	if result.err != nil || result.status != http.StatusNoContent {
		t.Fatalf("admitted HTTP response=%d err=%v", result.status, result.err)
	}
	if err := <-served; err != nil {
		t.Fatal(err)
	}
	if service.closes != 1 {
		t.Fatalf("generation closed %d times", service.closes)
	}
}

func TestServerAcceptFailureStopsOwnersAndClosesGeneration(t *testing.T) {
	want := errors.New("controlled accept failure")
	listener := &failedListener{err: want}
	service := &supervisorTestService{}
	app := &supervisor{app: testRunningApp(service)}
	err := serveHTTP(t.Context(), &http.Server{}, listener, app)
	if !errors.Is(err, want) || service.closes != 1 || !listener.closed {
		t.Fatalf("err=%v closes=%d listener closed=%v", err, service.closes, listener.closed)
	}
}

type failedListener struct {
	err    error
	closed bool
}

func (l *failedListener) Accept() (net.Conn, error) { return nil, l.err }
func (l *failedListener) Close() error              { l.closed = true; return nil }
func (*failedListener) Addr() net.Addr              { return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)} }
