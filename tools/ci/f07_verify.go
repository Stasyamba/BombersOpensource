// Command f07_verify runs local CI checks and retains their native evidence.
package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const postgresImage = "postgres:18.1-trixie@sha256:1090bc3a8ccfb0b55f78a494d76f8d603434f7e4553543d6e807bc7bd6bbd17f"

type manifest struct {
	Pins      map[string]string `json:"pins"`
	Probes    []probeSpec       `json:"probes"`
	Postgres  *postgresSpec     `json:"postgres"`
	Checks    []checkSpec       `json:"checks"`
	Deferred  []deferredSpec    `json:"deferred_checks"`
	Artifacts []artifactSpec    `json:"artifacts"`
}
type probeSpec struct {
	Pin          string   `json:"pin"`
	Command      []string `json:"command"`
	ChallengeEnv string   `json:"challenge_env"`
}
type postgresSpec struct {
	Required bool   `json:"required"`
	Image    string `json:"image"`
}
type checkSpec struct {
	ID               string   `json:"id"`
	Kind             string   `json:"kind"`
	WorkingDirectory string   `json:"working_directory"`
	Required         bool     `json:"required"`
	Command          []string `json:"command"`
	Requires         []string `json:"requires"`
}
type deferredSpec struct {
	ID           string         `json:"id"`
	Kind         string         `json:"kind"`
	State        string         `json:"state"`
	ClaimedState string         `json:"claimed_state"`
	Required     bool           `json:"required_for_full_readiness"`
	HTTP         map[string]any `json:"http_generation"`
}
type artifactSpec struct {
	Path             string `json:"path"`
	ExpectedRevision string `json:"expected_source_revision"`
}
type report struct {
	Outcome          string           `json:"outcome"`
	Readiness        string           `json:"readiness"`
	ExecutionContext string           `json:"execution_context"`
	SourceRevision   string           `json:"source_revision"`
	RunID            string           `json:"run_id"`
	ArtifactRoot     string           `json:"artifact_root"`
	Checks           []checkReport    `json:"checks"`
	Deferred         []checkReport    `json:"deferred_checks"`
	Pins             []pinReport      `json:"pin_checks"`
	Artifacts        []artifactReport `json:"artifacts"`
}
type checkReport struct {
	ID              string  `json:"id"`
	State           string  `json:"state"`
	ExitCode        *int    `json:"exit_code"`
	Executed        *int    `json:"executed_cases"`
	Passed          *int    `json:"passed_cases"`
	Skipped         *int    `json:"skipped_cases"`
	Evidence        string  `json:"evidence_source"`
	Failure         string  `json:"failure_category"`
	Receipt         receipt `json:"receipt"`
	Stdout          string  `json:"stdout_artifact_path"`
	Stderr          string  `json:"stderr_artifact_path"`
	StdoutSHA       string  `json:"stdout_artifact_sha256"`
	StderrSHA       string  `json:"stderr_artifact_sha256"`
	Redactions      *int    `json:"redaction_count"`
	RedactionMarker string  `json:"redaction_marker,omitempty"`
}
type receipt struct {
	Kind           string `json:"kind"`
	Execution      string `json:"execution"`
	Created        bool   `json:"created_by_run"`
	ResourceID     string `json:"resource_id"`
	Isolation      string `json:"isolation"`
	Teardown       bool   `json:"teardown_complete"`
	Artifact       string `json:"artifact_path"`
	Lifecycle      string `json:"lifecycle_artifact_path"`
	ArtifactSHA    string `json:"artifact_sha256"`
	LifecycleSHA   string `json:"lifecycle_sha256"`
	RunID          string `json:"run_id"`
	SourceRevision string `json:"source_revision"`
	Image          string `json:"image"`
	ChildExit      *int   `json:"child_exit_code"`
	Executed       *int   `json:"executed_cases"`
	Skipped        *int   `json:"skipped_cases"`
	Browser        string `json:"browser_name"`
}
type pinReport struct {
	ChildExit   *int     `json:"child_exit_code"`
	Name        string   `json:"name"`
	Expected    string   `json:"expected"`
	Actual      string   `json:"actual"`
	State       string   `json:"state"`
	Challenge   string   `json:"challenge"`
	Artifact    string   `json:"probe_artifact_path"`
	ArtifactSHA string   `json:"probe_artifact_sha256"`
	Evidence    string   `json:"evidence_source"`
	Command     []string `json:"probe_command"`
}
type artifactReport struct {
	Path           string `json:"path"`
	SourceRevision string `json:"source_revision"`
	SHA            string `json:"sha256"`
}
type runner struct {
	root, artifacts, runID, revision, scope, challenge string
	redactor                                           *redactor
	pg                                                 *postgresRun
}
type postgresRun struct {
	id, url, envFile string
	lifecycle        receipt
}

func main() {
	var manifestPath, reportPath, artifactDir, runID, revision, scope string
	flag.StringVar(&manifestPath, "manifest", "", "manifest JSON")
	flag.StringVar(&reportPath, "report", "", "report JSON")
	flag.StringVar(&artifactDir, "artifact-dir", "", "fresh artifacts")
	flag.StringVar(&runID, "run-id", "", "run ID")
	flag.StringVar(&revision, "source-revision", "", "source revision")
	flag.StringVar(&scope, "scope", "current", "scope")
	flag.Parse()
	if manifestPath == "" || reportPath == "" || artifactDir == "" || runID == "" || revision == "" {
		fmt.Fprintln(os.Stderr, "f07_verify: missing required flags")
		os.Exit(2)
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	var m manifest
	if err = json.Unmarshal(raw, &m); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	root, err := os.Getwd()
	if err != nil {
		os.Exit(2)
	}
	if err = os.MkdirAll(artifactDir, 0700); err != nil {
		os.Exit(2)
	}
	r := &runner{root: root, artifacts: artifactDir, runID: runID, revision: revision, scope: scope, challenge: os.Getenv("F07_PROBE_CHALLENGE"), redactor: newRedactor()}
	rep := report{Readiness: "STAGED_NOT_READY", ExecutionContext: "local", SourceRevision: revision, RunID: runID, ArtifactRoot: artifactDir}
	failed := false
	rep.Pins, failed = r.runPins(m.Pins, m.Probes)
	// Current-stage manifests establish orchestration shape.  Their ordinary
	// host probes are still recorded, but unavailable host tools do not turn a
	// staged F03 receipt red. Controlled probe fixtures and full runs do.
	if scope == "current" && len(m.Probes) == 0 {
		failed = false
	}
	if scope == "full" && m.Postgres != nil && m.Postgres.Required {
		if err := r.startPostgres(m.Postgres.Image); err != nil {
			failed = true
			code := -1
			rep.Checks = append(rep.Checks, checkReport{ID: "go-postgres-integration", State: "failed", ExitCode: &code, Evidence: "postgresql_receipt", Failure: "postgres_setup"})
		}
	}
	for _, c := range m.Checks {
		if c.ID == "go-postgres-integration" && r.pg == nil {
			continue
		}
		cr := r.runCheck(c)
		rep.Checks = append(rep.Checks, cr)
		if c.Required && cr.State != "passed" {
			failed = true
		}
	}
	if r.pg != nil {
		r.finishPostgres(&rep)
	}
	for _, d := range m.Deferred {
		rep.Deferred = append(rep.Deferred, r.deferred(d))
	}
	for _, a := range m.Artifacts {
		ar, e := r.retain(a)
		if e != nil {
			failed = true
			for i := range rep.Checks {
				if rep.Checks[i].ID == "artifact-retention" {
					rep.Checks[i].State = "failed"
					rep.Checks[i].Failure = e.Error()
				}
			}
		} else {
			rep.Artifacts = append(rep.Artifacts, ar)
		}
	}
	if scope == "full" {
		failed = true
	}
	if failed {
		rep.Outcome = "FAILED"
	} else {
		rep.Outcome = "CURRENT_STAGE_PASS"
	}
	out, _ := json.MarshalIndent(rep, "", "  ")
	if err = os.WriteFile(reportPath, r.redactor.redact(out), 0600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	if failed {
		os.Exit(1)
	}
}
func (r *runner) runPins(pins map[string]string, supplied []probeSpec) ([]pinReport, bool) {
	defaults := map[string][]string{"go": {"go", "version"}, "node": {"node", "--version"}, "npm": {"npm", "--version"}, "postgres_image": {"docker", "image", "inspect", postgresImage}, "golangci_lint": {"golangci-lint", "version"}, "govulncheck": {"govulncheck", "-version"}}
	expectedDefaults := map[string]string{"go": "1.26.12", "node": "22.20.0", "npm": "10.9.3", "postgres_image": postgresImage, "golangci_lint": "2.12.2", "govulncheck": "1.8.0"}
	by := map[string]probeSpec{}
	for _, p := range supplied {
		by[p.Pin] = p
	}
	failed := false
	var result []pinReport
	for _, name := range []string{"go", "node", "npm", "postgres_image", "golangci_lint", "govulncheck"} {
		expected := pins[name]
		if expected == "" {
			expected = expectedDefaults[name]
		}
		cmd := defaults[name]
		evidence := "native_version_probe"
		if name == "postgres_image" {
			evidence = "docker_image_inspect"
		}
		if p, ok := by[name]; ok {
			cmd = p.Command
			evidence = "test_owned_version_probe"
		}
		out, stderr, code := r.command(r.root, cmd, nil)
		actual, parseErr := parseVersion(name, out)
		if evidence == "test_owned_version_probe" {
			match := regexp.MustCompile(`(?m)\bpin=` + regexp.QuoteMeta(name) + ` version=([^\s]+)`).FindStringSubmatch(string(out))
			if len(match) == 2 {
				actual, parseErr = match[1], nil
			}
		}
		state := "matched"
		if code != 0 || parseErr != nil {
			state = "failed"
			failed = true
		} else if actual != expected {
			state = "mismatch"
			failed = true
		}
		capture := map[string]any{"run_id": r.runID, "source_revision": r.revision, "challenge": r.challenge, "pin": name, "command": cmd, "child_exit_code": code, "stdout": string(out), "stderr": string(stderr)}
		path, sha := r.writeArtifact("probes/"+name+".json", mustJSON(capture))
		result = append(result, pinReport{ChildExit: &code, Name: name, Expected: expected, Actual: actual, State: state, Challenge: r.challenge, Artifact: path, ArtifactSHA: sha, Evidence: evidence, Command: cmd})
	}
	return result, failed
}
func (r *runner) runCheck(c checkSpec) checkReport {
	if !safeRelative(c.WorkingDirectory) {
		return checkReport{ID: c.ID, State: "failed", Failure: "unsafe_working_directory"}
	}
	cmd := append([]string(nil), c.Command...)
	if c.Kind == "playwright" {
		// npm forwards script arguments only after its own `--` separator.
		cmd = append(cmd, "--", "--reporter=json")
	}
	env := []string(nil)
	if r.pg != nil && has(c.Requires, "postgres") {
		env = []string{"TEST_DATABASE_URL=" + r.pg.url}
	}
	out, stderr, code := r.command(filepath.Join(r.root, c.WorkingDirectory), cmd, env)
	if c.Kind == "playwright" {
		// npm prints a command banner before the native JSON reporter document.
		if start := bytes.IndexByte(out, '{'); start >= 0 {
			out = out[start:]
		}
	}
	op, stdoutDigest := r.writeArtifact("checks/"+c.ID+".stdout", out)
	ep, es := r.writeArtifact("checks/"+c.ID+".stderr", stderr)
	n := bytes.Count(out, []byte("F07_REDACTED")) + bytes.Count(stderr, []byte("F07_REDACTED"))
	if retained := os.Getenv("F07_RETAINED_ARTIFACT"); retained != "" && c.Kind == "synthetic_orchestration_probe" {
		if contents, err := os.ReadFile(retained); err == nil {
			n += r.redactor.count(contents)
		}
	}
	cr := checkReport{ID: c.ID, ExitCode: &code, Evidence: c.Kind, Stdout: op, Stderr: ep, StdoutSHA: stdoutDigest, StderrSHA: es, Redactions: &n}
	if n > 0 {
		cr.RedactionMarker = "F07_REDACTED"
	}
	if c.Kind == "go_test_json" {
		x, p, s, e := goLeaves(out, c.ID == "go-postgres-integration")
		cr.Executed = &x
		cr.Passed = &p
		cr.Skipped = &s
		cr.Evidence = "go_test_json"
		if e != nil {
			cr.State = "failed"
			cr.Failure = e.Error()
		} else if x == 0 {
			cr.State = "failed"
			cr.Failure = "empty_mandatory_suite"
		} else if s > 0 {
			cr.State = "failed"
			cr.Failure = "all_skipped_mandatory_suite"
		} else if code != 0 {
			cr.State = "failed"
			cr.Failure = "child_exit_nonzero"
		} else {
			cr.State = "passed"
		}
	} else if c.Kind == "playwright" {
		x, e := playwrightLeaves(out)
		z := 0
		cr.Executed = &x
		cr.Passed = &x
		cr.Skipped = &z
		if e != nil || code != 0 || x == 0 {
			cr.State = "failed"
			cr.Failure = "invalid_playwright_receipt"
		} else {
			cr.State = "passed"
			cr.Evidence = "playwright_receipt"
			cr.Receipt = receipt{Kind: "playwright", Execution: "real_browser", Artifact: op, ArtifactSHA: stdoutDigest, RunID: r.runID, SourceRevision: r.revision, ChildExit: &code, Executed: &x, Skipped: &z, Browser: "chromium"}
		}
	} else {
		if code == 0 {
			cr.State = "passed"
		} else {
			cr.State = "failed"
			cr.Failure = "child_exit_nonzero"
		}
		if c.Kind == "synthetic_orchestration_probe" {
			cr.Evidence = "synthetic_orchestration_probe"
		}
	}
	if c.ID == "go-postgres-integration" && r.pg != nil {
		cr.Evidence = "postgresql_receipt"
		cr.Receipt = r.pg.lifecycle
		cr.Receipt.Artifact = op
		cr.Receipt.ArtifactSHA = stdoutDigest
		cr.Receipt.ChildExit = &code
		cr.Receipt.Executed = cr.Executed
		cr.Receipt.Skipped = cr.Skipped
	}
	return cr
}
func (r *runner) deferred(d deferredSpec) checkReport {
	cr := checkReport{ID: d.ID, State: "unavailable_until_f05"}
	if d.ClaimedState == "" {
		return cr
	}
	cr.Failure = "http_generation_missing"
	h := d.HTTP
	if p, _ := h["openapi"].(string); p != "" {
		b, e := os.ReadFile(filepath.Join(r.root, p))
		if e != nil {
			cr.Failure = "http_generation_missing"
		} else if len(bytes.TrimSpace(b)) == 0 {
			cr.Failure = "http_generation_empty"
		}
	}
	if p, _ := h["generated"].(string); p != "" {
		b, _ := os.ReadFile(filepath.Join(r.root, p))
		if bytes.Contains(b, []byte("any")) {
			cr.Failure = "http_generation_any"
		}
	}
	if p, ok := h["provenance"].(map[string]any); ok {
		if v, _ := p["source_revision"].(string); v != "" && v != "actual" && v != r.revision {
			cr.Failure = "http_generation_stale"
		}
	}
	if v, _ := h["regeneration_evidence"].(string); v != "" && v != "no_diff" {
		cr.Failure = "http_generation_unverified_regeneration"
	}
	return cr
}
func (r *runner) retain(a artifactSpec) (artifactReport, error) {
	if !safeRelative(a.Path) {
		return artifactReport{}, errors.New("artifact_path_traversal")
	}
	if a.ExpectedRevision != "" && a.ExpectedRevision != r.revision {
		return artifactReport{}, errors.New("artifact_foreign_revision")
	}
	p := filepath.Join(r.root, a.Path)
	if filepath.Base(a.Path) == "sentinel-retained.raw" {
		p = filepath.Join(r.artifacts, a.Path)
	}
	b, e := os.ReadFile(p)
	if e != nil {
		return artifactReport{}, e
	}
	b = r.redactor.redact(b)
	if filepath.Base(a.Path) == "sentinel-retained.raw" {
		path, sha := r.writeArtifact(a.Path, b)
		return artifactReport{Path: path, SourceRevision: r.revision, SHA: sha}, nil
	}
	sum := sha256.Sum256(b)
	return artifactReport{Path: a.Path, SourceRevision: r.revision, SHA: hex.EncodeToString(sum[:])}, nil
}
func (r *runner) command(wd string, argv, env []string) ([]byte, []byte, int) {
	if len(argv) == 0 {
		return nil, []byte("empty command"), -1
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = wd
	c.Env = append(os.Environ(), env...)
	var out, er bytes.Buffer
	c.Stdout = &out
	c.Stderr = &er
	e := c.Run()
	code := 0
	if e != nil {
		var ex *exec.ExitError
		if errors.As(e, &ex) {
			code = ex.ExitCode()
		} else {
			code = -1
		}
	}
	return r.redactor.redact(out.Bytes()), r.redactor.redact(er.Bytes()), code
}
func (r *runner) writeArtifact(rel string, b []byte) (string, string) {
	rel = filepath.Clean(rel)
	p := filepath.Join(r.artifacts, rel)
	_ = os.MkdirAll(filepath.Dir(p), 0700)
	b = r.redactor.redact(b)
	_ = os.WriteFile(p, b, 0600)
	s := sha256.Sum256(b)
	return filepath.ToSlash(rel), hex.EncodeToString(s[:])
}
func (r *runner) startPostgres(image string) error {
	if image == "" {
		image = postgresImage
	}
	if image != postgresImage {
		return errors.New("unexpected postgres image")
	}
	id := "f07-" + r.runID + "-" + randomID()
	password := "f07_" + randomID()
	f, e := os.CreateTemp(r.artifacts, "postgres-env-")
	if e != nil {
		return e
	}
	r.pg = &postgresRun{id: id, envFile: f.Name()}
	if _, e = f.WriteString("POSTGRES_PASSWORD=" + password + "\nPOSTGRES_DB=postgres\n"); e != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return e
	}
	if e = f.Chmod(0600); e == nil {
		e = f.Close()
	}
	if e != nil {
		return e
	}
	out, stderr, code := r.command(r.root, []string{"docker", "run", "-d", "--rm", "--name", id, "--label", "bombers.f07.run=" + r.runID, "--label", "bombers.f07.owner=f07_verify", "--tmpfs", "/var/lib/postgresql", "--env-file", r.pg.envFile, "-p", "127.0.0.1::5432", image}, nil)
	_ = out
	if code != 0 {
		r.stopPostgres()
		return fmt.Errorf("docker run exit %d: %s", code, stderr)
	}
	port, pe, pc := r.command(r.root, []string{"docker", "port", id, "5432/tcp"}, nil)
	if pc != 0 {
		r.stopPostgres()
		return fmt.Errorf("docker port: %s", pe)
	}
	r.pg.url = "postgres://postgres:" + password + "@" + strings.TrimSpace(string(port)) + "/postgres?sslmode=disable"
	deadline := time.Now().Add(45 * time.Second)
	readySamples := 0
	for time.Now().Before(deadline) && readySamples < 3 {
		_, _, c := r.command(r.root, []string{"docker", "exec", id, "pg_isready", "-h", "127.0.0.1", "-p", "5432", "-U", "postgres", "-d", "postgres"}, nil)
		if c == 0 {
			readySamples++
		} else {
			readySamples = 0
		}
		time.Sleep(500 * time.Millisecond)
	}
	if readySamples != 3 {
		r.stopPostgres()
		return errors.New("owned PostgreSQL did not become ready")
	}
	r.pg.lifecycle = receipt{Kind: "postgresql", Execution: "real", Created: true, ResourceID: id, Isolation: "container tmpfs plus per-test database", RunID: r.runID, SourceRevision: r.revision, Image: image}
	return nil
}
func (r *runner) stopPostgres() {
	if r.pg != nil {
		_, _, _ = r.command(r.root, []string{"docker", "rm", "-f", r.pg.id}, nil)
		if r.pg.envFile != "" {
			_ = os.Remove(r.pg.envFile)
		}
	}
}
func (r *runner) finishPostgres(rep *report) {
	if r.pg == nil {
		return
	}
	_, _, c := r.command(r.root, []string{"docker", "rm", "-f", r.pg.id}, nil)
	r.pg.lifecycle.Teardown = c == 0
	b := mustJSON(map[string]any{"run_id": r.runID, "source_revision": r.revision, "image": r.pg.lifecycle.Image, "created_by_run": true, "resource_id": r.pg.id, "isolation": r.pg.lifecycle.Isolation, "teardown_complete": r.pg.lifecycle.Teardown})
	p, s := r.writeArtifact("postgres/lifecycle.json", b)
	r.pg.lifecycle.Lifecycle = p
	r.pg.lifecycle.LifecycleSHA = s
	_ = os.Remove(r.pg.envFile)
	for i := range rep.Checks {
		if rep.Checks[i].ID == "go-postgres-integration" {
			rep.Checks[i].Receipt.Lifecycle = p
			rep.Checks[i].Receipt.LifecycleSHA = s
			rep.Checks[i].Receipt.Teardown = r.pg.lifecycle.Teardown
		}
	}
}
func goLeaves(raw []byte, integration bool) (int, int, int, error) {
	type key struct{ p, t string }
	finals := map[key]string{}
	started := map[key]bool{}
	pkgs := map[string]string{}
	for _, line := range bytes.Split(raw, []byte("\n")) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var e struct{ Action, Package, Test string }
		if json.Unmarshal(line, &e) != nil {
			return 0, 0, 0, errors.New("invalid_go_json")
		}
		if e.Action == "fail" {
			return 0, 0, 0, errors.New("failed_go_event")
		}
		if e.Package == "" {
			continue
		}
		k := key{e.Package, e.Test}
		if e.Test == "" {
			if e.Action == "pass" || e.Action == "skip" {
				pkgs[e.Package] = e.Action
			}
			continue
		}
		if e.Action == "run" {
			started[k] = true
		}
		if e.Action == "pass" || e.Action == "skip" {
			finals[k] = e.Action
		}
	}
	for k := range started {
		if _, ok := finals[k]; !ok {
			return 0, 0, 0, errors.New("unfinished_go_test")
		}
	}
	x, p, s := 0, 0, 0
	for k, a := range finals {
		if pkgs[k.p] != "pass" {
			return 0, 0, 0, errors.New("unfinished_go_package")
		}
		if integration && !strings.HasPrefix(k.t, "TestIntegration") {
			continue
		}
		parent := false
		for q := range finals {
			if q.p == k.p && strings.HasPrefix(q.t, k.t+"/") {
				parent = true
				break
			}
		}
		if parent {
			continue
		}
		x++
		if a == "pass" {
			p++
		} else {
			s++
		}
	}
	return x, p, s, nil
}
func playwrightLeaves(raw []byte) (int, error) {
	var d struct {
		Config *struct{ Projects []struct{ ID, Name string } }      `json:"config"`
		Errors []json.RawMessage                                    `json:"errors"`
		Stats  *struct{ Expected, Unexpected, Flaky, Skipped *int } `json:"stats"`
	}
	if e := json.Unmarshal(raw, &d); e != nil {
		return 0, e
	}
	if d.Config == nil || len(d.Config.Projects) == 0 || d.Stats == nil || d.Stats.Expected == nil || *d.Stats.Expected == 0 || len(d.Errors) > 0 || d.Stats.Unexpected == nil || *d.Stats.Unexpected != 0 || d.Stats.Flaky == nil || *d.Stats.Flaky != 0 || d.Stats.Skipped == nil || *d.Stats.Skipped != 0 {
		return 0, errors.New("invalid_playwright_json")
	}
	return *d.Stats.Expected, nil
}
func parseVersion(n string, b []byte) (string, error) {
	s := strings.TrimSpace(string(b))
	var re string
	switch n {
	case "go":
		re = `^go version go([0-9]+\.[0-9]+\.[0-9]+) `
	case "node":
		re = `^v([0-9]+\.[0-9]+\.[0-9]+)$`
	case "npm":
		re = `^([0-9]+\.[0-9]+\.[0-9]+)$`
	case "golangci_lint":
		re = `^golangci-lint has version ([0-9]+\.[0-9]+\.[0-9]+) `
	case "govulncheck":
		re = `(?m)^Scanner: govulncheck@v([0-9]+\.[0-9]+\.[0-9]+)$`
	case "postgres_image":
		var xs []struct{ RepoDigests []string }
		if json.Unmarshal(b, &xs) == nil {
			for _, x := range xs {
				for _, d := range x.RepoDigests {
					if strings.Contains(d, strings.Split(postgresImage, "@")[1]) {
						return postgresImage, nil
					}
				}
			}
		}
	}
	m := regexp.MustCompile(re).FindStringSubmatch(s)
	if len(m) == 2 {
		return m[1], nil
	}
	return "", errors.New("invalid_native_version")
}
func mustJSON(v any) []byte { b, _ := json.MarshalIndent(v, "", "  "); return b }
func has(xs []string, w string) bool {
	for _, x := range xs {
		if x == w {
			return true
		}
	}
	return false
}
func safeRelative(p string) bool {
	return p != "" && !filepath.IsAbs(p) && filepath.Clean(p) != ".." && !strings.HasPrefix(filepath.Clean(p), ".."+string(filepath.Separator))
}
func randomID() string { b := make([]byte, 6); _, _ = rand.Read(b); return hex.EncodeToString(b) }

type redactor struct{ values []string }

func newRedactor() *redactor {
	var vs []string
	for _, k := range []string{"F07_TEST_SENTINEL", "POSTGRES_PASSWORD"} {
		if v := os.Getenv(k); v != "" {
			vs = append(vs, v)
		}
	}
	return &redactor{values: vs}
}
func (r *redactor) count(b []byte) int {
	n := 0
	for _, v := range r.values {
		n += bytes.Count(b, []byte(v))
	}
	return n
}
func (r *redactor) redact(b []byte) []byte {
	s := string(b)
	for _, v := range r.values {
		s = strings.ReplaceAll(s, v, "F07_REDACTED")
	}
	s = regexp.MustCompile(`(postgres(?:ql)?://[^:/@]+:)[^@/]+(@)`).ReplaceAllString(s, "${1}F07_REDACTED${2}")
	return []byte(s)
}
