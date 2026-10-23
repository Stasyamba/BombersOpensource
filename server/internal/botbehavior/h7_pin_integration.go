//go:build integration

package botbehavior

// IntegrationGoalPin owns only this diagnostic intervention. No field is
// exported through UtilityDefinition, descriptor, admission or live constructor.
type IntegrationGoalPin struct {
	state  string
	target Cell
	events []IntegrationPinEvent
	checks int
}

type IntegrationPinEvent struct {
	AtUS            int64
	State, Reason   string
	Before, After   AdaptiveMemory
	ExtraPathChecks int
	Route           []Cell
}

type IntegrationPinSnapshot struct {
	State           string
	Target          Cell
	Events          []IntegrationPinEvent
	ExtraPathChecks int
}

func NewIntegrationGoalPin(target Cell) *IntegrationGoalPin {
	return &IntegrationGoalPin{state: "not_started", target: target}
}
func (pin *IntegrationGoalPin) Snapshot() IntegrationPinSnapshot {
	events := append([]IntegrationPinEvent(nil), pin.events...)
	for i := range events {
		events[i].Route = append([]Cell(nil), events[i].Route...)
	}
	return IntegrationPinSnapshot{State: pin.state, Target: pin.target, Events: events, ExtraPathChecks: pin.checks}
}
func (pin *IntegrationGoalPin) terminal(state, reason string, at int64, before, after AdaptiveMemory) {
	// INVALID always wins data integrity. Other terminal navigation states are
	// immutable; later ordinary danger cannot rename arrival/failure.
	if pin.state == "invalid" || state != "invalid" && pin.state != "not_started" && pin.state != "active" {
		return
	}
	pin.state = state
	pin.events = append(pin.events, IntegrationPinEvent{AtUS: at, State: state, Reason: reason, Before: before, After: after, ExtraPathChecks: pin.checks})
}
func (pin *IntegrationGoalPin) Invalidate(reason string, at int64, memory AdaptiveMemory) {
	pin.terminal("invalid", reason, at, memory, memory)
}

// IntegrationDecidePinned preserves the exact common prefix once per Decide.
// On terminal/preemption it returns to ordinary choice in the SAME frame.
func (frame AdaptiveFrame) IntegrationDecidePinned(memory AdaptiveMemory, pin *IntegrationGoalPin) AdaptiveResult {
	if pin == nil {
		return frame.Decide(memory)
	}
	if pin.state != "not_started" && pin.state != "active" {
		return frame.Decide(memory)
	}
	if pin.state == "not_started" && (frame.board.now != 0 || frame.Urgent || !frame.board.self.Alive) {
		pin.Invalidate("initial_frame_not_fresh_alive_nonurgent", frame.board.now, memory)
		return frame.Decide(memory)
	}
	if pin.state == "active" && (frame.Urgent || !frame.board.self.Alive) {
		pin.terminal("interrupted", "urgent_or_dead", frame.board.now, memory, memory)
		return frame.Decide(memory)
	}
	before := memory
	return frame.decide(memory, func(board *adaptiveBoard, routes adaptiveRoutes, memory *AdaptiveMemory, diagnostics *AdaptiveDiagnostics) (Intent, bool) {
		at := board.now
		// Arrival precedes recovery/deadline and DOES NOT erase ordinary memory.
		// Fresh safety for current waypoint/target precedes arrival.
		if !adaptiveInside(pin.target) {
			pin.Invalidate("invalid_target", at, *memory)
			return Intent{}, false
		}
		target := adaptiveIndex(pin.target)
		safety := board.blocked[target] || board.bomb[target] || board.potential(target) > 0 || board.now+board.travelUS(routes.depth[target], pin.target)+adaptiveSpiralHorizonUS+adaptiveSpiralReserveUS >= board.closing[target]
		if pin.state == "active" && before.WaypointValid {
			if !adaptiveInside(before.Waypoint) {
				safety = true
			} else {
				index := adaptiveIndex(before.Waypoint)
				safety = safety || board.blocked[index] || board.bomb[index] || board.potential(index) > 0
			}
		}
		if pin.state == "active" && len(pin.events) > 0 {
			route := pin.events[len(pin.events)-1].Route
			start := 0
			for i, cell := range route {
				if cell == board.start {
					start = i
					break
				}
			}
			for _, cell := range route[start:] {
				if !adaptiveInside(cell) {
					safety = true
					break
				}
				index := adaptiveIndex(cell)
				if board.blocked[index] || board.bomb[index] || board.potential(index) > 0 || board.now+adaptiveSpiralReserveUS >= board.closing[index] {
					safety = true
					break
				}
			}
		}
		if pin.state == "active" && safety {
			pin.terminal("interrupted", "fresh_public_route_safety", at, before, *memory)
			return Intent{}, false
		}
		if board.start == pin.target && board.centreDistance(pin.target) <= adaptiveCentreTolerance {
			pin.terminal("arrived", "centre_reached_before_ordinary_choice", at, before, *memory)
			return Intent{}, false
		}
		if pin.state == "active" {
			ordinaryCompletion := diagnostics.RepeatApplied && before.RepeatPending && board.centreDistance(before.RepeatPendingCentre) <= adaptiveCentreTolerance
			recovery := diagnostics.RepeatDetected || diagnostics.RepeatCancelled == "stall" || (!ordinaryCompletion && (memory.BlockedValid && (!before.BlockedValid || memory.Blocked != before.Blocked || memory.BlockedUntilUS != before.BlockedUntilUS) || before.GoalValid && (!memory.GoalValid || memory.Goal != pin.target) || before.WaypointValid && !memory.WaypointValid))
			if recovery {
				pin.terminal("failed", "ordinary_recovery_removed_claim", at, before, *memory)
				return Intent{}, false
			}
		}
		if !routes.visited[target] {
			pin.terminal("failed", "no_route", at, before, *memory)
			return Intent{}, false
		}
		path := routes.path(target)
		pin.checks++
		previousAudit := board.audit
		board.audit = nil // diagnostic path cost belongs only to pin.checks
		admitted := board.validatePath(path, nil)
		board.audit = previousAudit
		if !admitted {
			state := "failed"
			if pin.state == "active" {
				state = "interrupted"
			}
			pin.terminal(state, "path_rejected_by_public_safety", at, before, *memory)
			return Intent{}, false
		}
		trialMemory, trialDiagnostics := *memory, *diagnostics
		board.audit = &trialDiagnostics
		intent := board.follow(path, &trialMemory, false)
		board.audit = diagnostics
		if intent.Direction == "" {
			pin.terminal("failed", "empty_direction_before_arrival", at, before, *memory)
			return Intent{}, false
		}
		if at >= 3_000_000 {
			pin.terminal("failed", "navigation_deadline", at, before, *memory)
			return Intent{}, false
		}
		*memory, *diagnostics = trialMemory, trialDiagnostics

		reason := "continuing_admitted_target"
		if pin.state == "not_started" {
			pin.state = "active"
			reason = "first_decide_target_admitted"
		}
		if len(pin.events) >= 255 {
			pin.Invalidate("pin_record_capacity", at, *memory)
			return Intent{}, false
		}
		pin.events = append(pin.events, IntegrationPinEvent{AtUS: at, State: "active", Reason: reason, Before: before, After: *memory, ExtraPathChecks: pin.checks, Route: append([]Cell(nil), path...)})
		diagnostics.Action, diagnostics.Reason, diagnostics.Safety = "position", "integration_pinned_navigation", "verified"
		diagnostics.Goal, diagnostics.RouteCells = pin.target, len(path)
		// Diagnostic target validation is counted separately, not ordinary cap12.
		diagnostics.Candidates = 0
		return intent, true
	})
}
