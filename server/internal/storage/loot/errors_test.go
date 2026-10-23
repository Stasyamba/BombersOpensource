package loot

import (
	"errors"
	"testing"
)

func TestPublicErrorsRemainDistinguishable(t *testing.T) {
	errs := []error{ErrAlreadyClaimed, ErrMatchNotRunning}
	for index, err := range errs {
		if err == nil || err.Error() == "" {
			t.Fatalf("public error %d = %v, want non-empty sentinel", index, err)
		}
		for earlier := 0; earlier < index; earlier++ {
			if errors.Is(err, errs[earlier]) {
				t.Fatalf("public error %v aliases %v", err, errs[earlier])
			}
		}
	}
}
