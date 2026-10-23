package nickname_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	"golang.org/x/text/unicode/norm"
)

const (
	pinnedUnicodeVersion = "15.0.0"
	pinnedNFCVersion     = "15.0.0"
)

type documentedExamples struct {
	Format           string           `json:"format"`
	AlgorithmVersion string           `json:"algorithm_version"`
	UnicodeVersion   string           `json:"unicode_version"`
	NFCVersion       string           `json:"nfc_version"`
	ValidCases       []documentedCase `json:"valid_cases"`
}

type documentedCase struct {
	ID      string `json:"id"`
	Input   string `json:"input"`
	Display string `json:"display"`
	Key     string `json:"key"`
}

func TestDocumentedExamplesFixtureConsistency(t *testing.T) {
	fixture := loadDocumentedExamples(t)
	expectedDisplays := map[string]string{
		"trimmed-cyrillic-display":      "Бомбер",
		"cyrillic-lowercase-same-key":   "бомбер",
		"yo-capital":                    "Ёж",
		"yo-lowercase-same-key":         "ёж",
		"ye-is-distinct-from-yo":        "Еж",
		"short-i-capital":               "Йо",
		"short-i-decomposed":            "Йо",
		"e-acute-precomposed":           "Émile",
		"e-acute-decomposed":            "Émile",
		"latin-l-stroke":                "Łukasz",
		"cyrillic-yi":                   "Їжак",
		"sharp-s-does-not-expand":       "Straße",
		"ascii-ss-is-not-sharp-s":       "STRASSE",
		"ascii-minimum-boundary":        "AB",
		"ascii-maximum-boundary":        "abcdefghijklmnopqrstuvwx",
		"decomposed-maximum-after-nfc":  "Ébcdefghijklmnopqrstuvwx",
		"latin-a-with-digit":            "a1",
		"cyrillic-a-with-digit":         "а1",
		"ascii-i-with-digit":            "I1",
		"ascii-i-lowercase-with-digit":  "i1",
		"turkish-i-with-dot-and-digit":  "İ1",
		"dotless-i-with-digit":          "ı1",
		"one-internal-ascii-space":      "A B",
		"two-internal-ascii-spaces":     "A  B",
		"hyphen-and-underscore":         "A-_",
		"kelvin-sign-simple-fold-cycle": "Ka",
		"long-s-simple-fold-cycle":      "ſa",
		"latin-titlecase-dz":            "ǅa",
		"latin-modifier-h":              "ʰa",
		"supplementary-latin-modifier":  "𐞀a",
		"latin-other-feminine-ordinal":  "ªa",
		"fullwidth-latin-is-not-nfkc":   "Ａa",
		"later-cyrillic-small-letter":   "ᲀa",
		"cyrillic-modifier-letter":      "ᵸa",
		"cyrillic-other-letter":         "ꙮa",
	}
	if len(fixture.ValidCases) != len(expectedDisplays) {
		t.Fatalf("valid fixture rows = %d, want %d explicit display controls", len(fixture.ValidCases), len(expectedDisplays))
	}
	for _, tc := range fixture.ValidCases {
		wantDisplay, ok := expectedDisplays[tc.ID]
		if !ok {
			t.Errorf("fixture ID %q has no literal display control", tc.ID)
			continue
		}
		if tc.Display != wantDisplay {
			t.Errorf("fixture %s display = %q, want literal %q", tc.ID, tc.Display, wantDisplay)
		}
		if !utf8.ValidString(tc.Input) {
			t.Errorf("fixture %s input is not valid UTF-8", tc.ID)
		}
		if got := norm.NFC.String(strings.Trim(tc.Input, " ")); got != wantDisplay {
			t.Errorf("fixture %s post-NFC display = %q, want literal %q", tc.ID, got, wantDisplay)
		}
		if count := utf8.RuneCountInString(wantDisplay); count < 2 || count > 24 {
			t.Errorf("fixture %s post-NFC code points = %d, want 2..24", tc.ID, count)
		}
	}
}

func TestNormalize_D04K01DocumentedValidExamples(t *testing.T) {
	fixture := loadDocumentedExamples(t)
	for _, tc := range fixture.ValidCases {
		t.Run(tc.ID, func(t *testing.T) {
			got, err := nickname.Normalize(tc.Input)
			if err != nil {
				t.Fatalf("Normalize(%q) error = %v, want nil", tc.Input, err)
			}
			want := nickname.Normalized{Display: tc.Display, Key: tc.Key}
			if got != want {
				t.Errorf("Normalize(%q) = %#v, want %#v", tc.Input, got, want)
			}
		})
	}
}

func TestNormalize_D04K01ExactLengthBoundaries(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  error
	}{
		{name: "one-code-point", input: "A", want: nickname.ErrInvalidLength},
		{name: "twenty-five-code-points", input: "abcdefghijklmnopqrstuvwxy", want: nickname.ErrInvalidLength},
		{name: "spaces-trim-to-empty", input: "    ", want: nickname.ErrInvalidLength},
		{name: "trimmed-one-code-point", input: " A ", want: nickname.ErrInvalidLength},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requireRejected(t, tc.input, tc.want)
		})
	}
}

func TestNormalize_D04K01RejectsInvalidUTF8(t *testing.T) {
	tests := []struct {
		name  string
		bytes []byte
	}{
		{name: "overlong-slash", bytes: []byte{0xc0, 0xaf}},
		{name: "surrogate", bytes: []byte{0xed, 0xa0, 0x80}},
		{name: "truncated-two-byte-sequence", bytes: []byte{0xc3}},
		{name: "truncated-four-byte-sequence", bytes: []byte{0xf0, 0x9f, 0x92}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requireRejected(t, string(tc.bytes), nickname.ErrInvalidUTF8)
		})
	}
}

func TestNormalize_D04K01RejectsForbiddenPostNormalizationCharacters(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{name: "non-breaking-space", input: "A\u00a0B"},
		{name: "non-breaking-space-at-edges-is-not-trimmed", input: "\u00a0AB\u00a0"},
		{name: "arabic-indic-digit-is-not-ascii", input: "A١"},
		{name: "fullwidth-digit-is-not-ascii", input: "A１"},
		{name: "tab", input: "A\tB"},
		{name: "line-feed", input: "A\nB"},
		{name: "zero-width-space", input: "A\u200bB"},
		{name: "emoji", input: "A😀"},
		{name: "control", input: "A\u0000B"},
		{name: "isolated-combining-mark", input: "\u0301A"},
		{name: "en-space-is-not-ascii-space", input: "A\u2002B"},
		{name: "unicode-hyphen-is-not-ascii-hyphen", input: "A‐B"},
		{name: "minus-sign-is-not-ascii-hyphen", input: "A−B"},
		{name: "fullwidth-hyphen-is-not-ascii-hyphen", input: "A－B"},
		{name: "fullwidth-low-line-is-not-ascii-underscore", input: "A＿B"},
		{name: "greek-letter-is-not-latin-or-cyrillic", input: "AΩ"},
		{name: "han-letter-is-not-latin-or-cyrillic", input: "A中"},
		{name: "circled-symbol-is-not-a-letter", input: "Aⓐ"},
		{name: "mathematical-letter-is-not-latin-script", input: "A𝔄"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			requireRejected(t, tc.input, nickname.ErrInvalidAlphabet)
		})
	}
}

func TestNormalize_D04K02EquivalentAndDistinctKeys(t *testing.T) {
	tests := []struct {
		name     string
		left     string
		right    string
		leftKey  string
		rightKey string
		sameKey  bool
	}{
		{name: "cyrillic-case", left: "Бомбер", right: "бомбер", leftKey: "БОМБЕР", rightKey: "БОМБЕР", sameKey: true},
		{name: "yo-case", left: "Ёж", right: "ёж", leftKey: "ЁЖ", rightKey: "ЁЖ", sameKey: true},
		{name: "ye-and-yo", left: "Еж", right: "Ёж", leftKey: "ЕЖ", rightKey: "ЁЖ", sameKey: false},
		{name: "short-i-precomposed-and-decomposed", left: "Йо", right: "Йо", leftKey: "ЙО", rightKey: "ЙО", sameKey: true},
		{name: "e-acute-precomposed-and-decomposed", left: "Émile", right: "Émile", leftKey: "ÉMILE", rightKey: "ÉMILE", sameKey: true},
		{name: "latin-and-cyrillic-a", left: "a1", right: "а1", leftKey: "A1", rightKey: "А1", sameKey: false},
		{name: "sharp-s-does-not-expand", left: "Straße", right: "STRASSE", leftKey: "STRAßE", rightKey: "STRASSE", sameKey: false},
		{name: "ascii-i-and-i", left: "I1", right: "i1", leftKey: "I1", rightKey: "I1", sameKey: true},
		{name: "turkish-dotted-i-and-i", left: "İ1", right: "i1", leftKey: "İ1", rightKey: "I1", sameKey: false},
		{name: "turkish-dotless-i-and-i", left: "ı1", right: "i1", leftKey: "ı1", rightKey: "I1", sameKey: false},
		{name: "one-and-two-internal-spaces", left: "A B", right: "A  B", leftKey: "A B", rightKey: "A  B", sameKey: false},
		{name: "kelvin-sign-and-ascii-k", left: "Ka", right: "ka", leftKey: "KA", rightKey: "KA", sameKey: true},
		{name: "long-s-and-ascii-s", left: "ſa", right: "sa", leftKey: "SA", rightKey: "SA", sameKey: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			left, leftErr := nickname.Normalize(tc.left)
			if leftErr != nil {
				t.Fatalf("Normalize(left %q) error = %v, want nil", tc.left, leftErr)
			}
			right, rightErr := nickname.Normalize(tc.right)
			if rightErr != nil {
				t.Fatalf("Normalize(right %q) error = %v, want nil", tc.right, rightErr)
			}
			if left.Key != tc.leftKey {
				t.Errorf("Normalize(left %q).Key = %q, want %q", tc.left, left.Key, tc.leftKey)
			}
			if right.Key != tc.rightKey {
				t.Errorf("Normalize(right %q).Key = %q, want %q", tc.right, right.Key, tc.rightKey)
			}
			if gotSame := left.Key == right.Key; gotSame != tc.sameKey {
				t.Errorf("key equality for %q and %q = %t, want %t", tc.left, tc.right, gotSame, tc.sameKey)
			}
		})
	}
}

func TestNormalize_D04K03InvalidInputHasNoUsableValue(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  error
	}{
		{name: "invalid-utf8", input: string([]byte{0xc0, 0xaf}), want: nickname.ErrInvalidUTF8},
		{name: "invalid-alphabet", input: "A😀", want: nickname.ErrInvalidAlphabet},
		{name: "invalid-length", input: "A", want: nickname.ErrInvalidLength},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := nickname.Normalize(tc.input)
			if got != (nickname.Normalized{}) {
				t.Errorf("Normalize(%q) result = %#v, want zero value on rejection", tc.input, got)
			}
			if !errors.Is(err, tc.want) {
				t.Errorf("Normalize(%q) error = %v, want %v", tc.input, err, tc.want)
			}
		})
	}
}

func TestNicknameContractPinnedVersionsAndFoldCycles(t *testing.T) {
	if got := nickname.AlgorithmVersion; got != "nickname-v1-unicode15" {
		t.Errorf("AlgorithmVersion = %q, want nickname-v1-unicode15", got)
	}
	if got := unicode.Version; got != pinnedUnicodeVersion {
		t.Errorf("unicode.Version = %q, want %q", got, pinnedUnicodeVersion)
	}
	if got := norm.Version; got != pinnedNFCVersion {
		t.Errorf("norm.Version = %q, want %q", got, pinnedNFCVersion)
	}

	for _, tc := range []struct {
		name     string
		r        rune
		script   *unicode.RangeTable
		category *unicode.RangeTable
		wantNFC  string
	}{
		{name: "latin-uppercase", r: 'É', script: unicode.Latin, category: unicode.Lu, wantNFC: "É"},
		{name: "latin-lowercase", r: 'é', script: unicode.Latin, category: unicode.Ll, wantNFC: "é"},
		{name: "latin-titlecase", r: 'ǅ', script: unicode.Latin, category: unicode.Lt, wantNFC: "ǅ"},
		{name: "latin-modifier", r: 'ʰ', script: unicode.Latin, category: unicode.Lm, wantNFC: "ʰ"},
		{name: "supplementary-latin-modifier", r: '𐞀', script: unicode.Latin, category: unicode.Lm, wantNFC: "𐞀"},
		{name: "latin-other", r: 'ª', script: unicode.Latin, category: unicode.Lo, wantNFC: "ª"},
		{name: "fullwidth-latin-uppercase", r: 'Ａ', script: unicode.Latin, category: unicode.Lu, wantNFC: "Ａ"},
		{name: "cyrillic-uppercase", r: 'Ї', script: unicode.Cyrillic, category: unicode.Lu, wantNFC: "Ї"},
		{name: "later-cyrillic-lowercase", r: 'ᲀ', script: unicode.Cyrillic, category: unicode.Ll, wantNFC: "ᲀ"},
		{name: "cyrillic-modifier", r: 'ᵸ', script: unicode.Cyrillic, category: unicode.Lm, wantNFC: "ᵸ"},
		{name: "cyrillic-other", r: 'ꙮ', script: unicode.Cyrillic, category: unicode.Lo, wantNFC: "ꙮ"},
	} {
		if !unicode.IsLetter(tc.r) || !unicode.Is(tc.script, tc.r) || !unicode.Is(tc.category, tc.r) {
			t.Errorf("%s: %U does not have the pinned script/category", tc.name, tc.r)
		}
		if got := norm.NFC.String(string(tc.r)); got != tc.wantNFC {
			t.Errorf("%s: NFC(%U) = %q, want %q", tc.name, tc.r, got, tc.wantNFC)
		}
	}

	transitions := map[rune]rune{
		'K': 'k', 'k': 'K', 'K': 'K',
		'S': 's', 's': 'ſ', 'ſ': 'S',
		'ß': 'ẞ', 'ẞ': 'ß',
		'Ǆ': 'ǅ', 'ǅ': 'ǆ', 'ǆ': 'Ǆ',
		'В': 'в', 'в': 'ᲀ', 'ᲀ': 'В',
		'Ａ': 'ａ', 'ａ': 'Ａ',
		'ʰ': 'ʰ', '𐞀': '𐞀', 'ª': 'ª', 'ᵸ': 'ᵸ', 'ꙮ': 'ꙮ',
	}
	for in, want := range transitions {
		if got := unicode.SimpleFold(in); got != want {
			t.Errorf("unicode.SimpleFold(%U) = %U, want %U", in, got, want)
		}
	}
}

func TestNicknamePublicErrorsAreDistinct(t *testing.T) {
	errorsByName := map[string]error{
		"invalid UTF-8":    nickname.ErrInvalidUTF8,
		"invalid length":   nickname.ErrInvalidLength,
		"invalid alphabet": nickname.ErrInvalidAlphabet,
	}
	for name, err := range errorsByName {
		if err == nil {
			t.Errorf("%s error is nil", name)
		}
	}
	for leftName, left := range errorsByName {
		for rightName, right := range errorsByName {
			if leftName != rightName && left == right {
				t.Errorf("%s and %s must remain distinguishable", leftName, rightName)
			}
		}
	}
}

func loadDocumentedExamples(t *testing.T) documentedExamples {
	t.Helper()
	path := filepath.Join("testdata", "documented_examples.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var fixture documentedExamples
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	if fixture.Format != "d04-nickname-examples-v1" {
		t.Fatalf("fixture format = %q, want d04-nickname-examples-v1", fixture.Format)
	}
	if fixture.AlgorithmVersion != nickname.AlgorithmVersion {
		t.Fatalf("fixture algorithm_version = %q, want %q", fixture.AlgorithmVersion, nickname.AlgorithmVersion)
	}
	if fixture.UnicodeVersion != pinnedUnicodeVersion || fixture.NFCVersion != pinnedNFCVersion {
		t.Fatalf("fixture versions = Unicode %q, NFC %q; want %q", fixture.UnicodeVersion, fixture.NFCVersion, pinnedUnicodeVersion)
	}
	if len(fixture.ValidCases) == 0 {
		t.Fatal("fixture has no documented valid cases")
	}
	return fixture
}

func requireRejected(t *testing.T, input string, want error) {
	t.Helper()
	got, err := nickname.Normalize(input)
	if got != (nickname.Normalized{}) {
		t.Errorf("Normalize(%q) result = %#v, want zero value on rejection", input, got)
	}
	if !errors.Is(err, want) {
		t.Errorf("Normalize(%q) error = %v, want %v", input, err, want)
	}
}
