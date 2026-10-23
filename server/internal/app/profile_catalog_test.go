package app

import (
	"os"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
)

func TestAcceptedCatalogAndOperationIDs(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../.."))
	if err != nil {
		t.Fatal(err)
	}
	got := (&ProfileService{release: release}).CatalogProfile()
	if len(got.Characters) != 3 || len(got.Items) != 6 || len(got.Offers) != 4 || len(got.Colors) != 4 || len(got.Locations) != 2 || len(got.Maps) != 4 || len(got.Levels) != 10 {
		t.Fatalf("catalog=%+v", got)
	}
	manifest := release.Manifest()
	if got.ContentVersion != "content-05" || got.Economy != manifest.Economy || got.MatchRewards != manifest.Rewards ||
		!got.Economy.SurvivalGoldCarryEnabled || got.MatchRewards.Fourth != 2 || got.MatchRewards.SimultaneousFinalDefeat != 2 {
		t.Fatalf("catalog rules/version=%+v", got)
	}
}
