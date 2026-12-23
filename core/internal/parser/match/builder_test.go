package match

import (
	"testing"
	"time"
)

// script drives a Builder through a match with two fixed teams of five, A and B.
type script struct {
	t   *testing.T
	b   *Builder
	now time.Duration
	// side of each team right now; teams swap with swapSides.
	sideA, sideB Side
	teamA, teamB []uint64
}

func newScript(t *testing.T) *script {
	return &script{
		t: t, b: NewBuilder(),
		sideA: SideCT, sideB: SideT,
		teamA: []uint64{1, 2, 3, 4, 5},
		teamB: []uint64{11, 12, 13, 14, 15},
	}
}

func (s *script) tick() { s.now += time.Second; s.b.SetTime(s.now) }

func (s *script) side(id uint64) Side {
	for _, a := range s.teamA {
		if a == id {
			return s.sideA
		}
	}
	return s.sideB
}

func (s *script) p(id uint64) Player { return Player{SteamID: id, Name: "p", Side: s.side(id)} }

func (s *script) players() []Player {
	var out []Player
	for _, id := range append(append([]uint64{}, s.teamA...), s.teamB...) {
		out = append(out, s.p(id))
	}
	return out
}

func (s *script) swapSides() { s.sideA, s.sideB = s.sideB, s.sideA }

// round plays one round: team A's first player kills team B's first player, and winner wins.
func (s *script) round(roundsPlayed int, scoreA, scoreB int, winnerA bool) {
	s.tick()
	ct, t := scoreA, scoreB
	if s.sideA == SideT {
		ct, t = scoreB, scoreA
	}
	s.b.RoundStart(roundsPlayed, s.players(), ct, t)
	s.tick()
	s.b.Damage(s.p(s.teamA[0]), s.p(s.teamB[0]), 100, "ak47")
	s.b.Kill(Kill{Killer: s.p(s.teamA[0]), Victim: s.p(s.teamB[0]), Headshot: true, Weapon: "ak47"})
	s.tick()
	winner := s.sideB
	if winnerA {
		winner = s.sideA
	}
	s.b.RoundEnd(winner, EndElimination)
}

func (s *script) player(res *Result, id uint64) PlayerResult {
	s.t.Helper()
	for _, p := range res.Players {
		if p.SteamID == id {
			return p
		}
	}
	s.t.Fatalf("player %d not in result", id)
	return PlayerResult{}
}

func TestHalftimeKeepsTeams(t *testing.T) {
	s := newScript(t)
	s.round(0, 0, 0, true) // A on CT wins
	s.swapSides()          // halftime
	s.round(1, 1, 0, true) // A, now on T, wins again
	res := s.b.Finish()

	if res.Teams[0].Score != 2 || res.Teams[1].Score != 0 {
		t.Errorf("scores = %d-%d, want 2-0", res.Teams[0].Score, res.Teams[1].Score)
	}
	if res.Teams[0].FinalSide != SideT {
		t.Errorf("team 0 final side = %v, want T", res.Teams[0].FinalSide)
	}
	if p := s.player(res, 1); p.Team != 0 || p.Totals.Kills != 2 || p.Totals.HeadshotKills != 2 || p.Totals.Damage != 200 {
		t.Errorf("player 1 = %+v", p)
	}
	if p := s.player(res, 11); p.Team != 1 || p.Totals.Deaths != 2 {
		t.Errorf("player 11 = %+v", p)
	}
	if res.Partial || res.FirstRecordedRound != 1 || res.LastRecordedRound != 2 {
		t.Errorf("recorded range = %v %d-%d", res.Partial, res.FirstRecordedRound, res.LastRecordedRound)
	}
}

func TestRoundRestoreExcludesAbortedRound(t *testing.T) {
	s := newScript(t)
	s.round(0, 0, 0, true)
	s.round(1, 1, 0, true)  // round 2, aborted by the admin
	s.round(1, 1, 0, false) // round 2 replayed: B wins
	res := s.b.Finish()

	if len(res.Rounds) != 3 || !res.Rounds[1].Restored || res.Rounds[2].Restored {
		t.Fatalf("rounds: %d, restored flags wrong", len(res.Rounds))
	}
	if res.Teams[0].Score != 1 || res.Teams[1].Score != 1 {
		t.Errorf("scores = %d-%d, want 1-1", res.Teams[0].Score, res.Teams[1].Score)
	}
	if p := s.player(res, 1); p.Totals.Kills != 2 || p.Totals.RoundsPlayed != 2 {
		t.Errorf("player 1 = %+v, want 2 kills in 2 rounds", p.Totals)
	}
}

func TestRestartDiscardsKnifeRound(t *testing.T) {
	s := newScript(t)
	s.round(0, 0, 0, false) // knife round
	s.round(0, 0, 0, true)  // restart, then the real round 1
	res := s.b.Finish()

	if len(res.Rounds) != 1 {
		t.Fatalf("rounds = %d, want 1", len(res.Rounds))
	}
	if p := s.player(res, 1); p.Totals.Kills != 1 {
		t.Errorf("player 1 kills = %d, want 1", p.Totals.Kills)
	}
}

func TestStandInRoundsPlayed(t *testing.T) {
	s := newScript(t)
	s.round(0, 0, 0, true)
	s.round(1, 1, 0, true)
	s.teamA[4] = 99 // player 5 disconnects, a stand-in takes the slot
	s.round(2, 2, 0, true)
	res := s.b.Finish()

	if p := s.player(res, 5); p.Totals.RoundsPlayed != 2 || p.Team != 0 {
		t.Errorf("original player = %+v", p)
	}
	if p := s.player(res, 99); p.Totals.RoundsPlayed != 1 || p.Team != 0 {
		t.Errorf("stand-in = %+v", p)
	}
}

func TestManualSideSwapWithoutAnnouncement(t *testing.T) {
	s := newScript(t)
	s.round(0, 0, 0, true)
	s.swapSides() // e.g. mp_swapteams in round 2
	s.round(1, 1, 0, false)
	res := s.b.Finish()

	if res.Rounds[1].WinnerTeam != 1 {
		t.Errorf("round 2 winner team = %d, want 1 (team B)", res.Rounds[1].WinnerTeam)
	}
	if p := s.player(res, 1); p.Team != 0 {
		t.Errorf("player 1 team = %d, want 0", p.Team)
	}
}

func TestDemoStartingMidMatch(t *testing.T) {
	s := newScript(t)
	// Recording starts during round 4 (3 rounds played, score 2-1): events arrive before any round start.
	s.b.SetRoundsPlayed(3)
	s.b.SetScores(2, 1)
	s.tick()
	s.b.Kill(Kill{Killer: s.p(1), Victim: s.p(11)})
	s.b.RoundEnd(SideCT, EndElimination)
	s.round(4, 3, 1, true)
	res := s.b.Finish()

	if res.Rounds[0].Number != 4 || res.Rounds[0].Recording != RecordingPartial {
		t.Errorf("first round = %d, recording %v; want 4, partial", res.Rounds[0].Number, res.Rounds[0].Recording)
	}
	if !res.Partial || res.FirstRecordedRound != 4 || res.LastRecordedRound != 5 {
		t.Errorf("partial=%v range %d-%d, want true 4-5", res.Partial, res.FirstRecordedRound, res.LastRecordedRound)
	}
	if res.Teams[0].Score != 4 || res.Teams[1].Score != 1 {
		t.Errorf("scores = %d-%d, want 4-1", res.Teams[0].Score, res.Teams[1].Score)
	}
}

func TestDemoEndingMidRound(t *testing.T) {
	s := newScript(t)
	s.round(0, 0, 0, true)
	s.tick()
	s.b.RoundStart(1, s.players(), 1, 0)
	s.b.Kill(Kill{Killer: s.p(1), Victim: s.p(11)})
	res := s.b.Finish() // server crashed

	last := res.Rounds[len(res.Rounds)-1]
	if last.WinnerTeam != -1 || last.Recording != RecordingPartial || !res.Partial {
		t.Errorf("last round winner=%d recording=%v partial=%v", last.WinnerTeam, last.Recording, res.Partial)
	}
	if p := s.player(res, 1); p.Totals.Kills != 2 {
		t.Errorf("kills = %d, want 2 (the partial round's kill counts)", p.Totals.Kills)
	}
}

func TestTeamKillsAndSuicides(t *testing.T) {
	s := newScript(t)
	s.tick()
	s.b.RoundStart(0, s.players(), 0, 0)
	s.b.Kill(Kill{Killer: s.p(1), Victim: s.p(2)})                                    // team kill
	s.b.Kill(Kill{Killer: s.p(3), Victim: s.p(3)})                                    // suicide
	s.b.Kill(Kill{Killer: Player{}, Victim: s.p(4)})                                  // world (fall damage)
	s.b.Kill(Kill{Killer: s.p(11), Victim: s.p(5), Assister: s.p(12)})                // normal, with assist
	s.b.Kill(Kill{Killer: s.p(11), Victim: s.p(1), Assister: s.p(2), Headshot: true}) // assist by a teammate of the victim: ignored
	s.b.RoundEnd(SideT, EndElimination)
	res := s.b.Finish()

	checks := map[uint64]Totals{
		1:  {RoundsPlayed: 1, TeamKills: 1, Deaths: 1},
		2:  {RoundsPlayed: 1, Deaths: 1},
		3:  {RoundsPlayed: 1, Deaths: 1},
		4:  {RoundsPlayed: 1, Deaths: 1},
		11: {RoundsPlayed: 1, Kills: 2, HeadshotKills: 1, KASTRounds: 1, OpeningKills: 1, MultiKills: [5]int{0, 1}},
		12: {RoundsPlayed: 1, Assists: 1, KASTRounds: 1},
	}
	for id, want := range checks {
		if got := s.player(res, id).Totals; got != want {
			t.Errorf("player %d = %+v, want %+v", id, got, want)
		}
	}
}

func TestExitFragsBelongToEndedRound(t *testing.T) {
	s := newScript(t)
	s.round(0, 0, 0, true)
	s.tick()
	s.b.Kill(Kill{Killer: s.p(1), Victim: s.p(12)}) // after the round ended, before the next one
	s.round(1, 1, 0, true)
	res := s.b.Finish()

	if len(res.Rounds) != 2 || len(res.Rounds[0].Kills) != 2 {
		t.Fatalf("rounds = %d, round 1 kills = %d; want 2 and 2", len(res.Rounds), len(res.Rounds[0].Kills))
	}
	if res.Partial {
		t.Error("exit frag made the match partial")
	}
	if p := s.player(res, 1); p.Totals.Kills != 3 {
		t.Errorf("kills = %d, want 3", p.Totals.Kills)
	}
}

// In CSGO, the halftime swap can reach players after the round start event: sides are only right
// when freeze time ends.
func TestLateSideSwap(t *testing.T) {
	s := newScript(t)
	s.round(0, 0, 0, true)
	s.round(1, 1, 0, false)
	// Second half: round start still reports first-half sides and scores by side.
	s.tick()
	s.b.RoundStart(2, s.players(), 1, 1)
	s.swapSides()
	s.tick()
	s.b.FreezeTimeEnd(s.players(), 1, 1) // A is T now
	s.b.Kill(Kill{Killer: s.p(s.teamA[0]), Victim: s.p(s.teamB[0]), Weapon: "glock"})
	s.tick()
	s.b.RoundEnd(s.sideA, EndElimination)

	res := s.b.Finish()
	r := res.Rounds[2]
	if r.WinnerTeam != 0 || r.ScoresAfter != [2]int{2, 1} {
		t.Errorf("round 3: winner team %d, scores %v; want team 0 (A) and 2-1", r.WinnerTeam, r.ScoresAfter)
	}
	if r.TeamSide != [2]Side{SideT, SideCT} {
		t.Errorf("round 3 sides = %v, want A on T", r.TeamSide)
	}
	for _, rp := range r.Players {
		if rp.Side != s.side(rp.SteamID) {
			t.Errorf("player %d on side %v, want %v", rp.SteamID, rp.Side, s.side(rp.SteamID))
		}
	}
}

func TestUtilityDamage(t *testing.T) {
	s := newScript(t)
	s.tick()
	s.b.RoundStart(0, s.players(), 0, 0)
	a, b := s.teamA, s.teamB
	s.b.Damage(s.p(a[0]), s.p(b[0]), 50, "hegrenade")
	s.b.Damage(s.p(a[0]), s.p(b[1]), 20, "incgrenade")
	s.b.Damage(s.p(a[0]), s.p(b[1]), 1, "flashbang")  // grenade impact: not utility damage
	s.b.Damage(s.p(a[0]), s.p(a[1]), 30, "hegrenade") // teammate: no damage at all
	s.b.Damage(s.p(a[0]), s.p(b[2]), 27, "ak47")
	s.tick()
	s.b.RoundEnd(s.sideA, EndElimination)
	got := s.player(s.b.Finish(), a[0]).Totals
	if got.UtilityDamage != 70 || got.Damage != 98 {
		t.Errorf("utility damage %d, damage %d; want 70 and 98", got.UtilityDamage, got.Damage)
	}
}
