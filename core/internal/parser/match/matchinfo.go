package match

import "strings"

type Mode int

const (
	ModeUnknown Mode = iota
	ModePremier
	ModeCompetitive
	ModeWingman
	ModeCasual
	ModeOther
)

type MatchSource int

const (
	SourceUnknownMatch MatchSource = iota
	MatchValve
	MatchFACEIT
	MatchGamersClub
	MatchCommunity
)

// Server is what the demo says about where the match was played, set by the adapter.
type Server struct {
	// Valve: a Valve dedicated server. ValveKnown is false in demos without the flag (2013).
	Valve, ValveKnown bool
	// Queued: Valve matchmaking.
	Queued bool
	// GameMode is the game_mode setting when the demo has it (CSGO): 0 casual, 1 competitive,
	// 2 wingman.
	GameMode string
}

// matchSource tells Valve servers by their flag (or name, in demos without it), and other
// platforms by the server name they set: "FACEIT.com register to play here",
// "Registre-se GamersClub.com.br".
func (b *Builder) matchSource() MatchSource {
	name := strings.ToLower(b.ServerName)
	switch {
	case b.Server.Valve || !b.Server.ValveKnown && strings.HasPrefix(name, "valve "):
		return MatchValve
	case strings.Contains(name, "faceit"):
		return MatchFACEIT
	case strings.Contains(name, "gamersclub"):
		return MatchGamersClub
	case name == "":
		return SourceUnknownMatch
	}
	return MatchCommunity
}

// mode reads Valve matchmaking's mode from the players' rank types (Premier, Competitive and
// Wingman each have their own), then the game_mode setting; elsewhere (FACEIT, community servers,
// tournaments) from team size: 2v2 is Wingman, otherwise Competitive.
func (b *Builder) mode(source MatchSource, perTeam int) Mode {
	if source == MatchValve {
		kinds := map[RankKind]int{}
		for _, r := range b.ranks {
			kinds[r.kind]++
		}
		best, n := RankNone, 0
		for k, c := range kinds {
			if c > n || c == n && k < best {
				best, n = k, c
			}
		}
		switch best {
		case RankPremier:
			return ModePremier
		case RankCompetitive, RankCSGO:
			return ModeCompetitive
		case RankWingman:
			return ModeWingman
		}
		switch b.Server.GameMode {
		case "0":
			return ModeCasual
		case "1":
			return ModeCompetitive
		case "2":
			return ModeWingman
		}
		return ModeOther
	}
	if perTeam > 0 && perTeam <= 2 {
		return ModeWingman
	}
	return ModeCompetitive
}

// MVP records the round's MVP, announced right after it ends.
func (b *Builder) MVP(p Player) {
	if p.tracked() {
		b.roundPlayer(b.eventRound(), p).MVP = true
	}
}
