package app

import (
	"errors"
	"testing"
)

func TestSessionFailurePreservesCauseAndStage(t *testing.T) {
	cause := errors.New("session expired")
	err := SessionFailure(cause)
	if !errors.Is(err, cause) {
		t.Fatalf("wrapped error=%v does not preserve %v", err, cause)
	}
	var sessionFailure *SessionError
	if !errors.As(err, &sessionFailure) {
		t.Fatalf("wrapped error=%T does not retain SessionError stage", err)
	}
	if SessionFailure(nil) != nil {
		t.Fatal("nil session failure must remain nil")
	}
}
