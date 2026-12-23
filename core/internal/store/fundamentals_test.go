package store

import (
	"context"
	"testing"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// The fundamentals count KAST rounds per side (the header's KAST against the tier);
// a restored round doesn't count.
func TestFundamentalsKAST(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	res := testResult(1, "alice")
	for _, r := range res.Rounds {
		for _, p := range r.Players {
			p.Side = tfparserv1.Side_SIDE_CT
			if p.Team == 1 {
				p.Side = tfparserv1.Side_SIDE_T
			}
			p.Kast = p.Kills > 0 || p.Survived
		}
	}
	res.Rounds[0].Players = res.Rounds[1].Players // the restored round: same players, all KAST
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	if err := st.SaveParse(ctx, id, res); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who      int64
		ct, tk   int
		ctRounds int
	}{{alice, 1, 0, 1}, {carol, 0, 0, 0}} {
		f, err := st.PlayerFundamentals(ctx, MatchFilter{Perspective: c.who})
		if err != nil {
			t.Fatal(err)
		}
		if f.Rounds != 1 || f.Sides[0].KASTRounds != c.ct || f.Sides[1].KASTRounds != c.tk || f.Sides[0].Rounds != c.ctRounds {
			t.Errorf("%d: rounds %d, CT %+v, T %+v", c.who, f.Rounds, f.Sides[0], f.Sides[1])
		}
	}
}
