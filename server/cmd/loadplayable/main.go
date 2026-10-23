// Command loadplayable exercises the locally exposed playable HTTP/WebSocket
// protocol. It is deliberately a client: it never reads or modifies the DB.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

const (
	statePeriod     = 750 * time.Millisecond
	heartbeatPeriod = 5 * time.Second
	httpDeadline    = 3 * time.Second
	wsDeadline      = 5 * time.Second
)

type config struct {
	baseURL         string
	players         int
	matchSize       int
	duration        time.Duration
	prefix          string
	output          string
	setupParallel   int
	httpConcurrency int
	readyFile       string
	startFile       string
	barrierWait     time.Duration
}

func parseConfig(args []string) (config, error) {
	fs := flag.NewFlagSet("loadplayable", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var c config
	fs.StringVar(&c.baseURL, "base-url", "", "local playable base URL")
	fs.IntVar(&c.players, "players", 2, "number of Go protocol clients")
	fs.IntVar(&c.matchSize, "match-size", 2, "players per room (2 or 4)")
	fs.DurationVar(&c.duration, "duration", 30*time.Second, "observation duration")
	fs.StringVar(&c.prefix, "prefix", "load", "unique nickname prefix")
	fs.StringVar(&c.output, "output", "-", "JSON output file or -")
	fs.IntVar(&c.setupParallel, "setup-parallel", 8, "bounded setup concurrency")
	fs.IntVar(&c.httpConcurrency, "http-concurrency", 0, "shared HTTP request limit including polls; 0 keeps unbounded client admission")
	fs.StringVar(&c.readyFile, "ready-file", "", "write barrier-ready JSON here")
	fs.StringVar(&c.startFile, "start-file", "", "begin observation when this file appears")
	fs.DurationVar(&c.barrierWait, "barrier-wait", 45*time.Second, "maximum wait for start-file")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	if fs.NArg() != 0 {
		return c, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if err := validateTarget(c.baseURL); err != nil {
		return c, err
	}
	if c.matchSize != 2 && c.matchSize != 4 {
		return c, fmt.Errorf("match-size must be 2 or 4")
	}
	if c.players < 2 || c.players%c.matchSize != 0 {
		return c, fmt.Errorf("players must be at least 2 and divisible by match-size")
	}
	if c.duration <= 0 || c.duration > 10*time.Minute {
		return c, fmt.Errorf("duration must be between 1ns and 10m")
	}
	if c.setupParallel < 1 || c.setupParallel > 64 {
		return c, fmt.Errorf("setup-parallel must be in 1..64")
	}
	if c.httpConcurrency < 0 || c.httpConcurrency > 64 {
		return c, fmt.Errorf("http-concurrency must be in 0..64")
	}
	if c.prefix == "" || len(c.prefix) > 16 || !safeNicknamePart(c.prefix) {
		return c, fmt.Errorf("prefix must contain only ASCII letters, digits, or - and be at most 16 characters")
	}
	if c.startFile != "" && c.barrierWait <= 0 {
		return c, fmt.Errorf("barrier-wait must be positive when start-file is set")
	}
	return c, nil
}

func safeNicknamePart(value string) bool {
	for _, r := range value {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// validateTarget is intentionally stricter than an ordinary HTTP client. A
// load tool must not be pointed at the preserved playable deployment.
func validateTarget(raw string) error {
	if raw == "" {
		return errors.New("base-url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid base-url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("base-url scheme must be http or https")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("base-url must not contain credentials, query, or fragment")
	}
	host := u.Hostname()
	if host != "127.0.0.1" && host != "localhost" {
		return errors.New("load target must use literal localhost or 127.0.0.1")
	}
	port := u.Port()
	if port == "" {
		return errors.New("load target must include an explicit non-production port")
	}
	if port == "4303" {
		return errors.New("port 4303 is the preserved playable deployment and is forbidden")
	}
	if _, err := strconv.Atoi(port); err != nil {
		return errors.New("load target port is invalid")
	}
	return nil
}

func usage() string {
	return "usage: loadplayable -base-url http://127.0.0.1:4318 -players N -match-size 2|4 [-duration 30s -prefix unique -output result.json -setup-parallel 8 -http-concurrency 0 -ready-file path -start-file path]"
}

type phaseValue struct{ value atomic.Value }

func newPhase() *phaseValue        { p := &phaseValue{}; p.value.Store("setup"); return p }
func (p *phaseValue) get() string  { return p.value.Load().(string) }
func (p *phaseValue) set(v string) { p.value.Store(v) }

type runner struct {
	cfg           config
	base          *url.URL
	phase         *phaseValue
	metrics       *metrics
	client        *http.Client
	ctx           context.Context
	cancel        context.CancelFunc
	clients       []*loadClient
	worlds        [][]*loadClient
	httpAdmission chan struct{}
}

func main() {
	cfg, err := parseConfig(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		fmt.Fprintln(os.Stderr, usage())
		os.Exit(2)
	}
	result, exit := run(cfg)
	encoded, encodeErr := json.MarshalIndent(result, "", "  ")
	if encodeErr != nil {
		fmt.Fprintln(os.Stderr, encodeErr)
		os.Exit(1)
	}
	encoded = append(encoded, '\n')
	if cfg.output == "-" {
		_, _ = os.Stdout.Write(encoded)
	} else if err := os.WriteFile(cfg.output, encoded, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		exit = 1
	}
	os.Exit(exit)
}

func run(cfg config) (report, int) {
	base, _ := url.Parse(cfg.baseURL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConns = max(64, cfg.players*2)
	transport.MaxIdleConnsPerHost = max(64, cfg.players*2)
	transport.IdleConnTimeout = 30 * time.Second
	r := &runner{cfg: cfg, base: base, phase: newPhase(), metrics: newMetrics(), client: &http.Client{Transport: transport}, ctx: ctx, cancel: cancel}
	if cfg.httpConcurrency > 0 {
		r.httpAdmission = make(chan struct{}, cfg.httpConcurrency)
	}
	started := time.Now()
	r.buildClients()
	setupErrs := r.setup()
	working := r.waitForWorking(12 * time.Second)
	if len(setupErrs) == 0 && working == cfg.players {
		r.phase.set("warmup")
		time.Sleep(time.Second)
		if err := r.barrier(); err != nil {
			setupErrs = append(setupErrs, err.Error())
		}
	}
	var observed time.Duration
	start := cohortStatus{}
	if len(setupErrs) == 0 && working == cfg.players {
		start = r.cohort()
		if start.Connections != cfg.players || start.MissingParticipants != 0 {
			setupErrs = append(setupErrs, "not all requested clients have fresh playable snapshots after warmup/barrier")
		}
	}
	if len(setupErrs) == 0 && working == cfg.players {
		r.phase.set("observation")
		observationStart := time.Now()
		r.metrics.beginObservation(observationStart)
		timer := time.NewTimer(cfg.duration)
		select {
		case <-timer.C:
		case <-ctx.Done():
		}
		observed = time.Since(observationStart)
		timer.Stop()
	}
	r.phase.set("cleanup")
	end := r.cohort()
	r.cancel()
	r.shutdown()
	result := r.metrics.report(cfg, started, observed, cfg.players, len(r.worlds), start, end, setupErrs)
	if len(setupErrs) != 0 || working != cfg.players || start.Connections != cfg.players || end.Connections != cfg.players || start.MissingParticipants != 0 || end.MissingParticipants != 0 || result.Protocol.Timeouts != 0 || result.Protocol.FatalErrors != 0 || !result.DataQuality.Acceptable {
		return result, 1
	}
	return result, 0
}

func (r *runner) buildClients() {
	r.clients = make([]*loadClient, 0, r.cfg.players)
	for n := 0; n < r.cfg.players; n++ {
		jar, _ := cookiejar.New(nil)
		nickname := fmt.Sprintf("%s-%04d", r.cfg.prefix, n+1)
		c := &loadClient{runner: r, nickname: nickname, number: n, http: &http.Client{Transport: r.client.Transport, Jar: jar, Timeout: httpDeadline}, send: make(chan []byte, 32), pending: map[uint64]cursorPending{}}
		r.clients = append(r.clients, c)
	}
	for start := 0; start < len(r.clients); start += r.cfg.matchSize {
		r.worlds = append(r.worlds, r.clients[start:start+r.cfg.matchSize])
	}
}

func (r *runner) setup() []string {
	var wg sync.WaitGroup
	sem := make(chan struct{}, r.cfg.setupParallel)
	errs := make(chan string, len(r.clients)+len(r.worlds)*2)
	for _, c := range r.clients {
		wg.Add(1)
		go func(c *loadClient) {
			defer wg.Done()
			sem <- struct{}{}
			err := c.login(r.ctx)
			<-sem
			if err != nil {
				errs <- fmt.Sprintf("login %s: %v", c.nickname, err)
				return
			}
			c.startPolling()
		}(c)
	}
	wg.Wait()
	if len(errs) != 0 {
		close(errs)
		return drainStrings(errs)
	}
	for _, world := range r.worlds {
		wg.Add(1)
		go func(world []*loadClient) {
			defer wg.Done()
			err := r.setupWorld(world, sem)
			if err != nil {
				errs <- err.Error()
			}
		}(world)
	}
	wg.Wait()
	close(errs)
	return drainStrings(errs)
}

func drainStrings(ch <-chan string) []string {
	out := []string{}
	for v := range ch {
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func (r *runner) setupWorld(world []*loadClient, sem chan struct{}) error {
	leader := world[0]
	var create struct {
		Room struct {
			ID string `json:"id"`
		} `json:"room"`
	}
	if err := r.setupHTTP(sem, func() error {
		return leader.callJSON(r.ctx, http.MethodPost, "/api/rooms/create", map[string]any{"title": leader.nickname, "location_code": "fields", "private": false, "capacity": r.cfg.matchSize}, &create)
	}); err != nil {
		return fmt.Errorf("create room %s: %w", leader.nickname, err)
	}
	if create.Room.ID == "" {
		return fmt.Errorf("create room %s: missing room id", leader.nickname)
	}
	for _, c := range world[1:] {
		if err := r.setupHTTP(sem, func() error {
			return c.callJSON(r.ctx, http.MethodPost, "/api/rooms/join", map[string]string{"room_id": create.Room.ID, "password": ""}, nil)
		}); err != nil {
			return fmt.Errorf("join room %s: %w", c.nickname, err)
		}
	}
	// Ready is public HTTP, but issuing it in room order keeps the accepted
	// adapter's timer transition ordinary and avoids a client-side race.
	for _, c := range world {
		if err := r.setupHTTP(sem, func() error { return c.callJSON(r.ctx, http.MethodPost, "/api/ready", map[string]any{}, nil) }); err != nil {
			return fmt.Errorf("ready %s: %w", c.nickname, err)
		}
	}
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	for _, c := range world {
		for {
			if err := c.connect(r.ctx); err == nil {
				break
			}
			select {
			case <-deadline.C:
				return fmt.Errorf("websocket %s did not become playable", c.nickname)
			case <-time.After(150 * time.Millisecond):
			case <-r.ctx.Done():
				return r.ctx.Err()
			}
		}
	}
	return nil
}

func (r *runner) setupHTTP(sem chan struct{}, call func() error) error {
	select {
	case sem <- struct{}{}:
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
	defer func() { <-sem }()
	return call()
}

func (r *runner) waitForWorking(timeout time.Duration) int {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if n := r.working(); n == r.cfg.players {
			return n
		}
		select {
		case <-deadline.C:
			return r.working()
		case <-tick.C:
		}
	}
}

func (r *runner) working() int {
	n := 0
	for _, c := range r.clients {
		if c.isWorking() {
			n++
		}
	}
	return n
}

type cohortStatus struct {
	Connections         int
	Alive               int
	Worlds              int
	MissingParticipants int
}

func (r *runner) cohort() cohortStatus {
	status := cohortStatus{}
	matches := map[string]int{}
	for _, c := range r.clients {
		matchID, alive, ok := c.fresh()
		if !ok {
			continue
		}
		status.Connections++
		if alive {
			status.Alive++
		}
		matches[matchID]++
	}
	for _, participants := range matches {
		if participants == r.cfg.matchSize {
			status.Worlds++
		}
	}
	status.MissingParticipants = r.cfg.players - status.Worlds*r.cfg.matchSize
	return status
}

func (r *runner) barrier() error {
	if r.cfg.readyFile != "" {
		ready := struct {
			RequestedPlayers int    `json:"requested_players"`
			ConnectedPlayers int    `json:"connected_players"`
			ActiveWorlds     int    `json:"active_worlds"`
			At               string `json:"at"`
		}{r.cfg.players, r.working(), r.metrics.activeWorlds(), time.Now().UTC().Format(time.RFC3339Nano)}
		body, _ := json.MarshalIndent(ready, "", "  ")
		if err := os.WriteFile(r.cfg.readyFile, append(body, '\n'), 0o600); err != nil {
			return fmt.Errorf("write ready-file: %w", err)
		}
	}
	if r.cfg.startFile == "" {
		return nil
	}
	deadline := time.NewTimer(r.cfg.barrierWait)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		if _, err := os.Stat(r.cfg.startFile); err == nil {
			return nil
		}
		select {
		case <-deadline.C:
			return fmt.Errorf("start-file did not appear within %s", r.cfg.barrierWait)
		case <-tick.C:
		}
	}
}

func (r *runner) endpoint(suffix string) string {
	u := *r.base
	u.Path = path.Join(r.base.Path, suffix)
	return u.String()
}

func (r *runner) wsEndpoint() string {
	u := *r.base
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = path.Join(r.base.Path, "/ws")
	u.RawQuery = "v=1"
	return u.String()
}

func (r *runner) shutdown() {
	var closes sync.WaitGroup
	for _, c := range r.clients {
		closes.Add(1)
		go func(c *loadClient) { defer closes.Done(); c.close() }(c)
	}
	closes.Wait()
	var waits sync.WaitGroup
	for _, c := range r.clients {
		waits.Add(1)
		go func(c *loadClient) { defer waits.Done(); c.wait() }(c)
	}
	waits.Wait()
}

type loadClient struct {
	runner           *runner
	nickname         string
	number           int
	http             *http.Client
	send             chan []byte
	done             chan struct{}
	ws               *websocket.Conn
	mu               sync.Mutex
	connected        bool
	gotSnapshot      bool
	closing          bool
	matchID          string
	statePhase       string
	last             wireSnapshot
	lastSeq          uint64
	cursor           uint64
	pending          map[uint64]cursorPending
	changedPositions uint64
	lastPosition     position
	hasPosition      bool
	lastSnapshotAt   time.Time
	lastHealth       int
	path             []moveDirection
	moveIndex        int
	bombSent         bool
}

type position struct{ X, Y float64 }
type cursorPending struct {
	sent  time.Time
	phase string
}
type moveDirection struct {
	name   string
	dx, dy int
}

type wireSnapshot struct {
	Type     string       `json:"type"`
	Phase    string       `json:"phase"`
	MatchID  string       `json:"match_id"`
	AtUS     int64        `json:"at_us"`
	Sequence uint64       `json:"sequence"`
	Players  []wirePlayer `json:"players"`
	Bombs    []wireBomb   `json:"bombs"`
	Tiles    []wireTile   `json:"tiles"`
}
type wirePlayer struct {
	Name   string  `json:"name"`
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Health int     `json:"health"`
	Alive  bool    `json:"alive"`
	Cursor uint64  `json:"cursor"`
}
type wireBomb struct {
	Owner string `json:"owner"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
	Kind  string `json:"kind"`
}
type wireTile struct {
	X    int    `json:"x"`
	Y    int    `json:"y"`
	Kind string `json:"kind"`
}

func (c *loadClient) login(ctx context.Context) error {
	return c.callJSON(ctx, http.MethodPost, "/api/login", map[string]string{"nickname": c.nickname}, nil)
}

func (c *loadClient) callJSON(parent context.Context, method, suffix string, input any, output any) error {
	ctx, cancel := context.WithTimeout(parent, httpDeadline)
	defer cancel()
	var body io.Reader
	if input != nil {
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.runner.endpoint(suffix), body)
	if err != nil {
		return err
	}
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	phase := c.runner.phase.get()
	start := time.Now()
	if c.runner.httpAdmission != nil {
		// A shared client-side budget also covers pollers. The request deadline
		// and recorded latency include this wait; no refusal is retried/hidden.
		select {
		case c.runner.httpAdmission <- struct{}{}:
			defer func() { <-c.runner.httpAdmission }()
		case <-ctx.Done():
			if c.runner.ctx.Err() == nil {
				c.runner.metrics.http(phase, time.Since(start), 0, ctx.Err())
			}
			return ctx.Err()
		}
	}
	response, err := c.http.Do(req)
	if err != nil {
		if c.runner.ctx.Err() == nil {
			c.runner.metrics.http(phase, time.Since(start), 0, err)
		}
		return err
	}
	defer func() { _ = response.Body.Close() }()
	raw, readErr := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if readErr != nil {
		if c.runner.ctx.Err() == nil {
			c.runner.metrics.http(phase, time.Since(start), response.StatusCode, readErr)
		}
		return readErr
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		err := fmt.Errorf("HTTP %d: %s", response.StatusCode, strings.TrimSpace(string(raw)))
		if c.runner.ctx.Err() == nil {
			c.runner.metrics.http(phase, time.Since(start), response.StatusCode, err)
		}
		return err
	}
	if output != nil && len(raw) != 0 {
		if err := json.Unmarshal(raw, output); err != nil {
			if c.runner.ctx.Err() == nil {
				c.runner.metrics.http(phase, time.Since(start), response.StatusCode, err)
			}
			return err
		}
	}
	if c.runner.ctx.Err() == nil {
		c.runner.metrics.http(phase, time.Since(start), response.StatusCode, nil)
	}
	return nil
}

func (c *loadClient) startPolling() { go c.pollLoop() }
func (c *loadClient) pollLoop() {
	ticker := time.NewTicker(statePeriod)
	defer ticker.Stop()
	for {
		_ = c.pollState(c.runner.ctx)
		select {
		case <-c.runner.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

type stateReply struct {
	Phase string `json:"phase"`
}

func (c *loadClient) pollState(ctx context.Context) error {
	var state stateReply
	if err := c.callJSON(ctx, http.MethodGet, "/api/state", nil, &state); err != nil {
		return err
	}
	c.mu.Lock()
	c.statePhase = state.Phase
	c.mu.Unlock()
	return nil
}

func (c *loadClient) connect(parent context.Context) error {
	c.mu.Lock()
	if c.connected {
		c.mu.Unlock()
		return nil
	}
	phase := c.statePhase
	c.mu.Unlock()
	if phase != "playing" {
		return errWorldNotPlaying
	}
	ctx, cancel := context.WithTimeout(parent, wsDeadline)
	defer cancel()
	conn, response, err := websocket.Dial(ctx, c.runner.wsEndpoint(), &websocket.DialOptions{HTTPClient: c.http})
	if response != nil {
		c.runner.metrics.wsDial(c.runner.phase.get(), response.StatusCode, err)
	} else {
		c.runner.metrics.wsDial(c.runner.phase.get(), 0, err)
	}
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.ws, c.connected, c.done = conn, true, make(chan struct{})
	c.mu.Unlock()
	go c.reader(conn)
	go c.writer(conn)
	go c.playLoop()
	return nil
}

var errWorldNotPlaying = errors.New("world is not playing yet")

func (c *loadClient) reader(conn *websocket.Conn) {
	defer close(c.done)
	for {
		kind, raw, err := conn.Read(c.runner.ctx)
		if err != nil {
			c.mu.Lock()
			closing := c.closing
			c.connected = false
			c.mu.Unlock()
			if !closing && c.runner.ctx.Err() == nil {
				c.runner.metrics.wsError(c.runner.phase.get(), err)
			}
			return
		}
		if kind != websocket.MessageText {
			c.runner.metrics.wsError(c.runner.phase.get(), errors.New("non-text websocket message"))
			continue
		}
		var snapshot wireSnapshot
		if err := json.Unmarshal(raw, &snapshot); err != nil {
			c.runner.metrics.wsError(c.runner.phase.get(), err)
			continue
		}
		if snapshot.Type != "snapshot" {
			continue
		}
		c.observeSnapshot(snapshot, len(raw))
	}
}

func (c *loadClient) writer(conn *websocket.Conn) {
	heartbeat := time.NewTicker(heartbeatPeriod)
	defer heartbeat.Stop()
	for {
		select {
		case raw := <-c.send:
			ctx, cancel := context.WithTimeout(c.runner.ctx, wsDeadline)
			err := conn.Write(ctx, websocket.MessageText, raw)
			cancel()
			if err != nil {
				if c.runner.ctx.Err() == nil {
					c.runner.metrics.wsError(c.runner.phase.get(), err)
				}
				return
			}
		case <-heartbeat.C:
			if !c.queue(map[string]any{"type": "heartbeat"}) {
				c.recordQueueFull(c.runner.phase.get())
			}
		case <-c.runner.ctx.Done():
			return
		}
	}
}

func (c *loadClient) observeSnapshot(snapshot wireSnapshot, bytes int) {
	phase := c.runner.phase.get()
	c.mu.Lock()
	previousSeq := c.lastSeq
	if previousSeq != 0 && snapshot.Sequence > previousSeq+1 {
		c.runner.metrics.sequenceGap(phase, snapshot.Sequence-previousSeq-1)
	}
	if !c.lastSnapshotAt.IsZero() {
		c.runner.metrics.snapshotGap(phase, time.Since(c.lastSnapshotAt))
	}
	c.lastSnapshotAt = time.Now()
	c.lastSeq, c.last, c.matchID, c.gotSnapshot = snapshot.Sequence, snapshot, snapshot.MatchID, true
	var self *wirePlayer
	for i := range snapshot.Players {
		if snapshot.Players[i].Name == c.nickname {
			self = &snapshot.Players[i]
			break
		}
	}
	if self != nil {
		changed := c.hasPosition && (self.X != c.lastPosition.X || self.Y != c.lastPosition.Y)
		damaged := c.hasPosition && self.Health < c.lastHealth
		if changed {
			c.changedPositions++
		}
		c.runner.metrics.movement(phase, changed, damaged)
		c.lastPosition, c.hasPosition = position{self.X, self.Y}, true
		c.lastHealth = self.Health
		for cursor, pending := range c.pending {
			if self.Cursor >= cursor {
				c.runner.metrics.commandConfirmed(pending.phase, time.Since(pending.sent))
				delete(c.pending, cursor)
			}
		}
		if len(c.path) == 0 {
			c.path = safePath(snapshot.Tiles, *self)
		}
	}
	bombs := len(snapshot.Bombs)
	players := len(snapshot.Players)
	c.mu.Unlock()
	c.runner.metrics.snapshot(phase, c.nickname, snapshot.MatchID, snapshot.Phase, snapshot.AtUS, snapshot.Sequence, bytes, players, bombs)
}

func safePath(tiles []wireTile, self wirePlayer) []moveDirection {
	passable := make(map[[2]int]bool, len(tiles))
	for _, tile := range tiles {
		if tile.Kind == "floor" || tile.Kind == "visible_bonus" {
			passable[[2]int{tile.X, tile.Y}] = true
		}
	}
	x, y := int(self.X+0.5), int(self.Y+0.5)
	choices := []moveDirection{{"right", 1, 0}, {"left", -1, 0}, {"down", 0, 1}, {"up", 0, -1}}
	for _, d := range choices {
		if passable[[2]int{x + d.dx, y + d.dy}] && passable[[2]int{x, y}] {
			return []moveDirection{d, {opposite(d.name), -d.dx, -d.dy}}
		}
	}
	return nil
}
func opposite(d string) string {
	switch d {
	case "right":
		return "left"
	case "left":
		return "right"
	case "up":
		return "down"
	default:
		return "up"
	}
}

func (c *loadClient) playLoop() {
	ticker := time.NewTicker(900 * time.Millisecond)
	defer ticker.Stop()
	for {
		c.playOnce()
		select {
		case <-c.runner.ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (c *loadClient) playOnce() {
	c.mu.Lock()
	if !c.connected || !c.gotSnapshot || c.last.Phase != "playing" || len(c.path) != 2 {
		c.mu.Unlock()
		return
	}
	direction := c.path[c.moveIndex%len(c.path)]
	c.moveIndex++
	bomb := c.runner.phase.get() == "observation" && c.number%c.runner.cfg.matchSize == 0 && !c.bombSent && c.changedPositions > 0
	if bomb {
		c.bombSent = true
	}
	c.mu.Unlock()
	cursor, _ := c.sendMove(direction.name, true)
	// A normal release makes the next direction a true held-state transition,
	// rather than continually attempting to move into a wall.
	time.AfterFunc(350*time.Millisecond, func() {
		if c.runner.ctx.Err() == nil {
			c.sendMove(direction.name, false)
		}
	})
	if bomb {
		phase := c.runner.phase.get()
		c.runner.metrics.bombAttempt(phase)
		if c.queue(map[string]any{"type": "bomb", "cursor": cursor}) {
			c.runner.metrics.bombEnqueued(phase)
		} else {
			c.runner.metrics.bombDropped(phase)
			c.recordQueueFull(phase)
		}
	}
}

func (c *loadClient) sendMove(direction string, pressed bool) (uint64, bool) {
	phase := c.runner.phase.get()
	c.runner.metrics.commandAttempt(phase)
	c.mu.Lock()
	c.cursor++
	cursor := c.cursor
	// The snapshot reader also acquires c.mu before acknowledging cursors. Keep
	// this lock through the nonblocking enqueue and pending registration so an
	// immediate server receipt cannot overtake its local accounting.
	enqueued := c.queue(map[string]any{"type": "move", "direction": direction, "pressed": pressed, "cursor": cursor})
	if enqueued {
		c.pending[cursor] = cursorPending{sent: time.Now(), phase: phase}
		c.runner.metrics.commandEnqueued(phase)
	}
	c.mu.Unlock()
	if !enqueued {
		c.runner.metrics.commandDropped(phase)
		c.recordQueueFull(phase)
	}
	return cursor, enqueued
}

// queue reports client-side writer-queue admission, not successful transport
// Write. Callers expose attempts and drops separately in command metrics.
func (c *loadClient) queue(value any) bool {
	raw, err := json.Marshal(value)
	if err != nil {
		return false
	}
	select {
	case c.send <- raw:
		return true
	default:
		return false
	}
}

func (c *loadClient) recordQueueFull(phase string) {
	c.runner.metrics.wsError(phase, errors.New("bounded websocket writer queue full"))
}
func (c *loadClient) isWorking() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.connected && c.gotSnapshot && c.last.Phase == "playing"
}
func (c *loadClient) fresh() (string, bool, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.connected || !c.gotSnapshot || c.last.Phase != "playing" || c.matchID == "" || time.Since(c.lastSnapshotAt) > 2*time.Second {
		return "", false, false
	}
	for _, p := range c.last.Players {
		if p.Name == c.nickname {
			return c.matchID, p.Alive, true
		}
	}
	return "", false, false
}
func (c *loadClient) close() {
	c.mu.Lock()
	c.closing = true
	ws := c.ws
	c.mu.Unlock()
	if ws != nil {
		_ = ws.CloseNow()
	}
}
func (c *loadClient) wait() {
	c.mu.Lock()
	done := c.done
	c.mu.Unlock()
	if done != nil {
		select {
		case <-done:
		case <-time.After(time.Second):
		}
	}
}
