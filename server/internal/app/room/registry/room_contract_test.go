package registry

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/identity/nickname"
	"github.com/Stasyamba/BombersOpensource/server/internal/profile"
)

func TestCreateJoinLeave_PublicRoomPath(t *testing.T) {
	ctx := context.Background()
	registry, tokens := newRegistry(t, &exactPasswords{}, allowFields{})

	created := mustCreate(t, registry, tokens["alice"], CreateRequest{
		Title: "  Поле  один ", LocationCode: "fields", Capacity: 4,
	})
	if got, want := created.Title, "Поле  один"; got != want {
		t.Fatalf("trimmed title = %q, want %q", got, want)
	}
	if got, want := len(created.Members), 1; got != want {
		t.Fatalf("create member count = %d, want %d", got, want)
	}
	if created.Revision == 0 {
		t.Fatal("create revision = 0, want non-zero membership revision")
	}

	joined, err := registry.Join(ctx, tokens["bob"], created.ID, "")
	if err != nil {
		t.Fatalf("join public room: %v", err)
	}
	if got, want := len(joined.Members), 2; got != want {
		t.Fatalf("joined member count = %d, want %d", got, want)
	}
	if joined.Revision <= created.Revision {
		t.Fatalf("join revision = %d, want greater than create revision %d", joined.Revision, created.Revision)
	}

	if err := registry.Leave(ctx, tokens["bob"], created.ID); err != nil {
		t.Fatalf("leave: %v", err)
	}
	listed := mustList(t, registry, tokens["alice"])
	if got, want := len(listed), 1; got != want {
		t.Fatalf("listed rooms after guest leave = %d, want %d", got, want)
	}
	if got, want := len(listed[0].Members), 1; got != want {
		t.Fatalf("listed member count after guest leave = %d, want %d", got, want)
	}
	if err := registry.Leave(ctx, tokens["alice"], created.ID); err != nil {
		t.Fatalf("creator leave: %v", err)
	}
	if _, err := registry.Join(ctx, tokens["bob"], created.ID, ""); !errors.Is(err, ErrRoomNotFound) {
		t.Fatalf("join deleted empty room error = %v, want ErrRoomNotFound", err)
	}
}

func TestCreate_D28TitleRulesAndCapacity(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		input     CreateRequest
		want      string
		generated bool
		field     string
	}{
		{"nfc and outer ascii trim", CreateRequest{Title: "  Cafe\u0301 ", LocationCode: "fields", Capacity: 2}, "Café", false, ""},
		{"generated empty", CreateRequest{Title: "   ", LocationCode: "fields", Capacity: 2}, "", true, ""},
		{"forty code points", CreateRequest{Title: strings.Repeat("я", 40), LocationCode: "fields", Capacity: 2}, strings.Repeat("я", 40), false, ""},
		{"forty one code points", CreateRequest{Title: strings.Repeat("я", 41), LocationCode: "fields", Capacity: 2}, "", false, "title"},
		{"newline", CreateRequest{Title: "bad\nname", LocationCode: "fields", Capacity: 2}, "", false, "title"},
		{"format control", CreateRequest{Title: "bad\u200bname", LocationCode: "fields", Capacity: 2}, "", false, "title"},
		{"two slots", CreateRequest{Title: "two", LocationCode: "fields", Capacity: 2}, "two", false, ""},
		{"four slots", CreateRequest{Title: "four", LocationCode: "fields", Capacity: 4}, "four", false, ""},
		{"one slot rejected", CreateRequest{Title: "one", LocationCode: "fields", Capacity: 1}, "", false, "capacity"},
		{"five slots rejected", CreateRequest{Title: "five", LocationCode: "fields", Capacity: 5}, "", false, "capacity"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry, tokens := newRegistry(t, &exactPasswords{}, allowFields{})
			got, err := registry.Create(ctx, tokens["alice"], tc.input)
			if tc.field != "" {
				requireInvalidField(t, err, tc.field)
				return
			}
			if err != nil {
				t.Fatalf("create: %v", err)
			}
			if tc.generated {
				if !strings.HasPrefix(got.Title, "Комната ") || got.ShortCode == "" || !strings.Contains(got.Title, got.ShortCode) {
					t.Fatalf("generated title/code = %q/%q, want distinct Комната <short code>", got.Title, got.ShortCode)
				}
				return
			}
			if got.Title != tc.want {
				t.Fatalf("title = %q, want %q", got.Title, tc.want)
			}
		})
	}
}

func TestJoin_D28ClosedPasswordAndNoPublicSecret(t *testing.T) {
	ctx := context.Background()
	passwords := &exactPasswords{}
	registry, tokens := newRegistry(t, passwords, allowFields{})
	private := mustCreate(t, registry, tokens["alice"], CreateRequest{
		Title: "Закрытая", LocationCode: "fields", Private: true, Capacity: 4, Password: "Pass word ",
	})
	if !private.Private {
		t.Fatal("private room projection does not require a password")
	}
	if _, err := registry.Join(ctx, tokens["bob"], private.ID, "Pass word"); !errors.Is(err, ErrWrongPassword) {
		t.Fatalf("wrong password error = %v, want ErrWrongPassword", err)
	}
	if got := mustList(t, registry, tokens["alice"])[0]; len(got.Members) != 1 {
		t.Fatalf("wrong password members = %d, want 1", len(got.Members))
	}
	joined, err := registry.Join(ctx, tokens["bob"], private.ID, "Pass word ")
	if err != nil {
		t.Fatalf("correct password join: %v", err)
	}
	if len(joined.Members) != 2 {
		t.Fatalf("correct password member count = %d, want 2", len(joined.Members))
	}
	// A reconnecting existing member returns to its same room without resending
	// the password and cannot take an additional slot.
	returned, err := registry.Join(ctx, tokens["bob"], private.ID, "")
	if err != nil {
		t.Fatalf("same-session return without password: %v", err)
	}
	if got, want := len(returned.Members), 2; got != want {
		t.Fatalf("same-session return member count = %d, want %d", got, want)
	}

	encoded, err := json.Marshal(mustList(t, registry, tokens["alice"]))
	if err != nil {
		t.Fatalf("marshal public rooms: %v", err)
	}
	for _, secret := range []string{"Pass word ", "salt-for-test", "digest-for-test"} {
		if strings.Contains(string(encoded), secret) {
			t.Fatalf("public room JSON exposes secret %q: %s", secret, encoded)
		}
	}
	for _, tc := range []struct {
		name    string
		request CreateRequest
	}{
		{"public room rejects a password", CreateRequest{Title: "Public", LocationCode: "fields", Private: false, Capacity: 2, Password: "not allowed"}},
		{"private room requires a password", CreateRequest{Title: "Closed", LocationCode: "fields", Private: true, Capacity: 2, Password: ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := registry.Create(ctx, tokens["carol"], tc.request); err == nil {
				t.Fatal("invalid private/password combination accepted")
			} else {
				requireInvalidField(t, err, "password")
			}
		})
	}
}

func TestCreate_D28PasswordBoundaries(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		password string
		field    string
	}{
		{"minimum", "1234", ""},
		{"maximum", strings.Repeat("я", 64), ""},
		{"short", "123", "password"},
		{"long", strings.Repeat("я", 65), "password"},
		{"control", "good\npassword", "password"},
		{"format control", "good\u200bpassword", "password"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			registry, tokens := newRegistry(t, &exactPasswords{}, allowFields{})
			_, err := registry.Create(ctx, tokens["alice"], CreateRequest{Title: "closed", LocationCode: "fields", Private: true, Capacity: 2, Password: tc.password})
			if tc.field != "" {
				requireInvalidField(t, err, tc.field)
				return
			}
			if err != nil {
				t.Fatalf("closed room password %q: %v", tc.name, err)
			}
		})
	}
}

func TestFind_ExcludesPrivateFullStartedAndLockedRooms(t *testing.T) {
	ctx := context.Background()
	registry, tokens := newRegistry(t, &exactPasswords{}, onlyLocation{allowed: "fields"})
	private := mustCreate(t, registry, tokens["alice"], CreateRequest{Title: "private", LocationCode: "fields", Private: true, Capacity: 2, Password: "1234"})
	full := mustCreate(t, registry, tokens["bob"], CreateRequest{Title: "full", LocationCode: "fields", Capacity: 2})
	if _, err := registry.Join(ctx, tokens["carol"], full.ID, ""); err != nil {
		t.Fatalf("fill candidate: %v", err)
	}
	started := mustCreate(t, registry, tokens["dave"], CreateRequest{Title: "started", LocationCode: "fields", Capacity: 2})
	if err := registry.MarkStarted(started.ID); err != nil {
		t.Fatalf("mark started: %v", err)
	}
	available := mustCreate(t, registry, tokens["erin"], CreateRequest{Title: "available", LocationCode: "fields", Capacity: 2})

	got, err := registry.Find(ctx, tokens["frank"], "fields")
	if err != nil {
		t.Fatalf("find public candidate: %v", err)
	}
	if got.ID != available.ID {
		t.Fatalf("find = %q, want only available %q (private=%q full=%q started=%q)", got.ID, available.ID, private.ID, full.ID, started.ID)
	}
	if _, err := registry.Find(ctx, tokens["frank"], "locked"); !errors.Is(err, ErrLocationLocked) {
		t.Fatalf("find locked location error = %v, want ErrLocationLocked", err)
	}
}

func TestJoin_OneRoomPerProfileAndStartedRoomRefusal(t *testing.T) {
	ctx := context.Background()
	registry, tokens := newRegistry(t, &exactPasswords{}, allowFields{})
	first := mustCreate(t, registry, tokens["alice"], CreateRequest{Title: "first", LocationCode: "fields", Capacity: 4})
	second := mustCreate(t, registry, tokens["bob"], CreateRequest{Title: "second", LocationCode: "fields", Capacity: 4})
	if _, err := registry.Join(ctx, tokens["alice"], second.ID, ""); !errors.Is(err, ErrSessionActive) {
		t.Fatalf("second room for profile error = %v, want ErrSessionActive", err)
	}
	if err := registry.MarkStarted(first.ID); err != nil {
		t.Fatalf("mark started: %v", err)
	}
	if _, err := registry.Join(ctx, tokens["carol"], first.ID, ""); !errors.Is(err, ErrMatchStarted) {
		t.Fatalf("live join error = %v, want ErrMatchStarted", err)
	}
}

func TestAdmission_RejectsInsufficientAvailableEnergyWithoutChangingRoom(t *testing.T) {
	ctx := context.Background()
	profiles := fixtureProfiles()
	// Units include the already-reserved amount. The profile has no available
	// three-energy entry amount, and S04 must only reject: D09/S05 own any
	// reservation or durable economic change.
	anchor := time.Now()
	profiles["token-bob"] = profile.Snapshot{
		ID:       "profile-2",
		Nickname: profiles["token-bob"].Nickname,
		Energy:   profile.Energy{Units: 3, ReservedUses: 3, RegenAnchorAt: &anchor},
	}
	registry, tokens := newRegistryWithSessions(t, &exactPasswords{}, allowFields{}, fakeSessions{profiles: profiles})
	room := mustCreate(t, registry, tokens["alice"], CreateRequest{Title: "energy", LocationCode: "fields", Capacity: 2})
	if _, err := registry.Join(ctx, tokens["bob"], room.ID, ""); !errors.Is(err, ErrInsufficientEnergy) {
		t.Fatalf("join with no available energy error = %v, want ErrInsufficientEnergy", err)
	}
	if got, want := len(mustList(t, registry, tokens["alice"])[0].Members), 1; got != want {
		t.Fatalf("members after energy refusal = %d, want %d", got, want)
	}
	if got := profiles["token-bob"].Energy; got.Units != 3 || got.ReservedUses != 3 {
		t.Fatalf("admission altered profile energy = %+v, want unchanged snapshot", got)
	}
}

func TestAdmission_ProjectsRecoveryAtEntryBoundary(t *testing.T) {
	ctx := context.Background()
	anchor := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	for _, kind := range []string{"friend", "quick"} {
		t.Run(kind, func(t *testing.T) {
			profiles := fixtureProfiles()
			for _, name := range []string{"alice", "bob"} {
				snapshot := profiles["token-"+name]
				snapshot.Energy = profile.Energy{RegenAnchorAt: &anchor}
				profiles["token-"+name] = snapshot
			}
			registry, tokens := newRegistryWithSessions(t, &exactPasswords{}, allowFields{}, fakeSessions{profiles: profiles})
			now := anchor.Add(8*time.Minute + 59*time.Second)
			registry.now = func() time.Time { return now }
			request := CreateRequest{LocationCode: "fields", Capacity: 4, Kind: kind}
			if _, err := registry.Create(ctx, tokens["alice"], request); !errors.Is(err, ErrInsufficientEnergy) {
				t.Fatalf("create at 8:59 = %v, want insufficient energy", err)
			}

			now = now.Add(time.Second)
			room := mustCreate(t, registry, tokens["alice"], request)
			join := func() (RoomView, error) {
				if kind == "quick" {
					return registry.JoinQuick(ctx, tokens["bob"], room.ID)
				}
				return registry.Join(ctx, tokens["bob"], room.ID, "")
			}
			now = now.Add(-time.Second)
			if _, err := join(); !errors.Is(err, ErrInsufficientEnergy) {
				t.Fatalf("join at 8:59 = %v, want insufficient energy", err)
			}
			now = now.Add(time.Second)
			joined, err := join()
			if err != nil || len(joined.Members) != 2 {
				t.Fatalf("join at 9:00 = %+v, %v", joined, err)
			}

			bob := profiles["token-bob"]
			bob.Energy = profile.Energy{Units: 3, ReservedUses: 3, RegenAnchorAt: &now}
			profiles["token-bob"] = bob
			rejoined, err := join()
			if err != nil || rejoined.Revision != joined.Revision || len(rejoined.Members) != 2 {
				t.Fatalf("resume existing membership with a reserve = %+v, %v", rejoined, err)
			}
			if profiles["token-alice"].Energy.Units != 0 {
				t.Fatal("admission wrote recovered energy into a profile")
			}
		})
	}
}

func TestJoin_LastSeatAfterConcurrentPasswordChecks(t *testing.T) {
	ctx := context.Background()
	passwords := newBlockingPasswords(2, 2)
	registry, tokens := newRegistry(t, passwords, allowFields{})
	room := mustCreate(t, registry, tokens["alice"], CreateRequest{Title: "final", LocationCode: "fields", Private: true, Capacity: 4, Password: "1234"})
	for _, name := range []string{"bob", "carol"} {
		if _, err := registry.Join(ctx, tokens[name], room.ID, "1234"); err != nil {
			t.Fatalf("seed member %s: %v", name, err)
		}
	}

	results := make(chan error, 2)
	for _, name := range []string{"dave", "erin"} {
		go func(token []byte) {
			_, err := registry.Join(ctx, token, room.ID, "1234")
			results <- err
		}(tokens[name])
	}
	passwords.waitForVerifies(t)
	passwords.release()

	var joined, full int
	for range 2 {
		err := <-results
		switch {
		case err == nil:
			joined++
		case errors.Is(err, ErrRoomFull):
			full++
		default:
			t.Fatalf("concurrent final seat error = %v, want success or ErrRoomFull", err)
		}
	}
	if joined != 1 || full != 1 {
		t.Fatalf("final-seat outcomes joined=%d full=%d, want 1 and 1", joined, full)
	}
	if got, want := len(mustList(t, registry, tokens["alice"])[0].Members), 4; got != want {
		t.Fatalf("members after final-seat race = %d, want %d", got, want)
	}
}

func TestJoin_RechecksSessionRoomAndStartedStateAfterPasswordVerification(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		mutate    func(t *testing.T, registry *Registry, tokens map[string][]byte, room RoomView)
		wantError error
	}{
		{
			name: "session expires during verification",
			mutate: func(t *testing.T, _ *Registry, sessions map[string][]byte, _ RoomView) {
				t.Helper()
				_ = sessions
			},
			wantError: session.ErrExpired,
		},
		{
			name: "room is removed during verification",
			mutate: func(t *testing.T, registry *Registry, tokens map[string][]byte, room RoomView) {
				t.Helper()
				if err := registry.Leave(ctx, tokens["alice"], room.ID); err != nil {
					t.Fatalf("remove room while verify waits: %v", err)
				}
			},
			wantError: ErrRoomNotFound,
		},
		{
			name: "match starts during verification",
			mutate: func(t *testing.T, registry *Registry, _ map[string][]byte, room RoomView) {
				t.Helper()
				if err := registry.MarkStarted(room.ID); err != nil {
					t.Fatalf("start while verify waits: %v", err)
				}
			},
			wantError: ErrMatchStarted,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			passwords := newBlockingPasswords(0, 1)
			registry, tokens := newRegistry(t, passwords, allowFields{})
			room := mustCreate(t, registry, tokens["alice"], CreateRequest{Title: "late", LocationCode: "fields", Private: true, Capacity: 4, Password: "1234"})
			if tc.wantError == session.ErrExpired {
				// The author must call Resume again after an expensive check. This
				// fake accepts the initial admission and expires the recheck.
				registry, tokens = newRegistryWithSessions(t, passwords, allowFields{}, &expiresOnSecondResume{})
				room = mustCreate(t, registry, tokens["alice"], CreateRequest{Title: "late", LocationCode: "fields", Private: true, Capacity: 4, Password: "1234"})
			}

			result := make(chan error, 1)
			go func() {
				_, err := registry.Join(ctx, tokens["bob"], room.ID, "1234")
				result <- err
			}()
			passwords.waitForVerifies(t)
			tc.mutate(t, registry, tokens, room)
			passwords.release()
			if err := <-result; !errors.Is(err, tc.wantError) {
				t.Fatalf("late recheck error = %v, want %v", err, tc.wantError)
			}
		})
	}
}

func TestList_RebuildsPublicProjectionFromOwnerState(t *testing.T) {
	registry, tokens := newRegistry(t, &exactPasswords{}, allowFields{})
	room := mustCreate(t, registry, tokens["alice"], CreateRequest{Title: "owner", LocationCode: "fields", Capacity: 2})
	first := mustList(t, registry, tokens["bob"])
	if len(first) != 1 {
		t.Fatalf("first projection rooms = %d, want 1", len(first))
	}
	// Discard the received projection and corrupt its local copy. The next
	// projection must rebuild from room ownership, not a caller/cache copy.
	first[0].Title = "corrupted"
	first[0].Members = nil
	second := mustList(t, registry, tokens["bob"])
	if len(second) != 1 || second[0].ID != room.ID || second[0].Title != "owner" || len(second[0].Members) != 1 {
		t.Fatalf("rebuilt projection = %#v, want untouched owner state for %q", second, room.ID)
	}
}

func mustCreate(t *testing.T, registry *Registry, token []byte, request CreateRequest) RoomView {
	t.Helper()
	got, err := registry.Create(context.Background(), token, request)
	if err != nil {
		t.Fatalf("create %+v: %v", request, err)
	}
	return got
}

func mustList(t *testing.T, registry *Registry, token []byte) []RoomView {
	t.Helper()
	got, err := registry.List(context.Background(), token)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return got
}

func requireInvalidField(t *testing.T, err error, want string) {
	t.Helper()
	var got *ValidationError
	if !errors.As(err, &got) || got.Field != want {
		t.Fatalf("validation error = %v, want field %q", err, want)
	}
}

func newRegistry(t *testing.T, passwords PasswordEngine, locations LocationAccess) (*Registry, map[string][]byte) {
	t.Helper()
	profiles := fixtureProfiles()
	return newRegistryWithSessions(t, passwords, locations, fakeSessions{profiles: profiles})
}

func newRegistryWithSessions(t *testing.T, passwords PasswordEngine, locations LocationAccess, sessions SessionResumer) (*Registry, map[string][]byte) {
	t.Helper()
	tokens := map[string][]byte{}
	for _, name := range []string{"alice", "bob", "carol", "dave", "erin", "frank"} {
		token := []byte("token-" + name)
		tokens[name] = token
	}
	registry, err := New(Config{Sessions: sessions, Locations: locations, Passwords: passwords, IDs: &sequenceIDs{}})
	if err != nil {
		t.Fatalf("new registry: %v", err)
	}
	return registry, tokens
}

type fakeSessions struct{ profiles map[string]profile.Snapshot }

func (sessions fakeSessions) Resume(_ context.Context, token []byte) (session.LoginResult, error) {
	profile, ok := sessions.profiles[string(token)]
	if !ok {
		return session.LoginResult{}, session.ErrExpired
	}
	return session.LoginResult{Profile: profile, SessionID: "session-" + profile.ID}, nil
}

type expiresOnSecondResume struct {
	mu       sync.Mutex
	profiles map[string]profile.Snapshot
	calls    map[string]int
}

func (sessions *expiresOnSecondResume) Resume(_ context.Context, token []byte) (session.LoginResult, error) {
	sessions.mu.Lock()
	defer sessions.mu.Unlock()
	if sessions.profiles == nil {
		sessions.profiles = fixtureProfiles()
		sessions.calls = make(map[string]int)
	}
	key := string(token)
	sessions.calls[key]++
	if sessions.calls[key] > 1 && key == "token-bob" {
		return session.LoginResult{}, session.ErrExpired
	}
	profile, ok := sessions.profiles[key]
	if !ok {
		return session.LoginResult{}, session.ErrExpired
	}
	return session.LoginResult{Profile: profile, SessionID: "session-" + profile.ID}, nil
}

func fixtureProfiles() map[string]profile.Snapshot {
	profiles := make(map[string]profile.Snapshot)
	for index, name := range []string{"alice", "bob", "carol", "dave", "erin", "frank"} {
		normalized, _ := nickname.Normalize(strings.ToUpper(name[:1]) + name[1:])
		profiles["token-"+name] = profile.Snapshot{ID: fmt.Sprintf("profile-%d", index+1), Nickname: normalized, Energy: profile.Energy{Units: 40}}
	}
	return profiles
}

type allowFields struct{}

func (allowFields) Available(profile.Snapshot, string) bool { return true }

type onlyLocation struct{ allowed string }

func (access onlyLocation) Available(_ profile.Snapshot, location string) bool {
	return location == access.allowed
}

type sequenceIDs struct{ next int }

func (source *sequenceIDs) NewID() (string, error) {
	source.next++
	return fmt.Sprintf("r%d", source.next), nil
}

type exactPasswords struct{}

func (*exactPasswords) Hash(_ context.Context, password string) (PasswordDigest, error) {
	sum := sha256.Sum256([]byte(password))
	return PasswordDigest{Version: 19, MemoryKiB: 64 * 1024, Passes: 3, Parallelism: 4, Salt: []byte("salt-for-test"), Sum: append([]byte("digest-for-test:"), sum[:]...)}, nil
}

func (*exactPasswords) Verify(ctx context.Context, password string, digest PasswordDigest) (bool, error) {
	want, err := (&exactPasswords{}).Hash(ctx, password)
	if err != nil {
		return false, err
	}
	return string(want.Sum) == string(digest.Sum), nil
}

type blockingPasswords struct {
	*exactPasswords
	skip      int
	mu        sync.Mutex
	want      int
	started   chan struct{}
	releaseCh chan struct{}
	once      sync.Once
}

func newBlockingPasswords(skip, want int) *blockingPasswords {
	return &blockingPasswords{exactPasswords: &exactPasswords{}, skip: skip, want: want, started: make(chan struct{}, want), releaseCh: make(chan struct{})}
}

func (passwords *blockingPasswords) Verify(ctx context.Context, password string, digest PasswordDigest) (bool, error) {
	passwords.mu.Lock()
	if passwords.skip > 0 {
		passwords.skip--
		passwords.mu.Unlock()
		return passwords.exactPasswords.Verify(ctx, password, digest)
	}
	passwords.mu.Unlock()
	passwords.started <- struct{}{}
	select {
	case <-passwords.releaseCh:
		return passwords.exactPasswords.Verify(ctx, password, digest)
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

func (passwords *blockingPasswords) waitForVerifies(t *testing.T) {
	t.Helper()
	deadline := time.NewTimer(time.Second)
	defer deadline.Stop()
	for range passwords.want {
		select {
		case <-passwords.started:
		case <-deadline.C:
			t.Fatalf("only part of %d password verifications began; verification may be under the room critical section", passwords.want)
		}
	}
}

func (passwords *blockingPasswords) release() {
	passwords.once.Do(func() { close(passwords.releaseCh) })
}
