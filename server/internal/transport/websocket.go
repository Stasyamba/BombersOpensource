package transport

import (
	"bufio"
	"context"
	"errors"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// CloseHandshakeBudget bounds a terminal WebSocket handshake. coder/websocket
// uses five seconds to write the close frame and five more to await its peer.
// The transport owns the raw hijacked connection so the final close unblocks
// that library even when a peer never reads or answers.
const CloseHandshakeBudget = 11 * time.Second

// Socket is a transport-owned upgraded WebSocket. It intentionally exposes
// only frame I/O and the two lifecycle operations used by the application.
type Socket struct {
	connection *websocket.Conn
	raw        net.Conn
	abortOnce  sync.Once
}

// AcceptWebSocket upgrades a request and retains the raw hijacked connection.
// HTTP request deadlines are therefore untouched until a successful upgrade.
func AcceptWebSocket(w http.ResponseWriter, r *http.Request, options *websocket.AcceptOptions) (*Socket, error) {
	captured := &hijackCapture{ResponseWriter: w}
	connection, err := websocket.Accept(captured, r, options)
	if err != nil {
		return nil, err
	}
	return &Socket{connection: connection, raw: captured.connection}, nil
}

func (s *Socket) SetReadLimit(limit int64) { s.connection.SetReadLimit(limit) }

func (s *Socket) Read(ctx context.Context) (websocket.MessageType, []byte, error) {
	return s.connection.Read(ctx)
}

func (s *Socket) Write(ctx context.Context, kind websocket.MessageType, value []byte) error {
	return s.connection.Write(ctx, kind, value)
}

// Abort releases the owned raw connection immediately. It is safe to call
// while CloseGracefully is waiting: raw.Close makes its library waits return.
func (s *Socket) Abort() {
	if s == nil || s.raw == nil {
		return
	}
	s.abortOnce.Do(func() { _ = s.raw.Close() })
}

// AbortAndJoin closes the raw transport before calling CloseNow. That order is
// required by coder/websocket v1.8.15: CloseNow after a begun Close only waits
// for library goroutines, and raw.Close is what makes those waits finish.
func (s *Socket) AbortAndJoin() {
	if s == nil {
		return
	}
	s.Abort()
	_ = s.connection.CloseNow()
}

// CloseGracefully sends a terminal close frame, waits only within the bounded
// handshake budget, then force-closes the raw transport and joins the pinned
// websocket implementation before returning.
func (s *Socket) CloseGracefully(code websocket.StatusCode, reason string) {
	if s == nil {
		return
	}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		_ = s.connection.Close(code, reason)
	}()
	timer := time.NewTimer(CloseHandshakeBudget)
	defer timer.Stop()
	select {
	case <-finished:
		return
	case <-timer.C:
		s.AbortAndJoin()
		<-finished
	}
}

type hijackCapture struct {
	http.ResponseWriter
	connection net.Conn
}

func (w *hijackCapture) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, http.ErrNotSupported
	}
	connection, readWriter, err := hijacker.Hijack()
	if err == nil {
		w.connection = connection
	}
	return connection, readWriter, err
}

// ErrSocketRegistryClosed prevents a late successful HTTP upgrade from
// escaping a generation shutdown.
var ErrSocketRegistryClosed = errors.New("transport: socket registry is closed")

// SocketRegistry owns every successful upgrade from Accept through complete
// handler teardown. A lease is created before session attachment or actor
// registration, so rejected and racing upgrades are covered too.
type SocketRegistry struct {
	mu      sync.Mutex
	closing bool
	active  map[*SocketLease]struct{}
}

type SocketLease struct {
	registry *SocketRegistry
	socket   *Socket
	done     chan struct{}
	once     sync.Once
}

func NewSocketRegistry() *SocketRegistry {
	return &SocketRegistry{active: make(map[*SocketLease]struct{})}
}

func (r *SocketRegistry) Register(socket *Socket) (*SocketLease, error) {
	if r == nil || socket == nil {
		return nil, ErrSocketRegistryClosed
	}
	lease := &SocketLease{registry: r, socket: socket, done: make(chan struct{})}
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		socket.AbortAndJoin()
		return nil, ErrSocketRegistryClosed
	}
	r.active[lease] = struct{}{}
	r.mu.Unlock()
	return lease, nil
}

func (l *SocketLease) Done() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		l.registry.mu.Lock()
		delete(l.registry.active, l)
		l.registry.mu.Unlock()
		close(l.done)
	})
}

// CloseAndJoin allows terminal handlers their documented handshake budget.
// Any survivor is then raw-aborted and joined before this method returns; it
// never reports a deadline as a successful shutdown.
func (r *SocketRegistry) CloseAndJoin() {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.closing = true
	leases := r.snapshotLocked()
	r.mu.Unlock()
	if r.wait(leases, CloseHandshakeBudget) {
		return
	}
	for _, lease := range r.snapshot() {
		lease.socket.AbortAndJoin()
	}
	for _, lease := range r.snapshot() {
		<-lease.done
	}
}

func (r *SocketRegistry) wait(leases []*SocketLease, budget time.Duration) bool {
	timer := time.NewTimer(budget)
	defer timer.Stop()
	for _, lease := range leases {
		select {
		case <-lease.done:
		case <-timer.C:
			return false
		}
	}
	return true
}

func (r *SocketRegistry) snapshot() []*SocketLease {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.snapshotLocked()
}

func (r *SocketRegistry) snapshotLocked() []*SocketLease {
	leases := make([]*SocketLease, 0, len(r.active))
	for lease := range r.active {
		leases = append(leases, lease)
	}
	return leases
}
