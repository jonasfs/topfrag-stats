package store

import (
	"context"
	"fmt"
	"testing"
)

// TestCounterStrafing: the shots and bad shots saved with a parse come back as a percentage, per
// match and summed over matches; a demo parsed before version 3 has none.
func TestCounterStrafing(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	var matches []int64
	for i, shots := range []int32{4, 0, 6} {
		res := testResult(4, "alice")
		for _, r := range res.Rounds {
			r.Signature = uint64(i+1) << 40
		}
		res.Players[0].Totals.Shots = shots
		res.Players[0].Totals.BadShots = map[int32]int32{4: 1, 6: 1}[shots]
		id, _, _ := st.AddDemo(ctx, []byte(fmt.Sprint("demo", i)))
		if err := st.SaveParse(ctx, id, res); err != nil {
			t.Fatal(err)
		}
		m, err := st.Group(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		matches = append(matches, m)
	}
	// The second demo as if parsed before version 3: NULL columns.
	if _, err := st.write.Exec(`UPDATE demo_players SET shots = NULL, bad_shots = NULL WHERE demo_id =
		(SELECT primary_demo FROM matches WHERE id = ?)`, matches[1]); err != nil {
		t.Fatal(err)
	}
	pct := func(v *float64) string {
		if v == nil {
			return "none"
		}
		return fmt.Sprintf("%.1f", *v)
	}
	for i, want := range []string{"75.0", "none", "83.3"} {
		d, err := st.Match(ctx, matches[i], alice)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range d.Players {
			if p.SteamID == alice {
				if got := pct(p.CounterStrafing()); got != want {
					t.Errorf("match %d: %s, want %s", i, got, want)
				}
			}
		}
	}
	s, err := st.PlayerStats(ctx, MatchFilter{Perspective: alice})
	if err != nil {
		t.Fatal(err)
	}
	// 10 shots, 2 bad: weighted by shots, not an average of the matches' percentages.
	if got := pct(s.Totals.CounterStrafing()); got != "80.0" {
		t.Errorf("over the matches: %s, want 80.0", got)
	}
	// bob has no shots at all: no percentage, not 100.
	s, _ = st.PlayerStats(ctx, MatchFilter{Perspective: bob})
	if got := pct(s.Totals.CounterStrafing()); got != "none" {
		t.Errorf("bob: %s, want none", got)
	}
}
