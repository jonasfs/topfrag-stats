package match

import "testing"

func TestAbsent(t *testing.T) {
	s := newScript(t)
	s.b.Server = Server{Valve: true, ValveKnown: true, Queued: true}
	s.b.OnTeam(Player{SteamID: 90, Name: "warmup", Side: SideT}) // left before round 1
	s.b.OnTeam(Player{SteamID: 91, Name: "spectator"})
	s.round(0, 0, 0, true)
	s.b.OnTeam(Player{SteamID: 1, Name: "plays", Side: SideCT})
	s.swapSides()
	s.round(1, 1, 0, true)
	s.b.OnTeam(Player{SteamID: 92, Name: "after halftime", Side: SideCT}) // team 1 is CT now
	got := s.b.absent(&Result{MatchSource: MatchValve, Mode: ModeCompetitive})
	if len(got) != 3 || got[1].SteamID != 90 || got[1].Team != 1 || got[1].Name != "warmup" || got[2].SteamID != 92 || got[2].Team != 1 {
		t.Errorf("absent = %+v", got)
	}

	// Those who played aren't absent, and a full team has nobody missing.
	res := &Result{MatchSource: MatchValve, Mode: ModeWingman, Players: []PlayerResult{{SteamID: 1}, {SteamID: 11, Team: 1}}}
	if got = s.b.absent(res); len(got) != 1 || got[0].SteamID != 90 {
		t.Errorf("wingman absent = %+v, want only 90", got)
	}
	if got = s.b.absent(&Result{MatchSource: MatchFACEIT}); got != nil {
		t.Errorf("FACEIT absent = %+v, want none", got)
	}
}
