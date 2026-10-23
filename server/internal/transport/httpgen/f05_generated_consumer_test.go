package httpgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestF05GeneratedTypesAreUsableByConsumers(t *testing.T) {
	root := repositoryRoot(t)
	fixture := filepath.Join(root, "tests", "fixtures", "F05", "stable-contract.openapi.json")
	temp := t.TempDir()

	goTypes := filepath.Join(temp, "types.go")
	generateGo(t, root, fixture, goTypes)
	goConsumer := filepath.Join(temp, "consumer.go")
	goSource := strings.Join([]string{
		"package httpgen",
		"",
		"func generatedConsumer() {",
		"  var expired SessionExpiredError",
		"  expired.Error.Message = \"expired\"",
		"  expired.Error.Code = SessionExpiredErrorErrorCode(\"SESSION_EXPIRED\")",
		"  var applied AppliedOperation",
		"  applied.Kind = AppliedOperationKind(\"purchase\")",
		"  applied.Status = AppliedOperationStatus(\"applied\")",
		"  var participant FinishedParticipant",
		"  participant.Outcome = FinishedParticipantOutcome(\"technical_defeat\")",
		"  participant.AwardedXp = \"0\"",
		"  participant.EnergyRefund = \"0\"",
		"  var place PlaceRange",
		"  place.From, place.To = 2, 3",
		"}",
	}, "\n")
	if err := os.WriteFile(goConsumer, []byte(goSource), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, root, f05Go(t), "-C", filepath.Join(root, "server", "tools", "httpgen"), "build", goTypes, goConsumer)

	tsTypes := filepath.Join(temp, "types.ts")
	generateTS(t, root, fixture, tsTypes)
	tsConsumer := filepath.Join(temp, "consumer.ts")
	tsSource := strings.Join([]string{
		"import type { components } from './types.js'",
		"",
		"const profile: components['schemas']['Profile'] = {",
		"  id: '22ab6c12-ee04-428e-ac27-ee7dcfb8fb7f', nickname: 'Игрок 7', experience: '1', level: 1, version: '1',",
		"  wallets: { gold: '0', crystal: '0' }, character_colors: [{ character_code: 'joe', color_code: 'default' }], quick_matches_completed: '0', quick_match_crystal_awarded: false,",
		"  energy: { units: '40', reserved_uses: 0, regen_anchor_at: null },",
		"  gear: { selected_character_code: 'joe', owned_character_codes: ['joe'], owned_items: [] },",
		"}",
		"const catalog: components['schemas']['Catalog'] = {",
		"  content_version: 'content-03', rules_version: 'rules-01', locations: [{ code: 'fields', name: 'Поля', required_level: 1 }], maps: [{ code: 'fields-1', location_code: 'fields', width: 17, height: 11, rows: [], spawns: [], hidden_bonus_quotas: { capacity: 8, power: 8, speed: 8, heal: 4, gold: 5 } }], characters: [], items: [], colors: [], offers: [], economy: { survival_gold_interval_seconds: 20, quick_reward_matches: 100, quick_reward_crystals: 1 },",
		"  starter_profile: { experience: '0', level: 1, gold: '0', crystals: '0', energy: '40', owned_character_codes: ['joe'], selected_character: 'joe', additional_uses: 0 },",
		"  levels: [], match_rewards: { winner: '20', second: '10', third: '5', fourth: '0', technical_defeat: '0', simultaneous_final_defeat: '0' },",
		"}",
		"const expired: components['schemas']['SessionExpiredError'] = { error: { code: 'SESSION_EXPIRED', message: 'expired', retryable: false }, request_id: 'bba3a6ce-0a78-4e55-93bb-0d9d15f5e342' }",
		"void [profile, catalog, expired]",
	}, "\n")
	if err := os.WriteFile(tsConsumer, []byte(tsSource), 0o600); err != nil {
		t.Fatal(err)
	}
	run(t, root, filepath.Join(root, "web", "node_modules", ".bin", "tsc"), "--noEmit", "--strict", "--skipLibCheck", "--module", "esnext", "--moduleResolution", "bundler", tsConsumer)

	invalid := filepath.Join(temp, "invalid.ts")
	invalidSource := strings.Join([]string{
		"import type { components } from './types.js'",
		"const badPlace: components['schemas']['CanceledParticipant']['place'] = 'not-null'",
		"const badApplied: components['schemas']['AppliedOperation'] = { id: '22ab6c12-ee04-428e-ac27-ee7dcfb8fb7f', kind: 'purchase', status: 'applied', profile_version: '1', refusal_code: 'PRICE_CHANGED' }",
		"const badCanceled: components['schemas']['CanceledMatchResult'] = { match_id: '248d092d-95b5-451b-a3fb-167f907e7379', status: 'canceled', participants: [], winner_profile_id: 'no' }",
		"void [badPlace, badApplied, badCanceled]",
	}, "\n")
	if err := os.WriteFile(invalid, []byte(invalidSource), 0o600); err != nil {
		t.Fatal(err)
	}
	runExpectError(t, root, filepath.Join(root, "web", "node_modules", ".bin", "tsc"), "--noEmit", "--strict", "--skipLibCheck", "--module", "esnext", "--moduleResolution", "bundler", invalid)
}

func runExpectError(t *testing.T, dir, program string, args ...string) {
	t.Helper()
	command := exec.Command(program, args...)
	command.Dir = dir
	command.Env = append(os.Environ(), "GOTOOLCHAIN=local")
	if output, err := command.CombinedOutput(); err == nil {
		t.Fatalf("%s unexpectedly passed\n%s", program, output)
	}
}
