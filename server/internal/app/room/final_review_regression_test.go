//go:build integration

package room

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Stasyamba/BombersOpensource/server/internal/game"
	"github.com/Stasyamba/BombersOpensource/server/internal/game/round"
	"github.com/Stasyamba/BombersOpensource/server/internal/progression"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
)

func TestIntegrationFinalReview_LobbyDepartureDoesNotCancelOtherReadyPlayer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	h := app.Handler()
	call := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		h.ServeHTTP(w, r)
		return w
	}
	login := func(nick string) *http.Cookie {
		w := call(http.MethodPost, "/api/login", `{"nickname":"`+nick+`"}`, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("login %s: %s", nick, w.Body.String())
		}
		return w.Result().Cookies()[0]
	}
	first, second := login("ReviewReadyOne"), login("ReviewLeavesTwo")
	created := call(http.MethodPost, "/api/rooms/create", `{"location_code":"fields","capacity":2}`, first)
	var createdBody struct {
		Room struct {
			ID string `json:"id"`
		} `json:"room"`
	}
	if created.Code != http.StatusOK || json.Unmarshal(created.Body.Bytes(), &createdBody) != nil {
		t.Fatalf("create=%d %s", created.Code, created.Body.String())
	}
	if joined := call(http.MethodPost, "/api/rooms/join", `{"room_id":"`+createdBody.Room.ID+`"}`, second); joined.Code != http.StatusOK {
		t.Fatalf("join=%d %s", joined.Code, joined.Body.String())
	}
	if ready := call(http.MethodPost, "/api/ready", `{}`, first); ready.Code != http.StatusOK {
		t.Fatalf("ready=%d %s", ready.Code, ready.Body.String())
	}
	firstRequest := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	firstRequest.AddCookie(first)
	firstLogin, err := app.resume(firstRequest)
	if err != nil {
		t.Fatal(err)
	}
	var unitsBefore int64
	var reservedBefore int
	if err := db.conn.QueryRow(ctx, "SELECT units,reserved_units FROM profile_energy WHERE profile_id=$1", firstLogin.Profile.ID).Scan(&unitsBefore, &reservedBefore); err != nil {
		t.Fatal(err)
	}
	if unitsBefore != 40 || reservedBefore != preparation.EntryEnergy {
		t.Fatalf("ready energy=%d/%d, want 40/%d", unitsBefore, reservedBefore, preparation.EntryEnergy)
	}
	if left := call(http.MethodPost, "/api/rooms/leave", `{}`, second); left.Code != http.StatusOK {
		t.Fatalf("leave=%d %s", left.Code, left.Body.String())
	}
	var unitsAfter int64
	var reservedAfter int
	if err := db.conn.QueryRow(ctx, "SELECT units,reserved_units FROM profile_energy WHERE profile_id=$1", firstLogin.Profile.ID).Scan(&unitsAfter, &reservedAfter); err != nil {
		t.Fatal(err)
	}
	if unitsAfter != unitsBefore || reservedAfter != reservedBefore {
		t.Fatalf("unready departure changed ready player's energy %d/%d -> %d/%d", unitsBefore, reservedBefore, unitsAfter, reservedAfter)
	}
	state := call(http.MethodGet, "/api/state", "", first)
	var stateBody struct {
		Profile struct {
			Ready bool `json:"ready"`
		} `json:"profile"`
	}
	if state.Code != http.StatusOK || json.Unmarshal(state.Body.Bytes(), &stateBody) != nil {
		t.Fatalf("state=%d %s", state.Code, state.Body.String())
	}
	if !stateBody.Profile.Ready {
		t.Fatal("a departure during lobby reset the other player's accepted readiness; only a final-countdown cancellation may do that")
	}
}

func TestIntegrationFinalReview_WinnerlessFinishPreservesEarlierOutcomeKinds(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	app, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	h := app.Handler()
	ids := make([]string, 0, 4)
	for index, nick := range []string{"ReviewOrdinary", "ReviewVoluntary", "ReviewFinalOne", "ReviewFinalTwo"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"nickname":"`+nick+`"}`))
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("login %d: %s", index, w.Body.String())
		}
		resumeRequest := httptest.NewRequest(http.MethodGet, "/api/state", nil)
		resumeRequest.AddCookie(w.Result().Cookies()[0])
		login, err := app.resume(resumeRequest)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, login.Profile.ID)
	}
	cases := []struct {
		name         string
		participants []round.Participant
		want         []progression.OutcomeKind
	}{
		{"earlier outcomes before last two", []round.Participant{
			{ID: ids[0], Status: round.Defeat, Place: round.PlaceRange{From: 4, To: 4}, EliminationCause: round.NormalDeath},
			{ID: ids[1], Status: round.Defeat, Place: round.PlaceRange{From: 3, To: 3}, EliminationCause: round.VoluntaryLeave},
			{ID: ids[2], Status: round.Defeat, Place: round.PlaceRange{From: 1, To: 2}, EliminationCause: round.NormalDeath},
			{ID: ids[3], Status: round.Defeat, Place: round.PlaceRange{From: 1, To: 2}, EliminationCause: round.NormalDeath},
		}, []progression.OutcomeKind{progression.Ordinary, progression.VoluntaryLeave, progression.SimultaneousFinalDefeat, progression.SimultaneousFinalDefeat}},
		{"last three", []round.Participant{
			{ID: ids[0], Status: round.Defeat, Place: round.PlaceRange{From: 4, To: 4}, EliminationCause: round.NormalDeath},
			{ID: ids[1], Status: round.Defeat, Place: round.PlaceRange{From: 1, To: 3}, EliminationCause: round.NormalDeath},
			{ID: ids[2], Status: round.Defeat, Place: round.PlaceRange{From: 1, To: 3}, EliminationCause: round.NormalDeath},
			{ID: ids[3], Status: round.Defeat, Place: round.PlaceRange{From: 1, To: 3}, EliminationCause: round.NormalDeath},
		}, []progression.OutcomeKind{progression.Ordinary, progression.SimultaneousFinalDefeat, progression.SimultaneousFinalDefeat, progression.SimultaneousFinalDefeat}},
		{"last four", []round.Participant{
			{ID: ids[0], Status: round.Defeat, Place: round.PlaceRange{From: 1, To: 4}, EliminationCause: round.NormalDeath},
			{ID: ids[1], Status: round.Defeat, Place: round.PlaceRange{From: 1, To: 4}, EliminationCause: round.NormalDeath},
			{ID: ids[2], Status: round.Defeat, Place: round.PlaceRange{From: 1, To: 4}, EliminationCause: round.NormalDeath},
			{ID: ids[3], Status: round.Defeat, Place: round.PlaceRange{From: 1, To: 4}, EliminationCause: round.NormalDeath},
		}, []progression.OutcomeKind{progression.SimultaneousFinalDefeat, progression.SimultaneousFinalDefeat, progression.SimultaneousFinalDefeat, progression.SimultaneousFinalDefeat}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			for index := range tc.participants {
				tc.participants[index].EliminationBatchID = "match/round/result/40000000"
			}
			state := game.World{Scope: game.Scope{MatchID: "match", RoundID: "round"}, NowUS: 70_000_000, Round: round.State{Participants: tc.participants, Result: round.Result{Status: round.Finished}}}
			got, err := terminalParticipants(app, state, map[string]int{ids[0]: 1, ids[1]: 1, ids[2]: 1, ids[3]: 1})
			if err != nil {
				t.Fatalf("terminal participant mapping failed: %v", err)
			}
			for index := range tc.want {
				if got[index].Outcome.Kind != tc.want[index] {
					t.Errorf("participant %d outcome=%q, want %q", index, got[index].Outcome.Kind, tc.want[index])
				}
			}
		})
	}
}
