//go:build integration

package room

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/operation"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/preparation"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/quicksearch"
	"github.com/google/uuid"
)

func TestBotTypeFrozenReadyPublicViewsAndDurableResults(t *testing.T) {
	for _, protected := range []bool{false, true} {
		t.Run(fmt.Sprint("protected-", protected), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
			defer cancel()
			db := newGearDatabase(t, ctx)
			r, err := newRuntimeFixture(ctx, db.url, "../../../..")
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			catalog, err := botbehavior.LoadOrdinaryCatalog("../../../../content/bot-models/catalog.json")
			if err != nil {
				t.Fatal(err)
			}
			bots, err := r.sessions.ProvisionBots(ctx, 3)
			if err != nil {
				t.Fatal(err)
			}
			dispatch := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 32)}
			r.mu.Lock()
			r.botCatalog = catalog
			r.botProfiles = bots
			r.bots = dispatch
			r.quickAttempts = quicksearch.New(r.pool)
			r.quickPolicy.FirstBotDelay = 10 * time.Millisecond
			r.quickPolicy.NextBotInterval = 10 * time.Millisecond
			r.quickPolicy.FallbackWait = 20 * time.Second
			r.mu.Unlock()
			human, err := r.sessions.Login(ctx, session.LoginRequest{Nickname: "Label Human"})
			if err != nil {
				t.Fatal(err)
			}
			if !protected {
				if _, err := db.conn.Exec(ctx, `UPDATE profiles SET experience=1 WHERE id=$1`, human.Profile.ID); err != nil {
					t.Fatal(err)
				}
			}
			if err := r.StartQuick(ctx, human.Token, application.QuickCommand{SearchID: uuid.NewString(), LocationCode: "fields"}); err != nil {
				t.Fatal(err)
			}
			want := map[string]string{human.Profile.Nickname.Display: ""}
			tokens := [][]byte{}
			for len(tokens) < 3 {
				var job botcontrol.Assignment
				select {
				case job = <-dispatch.assignments:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
				token, err := r.AdmitBotCatalog(ctx, job.ID, job.Ticket, job.Catalog)
				if err != nil {
					t.Fatal(err)
				}
				tokens = append(tokens, token)
				profile, err := r.readProfile(ctx, job.ProfileID)
				if err != nil {
					t.Fatal(err)
				}
				kind := job.Catalog.Variant
				if protected && kind != "basic" {
					t.Fatal("protected label derived from slot")
				}
				want[profile.Nickname.Display] = kind
				var saved string
				if err := db.conn.QueryRow(ctx, `SELECT loadout_snapshot->>'bot_type' FROM match_participants WHERE match_id=$1 AND profile_id=$2`, job.MatchID, job.ProfileID).Scan(&saved); err != nil || saved != kind {
					t.Fatal("durable ready label", saved, kind, err)
				}
				// A pending retry must consume the committed receipt's metadata,
				// even if its local proposed JSON differs from that receipt.
				r.mu.Lock()
				attempt := r.attempts[job.RoomID]
				entry := attempt.ready[job.ProfileID]
				var snapshot json.RawMessage
				if err := db.conn.QueryRow(ctx, `SELECT loadout_snapshot FROM match_participants WHERE match_id=$1 AND profile_id=$2`, job.MatchID, job.ProfileID).Scan(&snapshot); err != nil {
					r.mu.Unlock()
					t.Fatal(err)
				}
				var proposed map[string]any
				if err := json.Unmarshal(snapshot, &proposed); err != nil {
					r.mu.Unlock()
					t.Fatal(err)
				}
				proposed["bot_type"] = "unknown"
				altered, err := json.Marshal(proposed)
				if err != nil {
					r.mu.Unlock()
					t.Fatal(err)
				}
				profileID, matchID := profile.ID, job.MatchID
				input := preparation.ReadyInput{Operation: operation.EffectInput{OperationKey: "room:ready:" + matchID + ":" + profileID + ":" + string(rune(entry.revision)), RequestHash: requestHash("ready", matchID, profileID, string(rune(entry.revision))), Kind: "match.ready", ExpectedGeneration: r.owner.Snapshot().Generation, ExistingMatchID: &matchID, RequestProfileID: &profileID, ExistingProfiles: []operation.ProfileExpectation{{ProfileID: profileID, ExpectedVersion: entry.profile.Version}}}, MatchID: matchID, ProfileID: profileID, ReadyRevision: entry.revision, Slot: entry.slot, Loadout: preparation.Loadout{Format: "playable-v2", ProfileVersion: entry.profile.Version, CharacterCode: entry.profile.SelectedCharacterCode, Snapshot: altered}}
				// Resolve a recovered pending view without invalidating the real
				// room's already armed gather/countdown revision.
				recovered := &roomAttempt{roomID: attempt.roomID, matchID: matchID, phase: "lobby", ready: map[string]readyParticipant{}, pendingReady: map[string]pendingReadyParticipant{profileID: {profile: entry.profile, input: input}}, readyVersion: map[string]int{}, autoReadyAt: map[string]time.Time{}, awaitExplicit: map[string]bool{}}
				if err := r.resolvePendingReadyLocked(ctx, recovered, profileID); err != nil {
					r.mu.Unlock()
					t.Fatal(err)
				}
				if recovered.ready[profileID].botType != kind {
					r.mu.Unlock()
					t.Fatal("retry replaced committed label")
				}
				r.mu.Unlock()
			}
			previewSeen := false
			for {
				view, err := r.LobbyState(ctx, human.Token)
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range view.Players {
					if p.BotType != want[p.Nickname] {
						t.Fatal("lobby label or raw nickname", p)
					}
				}
				if view.Preview != nil {
					previewSeen = true
					for _, p := range view.Preview.Players {
						if p.BotType != want[p.Name] {
							t.Fatal("preview identity/type changed", p.Name, p.BotType)
						}
					}
				}
				if view.Phase == "playing" {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				case <-time.After(20 * time.Millisecond):
				}
			}
			if !previewSeen {
				t.Fatal("countdown label not observed")
			}
			for _, token := range tokens {
				if err := r.LeaveRoom(ctx, token, true); err != nil {
					t.Fatal(err)
				}
			}
			for {
				last, err := r.lastResult(ctx, human.Profile.ID)
				if err != nil {
					t.Fatal(err)
				}
				if last != nil && last.State == "finished" {
					if len(last.Participants) != 4 {
						t.Fatal("missing result participants")
					}
					for _, p := range last.Participants {
						kind, known := want[p.Nickname]
						if !known || p.BotType != kind {
							t.Fatal("result identity/type", p)
						}
					}
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("result timeout")
				case <-time.After(20 * time.Millisecond):
				}
			}
			r.Close()
			restarted, err := newRuntimeFixture(ctx, db.url, "../../../..")
			if err != nil {
				t.Fatal(err)
			}
			defer restarted.Close()
			last, err := restarted.lastResult(ctx, human.Profile.ID)
			if err != nil || last == nil {
				t.Fatal("result restart", err)
			}
			for _, p := range last.Participants {
				if p.BotType != want[p.Nickname] {
					t.Fatal("frozen type lost after restart")
				}
			}
			// Forged human metadata and absent historical bot metadata stay plain.
			if _, err := db.conn.Exec(ctx, `UPDATE match_participants SET loadout_snapshot=jsonb_set(loadout_snapshot,'{bot_type}','"a"') WHERE profile_id=$1`, human.Profile.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := db.conn.Exec(ctx, `UPDATE match_participants SET loadout_snapshot=loadout_snapshot-'bot_type' WHERE profile_id=$1`, bots[0].ID); err != nil {
				t.Fatal(err)
			}
			last, err = restarted.lastResult(ctx, human.Profile.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, p := range last.Participants {
				if (p.Own || p.Nickname == bots[0].Nickname.Display) && p.BotType != "" {
					t.Fatal("invented human/legacy label")
				}
			}
		})
	}
}
