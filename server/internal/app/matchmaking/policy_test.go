package matchmaking

import (
	"testing"
	"time"
)

func TestChoose(t *testing.T) {
	cases := []struct {
		name  string
		rooms []Candidate
		want  string
	}{
		{"fullest ready", []Candidate{{ID: "a", ReadyParticipants: 1, Members: 1, Capacity: 4, LowestLevel: 2, HighestLevel: 2, Waiting: true}, {ID: "b", ReadyParticipants: 2, Members: 2, Capacity: 4, LowestLevel: 2, HighestLevel: 3, Waiting: true}}, "b"},
		{"level guard before fullness", []Candidate{{ID: "a", ReadyParticipants: 3, Members: 3, Capacity: 4, LowestLevel: 10, HighestLevel: 10, Waiting: true}, {ID: "b", ReadyParticipants: 1, Members: 1, Capacity: 4, LowestLevel: 2, HighestLevel: 2, Waiting: true}}, "b"},
		{"stable tie", []Candidate{{ID: "b", ReadyParticipants: 1, Members: 1, Capacity: 4, LowestLevel: 2, HighestLevel: 2, Waiting: true}, {ID: "a", ReadyParticipants: 1, Members: 1, Capacity: 4, LowestLevel: 2, HighestLevel: 2, Waiting: true}}, "a"},
		{"older room first", []Candidate{{ID: "z", ReadyParticipants: 1, Members: 1, Capacity: 4, LowestLevel: 2, HighestLevel: 2, Waiting: true, OpenedAt: time.Unix(1, 0)}, {ID: "a", ReadyParticipants: 1, Members: 1, Capacity: 4, LowestLevel: 2, HighestLevel: 2, Waiting: true, OpenedAt: time.Unix(2, 0)}}, "z"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := Choose(tc.rooms, 2, 3)
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestStaggerAndFallback(t *testing.T) {
	base := time.Unix(100, 0)
	cfg := DefaultConfig()
	for _, tc := range []struct {
		elapsed                time.Duration
		nextDue                time.Duration
		assigned, participants int
		due                    int
		start                  bool
	}{
		{4 * time.Second, 5 * time.Second, 0, 1, 0, false}, {5 * time.Second, 5 * time.Second, 0, 1, 1, false}, {10 * time.Second, 10 * time.Second, 1, 2, 1, false}, {20 * time.Second, 15 * time.Second, 2, 2, 1, true}, {20 * time.Second, 15 * time.Second, 2, 1, 1, false},
	} {
		now := base.Add(tc.elapsed)
		if got := DueBots(now, base.Add(tc.nextDue), tc.assigned, tc.participants); got != tc.due {
			t.Fatalf("at %s due=%d want=%d", tc.elapsed, got, tc.due)
		}
		if got := MayStart(now, base, tc.participants, cfg); got != tc.start {
			t.Fatalf("at %s start=%v want=%v", tc.elapsed, got, tc.start)
		}
	}
}

func TestDueBotsNoCatchUpAfterLateAssignment(t *testing.T) {
	base := time.Unix(100, 0)
	late := base.Add(45 * time.Second)
	if got := DueBots(late, base.Add(5*time.Second), 0, 1); got != 1 {
		t.Fatalf("first late due=%d", got)
	}
	next := late.Add(5 * time.Second)
	if got := DueBots(late.Add(time.Second), next, 1, 2); got != 0 {
		t.Fatalf("next bot caught up after one second: %d", got)
	}
	if got := DueBots(next, next, 1, 2); got != 1 {
		t.Fatalf("next bot not due at actual interval: %d", got)
	}
}
