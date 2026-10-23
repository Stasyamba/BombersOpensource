package result

import "testing"

func TestPublicErrorsRemainDistinguishable(t *testing.T) {
	for _, err := range []error{ErrMatchTerminal} {
		if err == nil || err.Error() == "" {
			t.Fatalf("public error=%v, want a non-empty sentinel", err)
		}
	}
}
