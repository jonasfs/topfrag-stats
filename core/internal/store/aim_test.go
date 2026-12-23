package store

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// TestAim: encounters saved with a parse come back as medians, per match and over matches,
// each over its own encounters; restored rounds don't count.
func TestAim(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	enc := func(placement float32, height float32, ttd time.Duration) *parsev1.AimEncounter {
		e := &parsev1.AimEncounter{SteamId: uint64(alice), EnemySteamId: 99, Weapon: "ak47", Placement: placement}
		if height >= 0 {
			e.Height = &height
		}
		if ttd >= 0 {
			e.TimeToDamage = durationpb.New(ttd)
		}
		return e
	}
	var matches []int64
	for i, encs := range [][]*parsev1.AimEncounter{
		{enc(2, 1, 300*time.Millisecond), enc(4, 2, -1), enc(60, -1, 500*time.Millisecond)},
		{enc(3, 0.5, 200*time.Millisecond)},
	} {
		res := testResult(4, "alice")
		for _, r := range res.Rounds {
			r.Signature = uint64(i+1) << 40
		}
		res.Rounds[1].AimEncounters = encs
		// The first round is a restored one: its encounter doesn't count.
		res.Rounds[0].AimEncounters = []*parsev1.AimEncounter{enc(80, -1, time.Second)}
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
	same := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 || (math.IsNaN(a) && math.IsNaN(b)) }
	check := func(name string, got, want Aim) {
		if got.Encounters != want.Encounters || got.HeightEncounters != want.HeightEncounters || got.DamageEncounters != want.DamageEncounters ||
			!same(got.Placement, want.Placement) || !same(got.Height, want.Height) || !same(got.TimeToDamage, want.TimeToDamage) {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}
	d, err := st.Match(ctx, matches[0], alice)
	if err != nil {
		t.Fatal(err)
	}
	check("match", d.Aim[alice], Aim{Encounters: 3, Placement: 4, HeightEncounters: 2, Height: 1.5, DamageEncounters: 2, TimeToDamage: 400})
	a, err := st.PlayerAim(ctx, MatchFilter{Perspective: alice})
	if err != nil {
		t.Fatal(err)
	}
	check("both matches", a, Aim{Encounters: 4, Placement: 3.5, HeightEncounters: 3, Height: 1, DamageEncounters: 3, TimeToDamage: 300})
	f, err := st.PlayerFundamentals(ctx, MatchFilter{Perspective: alice})
	if err != nil {
		t.Fatal(err)
	}
	check("fundamentals", f.Aim, a)
	none, err := st.PlayerAim(ctx, MatchFilter{Perspective: 12345})
	if err != nil {
		t.Fatal(err)
	}
	check("nobody", none, noAim())
}
