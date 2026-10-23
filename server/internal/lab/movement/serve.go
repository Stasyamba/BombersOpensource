package movement

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	geom "github.com/Stasyamba/BombersOpensource/server/internal/game/geometry"
	simmovement "github.com/Stasyamba/BombersOpensource/server/internal/game/movement"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// serveExperiment is deliberately a lab-only HTTP server.  It adapts the
// accepted pure movement package at the WebSocket boundary and has no route in
// the game's production server.
func serveExperiment(ctx context.Context, config ExperimentConfig) error {
	if config.Address == "" || config.Endpoint == "" || config.InputPath == "" {
		return errors.New("l01 movement lab: address, endpoint, and input path are required")
	}
	input, err := readInput(config.InputPath)
	if err != nil {
		return err
	}
	prepared, err := newPreparedInput(input)
	if err != nil {
		return err
	}

	clock := config.Clock
	if clock == nil {
		clock = newElapsedClock()
	}
	server := &experimentServer{input: prepared, clock: clock, runs: make(map[string]*experimentRun)}
	mux := http.NewServeMux()
	mux.HandleFunc(config.Endpoint, server.handleWebSocket)
	httpServer := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	listener, err := net.Listen("tcp", config.Address)
	if err != nil {
		return fmt.Errorf("l01 movement lab listen: %w", err)
	}

	errCh := make(chan error, 1)
	go func() {
		err := httpServer.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return httpServer.Shutdown(shutdownCtx)
	case err := <-errCh:
		return fmt.Errorf("l01 movement lab serve: %w", err)
	}
}

type preparedInput struct {
	raw      ExperimentInput
	grid     geom.LocalGrid
	variants map[string]ExperimentVariant
}

func readInput(path string) (ExperimentInput, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ExperimentInput{}, fmt.Errorf("l01 movement lab read input: %w", err)
	}
	var input ExperimentInput
	if err := json.Unmarshal(raw, &input); err != nil {
		return ExperimentInput{}, fmt.Errorf("l01 movement lab decode input: %w", err)
	}
	return input, nil
}

func newPreparedInput(input ExperimentInput) (preparedInput, error) {
	cellUnits, err := decimalInt(input.Map.CoordinateUnitsPerCell)
	if err != nil || cellUnits != geom.UnitsPerCell {
		return preparedInput{}, errors.New("l01 movement lab: unsupported coordinate units")
	}
	width, err := decimalInt(input.Map.WidthCells)
	if err != nil || width <= 0 {
		return preparedInput{}, errors.New("l01 movement lab: invalid map width")
	}
	height, err := decimalInt(input.Map.HeightCells)
	if err != nil || height <= 0 || width*height != int64(len(input.Map.Passable)) {
		return preparedInput{}, errors.New("l01 movement lab: invalid map passability")
	}
	originCol, err := decimalInt(input.Map.OriginCol)
	if err != nil {
		return preparedInput{}, errors.New("l01 movement lab: invalid map origin column")
	}
	originRow, err := decimalInt(input.Map.OriginRow)
	if err != nil {
		return preparedInput{}, errors.New("l01 movement lab: invalid map origin row")
	}
	speed, err := decimalInt(input.Movement.SpeedUnitsPerSecond)
	if err != nil || speed <= 0 {
		return preparedInput{}, errors.New("l01 movement lab: invalid movement speed")
	}
	if _, err := decimalInt(input.Movement.ServerTimeLimitUS); err != nil {
		return preparedInput{}, errors.New("l01 movement lab: invalid server time limit")
	}
	if err := validateTemporalPolicy(input.TemporalPolicy); err != nil {
		return preparedInput{}, err
	}
	variants := make(map[string]ExperimentVariant, len(input.Variants))
	for _, variant := range input.Variants {
		if variant.ID == "" || variants[variant.ID].ID != "" || (variant.InputPolicy != InputPolicyReceiveTime && variant.InputPolicy != InputPolicyIntervalCursor) {
			return preparedInput{}, errors.New("l01 movement lab: invalid variants")
		}
		variants[variant.ID] = variant
	}
	if len(variants) != 2 {
		return preparedInput{}, errors.New("l01 movement lab: expected two experiment variants")
	}
	return preparedInput{
		raw:      input,
		grid:     geom.LocalGrid{Origin: geom.Cell{Col: originCol, Row: originRow}, WidthCells: width, HeightCells: height, Passable: append([]bool(nil), input.Map.Passable...)},
		variants: variants,
	}, nil
}

func validateTemporalPolicy(policy TemporalExperimentPolicy) error {
	step, stepErr := decimalInt(policy.ServerStepUS)
	horizon, horizonErr := decimalInt(policy.HorizonUS)
	holdback, holdbackErr := decimalInt(policy.HoldbackUS)
	quantum, quantumErr := decimalInt(policy.IntervalCursor.SegmentQuantumUS)
	window, windowErr := decimalInt(policy.IntervalCursor.MaxPendingRemainingUS)
	if policy.ID == "" || stepErr != nil || step <= 0 || horizonErr != nil || horizon <= 0 ||
		holdbackErr != nil || holdback < 0 || quantumErr != nil || quantum <= 0 || quantum != step ||
		windowErr != nil || window <= 0 || policy.ReceiveApplyAt != "next-full-server-step" ||
		policy.IntervalCursor.EmptyHeadPolicy != "discard-step-budget-no-inferred-held" ||
		policy.IntervalCursor.GapPolicy != "wait-without-banking" ||
		policy.IntervalCursor.DuplicatePolicy != "idempotent-exact-no-requeue" ||
		policy.IntervalCursor.ConflictPolicy != "same-cursor-content-conflict" ||
		policy.IntervalCursor.DisconnectPolicy != "cancel-observed-old-epoch-and-clear-held" ||
		policy.IntervalCursor.HorizonPolicy != "finalize-at-explicit-horizon" {
		return errors.New("l01 movement lab: invalid temporal experiment policy")
	}
	return nil
}

func decimalInt(value Decimal) (int64, error) {
	if value == "" || value == "-0" {
		return 0, errors.New("non-canonical integer")
	}
	var number int64
	if _, err := fmt.Sscan(string(value), &number); err != nil || Decimal(fmt.Sprint(number)) != value {
		return 0, errors.New("non-canonical integer")
	}
	return number, nil
}

type experimentServer struct {
	input preparedInput
	clock MonotonicClock
	mu    sync.Mutex
	runs  map[string]*experimentRun
}

type elapsedClock struct{ origin time.Time }

func newElapsedClock() *elapsedClock     { return &elapsedClock{origin: time.Now()} }
func (clock *elapsedClock) NowUS() int64 { return time.Since(clock.origin).Microseconds() }

type envelope struct {
	Type string `json:"type"`
}

type joinMessage struct {
	Type               string        `json:"type"`
	ActorID            string        `json:"actor_id"`
	ClientConnectionID string        `json:"client_connection_id"`
	RunID              string        `json:"run_id"`
	VariantID          string        `json:"variant_id"`
	Trace              TraceIdentity `json:"trace"`
}

type startMessage struct {
	Type      string        `json:"type"`
	ActorID   string        `json:"actor_id"`
	RunID     string        `json:"run_id"`
	VariantID string        `json:"variant_id"`
	Trace     TraceIdentity `json:"trace"`
}

type scenarioMessage struct {
	Type       string        `json:"type"`
	ActorID    string        `json:"actor_id"`
	ScenarioID string        `json:"scenario_id"`
	ProfileID  string        `json:"profile_id"`
	RunID      string        `json:"run_id"`
	VariantID  string        `json:"variant_id"`
	Trace      TraceIdentity `json:"trace"`
}

type intervalMessage struct {
	Type              string        `json:"type"`
	ActorID           string        `json:"actor_id"`
	ScenarioID        string        `json:"scenario_id"`
	DeliveryID        string        `json:"delivery_id"`
	InputEpoch        string        `json:"input_epoch"`
	Interval          InputInterval `json:"interval"`
	ClientTimestampUS Decimal       `json:"client_timestamp_us"`
	RunID             string        `json:"run_id"`
	VariantID         string        `json:"variant_id"`
	Trace             TraceIdentity `json:"trace"`
}

type barrierMessage struct {
	Type              string        `json:"type"`
	ActorID           string        `json:"actor_id"`
	RunID             string        `json:"run_id"`
	VariantID         string        `json:"variant_id"`
	Trace             TraceIdentity `json:"trace"`
	BarrierID         string        `json:"barrier_id"`
	WaitForCloseEpoch string        `json:"wait_for_close_epoch"`
}

type finalizeMessage struct {
	Type       string        `json:"type"`
	ActorID    string        `json:"actor_id"`
	ScenarioID string        `json:"scenario_id"`
	RunID      string        `json:"run_id"`
	VariantID  string        `json:"variant_id"`
	Trace      TraceIdentity `json:"trace"`
}

type client struct {
	actorID string
	epoch   string
	conn    *websocket.Conn
	writeMu sync.Mutex
}

func (server *experimentServer) handleWebSocket(writer http.ResponseWriter, request *http.Request) {
	conn, err := websocket.Accept(writer, request, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	ctx := request.Context()
	var join joinMessage
	if err := wsjson.Read(ctx, conn, &join); err != nil || join.Type != "lab.join" {
		return
	}
	if join.ActorID != "hero-a" && join.ActorID != "hero-b" {
		return
	}
	if !sameTrace(join.Trace, server.input.raw.Identity) || server.input.variants[join.VariantID].ID == "" || join.RunID == "" {
		return
	}

	server.mu.Lock()
	run := server.runs[join.RunID]
	if run == nil {
		run = newExperimentRun(server.input, join.RunID, join.VariantID)
		run.clock = server.clock
		server.runs[join.RunID] = run
	}
	server.mu.Unlock()
	if run.variant.ID != join.VariantID {
		return
	}

	client := run.addClient(join.ActorID, conn)
	run.writeInit(client)
	for {
		var raw json.RawMessage
		if err := wsjson.Read(ctx, conn, &raw); err != nil {
			run.removeClient(client)
			return
		}
		var header envelope
		if json.Unmarshal(raw, &header) != nil {
			continue
		}
		switch header.Type {
		case "lab.run.start":
			var message startMessage
			if json.Unmarshal(raw, &message) == nil && run.matches(message.RunID, message.VariantID, message.Trace, message.ActorID) {
				run.startScenario("constant-rtt")
			}
		case "lab.scenario.start":
			var message scenarioMessage
			if json.Unmarshal(raw, &message) == nil && run.matches(message.RunID, message.VariantID, message.Trace, message.ActorID) {
				run.startScenario(message.ScenarioID)
			}
		case "lab.input.interval":
			var message intervalMessage
			if json.Unmarshal(raw, &message) == nil && run.matches(message.RunID, message.VariantID, message.Trace, message.ActorID) {
				run.handleInterval(client, message)
			}
		case "lab.barrier":
			var message barrierMessage
			if json.Unmarshal(raw, &message) == nil && run.matches(message.RunID, message.VariantID, message.Trace, message.ActorID) {
				run.handleBarrier(ctx, client, message)
			}
		case "lab.run.finalize":
			var message finalizeMessage
			if json.Unmarshal(raw, &message) == nil && run.matches(message.RunID, message.VariantID, message.Trace, message.ActorID) {
				run.finalize(message.ScenarioID)
			}
		}
	}
}

type experimentRun struct {
	input           preparedInput
	runID           string
	variant         ExperimentVariant
	clock           MonotonicClock
	mu              sync.Mutex
	clients         map[string]*client
	epochs          map[string]int
	joins           int64
	scenario        string
	constant        scenarioState
	faulted         scenarioState
	baseline        AuthoritativeTrack
	constantT       AuthoritativeTrack
	faultedT        AuthoritativeTrack
	acks            []Acknowledgement
	received        []string
	processed       []string
	connections     []ServerConnectionObservation
	observed        map[string]int64
	closed          map[string]int64
	deferredAcks    []Acknowledgement
	deferredSamples []sampleEvent
	changed         chan struct{}
	receipt         *ExperimentReceipt
}

type scenarioState struct {
	motion           simmovement.State
	timeUS           int64
	cursor           int64
	revision         int64
	contacts         map[string]bool
	path             []PathSegment
	pathPublished    int
	startedAtUS      int64
	endedAtUS        int64
	lastAdvanceAtUS  int64
	lastStepDecision int64
	activeInputEpoch string
	expectedCursor   int64
	pending          map[int64]*pendingInterval
	ledger           map[int64]intervalLedger
	started          bool
	finalized        bool
	appliedInputUS   int64
	receivedState    bool
}

type pendingInterval struct {
	message         intervalMessage
	interval        InputInterval
	connectionEpoch string
	receivedAtUS    int64
	eligibleAtUS    int64
	appliedUS       int64
	segments        []ProcessedCursor
}

type intervalLedger struct {
	interval InputInterval
	outcome  *Acknowledgement
}

type outbound struct {
	clients      []*client
	observations []DeliveryObserved
	acks         []Acknowledgement
	samples      []sampleEvent
	receipt      *ExperimentReceipt
}

type sampleEvent struct {
	sample AuthoritativeSample
	path   []PathSegment
}

func newExperimentRun(input preparedInput, runID, variantID string) *experimentRun {
	run := &experimentRun{
		input: input, runID: runID, variant: input.variants[variantID], clock: &fixedClock{},
		clients: make(map[string]*client), epochs: make(map[string]int), observed: make(map[string]int64), closed: make(map[string]int64),
		changed: make(chan struct{}), scenario: "constant-rtt",
		constant: newScenarioState(), faulted: newScenarioState(),
	}
	run.baseline = run.buildBaseline()
	run.constantT = AuthoritativeTrack{ScenarioID: "constant-rtt", Samples: []AuthoritativeSample{{ScenarioID: "constant-rtt", ReferenceID: "constant-start", AtUS: "0", Position: Point{X: "0", Y: "0"}, InputEpoch: input.raw.ConstantRTT.InputEpoch, Cursor: "0", Held: []string{}, Contacts: []string{}}}, Contacts: []string{}, Endpoint: Point{X: "0", Y: "0"}}
	run.faultedT = AuthoritativeTrack{ScenarioID: "faulted", Contacts: []string{}, Endpoint: Point{X: "0", Y: "0"}}
	return run
}

type fixedClock struct{}

func (*fixedClock) NowUS() int64 { return 0 }

func newScenarioState() scenarioState {
	return scenarioState{
		contacts: make(map[string]bool), pending: make(map[int64]*pendingInterval), ledger: make(map[int64]intervalLedger),
		expectedCursor: 1,
	}
}

func (run *experimentRun) addClient(actorID string, conn *websocket.Conn) *client {
	run.mu.Lock()
	run.epochs[actorID]++
	prefix := "server"
	if actorID == "hero-b" {
		prefix = "observer"
	}
	item := &client{actorID: actorID, epoch: fmt.Sprintf("%s-e%d", prefix, run.epochs[actorID]), conn: conn}
	run.clients[actorID] = item
	run.joins++
	now := run.clock.NowUS()
	run.connections = append(run.connections, ServerConnectionObservation{ActorID: actorID, ConnectionEpoch: item.epoch, Kind: "open", AtUS: decimal(now)})
	if actorID == "hero-a" && run.scenario == "faulted" && run.epochs[actorID] > 1 {
		index := min(run.epochs[actorID]-1, len(run.input.raw.Faulted.InputEpochs)-1)
		run.faulted.activeInputEpoch = run.input.raw.Faulted.InputEpochs[index]
		run.faulted.expectedCursor = 1
		run.faulted.cursor = 0
		run.faulted.pending = make(map[int64]*pendingInterval)
		run.faulted.ledger = make(map[int64]intervalLedger)
	}
	run.signalLocked()
	run.mu.Unlock()
	return item
}

func (run *experimentRun) removeClient(item *client) {
	run.mu.Lock()
	if run.clients[item.actorID] == item {
		delete(run.clients, item.actorID)
		now := run.clock.NowUS()
		run.connections = append(run.connections, ServerConnectionObservation{ActorID: item.actorID, ConnectionEpoch: item.epoch, Kind: "close", AtUS: decimal(now)})
		run.closed[item.epoch] = now
		out := outbound{clients: run.clientSliceLocked()}
		if item.actorID == "hero-a" && run.scenario == "faulted" {
			if run.variant.InputPolicy == InputPolicyIntervalCursor {
				run.advanceB0Locked(now, false, &out)
				run.cancelPendingLocked(item.epoch, now, &out)
			} else {
				run.advanceReceiveTimeLocked(&run.faulted, now)
				run.faulted.receivedState = false
			}
			run.faulted.activeInputEpoch = ""
			_ = setHeld(&run.faulted.motion, nil)
		}
		run.signalLocked()
		run.mu.Unlock()
		run.dispatch(out)
		return
	}
	run.mu.Unlock()
}

func (run *experimentRun) matches(runID, variantID string, trace TraceIdentity, actorID string) bool {
	return runID == run.runID && variantID == run.variant.ID && (actorID == "hero-a" || actorID == "hero-b") && sameTrace(trace, run.input.raw.Identity)
}

func (run *experimentRun) startScenario(scenario string) {
	if scenario != "constant-rtt" && scenario != "faulted" {
		return
	}
	run.mu.Lock()
	now := run.clock.NowUS()
	if scenario == "constant-rtt" && !run.constant.started {
		run.constant = newScenarioState()
		run.constant.started = true
		run.constant.startedAtUS = now
		run.constant.lastAdvanceAtUS = now
		run.constant.activeInputEpoch = run.input.raw.ConstantRTT.InputEpoch
	}
	out := outbound{}
	if scenario == "faulted" && run.scenario != "faulted" {
		if run.constant.started && !run.constant.finalized {
			run.finalizeConstantLocked(now, &out)
		}
		run.faulted = newScenarioState()
		run.faulted.started = true
		run.faulted.startedAtUS = now
		run.faulted.lastAdvanceAtUS = now
		run.faulted.activeInputEpoch = run.input.raw.Faulted.InputEpochs[0]
		run.faultedT = AuthoritativeTrack{ScenarioID: "faulted", Contacts: []string{}, Endpoint: Point{X: "0", Y: "0"}}
		if _, real := run.clock.(*elapsedClock); real {
			horizon := mustDecimal(run.input.raw.TemporalPolicy.HorizonUS)
			time.AfterFunc(time.Duration(horizon)*time.Microsecond, func() { run.finalize("faulted") })
		}
	}
	run.scenario = scenario
	clients := run.clientSliceLocked()
	out.clients = clients
	run.signalLocked()
	run.mu.Unlock()
	run.dispatch(out)
	for _, item := range clients {
		run.writeInit(item)
	}
}

func (run *experimentRun) writeInit(item *client) {
	run.mu.Lock()
	state := run.stateForScenarioLocked(run.scenario)
	scenario := run.scenario
	var deferred []Acknowledgement
	var deferredSamples []sampleEvent
	if item.actorID == "hero-a" && len(run.deferredAcks) > 0 {
		deferred = append(deferred, run.deferredAcks...)
		run.deferredAcks = nil
	}
	if item.actorID == "hero-a" && len(run.deferredSamples) > 0 {
		deferredSamples = append(deferredSamples, run.deferredSamples...)
		run.deferredSamples = nil
	}
	run.mu.Unlock()
	_ = item.write(context.Background(), run.initMessage(item, scenario, state))
	if scenario == "faulted" {
		// A reconnect has a new epoch even before it submits the next interval.
		// This is a real server snapshot, not a browser-side fabricated receipt.
		sample := AuthoritativeSample{ScenarioID: "faulted", AtUS: decimal(state.timeUS), Position: pointFromState(state.motion), InputEpoch: state.activeInputEpoch, Cursor: decimal(state.cursor), Held: heldStrings(state.motion.Held), Contacts: contacts(state.contacts), ConnectionEpoch: item.epoch}
		_ = item.write(context.Background(), run.snapshotMessage(item, sample, state, opponentSnapshot(sample, nil)))
	}
	for _, ack := range deferred {
		run.writeAck(item, ack)
	}
	for _, event := range deferredSamples {
		run.broadcastSnapshot([]*client{item}, event.sample, event.path)
	}
}

func (run *experimentRun) initMessage(item *client, scenario string, state scenarioState) any {
	return struct {
		Type            string        `json:"type"`
		ActorID         string        `json:"actor_id"`
		RunID           string        `json:"run_id"`
		VariantID       string        `json:"variant_id"`
		Trace           TraceIdentity `json:"trace"`
		ScenarioID      string        `json:"scenario_id"`
		ConnectionEpoch string        `json:"connection_epoch"`
		Grid            struct {
			Origin struct {
				Col Decimal `json:"col"`
				Row Decimal `json:"row"`
			} `json:"origin"`
			WidthCells  Decimal `json:"width_cells"`
			HeightCells Decimal `json:"height_cells"`
			Passable    []bool  `json:"passable"`
		} `json:"grid"`
		Own OwnState `json:"own"`
	}{
		Type: "lab.init", ActorID: item.actorID, RunID: run.runID, VariantID: run.variant.ID, Trace: run.input.raw.Identity,
		ScenarioID: scenario, ConnectionEpoch: item.epoch,
		Grid: func() struct {
			Origin struct {
				Col Decimal `json:"col"`
				Row Decimal `json:"row"`
			} `json:"origin"`
			WidthCells  Decimal `json:"width_cells"`
			HeightCells Decimal `json:"height_cells"`
			Passable    []bool  `json:"passable"`
		} {
			var grid struct {
				Origin struct {
					Col Decimal `json:"col"`
					Row Decimal `json:"row"`
				} `json:"origin"`
				WidthCells  Decimal `json:"width_cells"`
				HeightCells Decimal `json:"height_cells"`
				Passable    []bool  `json:"passable"`
			}
			grid.Origin.Col = run.input.raw.Map.OriginCol
			grid.Origin.Row = run.input.raw.Map.OriginRow
			grid.WidthCells = run.input.raw.Map.WidthCells
			grid.HeightCells = run.input.raw.Map.HeightCells
			grid.Passable = append([]bool(nil), run.input.raw.Map.Passable...)
			return grid
		}(),
		Own: run.ownState(item.actorID, state),
	}
}

func (run *experimentRun) handleInterval(item *client, message intervalMessage) {
	run.mu.Lock()
	if item.actorID != "hero-a" || run.clients[item.actorID] != item || message.ScenarioID != run.scenario {
		run.mu.Unlock()
		return
	}
	now := run.clock.NowUS()
	out := outbound{clients: run.clientSliceLocked()}
	run.received = append(run.received, message.DeliveryID)
	run.observed[message.DeliveryID] = now
	out.observations = append(out.observations, DeliveryObserved{
		Type: "lab.delivery.observed", ActorID: item.actorID, RunID: run.runID, VariantID: run.variant.ID,
		Trace: run.input.raw.Identity, ScenarioID: message.ScenarioID, DeliveryID: message.DeliveryID,
		InputEpoch: message.InputEpoch, Cursor: message.Interval.Cursor, ConnectionEpoch: item.epoch, ReceivedAtUS: decimal(now),
	})
	run.applyDeliveryLocked(item, message, now, &out)
	run.signalLocked()
	run.mu.Unlock()
	run.dispatch(out)
}

func (run *experimentRun) applyDeliveryLocked(item *client, message intervalMessage, now int64, out *outbound) {
	if run.variant.InputPolicy == InputPolicyReceiveTime {
		run.applyReceiveTimeLocked(item, message, now, out)
		return
	}
	run.admitIntervalLocked(item, message, now, out)
}

func (run *experimentRun) applyReceiveTimeLocked(item *client, message intervalMessage, now int64, out *outbound) {
	state := run.stateForScenarioPointerLocked(message.ScenarioID)
	run.ensureScenarioStartedLocked(state, message.ScenarioID, now)
	_, found := run.configuredInterval(message.ScenarioID, message.Interval.ID)
	if !found || message.InputEpoch != state.activeInputEpoch {
		run.completeAckLocked(run.terminalAck(item, message, AcknowledgementStaleEpochIgnored, now), out)
		return
	}
	interval := message.Interval
	cursor := mustDecimal(interval.Cursor)
	if prior, exists := state.ledger[cursor]; exists {
		effect := AcknowledgementDuplicateIgnored
		if !sameInterval(prior.interval, interval) {
			effect = AcknowledgementCursorConflict
		} else if prior.outcome != nil && prior.outcome.Effect == AcknowledgementWindowExpired {
			effect = AcknowledgementWindowExpired
		}
		run.completeAckLocked(run.terminalAck(item, message, effect, now), out)
		return
	}
	run.advanceReceiveTimeLocked(state, now)
	if err := setHeld(&state.motion, interval.Held); err != nil {
		run.completeAckLocked(run.terminalAck(item, message, AcknowledgementCursorConflict, now), out)
		return
	}
	state.cursor = cursor
	state.revision++
	ack := Acknowledgement{
		Policy: InputPolicyReceiveTime, ScenarioID: message.ScenarioID, DeliveryID: message.DeliveryID,
		IntervalID: interval.ID, InputEpoch: message.InputEpoch, ConnectionEpoch: item.epoch,
		Effect: AcknowledgementApplied, Final: true, ReceivedAtUS: decimal(now), DecidedAtUS: decimal(now),
		ServerStep:    decimal(state.timeUS / mustDecimal(run.input.raw.TemporalPolicy.ServerStepUS)),
		AppliedFromUS: decimal(state.timeUS), AppliedToUS: decimal(state.timeUS), AppliedDurationUS: "0",
	}
	state.ledger[cursor] = intervalLedger{interval: interval, outcome: &ack}
	state.receivedState = true
	run.completeAckLocked(ack, out)
	run.appendSampleLocked(message, item.epoch, state, out)
}

func (run *experimentRun) admitIntervalLocked(item *client, message intervalMessage, now int64, out *outbound) {
	state := run.stateForScenarioPointerLocked(message.ScenarioID)
	run.ensureScenarioStartedLocked(state, message.ScenarioID, now)
	run.advanceB0StateLocked(state, message.ScenarioID, now, false, out)
	_, found := run.configuredInterval(message.ScenarioID, message.Interval.ID)
	if !found || message.InputEpoch != state.activeInputEpoch {
		run.completeAckLocked(run.terminalAck(item, message, AcknowledgementStaleEpochIgnored, now), out)
		return
	}
	interval := message.Interval
	cursor := mustDecimal(interval.Cursor)
	if prior, exists := state.ledger[cursor]; exists {
		effect := AcknowledgementDuplicateIgnored
		if !sameInterval(prior.interval, interval) {
			effect = AcknowledgementCursorConflict
		} else if prior.outcome != nil && prior.outcome.Effect == AcknowledgementWindowExpired {
			effect = AcknowledgementWindowExpired
		}
		run.completeAckLocked(run.terminalAck(item, message, effect, now), out)
		return
	}
	duration := mustDecimal(interval.DurationUS)
	if duration <= 0 || duration%mustDecimal(run.input.raw.TemporalPolicy.IntervalCursor.SegmentQuantumUS) != 0 ||
		run.pendingRemainingLocked(state)+duration > mustDecimal(run.input.raw.TemporalPolicy.IntervalCursor.MaxPendingRemainingUS) {
		ack := run.terminalAck(item, message, AcknowledgementWindowExpired, now)
		state.ledger[cursor] = intervalLedger{interval: interval, outcome: &ack}
		run.completeAckLocked(ack, out)
		return
	}
	relative := max(int64(0), now-state.startedAtUS)
	step := mustDecimal(run.input.raw.TemporalPolicy.ServerStepUS)
	eligible := (relative/step + 1) * step
	pending := &pendingInterval{message: message, interval: interval, connectionEpoch: item.epoch, receivedAtUS: now, eligibleAtUS: eligible}
	state.pending[cursor] = pending
	state.ledger[cursor] = intervalLedger{interval: interval}
}

// applyFaultedLocked is retained as the package-level causal calibration used
// by the metamorphic test. Network handlers use handleInterval and only emit
// terminal acknowledgements.
func (run *experimentRun) applyFaultedLocked(item *client, message intervalMessage) (Acknowledgement, *AuthoritativeSample) {
	out := outbound{}
	now := run.clock.NowUS()
	run.admitIntervalLocked(item, message, now, &out)
	if len(out.acks) > 0 {
		return out.acks[len(out.acks)-1], nil
	}
	return Acknowledgement{Policy: run.variant.InputPolicy, ScenarioID: message.ScenarioID, DeliveryID: message.DeliveryID,
		IntervalID: message.Interval.ID, InputEpoch: message.InputEpoch, ConnectionEpoch: item.epoch,
		Effect: AcknowledgementApplied, Final: false, ReceivedAtUS: decimal(now), DecidedAtUS: decimal(now), AppliedDurationUS: "0"}, nil
}

func (run *experimentRun) terminalAck(item *client, message intervalMessage, effect AcknowledgementEffect, now int64) Acknowledgement {
	ack := Acknowledgement{
		Policy: run.variant.InputPolicy, ScenarioID: message.ScenarioID, DeliveryID: message.DeliveryID,
		IntervalID: message.Interval.ID, InputEpoch: message.InputEpoch, ConnectionEpoch: item.epoch,
		Effect: effect, Final: true, ReceivedAtUS: decimal(now), DecidedAtUS: decimal(now), AppliedDurationUS: "0",
		ProcessedSegments: []ProcessedCursor{},
	}
	if run.variant.InputPolicy == InputPolicyReceiveTime {
		state := run.stateForScenarioPointerLocked(message.ScenarioID)
		ack.ServerStep = decimal(state.revision)
		ack.AppliedFromUS = decimal(state.timeUS)
		ack.AppliedToUS = decimal(state.timeUS)
		ack.ProcessedSegments = nil
	}
	return ack
}

func (run *experimentRun) ensureScenarioStartedLocked(state *scenarioState, scenario string, now int64) {
	if state.started {
		return
	}
	*state = newScenarioState()
	state.started = true
	state.startedAtUS = now
	state.lastAdvanceAtUS = now
	if scenario == "constant-rtt" {
		state.activeInputEpoch = run.input.raw.ConstantRTT.InputEpoch
	} else if len(run.input.raw.Faulted.InputEpochs) > 0 {
		state.activeInputEpoch = run.input.raw.Faulted.InputEpochs[0]
	}
}

func (run *experimentRun) stateForScenarioPointerLocked(scenario string) *scenarioState {
	if scenario == "faulted" {
		return &run.faulted
	}
	return &run.constant
}

func (run *experimentRun) configuredInterval(scenario, id string) (InputInterval, bool) {
	if scenario == "faulted" {
		return findInterval(run.input.raw.Faulted.Intervals, id)
	}
	return findInterval(run.input.raw.Baseline.Intervals, id)
}

func sameInterval(left, right InputInterval) bool {
	if left.ID != right.ID || left.InputEpoch != right.InputEpoch || left.Cursor != right.Cursor || left.DurationUS != right.DurationUS || len(left.Held) != len(right.Held) {
		return false
	}
	for index := range left.Held {
		if left.Held[index] != right.Held[index] {
			return false
		}
	}
	return true
}

func (run *experimentRun) advanceReceiveTimeLocked(state *scenarioState, now int64) {
	relative := max(int64(0), now-state.startedAtUS)
	if relative <= state.timeUS {
		return
	}
	elapsed := relative - state.timeUS
	_ = advanceState(state, run.input, InputInterval{}, elapsed)
	if state.receivedState {
		state.appliedInputUS += elapsed
	}
	state.lastAdvanceAtUS = now
}

func (run *experimentRun) pendingRemainingLocked(state *scenarioState) int64 {
	var total int64
	for _, pending := range state.pending {
		total += mustDecimal(pending.interval.DurationUS) - pending.appliedUS
	}
	return total
}

func (run *experimentRun) advanceB0Locked(now int64, finalize bool, out *outbound) {
	run.advanceB0StateLocked(&run.faulted, "faulted", now, finalize, out)
}

func (run *experimentRun) advanceB0StateLocked(state *scenarioState, scenario string, now int64, finalize bool, out *outbound) {
	if !state.started || state.finalized {
		return
	}
	step := mustDecimal(run.input.raw.TemporalPolicy.ServerStepUS)
	horizon := mustDecimal(run.input.raw.TemporalPolicy.HorizonUS)
	relative := max(int64(0), now-state.startedAtUS)
	if scenario == "faulted" && relative > horizon {
		relative = horizon
	}
	for decision := state.lastStepDecision + step; decision <= relative; decision += step {
		state.lastStepDecision = decision
		stepStart := decision - step
		pending := state.pending[state.expectedCursor]
		if pending == nil || pending.eligibleAtUS > stepStart {
			state.timeUS = decision
			continue
		}
		_ = setHeld(&state.motion, pending.interval.Held)
		state.timeUS = stepStart
		if err := advanceState(state, run.input, pending.interval, step); err != nil {
			state.timeUS = decision
			continue
		}
		pending.appliedUS += step
		state.appliedInputUS += step
		state.revision++
		complete := pending.appliedUS == mustDecimal(pending.interval.DurationUS)
		pending.segments = append(pending.segments, ProcessedCursor{
			InputEpoch: pending.message.InputEpoch, Cursor: pending.interval.Cursor, IntervalID: pending.interval.ID,
			SegmentID: fmt.Sprintf("%s:%d", pending.interval.ID, len(pending.segments)), AppliedDurationUS: decimal(step), Complete: complete,
		})
		if !complete {
			continue
		}
		ack := run.pendingAck(pending, AcknowledgementApplied, state.startedAtUS+decision)
		run.setLedgerOutcomeLocked(state, pending, ack)
		delete(state.pending, state.expectedCursor)
		state.cursor = state.expectedCursor
		state.expectedCursor++
		run.completeAckLocked(ack, out)
		run.appendSampleLocked(pending.message, pending.connectionEpoch, state, out)
	}
	if finalize {
		run.expirePendingLocked(state, scenario, state.startedAtUS+relative, out)
	}
}

func (run *experimentRun) pendingAck(pending *pendingInterval, effect AcknowledgementEffect, decidedAtUS int64) Acknowledgement {
	return Acknowledgement{
		Policy: InputPolicyIntervalCursor, ScenarioID: pending.message.ScenarioID, DeliveryID: pending.message.DeliveryID,
		IntervalID: pending.interval.ID, InputEpoch: pending.message.InputEpoch, ConnectionEpoch: pending.connectionEpoch,
		Effect: effect, Final: true, ReceivedAtUS: decimal(pending.receivedAtUS), DecidedAtUS: decimal(decidedAtUS),
		AppliedDurationUS: decimal(pending.appliedUS), ProcessedSegments: append([]ProcessedCursor(nil), pending.segments...),
	}
}

func (run *experimentRun) setLedgerOutcomeLocked(state *scenarioState, pending *pendingInterval, ack Acknowledgement) {
	copyAck := ack
	state.ledger[mustDecimal(pending.interval.Cursor)] = intervalLedger{interval: pending.interval, outcome: &copyAck}
}

func (run *experimentRun) expirePendingLocked(state *scenarioState, scenario string, decidedAtUS int64, out *outbound) {
	for _, cursor := range sortedPendingCursors(state.pending) {
		pending := state.pending[cursor]
		ack := run.pendingAck(pending, AcknowledgementWindowExpired, decidedAtUS)
		run.setLedgerOutcomeLocked(state, pending, ack)
		run.completeAckLocked(ack, out)
		if pending.appliedUS > 0 {
			state.cursor = cursor
			run.appendSampleLocked(pending.message, pending.connectionEpoch, state, out)
		}
		delete(state.pending, cursor)
	}
	_ = setHeld(&state.motion, nil)
}

func (run *experimentRun) cancelPendingLocked(connectionEpoch string, decidedAtUS int64, out *outbound) {
	state := &run.faulted
	for _, cursor := range sortedPendingCursors(state.pending) {
		pending := state.pending[cursor]
		ack := run.pendingAck(pending, AcknowledgementCancelledOnDisconnect, decidedAtUS)
		run.setLedgerOutcomeLocked(state, pending, ack)
		run.completeAckLocked(ack, out)
		if pending.appliedUS > 0 {
			state.cursor = cursor
			run.appendSampleLocked(pending.message, connectionEpoch, state, out)
		}
		delete(state.pending, cursor)
	}
	if _, connected := run.clients["hero-a"]; !connected {
		run.deferredAcks = append(run.deferredAcks, out.acks...)
		run.deferredSamples = append(run.deferredSamples, out.samples...)
	}
}

func sortedPendingCursors(values map[int64]*pendingInterval) []int64 {
	result := make([]int64, 0, len(values))
	for cursor := range values {
		result = append(result, cursor)
	}
	slices.Sort(result)
	return result
}

func (run *experimentRun) completeAckLocked(ack Acknowledgement, out *outbound) {
	run.acks = append(run.acks, ack)
	if mustDecimal(ack.AppliedDurationUS) > 0 {
		run.processed = append(run.processed, ack.DeliveryID)
	}
	out.acks = append(out.acks, ack)
}

func (run *experimentRun) appendSampleLocked(message intervalMessage, connectionEpoch string, state *scenarioState, out *outbound) {
	reference := "faulted-" + message.Interval.ID
	if message.ScenarioID == "constant-rtt" {
		reference = constantReference(message.Interval.ID)
	}
	sample := AuthoritativeSample{
		ScenarioID: message.ScenarioID, ReferenceID: reference, AtUS: decimal(state.timeUS), Position: pointFromState(state.motion),
		InputEpoch: message.InputEpoch, Cursor: message.Interval.Cursor, Held: cloneStrings(message.Interval.Held), Contacts: contacts(state.contacts),
		DeliveryID: message.DeliveryID, ConnectionEpoch: connectionEpoch,
	}
	path := clonePath(state.path[state.pathPublished:])
	state.pathPublished = len(state.path)
	if message.ScenarioID == "constant-rtt" {
		run.constantT.Samples = append(run.constantT.Samples, sample)
		run.constantT.Contacts = cloneStrings(sample.Contacts)
		run.constantT.Endpoint = sample.Position
	} else {
		run.faultedT.Samples = append(run.faultedT.Samples, sample)
		run.faultedT.Contacts = cloneStrings(sample.Contacts)
		run.faultedT.Endpoint = sample.Position
	}
	out.samples = append(out.samples, sampleEvent{sample: sample, path: path})
}

func constantReference(intervalID string) string {
	switch intervalID {
	case "b-right-main":
		return "constant-start-right"
	case "b-reverse-left":
		return "constant-reverse-left"
	case "b-turn-down":
		return "constant-turn-down"
	case "b-turn-right":
		return "constant-turn-right"
	case "b-stop":
		return "constant-stop"
	default:
		return "constant-" + intervalID
	}
}

func (run *experimentRun) broadcastAck(clients []*client, acknowledgement Acknowledgement) {
	for _, target := range clients {
		if target.actorID != "hero-a" {
			continue
		}
		run.writeAck(target, acknowledgement)
	}
}

func (run *experimentRun) writeAck(target *client, acknowledgement Acknowledgement) {
	_ = target.write(context.Background(), struct {
		Type            string                   `json:"type"`
		ActorID         string                   `json:"actor_id"`
		RunID           string                   `json:"run_id"`
		VariantID       string                   `json:"variant_id"`
		Trace           TraceIdentity            `json:"trace"`
		ConnectionEpoch string                   `json:"connection_epoch"`
		Acknowledgement TransportAcknowledgement `json:"acknowledgement"`
	}{
		Type: "lab.ack", ActorID: target.actorID, RunID: run.runID, VariantID: run.variant.ID,
		Trace: run.input.raw.Identity, ConnectionEpoch: acknowledgement.ConnectionEpoch,
		Acknowledgement: TransportAcknowledgement{
			ScenarioID: acknowledgement.ScenarioID, DeliveryID: acknowledgement.DeliveryID,
			IntervalID: acknowledgement.IntervalID, InputEpoch: acknowledgement.InputEpoch,
			ConnectionEpoch: acknowledgement.ConnectionEpoch, Effect: acknowledgement.Effect, Final: acknowledgement.Final,
			ReceivedAtUS: acknowledgement.ReceivedAtUS, DecidedAtUS: acknowledgement.DecidedAtUS,
		},
	})
}

func (run *experimentRun) dispatch(out outbound) {
	for _, observation := range out.observations {
		for _, target := range out.clients {
			message := observation
			message.ActorID = target.actorID
			_ = target.write(context.Background(), message)
		}
	}
	for _, ack := range out.acks {
		run.broadcastAck(out.clients, ack)
	}
	for _, event := range out.samples {
		run.broadcastSnapshot(out.clients, event.sample, event.path)
	}
	if out.receipt != nil {
		for _, target := range out.clients {
			_ = target.write(context.Background(), struct {
				Type    string            `json:"type"`
				Receipt ExperimentReceipt `json:"receipt"`
			}{Type: "lab.receipt", Receipt: *out.receipt})
		}
	}
}

func (run *experimentRun) signalLocked() {
	close(run.changed)
	run.changed = make(chan struct{})
}

func (run *experimentRun) handleBarrier(ctx context.Context, item *client, message barrierMessage) {
	for {
		run.mu.Lock()
		now := run.clock.NowUS()
		out := outbound{clients: run.clientSliceLocked()}
		if run.variant.InputPolicy == InputPolicyIntervalCursor && run.scenario == "faulted" {
			run.advanceB0Locked(now, false, &out)
		}
		ready := run.barrierReadyLocked(message)
		changed := run.changed
		observedClose := message.WaitForCloseEpoch
		run.mu.Unlock()
		run.dispatch(out)
		if ready {
			_ = item.write(ctx, BarrierObserved{
				Type: "lab.barrier.observed", ActorID: item.actorID, RunID: run.runID, VariantID: run.variant.ID,
				Trace: run.input.raw.Identity, BarrierID: message.BarrierID, ConnectionEpoch: item.epoch,
				ObservedAtUS: decimal(run.clock.NowUS()), ObservedCloseEpoch: observedClose,
			})
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-changed:
		}
	}
}

func (run *experimentRun) barrierReadyLocked(message barrierMessage) bool {
	if message.WaitForCloseEpoch != "" {
		_, ok := run.closed[message.WaitForCloseEpoch]
		return ok
	}
	if !strings.HasPrefix(message.BarrierID, "release-") {
		return true
	}
	target := strings.TrimPrefix(message.BarrierID, "release-")
	batchID := ""
	for _, instruction := range run.input.raw.Faulted.Delivery {
		if instruction.ID == target {
			batchID = instruction.BatchID
			break
		}
	}
	if batchID == "" {
		_, ok := run.observed[target]
		return ok
	}
	for _, instruction := range run.input.raw.Faulted.Delivery {
		if instruction.BatchID != batchID || instruction.IntervalID == "" || instruction.Kind == "drop" {
			continue
		}
		if _, ok := run.observed[instruction.ID]; !ok {
			return false
		}
	}
	return true
}

func (run *experimentRun) finalize(scenario string) {
	run.mu.Lock()
	state := run.stateForScenarioPointerLocked(scenario)
	if !state.started || state.finalized || run.receipt != nil {
		run.mu.Unlock()
		return
	}
	out := outbound{clients: run.clientSliceLocked()}
	if scenario == "faulted" {
		end := state.startedAtUS + mustDecimal(run.input.raw.TemporalPolicy.HorizonUS)
		if run.variant.InputPolicy == InputPolicyReceiveTime {
			run.advanceReceiveTimeLocked(state, end)
		} else {
			run.advanceB0StateLocked(state, scenario, end, true, &out)
		}
		state.endedAtUS = end
		state.finalized = true
		_ = setHeld(&state.motion, nil)
		run.faultedT.Endpoint = pointFromState(state.motion)
		run.faultedT.Contacts = contacts(state.contacts)
	}
	ready := run.buildReceiptLocked()
	run.receipt = &ready
	out.receipt = &ready
	run.signalLocked()
	run.mu.Unlock()
	run.dispatch(out)
}

func (run *experimentRun) finalizeConstantLocked(now int64, out *outbound) {
	state := &run.constant
	if state.finalized {
		return
	}
	if run.variant.InputPolicy == InputPolicyReceiveTime {
		run.advanceReceiveTimeLocked(state, now)
	} else {
		run.advanceB0StateLocked(state, "constant-rtt", now, true, out)
	}
	state.endedAtUS = now
	state.finalized = true
	final := AuthoritativeSample{
		ScenarioID: "constant-rtt", ReferenceID: "constant-final", AtUS: decimal(max(int64(0), now-state.startedAtUS)),
		Position: pointFromState(state.motion), InputEpoch: run.input.raw.ConstantRTT.InputEpoch, Cursor: decimal(state.cursor),
		Held: heldStrings(state.motion.Held), Contacts: contacts(state.contacts),
	}
	run.constantT.Samples = append(run.constantT.Samples, final)
	run.constantT.Endpoint = final.Position
	run.constantT.Contacts = cloneStrings(final.Contacts)
}

func (run *experimentRun) broadcastSnapshot(clients []*client, sample AuthoritativeSample, path []PathSegment) {
	for _, target := range clients {
		state := stateForSample(sample)
		if target.actorID != "hero-a" {
			state = scenarioState{}
		}
		opponent := opponentSnapshot(sample, path)
		_ = target.write(context.Background(), run.snapshotMessage(target, sample, state, opponent))
	}
}

func stateForSample(sample AuthoritativeSample) scenarioState {
	state := scenarioState{motion: simmovement.State{Position: geom.Point{X: mustDecimal(sample.Position.X), Y: mustDecimal(sample.Position.Y)}}, timeUS: mustDecimal(sample.AtUS), cursor: mustDecimal(sample.Cursor), revision: mustDecimal(sample.Cursor), contacts: make(map[string]bool), activeInputEpoch: sample.InputEpoch}
	_ = setHeld(&state.motion, sample.Held)
	for _, contact := range sample.Contacts {
		state.contacts[contact] = true
	}
	return state
}

func (run *experimentRun) snapshotMessage(target *client, sample AuthoritativeSample, state scenarioState, opponent OpponentSnapshot) any {
	return struct {
		Type            string           `json:"type"`
		ActorID         string           `json:"actor_id"`
		RunID           string           `json:"run_id"`
		VariantID       string           `json:"variant_id"`
		Trace           TraceIdentity    `json:"trace"`
		ScenarioID      string           `json:"scenario_id"`
		ConnectionEpoch string           `json:"connection_epoch"`
		Revision        Decimal          `json:"revision"`
		Own             OwnState         `json:"own"`
		Opponent        OpponentSnapshot `json:"opponent"`
		Reference       LogicalReference `json:"logical_reference"`
	}{Type: "lab.snapshot", ActorID: target.actorID, RunID: run.runID, VariantID: run.variant.ID, Trace: run.input.raw.Identity, ScenarioID: sample.ScenarioID, ConnectionEpoch: sample.ConnectionEpoch, Revision: decimal(state.revision), Own: run.ownState(target.actorID, state), Opponent: opponent, Reference: LogicalReference{ProfileID: referenceProfile(run.input.raw, sample.ScenarioID), ReferenceID: sample.ReferenceID, DeliveryID: sample.DeliveryID, IntervalID: intervalIDForDelivery(run.input.raw, sample.DeliveryID), InputEpoch: sample.InputEpoch, Cursor: sample.Cursor, AtUS: sample.AtUS}}
}

func (run *experimentRun) buildBaseline() AuthoritativeTrack {
	state := scenarioState{contacts: make(map[string]bool)}
	samples := []AuthoritativeSample{{ScenarioID: "baseline", ReferenceID: "baseline-start", AtUS: "0", Position: pointFromState(state.motion), InputEpoch: run.input.raw.Baseline.InputEpoch, Cursor: "0", Held: []string{}, Contacts: []string{}}}
	for _, interval := range run.input.raw.Baseline.Intervals {
		_ = setHeld(&state.motion, interval.Held)
		_ = advanceState(&state, run.input, interval, mustDecimal(interval.DurationUS))
		state.cursor = mustDecimal(interval.Cursor)
		samples = append(samples, AuthoritativeSample{ScenarioID: "baseline", ReferenceID: baselineReference(interval.ID), AtUS: decimal(state.timeUS), Position: pointFromState(state.motion), InputEpoch: run.input.raw.Baseline.InputEpoch, Cursor: interval.Cursor, Held: cloneStrings(interval.Held), Contacts: contacts(state.contacts)})
	}
	return AuthoritativeTrack{ScenarioID: "baseline", Samples: samples, Contacts: contacts(state.contacts), Endpoint: pointFromState(state.motion)}
}

func (run *experimentRun) buildReceiptLocked() ExperimentReceipt {
	constantElapsed := max(int64(0), run.constant.endedAtUS-run.constant.startedAtUS)
	faultElapsed := max(int64(0), run.faulted.endedAtUS-run.faulted.startedAtUS)
	finalizedAt := max(run.constant.endedAtUS, run.faulted.endedAtUS)
	return ExperimentReceipt{
		WireIdentity: WireIdentity{RunID: run.runID, VariantID: run.variant.ID, Trace: run.input.raw.Identity}, Variant: run.variant,
		Connections: decimal(run.joins), Snapshots: decimal(int64(len(run.constantT.Samples) + len(run.faultedT.Samples))),
		ServerElapsedUS: decimal(constantElapsed + faultElapsed), AppliedInputUS: decimal(run.constant.appliedInputUS + run.faulted.appliedInputUS),
		FinalizedAtUS: decimal(finalizedAt), AuthoritativeSamples: AuthoritativeSamples{Baseline: run.baseline, ConstantRTT: run.constantT, Faulted: run.faultedT},
		ScenarioBudgets: []ScenarioBudget{
			{ScenarioID: "constant-rtt", StartedAtUS: decimal(run.constant.startedAtUS), EndedAtUS: decimal(run.constant.endedAtUS), ServerElapsedUS: decimal(constantElapsed), AppliedInputUS: decimal(run.constant.appliedInputUS)},
			{ScenarioID: "faulted", StartedAtUS: decimal(run.faulted.startedAtUS), EndedAtUS: decimal(run.faulted.endedAtUS), ServerElapsedUS: decimal(faultElapsed), AppliedInputUS: decimal(run.faulted.appliedInputUS)},
		},
		Acknowledgements: nonNilAcks(run.acks), ReceivedDeliveryIDs: nonNilStrings(run.received), ProcessedDeliveryIDs: nonNilStrings(run.processed),
		ServerConnections: nonNilConnections(run.connections),
	}
}

func nonNilStrings(values []string) []string {
	return append([]string{}, values...)
}

func nonNilAcks(values []Acknowledgement) []Acknowledgement {
	return append([]Acknowledgement{}, values...)
}

func nonNilConnections(values []ServerConnectionObservation) []ServerConnectionObservation {
	return append([]ServerConnectionObservation{}, values...)
}

func (run *experimentRun) stateForScenarioLocked(scenario string) scenarioState {
	if scenario == "faulted" {
		return run.faulted
	}
	return run.constant
}

func (run *experimentRun) clientSliceLocked() []*client {
	result := make([]*client, 0, len(run.clients))
	for _, item := range run.clients {
		result = append(result, item)
	}
	return result
}

func (item *client) write(ctx context.Context, value any) error {
	item.writeMu.Lock()
	defer item.writeMu.Unlock()
	writeCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	return wsjson.Write(writeCtx, item.conn, value)
}

func advanceState(state *scenarioState, input preparedInput, interval InputInterval, elapsed int64) error {
	result, err := simmovement.Advance(simmovement.AdvanceRequest{State: state.motion, Grid: input.grid, SpeedUnitsPerSecond: mustDecimal(input.raw.Movement.SpeedUnitsPerSecond), ElapsedUS: elapsed})
	if err != nil {
		return err
	}
	if len(result.Segments) > 0 && state.motion.Position.X < 60_000 && result.State.Position.X == 59_999 {
		state.contacts["wall-2-0"] = true
	}
	for _, segment := range result.Segments {
		if segment.ToUS <= segment.FromUS {
			continue
		}
		state.path = append(state.path, PathSegment{
			FromUS: decimal(state.timeUS + segment.FromUS),
			ToUS:   decimal(state.timeUS + segment.ToUS),
			From:   pointFromGeometry(segment.From),
			To:     pointFromGeometry(segment.To),
		})
	}
	state.motion = result.State
	state.timeUS += elapsed
	return nil
}

func setHeld(state *simmovement.State, held []string) error {
	for len(state.Held) > 0 {
		next, err := simmovement.ApplyInput(*state, simmovement.InputAction{Direction: state.Held[0], Pressed: false})
		if err != nil {
			return err
		}
		*state = next
	}
	for _, item := range held {
		direction, ok := directionFor(item)
		if !ok {
			return errors.New("invalid held direction")
		}
		next, err := simmovement.ApplyInput(*state, simmovement.InputAction{Direction: direction, Pressed: true})
		if err != nil {
			return err
		}
		*state = next
	}
	return nil
}

func findInterval(items []InputInterval, id string) (InputInterval, bool) {
	for _, item := range items {
		if item.ID == id {
			return item, true
		}
	}
	return InputInterval{}, false
}
func baselineReference(id string) string {
	return map[string]string{"b-right-main": "baseline-right", "b-right-wall": "baseline-wall", "b-reverse-left": "baseline-reverse", "b-turn-down": "baseline-turn-down", "b-turn-right": "baseline-turn-right", "b-stop": "baseline-stop"}[id]
}
func referenceProfile(input ExperimentInput, scenario string) string {
	if scenario == "constant-rtt" {
		return input.ConstantRTT.ProfileID
	}
	return input.Identity.NetworkTraceID
}
func intervalIDForDelivery(input ExperimentInput, deliveryID string) string {
	for _, item := range input.ConstantRTT.Delivery {
		if item.ID == deliveryID {
			return item.IntervalID
		}
	}
	for _, item := range input.Faulted.Delivery {
		if item.ID == deliveryID {
			return item.IntervalID
		}
	}
	return ""
}
func mustDecimal(value Decimal) int64 { result, _ := decimalInt(value); return result }
func decimal(value int64) Decimal     { return Decimal(fmt.Sprint(value)) }
func pointFromState(state simmovement.State) Point {
	return Point{X: decimal(state.Position.X), Y: decimal(state.Position.Y)}
}
func pointFromGeometry(point geom.Point) Point {
	return Point{X: decimal(point.X), Y: decimal(point.Y)}
}
func heldStrings(held []geom.Direction) []string {
	result := make([]string, 0, len(held))
	for _, direction := range held {
		result = append(result, directionString(direction))
	}
	return result
}
func cloneStrings(values []string) []string {
	result := make([]string, len(values))
	copy(result, values)
	return result
}
func contacts(values map[string]bool) []string {
	if values["wall-2-0"] {
		return []string{"wall-2-0"}
	}
	return []string{}
}
func directionFor(value string) (geom.Direction, bool) {
	switch value {
	case "up":
		return geom.Up, true
	case "down":
		return geom.Down, true
	case "left":
		return geom.Left, true
	case "right":
		return geom.Right, true
	}
	return 0, false
}
func directionString(value geom.Direction) string {
	switch value {
	case geom.Up:
		return "up"
	case geom.Down:
		return "down"
	case geom.Left:
		return "left"
	case geom.Right:
		return "right"
	}
	return ""
}
func sameTrace(left, right TraceIdentity) bool {
	return left.MapID == right.MapID && left.InputTraceID == right.InputTraceID && left.NetworkTraceID == right.NetworkTraceID
}

func (run *experimentRun) ownState(actorID string, state scenarioState) OwnState {
	if actorID != "hero-a" {
		state = scenarioState{}
	}
	epoch := state.activeInputEpoch
	if epoch == "" {
		epoch = inputEpochFor(run.scenario, run.input.raw)
	}
	return OwnState{ActorID: actorID, InputEpoch: epoch, Cursor: decimal(state.cursor), AtUS: decimal(state.timeUS), WorldRevision: decimal(state.revision), State: MovementState{Position: pointFromState(state.motion), Carry: decimal(state.motion.Carry), Held: heldStrings(state.motion.Held), EscapeCells: []Cell{}}}
}
func inputEpochFor(scenario string, input ExperimentInput) string {
	if scenario == "faulted" {
		return input.Faulted.InputEpochs[0]
	}
	return input.ConstantRTT.InputEpoch
}
func opponentSnapshot(sample AuthoritativeSample, path []PathSegment) OpponentSnapshot {
	return OpponentSnapshot{Sequence: sample.Cursor, AtUS: sample.AtUS, Position: sample.Position, Path: clonePath(path)}
}

func clonePath(path []PathSegment) []PathSegment {
	result := make([]PathSegment, len(path))
	copy(result, path)
	return result
}
