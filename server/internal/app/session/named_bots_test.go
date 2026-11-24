package session_test

import (
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/ownership"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botpool"
	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	domain "github.com/Stasyamba/BombersOpensource/server/internal/profile"
	profileStore "github.com/Stasyamba/BombersOpensource/server/internal/storage/profile"
	sessionStore "github.com/Stasyamba/BombersOpensource/server/internal/storage/session"
	"github.com/google/uuid"
)

type namedIDs struct{}

func (namedIDs) NewID() (string, error) { return uuid.NewString(), nil }

type namedMemory struct {
	fixedDurable
	profiles  map[int]domain.Snapshot
	creations int
	unknownAt int
}

func (m *namedMemory) Read(_ context.Context, id string) (domain.Snapshot, error) {
	for _, p := range m.profiles {
		if p.ID == id {
			return p, nil
		}
	}
	return domain.Snapshot{}, errors.New("absent")
}
func (m *namedMemory) ResolveNickname(_ context.Context, key string) (profileStore.NicknameResolution, error) {
	for _, p := range m.profiles {
		if p.Nickname.Key == key {
			return profileStore.NicknameResolution{Found: true, Profile: p}, nil
		}
	}
	return profileStore.NicknameResolution{}, nil
}
func (m *namedMemory) ResolveBotSlot(_ context.Context, slot int) (domain.Snapshot, bool, error) {
	p, ok := m.profiles[slot]
	return p, ok, nil
}
func (m *namedMemory) FirstLogin(_ context.Context, in sessionStore.FirstLoginInput) (sessionStore.LoginReceipt, error) {
	if found, _ := m.ResolveNickname(context.Background(), in.Nickname.Key); found.Found {
		return sessionStore.LoginReceipt{}, sessionStore.ErrActive
	}
	slot := int32(in.BotSlot)
	p := domain.Snapshot{
		ID: in.ProfileID, Nickname: in.Nickname, IsBot: in.IsBot, BotSlot: &slot,
		Level: int16(in.Starter.Level), Experience: int64(in.Starter.Experience),
		SelectedCharacterCode: in.Starter.SelectedCharacter,
		CharacterColors:       []domain.CharacterColor{{CharacterCode: in.Starter.SelectedCharacter, ColorCode: in.BotStarterColor}},
	}
	m.profiles[in.BotSlot] = p
	m.creations++
	if m.unknownAt == in.BotSlot {
		m.unknownAt = 0
		return sessionStore.LoginReceipt{}, errors.New("test: durable commit succeeded but receipt was lost")
	}
	return sessionStore.LoginReceipt{Profile: p}, nil
}
func newNamedManager(t *testing.T, m *namedMemory) *session.Manager {
	t.Helper()
	now := time.Now()
	manager, err := session.New(session.Config{Durable: m, ProfileReader: m, Ownership: fixedOwnership{state: ownership.ReadyState{InstanceID: testUUID, Generation: 7, LastProof: now, Ready: true}}, AdmissionReady: true, Clock: fixedClock{at: now}, IDs: namedIDs{}, Tokens: rand.Reader, Starter: catalog.StarterProfile{Level: 1}})
	if err != nil {
		t.Fatal(err)
	}
	return manager
}
func TestNamedReserveResumesPartialUnknownCommitWithoutStarterReplay(t *testing.T) {
	m := &namedMemory{profiles: map[int]domain.Snapshot{}, unknownAt: 129}
	manager := newNamedManager(t, m)
	levels := []catalog.Level{{Number: 4, RequiredXP: 120}}
	if _, err := manager.ProvisionNamedBots(t.Context(), levels); err == nil {
		t.Fatal("missing simulated unknown commit")
	}
	if m.creations != 129 {
		t.Fatal(m.creations)
	}
	original := m.profiles[1]
	original.Level = 3
	original.Wallets.Gold = 17
	original.SelectedCharacterCode = "zombie"
	original.CharacterColors = []domain.CharacterColor{{CharacterCode: "zombie", ColorCode: "violet"}}
	m.profiles[1] = original
	profiles, err := manager.ProvisionNamedBots(t.Context(), levels)
	if err != nil {
		t.Fatal(err)
	}
	if len(profiles) != 306 || m.creations != 306 || profiles[0].ID != original.ID || profiles[0].Level != 3 || profiles[0].Wallets.Gold != 17 {
		t.Fatal("existing starter reset")
	}
	if profiles[0].SelectedCharacterCode != "zombie" || profiles[0].ColorFor("zombie") != "violet" {
		t.Fatal("existing appearance reset")
	}
	if profiles[1].SelectedCharacterCode != "r2-d3" || profiles[1].ColorFor("r2-d3") != "scarlet" {
		t.Fatal("named bot received wrong starter appearance")
	}
	for _, p := range profiles[300:] {
		if p.Level != 4 || p.Experience != 120 {
			t.Fatalf("castle starter %+v", p)
		}
	}
	if _, err = manager.ProvisionNamedBots(t.Context(), levels); err != nil || m.creations != 306 {
		t.Fatal("restart duplicated profile", err)
	}
	bad := m.profiles[10]
	bad.Nickname, _ = nickname.Normalize("different")
	m.profiles[10] = bad
	if _, err = manager.ProvisionNamedBots(t.Context(), levels); err == nil {
		t.Fatal("slot mismatch accepted")
	}
}
func TestNamedReserveCannotAdoptHumanNickname(t *testing.T) {
	entries, _ := botpool.Load()
	name, _ := nickname.Normalize(entries[0].Name)
	human := domain.Snapshot{ID: testUUID, Nickname: name}
	m := &namedMemory{profiles: map[int]domain.Snapshot{0: human}}
	manager := newNamedManager(t, m)
	if _, err := manager.ProvisionNamedBots(t.Context(), []catalog.Level{{Number: 4, RequiredXP: 120}}); err == nil {
		t.Fatal("human collision accepted")
	}
	if m.creations != 0 || m.profiles[0].IsBot {
		t.Fatal("human captured")
	}
}
