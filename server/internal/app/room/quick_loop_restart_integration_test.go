//go:build integration

package room

import (
	"context"
	"testing"
	"time"

	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/matchmaking"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/google/uuid"
)

// General recovery and concurrent/out-of-order Finish coverage is retained in
// recovery_integration_test and economy_carry_integration_test. This adds only
// the new combination: released old participation + a newer reserved entry.
func TestQuickLoopLevelAwardDuringNewReserveAndRestartAfterRelease(t *testing.T) {
	for _, finishOld := range []bool{false, true} {
		name := "pending-old"
		if finishOld {
			name = "late-level-minimum"
		}
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer cancel()
			db := newGearDatabase(t, ctx)
			runtime, err := newRuntimeFixture(ctx, db.url, "../../../..")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(runtime.Close)
			runtime.mu.Lock()
			runtime.quickPolicy = matchmaking.Config{FirstBotDelay: 100 * time.Millisecond, NextBotInterval: time.Second, FallbackWait: 300 * time.Millisecond, MaximumLevelGap: 3}
			runtime.mu.Unlock()
			var people []session.LoginResult
			for _, nickname := range []string{"Restart Loop A", "Restart Loop B", "Restart Loop C"} {
				p, e := runtime.sessions.Login(ctx, session.LoginRequest{Nickname: nickname})
				if e != nil {
					t.Fatal(e)
				}
				people = append(people, p)
			}
			own := people[0]
			if _, err = db.conn.Exec(ctx, `UPDATE profiles SET experience=25,version=version+1 WHERE id=$1`, own.Profile.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = db.conn.Exec(ctx, `WITH p AS(UPDATE profiles SET selected_item_code='dynamite',version=version+1 WHERE id=$1 RETURNING id) INSERT INTO profile_items(profile_id,item_code,owned_uses) SELECT id,'dynamite',1 FROM p`, own.Profile.ID); err != nil {
				t.Fatal(err)
			}
			for _, p := range people {
				if err = runtime.StartQuick(ctx, p.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
					t.Fatal(err)
				}
			}
			var old application.LobbySnapshot
			until := time.Now().Add(9 * time.Second)
			for time.Now().Before(until) {
				old, err = runtime.LobbyState(ctx, own.Token)
				if err == nil && old.Phase == "playing" {
					break
				}
				time.Sleep(50 * time.Millisecond)
			}
			if old.Phase != "playing" {
				t.Fatal("old quick not playing")
			}
			admission, err := runtime.AuthorizeMatch(ctx, own.Token)
			if err != nil {
				t.Fatal(err)
			}
			connection, err := admission.ConnectMatch(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer connection.Close()
			time.Sleep(3 * time.Second)
			if err = connection.Submit(ctx, application.MatchInput{Kind: "use_item", Item: "dynamite", Cursor: 1}); err != nil {
				t.Fatal(err)
			}
			deadline := time.NewTimer(7 * time.Second)
			defer deadline.Stop()
		death:
			for {
				select {
				case frame := <-connection.Snapshots():
					for _, p := range frame.Players {
						if p.Name == own.Profile.Nickname.Display && !p.Alive {
							break death
						}
					}
				case <-deadline.C:
					t.Fatal("ordinary death not observed")
				}
			}
			command := application.ReleaseQuickCommand{RoomID: old.Room.ID, MatchID: old.MatchID, ReleaseID: uuid.NewString()}
			if err = runtime.ReleaseQuick(ctx, own.Token, command); err != nil {
				t.Fatal(err)
			}
			if err = runtime.StartQuick(ctx, own.Token, application.QuickCommand{LocationCode: "fields", SearchID: uuid.NewString()}); err != nil {
				t.Fatal(err)
			}
			newState, err := runtime.LobbyState(ctx, own.Token)
			if err != nil || !newState.ProfileReady || newState.Room.ID == old.Room.ID {
				t.Fatalf("new reservation=%+v/%v", newState, err)
			}
			if finishOld {
				if err = runtime.LeaveRoom(ctx, people[1].Token, true); err != nil {
					t.Fatal(err)
				}
				until = time.Now().Add(5 * time.Second)
				for {
					saved, e := runtime.ReadResult(ctx, own.Token, old.MatchID)
					if e == nil && saved != nil {
						break
					}
					if time.Now().After(until) {
						t.Fatal("old finish not saved")
					}
					time.Sleep(30 * time.Millisecond)
				}
				var units int64
				var reserved int
				var level int
				if err = db.conn.QueryRow(ctx, `SELECT e.units,e.reserved_units,p.level FROM profile_energy e JOIN profiles p ON p.id=e.profile_id WHERE p.id=$1`, own.Profile.ID).Scan(&units, &reserved, &level); err != nil {
					t.Fatal(err)
				}
				if units != 40 || reserved != 3 || level != 2 {
					t.Fatalf("late level minimum clobbered reservation: %d/%d/level%d", units, reserved, level)
				}
			}
			runtime.Close()
			restarted, err := newRuntimeFixture(ctx, db.url, "../../../..")
			if err != nil {
				t.Fatal(err)
			}
			defer restarted.Close()
			login, err := restarted.sessions.Login(ctx, session.LoginRequest{Nickname: own.Profile.Nickname.Display})
			if err != nil {
				t.Fatal(err)
			}
			if login.Profile.Energy.Units != 40 || login.Profile.Energy.ReservedUses != 0 {
				t.Fatalf("restart duplicated/lost entry energy: %+v", login.Profile.Energy)
			}
			before := login.Profile
			if err = restarted.ReleaseQuick(ctx, login.Token, command); err != nil {
				t.Fatalf("old release receipt after restart: %v", err)
			}
			after, err := restarted.readProfile(ctx, own.Profile.ID)
			if err != nil {
				t.Fatal(err)
			}
			if after.Experience != before.Experience || after.Wallets.Gold != before.Wallets.Gold || after.Energy.Units != before.Energy.Units {
				t.Fatal("release replay changed rewards after restart")
			}
		})
	}
}
