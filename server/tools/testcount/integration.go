package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
)

// discoverIntegration identifies cases enabled by the integration build tag.
// Ordinary tests still run in that build, but cannot make an empty tagged suite
// pass. Test names do not need a historical TestIntegration prefix.
func discoverIntegration(goCommand string, packages []string) (map[testKey]struct{}, error) {
	ordinary, err := listTestPackages(goCommand, packages, "")
	if err != nil {
		return nil, err
	}
	tagged, err := listTestPackages(goCommand, packages, "integration")
	if err != nil {
		return nil, err
	}
	baseline := make(map[string]map[string]struct{}, len(ordinary))
	for _, listed := range ordinary {
		files := make(map[string]struct{})
		for _, name := range append(listed.TestGoFiles, listed.XTestGoFiles...) {
			files[name] = struct{}{}
		}
		baseline[listed.ImportPath] = files
	}
	selected := make(map[testKey]struct{})
	for _, listed := range tagged {
		for _, name := range append(listed.TestGoFiles, listed.XTestGoFiles...) {
			if _, normal := baseline[listed.ImportPath][name]; normal {
				continue
			}
			file, err := parser.ParseFile(token.NewFileSet(), filepath.Join(listed.Dir, name), nil, 0)
			if err != nil {
				return nil, fmt.Errorf("read integration cases in %s: %w", listed.ImportPath, err)
			}
			for _, declaration := range file.Decls {
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || function.Recv != nil || function.Name.Name == "TestMain" {
					continue
				}
				name := function.Name.Name
				if strings.HasPrefix(name, "Test") || strings.HasPrefix(name, "Fuzz") || strings.HasPrefix(name, "Example") {
					selected[testKey{packageName: listed.ImportPath, name: name}] = struct{}{}
				}
			}
		}
	}
	return selected, nil
}

func listTestPackages(goCommand string, packages []string, tags string) ([]listPackage, error) {
	if len(packages) == 0 {
		return nil, errors.New("no packages supplied")
	}
	args := []string{"list", "-json"}
	if tags != "" {
		args = append(args, "-tags="+tags)
	}
	output, err := exec.Command(goCommand, append(args, packages...)...).CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("go list (tags=%q): %w\n%s", tags, err, output)
	}
	decoder := json.NewDecoder(bytes.NewReader(output))
	var listed []listPackage
	for {
		var entry listPackage
		if err := decoder.Decode(&entry); errors.Is(err, io.EOF) {
			return listed, nil
		} else if err != nil {
			return nil, fmt.Errorf("decode go list output: %w", err)
		}
		listed = append(listed, entry)
	}
}
