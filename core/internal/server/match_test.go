package server

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/store"
)

func TestHalvesAndBreaks(t *testing.T) {
	// MR12 with overtime: sides change after rounds 12, 24 and 27. Breaks come from the recorded
	// sides, whatever the format.
	var rounds []store.RoundRow
	score := [2]int32{}
	side := func(n int32) int32 {
		switch {
		case n <= 12, n > 24 && n <= 27:
			return 3 // CT
		}
		return 2
	}
	for n := int32(1); n <= 30; n++ {
		winner := int32(n % 2)
		score[winner]++
		rounds = append(rounds, store.RoundRow{Number: n, WinnerTeam: winner, Scores: score, Team0Side: side(n)})
	}
	if got := breaks(rounds); !equalInts(got, []int32{12, 24, 27}) {
		t.Errorf("breaks = %v", got)
	}
	got := halves(rounds)
	want := [][2]int32{{6, 6}, {6, 6}, {1, 2}, {2, 1}}
	if len(got) != len(want) {
		t.Fatalf("halves = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("halves = %v, want %v", got, want)
		}
	}

	// Recorded from round 5 (score 3–1 by then): the first half counts only what was recorded.
	if got := halves(rounds[4:12]); len(got) != 1 || got[0] != [2]int32{4, 4} {
		t.Errorf("partial halves = %v", got)
	}
}

func equalInts(a, b []int32) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestRanges(t *testing.T) {
	got := ranges([]int32{1, 2, 3, 7, 8, 12})
	if len(got) != 3 || got[0].Last != 3 || got[1].First != 7 || got[1].Last != 8 || got[2].First != 12 {
		t.Errorf("ranges = %v", got)
	}
}

func TestPremierSeasonStart(t *testing.T) {
	for _, tc := range []struct{ now, want string }{
		{"2023-09-01T00:00:00Z", "0001-01-01T00:00:00Z"}, // before season one
		{"2023-09-27T21:29:00Z", "2023-09-27T21:29:00Z"}, // the moment it begins
		{"2025-01-28T12:00:00Z", "2023-09-27T21:29:00Z"}, // between seasons one and two
		{"2025-07-20T00:00:00Z", "2025-07-16T00:00:00Z"},
		{"2027-03-01T00:00:00Z", "2026-07-08T22:51:00Z"}, // latest known season
	} {
		now, _ := time.Parse(time.RFC3339, tc.now)
		if got := premierSeasonStart(now).Format(time.RFC3339); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.now, got, tc.want)
		}
	}
	for i := 1; i < len(premierSeasons); i++ {
		if !premierSeasons[i].After(premierSeasons[i-1]) {
			t.Errorf("season %d doesn't start after season %d", i+1, i)
		}
	}
}

func TestPeriods(t *testing.T) {
	// 04:30 UTC on Wednesday 2026-11-11 is 01:30 the same day in São Paulo (UTC−3): periods
	// start at midnight in the UI's zone, not the daemon's.
	now := time.Date(2026, 11, 11, 4, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		period tfparserv1.Period
		want   string
	}{
		{tfparserv1.Period_PERIOD_THIS_WEEK, "2026-11-09T00:00:00-03:00"}, // Monday
		{tfparserv1.Period_PERIOD_THIS_MONTH, "2026-11-01T00:00:00-03:00"},
		{tfparserv1.Period_PERIOD_THIS_YEAR, "2026-01-01T00:00:00-03:00"},
		{tfparserv1.Period_PERIOD_LAST_12_MONTHS, "2025-11-11T01:30:00-03:00"},
		{tfparserv1.Period_PERIOD_THIS_PREMIER_SEASON, "2026-07-08T19:51:00-03:00"}, // season five
	} {
		f, err := matchFilter(&tfparserv1.MatchFilter{Range: &tfparserv1.MatchFilter_Period{Period: tc.period}, TimeZone: "America/Sao_Paulo"}, 0, now)
		if err != nil || f.From.Format(time.RFC3339) != tc.want {
			t.Errorf("%v: from %v (%v), want %s", tc.period, f.From.Format(time.RFC3339), err, tc.want)
		}
	}
	if f, _ := matchFilter(&tfparserv1.MatchFilter{Range: &tfparserv1.MatchFilter_Period{Period: tfparserv1.Period_PERIOD_RECENT}}, 0, now); f.Recent != 10 {
		t.Errorf("recent: %+v", f)
	}
	if _, err := matchFilter(&tfparserv1.MatchFilter{TimeZone: "Mars/Olympus"}, 0, now); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("bad time zone: %v", err)
	}
}

func TestAverageRank(t *testing.T) {
	// Mostly Premier ratings, one stray skill group: the Premier average, rounded.
	ranks := []store.Rank{{Type: rankPremier, Value: 15000}, {Type: rankPremier, Value: 16001}, {Type: rankCompetitive, Value: 9}}
	if got := averageRank(ranks).GetPremier().GetRating(); got != 15501 {
		t.Errorf("average = %d, want 15501", got)
	}
	if averageRank(nil) != nil {
		t.Error("no ranks should give no average")
	}
}

const me, mate, enemy = 76561198000000001, 76561198000000002, 76561198000000003

// storeWithMatch is a database with one small Wingman match: me and mate (team 1) against enemy,
// tied 1–1.
func storeWithMatch(t *testing.T) *store.Store {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	res := &parsev1.ParseResult{
		ParserVersion: 1, Game: tfparserv1.Game_GAME_CS2, Map: "de_nuke", Mode: tfparserv1.GameMode_GAME_MODE_WINGMAN,
		Source: parsev1.Source_SOURCE_SERVER, FirstRecordedRound: 1, LastRecordedRound: 2,
		Teams: []*parsev1.Team{{Score: 1}, {Score: 1}},
		Players: []*parsev1.Player{
			{SteamId: me, Name: "me", Team: 1, Totals: &parsev1.Totals{RoundsPlayed: 2, Kills: 3, Deaths: 1, HeadshotKills: 1, Damage: 250}},
			{SteamId: mate, Name: "mate", Team: 1, Totals: &parsev1.Totals{RoundsPlayed: 1}},
			{SteamId: enemy, Name: "enemy", Team: 0, Totals: &parsev1.Totals{RoundsPlayed: 2}},
		},
		Absent: []*parsev1.AbsentPlayer{{SteamId: absent, Name: "absent", Team: 0}},
		Rounds: []*parsev1.Round{
			{Number: 1, WinnerTeam: 1, WinnerSide: tfparserv1.Side_SIDE_CT, ScoresAfter: []int32{0, 1}, Signature: 11, Players: []*parsev1.RoundPlayer{
				{SteamId: me, Team: 1, Side: tfparserv1.Side_SIDE_CT, Kills: 2, Survived: true}, {SteamId: mate, Team: 1, Side: tfparserv1.Side_SIDE_CT}, {SteamId: enemy, Team: 0, Side: tfparserv1.Side_SIDE_T}}},
			{Number: 2, WinnerTeam: 0, WinnerSide: tfparserv1.Side_SIDE_CT, ScoresAfter: []int32{1, 1}, Signature: 12, Players: []*parsev1.RoundPlayer{
				{SteamId: me, Team: 1, Side: tfparserv1.Side_SIDE_T, Kills: 1, Deaths: 1}, {SteamId: enemy, Team: 0, Side: tfparserv1.Side_SIDE_CT, Survived: true}}},
		},
	}
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	if err := st.SaveParse(ctx, id, res); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, id); err != nil {
		t.Fatal(err)
	}
	return st
}

// TestMatchService reads the stored match back through the service.
// absent disconnected from storeWithMatch's match before it started.
const absent = 76561198000000099

func TestMatchService(t *testing.T) {
	ctx := context.Background()
	st := storeWithMatch(t)
	svc := &matchService{store: st}

	// Every mode by default: the Wingman match is listed, from my side (team 1).
	list, err := svc.ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: me}))
	if err != nil || len(list.Msg.GetMatches()) != 1 {
		t.Fatalf("list: %v, %v", list, err)
	}
	m := list.Msg.GetMatches()[0]
	if m.GetResult() != tfparserv1.MatchResult_MATCH_RESULT_TIE || m.GetPerspectiveStats().GetKills() != 3 ||
		m.GetPerspectiveStats().GetAdr() != 125 || m.GetPerspectiveStats().GetHsPct() < 33 {
		t.Errorf("summary: %v", m)
	}
	// Someone who didn't play sees nothing; a neutral view sees the match.
	if l, _ := svc.ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: 42})); len(l.Msg.GetMatches()) != 0 {
		t.Error("a player who didn't play sees the match")
	}

	got, err := svc.GetMatch(ctx, connect.NewRequest(&tfparserv1.GetMatchRequest{Id: m.GetId(), PerspectiveSteamId: me}))
	if err != nil {
		t.Fatal(err)
	}
	teams := got.Msg.GetTeams()
	if len(teams) != 2 || len(teams[0].GetPlayers()) != 2 || teams[0].GetPlayers()[0].GetSteamId() != me {
		t.Fatalf("my team should come first: %v", teams)
	}
	// Who never played a round is on the scoreboard, last and without stats, and no match
	// counts for them.
	if ps := teams[1].GetPlayers(); len(ps) != 2 || ps[1].GetSteamId() != absent || ps[1].GetName().GetInMatch() != "absent" || ps[1].GetStats() != nil || len(ps[1].GetPlayedRounds()) != 0 {
		t.Errorf("the absent player should be on the scoreboard: %v", ps)
	}
	if s, err := (&playerService{store: svc.store}).GetPlayerStats(ctx, connect.NewRequest(&tfparserv1.GetPlayerStatsRequest{SteamId: absent})); err != nil || s.Msg.GetMatches() != 0 {
		t.Errorf("the absent player's stats: %v, %v", s, err)
	}
	// The sides and the halves add up to the match; nothing for a part not played.
	for _, team := range teams {
		for _, p := range team.GetPlayers() {
			all := p.GetStats()
			for name, parts := range map[string][]*tfparserv1.PartStats{"sides": {p.GetCt(), p.GetT()}, "halves": {p.GetFirstHalf(), p.GetSecondHalf()}} {
				a, b := parts[0].GetStats(), parts[1].GetStats()
				if a.GetKills()+b.GetKills() != all.GetKills() || a.GetDeaths()+b.GetDeaths() != all.GetDeaths() || a.GetRoundsPlayed()+b.GetRoundsPlayed() != all.GetRoundsPlayed() {
					t.Errorf("%s of %d: %v and %v, match %v", name, p.GetSteamId(), a, b, all)
				}
			}
			if p.GetOvertime() != nil {
				t.Errorf("no overtime was played: %v", p.GetOvertime())
			}
		}
	}
	if p := teams[0].GetPlayers()[1]; p.GetCt() == nil || p.GetT() != nil || p.GetFirstHalf() == nil || p.GetSecondHalf() != nil {
		t.Errorf("mate played round 1, as CT, only: %v", p)
	}
	if r := teams[0].GetPlayers()[1].GetPlayedRounds(); len(r) != 1 || r[0].GetFirst() != 1 || r[0].GetLast() != 1 {
		t.Errorf("mate played round 1 only: %v", r)
	}

	rounds, err := svc.ListRounds(ctx, connect.NewRequest(&tfparserv1.ListRoundsRequest{MatchId: m.GetId(), PerspectiveSteamId: me}))
	if err != nil || len(rounds.Msg.GetRounds()) != 2 {
		t.Fatalf("rounds: %v, %v", rounds, err)
	}
	if r := rounds.Msg.GetRounds()[0]; !r.GetWonByPerspectiveTeam() || r.GetPerspectiveKills() != 2 || len(r.GetKills()) == 0 || r.GetOwnScoreAfter() != 1 {
		t.Errorf("round 1: %v", r)
	}

	if _, err := svc.GetMatch(ctx, connect.NewRequest(&tfparserv1.GetMatchRequest{Id: "999"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("unknown match: %v", err)
	}
	if _, err := svc.GetRound(ctx, connect.NewRequest(&tfparserv1.GetRoundRequest{MatchId: m.GetId(), Number: 9})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("unknown round: %v", err)
	}
}

func TestPlayerService(t *testing.T) {
	ctx := context.Background()
	svc := &playerService{store: storeWithMatch(t)}

	stats, err := svc.GetPlayerStats(ctx, connect.NewRequest(&tfparserv1.GetPlayerStatsRequest{SteamId: me}))
	if err != nil {
		t.Fatal(err)
	}
	if s := stats.Msg; s.GetMatches() != 1 || s.GetTies() != 1 || s.GetKills() != 3 || s.GetKdRatio() != 3 || s.GetAdr() != 125 || s.GetWinPct() != 0 {
		t.Errorf("stats: %v", s)
	}
	// No matches: counts are zero and rates unset.
	stats, err = svc.GetPlayerStats(ctx, connect.NewRequest(&tfparserv1.GetPlayerStatsRequest{
		SteamId: me, Filter: &tfparserv1.MatchFilter{Maps: []string{"de_dust2"}},
	}))
	if err != nil || stats.Msg.GetMatches() != 0 || stats.Msg.KdRatio != nil || stats.Msg.Adr != nil {
		t.Errorf("no matches: %v, %v", stats.Msg, err)
	}

	h2h, err := svc.GetHeadToHead(ctx, connect.NewRequest(&tfparserv1.GetHeadToHeadRequest{SteamId: me, OtherSteamId: enemy}))
	if err != nil || h2h.Msg.GetMatchesAsOpponents() != 1 || h2h.Msg.GetTiesAsOpponents() != 1 || h2h.Msg.GetMatchesAsTeammates() != 0 {
		t.Errorf("head to head: %v, %v", h2h.Msg, err)
	}

	for query, want := range map[string]uint64{
		"MAT": mate, "76561198000000003": enemy, "https://steamcommunity.com/profiles/76561198000000001/": me,
	} {
		got, err := svc.SearchPlayers(ctx, connect.NewRequest(&tfparserv1.SearchPlayersRequest{Query: query}))
		if err != nil || len(got.Msg.GetPlayers()) == 0 || got.Msg.GetPlayers()[0].GetSteamId() != want {
			t.Errorf("search %q: %v, %v", query, got, err)
		}
	}
	if _, err := svc.SearchPlayers(ctx, connect.NewRequest(&tfparserv1.SearchPlayersRequest{Query: "steamcommunity.com/id/someone"})); connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("custom URL offline: %v", err)
	}

	p, err := svc.GetPlayer(ctx, connect.NewRequest(&tfparserv1.GetPlayerRequest{SteamId: me}))
	if err != nil || p.Msg.GetCurrentName() != "me" || p.Msg.GetMatchCount() != 1 {
		t.Errorf("player: %v, %v", p, err)
	}
	if _, err := svc.GetPlayer(ctx, connect.NewRequest(&tfparserv1.GetPlayerRequest{SteamId: 1})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("unknown player: %v", err)
	}
}

// TestMissedMatches lists matches known only from the Game Coordinator among the others:
// what it told, with filters and sorting, and not once the match is in the library.
func TestMissedMatches(t *testing.T) {
	ctx := context.Background()
	st := storeWithMatch(t)
	svc := &matchService{store: st}
	at := time.Date(2026, 11, 10, 20, 0, 0, 0, time.UTC)
	players := []store.MissedPlayer{
		{SteamID: me, Team: 0, Kills: 20, Assists: 3, Deaths: 10, Score: 50, MVPs: 4},
		{SteamID: mate, Team: 0, Kills: 5},
		{SteamID: enemy, Team: 1, Kills: 7},
	}
	record := func(code string, state int, at time.Time, summary *store.MissedMatch) {
		t.Helper()
		if err := st.RecordDownload(ctx, store.Download{ShareCode: code, MatchID: 1, PlayedAt: at, State: state, Summary: summary}); err != nil {
			t.Fatal(err)
		}
	}
	record("failed", store.DownloadFailed, at, &store.MissedMatch{Scores: [2]int32{13, 6}, DurationMs: 1600_000, Players: players})
	record("expired, others", store.DownloadExpired, at.Add(-time.Hour), &store.MissedMatch{Scores: [2]int32{9, 13},
		Mode: int32(tfparserv1.GameMode_GAME_MODE_WINGMAN), Players: []store.MissedPlayer{{SteamID: 42}}})
	record("downloaded", store.Downloaded, at, &store.MissedMatch{Players: players})
	record("expired, no info", store.DownloadExpired, at, nil)

	list := func(req *tfparserv1.ListMatchesRequest) []*tfparserv1.MatchSummary {
		t.Helper()
		res, err := svc.ListMatches(ctx, connect.NewRequest(req))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetMatches()
	}
	got := list(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: me})
	if len(got) != 2 {
		t.Fatalf("my list has %d matches, want the parsed one and the failed one", len(got))
	}
	m := got[0] // newest first; the parsed match has no date
	s := m.GetPerspectiveStats()
	if m.GetDemoUnavailable() != tfparserv1.DemoUnavailable_DEMO_UNAVAILABLE_DOWNLOAD_FAILED || m.GetOwnScore() != 13 ||
		m.GetOpponentScore() != 6 || m.GetResult() != tfparserv1.MatchResult_MATCH_RESULT_WIN || m.GetMap() != "" ||
		m.GetStartTime().AsTime() != at || m.GetDuration().AsDuration() != 1600*time.Second || m.GetSource() != tfparserv1.MatchSource_MATCH_SOURCE_VALVE ||
		s.GetKills() != 20 || s.GetAssists() != 3 || s.GetDeaths() != 10 || s.GetScore() != 50 || s.GetMvps() != 4 ||
		s.GetKdRatio() != 2 || s.HsPct != nil || s.Adr != nil || m.GetPerspectiveRank() != nil {
		t.Errorf("failed match: %v", m)
	}
	if got[1].GetDemoUnavailable() != tfparserv1.DemoUnavailable_DEMO_UNAVAILABLE_UNSPECIFIED {
		t.Errorf("parsed match: %v", got[1])
	}
	if n := len(list(&tfparserv1.ListMatchesRequest{})); n != 3 {
		t.Errorf("neutral view: %d matches, want 3", n)
	}

	// Page numbers: the total counts the matches without a demo too, and skip jumps to a page.
	res, err := svc.ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: me, PageSize: 1, Skip: 1}))
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Msg; r.GetTotalSize() != 2 || len(r.GetMatches()) != 1 || r.GetMatches()[0].GetId() != got[1].GetId() || r.GetNextPageToken() != "" {
		t.Errorf("second page of one: total %d, %d rows, next %q", r.GetTotalSize(), len(r.GetMatches()), r.GetNextPageToken())
	}
	if _, err := svc.ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{Skip: -1})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("negative skip: %v", err)
	}

	// Filters: no map or mode is known (but Wingman), teammates and opponents are.
	for _, tc := range []struct {
		name   string
		filter *tfparserv1.MatchFilter
		want   int
	}{
		{"map", &tfparserv1.MatchFilter{Maps: []string{"de_nuke"}}, 1},
		{"premier", &tfparserv1.MatchFilter{Modes: []tfparserv1.GameMode{tfparserv1.GameMode_GAME_MODE_PREMIER}}, 0},
		{"faceit", &tfparserv1.MatchFilter{Sources: []tfparserv1.MatchSource{tfparserv1.MatchSource_MATCH_SOURCE_FACEIT}}, 0},
		{"with mate", &tfparserv1.MatchFilter{PlayedWith: []uint64{mate}}, 2},
		{"against mate", &tfparserv1.MatchFilter{PlayedAgainst: []uint64{mate}}, 0},
		{"against enemy", &tfparserv1.MatchFilter{PlayedAgainst: []uint64{enemy}}, 2},
		{"recent", &tfparserv1.MatchFilter{Range: &tfparserv1.MatchFilter_Period{Period: tfparserv1.Period_PERIOD_RECENT}}, 2},
		{"available", &tfparserv1.MatchFilter{Demos: tfparserv1.DemoFilter_DEMO_FILTER_AVAILABLE}, 1},
		{"unavailable", &tfparserv1.MatchFilter{Demos: tfparserv1.DemoFilter_DEMO_FILTER_UNAVAILABLE}, 1},
		{"unavailable with mate", &tfparserv1.MatchFilter{Demos: tfparserv1.DemoFilter_DEMO_FILTER_UNAVAILABLE, PlayedWith: []uint64{mate}}, 1},
		{"unavailable on a map", &tfparserv1.MatchFilter{Demos: tfparserv1.DemoFilter_DEMO_FILTER_UNAVAILABLE, Maps: []string{"de_nuke"}}, 0},
		{"download failed", &tfparserv1.MatchFilter{Demos: tfparserv1.DemoFilter_DEMO_FILTER_DOWNLOAD_FAILED}, 1},
		{"expired", &tfparserv1.MatchFilter{Demos: tfparserv1.DemoFilter_DEMO_FILTER_EXPIRED}, 0},
	} {
		if n := len(list(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: me, Filter: tc.filter})); n != tc.want {
			t.Errorf("%s: %d matches, want %d", tc.name, n, tc.want)
		}
	}
	if got := list(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: 42, Filter: &tfparserv1.MatchFilter{
		Modes: []tfparserv1.GameMode{tfparserv1.GameMode_GAME_MODE_WINGMAN}}}); len(got) != 1 ||
		got[0].GetDemoUnavailable() != tfparserv1.DemoUnavailable_DEMO_UNAVAILABLE_EXPIRED || got[0].GetResult() != tfparserv1.MatchResult_MATCH_RESULT_LOSS {
		t.Errorf("Wingman for player 42: %v", got)
	}
	if got := list(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: me, Sort: &tfparserv1.MatchSort{
		Field: tfparserv1.MatchSort_FIELD_KILLS, Ascending: true}}); len(got) != 2 || got[0].GetPerspectiveStats().GetKills() != 3 {
		t.Errorf("by kills: %v", got)
	}

	// The profile counts the match and its result, not the Game Coordinator's numbers.
	players2 := &playerService{store: st}
	stats, err := players2.GetPlayerStats(ctx, connect.NewRequest(&tfparserv1.GetPlayerStatsRequest{SteamId: me}))
	if err != nil || stats.Msg.GetMatches() != 2 || stats.Msg.GetWins() != 1 || stats.Msg.GetTies() != 1 ||
		stats.Msg.GetWinPct() != 50 || stats.Msg.GetKills() != 3 || !stats.Msg.GetDates().GetStart().AsTime().Equal(at) {
		t.Errorf("stats: %v, %v", stats.Msg, err)
	}
	if stats, err := players2.GetPlayerStats(ctx, connect.NewRequest(&tfparserv1.GetPlayerStatsRequest{SteamId: me,
		Filter: &tfparserv1.MatchFilter{Maps: []string{"de_nuke"}}})); err != nil || stats.Msg.GetMatches() != 1 {
		t.Errorf("stats on a map: %v, %v", stats.Msg, err)
	}
	if stats, err := players2.GetPlayerStats(ctx, connect.NewRequest(&tfparserv1.GetPlayerStatsRequest{SteamId: me,
		Filter: &tfparserv1.MatchFilter{Demos: tfparserv1.DemoFilter_DEMO_FILTER_UNAVAILABLE}})); err != nil ||
		stats.Msg.GetMatches() != 1 || stats.Msg.GetWins() != 1 || stats.Msg.GetKills() != 0 || stats.Msg.KdRatio != nil {
		t.Errorf("stats without the demos: %v, %v", stats.Msg, err)
	}
	if got := list(&tfparserv1.ListMatchesRequest{Filter: &tfparserv1.MatchFilter{Demos: tfparserv1.DemoFilter_DEMO_FILTER_EXPIRED}}); len(got) != 1 ||
		got[0].GetDemoUnavailable() != tfparserv1.DemoUnavailable_DEMO_UNAVAILABLE_EXPIRED {
		t.Errorf("expired, neutral view: %v", got)
	}

	// "Try again": only a failed download, by its row's ID.
	var asked []string
	svc.tryAgain = func(code string) { asked = append(asked, code) }
	retry := func(id string) error {
		_, err := svc.RetryDownload(ctx, connect.NewRequest(&tfparserv1.RetryDownloadRequest{MatchId: id}))
		return err
	}
	if err := retry(m.GetId()); err != nil || len(asked) != 1 || asked[0] != "failed" {
		t.Errorf("try again: %v, asked %v", err, asked)
	}
	for id, code := range map[string]connect.Code{"-2": connect.CodeFailedPrecondition, "-99": connect.CodeNotFound,
		"1": connect.CodeInvalidArgument, "x": connect.CodeInvalidArgument} {
		if err := retry(id); connect.CodeOf(err) != code {
			t.Errorf("try again %s: %v, want %v", id, err, code)
		}
	}
	// "Check again": an expired demo with its link.
	if err := st.RecordDownload(ctx, store.Download{ShareCode: "expired, link", MatchID: 2, PlayedAt: at.Add(-2 * time.Hour),
		State: store.DownloadExpired, DemoURL: "http://replay1.valve.net/730/2_1.dem.bz2", Summary: &store.MissedMatch{Scores: [2]int32{13, 2}}}); err != nil {
		t.Fatal(err)
	}
	var linked *tfparserv1.MatchSummary
	for _, m := range list(&tfparserv1.ListMatchesRequest{Filter: &tfparserv1.MatchFilter{Demos: tfparserv1.DemoFilter_DEMO_FILTER_EXPIRED}}) {
		if m.GetCanCheckAgain() {
			if linked != nil {
				t.Errorf("two expired matches can be checked again: %v", m)
			}
			linked = m
		}
	}
	if linked == nil || linked.GetOwnScore() != 13 {
		t.Fatalf("the expired match with a link: %v", linked)
	}
	if err := retry(linked.GetId()); err != nil || len(asked) != 2 || asked[1] != "expired, link" {
		t.Errorf("check again: %v, asked %v", err, asked)
	}
	svc.tryAgain = nil

	if _, err := svc.ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{Filter: &tfparserv1.MatchFilter{Demos: 7}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("unknown demos filter: %v", err)
	}

	// Recent form is the last n matches with or without their demo; the demos filter then picks
	// among them. The failed match is newer than the undated parsed one.
	for _, tc := range []struct {
		demos int
		want  []int64
	}{{store.DemosAll, []int64{-1}}, {store.DemosUnavailable, []int64{-1}}, {store.DemosAvailable, nil}} {
		rows, _, err := st.ListMatches(ctx, store.MatchFilter{Perspective: int64(me), Recent: 1, Demos: tc.demos}, store.SortDate, false, 0, 10)
		var ids []int64
		for _, r := range rows {
			ids = append(ids, r.ID)
		}
		if err != nil || !slices.Equal(ids, tc.want) {
			t.Errorf("last match, demos %d: %v, %v; want %v", tc.demos, ids, err, tc.want)
		}
	}

	h2h, err := players2.GetHeadToHead(ctx, connect.NewRequest(&tfparserv1.GetHeadToHeadRequest{SteamId: me, OtherSteamId: enemy}))
	if err != nil || h2h.Msg.GetMatchesAsOpponents() != 2 || h2h.Msg.GetWinsAsOpponents() != 1 || h2h.Msg.GetTiesAsOpponents() != 1 ||
		h2h.Msg.GetMatchesAsTeammates() != 0 {
		t.Errorf("head to head: %v, %v", h2h.Msg, err)
	}

	// Its scoreboard: what the Game Coordinator told, the perspective player's team first.
	detail, err := svc.GetMatch(ctx, connect.NewRequest(&tfparserv1.GetMatchRequest{Id: m.GetId(), PerspectiveSteamId: enemy}))
	if teams := detail.Msg.GetTeams(); err != nil || len(teams) != 2 || len(teams[0].GetPlayers()) != 1 || len(teams[1].GetPlayers()) != 2 ||
		teams[0].GetScore() != 6 || teams[1].GetPlayers()[0].GetStats().GetKills() != 20 || teams[1].GetPlayers()[0].GetStats().Adr != nil {
		t.Errorf("GetMatch of a missed match: %v, %v", detail, err)
	}
	if _, err := svc.GetMatch(ctx, connect.NewRequest(&tfparserv1.GetMatchRequest{Id: "-99"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("GetMatch of an unknown missed match: %v", err)
	}

	// The demo turned up (downloaded in CS2): the parsed match replaces the row.
	id, _, _ := st.AddDemo(ctx, []byte("demo")) // the parsed match's demo
	if err := st.SetDemoDate(ctx, id, at.Add(10*time.Minute), store.DateFromInfo); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got := list(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: me}); len(got) != 1 || got[0].GetDemoUnavailable() != 0 {
		t.Errorf("after the demo turned up: %v", got)
	}
}

func TestListFilterOptions(t *testing.T) {
	ctx := context.Background()
	svc := &matchService{store: storeWithMatch(t)}
	for _, tc := range []struct {
		perspective uint64
		maps        int
	}{{me, 1}, {0, 1}, {42, 0}} {
		res, err := svc.ListFilterOptions(ctx, connect.NewRequest(&tfparserv1.ListFilterOptionsRequest{PerspectiveSteamId: tc.perspective}))
		if err != nil {
			t.Fatal(err)
		}
		o := res.Msg
		if len(o.GetMaps()) != tc.maps {
			t.Errorf("perspective %d: maps %v", tc.perspective, o.GetMaps())
			continue
		}
		if tc.maps == 1 && (o.GetMaps()[0].GetMap() != "de_nuke" || o.GetMaps()[0].GetMatches() != 1 ||
			len(o.GetModes()) != 1 || o.GetModes()[0].GetMode() != tfparserv1.GameMode_GAME_MODE_WINGMAN) {
			t.Errorf("perspective %d: %v", tc.perspective, o)
		}
	}
}

// TestGameFilter: the fixture's match is CS2; the game filter keeps it for CS2 and both
// games, drops it for CS:GO, and the filter options count it per game whatever the game asked.
func TestGameFilter(t *testing.T) {
	ctx := context.Background()
	svc := &matchService{store: storeWithMatch(t)}
	for _, tc := range []struct {
		game tfparserv1.Game
		n    int
	}{{tfparserv1.Game_GAME_UNSPECIFIED, 1}, {tfparserv1.Game_GAME_CS2, 1}, {tfparserv1.Game_GAME_CSGO, 0}} {
		res, err := svc.ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: me,
			Filter: &tfparserv1.MatchFilter{Game: tc.game}}))
		if err != nil || len(res.Msg.GetMatches()) != tc.n {
			t.Errorf("%v: %v %v", tc.game, res, err)
		}
		o, err := svc.ListFilterOptions(ctx, connect.NewRequest(&tfparserv1.ListFilterOptionsRequest{PerspectiveSteamId: me, Game: tc.game}))
		if err != nil {
			t.Fatal(err)
		}
		if len(o.Msg.GetMaps()) != tc.n || len(o.Msg.GetGames()) != 1 || o.Msg.GetGames()[0].GetGame() != tfparserv1.Game_GAME_CS2 ||
			o.Msg.GetGames()[0].GetMatches() != 1 {
			t.Errorf("%v: options %v", tc.game, o.Msg)
		}
	}
}

func TestMatchFilesAndReparse(t *testing.T) {
	ctx := context.Background()
	st := storeWithMatch(t)
	matches := &matchService{store: st}
	lib := &libraryService{ctx: ctx, store: st}
	list, err := matches.ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: me}))
	if err != nil || len(list.Msg.GetMatches()) != 1 {
		t.Fatal(list, err)
	}
	id := list.Msg.GetMatches()[0].GetId()

	// The fixture's demo has no file yet: nothing to show or reparse.
	files, err := lib.ListMatchFiles(ctx, connect.NewRequest(&tfparserv1.ListMatchFilesRequest{MatchId: id}))
	if err != nil || len(files.Msg.GetFiles()) != 0 {
		t.Fatalf("files without any: %v, %v", files, err)
	}
	reparse := func() int32 {
		t.Helper()
		r, err := lib.ReparseMatches(ctx, connect.NewRequest(&tfparserv1.ReparseMatchesRequest{
			Target: &tfparserv1.ReparseMatchesRequest_MatchIds{MatchIds: &tfparserv1.MatchIds{Ids: []string{id}}}}))
		if err != nil {
			t.Fatal(err)
		}
		return r.Msg.GetQueued()
	}
	if n := reparse(); n != 0 {
		t.Errorf("reparse without a file queued %d", n)
	}

	if err := st.SaveFile(ctx, store.File{Path: "/demos/a.dem", Size: 123, ModifiedAt: time.Now(), DemoID: 1}); err != nil {
		t.Fatal(err)
	}
	files, err = lib.ListMatchFiles(ctx, connect.NewRequest(&tfparserv1.ListMatchFilesRequest{MatchId: id}))
	if err != nil || len(files.Msg.GetFiles()) != 1 {
		t.Fatalf("files: %v, %v", files, err)
	}
	if f := files.Msg.GetFiles()[0]; f.GetPath() != "/demos/a.dem" || !f.GetPrimary() || !f.GetPresent() || f.GetKind() != tfparserv1.DemoFile_KIND_SERVER || len(f.GetBlake3()) == 0 {
		t.Errorf("file: %v", f)
	}
	if n := reparse(); n != 1 {
		t.Errorf("reparse queued %d, want 1", n)
	}
	q, err := st.Queue(ctx, 1, nil, nil, "")
	if err != nil || len(q) != 1 || !q[0].Outdated {
		t.Errorf("queue after reparse: %+v, %v", q, err)
	}
	// The data stays until the new parse replaces it.
	if m, _ := matches.GetMatch(ctx, connect.NewRequest(&tfparserv1.GetMatchRequest{Id: id, PerspectiveSteamId: me})); m.Msg.GetSummary().GetParseState() != tfparserv1.ParseState_PARSE_STATE_OUTDATED {
		t.Errorf("state after reparse: %v", m.Msg.GetSummary().GetParseState())
	}
	if _, err := lib.ListMatchFiles(ctx, connect.NewRequest(&tfparserv1.ListMatchFilesRequest{MatchId: "999"})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("unknown match: %v", err)
	}
}

func TestMapStats(t *testing.T) {
	ctx := context.Background()
	svc := &playerService{store: storeWithMatch(t)}
	res, err := svc.GetMapStats(ctx, connect.NewRequest(&tfparserv1.GetMapStatsRequest{SteamId: me}))
	if err != nil || len(res.Msg.GetMaps()) != 1 {
		t.Fatalf("%v, %v", res, err)
	}
	// The fixture's Nuke: a 1–1 tie, one round won and one lost by my team.
	m := res.Msg.GetMaps()[0]
	if m.GetMap() != "de_nuke" || m.GetMatches() != 1 || m.GetTies() != 1 || m.GetRoundsWon() != 1 || m.GetRoundsLost() != 1 ||
		m.GetWinPct() != 0 || m.GetRoundWinPct() != 50 {
		t.Errorf("map: %v", m)
	}
	// Round 1 won as CT; round 2 the enemy won as CT, so lost as T. Averages: 3 kills, 1 death,
	// 1 headshot, 250 damage over 2 rounds.
	if m.GetCtRoundsWon() != 1 || m.GetCtRoundsLost() != 0 || m.GetTRoundsWon() != 0 || m.GetTRoundsLost() != 1 ||
		m.GetCtRoundWinPct() != 100 || m.GetTRoundWinPct() != 0 || m.GetKdRatio() != 3 || m.GetAdr() != 125 ||
		m.GetHsPct() < 33 || m.GetHsPct() > 34 || m.KastPct == nil {
		t.Errorf("sides and averages: %v", m)
	}
	// Filters apply: another map leaves nothing.
	res, _ = svc.GetMapStats(ctx, connect.NewRequest(&tfparserv1.GetMapStatsRequest{SteamId: me, Filter: &tfparserv1.MatchFilter{Maps: []string{"de_dust2"}}}))
	if len(res.Msg.GetMaps()) != 0 {
		t.Errorf("filtered: %v", res.Msg.GetMaps())
	}
}

// TestMapWinRecordService: the fixture's only match is Wingman, so the library has no Premier pool
// and the player no rating; the store tests cover the counting.
func TestMapWinRecordService(t *testing.T) {
	ctx := context.Background()
	svc := &playerService{store: storeWithMatch(t)}
	res, err := svc.GetMapWinRecord(ctx, connect.NewRequest(&tfparserv1.GetMapWinRecordRequest{SteamId: me}))
	if err != nil {
		t.Fatal(err)
	}
	if r := res.Msg; r.GetSeason() != int32(len(premierSeasons)) || r.GetRated() || len(r.GetMaps()) != 0 || r.GetWindow() != mapWinWindow {
		t.Errorf("%v", r)
	}
	if _, err := svc.GetMapWinRecord(ctx, connect.NewRequest(&tfparserv1.GetMapWinRecordRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("no steam_id: %v", err)
	}
}

func TestShownDates(t *testing.T) {
	now := time.Date(2026, 11, 18, 15, 0, 0, 0, time.UTC)
	first, last := now.AddDate(0, -2, 0), now.AddDate(0, 0, -2)
	week := now.AddDate(0, 0, -2)
	some := &store.PlayerStats{First: first, Last: last}
	for _, tc := range []struct {
		name       string
		f          store.MatchFilter
		st         *store.PlayerStats
		start, end time.Time // zero start: no dates
	}{
		{"period", store.MatchFilter{From: week}, some, week, now},
		{"period, no matches", store.MatchFilter{From: week}, &store.PlayerStats{}, week, now},
		{"date range", store.MatchFilter{From: week, To: week.AddDate(0, 0, 1)}, some, week, week.AddDate(0, 0, 1)},
		{"recent", store.MatchFilter{Recent: 10}, some, first, last.Add(time.Millisecond)},
		{"all time", store.MatchFilter{}, some, first, now},
		{"nothing", store.MatchFilter{}, &store.PlayerStats{}, time.Time{}, time.Time{}},
	} {
		got := shownDates(tc.f, tc.st, now)
		if tc.start.IsZero() {
			if got != nil {
				t.Errorf("%s: %v, want none", tc.name, got)
			}
			continue
		}
		if got == nil || !got.GetStart().AsTime().Equal(tc.start) || !got.GetEnd().AsTime().Equal(tc.end) {
			t.Errorf("%s: %v, want %v – %v", tc.name, got, tc.start, tc.end)
		}
	}
}

func TestNumberedSeasons(t *testing.T) {
	now := time.Date(2026, 11, 18, 15, 0, 0, 0, time.UTC)
	season := func(n int32) *tfparserv1.MatchFilter {
		return &tfparserv1.MatchFilter{Range: &tfparserv1.MatchFilter_PremierSeason{PremierSeason: n}}
	}
	f, err := matchFilter(season(2), 0, now)
	if err != nil || !f.From.Equal(premierSeasons[1]) || !f.To.Equal(premierSeasons[2]) {
		t.Errorf("season 2: %v – %v, %v", f.From, f.To, err)
	}
	f, err = matchFilter(season(5), 0, now)
	if err != nil || !f.From.Equal(premierSeasons[4]) || !f.To.IsZero() {
		t.Errorf("season 5, the current one: %v – %v, %v", f.From, f.To, err)
	}
	for _, n := range []int32{0, -1, 6} {
		if _, err := matchFilter(season(n), 0, now); connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("season %d: %v", n, err)
		}
	}
	// Before season 5 began, season 4 was the current one and 5 didn't exist.
	before := premierSeasons[4].Add(-time.Hour)
	if _, end, ok := premierSeason(4, before); !ok || !end.IsZero() {
		t.Errorf("season 4 before season 5: end %v, %v", end, ok)
	}
	if _, _, ok := premierSeason(5, before); ok {
		t.Error("season 5 before it began")
	}
	if d := shownDates(f, &store.PlayerStats{}, now); !d.GetStart().AsTime().Equal(premierSeasons[4]) || !d.GetEnd().AsTime().Equal(now) {
		t.Errorf("season 5's dates: %v", d)
	}

	res, err := (&matchService{store: storeWithMatch(t)}).ListFilterOptions(context.Background(), connect.NewRequest(&tfparserv1.ListFilterOptionsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	s := res.Msg.GetPremierSeasons()
	if len(s) != len(premierSeasons) || s[0].GetNumber() != 1 || !s[0].GetEnd().AsTime().Equal(premierSeasons[1]) || s[len(s)-1].End != nil {
		t.Errorf("seasons: %v", s)
	}
}

func TestMatchParts(t *testing.T) {
	// sides says team 0's side, round by round.
	rounds := func(from int32, sides string) []store.RoundRow {
		var out []store.RoundRow
		for i, c := range sides {
			out = append(out, store.RoundRow{Number: from + int32(i), Team0Side: map[rune]int32{'c': 1, 't': 2}[c]})
		}
		return out
	}
	c, d := strings.Repeat("c", 12), strings.Repeat("t", 12)
	for _, x := range []struct {
		name         string
		rounds       []store.RoundRow
		a, b, extras int32 // where each part ends; 0 without it
	}{
		{"regulation", rounds(1, c+"ttttt"), 12, 24, 0},
		{"overtime", rounds(1, c+d+"tttccc"), 12, 24, store.WholeMatch.To},
		{"MR15", rounds(1, c+"ccc"+d+"tttt"), 15, 30, store.WholeMatch.To},
		{"no halftime", rounds(1, "ccccc"), 0, 0, 0},
		{"recorded from the second half", rounds(14, "ttttttttttt"+"tttccc"), 0, 0, 0},
		{"nothing", nil, 0, 0, 0},
	} {
		a, b, o := matchParts(x.rounds)
		if a.To != x.a || b.To != x.b || o.To != x.extras {
			t.Errorf("%s: %v, %v, %v", x.name, a, b, o)
		}
	}
}
