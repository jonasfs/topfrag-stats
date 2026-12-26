package store

import (
	"context"
	"database/sql"
	"testing"
	"time"
)

func TestSteamSync(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	played := time.Date(2026, 10, 1, 20, 0, 0, 0, time.UTC)
	if err := st.SetDemoDate(ctx, id, played, DateFromInfo); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveParse(ctx, id, testResult(1, "alice")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, id); err != nil {
		t.Fatal(err)
	}
	now := played.Add(20 * 24 * time.Hour)

	// Nobody checked yet: all three are due, then none until the schedule says so.
	due, err := st.PlayersToSync(ctx, now, 10)
	if err != nil || len(due) != 3 {
		t.Fatalf("due: %v, %v", due, err)
	}
	// Baseline: carol was VAC-banned 30 days ago (before the match), bob not at all. Nothing notifies.
	notify, err := st.SaveSync(ctx, now, due,
		[]SteamProfile{{SteamID: alice, Name: "Alice on Steam", AvatarHash: "h1", AvatarURL: "https://avatars.steamstatic.com/h1_medium.jpg"}},
		[]BanState{{SteamID: alice}, {SteamID: bob}, {SteamID: carol, VAC: true, DaysSinceLastBan: 30}})
	if err != nil || len(notify) != 0 {
		t.Fatalf("baseline: %v, %v", notify, err)
	}
	if due, _ := st.PlayersToSync(ctx, now.Add(time.Minute), 10); len(due) != 0 {
		t.Errorf("due right after a check: %v", due)
	}
	if due, _ := st.PlayersToSync(ctx, now.Add(25*time.Hour), 10); len(due) != 3 {
		t.Errorf("due a day later: %v", due)
	}
	names, _ := st.CurrentNames(ctx, []int64{alice, bob})
	if names[alice] != "Alice on Steam" || names[bob] != "bob" {
		t.Errorf("names: %v", names)
	}
	rows, _, _ := st.ListMatches(ctx, MatchFilter{Perspective: alice}, SortDate, false, 0, 10)
	if len(rows) != 1 || rows[0].BannedLater {
		t.Errorf("carol's ban predates the match: %+v", rows)
	}

	// A day later bob gets a game ban, which counts at once, and carol's ban is lifted.
	later := now.Add(24 * time.Hour)
	notify, err = st.SaveSync(ctx, later, []int64{alice, bob, carol}, nil,
		[]BanState{{SteamID: alice}, {SteamID: bob, GameBans: 1}, {SteamID: carol}})
	if err != nil || len(notify) != 2 || notify[0] != (NewBan{SteamID: bob, Kind: BanGame}) || notify[1] != (NewBan{SteamID: carol, Kind: BanUnbanned, WasVAC: true}) {
		t.Fatalf("new and lifted bans: %v, %v", notify, err)
	}
	if info, _ := st.SteamInfo(ctx, bob); !info.Banned || info.VAC || len(info.History) != 1 || !info.History[0].NoticedAt.Equal(later) {
		t.Errorf("bob's game ban: %+v", info)
	}
	rows, _, _ = st.ListMatches(ctx, MatchFilter{Perspective: alice}, SortDate, false, 0, 10)
	if len(rows) != 1 || !rows[0].BannedLater {
		t.Errorf("bob was banned after the match: %+v", rows)
	}
	// The stat and its filter: bob is alice's teammate; his own ban doesn't count for him.
	stats, err := st.PlayerStats(ctx, MatchFilter{Perspective: alice})
	if err != nil || stats.Banned != 1 || stats.BannedTeammates != 1 || stats.BannedOpponents != 0 || stats.MatchesWithBanned != 1 {
		t.Errorf("alice's banned players: %+v, %v", stats, err)
	}
	if s, _ := st.PlayerStats(ctx, MatchFilter{Perspective: carol}); s.Banned != 1 || s.BannedOpponents != 1 {
		t.Errorf("carol's banned players: %+v", s)
	}
	if rows, _, _ := st.ListMatches(ctx, MatchFilter{Perspective: alice, WithBanned: true}, SortDate, false, 0, 10); len(rows) != 1 {
		t.Errorf("filter for alice: %d matches", len(rows))
	}
	if rows, _, _ := st.ListMatches(ctx, MatchFilter{Perspective: bob, WithBanned: true}, SortDate, false, 0, 10); len(rows) != 0 {
		t.Errorf("bob's own ban selected his match: %+v", rows)
	}
	if rows, _, _ := st.ListMatches(ctx, MatchFilter{Perspective: bob}, SortDate, false, 0, 10); len(rows) != 1 || rows[0].BannedLater {
		t.Errorf("bob's own ban marked his match: %+v", rows)
	}
	if s, _ := st.PlayerStats(ctx, MatchFilter{Perspective: alice, WithBanned: true}); s.Matches != 1 || s.Banned != 1 {
		t.Errorf("stats with the filter: %+v", s)
	}
	info, err := st.SteamInfo(ctx, carol)
	if err != nil || info.Banned || len(info.History) != 2 || info.History[0].Kind != BanVAC || info.History[1].Kind != BanUnbanned ||
		!info.History[0].NoticedAt.Equal(now.Add(-30*24*time.Hour)) {
		t.Errorf("carol: %+v, %v", info, err)
	}
	if info, _ := st.SteamInfo(ctx, alice); info.AvatarHash != "h1" || info.Banned {
		t.Errorf("alice: %+v", info)
	}
	// The same state again changes nothing.
	if notify, _ := st.SaveSync(ctx, later.Add(time.Hour), []int64{bob}, nil, []BanState{{SteamID: bob, GameBans: 1, DaysSinceLastBan: 30}}); len(notify) != 0 {
		t.Errorf("no change notified: %v", notify)
	}
	hits, _, _ := st.SearchPlayers(ctx, "on steam", 0, false, 0, 10)
	if len(hits) != 1 || hits[0].SteamID != alice {
		t.Errorf("search by Steam name: %+v", hits)
	}
}

// A VAC ban comes before a game ban: it keeps its date when a game ban follows, and takes over
// from an earlier one.
func TestVACFirst(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	if err := st.SaveParse(ctx, id, testResult(1, "alice")); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 1, 20, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return start.Add(time.Duration(n) * 24 * time.Hour) }
	for _, c := range []struct {
		name        string
		day         int
		b           BanState
		notified    int
		vac         bool
		since, bans int // the ban's day (-1: not banned) and the length of the history
	}{
		{"clean", 0, BanState{SteamID: alice}, 0, false, -1, 0},
		{"game ban", 1, BanState{SteamID: alice, GameBans: 1}, 1, false, 1, 1},
		{"no change", 2, BanState{SteamID: alice, GameBans: 1, DaysSinceLastBan: 1}, 0, false, 1, 1},
		{"VAC ban on top", 5, BanState{SteamID: alice, GameBans: 1, VAC: true}, 1, true, 5, 2},
		{"another game ban", 9, BanState{SteamID: alice, GameBans: 2, VAC: true}, 1, true, 5, 3},
		{"all lifted", 12, BanState{SteamID: alice}, 1, false, -1, 4},
		{"first check finds an old one", 40, BanState{SteamID: bob, GameBans: 1, DaysSinceLastBan: 30}, 0, false, 10, 1},
	} {
		notify, err := st.SaveSync(ctx, day(c.day), []int64{c.b.SteamID}, nil, []BanState{c.b})
		if err != nil {
			t.Fatal(err)
		}
		info, _ := st.SteamInfo(ctx, c.b.SteamID)
		var since sql.NullInt64
		if err := st.read.QueryRow(`SELECT banned_since FROM players WHERE steam_id = ?`, c.b.SteamID).Scan(&since); err != nil {
			t.Fatal(err)
		}
		want := sql.NullInt64{}
		if c.since >= 0 {
			want = sql.NullInt64{Int64: day(c.since).UnixMilli(), Valid: true}
		}
		if len(notify) != c.notified || info.VAC != c.vac || info.Banned != want.Valid || since != want || len(info.History) != c.bans {
			t.Errorf("%s: notified %v, %+v, since %v", c.name, notify, info, since)
		}
	}
	// The Banned tab's status line: alice and bob checked, bob last.
	if s, err := st.BanSyncStatus(ctx); err != nil || s.Players != 3 || s.Checked != 2 || !s.LastCheck.Equal(day(40)) {
		t.Errorf("status: %+v, %v", s, err)
	}
}
