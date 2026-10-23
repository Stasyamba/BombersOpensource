package httpgen

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	productionOpenAPI = "contracts/http/openapi.yaml"
	productionGo      = "server/internal/transport/httpgen/openapi.gen.go"
	productionTS      = "web/src/api/httpgen/openapi.gen.ts"
)

func TestF05ProductionOpenAPIAndGeneratedOutputs(t *testing.T) {
	root := repositoryRoot(t)
	contract := filepath.Join(root, productionOpenAPI)
	fixture := filepath.Join(root, "tests/fixtures/F05/stable-contract.openapi.json")
	requireStableContract(t, contract)
	assertSameFile(t, fixture, contract)
	run(t, filepath.Join(root, "server", "internal", "transport", "httpgen"), f05Node(t), "testdata/validate_fixture.mjs", contract, filepath.Dir(fixture))

	temp := t.TempDir()
	goFirst, goSecond := filepath.Join(temp, "go-first.go"), filepath.Join(temp, "go-second.go")
	generateGo(t, root, contract, goFirst)
	generateGo(t, root, contract, goSecond)
	assertSameFile(t, goFirst, goSecond)
	assertSameFile(t, goFirst, filepath.Join(root, productionGo))
	run(t, root, f05Go(t), "-C", filepath.Join(root, "server"), "build", filepath.Join(root, productionGo))
	assertGeneratedGoTypes(t, filepath.Join(root, productionGo))

	tsFirst, tsSecond := filepath.Join(temp, "ts-first.ts"), filepath.Join(temp, "ts-second.ts")
	generateTS(t, root, contract, tsFirst)
	generateTS(t, root, contract, tsSecond)
	assertSameFile(t, tsFirst, tsSecond)
	assertSameFile(t, tsFirst, filepath.Join(root, productionTS))
	run(t, root, filepath.Join(root, "web", "node_modules", ".bin", "tsc"), "--noEmit", "--strict", "--skipLibCheck", "--lib", "ES2022", filepath.Join(root, productionTS))
	assertGeneratedTSTypes(t, filepath.Join(root, productionTS))
}

func TestF05ProductionContractNegativeGuards(t *testing.T) {
	root := repositoryRoot(t)
	fixture := filepath.Join(root, "tests/fixtures/F05/stable-contract.openapi.json")
	temp := t.TempDir()

	missing := filepath.Join(temp, "missing.yaml")
	if err := stableContractError(missing); err == nil {
		t.Fatal("missing production schema was accepted")
	}
	empty := filepath.Join(temp, "empty.yaml")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := stableContractError(empty); err == nil {
		t.Fatal("empty production schema was accepted")
	}

	weakened := filepath.Join(temp, "weakened.yaml")
	contents, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(contents, &document); err != nil {
		t.Fatal(err)
	}
	schemas := document["components"].(map[string]any)["schemas"].(map[string]any)
	catalog := schemas["Catalog"].(map[string]any)
	catalog["required"] = []any{"content_version"}
	encoded, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(weakened, encoded, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := stableContractError(weakened); err == nil {
		t.Fatal("weakened catalog schema was accepted")
	}

	generated := filepath.Join(temp, "expected.go")
	generateGo(t, root, fixture, generated)
	if err := requireFreshOutput(generated, generated); err != nil {
		t.Fatalf("fresh generated output rejected: %v", err)
	}
	if err := requireFreshOutput(filepath.Join(temp, "missing.go"), generated); err == nil {
		t.Fatal("missing generated output was accepted")
	}
	stale := filepath.Join(temp, "stale.go")
	if err := os.WriteFile(stale, append(append([]byte(nil), contents...), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := requireFreshOutput(stale, generated); err == nil {
		t.Fatal("stale generated output was accepted")
	}
	generatedTS := filepath.Join(temp, "expected.ts")
	generateTS(t, root, fixture, generatedTS)
	if err := requireFreshOutput(generatedTS, generatedTS); err != nil {
		t.Fatalf("fresh generated TypeScript output rejected: %v", err)
	}
	if err := requireFreshOutput(filepath.Join(temp, "missing.ts"), generatedTS); err == nil {
		t.Fatal("missing generated TypeScript output was accepted")
	}
	staleTS := filepath.Join(temp, "stale.ts")
	if err := os.WriteFile(staleTS, append(append([]byte(nil), contents...), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := requireFreshOutput(staleTS, generatedTS); err == nil {
		t.Fatal("stale generated TypeScript output was accepted")
	}
}

func generateGo(t *testing.T, root, contract, output string) {
	t.Helper()
	run(t, root, f05Go(t), "-C", filepath.Join(root, "server", "tools", "httpgen"), "tool", "oapi-codegen", "-generate", "types,skip-prune", "-package", "httpgen", "-o", output, contract)
}

func generateTS(t *testing.T, root, contract, output string) {
	t.Helper()
	run(t, root, filepath.Join(root, "web", "node_modules", ".bin", "openapi-typescript"), contract, "-o", output)
}

func requireStableContract(t *testing.T, path string) {
	t.Helper()
	if err := stableContractError(path); err != nil {
		t.Fatal(err)
	}
}

func stableContractError(path string) error {
	contents, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read stable OpenAPI %s: %w", path, err)
	}
	if len(bytes.TrimSpace(contents)) == 0 {
		return fmt.Errorf("stable OpenAPI %s is empty", path)
	}
	var document map[string]any
	if err := json.Unmarshal(contents, &document); err != nil {
		return fmt.Errorf("decode stable OpenAPI %s: %w", path, err)
	}
	if document["openapi"] != "3.1.0" {
		return fmt.Errorf("stable OpenAPI %s has unsupported version", path)
	}
	components, ok := document["components"].(map[string]any)
	if !ok {
		return fmt.Errorf("stable OpenAPI %s has no components", path)
	}
	schemas, ok := components["schemas"].(map[string]any)
	if !ok {
		return fmt.Errorf("stable OpenAPI %s has no schemas", path)
	}
	for _, name := range []string{"UUID", "Int64Decimal", "Profile", "Catalog", "Operation", "ConfirmedMatchResult", "SessionExpiredError", "RateLimitedError"} {
		if _, ok := schemas[name]; !ok {
			return fmt.Errorf("stable OpenAPI %s is missing %s", path, name)
		}
	}
	catalog, ok := schemas["Catalog"].(map[string]any)
	if !ok {
		return fmt.Errorf("stable OpenAPI %s has invalid Catalog", path)
	}
	properties, ok := catalog["properties"].(map[string]any)
	if !ok {
		return fmt.Errorf("stable OpenAPI %s has no Catalog properties", path)
	}
	for _, field := range []string{"content_version", "rules_version", "locations", "maps", "characters", "items", "offers", "starter_profile", "levels", "match_rewards"} {
		if _, ok := properties[field]; !ok {
			return fmt.Errorf("stable OpenAPI %s omits Catalog.%s", path, field)
		}
	}
	required, ok := catalog["required"].([]any)
	if !ok {
		return fmt.Errorf("stable OpenAPI %s has no Catalog required fields", path)
	}
	for _, field := range []string{"content_version", "rules_version", "locations", "maps", "characters", "items", "offers", "starter_profile", "levels", "match_rewards"} {
		found := false
		for _, requiredField := range required {
			if requiredField == field {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("stable OpenAPI %s permits missing Catalog.%s", path, field)
		}
	}
	return nil
}

func requireFreshOutput(actual, expected string) error {
	left, err := os.ReadFile(actual)
	if err != nil {
		return fmt.Errorf("read generated output %s: %w", actual, err)
	}
	right, err := os.ReadFile(expected)
	if err != nil {
		return fmt.Errorf("read expected generated output %s: %w", expected, err)
	}
	if len(left) == 0 || !bytes.Equal(left, right) {
		return fmt.Errorf("generated output %s is stale", actual)
	}
	return nil
}

func assertGeneratedGoTypes(t *testing.T, path string) {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"type Int64Decimal = string", "PriceMultiplier", "CrystalPrice", "CharacterColors", "QuickMatchesCompleted", "GoldSurvival", "type CatalogMap struct", "RequiredLevel", "Locations", "Maps", "type ConfirmedMatchResult struct", "type Operation struct"} {
		if !strings.Contains(string(contents), want) {
			t.Fatalf("generated Go output omits %q", want)
		}
	}
	for _, pattern := range []string{`Experience\s+Int64Decimal`, `Version\s+PositiveInt64Decimal`} {
		if !regexp.MustCompile(pattern).Match(contents) {
			t.Fatalf("generated Go output omits %s", pattern)
		}
	}
}

func assertGeneratedTSTypes(t *testing.T, path string) {
	t.Helper()
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Int64Decimal: string", "experience: components[\"schemas\"][\"Int64Decimal\"]", "price_gold: components[\"schemas\"][\"Int64Decimal\"]", "price_multiplier: number", "crystal_price: components[\"schemas\"][\"Int64Decimal\"]", "locations:", "maps:", "character_colors:", "quick_matches_completed:", "gold_survival?:", "ConfirmedMatchResult:"} {
		if !strings.Contains(string(contents), want) {
			t.Fatalf("generated TypeScript output omits %q", want)
		}
	}
}
