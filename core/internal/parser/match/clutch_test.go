package match

import "testing"

func TestClutches(t *testing.T) {
	s := newScript(t)
	s.tick()
	s.b.RoundStart(0, s.players(), 0, 0)
	a, b := s.teamA, s.teamB
	alive := map[uint64]bool{}
	for _, id := range append(append([]uint64{}, a...), b...) {
		alive[id] = true
	}
	kill := func(killer, victim uint64) {
		delete(alive, victim)
		k := Kill{Killer: s.p(killer), Victim: s.p(victim), Weapon: "ak47"}
		for id := range alive {
			k.Alive = append(k.Alive, s.p(id))
		}
		s.b.Kill(k)
	}
	// b0 dies first, then team B kills four of A: a4 is left 1v4, kills two, then dies, but the
	// bomb a4 planted explodes.
	kill(a[0], b[0])
	for _, v := range a[:4] {
		kill(b[1], v)
	}
	kill(a[4], b[1]) // 1v3 now: still the same clutch
	kill(a[4], b[2]) // 1v2
	kill(b[3], a[4])
	s.tick()
	s.b.RoundEnd(s.sideA, EndBombExploded)

	res := s.b.Finish()
	cs := res.Rounds[0].Clutches
	if len(cs) != 1 || cs[0].SteamID != a[4] || cs[0].Versus != 4 || !cs[0].Won {
		t.Fatalf("clutches = %+v, want a4 winning a 1v4", cs)
	}
	if got := s.player(res, a[4]).Totals; got.Clutches != 1 || got.ClutchesWon != 1 {
		t.Errorf("a4 totals: %d clutches, %d won", got.Clutches, got.ClutchesWon)
	}
}

func TestClutchBothSidesAndBots(t *testing.T) {
	s := newScript(t)
	s.tick()
	s.b.RoundStart(0, s.players(), 0, 0)
	bot := Player{Side: s.sideB}
	// 1v2 for a0 against b0 and a bot; then a0 kills b0, leaving the bot alone: no clutch for it.
	s.b.Kill(Kill{Killer: s.p(11), Victim: s.p(2), Alive: []Player{s.p(1), s.p(11), bot}})
	s.b.Kill(Kill{Killer: s.p(1), Victim: s.p(11), Alive: []Player{s.p(1), bot}})
	// 1v1 between two players: both are in a clutch.
	s.b.Kill(Kill{Killer: s.p(1), Victim: s.p(12), Alive: []Player{s.p(1), s.p(13)}})
	s.tick()
	s.b.RoundEnd(s.sideB, EndElimination)

	cs := s.b.Finish().Rounds[0].Clutches
	if len(cs) != 2 || cs[0].SteamID != 1 || cs[0].Versus != 2 || cs[0].Won || cs[1].SteamID != 13 || cs[1].Versus != 1 || !cs[1].Won {
		t.Errorf("clutches = %+v, want a0 losing a 1v2 and b3 winning a 1v1", cs)
	}
}
