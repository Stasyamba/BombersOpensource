package f01_test

import (
	"os/exec"
	"strings"
	"testing"
)

func TestBombers_VersionRequiresNoConfiguration(t *testing.T) {
	command := exec.Command(binaryPath, "--version")
	command.Env = commandEnvironment(nil)

	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("bombers --version: %v\n%s", err, output)
	}
	if got, want := string(output), contractVersion+"\n"; got != want {
		t.Errorf("bombers --version output = %q, want %q", got, want)
	}
	if strings.Contains(string(output), "BOMBERS_") {
		t.Errorf("bombers --version output unexpectedly references configuration: %q", output)
	}
}
