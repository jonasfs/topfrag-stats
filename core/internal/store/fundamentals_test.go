package store

import (
	"context"
	"testing"
	"time"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"

	"google.golang.org/protobuf/types/known/durationpb"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// The fundamentals count KAST rounds per side (the header's KAST against the tier);
// a restored round doesn't count.
func TestFundamentalsKAST(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	res := testResult(1, "alice")
	for _, r := range res.Rounds {
		for _, p := range r.Players {
			p.Side = tfparserv1.Side_SIDE_CT
			if p.Team == 1 {
				p.Side = tfparserv1.Side_SIDE_T
			}
			p.Kast = p.Kills > 0 || p.Survived
		}
	}
	res.Rounds[0].Players = res.Rounds[1].Players // the restored round: same players, all KAST
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	if err := st.SaveParse(ctx, id, res); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who      int64
		ct, tk   int
		ctRounds int
	}{{alice, 1, 0, 1}, {carol, 0, 0, 0}} {
		f, err := st.PlayerFundamentals(ctx, MatchFilter{Perspective: c.who})
		if err != nil {
			t.Fatal(err)
		}
		if f.Rounds != 1 || f.Sides[0].KASTRounds != c.ct || f.Sides[1].KASTRounds != c.tk || f.Sides[0].Rounds != c.ctRounds {
			t.Errorf("%d: rounds %d, CT %+v, T %+v", c.who, f.Rounds, f.Sides[0], f.Sides[1])
		}
	}
}

// First kills and deaths are timed from the end of the freeze time. Only a round's first kill
// counts, and nothing after the round was decided, in a restored round, or on a teammate.
func TestFundamentalsTimes(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	res := testResult(1, "alice")
	res.Rounds[1].Recording = tfparserv1.RoundRecording_ROUND_RECORDING_FULL
	res.Rounds[1].Duration = durationpb.New(60 * time.Second) // its freeze time: 15 s
	kill := func(round int32, at time.Duration, killer, victim int64, team bool) *parsev1.Kill {
		return &parsev1.Kill{Round: 1, RoundIndex: round, TimeInRound: durationpb.New(at), KillerSteamId: uint64(killer), VictimSteamId: uint64(victim), Weapon: "glock", TeamKill: team}
	}
	res.Kills = []*parsev1.Kill{
		kill(0, 20*time.Second, alice, carol, false), // restored
		kill(1, 25*time.Second, alice, bob, true),    // a teammate: bob's death only
		kill(1, 35*time.Second, alice, carol, false),
		kill(1, 45*time.Second, alice, carol, false), // not their first
		kill(1, 61*time.Second, carol, alice, false), // after the round
	}
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	if err := st.SaveParse(ctx, id, res); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, id); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who           int64
		rounds        int
		firstKill     int64
		deaths        int
		deathsAddedUp int64
	}{{alice, 1, 20_000, 0, 0}, {bob, 0, 0, 1, 10_000}, {carol, 0, 0, 2, 50_000}} {
		f, err := st.PlayerFundamentals(ctx, MatchFilter{Perspective: c.who})
		if err != nil {
			t.Fatal(err)
		}
		if f.FirstKillRounds != c.rounds || f.FirstKillMs != c.firstKill || f.TimedDeaths != c.deaths || f.DeathMs != c.deathsAddedUp {
			t.Errorf("%d: first kills %d, %d ms; deaths %d, %d ms", c.who, f.FirstKillRounds, f.FirstKillMs, f.TimedDeaths, f.DeathMs)
		}
	}
}
