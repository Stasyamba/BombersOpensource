//go:build integration

package l01_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestIntegrationL01TwoBrowserAB runs the isolated Vite/Playwright contract.
// Toolchain/cache configuration comes from the caller's reproducible environment.
func TestIntegrationL01TwoBrowserAB(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", "..", "..", ".."))
	cmd := exec.Command("npm", "exec", "--", "playwright", "test", "--config", "tests/component/l01/playwright.config.ts")
	cmd.Dir = filepath.Join(root, "web")
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("L01 native Go/two-browser contract failed: %v\n%s", err, output)
	}
}
