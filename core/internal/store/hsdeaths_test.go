package store

import (
	"context"
	"testing"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// TestHSDeaths: only deaths to an enemy's gun in counted rounds count; the share is per match and
// over matches.
func TestHSDeaths(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	res := testResult(3, "alice")
	kill := func(index int32, killer uint64, weapon string, hs, teamKill bool) *parsev1.Kill {
		return &parsev1.Kill{Round: 1, RoundIndex: index, KillerSteamId: killer, VictimSteamId: carol, Weapon: weapon, Headshot: hs, TeamKill: teamKill}
	}
	res.Kills = []*parsev1.Kill{
		kill(1, alice, "ak47", true, false),     // counts, a headshot
		kill(1, alice, "awp", false, false),     // counts
		kill(1, alice, "knife", false, false),   // not a gun
		kill(1, bob, "hegrenade", false, false), // not a gun
		kill(1, 0, "world", false, false),       // a fall
		kill(1, bob, "glock", true, true),       // a team kill
		kill(1, carol, "deagle", true, false),   // her own
		kill(0, alice, "ak47", true, false),     // in the restored round
	}
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	if err := st.SaveParse(ctx, id, res); err != nil {
		t.Fatal(err)
	}
	m, err := st.Group(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	d, err := st.Match(ctx, m, carol)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range d.Players {
		v := p.HSDeathsPct()
		switch p.SteamID {
		case carol:
			if p.GunDeaths != 2 || p.HSDeaths != 1 || v == nil || *v != 50 {
				t.Errorf("carol: %d gun deaths, %d headshots, %v", p.GunDeaths, p.HSDeaths, v)
			}
		case alice:
			if v != nil {
				t.Errorf("alice never died: %v", *v)
			}
		}
	}
	s, err := st.PlayerStats(ctx, MatchFilter{Perspective: carol})
	if err != nil {
		t.Fatal(err)
	}
	if v := s.Totals.HSDeathsPct(); v == nil || *v != 50 {
		t.Errorf("carol over her matches: %v", v)
	}
}
