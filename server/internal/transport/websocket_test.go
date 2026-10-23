package transport

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestSocketGracefulCloseDeliversTerminalCodeAndJoins(t *testing.T) {
	serverDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(serverDone)
		socket, err := AcceptWebSocket(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Error(err)
			return
		}
		socket.CloseGracefully(websocket.StatusGoingAway, "generation stopped")
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func(close func() error) { _ = close() }(client.CloseNow)
	_, _, err = client.Read(ctx)
	if got := websocket.CloseStatus(err); got != websocket.StatusGoingAway {
		t.Fatalf("close status=%d err=%v", got, err)
	}
	select {
	case <-serverDone:
	case <-ctx.Done():
		t.Fatal("graceful closer did not join")
	}
}

func TestSocketAbortClosesHijackedPeer(t *testing.T) {
	ready := make(chan *Socket, 1)
	serverDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(serverDone)
		socket, err := AcceptWebSocket(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Error(err)
			return
		}
		ready <- socket
		if _, _, err := socket.Read(context.Background()); err == nil {
			t.Error("raw transport abort did not unblock server read")
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func(close func() error) { _ = close() }(client.CloseNow)
	socket := <-ready
	socket.AbortAndJoin()
	if _, _, err := client.Read(ctx); err == nil {
		t.Fatal("peer remained readable after raw transport abort")
	}
	select {
	case <-serverDone:
	case <-ctx.Done():
		t.Fatal("handler did not leave after raw transport abort")
	}
}

func TestSocketRegistryClosesAndJoinsEveryUpgrade(t *testing.T) {
	registry := NewSocketRegistry()
	ready := make(chan struct{})
	serverDone := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(serverDone)
		socket, err := AcceptWebSocket(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			t.Error(err)
			return
		}
		lease, err := registry.Register(socket)
		if err != nil {
			t.Error(err)
			return
		}
		defer lease.Done()
		close(ready)
		if _, _, err := socket.Read(context.Background()); err == nil {
			t.Error("registry close did not unblock upgraded socket")
		}
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), CloseHandshakeBudget+3*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func(close func() error) { _ = close() }(client.CloseNow)
	<-ready
	registry.CloseAndJoin()
	select {
	case <-serverDone:
	case <-ctx.Done():
		t.Fatal("registry returned before upgraded handler joined")
	}
}
