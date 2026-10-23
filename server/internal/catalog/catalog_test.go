package catalog_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/fstest"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
)

func TestLoadFirstRelease_F04K01PublishedBundle(t *testing.T) {
	distribution := repositoryDistributionFS(t)
	bundle := publishedBundle(t, distribution)
	assertPublishedMapCodes(t, bundle)

	t.Chdir(t.TempDir())
	assertFirstCatalog(t, mustLoadFirstRelease(t, distribution))
}

func TestLoadRelease_MultipleLocationsKeepMapOrderAndOwnership(t *testing.T) {
	bundle := publishedBundle(t, repositoryDistributionFS(t))
	release := mustLoadRelease(t, bundle)
	if got := release.Locations(); !reflect.DeepEqual(got, []catalog.Location{{Code: "fields", Name: "Поля", RequiredLevel: 1}, {Code: "castle", Name: "Подземелья замка", RequiredLevel: 4}}) {
		t.Fatalf("locations=%+v", got)
	}
	maps := release.Maps()
	if len(maps) != 4 || maps[0].Code != "fields-1" || maps[1].Code != "fields-2" || maps[2].Code != "castle-1" || maps[3].Code != "castle-2" {
		t.Fatalf("ordered maps=%+v", maps)
	}
	if arena, ok := release.DefaultArena("castle"); !ok || arena.Code != "castle-1" {
		t.Fatalf("castle default=%+v/%v", arena, ok)
	}
	if _, ok := release.DefaultArena("missing"); ok {
		t.Fatal("unknown location has default map")
	}
	maps[2].Rows[0] = "changed"
	if arena, _ := release.Map("castle-1"); arena.Rows[0] == "changed" {
		t.Fatal("release map leaked mutable rows")
	}

	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
	}{
		{"cross-location map", func(doc map[string]any) { doc["maps"].([]any)[2].(map[string]any)["location_code"] = "unknown" }},
		{"location without map", func(doc map[string]any) { doc["locations"].([]any)[1].(map[string]any)["code"] = "unused" }},
		{"duplicate location", func(doc map[string]any) { doc["locations"].([]any)[1].(map[string]any)["code"] = "fields" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := mutatedBundle(t, bundle, func(_ *testing.T, doc map[string]any) { tc.mutate(doc) })
			if _, err := catalog.LoadRelease(bad); err == nil {
				t.Fatal("invalid multi-location release accepted")
			}
		})
	}
}

func TestContent03RetainsContent02OperationContractAndGameplayValues(t *testing.T) {
	root := repositoryDistributionFS(t)
	previousBytes, err := fs.ReadFile(root, "content/releases/content-02.json")
	if err != nil {
		t.Fatal(err)
	}
	currentBytes, err := fs.ReadFile(root, "content/releases/content-03.json")
	if err != nil {
		t.Fatal(err)
	}
	previous := mustLoadRelease(t, previousBytes)
	current := mustLoadRelease(t, currentBytes)
	if previous.OperationContractID() != "content-02" || current.OperationContractID() != previous.OperationContractID() {
		t.Fatalf("operation contract previous/current=%q/%q", previous.OperationContractID(), current.OperationContractID())
	}
	left, right := previous.Manifest(), current.Manifest()
	for _, tc := range []struct {
		name     string
		old, new any
	}{
		{"characters", left.Characters, right.Characters}, {"items", left.Items, right.Items}, {"colors", left.Colors, right.Colors}, {"offers", left.Offers, right.Offers},
		{"starter", left.Starter, right.Starter}, {"levels", left.Levels, right.Levels}, {"match rewards", left.Rewards, right.Rewards}, {"economy", left.Economy, right.Economy},
	} {
		if !reflect.DeepEqual(tc.old, tc.new) {
			t.Errorf("%s changed across map-only release", tc.name)
		}
	}
	if !reflect.DeepEqual(previous.Maps(), current.Maps()[:2]) {
		t.Fatal("Fields maps changed in content-03")
	}
}

func TestContent04ChangesOnlyResultRulesAndKeepsQuotedOperations(t *testing.T) {
	root := repositoryDistributionFS(t)
	previousBytes, err := fs.ReadFile(root, "content/releases/content-03.json")
	if err != nil {
		t.Fatal(err)
	}
	previous := mustLoadRelease(t, previousBytes)
	currentBytes, err := fs.ReadFile(root, "content/releases/content-04.json")
	if err != nil {
		t.Fatal(err)
	}
	current := mustLoadRelease(t, currentBytes)
	if current.ID() != "content-04" || current.OperationContractID() != previous.OperationContractID() {
		t.Fatalf("release/operation contract=%q/%q", current.ID(), current.OperationContractID())
	}
	old, next := previous.Manifest(), current.Manifest()
	for _, pair := range []struct {
		name      string
		old, next any
	}{
		{"locations", old.Locations, next.Locations}, {"characters", old.Characters, next.Characters},
		{"items", old.Items, next.Items}, {"colors", old.Colors, next.Colors},
		{"offers", old.Offers, next.Offers}, {"starter", old.Starter, next.Starter},
		{"levels", old.Levels, next.Levels}, {"maps", previous.Maps(), current.Maps()},
	} {
		if !reflect.DeepEqual(pair.old, pair.next) {
			t.Errorf("%s changed despite unchanged purchase/selection contracts", pair.name)
		}
	}
	if next.Rewards != (catalog.MatchRewards{Winner: 20, Second: 10, Third: 5, Fourth: 2, SimultaneousFinalDefeat: 2}) ||
		next.Economy != (catalog.EconomyRules{SurvivalGoldIntervalSeconds: 20, QuickRewardMatches: 100, QuickRewardCrystals: 1, SurvivalGoldCarryEnabled: true}) {
		t.Fatalf("content-04 result rules=%+v/%+v", next.Rewards, next.Economy)
	}
}

func TestContent05DiscountsOnlyFirstUsesAndKeepsOldOperationIntentHash(t *testing.T) {
	root := repositoryDistributionFS(t)
	oldBytes, err := fs.ReadFile(root, "content/releases/content-04.json")
	if err != nil {
		t.Fatal(err)
	}
	old := mustLoadRelease(t, oldBytes)
	current := mustLoadRelease(t, publishedBundle(t, root))
	if current.ID() != "content-05" || current.OperationContractID() != "content-02" {
		t.Fatalf("new release/quote contract=%q/%q", current.ID(), current.OperationContractID())
	}
	before, after := old.Manifest(), current.Manifest()
	if !reflect.DeepEqual(old.Maps(), current.Maps()) || !reflect.DeepEqual(before.Offers, after.Offers) || !reflect.DeepEqual(before.Colors, after.Colors) || before.Rewards != after.Rewards || before.Economy != after.Economy || !reflect.DeepEqual(before.Starter, after.Starter) {
		t.Fatal("unchanged maps, rewards, economy, offers, colors or starter drifted")
	}
	wantFirst := map[string]int{"small-medkit": 10, "dynamite": 25, "smoke": 30, "mine": 40, "medium-medkit": 50, "chameleon": 75}
	oldItems := make(map[string]catalog.Item, len(before.Items))
	for _, item := range before.Items {
		oldItems[item.Code] = item
	}
	for _, item := range after.Items {
		oldItem := oldItems[item.Code]
		if item.PriceGold != wantFirst[item.Code] || item.SecondUsePriceGold != oldItem.PriceGold*oldItem.PriceMultiplier || item.MaxUsesPerMatch != oldItem.MaxUsesPerMatch {
			t.Errorf("item %s introductory/second/cap=%+v", item.Code, item)
		}
		for owned := int64(1); owned < int64(item.MaxUsesPerMatch); owned++ {
			got, ok := catalog.ItemPriceGold(item, owned)
			want, oldOK := catalog.ItemPriceGold(oldItem, owned)
			if !ok || !oldOK || got != want {
				t.Errorf("%s owned=%d quote=%d/%v, old=%d/%v", item.Code, owned, got, ok, want, oldOK)
			}
		}
	}
	withoutSecond := mutatedBundle(t, publishedBundle(t, root), func(_ *testing.T, doc map[string]any) {
		delete(doc["items"].([]any)[0].(map[string]any), "second_use_price_gold")
	})
	if _, err := catalog.LoadRelease(withoutSecond); err == nil {
		t.Fatal("content-05 item without explicit second-use anchor accepted")
	}
}

func TestItemPriceGoldIntroHistoricalFallbackLimitsAndOverflow(t *testing.T) {
	for _, tc := range []struct {
		name  string
		item  catalog.Item
		owned int64
		want  int64
		ok    bool
	}{
		{"intro-first", catalog.Item{PriceGold: 10, SecondUsePriceGold: 400, PriceMultiplier: 5, MaxUsesPerMatch: 5}, 0, 10, true},
		{"intro-second", catalog.Item{PriceGold: 10, SecondUsePriceGold: 400, PriceMultiplier: 5, MaxUsesPerMatch: 5}, 1, 400, true},
		{"intro-third", catalog.Item{PriceGold: 10, SecondUsePriceGold: 400, PriceMultiplier: 5, MaxUsesPerMatch: 5}, 2, 2000, true},
		{"historical-second", catalog.Item{PriceGold: 80, PriceMultiplier: 5, MaxUsesPerMatch: 5}, 1, 400, true},
		{"historical-third", catalog.Item{PriceGold: 80, PriceMultiplier: 5, MaxUsesPerMatch: 5}, 2, 2000, true},
		{"cap", catalog.Item{PriceGold: 10, SecondUsePriceGold: 400, PriceMultiplier: 5, MaxUsesPerMatch: 5}, 5, 0, false},
		{"negative-owned", catalog.Item{PriceGold: 10, SecondUsePriceGold: 400, PriceMultiplier: 5, MaxUsesPerMatch: 5}, -1, 0, false},
		{"overflow", catalog.Item{PriceGold: 10, SecondUsePriceGold: math.MaxInt64, PriceMultiplier: 5, MaxUsesPerMatch: 5}, 2, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := catalog.ItemPriceGold(tc.item, tc.owned)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("quote=%d/%v, want %d/%v", got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestContent03CastleMapsMatchApprovedDraftAndDeclareAuthorship(t *testing.T) {
	root := repositoryDistributionFS(t)
	active := publishedBundle(t, root)
	proposalBytes, err := fs.ReadFile(root, "docs/design-proposals/castle-mvp-2026-09-25/maps.proposed.json")
	if err != nil {
		t.Fatal(err)
	}
	var current struct {
		Maps       []map[string]any `json:"maps"`
		Provenance struct {
			Maps []struct {
				Code             string `json:"code"`
				Source           string `json:"source"`
				SHA256           string `json:"sha256"`
				Origin           string `json:"origin"`
				SourceRepository string `json:"source_repository"`
				SourceCommit     string `json:"source_commit"`
				HashScope        string `json:"hash_scope"`
			} `json:"maps"`
		} `json:"provenance"`
	}
	var draft struct {
		Maps []map[string]any `json:"maps"`
	}
	if err := json.Unmarshal(active, &current); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(proposalBytes, &draft); err != nil {
		t.Fatal(err)
	}
	if len(current.Maps) != 4 || len(current.Provenance.Maps) != 4 || len(draft.Maps) != 2 {
		t.Fatal("incomplete approved map/provenance roster")
	}
	for index := 0; index < 2; index++ {
		reference := current.Provenance.Maps[index]
		if reference.Origin != "reference" || reference.SourceRepository != "Bombers-Client-New" || reference.SourceCommit == "" || reference.HashScope != "source-file" {
			t.Fatalf("Fields provenance[%d]=%+v", index, reference)
		}
		approved := draft.Maps[index]
		delete(approved, "proposal_stats")
		actual := current.Maps[index+2]
		if !reflect.DeepEqual(actual, approved) {
			t.Errorf("castle-%d differs from approved proposal", index+1)
		}
		origin := current.Provenance.Maps[index+2]
		canonical, err := json.Marshal(actual)
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(canonical)
		if origin.Code != actual["code"] || origin.Origin != "authored" || origin.SourceRepository != "BombersOpensource" || origin.SourceCommit != "" || origin.HashScope != "canonical-map-json" || origin.SHA256 != hex.EncodeToString(digest[:]) {
			t.Fatalf("Castle provenance[%d]=%+v", index, origin)
		}
	}
}

func TestLoadFirstRelease_F04K01SuppliedFilesystem(t *testing.T) {
	bundle := publishedBundle(t, repositoryDistributionFS(t))
	filesystem := fstest.MapFS{
		catalog.FirstReleasePath: &fstest.MapFile{Data: bundle},
	}

	t.Chdir(t.TempDir())
	assertFirstCatalog(t, mustLoadFirstRelease(t, filesystem))

	changed := mutatedBundle(t, bundle, func(_ *testing.T, document map[string]any) {
		document["id"] = "content-02"
	})
	changedRelease := mustLoadFirstRelease(t, fstest.MapFS{
		catalog.FirstReleasePath: &fstest.MapFile{Data: changed},
	})
	if got, want := changedRelease.ID(), "content-02"; got != want {
		t.Errorf("changed filesystem release ID = %q, want %q", got, want)
	}

	_, err := catalog.LoadFirstRelease(fstest.MapFS{
		catalog.FirstReleasePath: &fstest.MapFile{Data: []byte("{")},
	})
	var syntaxError *json.SyntaxError
	if !errors.As(err, &syntaxError) {
		t.Errorf("LoadFirstRelease(malformed MapFS) error = %v, want JSON syntax error", err)
	}
}

func TestLoadFirstRelease_RejectsMissingBundle(t *testing.T) {
	_, err := catalog.LoadFirstRelease(fstest.MapFS{})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("LoadFirstRelease(empty MapFS) error = %v, want fs.ErrNotExist", err)
	}
}

func TestLoadRelease_F04K01FractionalDurationPreserved(t *testing.T) {
	bundle := publishedBundle(t, repositoryDistributionFS(t))
	release := mustLoadRelease(t, mutatedBundle(t, bundle, func(_ *testing.T, document map[string]any) {
		item(document, 0)["effect_duration_microseconds"] = int64(1_500_000)
	}))

	if got, want := release.Manifest().Items[0].EffectDurationMicroseconds, int64(1_500_000); got != want {
		t.Errorf("dynamite EffectDurationMicroseconds = %d, want exact %d", got, want)
	}
}

func TestLoadRelease_F04K02RejectsInvalidMapAndCatalogData(t *testing.T) {
	bundle := publishedBundle(t, repositoryDistributionFS(t))
	tests := []struct {
		name   string
		code   catalog.ValidationCode
		field  string
		mutate func(t *testing.T, document map[string]any)
	}{
		{
			name:  "declared width",
			code:  catalog.InvalidDimensions,
			field: "maps[0].width",
			mutate: func(_ *testing.T, document map[string]any) {
				firstMap(document)["width"] = 16
			},
		},
		{
			name:  "declared height",
			code:  catalog.InvalidDimensions,
			field: "maps[0].height",
			mutate: func(_ *testing.T, document map[string]any) {
				firstMap(document)["height"] = 10
			},
		},
		{
			name:  "wrong row count",
			code:  catalog.InvalidDimensions,
			field: "maps[0].rows",
			mutate: func(_ *testing.T, document map[string]any) {
				rows := firstMap(document)["rows"].([]any)
				firstMap(document)["rows"] = rows[:len(rows)-1]
			},
		},
		{
			name:  "wrong row width",
			code:  catalog.InvalidDimensions,
			field: "maps[0].rows[0]",
			mutate: func(_ *testing.T, document map[string]any) {
				firstMap(document)["rows"].([]any)[0] = "..+.#++.#.++#.+."
			},
		},
		{
			name:  "unsupported cell symbol",
			code:  catalog.InvalidDimensions,
			field: "maps[0].rows[0]",
			mutate: func(_ *testing.T, document map[string]any) {
				firstMap(document)["rows"].([]any)[0] = "x.+.#++.#.++#.+.."
			},
		},
		{
			name:  "duplicate character code",
			code:  catalog.DuplicateCode,
			field: "characters[2].code",
			mutate: func(_ *testing.T, document map[string]any) {
				character(document, 2)["code"] = "joe"
			},
		},
		{
			name:  "cross kind duplicate code",
			code:  catalog.DuplicateCode,
			field: "items[0].code",
			mutate: func(_ *testing.T, document map[string]any) {
				item(document, 0)["code"] = "joe"
			},
		},
		{
			name:  "missing map location reference",
			code:  catalog.InvalidReference,
			field: "maps[0].location_code",
			mutate: func(_ *testing.T, document map[string]any) {
				firstMap(document)["location_code"] = "missing"
			},
		},
		{
			name:  "missing selected character reference",
			code:  catalog.InvalidReference,
			field: "starter_profile.selected_character",
			mutate: func(_ *testing.T, document map[string]any) {
				starter(document)["selected_character"] = "missing"
			},
		},
		{
			name:  "missing owned character reference",
			code:  catalog.InvalidReference,
			field: "starter_profile.owned_character_codes[1]",
			mutate: func(_ *testing.T, document map[string]any) {
				starter(document)["owned_character_codes"].([]any)[1] = "missing"
			},
		},
		{
			name:  "wrong spawn count",
			code:  catalog.InvalidSpawn,
			field: "maps[0].spawns",
			mutate: func(_ *testing.T, document map[string]any) {
				spawns := firstMap(document)["spawns"].([]any)
				firstMap(document)["spawns"] = spawns[:len(spawns)-1]
			},
		},
		{
			name:  "duplicate spawn",
			code:  catalog.InvalidSpawn,
			field: "maps[0].spawns[1]",
			mutate: func(_ *testing.T, document map[string]any) {
				firstMap(document)["spawns"].([]any)[1] = firstMap(document)["spawns"].([]any)[0]
			},
		},
		{
			name:  "out of bounds spawn",
			code:  catalog.InvalidSpawn,
			field: "maps[0].spawns[0]",
			mutate: func(_ *testing.T, document map[string]any) {
				spawn(document, 0, 0)["column"] = 17
			},
		},
		{
			name:  "crate spawn",
			code:  catalog.InvalidSpawn,
			field: "maps[0].spawns[0]",
			mutate: func(_ *testing.T, document map[string]any) {
				spawn(document, 0, 0)["column"] = 2
			},
		},
		{
			name:  "wall spawn",
			code:  catalog.InvalidSpawn,
			field: "maps[0].spawns[0]",
			mutate: func(_ *testing.T, document map[string]any) {
				spawn(document, 0, 0)["column"] = 4
			},
		},
		{
			name:  "negative quota",
			code:  catalog.InvalidBonusQuota,
			field: "maps[0].hidden_bonus_quotas.capacity",
			mutate: func(_ *testing.T, document map[string]any) {
				firstMap(document)["hidden_bonus_quotas"].(map[string]any)["capacity"] = -1
			},
		},
		{
			name:  "more hidden bonuses than crates",
			code:  catalog.InvalidBonusQuota,
			field: "maps[1].hidden_bonus_quotas.gold",
			mutate: func(_ *testing.T, document map[string]any) {
				secondMap(document)["hidden_bonus_quotas"].(map[string]any)["gold"] = 29
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := catalog.LoadRelease(mutatedBundle(t, bundle, tc.mutate))
			requireValidationError(t, err, tc.code, tc.field)
		})
	}
}

func TestLoadRelease_F04K03ReleaseSnapshotDoesNotChange(t *testing.T) {
	bundle := publishedBundle(t, repositoryDistributionFS(t))
	first := mustLoadRelease(t, bundle)
	second := mustLoadRelease(t, mutatedBundle(t, bundle, func(_ *testing.T, document map[string]any) {
		document["id"] = "content-02"
	}))

	if got, want := first.ID(), "content-05"; got != want {
		t.Fatalf("first release ID = %q, want %q", got, want)
	}
	if got, want := second.ID(), "content-02"; got != want {
		t.Fatalf("second release ID = %q, want %q", got, want)
	}

	firstManifest := first.Manifest()
	firstManifest.Characters[0].Name = "changed outside the release"
	firstManifest.Items[0].Name = "changed outside the release"
	firstManifest.Offers[0].GrantedAmount = -1
	firstManifest.Levels[0].RewardGold = -1
	firstManifest.Starter.OwnedCharacterCodes[0] = "changed outside the release"
	firstArena, ok := first.Map("fields-1")
	if !ok {
		t.Fatal("first release did not expose fields-1")
	}
	firstArena.Rows[0] = "#################"
	firstArena.Spawns[0] = catalog.Cell{Column: 9, Row: 9}

	if got, want := first.ID(), "content-05"; got != want {
		t.Errorf("first release ID after newer load = %q, want %q", got, want)
	}
	currentManifest := first.Manifest()
	if got, want := currentManifest.Characters[0].Name, "Джо"; got != want {
		t.Errorf("first character after returned-manifest mutation = %q, want %q", got, want)
	}
	if got, want := currentManifest.Items[0].Name, "Динамит"; got != want {
		t.Errorf("first item after returned-manifest mutation = %q, want %q", got, want)
	}
	if got, want := currentManifest.Offers[0].GrantedAmount, 100; got != want {
		t.Errorf("first offer after returned-manifest mutation = %d, want %d", got, want)
	}
	if got, want := currentManifest.Levels[0].RewardGold, 0; got != want {
		t.Errorf("first level after returned-manifest mutation = %d, want %d", got, want)
	}
	if got, want := currentManifest.Starter.OwnedCharacterCodes[0], "joe"; got != want {
		t.Errorf("first starter ownership after returned-manifest mutation = %q, want %q", got, want)
	}
	currentArena, ok := first.Map("fields-1")
	if !ok {
		t.Fatal("first release lost fields-1 after newer load")
	}
	if got, want := currentArena.Rows[0], "..+.#++.#.++#.+.."; got != want {
		t.Errorf("first map row after returned-map mutation = %q, want %q", got, want)
	}
	if got, want := currentArena.Spawns[0], (catalog.Cell{Column: 0, Row: 0}); got != want {
		t.Errorf("first spawn after returned-map mutation = %#v, want %#v", got, want)
	}
}

func mustLoadRelease(t *testing.T, contents []byte) catalog.Release {
	t.Helper()
	release, err := catalog.LoadRelease(contents)
	if err != nil {
		t.Fatalf("LoadRelease() error = %v, want accepted F04 content release", err)
	}
	return release
}

func mustLoadFirstRelease(t *testing.T, filesystem fs.FS) catalog.Release {
	t.Helper()
	release, err := catalog.LoadFirstRelease(filesystem)
	if err != nil {
		t.Fatalf("LoadFirstRelease() error = %v, want release from %s", err, catalog.FirstReleasePath)
	}
	return release
}

func publishedBundle(t *testing.T, filesystem fs.FS) []byte {
	t.Helper()
	contents, err := fs.ReadFile(filesystem, catalog.FirstReleasePath)
	if err != nil {
		t.Fatalf("read published bundle %s: %v", catalog.FirstReleasePath, err)
	}
	if !json.Valid(contents) {
		t.Fatalf("published bundle %s is not valid JSON", catalog.FirstReleasePath)
	}
	return contents
}

func repositoryDistributionFS(t *testing.T) fs.FS {
	t.Helper()
	workingDirectory, err := os.Getwd()
	if err != nil {
		t.Fatalf("get catalog test directory: %v", err)
	}
	return os.DirFS(filepath.Clean(filepath.Join(workingDirectory, "../../..")))
}

func assertPublishedMapCodes(t *testing.T, contents []byte) {
	t.Helper()
	var document struct {
		Maps []struct {
			Code string `json:"code"`
		} `json:"maps"`
	}
	if err := json.Unmarshal(contents, &document); err != nil {
		t.Fatalf("decode published bundle map list: %v", err)
	}
	if got, want := len(document.Maps), 4; got != want {
		t.Fatalf("published map count = %d, want %d", got, want)
	}
	if got, want := []string{document.Maps[0].Code, document.Maps[1].Code, document.Maps[2].Code, document.Maps[3].Code}, []string{"fields-1", "fields-2", "castle-1", "castle-2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("published map codes = %v, want %v", got, want)
	}
}

func mutatedBundle(t *testing.T, source []byte, mutate func(t *testing.T, document map[string]any)) []byte {
	t.Helper()
	var document map[string]any
	if err := json.Unmarshal(source, &document); err != nil {
		t.Fatalf("decode published bundle for mutation: %v", err)
	}
	mutate(t, document)
	contents, err := json.Marshal(document)
	if err != nil {
		t.Fatalf("encode mutated bundle: %v", err)
	}
	return contents
}

func requireValidationError(t *testing.T, err error, wantCode catalog.ValidationCode, wantField string) {
	t.Helper()
	if err == nil {
		t.Fatal("LoadRelease() error = nil, want validation error before match admission")
	}
	var validationError *catalog.ValidationError
	if !errors.As(err, &validationError) {
		t.Fatalf("LoadRelease() error = %v, want *catalog.ValidationError with code %q at %q", err, wantCode, wantField)
	}
	if got := validationError.Code; got != wantCode {
		t.Errorf("validation code = %q, want %q", got, wantCode)
	}
	if got := validationError.Field; got != wantField {
		t.Errorf("validation field = %q, want %q", got, wantField)
	}
}

func firstMap(document map[string]any) map[string]any {
	return document["maps"].([]any)[0].(map[string]any)
}

func secondMap(document map[string]any) map[string]any {
	return document["maps"].([]any)[1].(map[string]any)
}

func character(document map[string]any, index int) map[string]any {
	return document["characters"].([]any)[index].(map[string]any)
}

func item(document map[string]any, index int) map[string]any {
	return document["items"].([]any)[index].(map[string]any)
}

func starter(document map[string]any) map[string]any {
	return document["starter_profile"].(map[string]any)
}

func spawn(document map[string]any, mapIndex, spawnIndex int) map[string]any {
	return document["maps"].([]any)[mapIndex].(map[string]any)["spawns"].([]any)[spawnIndex].(map[string]any)
}

func assertFirstCatalog(t *testing.T, release catalog.Release) {
	t.Helper()
	if got, want := release.ID(), "content-05"; got != want {
		t.Errorf("release ID = %q, want %q", got, want)
	}

	manifest := release.Manifest()
	if manifest.Economy != (catalog.EconomyRules{SurvivalGoldIntervalSeconds: 20, QuickRewardMatches: 100, QuickRewardCrystals: 1, SurvivalGoldCarryEnabled: true}) {
		t.Errorf("economy = %+v", manifest.Economy)
	}
	if got, want := manifest.Location, (catalog.Location{Code: "fields", Name: "Поля", RequiredLevel: 1}); got != want {
		t.Errorf("location = %#v, want %#v", got, want)
	}

	wantCharacters := []catalog.Character{
		{Code: "joe", Name: "Джо", MaxHealth: 15, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500, PriceGold: 0, RequiredLevel: 1, StarterOwned: true},
		{Code: "r2-d3", Name: "R2-D3", MaxHealth: 15, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500, PriceGold: 0, RequiredLevel: 1, StarterOwned: true},
		{Code: "zombie", Name: "Зомби", MaxHealth: 20, BaseBombCapacity: 1, BaseBombRangeCells: 1, SpeedMilliCellsPerSecond: 2500, PriceGold: 120, RequiredLevel: 3},
	}
	if !reflect.DeepEqual(manifest.Characters, wantCharacters) {
		t.Errorf("characters = %#v, want %#v", manifest.Characters, wantCharacters)
	}

	wantItems := []catalog.Item{
		{Code: "dynamite", Name: "Динамит", PriceGold: 25, SecondUsePriceGold: 500, PriceMultiplier: 5, MaxUsesPerMatch: 5, RequiredLevel: 1},
		{Code: "mine", Name: "Мина", PriceGold: 40, SecondUsePriceGold: 600, PriceMultiplier: 5, MaxUsesPerMatch: 5, RequiredLevel: 1},
		{Code: "smoke", Name: "Дым", PriceGold: 30, SecondUsePriceGold: 500, PriceMultiplier: 5, MaxUsesPerMatch: 3, RequiredLevel: 1, EffectDurationSeconds: 130, GrowthSeconds: 10, ExistenceSeconds: 110, DissipationSeconds: 10},
		{Code: "chameleon", Name: "Хамелеон", PriceGold: 75, SecondUsePriceGold: 1000, PriceMultiplier: 5, MaxUsesPerMatch: 3, RequiredLevel: 1, EffectDurationSeconds: 15},
		{Code: "small-medkit", Name: "Малая аптечка", PriceGold: 10, SecondUsePriceGold: 400, PriceMultiplier: 5, MaxUsesPerMatch: 5, RequiredLevel: 1},
		{Code: "medium-medkit", Name: "Средняя аптечка", PriceGold: 50, SecondUsePriceGold: 750, PriceMultiplier: 5, MaxUsesPerMatch: 3, RequiredLevel: 1},
	}
	if !reflect.DeepEqual(manifest.Items, wantItems) {
		t.Errorf("items = %#v, want %#v", manifest.Items, wantItems)
	}

	wantColors := []catalog.Color{{Code: "default", Name: "Исходный", PriceCrystal: 1}, {Code: "scarlet", Name: "Алый", PriceCrystal: 1}, {Code: "azure", Name: "Голубой", PriceCrystal: 1}, {Code: "violet", Name: "Фиолетовый", PriceCrystal: 1}}
	if !reflect.DeepEqual(manifest.Colors, wantColors) {
		t.Errorf("colors = %#v, want %#v", manifest.Colors, wantColors)
	}

	wantOffers := []catalog.Offer{
		{Code: "small-gold", CrystalPrice: 1, GrantedCurrency: "gold", GrantedAmount: 100},
		{Code: "large-gold", CrystalPrice: 5, GrantedCurrency: "gold", GrantedAmount: 600},
		{Code: "small-energy", CrystalPrice: 1, GrantedCurrency: "energy", GrantedAmount: 10},
		{Code: "large-energy", CrystalPrice: 3, GrantedCurrency: "energy", GrantedAmount: 40},
	}
	if !reflect.DeepEqual(manifest.Offers, wantOffers) {
		t.Errorf("offers = %#v, want %#v", manifest.Offers, wantOffers)
	}

	wantStarter := catalog.StarterProfile{
		Experience: 0, Level: 1, Gold: 0, Crystals: 0, Energy: 40, OwnedCharacterCodes: []string{"joe", "r2-d3"},
		SelectedCharacter: "joe", AdditionalUses: 0,
	}
	if !reflect.DeepEqual(manifest.Starter, wantStarter) {
		t.Errorf("starter profile = %#v, want %#v", manifest.Starter, wantStarter)
	}

	wantLevels := []catalog.Level{
		{Number: 1, RequiredXP: 0, RewardGold: 0, MinimumEnergy: 0},
		{Number: 2, RequiredXP: 30, RewardGold: 25, MinimumEnergy: 40},
		{Number: 3, RequiredXP: 60, RewardGold: 25, MinimumEnergy: 40},
		{Number: 4, RequiredXP: 120, RewardGold: 25, MinimumEnergy: 40},
		{Number: 5, RequiredXP: 500, RewardGold: 25, MinimumEnergy: 40},
		{Number: 6, RequiredXP: 800, RewardGold: 25, MinimumEnergy: 40},
		{Number: 7, RequiredXP: 1200, RewardGold: 25, MinimumEnergy: 40},
		{Number: 8, RequiredXP: 1700, RewardGold: 25, MinimumEnergy: 40},
		{Number: 9, RequiredXP: 2300, RewardGold: 25, MinimumEnergy: 40},
		{Number: 10, RequiredXP: 3000, RewardGold: 25, MinimumEnergy: 40},
	}
	if !reflect.DeepEqual(manifest.Levels, wantLevels) {
		t.Errorf("levels = %#v, want %#v", manifest.Levels, wantLevels)
	}
	wantRewards := catalog.MatchRewards{Winner: 20, Second: 10, Third: 5, Fourth: 2, TechnicalDefeat: 0, SimultaneousFinalDefeat: 2}
	if got := manifest.Rewards; got != wantRewards {
		t.Errorf("match rewards = %#v, want %#v", got, wantRewards)
	}

	assertArena(t, release, expectedFieldsArena1())
	assertArena(t, release, expectedFieldsArena2())
	assertArena(t, release, expectedCastleArena1())
	assertArena(t, release, expectedCastleArena2())
}

func assertArena(t *testing.T, release catalog.Release, want catalog.Arena) {
	t.Helper()
	got, ok := release.Map(want.Code)
	if !ok {
		t.Fatalf("Map(%q) found = false, want true", want.Code)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Map(%q) = %#v, want %#v", want.Code, got, want)
	}

	floors, crates, walls := countCells(want.Rows)
	expectedCounts := [3]int{expectedFloorCount(want.Code), expectedCrateCount(want.Code), expectedWallCount(want.Code)}
	if got := [3]int{floors, crates, walls}; got != expectedCounts {
		t.Errorf("Map(%q) cell counts = %v, want %v", want.Code, got, expectedCounts)
	}
}

func countCells(rows []string) (floors, crates, walls int) {
	for _, row := range rows {
		for _, cell := range row {
			switch cell {
			case '.':
				floors++
			case '+':
				crates++
			case '#':
				walls++
			}
		}
	}
	return floors, crates, walls
}

func expectedFloorCount(code string) int {
	switch code {
	case "fields-1":
		return 55
	case "fields-2":
		return 71
	case "castle-1":
		return 61
	case "castle-2":
		return 120
	}
	return -1
}

func expectedCrateCount(code string) int {
	switch code {
	case "fields-1":
		return 66
	case "fields-2":
		return 56
	case "castle-1":
		return 86
	case "castle-2":
		return 48
	}
	return -1
}

func expectedWallCount(code string) int {
	switch code {
	case "fields-1":
		return 66
	case "fields-2":
		return 60
	case "castle-1":
		return 40
	case "castle-2":
		return 19
	}
	return -1
}

func expectedCastleArena1() catalog.Arena {
	return catalog.Arena{
		Code: "castle-1", LocationCode: "castle", Width: 17, Height: 11,
		Rows: []string{
			"...+.++.+.++.+...",
			".#+#+#.#+#.#+#+#.",
			".+.++.++.++.++.+.",
			"+#+#.#+#+#+#.#+#+",
			".++.++.+++.++.++.",
			"+#.#+#+#.#+#+#.#+",
			".++.++.+++.++.++.",
			"+#+#.#+#+#+#.#+#+",
			".+.++.++.++.++.+.",
			".#+#+#.#+#.#+#+#.",
			"...+.++.+.++.+...",
		},
		Spawns:            []catalog.Cell{{Column: 0, Row: 0}, {Column: 0, Row: 10}, {Column: 16, Row: 0}, {Column: 16, Row: 10}},
		HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5},
	}
}

func expectedCastleArena2() catalog.Arena {
	return catalog.Arena{
		Code: "castle-2", LocationCode: "castle", Width: 17, Height: 11,
		Rows: []string{
			"...+..+...+..+...",
			"..+..+..+..+..+..",
			".+.##..+.+..##.+.",
			"+..##.+...+.##..+",
			"..+..+..+..+..+..",
			".+..+..###..+..+.",
			"..+..+..+..+..+..",
			"+..##.+...+.##..+",
			".+.##..+.+..##.+.",
			"..+..+..+..+..+..",
			"...+..+...+..+...",
		},
		Spawns:            []catalog.Cell{{Column: 0, Row: 0}, {Column: 0, Row: 10}, {Column: 16, Row: 0}, {Column: 16, Row: 10}},
		HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5},
	}
}

func expectedFieldsArena1() catalog.Arena {
	return catalog.Arena{
		Code:         "fields-1",
		LocationCode: "fields",
		Width:        17,
		Height:       11,
		Rows: []string{
			"..+.#++.#.++#.+..",
			".+#+.##+.+##.+#+.",
			"+#+#++#.#.#++#+#+",
			"+#.##+.+++.+##+#+",
			".#+##.#####.##+#.",
			"+....+.+.+.+....+",
			".#+##.#####.##+#.",
			"+#.##+.+++.+##+#+",
			"+#+#++#.#.#++#+#+",
			".+#+.##+.+##.+#+.",
			"..+.#++.#.++#.+..",
		},
		Spawns:            []catalog.Cell{{Column: 0, Row: 0}, {Column: 0, Row: 10}, {Column: 16, Row: 0}, {Column: 16, Row: 10}},
		HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5},
	}
}

func expectedFieldsArena2() catalog.Arena {
	return catalog.Arena{
		Code:         "fields-2",
		LocationCode: "fields",
		Width:        17,
		Height:       11,
		Rows: []string{
			"..+.++.#..#.#.++.",
			".#####.#.+#.####.",
			".#.....#++#..+.+.",
			"+####.+.++.+.###.",
			".+++++#.#.#.#++..",
			"..++++++++++++++.",
			"#.###.#.#.#..##+#",
			"#+##.+.+..+.+.#.#",
			"..#..###++#.###.#",
			".###.+.#+.#.+#.+.",
			".+.+++.#..#++.+.+",
		},
		Spawns:            []catalog.Cell{{Column: 0, Row: 5}, {Column: 9, Row: 10}, {Column: 8, Row: 0}, {Column: 16, Row: 4}},
		HiddenBonusQuotas: catalog.BonusQuotas{Capacity: 8, Power: 8, Speed: 8, Heal: 4, Gold: 5},
	}
}
