package skipped

import "testing"

func TestF07MandatoryAllSkippedNativeSuite(t *testing.T) {
	t.Skip("F07 fixture: the selected native suite contains only a skipped leaf")
}
