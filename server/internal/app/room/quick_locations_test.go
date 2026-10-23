package room

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	domainprofile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func TestQuickLocationsRespectLevelAndExplicitChoice(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../../.."))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := &Coordinator{release: release}
	for _, tc := range []struct {
		name      string
		level     int16
		requested string
		want      []string
		wantErr   error
	}{
		{"level three global", 3, "", []string{"fields"}, nil},
		{"level three castle", 3, "castle", nil, app.ErrLocationLocked},
		{"level four global", 4, "", []string{"fields", "castle"}, nil},
		{"level four castle", 4, "castle", []string{"castle"}, nil},
		{"unknown", 4, "missing", nil, app.ErrLocationLocked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := coordinator.quickLocations(domainprofile.Snapshot{Level: tc.level}, tc.requested)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("locations/error=%+v/%v", got, err)
				}
				return
			}
			if err != nil || len(got) != len(tc.want) {
				t.Fatalf("locations/error=%+v/%v", got, err)
			}
			for index, code := range tc.want {
				if got[index].Code != code {
					t.Fatalf("location[%d]=%s want %s", index, got[index].Code, code)
				}
			}
		})
	}
}

func TestQuickArenaChoiceIsDeterministicAndReachesAllFourMaps(t *testing.T) {
	seen := map[int]bool{}
	for index := 0; index < 128; index++ {
		id := fmt.Sprintf("search-%d", index)
		choice := quickArenaIndex(id, 4)
		if choice < 0 || choice >= 4 || choice != quickArenaIndex(id, 4) {
			t.Fatalf("unstable choice %s=%d", id, choice)
		}
		seen[choice] = true
	}
	if len(seen) != 4 {
		t.Fatalf("choices reached %d of 4 maps", len(seen))
	}
}
