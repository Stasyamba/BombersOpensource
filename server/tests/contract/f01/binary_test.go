package f01_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	listenAddrEnv      = "BOMBERS_LISTEN_ADDR"
	shutdownTimeoutEnv = "BOMBERS_SHUTDOWN_TIMEOUT"
	contractVersion    = "f01-contract-version"
)

var (
	serverRoot string
	binaryPath string
)

func TestMain(m *testing.M) {
	root, err := serverDirectory()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	serverRoot = root

	dir, err := os.MkdirTemp("", "bombers-f01-contract-")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create contract temp directory: %v\n", err)
		os.Exit(1)
	}
	binaryPath = filepath.Join(dir, "bombers")

	// F01 preserves the original bootstrap contract as a test fixture. The
	// production server has one entry point, cmd/playable.
	build := exec.Command("go", "build", "-trimpath", "-ldflags", "-X main.version="+contractVersion, "-o", binaryPath, "./tests/contract/f01/testdata/bootstrap")
	build.Dir = serverRoot
	build.Env = commandEnvironment(nil)
	if output, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build F01 contract binary: %v\n%s", err, output)
		os.Exit(1)
	}

	exitCode := m.Run()
	if err := os.RemoveAll(dir); err != nil {
		fmt.Fprintf(os.Stderr, "remove contract temp directory: %v\n", err)
		if exitCode == 0 {
			exitCode = 1
		}
	}
	os.Exit(exitCode)
}

func serverDirectory() (string, error) {
	workingDirectory, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("get contract test directory: %w", err)
	}
	return filepath.Clean(filepath.Join(workingDirectory, "../../..")), nil
}

func commandEnvironment(values map[string]string) []string {
	environment := make([]string, 0, len(os.Environ())+len(values))
	for _, value := range os.Environ() {
		if strings.HasPrefix(value, listenAddrEnv+"=") || strings.HasPrefix(value, shutdownTimeoutEnv+"=") {
			continue
		}
		environment = append(environment, value)
	}
	for key, value := range values {
		environment = append(environment, key+"="+value)
	}
	return environment
}

func TestCommandEnvironment_PreservesCallerGoCaches(t *testing.T) {
	t.Setenv("GOCACHE", "/caller/cache")
	t.Setenv("GOMODCACHE", "/caller/mod-cache")

	environment := commandEnvironment(nil)
	if got, want := environmentValue(environment, "GOCACHE"), "/caller/cache"; got != want {
		t.Errorf("GOCACHE = %q, want %q", got, want)
	}
	if got, want := environmentValue(environment, "GOMODCACHE"), "/caller/mod-cache"; got != want {
		t.Errorf("GOMODCACHE = %q, want %q", got, want)
	}
}

func environmentValue(environment []string, key string) string {
	prefix := key + "="
	for _, value := range environment {
		if strings.HasPrefix(value, prefix) {
			return strings.TrimPrefix(value, prefix)
		}
	}
	return ""
}
