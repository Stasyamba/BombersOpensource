// Command testcount runs go test and rejects a successful empty selected suite.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const emptySuiteExitCode = 2

type event struct {
	Action  string
	Package string
	Test    string
	Output  string
}

// counter keeps unrelated cases from satisfying a selected suite.
type counter struct {
	expectedBenchmarks  map[string]map[string]struct{}
	expectedIntegration map[testKey]struct{}
}

type testKey struct {
	packageName string
	name        string
}

type listPackage struct {
	Dir          string
	ImportPath   string
	TestGoFiles  []string
	XTestGoFiles []string
}

func newCounter(expectedBenchmarks map[string][]string) counter {
	selected := make(map[string]map[string]struct{}, len(expectedBenchmarks))
	for packageName, names := range expectedBenchmarks {
		selected[packageName] = make(map[string]struct{}, len(names))
		for _, name := range names {
			selected[packageName][name] = struct{}{}
		}
	}
	return counter{expectedBenchmarks: selected}
}

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	flags := flag.NewFlagSet("testcount", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	kind := flags.String("kind", "", "selected suite kind: test, integration, or benchmark")
	goCommand := flags.String("go", "go", "Go command to execute")
	benchmarkPackages := flags.String("benchmark-packages", "./...", "space-separated packages for benchmark discovery")
	integrationPackages := flags.String("integration-packages", "./...", "space-separated packages for integration-tag discovery")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if !validKind(*kind) || flags.NArg() == 0 {
		fmt.Fprintln(os.Stderr, "usage: testcount -kind test|integration|benchmark [-go command] -- test arguments")
		return 2
	}

	expectedBenchmarks := map[string][]string(nil)
	if *kind == "benchmark" {
		var err error
		expectedBenchmarks, err = discoverBenchmarks(*goCommand, strings.Fields(*benchmarkPackages))
		if err != nil {
			fmt.Fprintf(os.Stderr, "discover benchmarks: %v\n", err)
			return 1
		}
	}

	collector := newCounter(expectedBenchmarks)
	if *kind == "integration" {
		var err error
		collector.expectedIntegration, err = discoverIntegration(*goCommand, strings.Fields(*integrationPackages))
		if err != nil {
			fmt.Fprintf(os.Stderr, "discover integration tests: %v\n", err)
			return 1
		}
	}
	count, exitCode := execute(*goCommand, *kind, collector, flags.Args())
	if exitCode != 0 {
		return exitCode
	}
	if count == 0 {
		fmt.Fprintln(os.Stderr, emptySuiteDiagnostic(*kind))
		return emptySuiteExitCode
	}

	fmt.Printf("executed %s: %d\n", pluralKind(*kind), count)
	return 0
}

func execute(goCommand, kind string, collector counter, args []string) (int, int) {
	command := exec.Command(goCommand, args...)
	command.Stderr = os.Stderr
	stdout, err := command.StdoutPipe()
	if err != nil {
		fmt.Fprintf(os.Stderr, "configure Go test output: %v\n", err)
		return 0, 1
	}
	if err := command.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "start Go test: %v\n", err)
		return 0, 1
	}

	count, readErr := collector.countEvents(stdout, kind)
	waitErr := command.Wait()
	if readErr != nil {
		fmt.Fprintf(os.Stderr, "read Go test output: %v\n", readErr)
		return 0, 1
	}
	if waitErr != nil {
		fmt.Fprintln(os.Stderr, "Go test command failed")
		return 0, commandExitCode(waitErr)
	}
	return count, 0
}

func (counter counter) countEvents(reader io.Reader, kind string) (int, error) {
	results := make(map[testKey]string)
	benchmarks := make(map[testKey]struct{})
	outputByPackage := make(map[string]string)
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		_, _ = fmt.Fprintln(os.Stdout, line)

		var current event
		if err := json.Unmarshal([]byte(line), &current); err != nil {
			continue
		}
		if kind == "benchmark" {
			for _, output := range completeOutputLines(outputByPackage, current.Package, current.Output) {
				if name, ok := counter.selectedBenchmark(current.Package, output); ok {
					benchmarks[testKey{packageName: current.Package, name: name}] = struct{}{}
				}
			}
			continue
		}
		if current.Test != "" && (current.Action == "pass" || current.Action == "skip") {
			if kind == "integration" && counter.expectedIntegration != nil {
				top, _, _ := strings.Cut(current.Test, "/")
				if _, selected := counter.expectedIntegration[testKey{packageName: current.Package, name: top}]; !selected {
					continue
				}
			}
			results[testKey{packageName: current.Package, name: current.Test}] = current.Action
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, err
	}
	if kind == "benchmark" {
		return len(benchmarks), nil
	}

	return executedLeafTests(results), nil
}

func completeOutputLines(outputByPackage map[string]string, packageName, output string) []string {
	if output == "" {
		return nil
	}
	buffer := outputByPackage[packageName] + output
	lines := make([]string, 0)
	for {
		newline := strings.IndexByte(buffer, '\n')
		if newline == -1 {
			outputByPackage[packageName] = buffer
			return lines
		}
		lines = append(lines, buffer[:newline])
		buffer = buffer[newline+1:]
	}
}

func (counter counter) selectedBenchmark(packageName, output string) (string, bool) {
	fields := strings.Fields(output)
	if len(fields) < 4 || !strings.HasPrefix(fields[0], "Benchmark") {
		return "", false
	}
	if _, err := strconv.ParseInt(fields[1], 10, 64); err != nil {
		return "", false
	}

	name := benchmarkName(fields[0])
	for expected := range counter.expectedBenchmarks[packageName] {
		if name == expected || strings.HasPrefix(name, expected+"/") {
			return name, true
		}
	}
	return "", false
}

func benchmarkName(resultName string) string {
	index := strings.LastIndexByte(resultName, '-')
	if index == -1 || index == len(resultName)-1 {
		return resultName
	}
	if _, err := strconv.Atoi(resultName[index+1:]); err == nil {
		return resultName[:index]
	}
	return resultName
}

func executedLeafTests(results map[testKey]string) int {
	count := 0
	for key, result := range results {
		if result != "pass" || hasChildTest(key, results) {
			continue
		}
		count++
	}
	return count
}

func hasChildTest(key testKey, results map[testKey]string) bool {
	prefix := key.name + "/"
	for candidate := range results {
		if candidate.packageName == key.packageName && strings.HasPrefix(candidate.name, prefix) {
			return true
		}
	}
	return false
}

func discoverBenchmarks(goCommand string, packages []string) (map[string][]string, error) {
	if len(packages) == 0 {
		return nil, errors.New("no packages supplied")
	}

	command := exec.Command(goCommand, append([]string{"list", "-json"}, packages...)...)
	output, err := command.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("go list: %w\n%s", err, output)
	}

	decoder := json.NewDecoder(bytes.NewReader(output))
	expected := make(map[string][]string)
	for {
		var listed listPackage
		if err := decoder.Decode(&listed); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("decode go list output: %w", err)
		}

		names, err := benchmarkDeclarations(listed.Dir, append(listed.TestGoFiles, listed.XTestGoFiles...))
		if err != nil {
			return nil, fmt.Errorf("read benchmarks in %s: %w", listed.ImportPath, err)
		}
		if len(names) > 0 {
			expected[listed.ImportPath] = names
		}
	}
	return expected, nil
}

func benchmarkDeclarations(directory string, files []string) ([]string, error) {
	fileSet := token.NewFileSet()
	names := make([]string, 0)
	for _, name := range files {
		file, err := parser.ParseFile(fileSet, filepath.Join(directory, name), nil, 0)
		if err != nil {
			return nil, err
		}
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if ok && function.Recv == nil && strings.HasPrefix(function.Name.Name, "Benchmark") {
				names = append(names, function.Name.Name)
			}
		}
	}
	return names, nil
}

func commandExitCode(err error) int {
	var exitError *exec.ExitError
	if errors.As(err, &exitError) && exitError.ExitCode() != 0 {
		return exitError.ExitCode()
	}
	return 1
}

func validKind(kind string) bool {
	return kind == "test" || kind == "integration" || kind == "benchmark"
}

func emptySuiteDiagnostic(kind string) string {
	switch kind {
	case "test":
		return "no executed tests"
	case "integration":
		return "no executed integration tests"
	default:
		return "no executed benchmarks"
	}
}

func pluralKind(kind string) string {
	switch kind {
	case "test":
		return "tests"
	case "integration":
		return "integration tests"
	default:
		return "benchmarks"
	}
}
