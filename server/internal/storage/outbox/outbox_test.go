package outbox

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestPageQuery_OrdersByDurableVersionAndID(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input PageInput
		want  string
	}{
		{name: "unread starts at oldest unread", input: PageInput{ProfileID: "profile", View: Unread, Limit: 20}, want: "delivered_at IS NULL\nORDER BY profile_version ASC, id ASC"},
		{name: "unread continues forward", input: PageInput{ProfileID: "profile", View: Unread, Limit: 20, After: &Cursor{ProfileVersion: 7, ID: "id"}}, want: "(profile_version,id) > ($4,$5::uuid)\nORDER BY profile_version ASC, id ASC"},
		{name: "history starts newest first", input: PageInput{ProfileID: "profile", View: History, Limit: 20}, want: "ORDER BY profile_version DESC, id DESC"},
		{name: "history continues backward", input: PageInput{ProfileID: "profile", View: History, Limit: 20, After: &Cursor{ProfileVersion: 7, ID: "id"}}, want: "(profile_version,id) < ($4,$5::uuid)\nORDER BY profile_version DESC, id DESC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			query, args := pageQuery(tc.input)
			if !strings.Contains(query, tc.want) {
				t.Fatalf("query=%q does not contain %q", query, tc.want)
			}
			if got := args[2]; got != tc.input.Limit+1 {
				t.Fatalf("overfetch=%v want %d", got, tc.input.Limit+1)
			}
		})
	}
}

func TestNormalizedIDs_RejectsDuplicateUUIDSpellings(t *testing.T) {
	id := uuid.NewString()
	if _, valid := normalizedIDs([]string{id, strings.ToUpper(id)}); valid {
		t.Fatal("acknowledgement accepted duplicate canonical UUID")
	}
	normalized, valid := normalizedIDs([]string{strings.ToUpper(id)})
	if !valid || len(normalized) != 1 || normalized[0] != id {
		t.Fatalf("normalized=%q valid=%v", normalized, valid)
	}
}

func TestNotificationPredicate_ExcludesOnlyCharacterSelection(t *testing.T) {
	predicate := notificationPredicate("$2")
	if !strings.Contains(predicate, "type=ANY($2::text[])") || !strings.Contains(predicate, "payload->>'kind' IS DISTINCT FROM 'character_selection'") {
		t.Fatalf("predicate=%q", predicate)
	}
}
