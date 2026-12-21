package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
)

func TestLegacyNicknameDisabledRequiresLoginProvider(t *testing.T) {
	t.Setenv("BOMBERS_LEGACY_NICKNAME_LOGIN", "false")
	_, err := newGeneration(t.Context(), "", "", TelemetryOptions{})
	if err == nil || !strings.Contains(err.Error(), "at least one login provider is required") {
		t.Fatalf("empty distribution login registry accepted: %v", err)
	}
}

func TestLoginPolicyProbe(t *testing.T) {
	provider := app.DistributionProviders{Logins: map[string]app.LoginVerifier{"provider": probeLogin{}}}
	invalid := app.DistributionProviders{Logins: map[string]app.LoginVerifier{"provider": nil}}
	for _, tc := range []struct {
		name, setting, wantError string
		providers                app.DistributionProviders
	}{
		{name: "default"},
		{name: "stock rejects disabled", setting: "false", wantError: "at least one login provider"},
		{name: "rejects malformed configuration", setting: "incorrect", wantError: "must be a boolean"},
		{name: "accepts the configured registry", setting: "false", providers: provider},
		{name: "rejects a missing adapter", setting: "false", providers: invalid, wantError: "invalid login provider"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("BOMBERS_LEGACY_NICKNAME_LOGIN", tc.setting)
			var stdout bytes.Buffer
			err := run([]string{"--check-login-policy"}, &stdout, tc.providers)
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || stdout.Len() != 0 {
					t.Fatalf("probe printed %q and returned %v, want error %q and empty output", stdout.String(), err, tc.wantError)
				}
				return
			}
			if err != nil || stdout.String() != "bombasters-login-policy-ok-v1\n" {
				t.Fatalf("probe printed %q and returned %v", stdout.String(), err)
			}
		})
	}
}

type probeLogin struct{}

func (probeLogin) VerifyLogin(context.Context, string) (app.VerifiedIdentity, error) {
	panic("login policy probe must not authenticate")
}
