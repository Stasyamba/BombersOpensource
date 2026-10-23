package config

import "testing"

func BenchmarkLoad(b *testing.B) {
	getenv := getenvFrom(map[string]string{
		listenAddrEnv:      "127.0.0.1:8080",
		shutdownTimeoutEnv: "5s",
	})

	for b.Loop() {
		if _, err := Load(getenv); err != nil {
			b.Fatalf("Load() error = %v", err)
		}
	}
}
