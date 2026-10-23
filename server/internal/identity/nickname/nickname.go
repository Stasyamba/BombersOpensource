// Package nickname defines the pure nickname-normalization boundary.
package nickname

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

const AlgorithmVersion = "nickname-v1-unicode15"

var (
	ErrInvalidUTF8     = errors.New("nickname: invalid UTF-8")
	ErrInvalidLength   = errors.New("nickname: invalid length")
	ErrInvalidAlphabet = errors.New("nickname: invalid alphabet")
)

// Normalized is the display spelling and canonical lookup key of a valid
// nickname. It is the zero value whenever Normalize returns an error.
type Normalized struct {
	Display string
	Key     string
}

// Normalize validates and canonicalizes input without performing I/O.
func Normalize(input string) (Normalized, error) {
	if !utf8.ValidString(input) {
		return Normalized{}, ErrInvalidUTF8
	}

	display := norm.NFC.String(strings.Trim(input, " "))
	if count := utf8.RuneCountInString(display); count < 2 || count > 24 {
		return Normalized{}, ErrInvalidLength
	}

	var key strings.Builder
	key.Grow(len(display))
	for _, r := range display {
		if !isAllowed(r) {
			return Normalized{}, ErrInvalidAlphabet
		}
		key.WriteRune(simpleFoldMinimum(r))
	}

	return Normalized{Display: display, Key: key.String()}, nil
}

func isAllowed(r rune) bool {
	if r >= '0' && r <= '9' {
		return true
	}
	if r == ' ' || r == '-' || r == '_' {
		return true
	}

	return unicode.IsLetter(r) && (unicode.Is(unicode.Latin, r) || unicode.Is(unicode.Cyrillic, r))
}

func simpleFoldMinimum(r rune) rune {
	minimum := r
	for folded := unicode.SimpleFold(r); folded != r; folded = unicode.SimpleFold(folded) {
		if folded < minimum {
			minimum = folded
		}
	}

	return minimum
}
