//go:build integration

package room

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/catalog"
	catalogstore "github.com/Stasyamba/BombersOpensource/server/internal/storage/catalog"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type resultTestProfile struct {
	id     string
	cookie *http.Cookie
}

type resultFixtureParticipant struct {
	profile resultTestProfile
	state   string
	outcome any
	from    any
	to      any
	xp      int64
	gold    int64
}

func TestIntegrationResults_FinishedRosterUsesDurableMatchFacts(t *testing.T) {
	ctx, db, app := resultsApp(t)
	first := resultsLogin(t, app, "Result Winner")
	second := resultsLogin(t, app, "Result Technical")
	third := resultsLogin(t, app, "Result Voluntary")
	fourth := resultsLogin(t, app, "Result Fourth")
	matchID := persistResultFixture(t, ctx, db.conn, "finished", time.Date(2026, 9, 15, 10, 0, 0, 0, time.UTC), []resultFixtureParticipant{
		{profile: first, state: "done", outcome: "ordinary", from: 1, to: 1, xp: 20, gold: 7},
		{profile: second, state: "done", outcome: "technical_defeat", from: 2, to: 2, xp: 0},
		{profile: third, state: "done", outcome: "voluntary_leave", from: 3, to: 3, xp: 0, gold: 4},
		{profile: fourth, state: "done", outcome: "ordinary", from: 4, to: 4, xp: 0},
	}, first.id)

	// A later profile state cannot rewrite facts linked to the terminal operation.
	var terminalOperationID string
	if err := db.conn.QueryRow(ctx, "SELECT terminal_operation_id FROM matches WHERE id=$1", matchID).Scan(&terminalOperationID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "INSERT INTO level_awards(profile_id,level,operation_id,awarded_at) VALUES($1,3,$2,$3)", first.id, terminalOperationID, time.Date(2026, 9, 15, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "UPDATE profiles SET experience=3020,level=10,selected_character_code='r2-d3' WHERE id=$1", first.id); err != nil {
		t.Fatal(err)
	}
	got := resultsState(t, app, first.cookie)
	if got.Last == nil || got.Last.MatchID != matchID || got.Last.State != "finished" || got.Last.ArenaCode == nil || *got.Last.ArenaCode != "fields-1" || got.Last.EndedAt != "2026-09-15T10:00:00Z" {
		t.Fatalf("last=%+v", got.Last)
	}
	if got.Last.Outcome != "ordinary" || got.Last.PlaceFrom != 1 || got.Last.PlaceTo != 1 || got.Last.XP != 20 || got.Last.Gold != 7 || len(got.Last.Participants) != 4 {
		t.Fatalf("legacy/top table fields=%+v", got.Last)
	}
	if got.Last.Participants[0].Nickname != "Result Winner" || !got.Last.Participants[0].Own || got.Last.Participants[0].CharacterCode == nil || *got.Last.Participants[0].CharacterCode != "joe" {
		t.Fatalf("own participant=%+v", got.Last.Participants[0])
	}
	if got.Last.Participants[1].Outcome == nil || *got.Last.Participants[1].Outcome != "technical_defeat" || got.Last.Participants[1].XP != 0 {
		t.Fatalf("technical participant=%+v", got.Last.Participants[1])
	}
	if got.Last.Participants[2].Outcome == nil || *got.Last.Participants[2].Outcome != "voluntary_leave" || got.Last.Participants[2].Gold != 4 || len(got.Last.Participants[2].Resources) != 1 {
		t.Fatalf("voluntary participant=%+v", got.Last.Participants[2])
	}
	if len(got.Last.LevelAwards) != 2 || got.Last.LevelAwards[0].Level != 2 || got.Last.LevelAwards[1].Level != 3 || got.Last.LevelAwards[0].Gold == nil || *got.Last.LevelAwards[0].Gold != 25 || got.Last.LevelAwards[1].Gold == nil || *got.Last.LevelAwards[1].Gold != 25 || got.Last.LevelAwards[0].MinimumEnergy == nil || *got.Last.LevelAwards[0].MinimumEnergy != 40 || got.Last.LevelAwards[1].MinimumEnergy == nil || *got.Last.LevelAwards[1].MinimumEnergy != 40 {
		t.Fatalf("terminal awards=%+v", got.Last.LevelAwards)
	}

	// A session for another participant can only select its own terminal row.
	other := resultsState(t, app, second.cookie)
	if other.Last == nil || other.Last.MatchID != matchID || other.Last.Outcome != "technical_defeat" || other.Last.XP != 0 {
		t.Fatalf("other user's result=%+v", other.Last)
	}
}

func TestIntegrationResults_RostersFromTwoToFourAndTiedPlaces(t *testing.T) {
	ctx, db, app := resultsApp(t)
	for _, tc := range []struct {
		name         string
		players      int
		participants func([]resultTestProfile) []resultFixtureParticipant
	}{
		{"two", 2, func(p []resultTestProfile) []resultFixtureParticipant {
			return []resultFixtureParticipant{{p[0], "done", "ordinary", 1, 1, 20, 0}, {p[1], "done", "ordinary", 2, 2, 10, 0}}
		}},
		{"three", 3, func(p []resultTestProfile) []resultFixtureParticipant {
			return []resultFixtureParticipant{{p[0], "done", "ordinary", 1, 1, 20, 0}, {p[1], "done", "ordinary", 2, 2, 10, 0}, {p[2], "done", "ordinary", 3, 3, 5, 0}}
		}},
		{"four_with_shared_third_fourth", 4, func(p []resultTestProfile) []resultFixtureParticipant {
			return []resultFixtureParticipant{{p[0], "done", "ordinary", 1, 1, 20, 0}, {p[1], "done", "ordinary", 2, 2, 10, 0}, {p[2], "done", "ordinary", 3, 4, 0, 0}, {p[3], "done", "ordinary", 3, 4, 0, 0}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profiles := make([]resultTestProfile, 0, tc.players)
			for index := 0; index < tc.players; index++ {
				profiles = append(profiles, resultsLogin(t, app, "Roster "+string(rune('A'+index))+string(rune('0'+tc.players))))
			}
			persistResultFixture(t, ctx, db.conn, "finished", time.Date(2026, 9, 15, 11, tc.players, 0, 0, time.UTC), tc.participants(profiles), "")
			got := resultsState(t, app, profiles[0].cookie)
			if got.Last == nil || len(got.Last.Participants) != tc.players || !got.Last.Participants[0].Own {
				t.Fatalf("roster=%+v", got.Last)
			}
			if tc.players == 4 {
				for _, participant := range got.Last.Participants[2:] {
					if participant.PlaceFrom == nil || participant.PlaceTo == nil || *participant.PlaceFrom != 3 || *participant.PlaceTo != 4 || participant.XP != 0 {
						t.Fatalf("tied participant=%+v", participant)
					}
				}
			}
		})
	}
}

func TestIntegrationResults_CanceledAndPreStartLeftAreNotRankedOrShown(t *testing.T) {
	ctx, db, app := resultsApp(t)
	canceled := resultsLogin(t, app, "Canceled Own")
	other := resultsLogin(t, app, "Canceled Other")
	canceledMatch := persistResultFixture(t, ctx, db.conn, "canceled", time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC), []resultFixtureParticipant{
		{canceled, "done", "unrecoverable_game_failure", 1, 1, 0, 0},
		{other, "done", "unrecoverable_game_failure", 1, 1, 0, 0},
	}, "")
	var terminalOperationID string
	if err := db.conn.QueryRow(ctx, "SELECT terminal_operation_id FROM matches WHERE id=$1", canceledMatch).Scan(&terminalOperationID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.conn.Exec(ctx, "INSERT INTO energy_entries(operation_id,profile_id,units_delta,reserved_delta,units_after,reserved_after,reason,created_at) VALUES($1,$2,3,0,40,0,'energy.refunded',$3)", terminalOperationID, canceled.id, time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	got := resultsState(t, app, canceled.cookie)
	if got.Last == nil || got.Last.State != "canceled" || got.Last.Outcome != "" || got.Last.PlaceFrom != 0 || got.Last.PlaceTo != 0 || got.Last.XP != 0 || got.Last.EntryEnergy != 3 || got.Last.EnergyRefunded == nil || *got.Last.EnergyRefunded != 3 {
		t.Fatalf("canceled top-level=%+v", got.Last)
	}
	for _, participant := range got.Last.Participants {
		if participant.Outcome != nil || participant.PlaceFrom != nil || participant.PlaceTo != nil || participant.XP != 0 {
			t.Fatalf("canceled participant invented a rank: %+v", participant)
		}
	}

	left := resultsLogin(t, app, "PreStart Left")
	winner := resultsLogin(t, app, "PreStart Winner")
	persistResultFixture(t, ctx, db.conn, "finished", time.Date(2026, 9, 15, 13, 0, 0, 0, time.UTC), []resultFixtureParticipant{
		{left, "left", nil, nil, nil, 0, 0},
		{winner, "done", "ordinary", 1, 1, 20, 0},
	}, "")
	if hidden := resultsState(t, app, left.cookie); hidden.Last != nil {
		t.Fatalf("pre-start left row became a result: %+v", hidden.Last)
	}
}

func TestIntegrationResults_RepeatedStateDoesNotMutateProfileOrEconomy(t *testing.T) {
	ctx, db, app := resultsApp(t)
	own := resultsLogin(t, app, "Read Only Own")
	other := resultsLogin(t, app, "Read Only Other")
	persistResultFixture(t, ctx, db.conn, "finished", time.Date(2026, 9, 15, 14, 0, 0, 0, time.UTC), []resultFixtureParticipant{
		{own, "done", "ordinary", 1, 1, 20, 2}, {other, "done", "ordinary", 2, 2, 10, 0},
	}, "")
	var beforeVersion, beforeGold, beforeOperations int64
	if err := db.conn.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", own.id).Scan(&beforeVersion); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", own.id).Scan(&beforeGold); err != nil {
		t.Fatal(err)
	}
	if err := db.conn.QueryRow(ctx, "SELECT count(*) FROM operations").Scan(&beforeOperations); err != nil {
		t.Fatal(err)
	}
	first, second := resultsState(t, app, own.cookie), resultsState(t, app, own.cookie)
	if first.Last == nil || second.Last == nil || first.Last.MatchID != second.Last.MatchID || first.Last.Gold != second.Last.Gold {
		t.Fatalf("repeated result reads=%+v/%+v", first.Last, second.Last)
	}
	var afterVersion, afterGold, afterOperations int64
	_ = db.conn.QueryRow(ctx, "SELECT version FROM profiles WHERE id=$1", own.id).Scan(&afterVersion)
	_ = db.conn.QueryRow(ctx, "SELECT balance FROM wallets WHERE profile_id=$1 AND currency='gold'", own.id).Scan(&afterGold)
	_ = db.conn.QueryRow(ctx, "SELECT count(*) FROM operations").Scan(&afterOperations)
	if beforeVersion != afterVersion || beforeGold != afterGold || beforeOperations != afterOperations {
		t.Fatalf("GET mutated durable profile/economy: version %d/%d gold %d/%d operations %d/%d", beforeVersion, afterVersion, beforeGold, afterGold, beforeOperations, afterOperations)
	}
}

func resultsApp(t *testing.T) (context.Context, *gearDatabase, *runtimeFixture) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	for _, id := range []string{"content-03", "content-04"} {
		legacyRaw, err := os.ReadFile("../../../../content/releases/" + id + ".json")
		if err != nil {
			t.Fatal(err)
		}
		legacy, err := catalog.LoadRelease(legacyRaw)
		if err != nil {
			t.Fatal(err)
		}
		if err := catalogstore.Seed(ctx, app.pool, legacy, legacyRaw); err != nil {
			t.Fatal(err)
		}
	}
	return ctx, db, app
}

func resultsLogin(t *testing.T, app *runtimeFixture, nickname string) resultTestProfile {
	t.Helper()
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"`+nickname+`"}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("login %q: %d %s", nickname, w.Code, w.Body.String())
	}
	request := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	request.AddCookie(w.Result().Cookies()[0])
	login, err := app.resume(request)
	if err != nil {
		t.Fatal(err)
	}
	return resultTestProfile{id: login.Profile.ID, cookie: w.Result().Cookies()[0]}
}

type resultHTTP struct {
	MatchID               string                  `json:"match_id"`
	State                 string                  `json:"state"`
	Outcome               string                  `json:"outcome"`
	PlaceFrom             int                     `json:"place_from"`
	PlaceTo               int                     `json:"place_to"`
	XP                    int64                   `json:"xp"`
	Gold                  int64                   `json:"gold"`
	GoldSurvival          int64                   `json:"gold_survival"`
	SurvivalCarryUSBefore int64                   `json:"survival_carry_us_before"`
	SurvivalCarryUSAfter  int64                   `json:"survival_carry_us_after"`
	EntryEnergy           int                     `json:"entry_energy"`
	EnergyRefunded        *int64                  `json:"energy_refunded,omitempty"`
	EndedAt               string                  `json:"ended_at"`
	ArenaCode             *string                 `json:"arena_code,omitempty"`
	Participants          []resultParticipantHTTP `json:"participants"`
	LevelAwards           []resultAwardHTTP       `json:"level_awards"`
}

type resultParticipantHTTP struct {
	Nickname      string               `json:"nickname"`
	CharacterCode *string              `json:"character_code,omitempty"`
	Own           bool                 `json:"own"`
	Outcome       *string              `json:"outcome"`
	PlaceFrom     *int                 `json:"place_from"`
	PlaceTo       *int                 `json:"place_to"`
	XP            int64                `json:"xp"`
	Gold          int64                `json:"gold"`
	Resources     []resultResourceHTTP `json:"resources"`
}
type resultResourceHTTP struct {
	Kind   string `json:"kind"`
	Amount int64  `json:"amount"`
}
type resultAwardHTTP struct {
	Level         int    `json:"level"`
	Gold          *int64 `json:"gold,omitempty"`
	MinimumEnergy *int64 `json:"minimum_energy,omitempty"`
}

func resultsState(t *testing.T, app *runtimeFixture, cookie *http.Cookie) struct {
	Last *resultHTTP `json:"last_result"`
} {
	t.Helper()
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	r.AddCookie(cookie)
	app.Handler().ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("state: %d %s", w.Code, w.Body.String())
	}
	var result struct {
		Last *resultHTTP `json:"last_result"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	return result
}

func persistResultFixture(t *testing.T, ctx context.Context, conn *pgx.Conn, state string, endedAt time.Time, participants []resultFixtureParticipant, awardProfileID string) string {
	t.Helper()
	matchID, terminalOperationID := uuid.NewString(), uuid.NewString()
	if _, err := conn.Exec(ctx, "INSERT INTO operations(id,operation_key,kind,request_profile_id,request_hash,result,created_at) VALUES($1,$2,'match.result',NULL,$3,$4,$5)", terminalOperationID, "result-terminal:"+matchID, make([]byte, 32), []byte(`{}`), endedAt); err != nil {
		t.Fatal(err)
	}
	var mapCode any = "fields-1"
	var startedAt any = endedAt.Add(-time.Minute)
	if state == "canceled" {
		mapCode, startedAt = nil, nil
	}
	if _, err := conn.Exec(ctx, "INSERT INTO matches(id,room_id,owner_generation,content_release_id,map_code,random_seed,state,started_at,ended_at,finish_reason,terminal_operation_id) VALUES($1,$2,1,'content-03',$3,$4,$5,$6,$7,'test',$8)", matchID, uuid.NewString(), mapCode, make([]byte, 32), state, startedAt, endedAt, terminalOperationID); err != nil {
		t.Fatal(err)
	}
	lootOperationID := uuid.NewString()
	if _, err := conn.Exec(ctx, "INSERT INTO operations(id,operation_key,kind,request_profile_id,request_hash,result,created_at) VALUES($1,$2,'loot.claim',NULL,$3,$4,$5)", lootOperationID, "result-loot:"+matchID, make([]byte, 32), []byte(`{}`), endedAt); err != nil {
		t.Fatal(err)
	}
	for index, participant := range participants {
		if _, err := conn.Exec(ctx, "INSERT INTO match_participants(match_id,profile_id,slot,state,ready_revision,character_code,loadout_snapshot,entry_energy,eliminated_at_ms,elimination_group,death_reason,outcome,place_from,place_to,awarded_xp) VALUES($1,$2,$3,$4,1,'joe','{}',3,NULL,NULL,NULL,$5,$6,$7,$8)", matchID, participant.profile.id, index, participant.state, participant.outcome, participant.from, participant.to, participant.xp); err != nil {
			t.Fatal(err)
		}
		if participant.gold != 0 {
			if _, err := conn.Exec(ctx, "INSERT INTO loot_claims(match_id,entity_id,profile_id,kind,amount,operation_id,claimed_at_ms) VALUES($1,$2,$3,'resource.gold',$4,$5,1)", matchID, index+1, participant.profile.id, participant.gold, lootOperationID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if awardProfileID != "" {
		if _, err := conn.Exec(ctx, "INSERT INTO level_awards(profile_id,level,operation_id,awarded_at) VALUES($1,2,$2,$3)", awardProfileID, terminalOperationID, endedAt); err != nil {
			t.Fatal(err)
		}
	}
	return matchID
}
