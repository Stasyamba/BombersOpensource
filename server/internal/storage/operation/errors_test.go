package operation

import (
	"errors"
	"testing"
)

func TestPublicErrorsRemainDistinguishable(t *testing.T) {
	errorsUnderTest := []error{ErrConflict, ErrOutcomeUnknown, ErrStaleGeneration, ErrCommitResponseLost}
	for index, err := range errorsUnderTest {
		if err == nil || err.Error() == "" {
			t.Fatalf("public error %d = %v, want a distinct non-empty sentinel", index, err)
		}
		for previous := 0; previous < index; previous++ {
			if errors.Is(err, errorsUnderTest[previous]) {
				t.Fatalf("public error %v aliases %v", err, errorsUnderTest[previous])
			}
		}
	}
}
