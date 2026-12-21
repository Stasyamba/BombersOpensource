package registry

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func TestRoomInvitationAdmissionAndVisibility(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	profiles := fixtureProfiles()
	bot := profiles["token-dave"]
	bot.IsBot = true
	profiles["token-dave"] = bot
	locations := inviteTestLocation{allowedProfileID: profiles["token-alice"].ID}
	registry, tokens := newRegistryWithSessions(t, &exactPasswords{}, locations, fakeSessions{profiles: profiles})
	room := mustCreate(t, registry, tokens["alice"], CreateRequest{
		Title: "Пароль и ссылка", LocationCode: "fields", Private: true, Password: "one password", Capacity: 2,
	})
	owner := profiles["token-alice"].ID
	invite := registry.InvitationForMember(owner)
	if bytes, err := base64.RawURLEncoding.DecodeString(invite); err != nil || len(bytes) != 32 {
		t.Fatal("invalid room capability")
	}
	list, err := json.Marshal(mustList(t, registry, tokens["bob"]))
	if err != nil || strings.Contains(string(list), invite) || registry.InvitationForMember(profiles["token-bob"].ID) != "" {
		t.Fatal("public listing disclosed room capability")
	}
	preview, err := registry.PreviewInvitation(invite)
	if err != nil || preview.Title != room.Title || len(preview.Members) != 0 || preview.ID != "" {
		t.Fatalf("invitation preview = %+v, %v", preview, err)
	}
	if _, err := registry.Join(ctx, tokens["bob"], room.ID, ""); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("normal entry without password = %v", err)
	}
	if _, err := registry.JoinInvitation(ctx, tokens["dave"], invite); !errors.Is(err, ErrRoomKind) {
		t.Fatalf("bot invitation = %v", err)
	}
	other := mustCreate(t, registry, tokens["erin"], CreateRequest{Title: "Другая", LocationCode: "fields", Capacity: 2})
	if registry.InvitationForMember(profiles["token-erin"].ID) == invite {
		t.Fatal("different room reused a capability")
	}
	if _, err := registry.JoinInvitation(ctx, tokens["erin"], invite); !errors.Is(err, ErrSessionActive) {
		t.Fatalf("switch rooms via invite = %v; current should stay %s", err, other.ID)
	}

	outcomes := make(chan error, 2)
	for _, name := range []string{"bob", "carol"} {
		go func() {
			joined, err := registry.JoinInvitation(ctx, tokens[name], invite)
			if err == nil {
				again, retryErr := registry.JoinInvitation(ctx, tokens[name], invite)
				if retryErr != nil || again.ID != room.ID || again.Revision != joined.Revision {
					t.Errorf("idempotent join = %+v, %v", again, retryErr)
				}
			}
			outcomes <- err
		}()
	}
	first, second := <-outcomes, <-outcomes
	if first != nil {
		first, second = second, first
	}
	if first != nil || !errors.Is(second, ErrRoomFull) {
		t.Fatalf("last slot outcomes = %v and %v", first, second)
	}
	if err := registry.MarkStarted(room.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.JoinInvitation(ctx, tokens["frank"], invite); !errors.Is(err, ErrMatchStarted) {
		t.Fatalf("started invite = %v", err)
	}

	locked, err := registry.Create(ctx, tokens["alice"], CreateRequest{LocationCode: "castle", Capacity: 2})
	if !errors.Is(err, ErrSessionActive) {
		t.Fatalf("create while in a match = %+v, %v", locked, err)
	}
	for _, name := range []string{"alice", "bob", "carol"} {
		registry.LeaveProfile(profiles["token-"+name].ID)
	}
	if _, err := registry.PreviewInvitation(invite); !errors.Is(err, ErrRoomNotFound) {
		t.Fatalf("removed room invite = %v", err)
	}
	locked = mustCreate(t, registry, tokens["alice"], CreateRequest{LocationCode: "castle", Capacity: 2})
	if _, err := registry.JoinInvitation(ctx, tokens["frank"], registry.InvitationForMember(owner)); !errors.Is(err, ErrLocationLocked) {
		t.Fatalf("locked location %s admitted guest: %v", locked.ID, err)
	}
}

type inviteTestLocation struct{ allowedProfileID string }

func (locations inviteTestLocation) Available(snapshot profile.Snapshot, code string) bool {
	return code == "fields" || locations.allowedProfileID == snapshot.ID
}
