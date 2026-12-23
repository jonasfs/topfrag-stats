package match

import "testing"

func TestMatchSource(t *testing.T) {
	for _, c := range []struct {
		server string
		info   Server
		want   MatchSource
	}{
		{"Valve Counter-Strike 2 eu_north Server", Server{Valve: true, ValveKnown: true}, MatchValve},
		{"Valve CS:GO South America Server (srcds1.2.3)", Server{}, MatchValve}, // 2013: no flag
		{"Valve-themed community server", Server{ValveKnown: true}, MatchCommunity},
		{"FACEIT.com register to play here", Server{ValveKnown: true}, MatchFACEIT},
		{"Registre-se GamersClub.com.br", Server{ValveKnown: true}, MatchGamersClub},
		{"Servidor", Server{ValveKnown: true}, MatchCommunity},
		{"", Server{}, SourceUnknownMatch},
	} {
		b := NewBuilder()
		b.ServerName, b.Server = c.server, c.info
		if got := b.matchSource(); got != c.want {
			t.Errorf("%q: source %v, want %v", c.server, got, c.want)
		}
	}
}

func TestMode(t *testing.T) {
	valve := func(kind RankKind, gameMode string) *Builder {
		b := NewBuilder()
		b.Server.GameMode = gameMode
		for id := uint64(1); id <= 10; id++ {
			b.SetRank(id, kind, 0)
		}
		return b
	}
	for _, c := range []struct {
		name    string
		b       *Builder
		source  MatchSource
		perTeam int
		want    Mode
	}{
		{"premier", valve(RankPremier, ""), MatchValve, 5, ModePremier},
		{"competitive", valve(RankCompetitive, ""), MatchValve, 5, ModeCompetitive},
		{"csgo matchmaking", valve(RankCSGO, "1"), MatchValve, 5, ModeCompetitive},
		{"wingman", valve(RankWingman, ""), MatchValve, 2, ModeWingman},
		{"casual", valve(RankNone, "0"), MatchValve, 10, ModeCasual},
		{"faceit", NewBuilder(), MatchFACEIT, 5, ModeCompetitive},
		{"community 2v2", NewBuilder(), MatchCommunity, 2, ModeWingman},
	} {
		if got := c.b.mode(c.source, c.perTeam); got != c.want {
			t.Errorf("%s: mode %v, want %v", c.name, got, c.want)
		}
	}
}

func TestMVPs(t *testing.T) {
	s := newScript(t)
	s.round(0, 0, 0, true)
	s.b.MVP(s.p(s.teamA[0])) // announced right after the round ends
	s.round(1, 1, 0, true)
	s.b.MVP(s.p(s.teamA[0]))
	if got := s.player(s.b.Finish(), s.teamA[0]).Totals.MVPs; got != 2 {
		t.Errorf("MVPs = %d, want 2", got)
	}
}
