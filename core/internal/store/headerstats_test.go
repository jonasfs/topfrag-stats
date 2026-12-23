package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// TestPlayerStatsClutchesRatings: clutches add up over the matches, and the Premier ratings come
// oldest first with their changes, without the other ladders' ranks.
func TestPlayerStatsClutchesRatings(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	day := func(d int) time.Time { return time.Date(2026, 8, d, 20, 0, 0, 0, time.UTC) }
	add := func(i int, at time.Time, rank *tfparserv1.Rank) {
		res := testResult(3, "alice")
		for _, r := range res.Rounds {
			r.Signature = uint64(i+1) << 40 // a different match each time
		}
		res.Players[0].Totals.Clutches, res.Players[0].Totals.ClutchesWon = 3, 1
		res.Players[0].Totals.OpeningKills, res.Players[0].Totals.OpeningDeaths = 2, 1
		res.Players[0].Rank = rank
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
	premier := func(rating int32, change *int32) *tfparserv1.Rank {
		return &tfparserv1.Rank{Kind: &tfparserv1.Rank_Premier{Premier: &tfparserv1.PremierRating{Rating: rating, Change: change}}}
	}
	up := int32(250)
	add(0, day(3), premier(15250, &up))
	add(1, day(1), premier(15000, nil))
	add(2, day(2), &tfparserv1.Rank{Kind: &tfparserv1.Rank_SkillGroup{SkillGroup: &tfparserv1.SkillGroup{
		Ladder: tfparserv1.SkillGroup_LADDER_COMPETITIVE, Level: 12}}})
	s, err := st.PlayerStats(ctx, MatchFilter{Perspective: alice})
	if err != nil {
		t.Fatal(err)
	}
	if s.Totals.Clutches != 9 || s.Totals.ClutchesWon != 3 {
		t.Errorf("clutches %d won %d, want 9 and 3", s.Totals.Clutches, s.Totals.ClutchesWon)
	}
	if s.Totals.OpeningKills != 6 || s.Totals.OpeningDeaths != 3 {
		t.Errorf("opening duels %d-%d, want 6-3", s.Totals.OpeningKills, s.Totals.OpeningDeaths)
	}
	r := s.Ratings
	if len(r) != 2 || r[0].Rating != 15000 || r[0].Change.Valid || r[1].Rating != 15250 || r[1].Change.Int32 != 250 ||
		!r[0].PlayedAt.Equal(day(1)) || r[0].MatchID == 0 || r[0].MatchID == r[1].MatchID || r[0].Map == "" {
		t.Errorf("ratings: %+v", r)
	}
	// Only the Premier match with its change counts on the map.
	if m, err := st.MapStats(ctx, MatchFilter{Perspective: alice}); err != nil || len(m) != 1 || m[0].RatingChange != 250 || m[0].RatingChanges != 1 {
		t.Errorf("rating change per map: %+v, %v", m, err)
	}
	if b, err := st.RatingBefore(ctx, alice, day(3)); err != nil || b == nil || b.Rating != 15000 || !b.PlayedAt.Equal(day(1)) {
		t.Errorf("rating before the 3rd: %+v, %v", b, err)
	}
	if n, err := st.RatedBetween(ctx, alice, day(1), day(3)); err != nil || n != 2 {
		t.Errorf("rated from the 1st to the 3rd: %d, %v, want 2", n, err)
	}
	if n, err := st.RatedBetween(ctx, alice, day(1), day(2)); err != nil || n != 1 {
		t.Errorf("rated from the 1st to the 2nd: %d, %v, want 1", n, err)
	}
	if b, err := st.RatingBefore(ctx, alice, day(1)); err != nil || b != nil {
		t.Errorf("rating before the 1st: %+v, %v, want none", b, err)
	}
}
