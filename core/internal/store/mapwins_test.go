package store

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// TestMapWinRecord: the pool follows recent Premier matches, the wins are the newest n with a map,
// and the rating check looks at Premier ratings only, not skill groups.
func TestMapWinRecord(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	day := func(n int) time.Time { return time.Date(2026, 11, n, 20, 0, 0, 0, time.UTC) }
	i := 0
	add := func(mapName string, at time.Time, mode tfparserv1.GameMode, aliceWins, rated bool) {
		t.Helper()
		i++
		res := testResult(1, "alice")
		res.Map, res.Mode = mapName, mode
		for _, r := range res.Rounds {
			r.Signature = uint64(i+1) << 40 // a different match each time
		}
		if !aliceWins { // alice is on team 0
			res.Teams[0].Score, res.Teams[1].Score = 0, 1
		}
		if rated {
			res.Players[0].Rank = &tfparserv1.Rank{Kind: &tfparserv1.Rank_Premier{Premier: &tfparserv1.PremierRating{Rating: 12345}}}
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
	}
	premier, comp := tfparserv1.GameMode_GAME_MODE_PREMIER, tfparserv1.GameMode_GAME_MODE_COMPETITIVE
	add("de_overpass", day(1), premier, true, false) // before the window
	add("de_mirage", day(10), premier, true, false)
	add("de_mirage", day(11), premier, false, true)
	add("de_inferno", day(12), premier, true, false)
	add("de_train", day(13), comp, true, false) // not Premier: not in the pool; alice has a skill group
	add("de_nuke", day(14), premier, true, false)

	pool, err := st.PremierMapPool(ctx, day(5), 3)
	if err != nil || !slices.Equal(pool, []string{"de_inferno", "de_mirage", "de_nuke"}) {
		t.Errorf("pool of 3: %v, %v", pool, err)
	}
	// Fewer recent maps than asked for: the older ones fill in.
	if pool, _ := st.PremierMapPool(ctx, day(5), 7); !slices.Equal(pool, []string{"de_inferno", "de_mirage", "de_nuke", "de_overpass"}) {
		t.Errorf("pool of 7: %v", pool)
	}

	season := MatchFilter{Perspective: alice, From: day(5), Modes: []int32{int32(premier)}}
	wins, err := st.RecentWinMaps(ctx, season, 2)
	if err != nil || !slices.Equal(wins, []string{"de_nuke", "de_inferno"}) {
		t.Errorf("2 recent wins: %v, %v", wins, err)
	}
	if wins, _ := st.RecentWinMaps(ctx, season, 10); !slices.Equal(wins, []string{"de_nuke", "de_inferno", "de_mirage"}) {
		t.Errorf("all season wins: %v", wins)
	}
	if _, err := st.RecentWinMaps(ctx, MatchFilter{}, 10); err == nil {
		t.Error("no perspective: no error")
	}

	if ok, err := st.HasPremierRating(ctx, season); !ok || err != nil {
		t.Errorf("rated this season: %v, %v", ok, err)
	}
	// From day 12 on, alice's only rank is the Competitive match's skill group: no Premier rating.
	if ok, _ := st.HasPremierRating(ctx, MatchFilter{Perspective: alice, From: day(12)}); ok {
		t.Error("rated after day 12")
	}
}
