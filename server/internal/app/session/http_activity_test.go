package session

import (
	"context"
	"errors"
	"testing"
	"time"
)

type activityClock struct{ now time.Time }

func (clock *activityClock) Now() time.Time { return clock.now }

func TestAuthenticatedActivityDoesNotOccupyOrReplaceController(t *testing.T) {
	clock := &activityClock{now: time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)}
	manager := &Manager{clock: clock, sessions: map[string]*sessionState{"session": {id: "session", deadline: clock.now.Add(InactivityTimeout)}}}

	if err := manager.AuthenticatedActivity(context.Background(), "session"); err != nil {
		t.Fatalf("HTTP activity before attach: %v", err)
	}
	controller, err := manager.Attach(context.Background(), "session")
	if err != nil || controller.Epoch != 1 {
		t.Fatalf("attach after HTTP activity=%+v err=%v, want epoch 1", controller, err)
	}
	if err := manager.AuthenticatedActivity(context.Background(), "session"); err != nil {
		t.Fatalf("HTTP activity alongside controller: %v", err)
	}
	if _, err := manager.Attach(context.Background(), "session"); !errors.Is(err, ErrConnectionActive) {
		t.Fatalf("second controller error=%v, want ErrConnectionActive", err)
	}
	if err := manager.Activity(context.Background(), controller, AuthenticatedRequest); err != nil {
		t.Fatalf("original controller was replaced: %v", err)
	}
}

func TestConnectionFenceRevokesDetachedEpochBeforeNextAttach(t *testing.T) {
	clock := &activityClock{now: time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)}
	manager := &Manager{clock: clock, sessions: map[string]*sessionState{"session": {id: "session", deadline: clock.now.Add(InactivityTimeout)}}}
	first, err := manager.Attach(context.Background(), "session")
	firstView := first.Admission()
	if err != nil || !first.Active() || !firstView.Active() {
		t.Fatalf("first controller=%+v err=%v", first, err)
	}
	if err := manager.Detach(context.Background(), first); err != nil {
		t.Fatal(err)
	}
	if first.Active() || firstView.Active() {
		t.Fatal("detached controller fence remained active")
	}
	second, err := manager.Attach(context.Background(), "session")
	if err != nil || !second.Active() || !second.Admission().Active() || second.Epoch != first.Epoch+1 {
		t.Fatalf("replacement controller=%+v err=%v", second, err)
	}
}

func TestAuthenticatedActivityPreservesThirtySecondDeadlineBoundary(t *testing.T) {
	clock := &activityClock{now: time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)}
	manager := &Manager{clock: clock, sessions: map[string]*sessionState{"session": {id: "session", deadline: clock.now.Add(InactivityTimeout)}}}

	clock.now = clock.now.Add(InactivityTimeout)
	if err := manager.AuthenticatedActivity(context.Background(), "session"); err != nil {
		t.Fatalf("activity at exact deadline: %v", err)
	}
	clock.now = clock.now.Add(InactivityTimeout + time.Nanosecond)
	if err := manager.AuthenticatedActivity(context.Background(), "session"); !errors.Is(err, ErrExpired) {
		t.Fatalf("activity after deadline error=%v, want ErrExpired", err)
	}
}

func TestDeadlineHandleActivityAndActorClaimAreOneWayAtTheStrictBoundary(t *testing.T) {
	base := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)
	handle := NewDeadlineHandle(base.Add(InactivityTimeout))
	if _, renewed := handle.Renew(base.Add(InactivityTimeout)); !renewed {
		t.Fatal("activity at exact deadline was refused")
	}
	if _, expired := handle.ClaimExpired(base.Add(InactivityTimeout + time.Nanosecond)); expired {
		t.Fatal("actor claimed the old deadline after exact-boundary renewal")
	}

	late := NewDeadlineHandle(base.Add(InactivityTimeout))
	if _, expired := late.ClaimExpired(base.Add(InactivityTimeout + time.Nanosecond)); !expired {
		t.Fatal("actor did not claim after deadline")
	}
	if _, renewed := late.Renew(base.Add(2 * InactivityTimeout)); renewed {
		t.Fatal("activity revived an actor-claimed deadline")
	}
}

func TestDeadlineHandleOutOfOrderRenewalCannotShortenLaterActivity(t *testing.T) {
	base := time.Date(2026, 9, 16, 12, 0, 0, 0, time.UTC)
	handle := NewDeadlineHandle(base.Add(InactivityTimeout))
	later := base.Add(10 * time.Second)
	if deadline, renewed := handle.Renew(later); !renewed || !deadline.Equal(later.Add(InactivityTimeout)) {
		t.Fatalf("later renewal deadline=%v renewed=%t", deadline, renewed)
	}
	earlier := base.Add(5 * time.Second)
	if deadline, renewed := handle.Renew(earlier); !renewed || !deadline.Equal(later.Add(InactivityTimeout)) {
		t.Fatalf("out-of-order renewal shortened deadline=%v renewed=%t", deadline, renewed)
	}
}
