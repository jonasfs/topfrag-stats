package server

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	downloadv1 "topfrag.org/tfparser/core/gen/tfparser/download/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/store"
)

const historyPlayer = 76561197960265728 + 1

// TestSteamHistory reads Steam's match history with a fake downloader and from a saved page:
// the matches are listed, open, and count in results but not in performance.
func TestSteamHistory(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sec := secrets.InFileFor(t.TempDir())
	srv, err := New(ctx, st, dir, 0, Options{Secrets: sec, DownloaderPath: os.Args[0]})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); srv.Run(ctx) }()
	defer func() { cancel(); <-done }()
	url := "http://" + srv.Addr()
	client := tfparserv1connect.NewSteamServiceClient(http.DefaultClient, url)
	t.Setenv("TFPARSER_FAKE_DOWNLOADER", "history")

	status := func() *tfparserv1.GetSteamHistoryResponse {
		t.Helper()
		res, err := client.GetSteamHistory(ctx, connect.NewRequest(&tfparserv1.GetSteamHistoryRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	start := func() error {
		_, err := client.StartSteamHistory(ctx, connect.NewRequest(&tfparserv1.StartSteamHistoryRequest{}))
		return err
	}
	run := func() *tfparserv1.GetSteamHistoryResponse {
		t.Helper()
		if err := start(); err != nil {
			t.Fatal(err)
		}
		if s := srv.system.status(); status().GetRunning() && s.GetSteamHistory() == nil {
			t.Error("the daemon's status doesn't show the running import")
		}
		for range 500 {
			if s := status(); !s.GetRunning() {
				if srv.system.status().GetSteamHistory() != nil {
					t.Error("the daemon's status still shows an import")
				}
				return s
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("the import doesn't end")
		return nil
	}

	if s := status(); s.GetAccess() != tfparserv1.GetSteamHistoryResponse_ACCESS_NO_LOGIN || connect.CodeOf(start()) != connect.CodeFailedPrecondition {
		t.Errorf("without a login: %v", s)
	}
	sec.Set(secrets.RefreshToken, "eyJ.secret.token")
	st.SetValue(ctx, gcAccountKey, "someone")
	st.SetValue(ctx, gcSteamIDKey, "76561197960265729")
	if s := status(); s.GetAccess() != tfparserv1.GetSteamHistoryResponse_ACCESS_OTHER_ACCOUNT || connect.CodeOf(start()) != connect.CodeFailedPrecondition {
		t.Errorf("another account: %v", s)
	}
	if err := st.LinkAccount(ctx, historyPlayer, "CSGO-x", 1); err != nil {
		t.Fatal(err)
	}

	// It fails in the first tab: the match read before that stays, the tab is read again.
	if s := run(); s.GetFailed() == "" || s.GetResult().GetAdded() != 1 || s.GetLastFinishedAt() != nil {
		t.Errorf("failed import: %v", s)
	}
	t.Setenv("TFPARSER_FAKE_READY", "1")
	if s := run(); s.GetFailed() != "" || s.GetResult().GetMatches() != 4 || s.GetResult().GetAdded() != 3 || s.GetLastFinishedAt() == nil {
		t.Errorf("import: %v", s)
	}
	if s := run(); s.GetResult().GetMatches() != 3 || s.GetResult().GetAdded() != 0 { // CS:GO's tab isn't read again
		t.Errorf("import again: %v", s)
	}

	page := func(html string) (*tfparserv1.SteamHistoryResult, error) {
		res, err := client.ImportSteamHistoryPage(ctx, connect.NewRequest(&tfparserv1.ImportSteamHistoryPageRequest{Page: []byte(html)}))
		if err != nil {
			return nil, err
		}
		return res.Msg.GetResult(), nil
	}
	at := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	saved := historyPage("Premier Nuke", at) + historyPage("Premier Nuke", time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)) // known already
	if r, err := page(saved); err != nil || r.GetMatches() != 2 || r.GetAdded() != 1 {
		t.Errorf("saved page: %v, %v", r, err)
	}
	if _, err := page("<html>"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("a page without matches: %v", err)
	}

	matches := tfparserv1connect.NewMatchServiceClient(http.DefaultClient, url)
	list, err := matches.ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: historyPlayer,
		Filter: &tfparserv1.MatchFilter{Maps: []string{"de_nuke"}, Modes: []tfparserv1.GameMode{tfparserv1.GameMode_GAME_MODE_PREMIER}}}))
	if err != nil || len(list.Msg.GetMatches()) != 2 {
		t.Fatalf("Premier Nuke matches: %v, %v", list, err)
	}
	m := list.Msg.GetMatches()[0]
	if m.GetDemoUnavailable() != tfparserv1.DemoUnavailable_DEMO_UNAVAILABLE_HISTORY_ONLY || !m.GetStartTime().AsTime().Equal(at) || m.GetMap() != "de_nuke" ||
		m.GetOwnScore() != 13 || m.GetPerspectiveStats().GetKills() != 20 || m.GetPerspectiveStats().GetHsPct() != 50 || m.GetPerspectiveStats().Adr != nil {
		t.Errorf("match: %v", m)
	}
	for demos, want := range map[tfparserv1.DemoFilter]int{tfparserv1.DemoFilter_DEMO_FILTER_HISTORY_ONLY: 5,
		tfparserv1.DemoFilter_DEMO_FILTER_UNAVAILABLE: 5, tfparserv1.DemoFilter_DEMO_FILTER_EXPIRED: 0, tfparserv1.DemoFilter_DEMO_FILTER_AVAILABLE: 0} {
		res, err := matches.ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: historyPlayer,
			Filter: &tfparserv1.MatchFilter{Demos: demos}}))
		if err != nil || len(res.Msg.GetMatches()) != want {
			t.Errorf("%v: %v, %v; want %d matches", demos, res, err, want)
		}
	}
	detail, err := matches.GetMatch(ctx, connect.NewRequest(&tfparserv1.GetMatchRequest{Id: m.GetId(), PerspectiveSteamId: historyPlayer}))
	if err != nil || detail.Msg.GetTeams()[1].GetPlayers()[1].GetName().GetInMatch() != "player 4" {
		t.Errorf("scoreboard: %v, %v", detail, err)
	}
	if rounds, err := matches.ListRounds(ctx, connect.NewRequest(&tfparserv1.ListRoundsRequest{MatchId: m.GetId()})); err != nil || len(rounds.Msg.GetRounds()) != 0 {
		t.Errorf("rounds: %v, %v", rounds, err)
	}
	options, err := matches.ListFilterOptions(ctx, connect.NewRequest(&tfparserv1.ListFilterOptionsRequest{PerspectiveSteamId: historyPlayer}))
	if err != nil || len(options.Msg.GetMaps()) != 4 || len(options.Msg.GetModes()) != 3 || len(options.Msg.GetGames()) != 2 {
		t.Errorf("filter options: %v, %v", options, err)
	}

	players := tfparserv1connect.NewPlayerServiceClient(http.DefaultClient, url)
	stats, err := players.GetPlayerStats(ctx, connect.NewRequest(&tfparserv1.GetPlayerStatsRequest{SteamId: historyPlayer}))
	if s := stats.Msg; err != nil || s.GetMatches() != 5 || s.GetMatchesWithoutDemo() != 5 || s.GetWinPct() != 100 || s.GetKills() != 0 || s.KdRatio != nil {
		t.Errorf("stats: %v, %v", stats, err)
	}
	maps, err := players.GetMapStats(ctx, connect.NewRequest(&tfparserv1.GetMapStatsRequest{SteamId: historyPlayer}))
	if err != nil || len(maps.Msg.GetMaps()) != 4 || maps.Msg.GetMaps()[0].GetMap() != "de_nuke" || maps.Msg.GetMaps()[0].GetWins() != 2 ||
		maps.Msg.GetMaps()[0].GetRoundsWon() != 26 || maps.Msg.GetMaps()[0].KdRatio != nil {
		t.Errorf("maps: %v, %v", maps, err)
	}
	if p, err := players.GetPlayer(ctx, connect.NewRequest(&tfparserv1.GetPlayerRequest{SteamId: historyPlayer + 2})); err != nil || p.Msg.GetCurrentName() != "player 3" {
		t.Errorf("a player only in the history: %v, %v", p, err)
	}
}

// TestSteamHistoryByItself: the history is read without asking once the user's own account is there,
// tried again after a failure, and never after the user stopped it or once it's complete.
func TestSteamHistoryByItself(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sec := secrets.InFileFor(t.TempDir())
	srv, err := New(ctx, st, dir, 0, Options{Secrets: sec, DownloaderPath: os.Args[0]})
	if err != nil {
		t.Fatal(err)
	}
	a := srv.history
	a.settle, a.check, a.retryFirst, a.retryMax = 5*time.Millisecond, 5*time.Millisecond, 20*time.Millisecond, 20*time.Millisecond
	t.Setenv("TFPARSER_FAKE_DOWNLOADER", "history")
	t.Setenv("TFPARSER_FAKE_READY", "1")
	done := make(chan struct{})
	go func() { defer close(done); srv.Run(ctx) }()
	defer func() { cancel(); <-done }()

	const id = "76561197960265729"
	value := func(key string) string { v, _ := st.Value(ctx, key); return v }
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for range 500 {
			if ok() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal(what)
	}
	quiet := func(what string) {
		t.Helper()
		time.Sleep(150 * time.Millisecond)
		if value(historyFinishedKey) != "" || srv.steam.historyStatus() != nil {
			t.Fatal(what)
		}
	}

	quiet("read without a login")
	// Someone else's login: a secondary download account.
	sec.Set(secrets.RefreshToken, "eyJ.secret.token")
	st.SetValue(ctx, gcAccountKey, "someone")
	st.SetValue(ctx, gcSteamIDKey, id)
	quiet("read with another account's login")
	// The user stopped it before.
	st.SetValue(ctx, historyStoppedKey(id), "1")
	if err := st.LinkAccount(ctx, historyPlayer, "CSGO-x", 1); err != nil {
		t.Fatal(err)
	}
	quiet("read after the user stopped it")
	// It starts by itself and fails; the next try gets to the end.
	os.Setenv("TFPARSER_FAKE_READY", "")
	st.SetValue(ctx, historyStoppedKey(id), "")
	failed := func() bool {
		srv.steam.history.mu.Lock()
		defer srv.steam.history.mu.Unlock()
		return srv.steam.history.state.Failed != ""
	}
	waitFor("it doesn't start by itself", failed)
	if value(historyFinishedKey) != "" {
		t.Error("a failed import counts as finished")
	}
	os.Setenv("TFPARSER_FAKE_READY", "1")
	waitFor("it isn't tried again", func() bool { return value(historyFinishedKey) != "" })
	waitFor("it doesn't end", func() bool { return srv.steam.historyStatus() == nil })
	finished := value(historyFinishedKey)
	time.Sleep(150 * time.Millisecond)
	if value(historyFinishedKey) != finished || srv.steam.wantsHistory(ctx) {
		t.Error("a complete history is read again")
	}
}

func TestHistoryPercent(t *testing.T) {
	day := func(y, m int) time.Time { return time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.UTC) }
	now := day(2026, 9)
	tabs := []*downloadv1.HistoryTab{{Name: "matchhistorypremier"}, {Name: "matchhistorywingman", Since: timestamppb.New(day(2026, 7))}}
	for _, c := range []struct {
		done    int
		tab     string
		reached time.Time
		want    int32
	}{
		{0, "matchhistorypremier", time.Time{}, 0},
		{0, "matchhistorypremier", day(2025, 3), 25}, // half of Premier's three years
		{0, "matchhistorypremier", day(2020, 1), 50}, // older than it can be
		{1, "matchhistorypremier", day(2024, 9), 50}, // it ended early
		{1, "matchhistorywingman", day(2026, 8), 75}, // only since the last import
		{2, "matchhistorywingman", day(2026, 7), 100},
	} {
		if got := historyPercent(tabs, c.done, c.tab, c.reached, now); got != c.want {
			t.Errorf("%d done, %s at %v: %d%%, want %d%%", c.done, c.tab, c.reached.Format("2006-01"), got, c.want)
		}
	}
}
