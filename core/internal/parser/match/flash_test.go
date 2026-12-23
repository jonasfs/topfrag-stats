package match

import (
	"testing"
	"time"
)

func TestFlashes(t *testing.T) {
	s := newScript(t)
	s.tick()
	s.b.RoundStart(0, s.players(), 0, 0)
	a, b := s.teamA, s.teamB
	s.b.Kill(Kill{Killer: s.p(a[1]), Victim: s.p(b[2]), Weapon: "ak47"})
	s.b.Flashed(s.p(a[0]), s.p(b[0]), 100*time.Millisecond, 30) // barely blinded: still counts
	s.b.Flashed(s.p(a[0]), s.p(b[1]), 3*time.Second, 89)
	s.b.Flashed(s.p(a[0]), s.p(b[4]), 3*time.Second, 120)          // went off behind them: ignored
	s.b.Flashed(s.p(a[0]), s.p(a[1]), time.Second, 10)             // teammate
	s.b.Flashed(s.p(a[0]), s.p(a[0]), time.Second, 10)             // self: ignored
	s.b.Flashed(s.p(a[0]), s.p(b[2]), time.Second, 10)             // dead: ignored
	s.b.Flashed(s.p(a[0]), s.p(b[3]), 0, 10)                       // not blinded
	s.b.Flashed(s.p(a[0]), Player{Side: s.sideB}, time.Second, 10) // an enemy bot counts
	s.tick()
	s.b.RoundEnd(s.sideA, EndElimination)

	got := s.player(s.b.Finish(), a[0]).Totals
	if got.EnemiesFlashed != 3 || got.TeammatesFlashed != 1 {
		t.Errorf("enemies flashed %d, teammates %d; want 3 and 1", got.EnemiesFlashed, got.TeammatesFlashed)
	}
}
