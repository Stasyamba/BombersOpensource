package f01_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMakeTest_RejectsBenchmarkOnlyPackage(t *testing.T) {
	project := copyMakeFixture(t, "A01")
	runMakeTargetMustRejectEmptySuite(t, project, "test", "no executed tests")
}

func TestMakeIntegration_RejectsExcludedIntegrationSuite(t *testing.T) {
	project := copyMakeFixture(t, "A02")
	runMakeTargetMustRejectEmptySuite(t, project, "integration", "no executed integration tests")
}

func TestMakeIntegration_RejectsSkippedChildOnlySuite(t *testing.T) {
	project := copyMakeFixture(t, "A04")
	runMakeTargetMustRejectEmptySuite(t, project, "integration", "no executed integration tests")
}

func TestMakeBench_RejectsExcludedBenchmark(t *testing.T) {
	project := copyMakeFixture(t, "A03")
	runMakeTargetMustRejectEmptySuite(t, project, "bench", "no executed benchmarks")
}

func TestMakeTest_AcceptsSelectedTest(t *testing.T) {
	project := copyMakeFixture(t, "B01")
	runMakeTargetMustPass(t, project, "test")
}

func TestMakeIntegration_AcceptsSelectedIntegrationTest(t *testing.T) {
	project := copyMakeFixture(t, "B02")
	runMakeTargetMustPass(t, project, "integration")
}

func TestMakeBench_AcceptsSelectedBenchmark(t *testing.T) {
	project := copyMakeFixture(t, "B03")
	runMakeTargetMustPass(t, project, "bench")
}

func copyMakeFixture(t *testing.T, fixtureName string) string {
	t.Helper()
	project := t.TempDir()
	fixture := filepath.Join(filepath.Dir(serverRoot), "tests", "fixtures", "F01", "make-targets", fixtureName)
	copyFixtureTree(t, fixture, project)

	makefile, err := os.ReadFile(filepath.Join(serverRoot, "Makefile"))
	if err != nil {
		t.Fatalf("read production Makefile: %v", err)
	}
	if err := os.WriteFile(filepath.Join(project, "Makefile"), makefile, 0o644); err != nil {
		t.Fatalf("write temporary Makefile: %v", err)
	}
	copyProductionGoToolsIfPresent(t, project)
	return project
}

func copyFixtureTree(t *testing.T, source, destination string) {
	t.Helper()
	entries, err := os.ReadDir(source)
	if err != nil {
		t.Fatalf("read fixture directory %s: %v", source, err)
	}
	for _, entry := range entries {
		sourcePath := filepath.Join(source, entry.Name())
		destinationPath := filepath.Join(destination, entry.Name())
		if entry.IsDir() {
			if err := os.Mkdir(destinationPath, 0o755); err != nil {
				t.Fatalf("create temporary fixture directory %s: %v", destinationPath, err)
			}
			copyFixtureTree(t, sourcePath, destinationPath)
			continue
		}
		contents, err := os.ReadFile(sourcePath)
		if err != nil {
			t.Fatalf("read fixture file %s: %v", sourcePath, err)
		}
		if err := os.WriteFile(destinationPath, contents, 0o644); err != nil {
			t.Fatalf("write temporary fixture file %s: %v", destinationPath, err)
		}
	}
}

func copyProductionGoToolsIfPresent(t *testing.T, destination string) {
	t.Helper()
	source := filepath.Join(serverRoot, "tools")
	if _, err := os.Stat(source); os.IsNotExist(err) {
		return
	} else if err != nil {
		t.Fatalf("stat production tools directory: %v", err)
	}

	err := filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			// Preserve module boundaries: generator-only dependencies do not
			// belong to these standalone Makefile fixtures.
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir
			} else if !os.IsNotExist(err) {
				return err
			}
			return nil
		}
		if filepath.Ext(path) != ".go" || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		relativePath, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		destinationPath := filepath.Join(destination, "tools", relativePath)
		if err := os.MkdirAll(filepath.Dir(destinationPath), 0o755); err != nil {
			return err
		}
		contents, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(destinationPath, contents, 0o644)
	})
	if err != nil {
		t.Fatalf("copy production Go tools: %v", err)
	}
}

func runMakeTargetMustRejectEmptySuite(t *testing.T, project, target, diagnostic string) {
	t.Helper()
	command := exec.Command("make", target)
	command.Dir = project
	command.Env = commandEnvironment(nil)
	output, err := command.CombinedOutput()
	if err == nil {
		t.Fatalf("make %s succeeded for a fixture that selects no matching cases; want non-zero and %q\n%s", target, diagnostic, output)
	}
	if exitError, ok := err.(*exec.ExitError); !ok || exitError.ExitCode() == 0 {
		t.Fatalf("make %s error = %v, want non-zero command exit and %q\n%s", target, err, diagnostic, output)
	}
	if !strings.Contains(string(output), diagnostic) {
		t.Fatalf("make %s failed without empty-suite diagnostic %q; compiler or runner errors do not satisfy this contract\n%s", target, diagnostic, output)
	}
}

func runMakeTargetMustPass(t *testing.T, project, target string) {
	t.Helper()
	command := exec.Command("make", target)
	command.Dir = project
	command.Env = commandEnvironment(nil)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("make %s failed for a fixture with selected cases: %v\n%s", target, err, output)
	}
}
