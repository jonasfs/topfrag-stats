package swing

// Credit is one player's share of an event's swing, in win probability (−1..1) for their side.
type Credit struct {
	SteamID int64
	Swing   float64
	Kind    CreditKind
}

type CreditKind int

const (
	KillCredit CreditKind = iota + 1 // a kill, or the damage share of one
	FlashCredit
	DeathCharge
	TeamKillCharge
	PlantCredit
	DefuseCredit
)

// FlashShare is the part of a kill's swing a flash assist takes.
const FlashShare = 0.10

// Credits splits each event's swing among players by these rules:
//  1. a kill's swing goes to the enemies who damaged the victim that round, by damage dealt; a
//     flash assist takes FlashShare;
//  2. the victim is charged the full drop, traded or not;
//  3. a team kill's drop is charged to the killer;
//  4. the planter or defuser gets that event's swing;
//  5. nobody gets the end of the round (the explosion, time running out).
func Credits(m *Model, r *Round) []Credit {
	_, steps := Replay(r)
	side := map[int64]int{}
	for _, p := range r.Players {
		side[p.SteamID] = p.Side
	}
	var out []Credit
	for _, st := range steps {
		before, after := m.Prob(st.Before), m.Prob(st.After)
		e := st.Event
		switch e.Kind {
		case Plant:
			out = append(out, Credit{e.Player, before - after, PlantCredit}) // T's gain is CT's loss
		case Defuse:
			out = append(out, Credit{e.Player, after - before, DefuseCredit})
		case Kill:
			vs := side[e.Victim]
			// The victim's side lost this much.
			drop := after - before
			if vs == CT {
				drop = before - after
			}
			if e.Weapon == "c4" {
				continue // the explosion: the round's end, nobody's
			}
			ks := side[e.Player]
			switch {
			case e.Player == 0 || e.Player == e.Victim:
				out = append(out, Credit{e.Victim, -drop, DeathCharge}) // the world or themselves
			case ks == vs:
				out = append(out, Credit{e.Player, -drop, TeamKillCharge})
			default:
				out = append(out, Credit{e.Victim, -drop, DeathCharge})
				share := drop
				if e.FlashAssist && e.Assister != 0 && side[e.Assister] == ks {
					out = append(out, Credit{e.Assister, FlashShare * drop, FlashCredit})
					share -= FlashShare * drop
				}
				out = append(out, damageShares(r, e, share)...)
			}
		}
	}
	return out
}

// damageShares splits a kill's swing among the enemies who damaged the victim that round before the
// kill, by health damage dealt. Without any recorded damage (old demos) the killer gets it all.
func damageShares(r *Round, e Event, swing float64) []Credit {
	dealt := map[int64]int{}
	total := 0
	for _, h := range r.Hits {
		if h.TimeMs > e.TimeMs {
			break
		}
		if h.Victim == e.Victim && h.Health > 0 {
			dealt[h.Attacker] += h.Health
			total += h.Health
		}
	}
	if total == 0 {
		return []Credit{{e.Player, swing, KillCredit}}
	}
	var out []Credit
	for id, d := range dealt {
		out = append(out, Credit{id, swing * float64(d) / float64(total), KillCredit})
	}
	return out
}

// Result is a round's swing as stored: each player's total and each kill's swing for the killer's
// side (negative for a team kill).
type Result struct {
	Players map[int64]float64
	// Kills by kills.n; kills after the round was decided (exit frags) are 0. Kills by the world, by
	// the bomb or by the victim themselves are missing.
	Kills map[int]float64
}

// Compute is a round's Result under m.
func Compute(m *Model, r *Round) Result {
	res := Result{Players: map[int64]float64{}, Kills: map[int]float64{}}
	side := map[int64]int{}
	for _, p := range r.Players {
		res.Players[p.SteamID] = 0
		side[p.SteamID] = p.Side
	}
	for _, c := range Credits(m, r) {
		if _, ok := res.Players[c.SteamID]; ok {
			res.Players[c.SteamID] += c.Swing
		}
	}
	for _, e := range r.Events {
		if e.Kind == Kill && e.Player != 0 && e.Player != e.Victim && e.Weapon != "c4" {
			if _, ok := side[e.Player]; ok {
				res.Kills[e.N] = 0
			}
		}
	}
	_, steps := Replay(r)
	for _, st := range steps {
		if _, ok := res.Kills[st.Event.N]; !ok || st.Event.Kind != Kill {
			continue
		}
		gain := m.Prob(st.After) - m.Prob(st.Before)
		if st.Side == T {
			gain = -gain
		}
		res.Kills[st.Event.N] = gain
	}
	return res
}
