package telemetry

import "time"

// Clock is the concrete server telemetry epoch sampled by a match owner.
// A zero Origin represents disabled telemetry and reports zero elapsed time.
type Clock struct {
	Origin time.Time
	Epoch  string
}

func (clock Clock) NowMS() int64 { return clock.AtMS(time.Now()) }

// AtMS makes the clock's origin-relative rule explicit for deterministic
// match/telemetry tests while NowMS remains the runtime convenience call.
func (clock Clock) AtMS(at time.Time) int64 {
	if clock.Origin.IsZero() {
		return 0
	}
	return at.Sub(clock.Origin).Milliseconds()
}
