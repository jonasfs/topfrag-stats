package match

import "testing"

func TestOpeningDuel(t *testing.T) {
	s := newScript(t)
	s.tick()
	s.b.RoundStart(0, s.players(), 0, 0)
	a, b := s.teamA, s.teamB
	s.b.Kill(Kill{Killer: s.p(a[0]), Victim: s.p(a[1])}) // team kill: doesn't open the round
	s.b.Kill(Kill{Killer: s.p(b[0]), Victim: s.p(b[0])}) // suicide
	s.b.Kill(Kill{Killer: Player{}, Victim: s.p(b[1])})  // fall damage
	s.b.Kill(Kill{Killer: s.p(b[2]), Victim: s.p(a[2])}) // the opening duel
	s.b.Kill(Kill{Killer: s.p(a[3]), Victim: s.p(b[2])})
	s.tick()
	s.b.RoundEnd(s.sideA, EndElimination)

	res := s.b.Finish()
	for i, k := range res.Rounds[0].Kills {
		if k.Opening != (i == 3) {
			t.Errorf("kill %d: opening %v", i, k.Opening)
		}
	}
	if got := s.player(res, b[2]).Totals; got.OpeningKills != 1 || got.OpeningDeaths != 0 {
		t.Errorf("killer: %d opening kills, %d deaths; want 1, 0", got.OpeningKills, got.OpeningDeaths)
	}
	if got := s.player(res, a[2]).Totals; got.OpeningKills != 0 || got.OpeningDeaths != 1 {
		t.Errorf("victim: %d opening kills, %d deaths; want 0, 1", got.OpeningKills, got.OpeningDeaths)
	}
	if got := s.player(res, a[0]).Totals; got.OpeningKills != 0 {
		t.Errorf("team killer has %d opening kills", got.OpeningKills)
	}
}
