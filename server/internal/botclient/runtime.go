package botclient

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// RuntimeTiming uses local monotonic clocks only. None of these intervals
// measures the game's server-side command queue.
type RuntimeFrame struct {
	PublicFrame
	ArenaCode string `json:"arena_code"`
}

type RuntimeTiming struct{ SocketReadAt, QueuedAt, ProcessingAt, DispatchDone time.Time }
type RuntimeStats struct {
	ConnectionReset                                                                bool `json:"connection_reset"`
	Received, Replaced, Frames, Decisions, Urgent, Commands                        uint64
	DecodeMaxUS, ReceiveToProcessMaxUS, ClientQueueMaxUS, DispatchMaxUS, SendMaxUS int64
}
type RuntimeResult struct {
	ObservedTerminalPhase string
	ControllerError       bool
	Stats                 RuntimeStats
	Phase                 string
	Err                   error
}

// RuntimeOptions callbacks may only inspect/update bounded in-memory state.
// They must not perform I/O or wait for external work on the reader/actor path.
type RuntimeOptions struct {
	Controller   func(RuntimeFrame) (*OfflineController, error)
	Observe      func(RuntimeFrame, PlannedFrame, RuntimeTiming) error
	LeaseExpired func() bool
}
type receivedFrame struct {
	snapshot               RuntimeFrame
	socketReadAt, queuedAt time.Time
}

func enqueueReceivedLatest(updates chan receivedFrame, value receivedFrame) bool {
	replaced := false
	select {
	case updates <- value:
	default:
		select {
		case <-updates:
			replaced = true
		default:
		}
		select {
		case updates <- value:
		default:
		}
	}
	return replaced
}

type runtimeReader struct {
	terminalPhase      string
	updates            chan receivedFrame
	err                chan error
	done               chan struct{}
	received, replaced atomic.Uint64
	decodeMax          atomic.Int64
}

func newRuntimeReader(ctx context.Context, conn *websocket.Conn) *runtimeReader {
	reader := &runtimeReader{updates: make(chan receivedFrame, 1), err: make(chan error, 1), done: make(chan struct{})}
	go func() {
		defer close(reader.done)
		for {
			_, raw, err := conn.Read(ctx)
			readAt := time.Now()
			if err != nil {
				reader.err <- err
				return
			}
			var frame RuntimeFrame
			if json.Unmarshal(raw, &frame) == nil && frame.Type == "snapshot" {
				if frame.Phase != "playing" {
					reader.terminalPhase = frame.Phase
				}
				queuedAt := time.Now()
				reader.received.Add(1)
				for old := reader.decodeMax.Load(); queuedAt.Sub(readAt).Microseconds() > old; old = reader.decodeMax.Load() {
					if reader.decodeMax.CompareAndSwap(old, queuedAt.Sub(readAt).Microseconds()) {
						break
					}
				}
				if enqueueReceivedLatest(reader.updates, receivedFrame{frame, readAt, queuedAt}) {
					reader.replaced.Add(1)
				}
			}
		}
	}()
	return reader
}

// RunPublicConnection is the narrow existing WS data plane: one decoded latest
// mailbox, processing-time dispatcher and ordinary command writes. The caller
// owns admission and controller construction; this call owns reader cleanup.
func RunPublicConnection(ctx context.Context, conn *websocket.Conn, options RuntimeOptions) (result RuntimeResult) {
	if options.Controller == nil {
		result.Err = ErrOfflineFrame
		return
	}
	readCtx, cancel := context.WithCancel(ctx)
	reader := newRuntimeReader(readCtx, conn)
	defer func() {
		cancel()
		_ = conn.CloseNow()
		<-reader.done
		result.Stats.Received = reader.received.Load()
		result.Stats.Replaced = reader.replaced.Load()
		result.Stats.DecodeMaxUS = reader.decodeMax.Load()
		result.ObservedTerminalPhase = reader.terminalPhase
	}()
	heartbeat := time.NewTicker(5 * time.Second)
	defer heartbeat.Stop()
	leaseCheck := time.NewTicker(500 * time.Millisecond)
	defer leaseCheck.Stop()
	var controller *OfflineController
	send := func(value any) error {
		raw, _ := json.Marshal(value)
		writeCtx, stop := context.WithTimeout(ctx, 2*time.Second)
		defer stop()
		started := time.Now()
		err := conn.Write(writeCtx, websocket.MessageText, raw)
		result.Stats.SendMaxUS = max(result.Stats.SendMaxUS, time.Since(started).Microseconds())
		return err
	}
	for {
		select {
		case <-ctx.Done():
			result.Err = ctx.Err()
			return
		case <-leaseCheck.C:
			if options.LeaseExpired != nil && options.LeaseExpired() {
				result.Err = errors.New("bot client: expired lease")
				return
			}
		case err := <-reader.err:
			result.Err = err
			return
		case <-heartbeat.C:
			if err := send(map[string]any{"type": "heartbeat"}); err != nil {
				result.Err = err
				return
			}
		case envelope := <-reader.updates:
			snapshot := envelope.snapshot
			if snapshot.Phase != "playing" {
				result.Phase = snapshot.Phase
				return
			}
			if controller == nil {
				var err error
				controller, err = options.Controller(snapshot)
				if err != nil || controller == nil {
					if err == nil {
						err = ErrOfflineFrame
					}
					result.Err = err
					result.ControllerError = true
					return
				}
				controller.ResetConnection()
				result.Stats.ConnectionReset = true
			}
			commands, decided, urgent, timing := dispatchRuntime(controller, envelope, time.Now())
			if controller.control.compatibilityError != nil {
				result.Err = controller.control.compatibilityError
				result.ControllerError = true
				return
			}
			result.Stats.Frames++
			if decided {
				result.Stats.Decisions++
			}
			if urgent {
				result.Stats.Urgent++
			}
			result.Stats.ReceiveToProcessMaxUS = max(result.Stats.ReceiveToProcessMaxUS, timing.ProcessingAt.Sub(timing.SocketReadAt).Microseconds())
			result.Stats.ClientQueueMaxUS = max(result.Stats.ClientQueueMaxUS, timing.ProcessingAt.Sub(timing.QueuedAt).Microseconds())
			result.Stats.DispatchMaxUS = max(result.Stats.DispatchMaxUS, timing.DispatchDone.Sub(timing.ProcessingAt).Microseconds())
			for _, command := range commands {
				if err := send(command.wire()); err != nil {
					result.Err = err
					return
				}
				result.Stats.Commands++
			}
			if options.Observe != nil {
				frame := PlannedFrame{Decided: decided, Urgent: urgent, Commands: make([]Command, len(commands)), Adaptive: controller.control.adaptiveDiagnostics}
				for i, command := range commands {
					frame.Commands[i] = Command{command.kind, command.direction, command.item, command.pressed, command.cursor}
				}
				if err := options.Observe(snapshot, frame, timing); err != nil {
					result.Err = err
					result.ControllerError = true
					return
				}
			}
		}
	}
}

// The only behavior clock supplied to the shared controller is ProcessingAt.
func dispatchRuntime(controller *OfflineController, envelope receivedFrame, processingAt time.Time) ([]botCommand, bool, bool, RuntimeTiming) {
	timing := RuntimeTiming{SocketReadAt: envelope.socketReadAt, QueuedAt: envelope.queuedAt, ProcessingAt: processingAt}
	commands, decided, urgent := controller.control.onSnapshot(envelope.snapshot.PublicFrame, processingAt, controller.self)
	timing.DispatchDone = time.Now()
	return commands, decided, urgent, timing
}
