package match

import "testing"

func TestRanks(t *testing.T) {
	s := newScript(t)
	s.b.SetRank(1, RankPremier, 15000)
	s.b.SetRank(1, RankPremier, 15100) // later reports don't replace the rank at match start
	s.b.SetRank(2, RankCompetitive, 0) // unranked, then placed
	s.b.SetRank(3, RankCompetitive, 12)
	s.b.SetRank(4, RankCSGO, 9) // no match-end update
	s.b.SetRank(5, RankWingman, 0)
	s.round(0, 0, 0, true)
	s.b.RankUpdate(1, 15000, 15342)
	s.b.RankUpdate(2, 0, 11)
	s.b.RankUpdate(3, 12, 14) // skill groups move one step at most; the sign is what counts
	s.b.RankUpdate(5, 0, 0)
	res := s.b.Finish()

	want := map[uint64]*Rank{
		1: {Kind: RankPremier, Value: 15342, Change: 342, ChangeKnown: true},
		2: {Kind: RankCompetitive, Value: 11},
		3: {Kind: RankCompetitive, Value: 14, Change: 1, ChangeKnown: true},
		4: {Kind: RankCSGO, Value: 9},
		5: nil,
	}
	for id, w := range want {
		got := s.player(res, id).Rank
		if (got == nil) != (w == nil) || (got != nil && *got != *w) {
			t.Errorf("player %d rank = %+v, want %+v", id, got, w)
		}
	}
}
