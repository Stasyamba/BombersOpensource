package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

type configFixture struct {
	Valid   []validConfigCase   `json:"valid"`
	Invalid []invalidConfigCase `json:"invalid"`
}

type validConfigCase struct {
	Name            string            `json:"name"`
	Environment     map[string]string `json:"environment"`
	ShutdownTimeout string            `json:"shutdown_timeout"`
}

type invalidConfigCase struct {
	Name           string            `json:"name"`
	Environment    map[string]string `json:"environment"`
	ErrorKey       string            `json:"error_key"`
	SecretSentinel string            `json:"secret_sentinel"`
}

func TestLoad(t *testing.T) {
	fixture := loadConfigFixture(t)

	for _, tc := range fixture.Valid {
		t.Run(tc.Name, func(t *testing.T) {
			wantTimeout, err := time.ParseDuration(tc.ShutdownTimeout)
			if err != nil {
				t.Fatalf("parse fixture shutdown timeout: %v", err)
			}

			got, err := Load(getenvFrom(tc.Environment))
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if got.ListenAddr != tc.Environment[listenAddrEnv] {
				t.Errorf("ListenAddr = %q, want %q", got.ListenAddr, tc.Environment[listenAddrEnv])
			}
			if got.ShutdownTimeout != wantTimeout {
				t.Errorf("ShutdownTimeout = %s, want %s", got.ShutdownTimeout, wantTimeout)
			}
		})
	}

	for _, tc := range fixture.Invalid {
		t.Run(tc.Name, func(t *testing.T) {
			_, err := Load(getenvFrom(tc.Environment))
			if err == nil {
				t.Fatal("Load() error = nil, want configuration error")
			}
			if !strings.Contains(err.Error(), tc.ErrorKey) {
				t.Errorf("Load() error = %q, want key %q", err, tc.ErrorKey)
			}
			if tc.SecretSentinel != "" && strings.Contains(err.Error(), tc.SecretSentinel) {
				t.Errorf("Load() error leaked secret sentinel %q", tc.SecretSentinel)
			}
		})
	}
}

func loadConfigFixture(t *testing.T) configFixture {
	t.Helper()
	_, sourceFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("locate config test source")
	}

	path := filepath.Join(filepath.Dir(sourceFile), "../../../tests/fixtures/F01/config-contract.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fixture %s: %v", path, err)
	}

	var fixture configFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatalf("decode fixture %s: %v", path, err)
	}
	if len(fixture.Valid) == 0 || len(fixture.Invalid) == 0 {
		t.Fatalf("fixture %s must contain valid and invalid cases", path)
	}
	return fixture
}

func getenvFrom(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}
