package game_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
)

// This is a static boundary guard, deliberately narrower than a runtime NB
// test. NB-01..NB-06 with real DB/socket delays remain S/I acceptance work.
func TestStep_G13K02PureDependencyAndCallableSurface(t *testing.T) {
	visited := map[string]struct{}{}
	inspectPackage(t, internalPackagePrefix+"game", visited)
}

func TestStep_G13K02RequestHasNoWaitOrProviderSurface(t *testing.T) {
	for _, value := range []any{game.Request{}, game.World{}, game.Command{}, game.ExternalFacts{}, game.Result{}, game.ResetRequest{}} {
		assertDataOnlyType(t, reflect.TypeOf(value), map[reflect.Type]bool{})
	}
}

func inspectPackage(t *testing.T, importPath string, visited map[string]struct{}) {
	t.Helper()
	if _, seen := visited[importPath]; seen {
		return
	}
	visited[importPath] = struct{}{}
	if !strings.HasPrefix(importPath, internalPackagePrefix) {
		return
	}
	directory := filepath.Join(repositoryRoot(t), "server", strings.TrimPrefix(importPath, "github.com/Stasyamba/BombersOpensource/server/"))
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			switch node.(type) {
			case *ast.GoStmt, *ast.SendStmt, *ast.ChanType:
				t.Errorf("%s declares asynchronous/channel work reachable from world", path)
			}
			if field, ok := node.(*ast.Field); ok {
				if _, provider := field.Type.(*ast.FuncType); provider {
					t.Errorf("%s exposes function provider field on world dependency surface", path)
				}
			}
			return true
		})
		for _, imported := range file.Imports {
			child := strings.Trim(imported.Path.Value, "\"")
			if strings.HasPrefix(child, internalPackagePrefix) {
				inspectPackage(t, child, visited)
				continue
			}
			if !allowedExternalImport(importPath, child) {
				t.Errorf("%s imports unclassified external package %q", path, child)
			}
		}
	}
}

func assertDataOnlyType(t *testing.T, typ reflect.Type, seen map[reflect.Type]bool) {
	t.Helper()
	if typ == nil || seen[typ] {
		return
	}
	seen[typ] = true
	switch typ.Kind() {
	case reflect.Func, reflect.Chan:
		t.Errorf("public world surface contains %s type %s", typ.Kind(), typ)
	case reflect.Pointer, reflect.Slice, reflect.Array:
		assertDataOnlyType(t, typ.Elem(), seen)
	case reflect.Map:
		assertDataOnlyType(t, typ.Key(), seen)
		assertDataOnlyType(t, typ.Elem(), seen)
	case reflect.Interface:
		t.Errorf("public world surface contains interface/provider type %s", typ)
	case reflect.Struct:
		for index := 0; index < typ.NumField(); index++ {
			assertDataOnlyType(t, typ.Field(index).Type, seen)
		}
	}
}

const internalPackagePrefix = "github.com/Stasyamba/BombersOpensource/server/internal/"

var pureExternalImports = map[string]struct{}{
	"bytes":         {},
	"encoding/json": {},
	"errors":        {},
	"math":          {},
	"math/bits":     {},
	"sort":          {},
	"strconv":       {},
	"strings":       {},
	"unicode/utf8":  {},
}

type importEdge struct {
	from string
	to   string
}

var scopedExternalImportEdges = map[importEdge]struct{}{
	{from: internalPackagePrefix + "catalog", to: "fmt"}:   {},
	{from: internalPackagePrefix + "catalog", to: "io/fs"}: {},
}

func allowedExternalImport(importer, imported string) bool {
	if _, ok := pureExternalImports[imported]; ok {
		return true
	}
	_, ok := scopedExternalImportEdges[importEdge{from: importer, to: imported}]
	return ok
}

func TestStep_G13K02ExternalImportAllowlistRejectsBlockingAndUnknownEdges(t *testing.T) {
	for _, tc := range []struct {
		name     string
		importer string
		imported string
		allowed  bool
	}{
		{name: "pure errors", importer: internalPackagePrefix + "game", imported: "errors", allowed: true},
		{name: "catalog fs edge", importer: internalPackagePrefix + "catalog", imported: "io/fs", allowed: true},
		{name: "fs outside catalog", importer: internalPackagePrefix + "game", imported: "io/fs", allowed: false},
		{name: "direct io pipe surface", importer: internalPackagePrefix + "game", imported: "io", allowed: false},
		{name: "catalog os", importer: internalPackagePrefix + "catalog", imported: "os", allowed: false},
		{name: "unclassified external", importer: internalPackagePrefix + "game", imported: "crypto/rand", allowed: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := allowedExternalImport(tc.importer, tc.imported); got != tc.allowed {
				t.Fatalf("allowedExternalImport(%q, %q) = %t, want %t", tc.importer, tc.imported, got, tc.allowed)
			}
		})
	}
}
