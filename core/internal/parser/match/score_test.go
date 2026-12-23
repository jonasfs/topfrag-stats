package match

import "testing"

func TestScores(t *testing.T) {
	s := newScript(t)
	s.b.Scores(map[uint64]int{1: 4, 11: 0}) // left over from warmup: not the match's
	s.b.RoundStart(0, s.players(), 0, 0)
	s.b.Kill(Kill{Killer: s.p(1), Victim: s.p(11), Weapon: "ak47"})
	s.b.RoundEnd(s.sideA, EndElimination)
	s.b.Scores(map[uint64]int{1: 6, 11: 0}) // the next round starts
	s.b.RoundStart(1, s.players(), 1, 0)
	s.b.RoundEnd(s.sideB, EndElimination)
	s.b.Scores(map[uint64]int{1: 6, 11: 3}) // the demo ends
	res := s.b.Finish()
	got := map[uint64]int{}
	for _, p := range res.Players {
		got[p.SteamID] = p.Totals.Score
	}
	if got[1] != 2 || got[11] != 3 {
		t.Errorf("scores = %v, want 2 for player 1 (warmup points excluded) and 3 for player 11", got)
	}
	if r := res.Rounds[0]; r.Players[0].SteamID == 1 && r.Players[0].Score != 2 {
		t.Errorf("round 1 score = %d", r.Players[0].Score)
	}
}
