package match

// Clutch is a player left alone against at least one enemy: 1vN, N counted when it began.
type Clutch struct {
	SteamID uint64
	Team    int
	Side    Side
	Versus  int
	// Won: the player's team won the round, however (e.g. the bomb exploding after they died).
	Won bool
}

// clutch checks, after a kill, whether a side is down to one player facing enemies. Bots count as
// players alive but get no clutch; each side has at most one clutch per round, so both sides can be
// in one (a 1v3 that becomes a 1v1).
func (b *Builder) clutch(r *Round, alive []Player) {
	var left [3][]Player // by side
	for _, p := range alive {
		left[p.Side] = append(left[p.Side], p)
	}
	for _, side := range []Side{SideCT, SideT} {
		enemies := len(left[side.other()])
		if len(left[side]) != 1 || enemies == 0 || !left[side][0].tracked() {
			continue
		}
		team := b.teamOnSide(side)
		started := false
		for _, c := range r.Clutches {
			started = started || c.Team == team
		}
		if !started {
			r.Clutches = append(r.Clutches, Clutch{SteamID: left[side][0].SteamID, Team: team, Side: side, Versus: enemies})
		}
	}
}
