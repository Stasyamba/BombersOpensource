package config

import "testing"

func BenchmarkOnly(b *testing.B) {
	for b.Loop() {
	}
}
