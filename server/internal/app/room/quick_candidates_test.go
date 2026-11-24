package room

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/matchmaking"
	registry "github.com/Stasyamba/BombersOpensource/server/internal/app/room/registry"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	profile "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	storeprofile "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
)

type candidateReader struct {
	values []profile.QuickCandidate
	fresh  map[string]profile.Snapshot
	reads  []string
}

func (r *candidateReader) Read(_ context.Context, id string) (profile.Snapshot, error) {
	r.reads = append(r.reads, id)
	return r.fresh[id], nil
}
func (*candidateReader) Version(context.Context, string) (int64, error) { return 1, nil }
func (*candidateReader) ResolveNickname(context.Context, string) (storeprofile.NicknameResolution, error) {
	return storeprofile.NicknameResolution{}, nil
}
func (r *candidateReader) QuickCandidates(context.Context, []string) ([]profile.QuickCandidate, error) {
	return append([]profile.QuickCandidate(nil), r.values...), nil
}

func TestQuickCandidateSelectionPreservesOrderLevelEnergyAndFallback(t *testing.T) {
	release, err := catalog.LoadFirstRelease(os.DirFS("../../../.."))
	if err != nil {
		t.Fatal(err)
	}
	bot := func(id string, level int16, units int64) profile.QuickCandidate {
		return profile.QuickCandidate{Profile: profile.Snapshot{ID: id, IsBot: true, Level: level, SelectedCharacterCode: "joe", Energy: profile.Energy{Units: units}}}
	}
	baseline := bot("first", 1, 40)
	newcomer := matchmaking.Estimate(baseline.Profile, matchmaking.Record{}, release.Manifest())
	s1like := matchmaking.Strength{Level: 3, Gear: 20, Skill: 3.0 / 7, Uncertainty: .092}
	for _, tc := range []struct {
		name       string
		target     matchmaking.Strength
		candidates []profile.QuickCandidate
		required   int
		want       int
	}{
		{"first close match retains existing early stop", newcomer, []profile.QuickCandidate{baseline, bot("second", 1, 40)}, 1, 0},
		{"castle excludes level one", s1like, []profile.QuickCandidate{baseline, bot("castle", 4, 40)}, 4, 1},
		{"low energy is ineligible", newcomer, []profile.QuickCandidate{bot("empty", 1, 2), baseline}, 1, 1},
		{"level three uses closest available fallback", s1like, []profile.QuickCandidate{baseline, bot("nearer", 4, 40)}, 1, 1},
		{"empty set stays unavailable", newcomer, nil, 1, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := quickCandidateIndex(tc.target, tc.candidates, tc.required, release.Manifest())
			if got != tc.want {
				t.Fatalf("candidate index=%d want=%d", got, tc.want)
			}
		})
	}
	first, second := baseline, bot("second", 1, 40)
	stale := first.Profile
	stale.Energy.Units = 0
	reader := &candidateReader{values: []profile.QuickCandidate{first, second}, fresh: map[string]profile.Snapshot{"first": stale, "second": second.Profile}}
	owner := &Coordinator{release: release, profileReader: reader, rooms: &registry.Registry{}, botProfiles: []profile.Snapshot{first.Profile, second.Profile}}
	id, _, err := owner.availableBotLocked(context.Background(), newcomer, "fields")
	if err != nil || id != "second" || len(reader.reads) != 2 {
		t.Fatalf("stale eligibility recheck: id=%q reads=%v err=%v", id, reader.reads, err)
	}
}

func TestQuickFailureReasonNeverPersistsRawStorageErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"deadline survives wrapper", fmt.Errorf("%w: %w", app.ErrRoomUnavailable, context.DeadlineExceeded), "Подбор не успел завершиться. Повтори поиск."},
		{"energy", app.ErrInsufficientEnergy, "Недостаточно энергии для начала матча."},
		{"unknown storage", errors.New("private SQL/token must never be persisted"), "Комната временно недоступна. Повтори поиск."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := quickFailureReason(tc.err); got != tc.want {
				t.Fatalf("safe reason=%q", got)
			}
		})
	}
}
