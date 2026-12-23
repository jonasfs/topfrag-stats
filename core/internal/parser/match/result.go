package match

import (
	"sort"
	"time"
)

type Result struct {
	Map         string
	ServerName  string
	Duration    time.Duration
	Source      Source
	Mode        Mode
	MatchSource MatchSource

	Partial            bool
	FirstRecordedRound int
	LastRecordedRound  int

	Teams   [2]TeamResult
	Players []PlayerResult
	// Absent were on a team but never played a round; only their id, name and team are set.
	Absent []PlayerResult
	// All rounds in order, including restored ones.
	Rounds []*Round
}

type TeamResult struct {
	Name      string
	FinalSide Side
	Score     int
}

type PlayerResult struct {
	SteamID uint64
	Name    string
	Team    int
	Totals  Totals
	Rank    *Rank
}

type Totals struct {
	RoundsPlayed     int
	Kills            int
	Deaths           int
	Assists          int
	Damage           int
	HeadshotKills    int
	TeamKills        int
	KASTRounds       int
	EnemiesFlashed   int
	TeammatesFlashed int
	OpeningKills     int
	OpeningDeaths    int
	Clutches         int
	ClutchesWon      int
	// MultiKills[n-1] counts rounds with exactly n enemy kills (1K to ace, as on CS2's scoreboard);
	// more than five, e.g. on servers with more players, count as five.
	MultiKills    [5]int
	UtilityDamage int
	MVPs          int
	// In-game score points earned in the counted rounds.
	Score          int
	EnemyBlindTime time.Duration
	// Counter-strafing: counted rifle shots, and the bad ones among them (see CounterStrafe).
	Shots, BadShots int
}

func (b *Builder) result() *Result {
	res := &Result{Map: b.Map, ServerName: b.ServerName, Duration: b.now, Rounds: b.rounds, Source: source(b.ClientName)}

	var counted []*Round
	for i, r := range b.rounds {
		if r.counted() {
			counted = append(counted, r)
		}
		// A half starts at round 1 or when the teams swap sides; overtime halves too, but their
		// money rules them out as pistol rounds.
		// Players arrive in the library's map order; sorting makes every parse of a demo identical.
		sort.Slice(r.Players, func(i, j int) bool { return r.Players[i].SteamID < r.Players[j].SteamID })
		markKAST(r)
		markOpening(r)
		r.Signature = signature(r)
		halfStart := r.Number == 1 || (i > 0 && r.TeamSide != b.rounds[i-1].TeamSide)
		for team := range r.BuyTypes {
			r.BuyTypes[team] = buyType(r, team, halfStart)
		}
	}
	if len(counted) > 0 {
		first, last := counted[0], counted[len(counted)-1]
		res.FirstRecordedRound = first.Number
		res.LastRecordedRound = last.Number
		res.Partial = first.Number > 1 || first.Recording == RecordingPartial ||
			(last.Recording == RecordingPartial && last.WinnerTeam < 0)
		res.Teams[0].Score = last.ScoresAfter[0]
		res.Teams[1].Score = last.ScoresAfter[1]
	}
	res.Teams[0].Name, res.Teams[1].Name = b.teamNames[0], b.teamNames[1]
	res.Teams[0].FinalSide = b.teamSide[0]
	res.Teams[1].FinalSide = b.teamSide[1]

	// Totals over counted rounds only; per-round averages later divide by RoundsPlayed.
	type acc struct {
		Totals
		roundsByTeam [2]int
	}
	players := map[uint64]*acc{}
	for _, r := range counted {
		for _, rp := range r.Players {
			a := players[rp.SteamID]
			if a == nil {
				a = &acc{}
				players[rp.SteamID] = a
			}
			a.RoundsPlayed++
			a.roundsByTeam[rp.Team]++
			a.Kills += rp.Kills
			a.Deaths += rp.Deaths
			a.Assists += rp.Assists
			a.Damage += rp.Damage
			a.HeadshotKills += rp.HeadshotKills
			a.TeamKills += rp.TeamKills
			a.EnemiesFlashed += rp.EnemiesFlashed
			a.TeammatesFlashed += rp.TeammatesFlashed
			a.UtilityDamage += rp.UtilityDamage
			a.Score += rp.Score
			a.EnemyBlindTime += rp.EnemyBlindTime
			a.Shots += rp.Shots
			a.BadShots += rp.BadShots
			if rp.MVP {
				a.MVPs++
			}
			if rp.Kills > 0 {
				a.MultiKills[min(rp.Kills, 5)-1]++
			}
			if rp.OpeningKill {
				a.OpeningKills++
			}
			if rp.OpeningDeath {
				a.OpeningDeaths++
			}
			if rp.KAST {
				a.KASTRounds++
			}
		}
	}
	for _, r := range counted {
		for _, c := range r.Clutches {
			if a := players[c.SteamID]; a != nil {
				a.Clutches++
				if c.Won {
					a.ClutchesWon++
				}
			}
		}
	}
	for id, a := range players {
		team := 0
		if a.roundsByTeam[1] > a.roundsByTeam[0] {
			team = 1
		}
		res.Players = append(res.Players, PlayerResult{SteamID: id, Name: b.names[id], Team: team, Totals: a.Totals, Rank: b.rank(id)})
	}
	sort.Slice(res.Players, func(i, j int) bool { return res.Players[i].SteamID < res.Players[j].SteamID })

	perTeam := 0
	for _, r := range counted {
		var n [2]int
		for _, rp := range r.Players {
			n[rp.Team]++
		}
		perTeam = max(perTeam, n[0], n[1])
	}
	res.MatchSource = b.matchSource()
	res.Mode = b.mode(res.MatchSource, perTeam)
	res.Absent = b.absent(res)
	return res
}
