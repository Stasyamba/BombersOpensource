//go:build never

package config

import "testing"

func BenchmarkExcluded(b *testing.B) {
	for b.Loop() {
	}
}
