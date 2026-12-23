package match

import "time"

// TradeWindow is how soon a teammate must kill your killer for your death to count as traded.
const TradeWindow = 5 * time.Second

// markOpening finds the round's opening duel: its first kill between enemies. Team kills, suicides
// and deaths to the world don't open a round; bots do, though only players get the credit.
func markOpening(r *Round) {
	for i := range r.Kills {
		k := &r.Kills[i]
		if k.TeamKill || k.Killer.Side == SideNone || k.Victim.Side == SideNone || k.Killer.Side == k.Victim.Side {
			continue
		}
		k.Opening = true
		for _, rp := range r.Players {
			switch rp.SteamID {
			case k.Killer.SteamID:
				rp.OpeningKill = rp.SteamID != 0
			case k.Victim.SteamID:
				rp.OpeningDeath = rp.SteamID != 0
			}
		}
		return
	}
}

// markKAST sets, for each player in the round, whether they were traded and whether the round counts
// for KAST: a kill, an assist, survived, or traded.
func markKAST(r *Round) {
	traded := map[uint64]bool{}
	for i, k := range r.Kills {
		if k.TeamKill || !k.Victim.tracked() || !k.Killer.tracked() || k.Killer.Side == k.Victim.Side {
			continue
		}
		for _, later := range r.Kills[i+1:] {
			if later.TimeInRound-k.TimeInRound > TradeWindow {
				break
			}
			if later.Victim.SteamID == k.Killer.SteamID && later.Killer.Side == k.Victim.Side && !later.TeamKill {
				traded[k.Victim.SteamID] = true
				break
			}
		}
	}
	for _, rp := range r.Players {
		rp.Traded = traded[rp.SteamID]
		rp.KAST = rp.Kills > 0 || rp.Assists > 0 || rp.Deaths == 0 || rp.Traded
	}
}
