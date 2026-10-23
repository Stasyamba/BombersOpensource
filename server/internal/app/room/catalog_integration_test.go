//go:build integration

package room

import (
	"context"
	"fmt"
	application "github.com/Stasyamba/BombersOpensource/server/internal/app"
	"github.com/Stasyamba/BombersOpensource/server/internal/app/session"
	"github.com/Stasyamba/BombersOpensource/server/internal/botbehavior"
	"github.com/Stasyamba/BombersOpensource/server/internal/botcontrol"
	"github.com/Stasyamba/BombersOpensource/server/internal/storage/quicksearch"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestOrdinaryCatalogHistoryAndRoomProtection(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	r, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	c, err := botbehavior.LoadOrdinaryCatalog("../../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	bots, err := r.sessions.ProvisionBots(ctx, 24)
	if err != nil {
		t.Fatal(err)
	}
	dispatch := captureBotDispatcher{assignments: make(chan botcontrol.Assignment, 64)}
	r.mu.Lock()
	r.botCatalog = c
	r.botProfiles = bots
	r.bots = dispatch
	r.quickAttempts = quicksearch.New(r.pool)
	r.quickPolicy.FirstBotDelay = 100 * time.Millisecond
	r.quickPolicy.NextBotInterval = 100 * time.Millisecond
	r.quickPolicy.FallbackWait = 20 * time.Second
	r.mu.Unlock()
	reader := r.profileReader.(interface {
		QuickStarts(context.Context, string) (int, bool, error)
	})
	login := func(name string) session.LoginResult {
		t.Helper()
		p, err := r.sessions.Login(ctx, session.LoginRequest{Nickname: name})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	seed := func(p session.LoginResult, n int, kind string) {
		t.Helper()
		for i := 0; i < n; i++ {
			match := uuid.NewString()
			_, err := db.conn.Exec(ctx, `INSERT INTO matches(id,room_id,owner_generation,content_release_id,random_seed,state,started_at,ended_at,room_kind) SELECT $1,$2,$3,id,decode('000102030405060708090a0b0c0d0e0f','hex'),'canceled',now(),now(),$4 FROM content_releases LIMIT 1`, match, uuid.NewString(), r.owner.Snapshot().Generation, kind)
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.conn.Exec(ctx, `INSERT INTO match_participants(match_id,profile_id,state,ready_revision,entry_energy,awarded_xp) VALUES($1,$2,'left',0,3,0)`, match, p.Profile.ID)
			if err != nil {
				t.Fatal(err)
			}
			if kind == "quick" {
				for dup := 0; dup < 2; dup++ {
					_, err = db.conn.Exec(ctx, `INSERT INTO quick_search_attempts(profile_id,search_id,owner_generation,status,started_at,updated_at,match_id,playing_at) VALUES($1,$2,$3,'cancelled',now(),now(),$4,now())`, p.Profile.ID, uuid.NewString(), r.owner.Snapshot().Generation, match)
					if err != nil {
						t.Fatal(err)
					}
				}
			}
		}
	}
	newbie := login("Catalog Four")
	seed(newbie, 4, "quick")
	veteran := login("Catalog Five")
	seed(veteran, 5, "quick")
	unknown := login("Catalog Unknown")
	seed(unknown, 1, "unknown")
	fresh := login("Catalog Zero")
	for _, tc := range []struct {
		p     session.LoginResult
		n     int
		known bool
	}{{newbie, 4, true}, {veteran, 5, true}, {unknown, 0, false}, {fresh, 0, true}} {
		n, k, err := reader.QuickStarts(ctx, tc.p.Profile.ID)
		if err != nil || n != tc.n || k != tc.known {
			t.Fatal(n, k, err)
		}
	}
	start := func(p session.LoginResult) string {
		t.Helper()
		id := uuid.NewString()
		if err := r.StartQuick(ctx, p.Token, application.QuickCommand{SearchID: id, LocationCode: "fields"}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	first := start(newbie)
	start(veteran)
	start(unknown)
	start(fresh)
	r.mu.Lock()
	np := r.quickByProfile[newbie.Profile.ID]
	vp := r.quickByProfile[veteran.Profile.ID]
	up := r.quickByProfile[unknown.Profile.ID]
	fp := r.quickByProfile[fresh.Profile.ID]
	if !np.protected || vp.protected || up.protected || !fp.protected || np.roomID == vp.roomID || fp.roomID != np.roomID {
		r.mu.Unlock()
		t.Fatal("protected/ordinary mixing")
	}
	r.mu.Unlock()
	if err := r.CancelQuick(ctx, newbie.Token, first); err != nil {
		t.Fatal(err)
	}
	start(newbie)
	r.mu.Lock()
	if !r.quickByProfile[newbie.Profile.ID].protected {
		t.Fatal("cancel consumed protection")
	}
	r.mu.Unlock()
	seen := map[string]bool{}
	deadline := time.After(7 * time.Second)
	for len(seen) < 2 {
		select {
		case job := <-dispatch.assignments:
			if job.Catalog == nil {
				t.Fatal("missing model")
			}
			r.mu.Lock()
			qr := r.quickRooms[job.RoomID]
			protected := qr != nil && qr.protected
			r.mu.Unlock()
			if protected && job.Catalog.ModelID != botbehavior.CanonicalBasicUtilityID {
				t.Fatal("protected nonbasic")
			}
			if _, err := c.Resolve(*job.Catalog); err != nil {
				t.Fatal(err)
			}
			if _, err := r.AdmitBotCatalog(ctx, job.ID, job.Ticket, nil); err == nil {
				t.Fatal("missing mode admitted")
			}
			bad := *job.Catalog
			bad.LiveFacts += "x"
			if _, err := r.AdmitBotCatalog(ctx, job.ID, job.Ticket, &bad); err == nil {
				t.Fatal("mismatch admitted")
			}
			seen[fmt.Sprint(protected)] = true
		case <-deadline:
			t.Fatal("protected/ordinary assignments missing")
		}
	}
	// Cancellation, terminal update and owner recovery preserve the durable start links.
	store := quicksearch.New(r.pool)
	if err := store.Recover(ctx, r.owner.Snapshot().Generation+1, time.Now()); err != nil {
		t.Fatal(err)
	}
	n, k, err := reader.QuickStarts(ctx, newbie.Profile.ID)
	if err != nil || n != 4 || !k {
		t.Fatal("history lost", n, k, err)
	}
}

func TestOrdinaryPrestartCancelDoesNotInheritOtherPlayersStart(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	db := newGearDatabase(t, ctx)
	r, err := newRuntimeFixture(ctx, db.url, "../../../..")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	c, err := botbehavior.LoadOrdinaryCatalog("../../../../content/bot-models/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.botCatalog = c
	r.quickAttempts = quicksearch.New(r.pool)
	r.quickPolicy.FallbackWait = 300 * time.Millisecond
	r.mu.Unlock()
	var people []session.LoginResult
	var searches []string
	for i := 0; i < 3; i++ {
		p, err := r.sessions.Login(ctx, session.LoginRequest{Nickname: fmt.Sprintf("Cancel History %d", i)})
		if err != nil {
			t.Fatal(err)
		}
		id := uuid.NewString()
		if err := r.StartQuick(ctx, p.Token, application.QuickCommand{SearchID: id, LocationCode: "fields"}); err != nil {
			t.Fatal(err)
		}
		people = append(people, p)
		searches = append(searches, id)
	}
	if err := r.CancelQuick(ctx, people[0].Token, searches[0]); err != nil {
		t.Fatal(err)
	}
	reader := r.profileReader.(interface {
		QuickStarts(context.Context, string) (int, bool, error)
	})
	for {
		n, _, err := reader.QuickStarts(ctx, people[1].Profile.ID)
		if err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("remaining pair never began")
		case <-time.After(50 * time.Millisecond):
		}
	}
	n, known, err := reader.QuickStarts(ctx, people[0].Profile.ID)
	if err != nil || n != 0 || !known {
		t.Fatal("prestart cancel inherited later start", n, known, err)
	}
	// Nonstarter durable progress cannot be interpreted as proven novelty.
	for _, query := range []string{
		`UPDATE profile_characters SET color_code='azure' WHERE profile_id=$1`,
		`UPDATE profile_characters SET color_code='default' WHERE profile_id=$1`,
	} {
		if _, err := db.conn.Exec(ctx, query, people[0].Profile.ID); err != nil {
			t.Fatal(err)
		}
		_, k, err := reader.QuickStarts(ctx, people[0].Profile.ID)
		if err != nil {
			t.Fatal(err)
		}
		if query == `UPDATE profile_characters SET color_code='azure' WHERE profile_id=$1` && k {
			t.Fatal("colored veteran treated as new")
		}
	}
	_, err = db.conn.Exec(ctx, `INSERT INTO profile_characters(profile_id,character_code,acquired_operation_id,acquired_at) SELECT $1,'zombie',acquired_operation_id,now() FROM profile_characters WHERE profile_id=$1 AND character_code='joe'`, people[0].Profile.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, known, err = reader.QuickStarts(ctx, people[0].Profile.ID)
	if err != nil || known {
		t.Fatal("hero purchase treated as proven novelty", known, err)
	}
}
