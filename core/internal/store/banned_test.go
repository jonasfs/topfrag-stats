package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestBannedPlayers: three demos, the third without alice. Bans before a demo don't count, alice's
// own ban is left out, and a demo she isn't in counts unless a filter is from her side.
func TestBannedPlayers(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	const dave = 76561198000000099
	day := func(n int) time.Time { return time.Date(2026, 11, n, 20, 0, 0, 0, time.UTC) }
	var matches []int64
	add := func(i int, at time.Time, withoutAlice bool) {
		t.Helper()
		res := testResult(1, "alice")
		for _, r := range res.Rounds {
			r.Signature = uint64(i+1) << 40 // a different match each time
		}
		if withoutAlice {
			res.Players[0].SteamId, res.Players[0].Name = dave, "dave"
			for _, r := range res.Rounds {
				for _, p := range r.Players {
					if p.SteamId == alice {
						p.SteamId = dave
					}
				}
			}
		}
		id, _, _ := st.AddDemo(ctx, []byte(fmt.Sprint("demo", i)))
		if err := st.SaveParse(ctx, id, res); err != nil {
			t.Fatal(err)
		}
		m, err := st.Group(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.write.Exec(`UPDATE matches SET played_at = ? WHERE id = ?`, at.UnixMilli(), m); err != nil {
			t.Fatal(err)
		}
		matches = append(matches, m)
	}
	add(0, day(1), false)
	add(1, day(5), false)
	add(2, day(7), true)
	ban := func(id int64, at time.Time, vac bool) {
		t.Helper()
		if _, err := st.write.Exec(`UPDATE players SET banned_since = ?, vac_banned = ?, game_bans = ? WHERE steam_id = ?`,
			at.UnixMilli(), vac, map[bool]int{true: 0, false: 1}[vac], id); err != nil {
			t.Fatal(err)
		}
	}
	ban(bob, day(6), true)    // after demos 1 and 2, before 3
	ban(carol, day(3), false) // after demo 1 only
	ban(dave, day(10), true)  // in a demo without alice
	ban(alice, day(20), true) // her own: left out

	list := func(f MatchFilter) string {
		t.Helper()
		got, err := st.BannedPlayers(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		s := ""
		for _, p := range got {
			s += fmt.Sprintf("%s vac=%v n=%d last=%d only=%v; ", p.Name, p.VAC, p.Matches, p.LastSeen.Day(), p.OnlyMatch != 0)
		}
		return s
	}
	if got, want := list(MatchFilter{Perspective: alice}),
		"dave vac=true n=1 last=7 only=true; bob vac=true n=2 last=5 only=false; carol vac=false n=1 last=1 only=true; "; got != want {
		t.Errorf("library:\n got %s\nwant %s", got, want)
	}
	got, _ := st.BannedPlayers(ctx, MatchFilter{Perspective: alice})
	if got[0].OnlyMatch != matches[2] || got[2].OnlyMatch != matches[0] || !got[0].BannedAt.Equal(day(10)) {
		t.Errorf("rows: %+v", got)
	}

	// From her side: only her matches, so dave is gone.
	if got, want := list(MatchFilter{Perspective: alice, Against: []int64{carol}}),
		"bob vac=true n=2 last=5 only=false; carol vac=false n=1 last=1 only=true; "; got != want {
		t.Errorf("against carol:\n got %s\nwant %s", got, want)
	}
	// A period is when they were banned, whenever the demos are from: carol was on day 3, bob on
	// day 6 (with a demo from day 1 too).
	if got, want := list(MatchFilter{Perspective: alice, From: day(4), To: day(10)}),
		"bob vac=true n=2 last=5 only=false; "; got != want {
		t.Errorf("banned on days 4 to 9:\n got %s\nwant %s", got, want)
	}
	if got := list(MatchFilter{Perspective: alice, Demos: DemosExpired}); got != "" {
		t.Errorf("expired demos: %s", got)
	}

	// Unbanned: bob after a VAC and a game ban, carol twice (the last counts), dave banned again
	// since. Only demos before the ban count, as for current bans.
	if _, err := st.write.Exec(`UPDATE players SET banned_since = NULL, vac_banned = 0, game_bans = 0 WHERE steam_id IN (?, ?)`, bob, carol); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id        int64
		kind, day int
	}{{bob, BanVAC, 6}, {bob, BanGame, 8}, {bob, BanUnbanned, 12},
		{carol, BanVAC, 2}, {carol, BanUnbanned, 3}, {carol, BanGame, 6}, {carol, BanUnbanned, 14},
		{dave, BanGame, 8}, {dave, BanUnbanned, 9}, {dave, BanVAC, 10}} {
		if _, err := st.write.Exec(`INSERT INTO ban_changes VALUES (?, ?, ?, 0)`, c.id, c.kind, day(c.day).UnixMilli()); err != nil {
			t.Fatal(err)
		}
	}
	un, err := st.UnbannedPlayers(ctx, MatchFilter{Perspective: alice})
	if err != nil || len(un) != 2 || un[0].SteamID != carol || un[0].VAC || !un[0].BannedAt.Equal(day(6)) || !un[0].UnbannedAt.Equal(day(14)) || un[0].Matches != 2 ||
		un[1].SteamID != bob || !un[1].VAC || !un[1].BannedAt.Equal(day(6)) || !un[1].UnbannedAt.Equal(day(12)) || un[1].Matches != 2 {
		t.Errorf("unbanned: %+v, %v", un, err)
	}
	if got, want := list(MatchFilter{Perspective: alice}), "dave vac=true n=1 last=7 only=true; "; got != want {
		t.Errorf("still banned:\n got %s\nwant %s", got, want)
	}

	// The notification's target: dave is in one match, bob in three.
	if id, err := st.OnlyMatch(ctx, dave); err != nil || id != matches[2] {
		t.Errorf("dave's only match: %d, %v", id, err)
	}
	if id, err := st.OnlyMatch(ctx, bob); err != nil || id != 0 {
		t.Errorf("bob's only match: %d, %v", id, err)
	}
}
