package store

import (
	"context"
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

	// A day later bob gets a game ban: it may be a cooldown, so nothing shows yet; carol's ban is
	// lifted.
	noticed := now.Add(24 * time.Hour)
	notify, err = st.SaveSync(ctx, noticed, []int64{alice, bob, carol}, nil,
		[]BanState{{SteamID: alice}, {SteamID: bob, GameBans: 1}, {SteamID: carol}})
	if err != nil || len(notify) != 0 {
		t.Fatalf("game ban, first day: %v, %v", notify, err)
	}
	if info, _ := st.SteamInfo(ctx, bob); info.Banned || len(info.History) != 0 {
		t.Errorf("bob's game ban shows on its first day: %+v", info)
	}
	// Once it has outlasted any cooldown it notifies and marks the match, dated when noticed.
	later := noticed.Add(30 * 24 * time.Hour)
	notify, err = st.SaveSync(ctx, later, []int64{bob}, nil, []BanState{{SteamID: bob, GameBans: 1, DaysSinceLastBan: 30}})
	if info, _ := st.SteamInfo(ctx, bob); !info.Banned || len(info.History) != 1 || !info.History[0].NoticedAt.Equal(noticed) {
		t.Errorf("bob's lasting game ban: %+v", info)
	}
	if err != nil || len(notify) != 1 || notify[0] != (NewBan{SteamID: bob, Kind: BanGame}) {
		t.Fatalf("new ban: %v, %v", notify, err)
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

// Steam reports competitive cooldowns as game bans: they never show, notify or enter the
// history; a ban that lasts does.
func TestGameBanWaits(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	if err := st.SaveParse(ctx, id, testResult(1, "alice")); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 1, 20, 0, 0, 0, time.UTC)
	// check syncs a player on a day and says how many bans notified, if they show as banned, and
	// the length of their ban history.
	check := func(day int, b BanState) [3]int {
		t.Helper()
		notify, err := st.SaveSync(ctx, start.Add(time.Duration(day)*24*time.Hour), []int64{b.SteamID}, nil, []BanState{b})
		if err != nil {
			t.Fatal(err)
		}
		info, err := st.SteamInfo(ctx, b.SteamID)
		if err != nil {
			t.Fatal(err)
		}
		return [3]int{len(notify), map[bool]int{true: 1}[info.Banned], len(info.History)}
	}
	for _, c := range []struct {
		name string
		day  int
		b    BanState
		want [3]int
	}{
		{"clean", 0, BanState{SteamID: alice}, [3]int{}},
		{"cooldown", 1, BanState{SteamID: alice, GameBans: 1}, [3]int{}},
		{"cooldown over", 8, BanState{SteamID: alice}, [3]int{}},
		{"second cooldown", 20, BanState{SteamID: alice, GameBans: 1}, [3]int{}},
		{"a third in its place", 35, BanState{SteamID: alice, GameBans: 1, DaysSinceLastBan: 1}, [3]int{}},
		{"not 30 days yet", 60, BanState{SteamID: alice, GameBans: 1, DaysSinceLastBan: 26}, [3]int{}},
		{"lasted", 64, BanState{SteamID: alice, GameBans: 1, DaysSinceLastBan: 30}, [3]int{1, 1, 1}},
		{"cooldown on top", 70, BanState{SteamID: alice, GameBans: 2}, [3]int{0, 1, 1}},
		{"cooldown on top over", 80, BanState{SteamID: alice, GameBans: 1, DaysSinceLastBan: 46}, [3]int{0, 1, 1}},
		{"unbanned", 90, BanState{SteamID: alice}, [3]int{0, 0, 2}},

		{"first check, recent", 0, BanState{SteamID: bob, GameBans: 1, DaysSinceLastBan: 5}, [3]int{}},
		{"first check's lasted: silent", 25, BanState{SteamID: bob, GameBans: 1, DaysSinceLastBan: 30}, [3]int{0, 1, 1}},

		{"first check, old", 0, BanState{SteamID: carol, GameBans: 1, DaysSinceLastBan: 400}, [3]int{0, 1, 1}},
		{"VAC ban at once", 1, BanState{SteamID: carol, VAC: true, GameBans: 1}, [3]int{1, 1, 2}},
	} {
		if got := check(c.day, c.b); got != c.want {
			t.Errorf("%s: notified, banned, history = %v, want %v", c.name, got, c.want)
		}
	}
	// The Banned tab's status line: everyone checked, alice's last on day 90; then a cooldown waits.
	check(91, BanState{SteamID: carol, VAC: true, GameBans: 2})
	if s, err := st.BanSyncStatus(ctx); err != nil || s.Players != 3 || s.Checked != 3 || s.WaitingGameBans != 1 ||
		!s.LastCheck.Equal(start.Add(91*24*time.Hour)) {
		t.Errorf("status: %+v, %v", s, err)
	}
}
