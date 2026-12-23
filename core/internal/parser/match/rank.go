package match

type RankKind int

const (
	RankNone RankKind = iota
	RankPremier
	RankCompetitive // CS2 skill groups, per map
	RankWingman
	RankCSGO // CSGO matchmaking skill groups
)

// Rank is a player's rank after the match: a Premier rating or a skill group (1 to 18).
type Rank struct {
	Kind  RankKind
	Value int
	// Change: rating points for Premier, -1/0/+1 for skill groups; unknown without the game's
	// match-end update, or when the player was unranked before (a placement).
	Change      int
	ChangeKnown bool
}

type rankState struct {
	kind          RankKind
	before, after int
	updated       bool
}

// SetRank reports a player's rank as the game shows it during the match; the first report counts,
// as the rank at match start.
func (b *Builder) SetRank(steamID uint64, kind RankKind, value int) {
	if steamID == 0 || kind == RankNone {
		return
	}
	if _, seen := b.ranks[steamID]; !seen {
		b.ranks[steamID] = &rankState{kind: kind, before: value}
	}
}

// RankUpdate reports the game's match-end rank update for a player.
func (b *Builder) RankUpdate(steamID uint64, old, new int) {
	if r := b.ranks[steamID]; r != nil {
		r.before, r.after, r.updated = old, new, true
	}
}

func (b *Builder) rank(steamID uint64) *Rank {
	r := b.ranks[steamID]
	if r == nil {
		return nil
	}
	out := &Rank{Kind: r.kind, Value: r.before}
	if r.updated {
		out.Value = r.after
		if r.before > 0 {
			out.ChangeKnown = true
			out.Change = r.after - r.before
			if r.kind != RankPremier {
				out.Change = max(-1, min(1, out.Change))
			}
		}
	}
	if out.Value <= 0 {
		return nil // unranked
	}
	return out
}
