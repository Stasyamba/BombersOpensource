package main

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

const reservoirLimit = 200000
const wsErrorSampleLimit = 32

// reservoir retains a bounded uniform sample. Its JSON says sampled whenever
// the stream outgrew memory, so percentile readers cannot mistake it for all
// observations.
type reservoir struct {
	count, state         uint64
	data                 []int64
	streamMin, streamMax int64
	hasValue             bool
}

func (r *reservoir) add(v int64) {
	r.count++
	if !r.hasValue || v < r.streamMin {
		r.streamMin = v
	}
	if !r.hasValue || v > r.streamMax {
		r.streamMax = v
	}
	r.hasValue = true
	if len(r.data) < reservoirLimit {
		r.data = append(r.data, v)
		return
	}
	r.state = r.state*6364136223846793005 + 1442695040888963407
	if slot := r.state % r.count; slot < reservoirLimit {
		r.data[slot] = v
	}
}
func (r *reservoir) summary() distribution {
	out := distribution{Count: r.count, SampleCount: uint64(len(r.data)), Sampled: r.count > uint64(len(r.data)), Min: r.streamMin, Max: r.streamMax}
	if len(r.data) == 0 {
		return out
	}
	values := append([]int64(nil), r.data...)
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	out.P50 = percentile(values, .50)
	out.P95 = percentile(values, .95)
	out.P99 = percentile(values, .99)
	return out
}
func percentile(values []int64, p float64) int64 { return values[int(float64(len(values)-1)*p)] }

type distribution struct {
	Count       uint64 `json:"count"`
	SampleCount uint64 `json:"sample_count"`
	Sampled     bool   `json:"sampled"`
	Min         int64  `json:"min,omitempty"`
	P50         int64  `json:"p50,omitempty"`
	P95         int64  `json:"p95,omitempty"`
	P99         int64  `json:"p99,omitempty"`
	Max         int64  `json:"max,omitempty"`
}
type httpCounters struct {
	Requests  uint64
	Statuses  map[string]uint64
	Errors    map[string]uint64
	LatencyUS reservoir
}
type wsCounters struct {
	Dials        uint64
	DialStatuses map[string]uint64
	Snapshots    uint64
	Results      uint64
	Bytes        uint64
	SequenceGaps uint64
	GapsUS       reservoir
	Errors       map[string]uint64
	ErrorSamples []wsErrorSample
}
type wsErrorSample struct {
	At        string `json:"at"`
	Message   string `json:"message"`
	CloseCode *int   `json:"close_code,omitempty"`
}
type commandCounters struct {
	Attempts           uint64
	Sent               uint64
	Dropped            uint64
	Confirmed          uint64
	Pending            uint64
	ReceiptUS          reservoir
	BombsAttempted     uint64
	BombsSent          uint64
	BombsDropped       uint64
	BombsObserved      uint64
	ChangedPositions   uint64
	DamageObservations uint64
}
type phaseCounters struct {
	HTTP     httpCounters
	WS       wsCounters
	Commands commandCounters
}
type worldClock struct {
	representative      string
	firstAtUS, lastAtUS int64
	lastSequence        uint64
	latestSequence      uint64
	firstWall, lastWall time.Time
	players, bombs      int
	lastBombs           int
}

type metrics struct {
	mu                 sync.Mutex
	phases             map[string]*phaseCounters
	worlds             map[string]*worldClock
	resultWorlds       map[string]struct{}
	observationStarted time.Time
	timeouts           uint64
	fatals             uint64
}

func newMetrics() *metrics {
	return &metrics{phases: map[string]*phaseCounters{}, worlds: map[string]*worldClock{}, resultWorlds: map[string]struct{}{}}
}
func (m *metrics) phase(name string) *phaseCounters {
	p := m.phases[name]
	if p != nil {
		return p
	}
	p = &phaseCounters{HTTP: httpCounters{Statuses: map[string]uint64{}, Errors: map[string]uint64{}}, WS: wsCounters{DialStatuses: map[string]uint64{}, Errors: map[string]uint64{}}}
	m.phases[name] = p
	return p
}
func (m *metrics) http(phase string, latency time.Duration, status int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.phase(phase)
	p.HTTP.Requests++
	p.HTTP.LatencyUS.add(latency.Microseconds())
	if status != 0 {
		p.HTTP.Statuses[fmt.Sprintf("%d", status)]++
	}
	if err != nil {
		p.HTTP.Errors[errorClass(err)]++
		if isTimeout(err) {
			m.timeouts++
		}
		return
	}
	if status == 0 {
		p.HTTP.Errors["missing_response"]++
	}
}

func (m *metrics) wsDial(phase string, status int, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.phase(phase)
	p.WS.Dials++
	if status != 0 {
		p.WS.DialStatuses[fmt.Sprintf("%d", status)]++
	}
	if err != nil {
		p.WS.addError(err)
		if isTimeout(err) {
			m.timeouts++
		}
	}
}
func (m *metrics) wsError(phase string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.phase(phase)
	p.WS.addError(err)
	if isTimeout(err) {
		m.timeouts++
	}
}

func (w *wsCounters) addError(err error) {
	w.Errors[errorClass(err)]++
	if len(w.ErrorSamples) == wsErrorSampleLimit {
		return
	}
	message := strings.NewReplacer("\r", " ", "\n", " ", "\x00", "").Replace(err.Error())
	if len(message) > 240 {
		message = message[:240]
	}
	sample := wsErrorSample{At: time.Now().UTC().Format(time.RFC3339Nano), Message: message}
	if status := websocket.CloseStatus(err); status != -1 {
		code := int(status)
		sample.CloseCode = &code
	}
	w.ErrorSamples = append(w.ErrorSamples, sample)
}
func (m *metrics) sequenceGap(phase string, gap uint64) {
	m.mu.Lock()
	m.phase(phase).WS.SequenceGaps += gap
	m.mu.Unlock()
}
func (m *metrics) commandAttempt(phase string) {
	m.mu.Lock()
	m.phase(phase).Commands.Attempts++
	m.mu.Unlock()
}
func (m *metrics) commandEnqueued(phase string) {
	m.mu.Lock()
	p := m.phase(phase)
	p.Commands.Sent++
	p.Commands.Pending++
	m.mu.Unlock()
}
func (m *metrics) commandDropped(phase string) {
	m.mu.Lock()
	m.phase(phase).Commands.Dropped++
	m.mu.Unlock()
}
func (m *metrics) commandConfirmed(phase string, latency time.Duration) {
	m.mu.Lock()
	p := m.phase(phase)
	p.Commands.Confirmed++
	if p.Commands.Pending > 0 {
		p.Commands.Pending--
	}
	p.Commands.ReceiptUS.add(latency.Microseconds())
	m.mu.Unlock()
}
func (m *metrics) bombAttempt(phase string) {
	m.mu.Lock()
	m.phase(phase).Commands.BombsAttempted++
	m.mu.Unlock()
}
func (m *metrics) bombEnqueued(phase string) {
	m.mu.Lock()
	m.phase(phase).Commands.BombsSent++
	m.mu.Unlock()
}
func (m *metrics) bombDropped(phase string) {
	m.mu.Lock()
	m.phase(phase).Commands.BombsDropped++
	m.mu.Unlock()
}

func (m *metrics) snapshotGap(phase string, gap time.Duration) {
	m.mu.Lock()
	m.phase(phase).WS.GapsUS.add(gap.Microseconds())
	m.mu.Unlock()
}

func (m *metrics) snapshot(phase, replica, matchID, snapshotPhase string, atUS int64, sequence uint64, bytes, players, bombs int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.phase(phase)
	p.WS.Snapshots++
	if snapshotPhase == "result" {
		p.WS.Results++
		m.resultWorlds[matchID] = struct{}{}
	}
	p.WS.Bytes += uint64(bytes)
	if matchID == "" {
		m.fatals++
		p.WS.Errors["snapshot_missing_match_id"]++
		return
	}
	w := m.worlds[matchID]
	if w == nil {
		w = &worldClock{}
		m.worlds[matchID] = w
	}
	now := time.Now()
	if w.representative == "" {
		w.representative = replica
	}
	representativeUpdate := w.representative == replica && sequence > w.latestSequence
	if representativeUpdate {
		w.latestSequence = sequence
	}
	if phase == "observation" && representativeUpdate {
		if w.firstWall.IsZero() {
			w.firstWall, w.firstAtUS = now, atUS
		}
		w.lastWall, w.lastAtUS, w.lastSequence = now, atUS, sequence
	}
	if representativeUpdate && bombs > w.lastBombs {
		p.Commands.BombsObserved += uint64(bombs - w.lastBombs)
	}
	if representativeUpdate {
		w.lastBombs = bombs
	}
	w.bombs, w.players = bombs, players
}
func (m *metrics) movement(phase string, changed, damage bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.phase(phase)
	if changed {
		p.Commands.ChangedPositions++
	}
	if damage {
		p.Commands.DamageObservations++
	}
}

func (m *metrics) beginObservation(now time.Time) {
	m.mu.Lock()
	m.observationStarted = now
	m.mu.Unlock()
}
func (m *metrics) activeWorlds() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, w := range m.worlds {
		if w.players > 0 {
			n++
		}
	}
	return n
}

func errorClass(err error) string {
	if err == nil {
		return ""
	}
	if isTimeout(err) {
		return "timeout"
	}
	return "other"
}
func isTimeout(err error) bool {
	type timeout interface{ Timeout() bool }
	e, ok := err.(timeout)
	return ok && e.Timeout()
}

type report struct {
	Tool      string `json:"tool"`
	Target    string `json:"target"`
	Requested struct {
		Players         int    `json:"players"`
		MatchSize       int    `json:"match_size"`
		Worlds          int    `json:"worlds"`
		Duration        string `json:"duration"`
		SetupParallel   int    `json:"setup_parallel"`
		HTTPConcurrency int    `json:"http_concurrency"`
	} `json:"requested"`
	Timing struct {
		StartedAt                     string `json:"started_at"`
		FinishedAt                    string `json:"finished_at"`
		SetupWarmupObservationCleanup string `json:"phases"`
		ActualSampleWallTime          string `json:"actual_sample_wall_time"`
	} `json:"timing"`
	Active struct {
		ConnectionsAtStart         int `json:"connections_at_start"`
		ConnectionsAtEnd           int `json:"connections_at_end"`
		AlivePlayersAtStart        int `json:"alive_players_at_start"`
		AlivePlayersAtEnd          int `json:"alive_players_at_end"`
		WorldsAtStart              int `json:"worlds_at_start"`
		WorldsAtEnd                int `json:"worlds_at_end"`
		MissingParticipantsAtStart int `json:"missing_participants_at_start"`
		MissingParticipantsAtEnd   int `json:"missing_participants_at_end"`
		ResultWorlds               int `json:"result_worlds"`
	} `json:"active"`
	HTTP          map[string]httpReport    `json:"http"`
	WebSocket     map[string]wsReport      `json:"websocket"`
	Commands      map[string]commandReport `json:"commands"`
	WorldProgress worldProgressReport      `json:"world_progress"`
	DataQuality   dataQualityReport        `json:"data_quality"`
	Protocol      struct {
		Timeouts         uint64   `json:"timeouts"`
		FatalErrors      uint64   `json:"fatal_errors"`
		SetupErrors      []string `json:"setup_errors,omitempty"`
		WorkingRequested bool     `json:"working_requested"`
	} `json:"protocol"`
}
type dataQualityReport struct {
	HTTPFailures        uint64 `json:"http_failures"`
	WebSocketErrors     uint64 `json:"websocket_errors"`
	CursorConfirmations uint64 `json:"cursor_confirmations"`
	ChangedPositions    uint64 `json:"changed_positions"`
	BombsSent           uint64 `json:"bombs_sent"`
	BombsObserved       uint64 `json:"bombs_observed"`
	AllRequestedAlive   bool   `json:"all_requested_alive"`
	Acceptable          bool   `json:"acceptable"`
}
type httpReport struct {
	Requests          uint64            `json:"requests"`
	Statuses          map[string]uint64 `json:"statuses"`
	Errors            map[string]uint64 `json:"errors"`
	ResponseLatencyUS distribution      `json:"response_latency_us"`
}
type wsReport struct {
	Dials         uint64            `json:"dials"`
	DialStatuses  map[string]uint64 `json:"dial_statuses"`
	Snapshots     uint64            `json:"snapshots"`
	Results       uint64            `json:"result_snapshots"`
	Bytes         uint64            `json:"bytes"`
	SequenceGaps  uint64            `json:"sequence_gaps"`
	SnapshotGapUS distribution      `json:"snapshot_gap_us"`
	Errors        map[string]uint64 `json:"errors"`
	ErrorSamples  []wsErrorSample   `json:"error_samples"`
}
type commandReport struct {
	Attempts           uint64       `json:"attempts"`
	Enqueued           uint64       `json:"enqueued"`
	Sent               uint64       `json:"sent"` // Deprecated alias for Enqueued.
	Dropped            uint64       `json:"dropped"`
	Confirmed          uint64       `json:"confirmed"`
	Pending            uint64       `json:"pending"`
	ReceiptLatencyUS   distribution `json:"cursor_receipt_latency_us"`
	BombsAttempted     uint64       `json:"bombs_attempted"`
	BombsEnqueued      uint64       `json:"bombs_enqueued"`
	BombsSent          uint64       `json:"bombs_sent"` // Deprecated alias for BombsEnqueued.
	BombsDropped       uint64       `json:"bombs_dropped"`
	BombsObserved      uint64       `json:"bombs_observed"`
	ChangedPositions   uint64       `json:"changed_positions"`
	DamageObservations uint64       `json:"damage_observations"`
}
type worldProgressReport struct {
	Worlds                 uint64       `json:"worlds"`
	SimulatedOverWallRatio distribution `json:"simulated_over_wall_ratio_millionths"`
	WorstMatchID           string       `json:"worst_match_id,omitempty"`
	WorstRatioMillionths   int64        `json:"worst_ratio_millionths,omitempty"`
}

func (m *metrics) report(cfg config, started time.Time, observed time.Duration, requestedPlayers, requestedWorlds int, start, end cohortStatus, setupErrors []string) report {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := report{Tool: "loadplayable", Target: cfg.baseURL}
	r.Requested.Players, r.Requested.MatchSize, r.Requested.Worlds, r.Requested.Duration = cfg.players, cfg.matchSize, requestedWorlds, cfg.duration.String()
	r.Requested.SetupParallel, r.Requested.HTTPConcurrency = cfg.setupParallel, cfg.httpConcurrency
	r.Timing.StartedAt = started.UTC().Format(time.RFC3339Nano)
	r.Timing.FinishedAt = time.Now().UTC().Format(time.RFC3339Nano)
	r.Timing.SetupWarmupObservationCleanup = "setup,warmup,observation,cleanup"
	r.Timing.ActualSampleWallTime = observed.String()
	r.Active.ConnectionsAtStart = start.Connections
	r.Active.ConnectionsAtEnd = end.Connections
	r.Active.AlivePlayersAtStart = start.Alive
	r.Active.AlivePlayersAtEnd = end.Alive
	r.Active.WorldsAtStart = start.Worlds
	r.Active.WorldsAtEnd = end.Worlds
	r.Active.MissingParticipantsAtStart = start.MissingParticipants
	r.Active.MissingParticipantsAtEnd = end.MissingParticipants
	r.Active.ResultWorlds = len(m.resultWorlds)
	r.HTTP = map[string]httpReport{}
	r.WebSocket = map[string]wsReport{}
	r.Commands = map[string]commandReport{}
	for name, p := range m.phases {
		r.HTTP[name] = httpReport{p.HTTP.Requests, p.HTTP.Statuses, p.HTTP.Errors, p.HTTP.LatencyUS.summary()}
		r.WebSocket[name] = wsReport{Dials: p.WS.Dials, DialStatuses: p.WS.DialStatuses, Snapshots: p.WS.Snapshots, Results: p.WS.Results, Bytes: p.WS.Bytes, SequenceGaps: p.WS.SequenceGaps, SnapshotGapUS: p.WS.GapsUS.summary(), Errors: p.WS.Errors, ErrorSamples: append([]wsErrorSample(nil), p.WS.ErrorSamples...)}
		r.Commands[name] = commandReport{
			Attempts: p.Commands.Attempts, Enqueued: p.Commands.Sent, Sent: p.Commands.Sent,
			Dropped: p.Commands.Dropped, Confirmed: p.Commands.Confirmed, Pending: p.Commands.Pending,
			ReceiptLatencyUS: p.Commands.ReceiptUS.summary(), BombsAttempted: p.Commands.BombsAttempted,
			BombsEnqueued: p.Commands.BombsSent, BombsSent: p.Commands.BombsSent,
			BombsDropped: p.Commands.BombsDropped, BombsObserved: p.Commands.BombsObserved,
			ChangedPositions: p.Commands.ChangedPositions, DamageObservations: p.Commands.DamageObservations,
		}
	}
	for _, p := range m.phases {
		for _, count := range p.HTTP.Errors {
			r.DataQuality.HTTPFailures += count
		}
		for _, count := range p.WS.Errors {
			r.DataQuality.WebSocketErrors += count
		}
	}
	if observation := m.phases["observation"]; observation != nil {
		r.DataQuality.CursorConfirmations = observation.Commands.Confirmed
		r.DataQuality.ChangedPositions = observation.Commands.ChangedPositions
		r.DataQuality.BombsSent = observation.Commands.BombsSent
		r.DataQuality.BombsObserved = observation.Commands.BombsObserved
	}
	r.DataQuality.AllRequestedAlive = start.Alive == requestedPlayers && end.Alive == requestedPlayers
	r.DataQuality.Acceptable = r.DataQuality.HTTPFailures == 0 && r.DataQuality.WebSocketErrors == 0 && r.DataQuality.AllRequestedAlive && r.DataQuality.CursorConfirmations > 0 && r.DataQuality.ChangedPositions > 0 && r.DataQuality.BombsSent >= uint64(requestedWorlds) && r.DataQuality.BombsObserved >= uint64(requestedWorlds)
	progress := reservoir{}
	worst := int64(1<<63 - 1)
	for id, w := range m.worlds {
		if w.firstWall.IsZero() || w.lastWall.IsZero() || !w.lastWall.After(w.firstWall) {
			continue
		}
		ratio := int64(float64(w.lastAtUS-w.firstAtUS) / float64(w.lastWall.Sub(w.firstWall).Microseconds()) * 1000000)
		progress.add(ratio)
		if ratio < worst {
			worst = ratio
			r.WorldProgress.WorstMatchID = id
			r.WorldProgress.WorstRatioMillionths = ratio
		}
	}
	r.WorldProgress.Worlds = progress.count
	r.WorldProgress.SimulatedOverWallRatio = progress.summary()
	r.Protocol.Timeouts = m.timeouts
	r.Protocol.FatalErrors = m.fatals
	r.Protocol.SetupErrors = setupErrors
	r.Protocol.WorkingRequested = start.Connections == requestedPlayers && end.Connections == requestedPlayers && start.MissingParticipants == 0 && end.MissingParticipants == 0
	return r
}
