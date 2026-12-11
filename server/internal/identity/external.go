// Package identity defines the durable key of an externally verified account.
package identity

import (
	"strings"
	"unicode/utf8"
)

// External combines a server-configured authority identifier with an opaque,
// case-sensitive subject returned only by that authority's verifier.
type External struct {
	Provider string
	Subject  string
}

func (key External) Valid() bool {
	return ValidProvider(key.Provider) && ValidOpaque(key.Subject, 512)
}

func ValidProvider(provider string) bool {
	if len(provider) == 0 || len(provider) > 64 {
		return false
	}
	for i, c := range provider {
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			continue
		}
		if i == 0 || !strings.ContainsRune(".-_", c) {
			return false
		}
	}
	return true
}

func ValidOpaque(value string, maxBytes int) bool {
	return len(value) > 0 && len(value) <= maxBytes && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}
