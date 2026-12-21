// F07 acceptance tests are black-box tests for tools/ci/f07_verify.go.
// They intentionally fail until F07-C implements that entrypoint.
package f07acceptance

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	sentinelCredential    = "F07_TEST_SENTINEL_DO_NOT_LOG"
	acceptedPostgresImage = "postgres:18.1-trixie@sha256:1090bc3a8ccfb0b55f78a494d76f8d603434f7e4553543d6e807bc7bd6bbd17f"
)

var runSequence atomic.Uint64

type report struct {
	Outcome          string           `json:"outcome"`
	Readiness        string           `json:"readiness"`
	ExecutionContext string           `json:"execution_context"`
	SourceRevision   string           `json:"source_revision"`
	RunID            string           `json:"run_id"`
	ArtifactRoot     string           `json:"artifact_root"`
	Checks           []checkReport    `json:"checks"`
	DeferredChecks   []checkReport    `json:"deferred_checks"`
	PinChecks        []pinCheckReport `json:"pin_checks"`
	Artifacts        []artifactReport `json:"artifacts"`
}

type checkReport struct {
	ID              string  `json:"id"`
	State           string  `json:"state"`
	ExitCode        *int    `json:"exit_code"`
	ExecutedCases   *int    `json:"executed_cases"`
	PassedCases     *int    `json:"passed_cases"`
	SkippedCases    *int    `json:"skipped_cases"`
	EvidenceSource  string  `json:"evidence_source"`
	FailureCategory string  `json:"failure_category"`
	Receipt         receipt `json:"receipt"`
	StdoutPath      string  `json:"stdout_artifact_path"`
	StderrPath      string  `json:"stderr_artifact_path"`
	StdoutSHA256    string  `json:"stdout_artifact_sha256"`
	StderrSHA256    string  `json:"stderr_artifact_sha256"`
	RedactionCount  *int    `json:"redaction_count"`
}

type receipt struct {
	Kind             string `json:"kind"`
	Execution        string `json:"execution"`
	CreatedByRun     bool   `json:"created_by_run"`
	ResourceID       string `json:"resource_id"`
	Isolation        string `json:"isolation"`
	TeardownComplete bool   `json:"teardown_complete"`
	ArtifactPath     string `json:"artifact_path"`
	LifecyclePath    string `json:"lifecycle_artifact_path"`
	ArtifactSHA256   string `json:"artifact_sha256"`
	LifecycleSHA256  string `json:"lifecycle_sha256"`
	RunID            string `json:"run_id"`
	SourceRevision   string `json:"source_revision"`
	Image            string `json:"image"`
	ChildExitCode    *int   `json:"child_exit_code"`
	ExecutedCases    *int   `json:"executed_cases"`
	SkippedCases     *int   `json:"skipped_cases"`
	BrowserName      string `json:"browser_name"`
}

type pinCheckReport struct {
	ChildExitCode  *int     `json:"child_exit_code"`
	Name           string   `json:"name"`
	Expected       string   `json:"expected"`
	Actual         string   `json:"actual"`
	State          string   `json:"state"`
	Challenge      string   `json:"challenge"`
	ArtifactPath   string   `json:"probe_artifact_path"`
	ArtifactSHA256 string   `json:"probe_artifact_sha256"`
	EvidenceSource string   `json:"evidence_source"`
	ProbeCommand   []string `json:"probe_command"`
}

type artifactReport struct {
	Path           string `json:"path"`
	SourceRevision string `json:"source_revision"`
	SHA256         string `json:"sha256"`
}

type pinExpectation struct {
	name     string
	expected string
}

func TestF07K01SyntheticMandatoryFailureMakesEntrypointRed(t *testing.T) {
	result := runFixture(t, "mandatory-synthetic-failure.json", "current")
	if result.exitCode == 0 {
		t.Fatal("F07-K01: mandatory synthetic child exit 47 made the entrypoint pass")
	}
	report, _ := result.readReport(t)
	if report.Outcome != "FAILED" {
		t.Fatalf("F07-K01 outcome = %q, want FAILED", report.Outcome)
	}
	check := findCheck(t, report.Checks, "synthetic-contract-failure")
	if check.State != "failed" || check.ExitCode == nil || *check.ExitCode != 47 {
		t.Fatalf("F07-K01 child result = %#v, want executed failed child exit 47", check)
	}
	if check.EvidenceSource != "synthetic_orchestration_probe" {
		t.Fatalf("F07-K01 evidence source = %q, want synthetic_orchestration_probe", check.EvidenceSource)
	}
}

func TestF07K01EmptyMandatoryNativeSuiteCannotPass(t *testing.T) {
	result := runFixture(t, "mandatory-empty-go-suite.json", "current")
	if result.exitCode == 0 {
		t.Fatal("F07-K01: zero-case mandatory Go selection made the entrypoint pass")
	}
	report, _ := result.readReport(t)
	check := findCheck(t, report.Checks, "empty-native-go-suite")
	if check.State != "failed" || check.ExecutedCases == nil || *check.ExecutedCases != 0 {
		t.Fatalf("F07-K01 empty suite = %#v, want failed with zero derived cases", check)
	}
	if check.PassedCases == nil || *check.PassedCases != 0 || check.SkippedCases == nil || *check.SkippedCases != 0 {
		t.Fatalf("F07-K01 empty suite counts = %#v, want zero passed and skipped", check)
	}
	if check.EvidenceSource != "go_test_json" || check.FailureCategory != "empty_mandatory_suite" {
		t.Fatalf("F07-K01 empty suite evidence = %#v, want native Go JSON empty-suite failure", check)
	}
}

func TestF07K01AllSkippedMandatoryNativeSuiteCannotPass(t *testing.T) {
	result := runFixture(t, "mandatory-all-skipped-go-suite.json", "current")
	if result.exitCode == 0 {
		t.Fatal("F07-K01: all-skipped mandatory Go suite made the entrypoint pass")
	}
	report, _ := result.readReport(t)
	check := findCheck(t, report.Checks, "all-skipped-native-go-suite")
	if check.State != "failed" || check.EvidenceSource != "go_test_json" || check.FailureCategory != "all_skipped_mandatory_suite" {
		t.Fatalf("F07-K01 all-skipped suite = %#v, want failed native all-skipped result", check)
	}
	if check.PassedCases == nil || *check.PassedCases != 0 || check.SkippedCases == nil || *check.SkippedCases == 0 {
		t.Fatalf("F07-K01 all-skipped counts = %#v, want zero passed and positive skipped", check)
	}
}

func TestF07K02EachAcceptedPinMismatchFailsIndependently(t *testing.T) {
	accepted := []pinExpectation{
		{name: "go", expected: "1.26.12"},
		{name: "node", expected: "22.20.0"},
		{name: "npm", expected: "10.9.3"},
		{name: "postgres_image", expected: acceptedPostgresImage},
		{name: "golangci_lint", expected: "2.12.2"},
		{name: "govulncheck", expected: "1.8.0"},
	}
	for _, pinCase := range accepted {
		t.Run(pinCase.name, func(t *testing.T) {
			manifest := loadObjectFixture(t, "pin-mismatch-template.json")
			probes := newPinProbes(t, accepted, pinCase.name)
			manifest["probes"] = probes.manifestValue
			result := runManifestObject(t, manifest, "current", nil)
			if result.exitCode == 0 {
				t.Fatalf("F07-K02: probe-reported %s mismatch made the entrypoint pass", pinCase.name)
			}
			report, _ := result.readReport(t)
			for _, expectedPin := range accepted {
				pin := findPin(t, report.PinChecks, expectedPin.name)
				wantActual := expectedPin.expected
				wantState := "matched"
				if expectedPin.name == pinCase.name {
					wantActual = "F07-intentional-mismatch"
					wantState = "mismatch"
				}
				if pin.State != wantState || pin.Expected != expectedPin.expected || pin.Actual != wantActual || pin.Challenge != result.challenge || pin.ChildExitCode == nil || *pin.ChildExitCode != 0 || pin.EvidenceSource != "test_owned_version_probe" || !slices.Equal(pin.ProbeCommand, probes.commands[expectedPin.name]) {
					t.Fatalf("F07-K02 probe for %s = %#v, want %s actual %q with challenge", expectedPin.name, pin, wantState, wantActual)
				}
				assertProbeArtifact(t, result, pin, wantActual)
			}
		})
	}
}

func TestF07K02FirstFullStageRequiresRealPostgresAndBrowserReceipts(t *testing.T) {
	result := runFixture(t, "full-stage.json", "full")
	if result.exitCode == 0 {
		t.Fatal("F07-K02: full stage passed while F05 HTTP generation remains unavailable")
	}
	report, raw := result.readReport(t)
	if report.Readiness != "STAGED_NOT_READY" {
		t.Fatalf("F07-K02 full-stage readiness = %q, want STAGED_NOT_READY until F05", report.Readiness)
	}
	if report.RunID != result.runID || report.SourceRevision != result.sourceRevision || report.ArtifactRoot != result.artifactDir {
		t.Fatalf("F07-K02 report invocation binding = run %q revision %q root %q", report.RunID, report.SourceRevision, report.ArtifactRoot)
	}
	postgres := findCheck(t, report.Checks, "go-postgres-integration")
	if postgres.State != "passed" || postgres.EvidenceSource != "postgresql_receipt" || postgres.Receipt.Kind != "postgresql" || postgres.Receipt.Execution != "real" || !postgres.Receipt.CreatedByRun || postgres.Receipt.ResourceID == "" || postgres.Receipt.Isolation == "" || !postgres.Receipt.TeardownComplete || postgres.Receipt.ArtifactPath == "" || postgres.Receipt.LifecyclePath == "" || postgres.Receipt.ArtifactSHA256 == "" || postgres.Receipt.LifecycleSHA256 == "" || postgres.Receipt.RunID != result.runID || postgres.Receipt.SourceRevision != result.sourceRevision || postgres.Receipt.Image != acceptedPostgresImage || postgres.Receipt.ChildExitCode == nil || *postgres.Receipt.ChildExitCode != 0 {
		t.Fatalf("F07-K02 PostgreSQL receipt = %#v, want run-owned real isolated lifecycle", postgres)
	}
	browser := findCheck(t, report.Checks, "web-browser")
	if browser.State != "passed" || browser.EvidenceSource != "playwright_receipt" || browser.Receipt.Kind != "playwright" || browser.Receipt.Execution != "real_browser" || browser.Receipt.BrowserName != "chromium" || browser.ExecutedCases == nil || *browser.ExecutedCases == 0 || browser.Receipt.ArtifactPath == "" || browser.Receipt.ArtifactSHA256 == "" || browser.Receipt.RunID != result.runID || browser.Receipt.SourceRevision != result.sourceRevision || browser.Receipt.ChildExitCode == nil || *browser.Receipt.ChildExitCode != 0 {
		t.Fatalf("F07-K02 browser receipt = %#v, want real nonempty Playwright execution", browser)
	}
	if postgres.Receipt.ArtifactPath == postgres.Receipt.LifecyclePath || postgres.Receipt.ArtifactPath == browser.Receipt.ArtifactPath || postgres.Receipt.LifecyclePath == browser.Receipt.ArtifactPath {
		t.Fatalf("F07-K02 receipts reused an artifact path: postgres=%q lifecycle=%q browser=%q", postgres.Receipt.ArtifactPath, postgres.Receipt.LifecyclePath, browser.Receipt.ArtifactPath)
	}
	parseGoIntegrationReceipt(t, result, postgres)
	parsePostgresLifecycleReceipt(t, result, postgres.Receipt)
	parsePlaywrightReceipt(t, result, browser)
	assertActualPinnedProbes(t, result, report.PinChecks)
	assertNoSentinel(t, result, raw, report)
}

func TestF07K02FailedProbeCannotMatchExpectedVersion(t *testing.T) {
	manifest := loadObjectFixture(t, "pin-mismatch-template.json")
	probes := newPinProbes(t, []pinExpectation{
		{name: "go", expected: "1.26.12"}, {name: "node", expected: "22.20.0"}, {name: "npm", expected: "10.9.3"},
		{name: "postgres_image", expected: acceptedPostgresImage}, {name: "golangci_lint", expected: "2.12.2"}, {name: "govulncheck", expected: "1.8.0"},
	}, "")
	path := probes.commands["go"][0]
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(contents, []byte("exit 23\n")...), 0o700); err != nil {
		t.Fatal(err)
	}
	manifest["probes"] = probes.manifestValue
	result := runManifestObject(t, manifest, "current", nil)
	if result.exitCode == 0 {
		t.Fatal("F07-K02: failed version command made the entrypoint pass")
	}
	report, _ := result.readReport(t)
	pin := findPin(t, report.PinChecks, "go")
	if pin.State != "failed" || pin.Expected != "1.26.12" || pin.ChildExitCode == nil || *pin.ChildExitCode != 23 || pin.EvidenceSource != "test_owned_version_probe" || !slices.Equal(pin.ProbeCommand, probes.commands["go"]) {
		t.Fatalf("F07-K02 failed probe with valid version output = %#v", pin)
	}
	assertProbeArtifact(t, result, pin, "1.26.12")
}

func TestF07K02PostgresWaitsForPublishedTCPDuringSlowInitialization(t *testing.T) {
	root := repositoryRoot(t)
	realDocker, err := exec.LookPath("docker")
	if err != nil {
		t.Fatalf("find real Docker for controlled PostgreSQL initialization: %v", err)
	}
	fixture := filepath.Join(root, "tests", "fixtures", "F07", "postgres-readiness")
	consumer := filepath.Join(t.TempDir(), "published-tcp.test")
	// Compile before starting PostgreSQL so compilation time cannot hide an
	// early handoff from the temporary Unix-only initialization server.
	build := exec.Command("go", "test", "-mod=readonly", "-tags=integration", "-c", "-o", consumer, filepath.Join(fixture, "consumer_test.go"))
	build.Dir = filepath.Join(root, "server")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build actual PostgreSQL readiness consumer: %v\n%s", err, output)
	}

	initDirectory := t.TempDir()
	if err := os.Chmod(initDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	initSQL, err := os.ReadFile(filepath.Join(fixture, "hold-init.sql"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(initDirectory, "01-hold-init.sql"), initSQL, 0o644); err != nil {
		t.Fatal(err)
	}
	wrapperDirectory := t.TempDir()
	wrapper := strings.Join([]string{
		"#!/bin/sh",
		"set -eu",
		"f07_owned=false",
		"for argument do",
		"  if [ \"$argument\" = bombers.f07.owner=f07_verify ]; then f07_owned=true; fi",
		"done",
		"if [ \"$1\" = run ] && [ \"$f07_owned\" = true ]; then",
		"  shift",
		"  exec \"$F07_REAL_DOCKER\" run --mount \"type=bind,src=$F07_INIT_DIRECTORY,dst=/docker-entrypoint-initdb.d,readonly\" \"$@\"",
		"fi",
		"exec \"$F07_REAL_DOCKER\" \"$@\"",
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(wrapperDirectory, "docker"), []byte(wrapper), 0o700); err != nil {
		t.Fatal(err)
	}

	manifest := loadObjectFixture(t, "full-stage.json")
	manifest["checks"] = []any{map[string]any{
		"id": "go-postgres-integration", "kind": "go_test_json", "required": true,
		"working_directory": "server", "requires": []string{"postgres"},
		"command": []string{"go", "tool", "test2json", "-t", "-p", "f07-readiness-consumer", consumer,
			"-test.v", "-test.count=1", "-test.run", "^TestIntegrationF07PublishedTCPReady$"},
	}}
	result := runManifestObject(t, manifest, "full", []string{
		"PATH=" + wrapperDirectory + string(os.PathListSeparator) + os.Getenv("PATH"),
		"F07_REAL_DOCKER=" + realDocker,
		"F07_INIT_DIRECTORY=" + initDirectory,
	})
	report, raw := result.readReport(t)
	postgres := findCheck(t, report.Checks, "go-postgres-integration")
	if postgres.State != "passed" || postgres.Receipt.ChildExitCode == nil || *postgres.Receipt.ChildExitCode != 0 {
		exitCode := -1
		if postgres.Receipt.ChildExitCode != nil {
			exitCode = *postgres.Receipt.ChildExitCode
		}
		consumerOutput := freshRunArtifact(t, result, postgres.Receipt.ArtifactPath, postgres.Receipt.ArtifactSHA256)
		t.Fatalf("F07-K02 handed the published TCP endpoint to its consumer before final PostgreSQL readiness: state=%q child_exit=%d; native consumer:\n%s",
			postgres.State, exitCode, consumerOutput)
	}
	if postgres.ExecutedCases == nil || *postgres.ExecutedCases != 1 || postgres.SkippedCases == nil || *postgres.SkippedCases != 0 {
		t.Fatalf("controlled real PostgreSQL consumer counts = %#v, want one executed leaf and zero skips", postgres)
	}
	parseGoIntegrationReceipt(t, result, postgres)
	parsePostgresLifecycleReceipt(t, result, postgres.Receipt)
	assertActualPinnedProbes(t, result, report.PinChecks)
	assertNoSentinel(t, result, raw, report)
	if result.exitCode == 0 || report.Readiness != "STAGED_NOT_READY" {
		t.Fatal("the focused readiness regression must retain the separate unavailable-F05 stage")
	}
}

func TestF07K02SentinelCredentialIsRedactedFromReportsAndArtifacts(t *testing.T) {
	manifest := loadObjectFixture(t, "safe-artifact.json")
	emitter := newSentinelEmitter(t)
	manifest["checks"] = []any{map[string]any{
		"id": "sentinel-redaction", "kind": "synthetic_orchestration_probe", "required": true,
		"working_directory": ".", "command": []any{emitter},
	}}
	manifest["artifacts"] = []any{map[string]any{"path": "sentinel-retained.raw"}}
	result := runManifestObject(t, manifest, "current", nil)
	if result.exitCode != 0 {
		t.Fatalf("F07-K02 sentinel redaction run exit = %d, want 0; output:\n%s", result.exitCode, result.output)
	}
	report, raw := result.readReport(t)
	assertNoSentinel(t, result, raw, report)
	check := findCheck(t, report.Checks, "sentinel-redaction")
	if check.State != "passed" || check.RedactionCount == nil || *check.RedactionCount < 3 || check.StdoutPath == "" || check.StderrPath == "" || check.StdoutSHA256 == "" || check.StderrSHA256 == "" {
		t.Fatalf("F07-K02 sentinel result = %#v, want passed redaction evidence for all channels", check)
	}
	if !strings.Contains(string(raw), "F07_REDACTED") {
		t.Fatal("F07-K02 report did not retain a redaction marker")
	}
	assertRedactedArtifact(t, result, check.StdoutPath, check.StdoutSHA256)
	assertRedactedArtifact(t, result, check.StderrPath, check.StderrSHA256)
	retained := findArtifact(t, report.Artifacts, "sentinel-retained.raw")
	assertRedactedArtifact(t, result, retained.Path, retained.SHA256)
}

func TestF07SentinelEmitterWritesEveryChannel(t *testing.T) {
	emitter := newSentinelEmitter(t)
	retained := filepath.Join(t.TempDir(), "retained.raw")
	command := exec.Command(emitter)
	command.Env = append(os.Environ(), "F07_TEST_SENTINEL="+sentinelCredential, "F07_RETAINED_ARTIFACT="+retained)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil || !strings.Contains(stdout.String(), sentinelCredential) || !strings.Contains(stderr.String(), sentinelCredential) {
		t.Fatalf("controlled sentinel emitter output = stdout:%q stderr:%q err=%v", stdout.String(), stderr.String(), err)
	}
	contents, err := os.ReadFile(retained)
	if err != nil || !strings.Contains(string(contents), sentinelCredential) {
		t.Fatalf("controlled sentinel emitter retained artifact = %q, err=%v", contents, err)
	}
}

func TestF07PinProbeWrappersEmitChallenge(t *testing.T) {
	pins := []pinExpectation{{name: "go", expected: "1.26.12"}, {name: "postgres_image", expected: acceptedPostgresImage}}
	probes := newPinProbes(t, pins, "")
	for _, raw := range probes.manifestValue {
		probe := raw.(map[string]any)
		path := probe["command"].([]any)[0].(string)
		command := exec.Command(path)
		command.Env = append(os.Environ(), "F07_PROBE_CHALLENGE=static-probe-challenge")
		output, err := command.Output()
		if err != nil || !strings.Contains(string(output), "challenge=static-probe-challenge pin="+probe["pin"].(string)) {
			t.Fatalf("probe %s output = %q, err=%v", probe["pin"], output, err)
		}
	}
}

func TestF07K03CurrentEvidenceIsLocalAndHTTPGenerationStaysNotReady(t *testing.T) {
	result := runFixture(t, "current-stage.json", "current")
	if result.exitCode != 0 {
		t.Fatalf("F07-K03 current staged F03 check exit = %d, want 0; output:\n%s", result.exitCode, result.output)
	}
	report, _ := result.readReport(t)
	if report.Outcome != "CURRENT_STAGE_PASS" || report.Readiness != "STAGED_NOT_READY" {
		t.Fatalf("F07-K03 staged result = outcome %q readiness %q, want CURRENT_STAGE_PASS/STAGED_NOT_READY", report.Outcome, report.Readiness)
	}
	if report.ExecutionContext != "local" || report.SourceRevision != result.sourceRevision {
		t.Fatalf("F07-K03 execution context/revision = %q/%q, want local/%q", report.ExecutionContext, report.SourceRevision, result.sourceRevision)
	}
	f03 := findCheck(t, report.Checks, "f03-go-fixture-contract")
	if f03.State != "passed" || f03.ExecutedCases == nil || *f03.ExecutedCases == 0 || f03.EvidenceSource != "go_test_json" {
		t.Fatalf("F07-K03 F03 evidence = %#v, want passed nonempty native Go JSON evidence", f03)
	}
	http := findCheck(t, report.DeferredChecks, "public-http-generation")
	if http.State != "unavailable_until_f05" {
		t.Fatalf("F07-K03 HTTP generation state = %q, want unavailable_until_f05", http.State)
	}
	full := runFixture(t, "current-stage.json", "full")
	if full.exitCode == 0 {
		t.Fatal("F07-K03: full readiness passed while required public HTTP generation is unavailable")
	}
}

func TestF07K03RejectsEachHostileHTTPGenerationClaim(t *testing.T) {
	cases := []struct {
		category string
		fixture  string
	}{
		{category: "missing", fixture: "http-generation-missing.json"},
		{category: "empty", fixture: "http-generation-empty.json"},
		{category: "any", fixture: "http-generation-any.json"},
		{category: "stale", fixture: "http-generation-stale.json"},
		{category: "unverified-regeneration", fixture: "http-generation-unverified-regeneration.json"},
	}
	for _, hostileCase := range cases {
		t.Run(hostileCase.category, func(t *testing.T) {
			result := runFixture(t, hostileCase.fixture, "full")
			if result.exitCode == 0 {
				t.Fatalf("F07-K03: hostile %s HTTP generation claim made full readiness pass", hostileCase.category)
			}
			report, _ := result.readReport(t)
			http := findCheck(t, report.DeferredChecks, "public-http-generation")
			if report.Readiness != "STAGED_NOT_READY" || http.State != "unavailable_until_f05" || http.FailureCategory != "http_generation_"+strings.ReplaceAll(hostileCase.category, "-", "_") {
				t.Fatalf("F07-K03 hostile %s result = readiness %q check %#v", hostileCase.category, report.Readiness, http)
			}
		})
	}
}

func TestF07K03RejectsArtifactPathTraversalIndependently(t *testing.T) {
	result := runFixture(t, "artifact-path-traversal.json", "current")
	if result.exitCode == 0 {
		t.Fatal("F07-K03: traversal artifact made the entrypoint pass")
	}
	report, _ := result.readReport(t)
	artifact := findCheck(t, report.Checks, "artifact-retention")
	if artifact.FailureCategory != "artifact_path_traversal" {
		t.Fatalf("F07-K03 traversal failure = %#v, want artifact_path_traversal", artifact)
	}
}

func TestF07K03RejectsForeignArtifactRevisionIndependently(t *testing.T) {
	result := runFixture(t, "artifact-foreign-revision.json", "current")
	if result.exitCode == 0 {
		t.Fatal("F07-K03: foreign artifact revision made the entrypoint pass")
	}
	report, _ := result.readReport(t)
	artifact := findCheck(t, report.Checks, "artifact-retention")
	if artifact.FailureCategory != "artifact_foreign_revision" {
		t.Fatalf("F07-K03 foreign-revision failure = %#v, want artifact_foreign_revision", artifact)
	}
}

func TestF07K03SafeArtifactHasActualDigestAndRevision(t *testing.T) {
	result := runFixture(t, "safe-artifact.json", "current")
	if result.exitCode != 0 {
		t.Fatalf("F07-K03 safe artifact exit = %d, want 0; output:\n%s", result.exitCode, result.output)
	}
	report, _ := result.readReport(t)
	artifact := findArtifact(t, report.Artifacts, "tests/fixtures/F07/retained-artifact.txt")
	contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), artifact.Path))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(contents)
	if artifact.SourceRevision != result.sourceRevision || artifact.SHA256 != hex.EncodeToString(digest[:]) {
		t.Fatalf("F07-K03 safe artifact = %#v, want actual revision %q and content digest", artifact, result.sourceRevision)
	}
}

func TestF07FixturesCannotClaimExecutionOrContainCredentials(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join(repositoryRoot(t), "tests", "fixtures", "F07"))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), "tests", "fixtures", "F07", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var document any
		if err := json.Unmarshal(contents, &document); err != nil {
			t.Fatalf("decode %s: %v", entry.Name(), err)
		}
		forbidFixtureClaims(t, entry.Name(), document)
	}
}

func TestF07FullStageNamesEveryRequiredCheck(t *testing.T) {
	fixture := loadObjectFixture(t, "full-stage.json")
	checks := fixture["checks"].([]any)
	want := map[string]bool{
		"go-build": true, "go-unit": true, "go-race": true, "go-postgres-integration": true,
		"go-lint": true, "go-vulnerability": true, "web-install": true, "web-typecheck": true,
		"web-unit": true, "web-browser": true, "web-build": true,
	}
	for _, raw := range checks {
		delete(want, raw.(map[string]any)["id"].(string))
	}
	if len(want) != 0 {
		t.Fatalf("F07 full stage misses mandatory checks: %v", want)
	}
}

func forbidFixtureClaims(t *testing.T, name string, value any) {
	t.Helper()
	switch typed := value.(type) {
	case map[string]any:
		for key, nested := range typed {
			switch strings.ToLower(key) {
			case "executed", "exit_code", "passed_cases", "skipped_cases", "password", "secret", "dsn", "database_url", "credential":
				t.Fatalf("%s supplies forbidden caller-controlled field %q", name, key)
			}
			forbidFixtureClaims(t, name, nested)
		}
	case []any:
		for _, nested := range typed {
			forbidFixtureClaims(t, name, nested)
		}
	}
}

type runResult struct {
	exitCode       int
	output         string
	reportPath     string
	sourceRevision string
	runID          string
	artifactDir    string
	challenge      string
}

func (result runResult) readReport(t *testing.T) (report, []byte) {
	t.Helper()
	contents, err := os.ReadFile(result.reportPath)
	if err != nil {
		t.Fatalf("F07-C must write its report even for a red run: %v; entrypoint output:\n%s", err, result.output)
	}
	var decoded report
	if err := json.Unmarshal(contents, &decoded); err != nil {
		t.Fatalf("decode F07 report: %v", err)
	}
	return decoded, contents
}

func runFixture(t *testing.T, fixture, scope string) runResult {
	t.Helper()
	return runManifestPath(t, filepath.Join(repositoryRoot(t), "tests", "fixtures", "F07", fixture), scope, nil)
}

func runManifestObject(t *testing.T, manifest map[string]any, scope string, extraEnv []string) runResult {
	t.Helper()
	path := filepath.Join(t.TempDir(), "manifest.json")
	contents, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	return runManifestPath(t, path, scope, extraEnv)
}

func runManifestPath(t *testing.T, manifestPath, scope string, extraEnv []string) runResult {
	t.Helper()
	root := repositoryRoot(t)
	binary := filepath.Join(t.TempDir(), "f07_verify")
	build := exec.Command("go", "build", "-o", binary, filepath.Join(root, "tools", "ci", "f07_verify.go"))
	build.Dir = root
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build F07 entrypoint: %v\n%s", err, output)
	}

	revision := gitHead(t, root)
	runDirectory := t.TempDir()
	artifactDirectory := filepath.Join(runDirectory, "artifacts")
	if err := os.Mkdir(artifactDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	runID := invocationID(t)
	challenge := "challenge-" + runID
	reportPath := filepath.Join(runDirectory, "report.json")
	command := exec.Command(binary, "--manifest", manifestPath, "--report", reportPath, "--artifact-dir", artifactDirectory, "--run-id", runID, "--source-revision", revision, "--scope", scope)
	command.Dir = root
	command.Env = append(os.Environ(), "F07_TEST_SENTINEL="+sentinelCredential, "F07_RETAINED_ARTIFACT="+filepath.Join(artifactDirectory, "sentinel-retained.raw"), "F07_PROBE_CHALLENGE="+challenge)
	command.Env = append(command.Env, extraEnv...)
	output, err := command.CombinedOutput()
	return runResult{exitCode: commandExitCode(err), output: string(output), reportPath: reportPath, sourceRevision: revision, runID: runID, artifactDir: artifactDirectory, challenge: challenge}
}

func loadObjectFixture(t *testing.T, name string) map[string]any {
	t.Helper()
	contents, err := os.ReadFile(filepath.Join(repositoryRoot(t), "tests", "fixtures", "F07", name))
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	if err := json.Unmarshal(contents, &result); err != nil {
		t.Fatal(err)
	}
	return result
}

type pinProbeSet struct {
	manifestValue []any
	commands      map[string][]string
}

func newPinProbes(t *testing.T, pins []pinExpectation, mismatch string) pinProbeSet {
	t.Helper()
	directory := t.TempDir()
	probes := make([]any, 0, len(pins))
	commands := make(map[string][]string, len(pins))
	for _, pin := range pins {
		value := pin.expected
		if pin.name == mismatch {
			value = "F07-intentional-mismatch"
		}
		path := filepath.Join(directory, "probe-"+pin.name)
		script := "#!/bin/sh\nset -eu\n: \"${F07_PROBE_CHALLENGE:?missing challenge}\"\nprintf 'challenge=%s pin=" + pin.name + " version=" + value + "\\n' \"$F07_PROBE_CHALLENGE\"\n"
		if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
			t.Fatal(err)
		}
		probes = append(probes, map[string]any{"pin": pin.name, "command": []any{path}, "challenge_env": "F07_PROBE_CHALLENGE"})
		commands[pin.name] = []string{path}
	}
	return pinProbeSet{manifestValue: probes, commands: commands}
}

func newSentinelEmitter(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "sentinel-emitter")
	script := "#!/bin/sh\nset -eu\n: \"${F07_TEST_SENTINEL:?missing sentinel}\"\n: \"${F07_RETAINED_ARTIFACT:?missing artifact}\"\nprintf 'before %s after\\n' \"$F07_TEST_SENTINEL\"\nprintf 'before %s after\\n' \"$F07_TEST_SENTINEL\" >&2\nprintf 'before %s after\\n' \"$F07_TEST_SENTINEL\" > \"$F07_RETAINED_ARTIFACT\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func invocationID(t *testing.T) string {
	t.Helper()
	sequence := runSequence.Add(1)
	digest := sha256.Sum256([]byte(fmt.Sprintf("%s/%d", t.Name(), sequence)))
	return "f07-" + hex.EncodeToString(digest[:8])
}

func assertNoSentinel(t *testing.T, result runResult, raw []byte, report report) {
	t.Helper()
	for _, value := range []string{result.output, string(raw)} {
		if strings.Contains(value, sentinelCredential) {
			t.Fatal("F07-K02: sentinel credential leaked to entrypoint output or report")
		}
	}
	root := repositoryRoot(t)
	for _, artifact := range report.Artifacts {
		if filepath.IsAbs(artifact.Path) || strings.HasPrefix(filepath.Clean(artifact.Path), ".."+string(filepath.Separator)) {
			t.Fatalf("F07-K02: report retained unsafe artifact path %q", artifact.Path)
		}
		path := filepath.Join(result.artifactDir, artifact.Path)
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			path = filepath.Join(root, artifact.Path)
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read reported artifact %q: %v", artifact.Path, err)
		}
		if strings.Contains(string(contents), sentinelCredential) {
			t.Fatalf("F07-K02: sentinel credential leaked to artifact %q", artifact.Path)
		}
	}
}

func parseGoIntegrationReceipt(t *testing.T, result runResult, check checkReport) {
	t.Helper()
	contents := freshRunArtifact(t, result, check.Receipt.ArtifactPath, check.Receipt.ArtifactSHA256)
	passed, skipped, err := goIntegrationLeaves(contents)
	if err != nil || passed == 0 || skipped != 0 || check.Receipt.ExecutedCases == nil || *check.Receipt.ExecutedCases != passed || check.Receipt.SkippedCases == nil || *check.Receipt.SkippedCases != skipped || check.ExecutedCases == nil || *check.ExecutedCases != passed {
		t.Fatalf("F07-K02 PostgreSQL Go receipt: passed=%d skipped=%d error=%v check=%#v", passed, skipped, err, check)
	}
}

// Package/name identity and parent exclusion match the accepted F01 testcount
// contract. A failed or unfinished native stream cannot provide passed evidence.
func goIntegrationLeaves(contents []byte) (passed, skipped int, err error) {
	type key struct{ packageName, name string }
	finals := map[key]string{}
	started := map[key]bool{}
	packages := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(contents))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || line[0] != '{' { // make/testcount command banners
			continue
		}
		var event struct{ Action, Package, Test string }
		if err := json.Unmarshal(line, &event); err != nil {
			return 0, 0, fmt.Errorf("invalid Go JSON event: %w", err)
		}
		if event.Action == "fail" {
			return 0, 0, fmt.Errorf("failed Go event: %s/%s", event.Package, event.Test)
		}
		if event.Package == "" {
			return 0, 0, errors.New("Go event lacks package identity")
		}
		if event.Test == "" {
			if event.Action == "pass" || event.Action == "skip" {
				packages[event.Package] = event.Action
			}
			continue
		}
		k := key{event.Package, event.Test}
		if event.Action == "run" {
			started[k] = true
		}
		if event.Action == "pass" || event.Action == "skip" {
			finals[k] = event.Action
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, 0, err
	}
	for k := range started {
		if _, ok := finals[k]; !ok {
			return 0, 0, fmt.Errorf("unfinished Go test: %s/%s", k.packageName, k.name)
		}
	}
	for k, action := range finals {
		if packages[k.packageName] != "pass" {
			return 0, 0, fmt.Errorf("unfinished Go package: %s", k.packageName)
		}
		if !strings.HasPrefix(k.name, "TestIntegration") {
			continue
		}
		parent := false
		for other := range finals {
			if other.packageName == k.packageName && strings.HasPrefix(other.name, k.name+"/") {
				parent = true
				break
			}
		}
		if parent {
			continue
		}
		if action == "pass" {
			passed++
		} else {
			skipped++
		}
	}
	return passed, skipped, nil
}

func parsePostgresLifecycleReceipt(t *testing.T, result runResult, receipt receipt) {
	t.Helper()
	contents := freshRunArtifact(t, result, receipt.LifecyclePath, receipt.LifecycleSHA256)
	var lifecycle struct {
		RunID            string `json:"run_id"`
		SourceRevision   string `json:"source_revision"`
		Image            string `json:"image"`
		CreatedByRun     bool   `json:"created_by_run"`
		ResourceID       string `json:"resource_id"`
		Isolation        string `json:"isolation"`
		TeardownComplete bool   `json:"teardown_complete"`
	}
	if err := json.Unmarshal(contents, &lifecycle); err != nil {
		t.Fatalf("decode PostgreSQL lifecycle receipt: %v", err)
	}
	if lifecycle.RunID != result.runID || lifecycle.SourceRevision != result.sourceRevision || lifecycle.Image != acceptedPostgresImage || !lifecycle.CreatedByRun || lifecycle.ResourceID != receipt.ResourceID || lifecycle.Isolation != receipt.Isolation || !lifecycle.TeardownComplete {
		t.Fatalf("F07-K02 PostgreSQL lifecycle receipt = %#v, runner receipt = %#v", lifecycle, receipt)
	}
}

func parsePlaywrightReceipt(t *testing.T, result runResult, check checkReport) {
	t.Helper()
	contents := freshRunArtifact(t, result, check.Receipt.ArtifactPath, check.Receipt.ArtifactSHA256)
	passed, err := playwrightLeaves(contents, configuredChromiumProjects(t))
	if err != nil || passed == 0 || check.Receipt.ExecutedCases == nil || *check.Receipt.ExecutedCases != passed || check.Receipt.SkippedCases == nil || *check.Receipt.SkippedCases != 0 || check.ExecutedCases == nil || *check.ExecutedCases != passed {
		t.Fatalf("F07-K02 Playwright receipt: passed=%d error=%v check=%#v", passed, err, check)
	}
}

// JSONReportConfig intentionally omits project.use. Resolve the pinned source
// config separately rather than guessing browserName from arbitrary report text.
func configuredChromiumProjects(t *testing.T) map[string]bool {
	t.Helper()
	script := `import config from './playwright.config.ts';
const projects = config.projects?.length ? config.projects : [{name: '', use: {}}];
process.stdout.write(JSON.stringify(projects.map(p => ({name: p.name ?? '', browser: p.use?.browserName ?? config.use?.browserName}))));`
	command := exec.Command("node", "--experimental-strip-types", "--input-type=module", "-e", script)
	command.Dir = filepath.Join(repositoryRoot(t), "web")
	output, err := command.Output()
	if err != nil {
		t.Fatalf("load actual Playwright config: %v", err)
	}
	var projects []struct{ Name, Browser string }
	if err := json.Unmarshal(output, &projects); err != nil {
		t.Fatal(err)
	}
	result := map[string]bool{}
	for _, project := range projects {
		if project.Browser == "chromium" {
			result[project.Name] = true
		}
	}
	if len(result) == 0 {
		t.Fatal("actual Playwright config has no Chromium project")
	}
	return result
}

type playwrightReport struct {
	Config *struct{ Projects []struct{ ID, Name string } }      `json:"config"`
	Suites []playwrightSuite                                    `json:"suites"`
	Errors []json.RawMessage                                    `json:"errors"`
	Stats  *struct{ Expected, Unexpected, Flaky, Skipped *int } `json:"stats"`
}
type playwrightSuite struct {
	Specs []struct {
		ID, File string
		OK       bool
		Tests    []struct {
			ProjectID, ProjectName, ExpectedStatus, Status string
			Results                                        []struct {
				Status string
				Retry  *int
				Error  json.RawMessage
				Errors []json.RawMessage
			}
		}
	}
	Suites []playwrightSuite
}

func playwrightLeaves(contents []byte, chromiumProjects map[string]bool) (int, error) {
	var document playwrightReport
	if err := json.Unmarshal(contents, &document); err != nil {
		return 0, err
	}
	if document.Config == nil || len(document.Config.Projects) == 0 || len(document.Suites) == 0 || document.Stats == nil || document.Stats.Expected == nil || document.Stats.Unexpected == nil || document.Stats.Flaky == nil || document.Stats.Skipped == nil {
		return 0, errors.New("incomplete Playwright JSON reporter document")
	}
	if len(document.Errors) != 0 || *document.Stats.Unexpected != 0 || *document.Stats.Flaky != 0 || *document.Stats.Skipped != 0 {
		return 0, errors.New("Playwright reports errors, failures, retries or skips")
	}
	projects := map[string]string{}
	for _, project := range document.Config.Projects {
		if _, duplicate := projects[project.ID]; duplicate {
			return 0, errors.New("duplicate Playwright project ID")
		}
		projects[project.ID] = project.Name
	}
	seen := map[string]bool{}
	var visit func([]playwrightSuite) error
	visit = func(suites []playwrightSuite) error {
		for _, suite := range suites {
			for _, spec := range suite.Specs {
				if spec.ID == "" || spec.File == "" || !spec.OK || len(spec.Tests) == 0 {
					return errors.New("incomplete or failed Playwright spec")
				}
				for _, test := range spec.Tests {
					project, exists := projects[test.ProjectID]
					if !exists || project != test.ProjectName || !chromiumProjects[project] {
						return errors.New("Playwright test is not bound to a configured Chromium project")
					}
					key := spec.ID + "\x00" + test.ProjectID
					if seen[key] {
						return errors.New("duplicate Playwright test leaf")
					}
					if test.ExpectedStatus != "passed" || test.Status != "expected" || len(test.Results) != 1 {
						return errors.New("failed, skipped, retried or incomplete Playwright test")
					}
					attempt := test.Results[0]
					if attempt.Status != "passed" || attempt.Retry == nil || *attempt.Retry != 0 || len(attempt.Errors) != 0 || (len(attempt.Error) != 0 && string(attempt.Error) != "null") {
						return errors.New("non-passing Playwright attempt")
					}
					seen[key] = true
				}
			}
			if err := visit(suite.Suites); err != nil {
				return err
			}
		}
		return nil
	}
	if err := visit(document.Suites); err != nil {
		return 0, err
	}
	if len(seen) == 0 || *document.Stats.Expected != len(seen) {
		return 0, errors.New("Playwright leaf count differs from native stats")
	}
	return len(seen), nil
}

func freshRunArtifact(t *testing.T, result runResult, relativePath, expectedDigest string) []byte {
	t.Helper()
	if relativePath == "" || filepath.IsAbs(relativePath) || strings.HasPrefix(filepath.Clean(relativePath), ".."+string(filepath.Separator)) {
		t.Fatalf("F07-K02: receipt has unsafe run artifact path %q", relativePath)
	}
	path := filepath.Join(result.artifactDir, relativePath)
	contents, err := os.ReadFile(path)
	if err != nil || len(contents) == 0 {
		t.Fatalf("F07-K02: read newly-created nonempty run artifact %q: %v", relativePath, err)
	}
	digest := sha256.Sum256(contents)
	if expectedDigest != hex.EncodeToString(digest[:]) {
		t.Fatalf("F07-K02: receipt artifact %q digest = %s, want %s", relativePath, hex.EncodeToString(digest[:]), expectedDigest)
	}
	return contents
}

type probeCapture struct {
	RunID          string   `json:"run_id"`
	SourceRevision string   `json:"source_revision"`
	Challenge      string   `json:"challenge"`
	Pin            string   `json:"pin"`
	Command        []string `json:"command"`
	ChildExitCode  *int     `json:"child_exit_code"`
	Stdout         string   `json:"stdout"`
	Stderr         string   `json:"stderr"`
}

func probeEvidence(contents []byte, result runResult, pin pinCheckReport) (probeCapture, error) {
	var captured probeCapture
	if err := json.Unmarshal(contents, &captured); err != nil {
		return captured, err
	}
	if captured.RunID != result.runID || captured.SourceRevision != result.sourceRevision || captured.Challenge != result.challenge || pin.Challenge != result.challenge || captured.Pin != pin.Name || !slices.Equal(captured.Command, pin.ProbeCommand) || captured.ChildExitCode == nil || pin.ChildExitCode == nil || *captured.ChildExitCode != *pin.ChildExitCode {
		return captured, errors.New("probe capture is not bound to this child invocation")
	}
	return captured, nil
}

func assertProbeArtifact(t *testing.T, result runResult, pin pinCheckReport, version string) {
	t.Helper()
	contents := freshRunArtifact(t, result, pin.ArtifactPath, pin.ArtifactSHA256)
	captured, err := probeEvidence(contents, result, pin)
	want := "challenge=" + result.challenge + " pin=" + pin.Name + " version=" + version
	if err != nil || strings.TrimSpace(captured.Stdout) != want || captured.Stderr != "" {
		t.Fatalf("F07-K02 controlled probe artifact = %#v, error=%v, want output %q", captured, err, want)
	}
}

func assertActualPinnedProbes(t *testing.T, result runResult, pins []pinCheckReport) {
	t.Helper()
	want := []struct {
		name, version, source string
		command               []string
	}{
		{"go", "1.26.12", "native_version_probe", []string{"go", "version"}},
		{"node", "22.20.0", "native_version_probe", []string{"node", "--version"}},
		{"npm", "10.9.3", "native_version_probe", []string{"npm", "--version"}},
		{"postgres_image", acceptedPostgresImage, "docker_image_inspect", []string{"docker", "image", "inspect", acceptedPostgresImage}},
		{"golangci_lint", "2.12.2", "native_version_probe", []string{"golangci-lint", "version"}},
		{"govulncheck", "1.8.0", "native_version_probe", []string{"govulncheck", "-version"}},
	}
	for _, expected := range want {
		pin := findPin(t, pins, expected.name)
		if pin.State != "matched" || pin.Expected != expected.version || pin.Actual != expected.version || pin.EvidenceSource != expected.source || !slices.Equal(pin.ProbeCommand, expected.command) || pin.ChildExitCode == nil || *pin.ChildExitCode != 0 || pin.Challenge != result.challenge {
			t.Fatalf("F07-K02 actual pin probe %s = %#v", expected.name, pin)
		}
		contents := freshRunArtifact(t, result, pin.ArtifactPath, pin.ArtifactSHA256)
		captured, err := probeEvidence(contents, result, pin)
		if err != nil {
			t.Fatal(err)
		}
		version, err := nativeProbeVersion(pin.Name, captured.Stdout)
		if err != nil || version != expected.version {
			t.Fatalf("F07-K02 native %s version=%q error=%v, want %q", pin.Name, version, err, expected.version)
		}
	}
}

func nativeProbeVersion(name, output string) (string, error) {
	if name == "postgres_image" {
		var images []struct {
			ID          string
			RepoDigests []string
		}
		if err := json.Unmarshal([]byte(output), &images); err != nil {
			return "", err
		}
		if len(images) != 1 || !regexp.MustCompile(`^sha256:[0-9a-f]{64}$`).MatchString(images[0].ID) {
			return "", errors.New("invalid docker image inspect output")
		}
		digest := strings.SplitN(acceptedPostgresImage, "@", 2)[1]
		for _, reference := range images[0].RepoDigests {
			if reference == "postgres@"+digest || reference == "docker.io/library/postgres@"+digest {
				return acceptedPostgresImage, nil
			}
		}
		return "", errors.New("docker image inspect lacks the pinned repository digest")
	}
	patterns := map[string]string{
		"go":            `^go version go([0-9]+\.[0-9]+\.[0-9]+) [A-Za-z0-9_]+/[A-Za-z0-9_]+$`,
		"node":          `^v([0-9]+\.[0-9]+\.[0-9]+)$`,
		"npm":           `^([0-9]+\.[0-9]+\.[0-9]+)$`,
		"golangci_lint": `^golangci-lint has version ([0-9]+\.[0-9]+\.[0-9]+) built with go[^\n]+$`,
		"govulncheck":   `^Go: go[^\n]+\nScanner: govulncheck@v([0-9]+\.[0-9]+\.[0-9]+)\nDB: https://[^\n]+(\nDB updated: [^\n]+)?$`,
	}
	pattern, ok := patterns[name]
	if !ok {
		return "", fmt.Errorf("unknown native probe %q", name)
	}
	matches := regexp.MustCompile(pattern).FindAllStringSubmatch(strings.TrimSpace(output), -1)
	if len(matches) != 1 {
		return "", fmt.Errorf("invalid native %s version output", name)
	}
	return matches[0][1], nil
}

func TestF07GoReceiptCountsNativeLeaves(t *testing.T) {
	parentChild := "{\"Action\":\"pass\",\"Package\":\"one\",\"Test\":\"TestIntegrationGroup/case\"}\n" +
		"{\"Action\":\"pass\",\"Package\":\"one\",\"Test\":\"TestIntegrationGroup\"}\n" +
		"{\"Action\":\"pass\",\"Package\":\"one\"}\n"
	cases := []struct {
		name, raw       string
		passed, skipped int
		invalid         bool
	}{
		{name: "parent excluded", raw: parentChild, passed: 1},
		{name: "same name in another package is independent", raw: parentChild + "{\"Action\":\"pass\",\"Package\":\"two\",\"Test\":\"TestIntegrationGroup\"}\n{\"Action\":\"pass\",\"Package\":\"two\"}\n", passed: 2},
		{name: "duplicate final does not inflate count", raw: parentChild + "{\"Action\":\"pass\",\"Package\":\"one\",\"Test\":\"TestIntegrationGroup/case\"}\n", passed: 1},
		{name: "skipped child is observable", raw: strings.Replace(parentChild, `"Action":"pass"`, `"Action":"skip"`, 1), skipped: 1},
		{name: "failed child rejected", raw: strings.Replace(parentChild, `"Action":"pass"`, `"Action":"fail"`, 1), invalid: true},
		{name: "unfinished package rejected", raw: strings.TrimSuffix(parentChild, "{\"Action\":\"pass\",\"Package\":\"one\"}\n"), invalid: true},
		{name: "unfinished test rejected", raw: parentChild + "{\"Action\":\"run\",\"Package\":\"one\",\"Test\":\"TestIntegrationPending\"}\n", invalid: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			passed, skipped, err := goIntegrationLeaves([]byte(tc.raw))
			if (err != nil) != tc.invalid || (!tc.invalid && (passed != tc.passed || skipped != tc.skipped)) {
				t.Fatalf("native counts = (%d,%d,%v), want (%d,%d), invalid=%v", passed, skipped, err, tc.passed, tc.skipped, tc.invalid)
			}
		})
	}
}

func TestF07PlaywrightReceiptRequiresNativeShape(t *testing.T) {
	// Same fields as Playwright 1.61.1 JSONReport/JSONReportTestResult. Project
	// names may be empty; the current F02 config has a single unnamed project.
	valid := `{"config":{"projects":[{"id":"","name":""}]},"suites":[{"specs":[{"id":"spec-1","file":"native.spec.ts","ok":true,"tests":[{"projectId":"","projectName":"","expectedStatus":"passed","status":"expected","results":[{"status":"passed","retry":0,"errors":[]}]}]}]}],"errors":[],"stats":{"expected":1,"unexpected":0,"flaky":0,"skipped":0}}`
	cases := []struct {
		name, raw string
		invalid   bool
	}{
		{name: "one native leaf", raw: valid},
		{name: "arbitrary status object rejected", raw: `{"note":"chromium","status":"passed"}`, invalid: true},
		{name: "unknown configured project rejected", raw: strings.ReplaceAll(valid, `"name":""`, `"name":"firefox"`), invalid: true},
		{name: "failed result rejected", raw: strings.Replace(valid, `"results":[{"status":"passed"`, `"results":[{"status":"failed"`, 1), invalid: true},
		{name: "skipped result rejected", raw: strings.Replace(valid, `"results":[{"status":"passed"`, `"results":[{"status":"skipped"`, 1), invalid: true},
		{name: "incomplete result rejected", raw: strings.Replace(valid, `"status":"passed","retry":0`, `"retry":0`, 1), invalid: true},
		{name: "retry is not another passed leaf", raw: strings.Replace(valid, `"retry":0`, `"retry":1`, 1), invalid: true},
		{name: "two attempts are not two tests", raw: strings.Replace(valid, `"results":[{"status":"passed","retry":0,"errors":[]}]`, `"results":[{"status":"passed","retry":0,"errors":[]},{"status":"passed","retry":0,"errors":[]}]`, 1), invalid: true},
		{name: "native summary must agree", raw: strings.Replace(valid, `"expected":1`, `"expected":2`, 1), invalid: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			count, err := playwrightLeaves([]byte(tc.raw), map[string]bool{"": true})
			if (err != nil) != tc.invalid || (!tc.invalid && count != 1) {
				t.Fatalf("native Playwright count=%d error=%v, invalid=%v", count, err, tc.invalid)
			}
		})
	}
}

func TestF07ConfiguredBrowserIsChromium(t *testing.T) {
	if !configuredChromiumProjects(t)[""] {
		t.Fatal("the pinned F02 unnamed project is not configured as Chromium")
	}
}

func TestF07NativeProbeParsersRejectVersionMentions(t *testing.T) {
	digest := strings.SplitN(acceptedPostgresImage, "@", 2)[1]
	cases := []struct{ name, version, output string }{
		{"go", "1.26.12", "go version go1.26.12 darwin/arm64\n"},
		{"node", "22.20.0", "v22.20.0\n"},
		{"npm", "10.9.3", "10.9.3\n"},
		{"golangci_lint", "2.12.2", "golangci-lint has version 2.12.2 built with go1.26.5 from (unknown) on (unknown)\n"},
		{"govulncheck", "1.8.0", "Go: go1.26.5\nScanner: govulncheck@v1.8.0\nDB: https://vuln.go.dev\n"},
		{"postgres_image", acceptedPostgresImage, fmt.Sprintf(`[{"Id":"sha256:%s","RepoDigests":["postgres@%s"]}]`, strings.Repeat("a", 64), digest)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			version, err := nativeProbeVersion(tc.name, tc.output)
			if err != nil || version != tc.version {
				t.Fatalf("native probe version=%q error=%v, want %q", version, err, tc.version)
			}
			if _, err := nativeProbeVersion(tc.name, "error: expected "+tc.version); err == nil {
				t.Fatal("an error mentioning the expected version was accepted")
			}
		})
	}
}

func TestF07ProbeCaptureRejectsMissingOrStaleBinding(t *testing.T) {
	zero := 0
	result := runResult{runID: "run", sourceRevision: "revision", challenge: "challenge-run"}
	pin := pinCheckReport{Name: "node", Challenge: result.challenge, ProbeCommand: []string{"node", "--version"}, ChildExitCode: &zero}
	base := probeCapture{RunID: result.runID, SourceRevision: result.sourceRevision, Challenge: result.challenge, Pin: pin.Name, Command: pin.ProbeCommand, ChildExitCode: &zero, Stdout: "v22.20.0\n"}
	cases := []struct {
		name    string
		change  func(*probeCapture)
		invalid bool
	}{
		{name: "bound capture", change: func(*probeCapture) {}},
		{name: "missing exit", change: func(c *probeCapture) { c.ChildExitCode = nil }, invalid: true},
		{name: "stale challenge", change: func(c *probeCapture) { c.Challenge = "old" }, invalid: true},
		{name: "another command", change: func(c *probeCapture) { c.Command = []string{"echo", "v22.20.0"} }, invalid: true},
		{name: "failed child cannot use reported zero", change: func(c *probeCapture) { code := 23; c.ChildExitCode = &code }, invalid: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			captured := base
			tc.change(&captured)
			raw, err := json.Marshal(captured)
			if err != nil {
				t.Fatal(err)
			}
			_, err = probeEvidence(raw, result, pin)
			if (err != nil) != tc.invalid {
				t.Fatalf("probe binding error=%v, invalid=%v", err, tc.invalid)
			}
		})
	}
}

func assertRedactedArtifact(t *testing.T, result runResult, relativePath, expectedDigest string) {
	t.Helper()
	contents := freshRunArtifact(t, result, relativePath, expectedDigest)
	text := string(contents)
	if strings.Contains(text, sentinelCredential) || !strings.Contains(text, "F07_REDACTED") || !strings.Contains(text, "before") || !strings.Contains(text, "after") {
		t.Fatalf("F07-K02 redacted artifact %q does not preserve safely redacted surrounding evidence", relativePath)
	}
}

func gitHead(t *testing.T, root string) string {
	t.Helper()
	command := exec.Command("git", "rev-parse", "HEAD")
	command.Dir = root
	output, err := command.Output()
	if err != nil {
		t.Fatalf("read Git HEAD: %v", err)
	}
	return strings.TrimSpace(string(output))
}

func commandExitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitError *exec.ExitError
	if !errors.As(err, &exitError) {
		return -1
	}
	return exitError.ExitCode()
}

func findCheck(t *testing.T, checks []checkReport, id string) checkReport {
	t.Helper()
	for _, check := range checks {
		if check.ID == id {
			return check
		}
	}
	t.Fatalf("missing check %q in %#v", id, checks)
	return checkReport{}
}

func findPin(t *testing.T, pins []pinCheckReport, name string) pinCheckReport {
	t.Helper()
	for _, pin := range pins {
		if pin.Name == name {
			return pin
		}
	}
	t.Fatalf("missing pin %q in %#v", name, pins)
	return pinCheckReport{}
}

func findArtifact(t *testing.T, artifacts []artifactReport, path string) artifactReport {
	t.Helper()
	for _, artifact := range artifacts {
		if artifact.Path == path {
			return artifact
		}
	}
	t.Fatalf("missing artifact %q in %#v", path, artifacts)
	return artifactReport{}
}

func repositoryRoot(t *testing.T) string {
	t.Helper()
	_, source, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate F07 acceptance source")
	}
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../../.."))
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		t.Fatalf("locate repository root %s: %v", root, err)
	}
	return root
}
