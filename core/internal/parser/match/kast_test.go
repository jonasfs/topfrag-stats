package match

import (
	"testing"
	"time"
)

func TestKAST(t *testing.T) {
	s := newScript(t)
	s.tick()
	s.b.RoundStart(0, s.players(), 0, 0)
	a, b := s.teamA, s.teamB
	kill := func(after time.Duration, killer, victim uint64) {
		s.now += after
		s.b.SetTime(s.now)
		s.b.Kill(Kill{Killer: s.p(killer), Victim: s.p(victim), Weapon: "ak47"})
	}
	kill(time.Second, a[0], b[0])   // b0 dies...
	kill(2*time.Second, b[1], a[0]) // ...and is traded 2 s later; a0 has a kill anyway
	kill(time.Second, b[2], a[1])   // a1 dies...
	kill(6*time.Second, a[2], b[2]) // ...and is avenged too late (b2 still has a kill)
	s.b.Kill(Kill{Killer: s.p(b[3]), Victim: s.p(a[3]), Assister: s.p(b[4]), Weapon: "ak47"})
	s.tick()
	s.b.RoundEnd(s.sideB, EndElimination)

	res := s.b.Finish()
	want := map[uint64]bool{
		a[0]: true, a[1]: false, a[2]: true, a[3]: false, a[4]: true, // a4 survived
		b[0]: true, b[1]: true, b[2]: true, b[3]: true, b[4]: true, // b4 assisted
	}
	for _, rp := range res.Rounds[0].Players {
		if rp.KAST != want[rp.SteamID] {
			t.Errorf("player %d: KAST %v, want %v", rp.SteamID, rp.KAST, want[rp.SteamID])
		}
	}
	if got := s.player(res, b[0]).Totals.KASTRounds; got != 1 {
		t.Errorf("traded player's KAST rounds = %d, want 1", got)
	}
}
