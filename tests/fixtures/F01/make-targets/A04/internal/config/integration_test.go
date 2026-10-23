//go:build integration

package config

import "testing"

func TestIntegrationParent(t *testing.T) {
	t.Run("skipped_child", func(t *testing.T) {
		t.Skip("fixture has no executed integration leaf case")
	})
}
