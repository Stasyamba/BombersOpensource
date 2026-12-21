package transport

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
)

func TestCatalogHandlerPublishesActiveImmutableRulesOnBothPathFamilies(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	noop := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }
	profiles := NewProfileHandlers(app.NewProfileService(app.ProfileDependencies{Release: release}))
	routes := HTTPRoutes{
		Health: noop, Login: noop, State: noop, Ready: noop, Arena: noop,
		ListRooms: noop, CreateRoom: noop, QuickRoom: noop, JoinRoom: noop, LeaveRoom: noop,
		Catalog: profiles.Catalog, Purchase: noop, Character: noop,
		Notifications: noop, Acknowledge: noop, WebSocket: noop,
	}
	handler := NewHTTP(routes)
	for _, tc := range []struct{ name, path string }{
		{"root", "/api/catalog"},
		{"context", "/c/context-route-0001/api/catalog"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, tc.path, nil))
			if response.Code != http.StatusOK {
				t.Fatalf("catalog status=%d body=%s", response.Code, response.Body.String())
			}
			var got struct {
				ContentVersion string                `json:"content_version"`
				Economy        catalog.EconomyRules  `json:"economy"`
				MatchRewards   catalog.MatchRewards  `json:"match_rewards"`
				Items          []catalogItemResponse `json:"items"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if got.ContentVersion != "content-05" || got.Economy != release.Manifest().Economy || got.MatchRewards != release.Manifest().Rewards ||
				!got.Economy.SurvivalGoldCarryEnabled || got.MatchRewards.Fourth != 2 || got.MatchRewards.SimultaneousFinalDefeat != 2 {
				t.Fatalf("wire catalog rules=%+v", got)
			}
			for _, item := range got.Items {
				want := 1
				if item.Code == "mine" {
					want = 3
					if item.MaxUsesPerMatch != 5 || item.PriceGold != 40 || item.SecondUsePriceGold != 600 {
						t.Fatalf("mine tiers or prices changed: %+v", item)
					}
				}
				if item.UsesPerTier != want {
					t.Fatalf("catalog stock multiplier for %s = %d", item.Code, item.UsesPerTier)
				}
			}
		})
	}
}

func TestBotNicknameLoginIsAnAuthorizationRefusal(t *testing.T) {
	w := httptest.NewRecorder()
	(ProfileHandlers{}).loginError(w, session.ErrBotAccount)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status=%d want 403", w.Code)
	}
	if strings.Contains(strings.ToLower(w.Body.String()), "bot") || strings.Contains(strings.ToLower(w.Body.String()), "бот") {
		t.Fatalf("public error disclosed account kind: %s", w.Body.String())
	}
}
