package server

import (
	"context"
	"errors"
	"log"
	"strconv"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	downloadv1 "topfrag.org/tfparser/core/gen/tfparser/download/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/steamhistory"
	"topfrag.org/tfparser/core/internal/store"
)

// historyTabs are the page's tabs with matches the app knows. CS:GO's stopped with CS2: it's
// read from there back, and never again once complete.
var historyTabs = []struct {
	name string
	mode tfparserv1.GameMode
	csgo bool
	// No match is older: when the mode, or the game, came out.
	first time.Time
}{
	{"matchhistorypremier", tfparserv1.GameMode_GAME_MODE_PREMIER, false, cs2Start},
	{"matchhistorycompetitivepermap", tfparserv1.GameMode_GAME_MODE_COMPETITIVE, false, cs2Start},
	{"matchhistorycompetitive", tfparserv1.GameMode_GAME_MODE_COMPETITIVE, true, time.Date(2012, 8, 21, 0, 0, 0, 0, time.UTC)},
	{"matchhistorywingman", tfparserv1.GameMode_GAME_MODE_WINGMAN, false, time.Date(2017, 11, 1, 0, 0, 0, 0, time.UTC)},
}

// cs2Start is before CS2's release and its Premier season.
var cs2Start = time.Date(2023, 9, 1, 0, 0, 0, 0, time.UTC)

// historyPercent is about how much of an import is done: the tabs read to the end, and how far back
// the one being read is, of the way to where it can end. An account that started later ends earlier.
func historyPercent(tabs []*downloadv1.HistoryTab, done int, tab string, reached, now time.Time) int32 {
	if len(tabs) == 0 {
		return 0
	}
	part := 0.0
	for i, t := range tabs {
		if t.GetName() != tab || i < done || reached.IsZero() {
			continue
		}
		from, to := now, time.Time{}
		for _, h := range historyTabs {
			if h.name == tab {
				to = h.first
			}
		}
		if t.GetFrom() != nil {
			from = t.GetFrom().AsTime()
		}
		if t.GetSince() != nil {
			to = t.GetSince().AsTime()
		}
		if from.After(to) {
			part = min(max(from.Sub(reached).Hours()/from.Sub(to).Hours(), 0), 1)
		}
	}
	return int32(100 * (float64(min(done, len(tabs))) + part) / float64(len(tabs)))
}

// CS:GO matchmaking had ended everywhere by then.
var csgoEnd = time.Date(2023, 12, 1, 0, 0, 0, 0, time.UTC)

// historyOverlap is read again on later imports: a match shows up on the page only once it's over.
const historyOverlap = 24 * time.Hour

const historyFinishedKey = "steam_history_finished_at"

// historyTabKey holds the time up to which an account's tab was read completely (ms).
func historyTabKey(steamID, tab string) string { return "steam_history_" + steamID + "_" + tab }

// historyJob is the import running in the background, or the last one.
type historyJob struct {
	mu      sync.Mutex
	cancel  context.CancelFunc // nil when none runs
	state   tfparserv1.GetSteamHistoryResponse
	steamID string // whose history it is
	percent int32  // historyPercent
}

// autoHistory reads an account's history by itself the first time, once the
// download account is the user's own. After that new matches come with their demos, and "Look for
// new matches" reads what's missing.
type autoHistory struct {
	steam *steamService
	busy  func() bool   // the downloads are talking to Steam: one login at a time
	after chan struct{} // closed when the downloads' first match check is over
	kick  chan struct{} // a login or a linked account

	settle, check, retryFirst, retryMax time.Duration // tests shorten them
}

func newAutoHistory(s *steamService, d *downloadManager) *autoHistory {
	return &autoHistory{steam: s, after: d.checked, kick: make(chan struct{}, 1), busy: func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.act.checking || d.act.index > 0
	}, settle: 10 * time.Second, check: time.Minute, retryFirst: time.Hour, retryMax: 24 * time.Hour}
}

// now looks soon, whatever failed before.
func (a *autoHistory) now() {
	select {
	case a.kick <- struct{}{}:
	default:
	}
}

func (a *autoHistory) run(ctx context.Context) {
	select {
	case <-ctx.Done():
		return
	case <-a.after:
	}
	t := time.NewTimer(a.settle)
	defer t.Stop()
	var next time.Time // not before, after a failure
	wait := a.retryFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.kick:
			next, wait = time.Time{}, a.retryFirst
			t.Reset(a.settle) // the downloads' own check starts first
			continue
		case <-t.C:
		}
		t.Reset(a.check)
		if time.Now().Before(next) || a.busy() || !a.steam.wantsHistory(ctx) {
			continue
		}
		if err := a.steam.startHistory(ctx, true); err != nil && ctx.Err() == nil {
			log.Printf("Steam history: %v", err)
		}
		// When it doesn't get to the end, it's tried again later, each time after a longer wait.
		next = time.Now().Add(wait)
		wait = min(2*wait, a.retryMax)
	}
}

// wantsHistory is whether an account's history can be read and never was to the end.
func (s *steamService) wantsHistory(ctx context.Context) bool {
	s.history.mu.Lock()
	running := s.history.cancel != nil
	s.history.mu.Unlock()
	if running || s.settings().GetOfflineMode() {
		return false
	}
	access, steamID, _, err := s.historyAccess(ctx)
	if err != nil || access != tfparserv1.GetSteamHistoryResponse_ACCESS_READY {
		return false
	}
	if v, err := s.store.Value(ctx, historyStoppedKey(steamID)); err != nil || v != "" {
		return false
	}
	for _, t := range historyTabs {
		if v, err := s.store.Value(ctx, historyTabKey(steamID, t.name)); err != nil {
			return false
		} else if v == "" {
			return true
		}
	}
	return false
}

// historyAccess is whether the downloader's login can read a history worth having, and whose.
func (s *steamService) historyAccess(ctx context.Context) (access tfparserv1.GetSteamHistoryResponse_Access, steamID, token string, err error) {
	if token, err = s.secrets.Get(secrets.RefreshToken); err != nil {
		return 0, "", "", err
	}
	steamID, _ = s.store.Value(ctx, gcSteamIDKey)
	status, _ := s.store.Value(ctx, gcStatusKey)
	id, _ := strconv.ParseUint(steamID, 10, 64)
	if token == "" || id == 0 || status == strconv.Itoa(int(tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID)) {
		return tfparserv1.GetSteamHistoryResponse_ACCESS_NO_LOGIN, "", "", nil
	}
	if id != s.settings().GetViewingAsSteamId() {
		if _, err := s.store.LinkedAccount(ctx, int64(id)); err != nil {
			return tfparserv1.GetSteamHistoryResponse_ACCESS_OTHER_ACCOUNT, "", "", nil
		}
	}
	return tfparserv1.GetSteamHistoryResponse_ACCESS_READY, steamID, token, nil
}

func (s *steamService) GetSteamHistory(ctx context.Context, _ *connect.Request[tfparserv1.GetSteamHistoryRequest]) (*connect.Response[tfparserv1.GetSteamHistoryResponse], error) {
	access, _, _, err := s.historyAccess(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	h := &s.history
	h.mu.Lock()
	res := &tfparserv1.GetSteamHistoryResponse{Access: access, Running: h.cancel != nil, Result: copyResult(h.state.Result),
		Mode: h.state.Mode, Reached: h.state.Reached, Failed: h.state.Failed}
	h.mu.Unlock()
	if v, _ := s.store.Value(ctx, historyFinishedKey); v != "" {
		ms, _ := strconv.ParseInt(v, 10, 64)
		res.LastFinishedAt = timestamppb.New(time.UnixMilli(ms))
	}
	return connect.NewResponse(res), nil
}

// historyStatus is the running import for the daemon's status; nil when none runs.
func (s *steamService) historyStatus() *tfparserv1.SteamHistoryStatus {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	if s.history.cancel == nil {
		return nil
	}
	return &tfparserv1.SteamHistoryStatus{Reached: s.history.state.Reached, Percent: s.history.percent}
}

func copyResult(r *tfparserv1.SteamHistoryResult) *tfparserv1.SteamHistoryResult {
	if r == nil {
		return nil
	}
	return &tfparserv1.SteamHistoryResult{Matches: r.Matches, Added: r.Added, Dated: r.Dated}
}

// StartSteamHistory reads the history in the background; does nothing when it's already running.
func (s *steamService) StartSteamHistory(ctx context.Context, _ *connect.Request[tfparserv1.StartSteamHistoryRequest]) (*connect.Response[tfparserv1.StartSteamHistoryResponse], error) {
	if err := s.startHistory(ctx, false); err != nil {
		return nil, err
	}
	return connect.NewResponse(&tfparserv1.StartSteamHistoryResponse{}), nil
}

// historyStoppedKey is set while the user doesn't want an account's history read by itself: they
// pressed Stop.
func historyStoppedKey(steamID string) string { return "steam_history_stopped_" + steamID }

// startHistory starts the import, by the user or by itself.
func (s *steamService) startHistory(ctx context.Context, auto bool) error {
	if s.settings().GetOfflineMode() {
		return reasonError(connect.CodeFailedPrecondition, tfparserv1.ErrorReason_ERROR_REASON_OFFLINE_MODE, errors.New("offline mode is on"))
	}
	access, steamID, token, err := s.historyAccess(ctx)
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	if access != tfparserv1.GetSteamHistoryResponse_ACCESS_READY {
		return connect.NewError(connect.CodeFailedPrecondition, errors.New("the download account isn't logged in, or isn't yours"))
	}
	if !auto {
		if err := s.store.SetValue(ctx, historyStoppedKey(steamID), ""); err != nil {
			return connect.NewError(connect.CodeInternal, err)
		}
	}
	account, err := s.store.Value(ctx, gcAccountKey)
	if err != nil {
		return connect.NewError(connect.CodeInternal, err)
	}
	cmd := &downloadv1.History{AccountName: account, RefreshToken: token}
	for _, t := range historyTabs {
		v, err := s.store.Value(ctx, historyTabKey(steamID, t.name))
		if err != nil {
			return connect.NewError(connect.CodeInternal, err)
		}
		tab := &downloadv1.HistoryTab{Name: t.name}
		if t.csgo {
			if v != "" {
				continue
			}
			tab.From = timestamppb.New(csgoEnd)
		}
		if ms, _ := strconv.ParseInt(v, 10, 64); ms > 0 {
			tab.Since = timestamppb.New(time.UnixMilli(ms).Add(-historyOverlap))
		}
		cmd.Tabs = append(cmd.Tabs, tab)
	}

	h := &s.history
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil {
		return nil
	}
	run, cancel := context.WithCancel(s.ctx)
	h.cancel, h.steamID, h.percent = cancel, steamID, 0
	h.state.Result, h.state.Failed, h.state.Reached = &tfparserv1.SteamHistoryResult{}, "", nil
	h.state.Mode = historyTabs[0].mode
	go func() {
		s.changed()
		failed := s.readHistory(run, steamID, cmd)
		if run.Err() != nil {
			failed = "" // stopped by the user
		}
		cancel()
		h.mu.Lock()
		h.cancel, h.state.Failed, h.state.Reached = nil, failed, nil
		changed := h.state.Result.Added+h.state.Result.Dated > 0
		h.mu.Unlock()
		s.changed()
		if changed {
			s.matchChanged()
		}
	}()
	return nil
}

// StopSteamHistory stops the import; it doesn't start by itself again until the user starts one.
func (s *steamService) StopSteamHistory(ctx context.Context, _ *connect.Request[tfparserv1.StopSteamHistoryRequest]) (*connect.Response[tfparserv1.StopSteamHistoryResponse], error) {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	if s.history.cancel != nil {
		if err := s.store.SetValue(ctx, historyStoppedKey(s.history.steamID), "1"); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		s.history.cancel()
	}
	return connect.NewResponse(&tfparserv1.StopSteamHistoryResponse{}), nil
}

// readHistory runs the downloader and saves the matches as they come, so a stopped import keeps
// what it read. It returns why it failed, for the user.
func (s *steamService) readHistory(ctx context.Context, steamID string, cmd *downloadv1.History) string {
	started := time.Now()
	h := &s.history
	var failure *downloadv1.Failure
	var saveErr error
	done := 0
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	err := s.downloader.Run(ctx, &downloadv1.Command{Command: &downloadv1.Command_History{History: cmd}}, func(ev *downloadv1.Event) {
		if ev.GetFailure() != nil {
			failure = ev.GetFailure()
		}
		page := ev.GetHistoryPage()
		if page == nil || saveErr != nil {
			return
		}
		res, err := s.importHistory(ctx, page.GetHtml())
		if err == nil && page.GetTabDone() {
			done++
			err = s.store.SetValue(ctx, historyTabKey(steamID, page.GetTab()), strconv.FormatInt(started.UnixMilli(), 10))
		}
		if err != nil {
			saveErr = err
			stop()
			return
		}
		h.mu.Lock()
		r := h.state.Result
		r.Matches, r.Added, r.Dated = r.Matches+int32(res.Matches), r.Added+int32(res.Added), r.Dated+int32(res.Dated)
		// The status shows the month and the percent: published when they change, not with every page.
		month := func(t *timestamppb.Timestamp) string { return t.AsTime().Format("2006-01") }
		moved := month(h.state.Reached) != month(page.GetReached())
		h.state.Reached = page.GetReached()
		var reached time.Time
		if page.GetReached() != nil {
			reached = page.GetReached().AsTime()
		}
		// Never back: a list without dates doesn't undo what's done.
		if p := max(h.percent, historyPercent(cmd.GetTabs(), done, page.GetTab(), reached, started)); p != h.percent {
			h.percent, moved = p, true
		}
		for _, t := range historyTabs {
			if t.name == page.GetTab() {
				h.state.Mode = t.mode
			}
		}
		changed := r.Added+r.Dated > 0
		h.mu.Unlock()
		if moved {
			s.changed()
		}
		if page.GetTabDone() && changed {
			s.matchChanged()
		}
	})
	switch {
	case saveErr != nil:
		log.Printf("Steam history: %v", saveErr)
		return "couldn't save the matches"
	case failure != nil:
		log.Printf("Steam history: %v: %s", failure.GetKind(), failure.GetMessage())
		if failure.GetKind() == downloadv1.Failure_KIND_LOGIN_EXPIRED {
			// As the downloads do: no more tries with it, and Settings asks for a new login.
			if err := s.store.SetValue(ctx, gcStatusKey, strconv.Itoa(int(tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID))); err != nil {
				log.Printf("Steam history: %v", err)
			}
			return "Steam refused the login: log in to the download account again"
		}
		return failure.GetMessage()
	case err != nil:
		if ctx.Err() == nil {
			log.Printf("Steam history: %v", err)
		}
		return "the downloader stopped"
	case done < len(cmd.GetTabs()):
		return "the downloader stopped before the end"
	}
	if err := s.store.SetValue(ctx, historyFinishedKey, strconv.FormatInt(time.Now().UnixMilli(), 10)); err != nil {
		log.Printf("Steam history: %v", err)
	}
	return ""
}

func (s *steamService) importHistory(ctx context.Context, page string) (store.HistoryResult, error) {
	var out []store.HistoryMatch
	for _, m := range steamhistory.Parse(page) {
		h := store.HistoryMatch{PlayedAt: m.PlayedAt, MissedMatch: store.MissedMatch{Scores: m.Scores, Mode: int32(m.Mode),
			DurationMs: m.Duration.Milliseconds(), Game: int32(m.Game), Map: m.Map}}
		for _, p := range m.Players {
			h.Players = append(h.Players, store.MissedPlayer{SteamID: int64(p.SteamID), Team: p.Team, Kills: p.Kills, Assists: p.Assists,
				Deaths: p.Deaths, Score: p.Score, MVPs: p.MVPs, Name: p.Name, Headshots: &p.Headshots})
		}
		out = append(out, h)
	}
	if len(out) == 0 {
		return store.HistoryResult{}, nil
	}
	return s.store.ImportHistory(ctx, out)
}

// ImportSteamHistoryPage imports a page the user saved in the browser.
func (s *steamService) ImportSteamHistoryPage(ctx context.Context, req *connect.Request[tfparserv1.ImportSteamHistoryPageRequest]) (*connect.Response[tfparserv1.ImportSteamHistoryPageResponse], error) {
	res, err := s.importHistory(ctx, string(req.Msg.GetPage()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if res.Matches == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("no matches in this page"))
	}
	if res.Added+res.Dated > 0 {
		s.matchChanged()
	}
	return connect.NewResponse(&tfparserv1.ImportSteamHistoryPageResponse{Result: &tfparserv1.SteamHistoryResult{
		Matches: int32(res.Matches), Added: int32(res.Added), Dated: int32(res.Dated)}}), nil
}
