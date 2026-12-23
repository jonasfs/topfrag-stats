package match

import "testing"

func TestMultiKills(t *testing.T) {
	s := newScript(t)
	a, b := s.teamA, s.teamB
	play := func(roundsPlayed int, kills int, teamKill bool) {
		s.tick()
		s.b.RoundStart(roundsPlayed, s.players(), 0, 0)
		for _, v := range b[:kills] {
			s.b.Kill(Kill{Killer: s.p(a[0]), Victim: s.p(v), Weapon: "ak47"})
		}
		if teamKill {
			s.b.Kill(Kill{Killer: s.p(a[0]), Victim: s.p(a[1]), Weapon: "ak47"})
		}
		s.tick()
		s.b.RoundEnd(s.sideA, EndElimination)
	}
	play(0, 1, false)
	play(1, 2, true) // the team kill doesn't make it a 3K
	play(2, 5, false)
	play(3, 0, false)
	play(4, 2, false)

	got := s.player(s.b.Finish(), a[0]).Totals.MultiKills
	if want := [5]int{1, 2, 0, 0, 1}; got != want {
		t.Errorf("multi-kills = %v, want %v", got, want)
	}
}
