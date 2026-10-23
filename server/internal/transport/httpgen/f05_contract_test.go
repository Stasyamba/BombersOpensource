package httpgen

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestF05FixtureToolchainCalibration(t *testing.T) {
	root := repositoryRoot(t)
	fixture := filepath.Join(root, "tests", "fixtures", "F05", "stable-contract.openapi.json")
	fixtureBytes, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, required := range []string{"\"openapi\": \"3.1.0\"", "\"Idempotency-Key\"", "\"REQUEST_CONFLICT\"", "\"SESSION_EXPIRED\"", "\"OPERATION_UNKNOWN\"", "\"304\"", "Unchanged catalog; no response body", "\"204\"", "Session ended; no response body"} {
		if !bytes.Contains(fixtureBytes, []byte(required)) {
			t.Fatalf("fixture omits required stable contract marker %q", required)
		}
	}
	temp := t.TempDir()

	goFirst := filepath.Join(temp, "types-first.go")
	goSecond := filepath.Join(temp, "types-second.go")
	run(t, root, f05Go(t), "-C", filepath.Join(root, "server", "tools", "httpgen"), "tool", "oapi-codegen", "-generate", "types,skip-prune", "-package", "httpgenfixture", "-o", goFirst, fixture)
	run(t, root, f05Go(t), "-C", filepath.Join(root, "server", "tools", "httpgen"), "tool", "oapi-codegen", "-generate", "types,skip-prune", "-package", "httpgenfixture", "-o", goSecond, fixture)
	assertSameFile(t, goFirst, goSecond)
	run(t, root, f05Go(t), "-C", filepath.Join(root, "server", "tools", "httpgen"), "build", goFirst)
	generatedGo, err := os.ReadFile(goFirst)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"type Profile struct", "type Int64Decimal = string", "type ConfirmedMatchResult struct", "PriceMultiplier", "CrystalPrice"} {
		if !bytes.Contains(generatedGo, []byte(want)) {
			t.Fatalf("generated Go types omit exact string contract %q", want)
		}
	}
	for _, pattern := range []string{`Experience\s+Int64Decimal`, `Version\s+PositiveInt64Decimal`, `Amount\s+Int64Decimal`} {
		if !regexp.MustCompile(pattern).Match(generatedGo) {
			t.Fatalf("generated Go types omit %s", pattern)
		}
	}

	tsFirst := filepath.Join(temp, "types-first.ts")
	tsSecond := filepath.Join(temp, "types-second.ts")
	openapiTypescript := filepath.Join(root, "web", "node_modules", ".bin", "openapi-typescript")
	run(t, root, openapiTypescript, fixture, "-o", tsFirst)
	run(t, root, openapiTypescript, fixture, "-o", tsSecond)
	assertSameFile(t, tsFirst, tsSecond)
	run(t, root, filepath.Join(root, "web", "node_modules", ".bin", "tsc"), "--noEmit", "--strict", "--skipLibCheck", "--lib", "ES2022", tsFirst)

	run(t, filepath.Join(root, "server", "internal", "transport", "httpgen"), f05Node(t), "testdata/validate_fixture.mjs", fixture, filepath.Dir(fixture))
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test source")
	}
	return filepath.Clean(filepath.Join(filepath.Dir(file), "..", "..", "..", ".."))
}

func f05Go(t *testing.T) string {
	t.Helper()
	if value := os.Getenv("F05_GO"); value != "" {
		return value
	}
	if value := os.Getenv("GO_BIN"); value != "" {
		return value
	}
	program, err := exec.LookPath("go")
	if err != nil {
		t.Fatalf("Go SDK unavailable; put the pinned SDK on PATH or set GO_BIN: %v", err)
	}
	return program
}

func f05Node(t *testing.T) string {
	t.Helper()
	if value := os.Getenv("F05_NODE"); value != "" {
		return value
	}
	path, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func run(t *testing.T, dir, program string, args ...string) {
	t.Helper()
	command := exec.Command(program, args...)
	command.Dir = dir
	command.Env = append(os.Environ(),
		"GOTOOLCHAIN=local",
		"F05_WEB_NODE_MODULES="+filepath.Join(repositoryRoot(t), "web", "node_modules"),
	)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s failed: %v\n%s", program, strings.Join(args, " "), err, output)
	}
}

func assertSameFile(t *testing.T, first, second string) {
	t.Helper()
	left, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	right, err := os.ReadFile(second)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(left, right) {
		t.Fatalf("generator output differs: %s != %s", first, second)
	}
	if len(left) == 0 {
		t.Fatalf("generator produced empty output: %s", first)
	}
	if testing.Verbose() {
		fmt.Printf("stable generator output %s: %d bytes\n", filepath.Base(first), len(left))
	}
}
