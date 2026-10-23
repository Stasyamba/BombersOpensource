package registry

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCreate_DefaultUUIDSourceGeneratesShortDistinctCodes(t *testing.T) {
	profiles := fixtureProfiles()
	registry, err := New(Config{
		Sessions:  fakeSessions{profiles: profiles},
		Locations: allowFields{},
		Passwords: &exactPasswords{},
	})
	if err != nil {
		t.Fatalf("new registry with default UUID source: %v", err)
	}
	first := mustCreate(t, registry, []byte("token-alice"), CreateRequest{LocationCode: "fields", Capacity: 2})
	second := mustCreate(t, registry, []byte("token-bob"), CreateRequest{LocationCode: "fields", Capacity: 2})
	for _, room := range []RoomView{first, second} {
		if !isVersion4UUID(room.ID) {
			t.Fatalf("room ID %q is not an RFC 4122 version-4 UUID", room.ID)
		}
		if got, want := len(room.ShortCode), shortCodeLength; got != want {
			t.Fatalf("short code length = %d, want %d for %q", got, want, room.ShortCode)
		}
		if got, want := room.Title, "Комната "+room.ShortCode; got != want {
			t.Fatalf("generated title = %q, want %q", got, want)
		}
		if got := utf8.RuneCountInString(room.Title); got > 40 {
			t.Fatalf("generated title rune count = %d, want at most 40", got)
		}
	}
	if first.ShortCode == second.ShortCode {
		t.Fatalf("default short codes collide: %q", first.ShortCode)
	}
}

func isVersion4UUID(value string) bool {
	if len(value) != 36 || value[8] != '-' || value[13] != '-' || value[18] != '-' || value[23] != '-' || value[14] != '4' || !strings.ContainsRune("89ab", rune(value[19])) {
		return false
	}
	for index, character := range value {
		if index == 8 || index == 13 || index == 18 || index == 23 {
			continue
		}
		if !isLowerHex(character) {
			return false
		}
	}
	return true
}

func isLowerHex(character rune) bool {
	return '0' <= character && character <= '9' || 'a' <= character && character <= 'f'
}
