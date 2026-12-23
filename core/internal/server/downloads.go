package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	downloadv1 "topfrag.org/tfparser/core/gen/tfparser/download/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/download"
	"topfrag.org/tfparser/core/internal/game"
	"topfrag.org/tfparser/core/internal/matchinfo"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/steamapi"
	"topfrag.org/tfparser/core/internal/store"
)

// maxWalk is how many matches one sync follows per account; the next sync goes on from there.
const maxWalk = 100

// syncInterval is the catch-up between syncs started by events.
const syncInterval = time.Hour

// After a match, Valve takes a few minutes to publish its share code and demo: syncs retry after
// 1, 2, 4 and 8 minutes, then every 8, until the match is downloaded or for 30 minutes.
const (
	retryFirst = time.Minute
	retryMax   = 8 * time.Minute
	retryFor   = 30 * time.Minute
)

// After a 429 (Steam rate limiting), syncs come back after limitedFirst or the wait Steam asked
// for, doubling up to syncInterval, until one gets through.
const limitedFirst = time.Minute

// notReadyFor is how long a match without a demo link counts as not uploaded yet, rather than
// expired: from when it was played, or when it was first seen without one.
const notReadyFor = 6 * time.Hour

// A demo whose download fails maxAttempts times in a row (a broken file from Valve, say) is
// recorded as failed, so it doesn't hold its account's later matches. It's tried again after
// failedRetries' waits from its last try (15 minutes, an hour, then every 6 hours) until Valve no
// longer has it, and at once when the user asks ("Try again"). Failed downloads are looked at
// every failedCheck. The count of retries is kept in memory: after a restart they start over.
var failedRetries = []time.Duration{15 * time.Minute, time.Hour, 6 * time.Hour}

const (
	maxAttempts = 3
	failedCheck = 5 * time.Minute
)

// downloadManager downloads the linked accounts' new matches: it walks each account's chain
// of share codes, asks the downloader for the demo links, and saves the demos where CS2 keeps its
// own, then has the folder scanned.
type downloadManager struct {
	store    *store.Store
	secrets  *secrets.Store
	api      *steamapi.Client
	steam    *steamService // the key's and the Game Coordinator login's statuses
	http     *http.Client  // for the demos
	settings func() *tfparserv1.Settings
	written  func(folder string) // scans the folder; nil without parsing
	// Whether CS2 runs: while the download account plays on it, the downloader isn't started
	// again until it closes.
	csRunning func() bool
	trigger   chan struct{}
	ended     chan struct{}
	again     chan struct{} // "Try again": the failed downloads asked for, at once
	// A failed download's state changed, or it was tried again: the match lists refresh.
	matchChanged func()

	retryFirst, retryMax, retryFor, notReadyFor, failedCheck, limitedFirst time.Duration // tests shorten them
	failedRetries                                                          []time.Duration

	// Closed once the first sync has asked Steam for the new matches: the player sync waits for
	// it, so a start's burst of player checks doesn't get the match check rate-limited.
	checked     chan struct{}
	checkedOnce sync.Once

	// For the status ('s banner): the downloader found the download account playing elsewhere,
	// and the matches the last sync left.
	waitingForCS atomic.Bool
	pending      atomic.Int32

	// What a sync is doing, for the status line: checking, or downloading demo index of count.
	mu    sync.Mutex
	act   activity
	asked map[string]bool // share codes of failed downloads to try again at once

	// Only touched by the syncing goroutine.
	missingSince map[string]time.Time // share code → first sync without a demo link
	attempts     map[string]int       // share code → failed downloads in a row
	retried      map[string]int       // share code → automatic retries since it failed
}

func newDownloadManager(st *store.Store, steam *steamService, settings func() *tfparserv1.Settings, written func(string)) *downloadManager {
	return &downloadManager{store: st, secrets: steam.secrets, api: steam.api, steam: steam,
		http: &http.Client{Timeout: 30 * time.Minute}, settings: settings, written: written,
		trigger: make(chan struct{}, 1), ended: make(chan struct{}, 1), again: make(chan struct{}, 1),
		retryFirst: retryFirst, retryMax: retryMax, retryFor: retryFor, notReadyFor: notReadyFor,
		failedCheck: failedCheck, limitedFirst: limitedFirst, failedRetries: failedRetries, asked: map[string]bool{},
		checked:      make(chan struct{}),
		missingSince: map[string]time.Time{}, attempts: map[string]int{}, retried: map[string]int{}}
}

// activity is what a sync is doing right now.
type activity struct {
	checking     bool
	index, count int // the demo downloading, from 1; 0 when none
	percent      int // -1 while the size isn't known
	lastChecked  time.Time
}

// setActivity changes the activity and publishes the status when it changed, so progress is
// published once per percent.
func (d *downloadManager) setActivity(change func(*activity)) {
	d.mu.Lock()
	before := d.act
	change(&d.act)
	changed := d.act != before
	d.mu.Unlock()
	if changed && d.steam.changed != nil {
		d.steam.changed()
	}
}

// save downloads one demo as demo index of count, keeping the activity's progress.
func (d *downloadManager) save(ctx context.Context, index, count int, demoURL, folder string, info []byte) (string, error) {
	d.setActivity(func(a *activity) { a.checking, a.index, a.count, a.percent = false, index, count, -1 })
	defer d.setActivity(func(a *activity) { a.index, a.count = 0, 0 })
	return download.Save(ctx, d.http, demoURL, folder, info, func(done, total int64) {
		if total > 0 {
			d.setActivity(func(a *activity) { a.percent = int(min(100*done/total, 100)) })
		}
	})
}

// syncNow asks for a sync soon; requests made during one are folded into the next.
func (d *downloadManager) syncNow() {
	select {
	case d.trigger <- struct{}{}:
	default:
	}
}

// tryAgain has a failed download tried again at once ("Try again").
func (d *downloadManager) tryAgain(code string) {
	d.mu.Lock()
	d.asked[code] = true
	d.mu.Unlock()
	select {
	case d.again <- struct{}{}:
	default:
	}
}

// matchEnded starts the syncs that wait for the match's demo (GSI's game over).
func (d *downloadManager) matchEnded() {
	select {
	case d.ended <- struct{}{}:
	default:
	}
}

// markChecked says the first match check is over (done, or not possible now).
func (d *downloadManager) markChecked() {
	d.checkedOnce.Do(func() { close(d.checked) })
}

// run syncs at start, when asked, after a match and every syncInterval, and tries failed
// downloads again when they're due or asked for, until ctx ends.
func (d *downloadManager) run(ctx context.Context) {
	tick := time.NewTicker(syncInterval)
	defer tick.Stop()
	failedTick := time.NewTicker(d.failedCheck)
	defer failedTick.Stop()
	onlyFailed := false // just the failed downloads: no Game Coordinator needed
	retry := time.NewTimer(time.Hour)
	retry.Stop()
	limited := time.NewTimer(time.Hour) // the next sync after Steam rate-limited one
	limited.Stop()
	var limitedDelay time.Duration
	var delay time.Duration
	var until time.Time // retries after a match go on until then; zero when none are due
	skip := false       // no sync right at game over: there's nothing to fetch yet
	for {
		if onlyFailed {
			if err := d.retryAlone(ctx); err != nil && ctx.Err() == nil {
				log.Printf("downloads: %v", err)
			}
		} else if !skip {
			res, err := d.sync(ctx)
			if err != nil && ctx.Err() == nil {
				log.Printf("downloads: %v", err)
			}
			d.markChecked()
			if res.limited {
				limitedDelay = max(min(2*limitedDelay, syncInterval), d.limitedFirst, res.wait)
				log.Printf("downloads: Steam is rate limiting: checking again in %v", limitedDelay)
				limited.Reset(limitedDelay)
			} else {
				limitedDelay = 0
			}
			if !until.IsZero() {
				if res.downloaded > 0 && res.pending == 0 || time.Now().Add(delay).After(until) {
					until = time.Time{}
				} else {
					retry.Reset(delay)
				}
			}
		}
		skip, onlyFailed = false, false
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-failedTick.C:
			onlyFailed = true
		case <-d.again:
			onlyFailed = true
		case <-d.trigger:
		case <-d.ended:
			delay, until = d.retryFirst, time.Now().Add(d.retryFor)
			retry.Reset(delay)
			skip = true
		case <-retry.C:
			delay = min(2*delay, d.retryMax)
		case <-limited.C:
		}
	}
}

// folder is where demos are downloaded: the folder the user picked, otherwise CS2's replays.
func (d *downloadManager) folder() (string, error) {
	if f := d.settings().GetDownloadFolder(); f != "" {
		return f, nil
	}
	dir, err := game.FindCS2(d.settings().GetCs2Folder())
	if err != nil {
		return "", fmt.Errorf("no download folder: %w", err)
	}
	return filepath.Join(dir, "replays"), nil
}

// chain is an account's matches still to handle, oldest first. cut means Steam rate-limited the
// walk: newer matches may follow the ones found.
type chain struct {
	steamID int64
	codes   []string
	cut     bool
	wait    time.Duration // asked for by Steam when cut
}

// syncResult is what a sync did: demos written, and matches left for a later sync. limited means
// Steam rate-limited a walk, with the wait it asked for (or zero).
type syncResult struct {
	downloaded, pending int
	limited             bool
	wait                time.Duration
}

// sync downloads every linked account's new matches. Without the downloader, a key, a Game
// Coordinator login or a folder there's nothing to do; offline mode makes no requests.
func (d *downloadManager) sync(ctx context.Context) (res syncResult, err error) {
	defer func() {
		if d.pending.Swap(int32(res.pending)) != int32(res.pending) && d.steam.changed != nil {
			d.steam.changed() // the banner's count
		}
	}()
	if d.steam.downloader.Binary == "" || d.settings().GetOfflineMode() {
		return res, nil
	}
	if err := d.retryFailed(ctx, &res); err != nil {
		return res, err
	}
	key, err := d.secrets.Get(secrets.SteamAPIKey)
	if err != nil || key == "" {
		return res, err
	}
	token, err := d.secrets.Get(secrets.RefreshToken)
	if err != nil || token == "" {
		return res, err
	}
	if s, _ := d.store.Value(ctx, gcStatusKey); s == strconv.Itoa(int(tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID)) {
		return res, nil // the login expired: the user logs in again first
	}
	account, err := d.store.Value(ctx, gcAccountKey)
	if err != nil || account == "" {
		// A token without the account it belongs to (the database is newer than the secure
		// storage): not logged in until the user logs in again.
		return res, err
	}
	accounts, err := d.store.LinkedAccounts(ctx)
	if err != nil {
		return res, err
	}
	d.setActivity(func(a *activity) { a.checking = true })
	defer d.setActivity(func(a *activity) { a.checking = false })

	var chains []*chain
	for _, a := range accounts {
		if tfparserv1.LinkedAccount_DownloadStatus(a.Status) == tfparserv1.LinkedAccount_DOWNLOAD_STATUS_AUTH_CODE_INVALID {
			continue // until linked again with a new code
		}
		c, status, err := d.walk(ctx, key, a)
		if errors.Is(err, steamapi.ErrInvalidKey) {
			return res, d.steam.setKeyStatus(ctx, tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID)
		}
		if err != nil {
			return res, err
		}
		if status != tfparserv1.LinkedAccount_DOWNLOAD_STATUS_UNSPECIFIED {
			d.setStatus(ctx, a.SteamID, status)
			continue
		}
		if c.cut {
			res.limited, res.wait = true, max(res.wait, c.wait)
		}
		chains = append(chains, c)
	}
	d.markChecked() // the demo downloads below don't use the Web API
	d.setActivity(func(a *activity) { a.lastChecked = time.Now() })
	if len(chains) == 0 {
		return res, nil
	}
	d.steam.setKeyStatus(ctx, tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING)

	// Matches handled before (one played with another linked account) move the chains on at once.
	var codes []string
	seen := map[string]bool{}
	for _, c := range chains {
		if err := d.advance(ctx, c); err != nil {
			return res, err
		}
		for _, code := range c.codes {
			if !seen[code] {
				seen[code] = true
				codes = append(codes, code)
			}
		}
	}
	res.pending = len(codes)
	if len(codes) == 0 {
		d.finish(ctx, chains, tfparserv1.LinkedAccount_DOWNLOAD_STATUS_UP_TO_DATE)
		return res, nil
	}
	folder, err := d.folder()
	if err != nil {
		return res, err
	}
	if d.waitingForCS.Load() && d.csRunning != nil && d.csRunning() {
		// Still playing on the download account: asked again once CS2 closes.
		d.finish(ctx, chains, tfparserv1.LinkedAccount_DOWNLOAD_STATUS_WAITING_FOR_CS2_TO_CLOSE)
		return res, nil
	}
	for _, c := range chains {
		if len(c.codes) > 0 {
			d.setStatus(ctx, c.steamID, tfparserv1.LinkedAccount_DOWNLOAD_STATUS_DOWNLOADING)
		}
	}

	// The downloader only collects the links, so the account appears as playing CS2 for seconds,
	// not for the whole download.
	var matches []*downloadv1.MatchInfo
	var failure *downloadv1.Failure
	err = d.steam.downloader.Run(ctx, &downloadv1.Command{
		Command:       &downloadv1.Command_Fetch{Fetch: &downloadv1.Fetch{AccountName: account, RefreshToken: token, ShareCodes: codes}},
		ClientVersion: d.steam.clientVersion(),
	}, func(ev *downloadv1.Event) {
		switch {
		case ev.GetMatch() != nil:
			matches = append(matches, ev.GetMatch())
		case ev.GetFailure() != nil:
			failure = ev.GetFailure()
		}
	})
	if ctx.Err() != nil {
		return res, nil
	}
	if err != nil {
		log.Printf("downloads: %v", err)
	}
	d.waitingForCS.Store(failure.GetKind() == downloadv1.Failure_KIND_PLAYING_ELSEWHERE)

	count, index := 0, 0
	waiting := map[string]bool{} // just played, the demo not on Valve's servers yet
	for _, m := range matches {
		if m.GetDemoUrl() != "" {
			count++
		}
	}
	for _, m := range matches {
		dl := store.Download{ShareCode: m.GetShareCode(), MatchID: m.GetMatchId(), State: store.DownloadUnknown,
			DemoURL: m.GetDemoUrl(), Info: m.GetInfo(), Summary: missedMatch(m.GetInfo())}
		if m.GetPlayedAt() != nil {
			dl.PlayedAt = m.GetPlayedAt().AsTime()
		}
		if !m.GetNotFound() {
			dl.State = store.DownloadExpired
		}
		if m.GetDemoUrl() == "" && d.notReady(m) {
			waiting[m.GetShareCode()] = true
			continue // a match just played: Valve hasn't uploaded the demo yet
		}
		delete(d.missingSince, m.GetShareCode())
		if m.GetDemoUrl() != "" {
			index++
			path, err := d.save(ctx, index, count, m.GetDemoUrl(), folder, m.GetInfo())
			switch {
			case errors.Is(err, download.ErrExpired) && d.notReady(m):
				// The link comes before the demo is on the replay server: a 404 minutes after the
				// match isn't an expired demo. Asked again next sync.
				waiting[m.GetShareCode()] = true
				continue
			case errors.Is(err, download.ErrExpired):
			case err != nil:
				log.Printf("downloads: match %d: %v", m.GetMatchId(), err)
				if d.attempts[m.GetShareCode()]++; d.attempts[m.GetShareCode()] < maxAttempts {
					continue // asked again next sync
				}
				dl.State = store.DownloadFailed
			default:
				dl.State, dl.Path = store.Downloaded, path
				res.downloaded++
			}
		}
		delete(d.attempts, m.GetShareCode())
		if err := d.store.RecordDownload(ctx, dl); err != nil {
			return res, err
		}
		if dl.State == store.DownloadFailed && d.steam.changed != nil {
			d.steam.changed()
		}
		if dl.State == store.Downloaded {
			if err := d.imported(ctx, folder); err != nil { // parsed while the next one downloads
				return res, err
			}
		}
	}

	left := map[string]bool{}
	onlyWaiting := true
	for _, c := range chains {
		if err := d.advance(ctx, c); err != nil {
			return res, err
		}
		for _, code := range c.codes {
			left[code] = true
			onlyWaiting = onlyWaiting && waiting[code]
		}
	}
	res.pending = len(left)
	stuck := tfparserv1.LinkedAccount_DOWNLOAD_STATUS_STEAM_UNREACHABLE
	if failure == nil && onlyWaiting {
		// Only demos Valve hasn't published yet: nothing's wrong, the retries fetch them.
		stuck = tfparserv1.LinkedAccount_DOWNLOAD_STATUS_UP_TO_DATE
	}
	switch failure.GetKind() {
	case downloadv1.Failure_KIND_PLAYING_ELSEWHERE:
		stuck = tfparserv1.LinkedAccount_DOWNLOAD_STATUS_WAITING_FOR_CS2_TO_CLOSE
	case downloadv1.Failure_KIND_LOGIN_EXPIRED:
		stuck = tfparserv1.LinkedAccount_DOWNLOAD_STATUS_NO_GAME_COORDINATOR_LOGIN
		if err := d.store.SetValue(ctx, gcStatusKey, strconv.Itoa(int(tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID))); err != nil {
			return res, err
		}
	}
	if failure != nil {
		log.Printf("downloads: %v: %s", failure.GetKind(), failure.GetMessage())
	}
	d.finish(ctx, chains, stuck)
	return res, nil
}

// status is what the UI shows about downloads: failed ones, and the banner's "N new matches
// are waiting to download. Downloads resume when you close CS2" while the download account plays.
func (d *downloadManager) status(ctx context.Context) *tfparserv1.DownloadsStatus {
	out := &tfparserv1.DownloadsStatus{}
	d.mu.Lock()
	a := d.act
	d.mu.Unlock()
	out.Checking = a.checking
	if a.index > 0 {
		out.DownloadingIndex, out.DownloadingCount = int32(a.index), int32(a.count)
		if a.percent >= 0 {
			out.DownloadingPercent = proto.Int32(int32(a.percent))
		}
	}
	if !a.lastChecked.IsZero() {
		out.LastChecked = timestamppb.New(a.lastChecked)
	}
	if n, err := d.store.CountFailedDownloads(ctx); err == nil {
		out.Failed = int32(n)
	}
	if d.waitingForCS.Load() && d.pending.Load() > 0 && d.csRunning != nil && d.csRunning() {
		out.WaitingForCs2ToClose, out.WaitingMatches = true, d.pending.Load()
		// The user's own account: the banner offers to set up a secondary one.
		if id, _ := d.store.Value(ctx, gcSteamIDKey); id != "" {
			if steamID, err := strconv.ParseInt(id, 10, 64); err == nil {
				_, err := d.store.LinkedAccount(ctx, steamID)
				out.DownloadAccountIsLinked = err == nil
			}
		}
	}
	return out
}

// missedMatch is what a "Demo unavailable" row shows, from the Game Coordinator's match info;
// nil without one.
func missedMatch(info []byte) *store.MissedMatch {
	if len(info) == 0 {
		return nil
	}
	mi, err := matchinfo.Decode(info)
	if err != nil {
		log.Printf("downloads: match info: %v", err)
		return nil
	}
	m := &store.MissedMatch{Scores: mi.Scores, DurationMs: mi.Duration.Milliseconds()}
	if mi.Wingman {
		m.Mode = int32(tfparserv1.GameMode_GAME_MODE_WINGMAN)
	}
	for _, p := range mi.Players {
		m.Players = append(m.Players, store.MissedPlayer{SteamID: int64(p.SteamID), Team: p.Team, Kills: p.Kills,
			Assists: p.Assists, Deaths: p.Deaths, Score: p.Score, MVPs: p.MVPs, Headshots: &p.Headshots})
	}
	return m
}

// retryAlone tries the failed downloads that are due, between syncs; offline mode makes no
// requests.
func (d *downloadManager) retryAlone(ctx context.Context) error {
	if d.settings().GetOfflineMode() {
		return nil
	}
	var res syncResult
	return d.retryFailed(ctx, &res)
}

// failedWait is how long a failed download waits from its last try after n automatic retries.
func (d *downloadManager) failedWait(n int) time.Duration {
	return d.failedRetries[min(n, len(d.failedRetries)-1)]
}

// retryFailed tries the failed downloads again that are due (see failedRetries) or asked for,
// with the link they had: no Game Coordinator needed. Valve answering 404 means the demo expired.
func (d *downloadManager) retryFailed(ctx context.Context, res *syncResult) error {
	failed, err := d.store.FailedDownloads(ctx, time.Now().Add(time.Hour)) // all of them; due ones picked below
	if err != nil {
		return err
	}
	d.mu.Lock()
	asked := d.asked
	d.asked = map[string]bool{}
	d.mu.Unlock()
	var due []store.Download
	for _, dl := range failed {
		if asked[dl.ShareCode] || time.Since(dl.At) >= d.failedWait(d.retried[dl.ShareCode]) {
			due = append(due, dl)
		}
	}
	// Demos recorded as expired on a 404 soon after their match (Valve not having
	// published them yet): checked again until notReadyFor after the match.
	early, err := d.store.EarlyExpiredDownloads(ctx, d.notReadyFor)
	if err != nil {
		return err
	}
	for _, dl := range early {
		if asked[dl.ShareCode] || time.Since(dl.At) >= d.failedCheck {
			due = append(due, dl)
		}
	}
	// "Check again" on other expired demos with a link.
	for code := range asked {
		if slices.ContainsFunc(due, func(dl store.Download) bool { return dl.ShareCode == code }) {
			continue
		}
		dl, err := d.store.DownloadOf(ctx, code)
		if err != nil {
			return err
		}
		if dl != nil && dl.State == store.DownloadExpired && dl.DemoURL != "" {
			due = append(due, *dl)
		}
	}
	if len(due) == 0 {
		return nil
	}
	folder, err := d.folder()
	if err != nil {
		return err
	}
	defer func() {
		if d.matchChanged != nil {
			d.matchChanged() // the rows' state, or the "Try again" button back after another failure
		}
	}()
	downloaded := 0
	for i, dl := range due {
		if !asked[dl.ShareCode] {
			d.retried[dl.ShareCode]++
		}
		path, err := d.save(ctx, i+1, len(due), dl.DemoURL, folder, dl.Info)
		switch {
		case errors.Is(err, download.ErrExpired):
			dl.State = store.DownloadExpired
		case err != nil:
			log.Printf("downloads: match %d, again: %v", dl.MatchID, err)
		default:
			dl.State, dl.Path = store.Downloaded, path
			downloaded++
		}
		if dl.State != store.DownloadFailed {
			delete(d.retried, dl.ShareCode)
		}
		if err := d.store.RecordDownload(ctx, dl); err != nil { // also when it was last tried
			return err
		}
		if dl.State == store.Downloaded {
			if err := d.imported(ctx, folder); err != nil {
				return err
			}
		}
	}
	res.downloaded += downloaded
	if d.steam.changed != nil {
		d.steam.changed()
	}
	return nil
}

// imported has the folder scanned after a demo was written to it: each match is parsed as soon
// as its demo is saved, not after the whole batch. A rescan only reads new or changed files.
func (d *downloadManager) imported(ctx context.Context, folder string) error {
	if err := d.store.AddFolder(ctx, folder); err != nil {
		return err
	}
	if d.written != nil {
		d.written(folder)
	}
	return nil
}

// notReady says whether a match without a demo link was played too recently to count as expired:
// the Game Coordinator knows a match before its demo is uploaded.
func (d *downloadManager) notReady(m *downloadv1.MatchInfo) bool {
	if m.GetPlayedAt() != nil && !m.GetNotFound() {
		return time.Since(m.GetPlayedAt().AsTime()) < d.notReadyFor
	}
	first, ok := d.missingSince[m.GetShareCode()]
	if !ok {
		first = time.Now()
		d.missingSince[m.GetShareCode()] = first
	}
	return time.Since(first) < d.notReadyFor
}

// walk lists an account's matches after its last handled one, through Steam's Web API. A status
// instead means the account can't be followed now.
func (d *downloadManager) walk(ctx context.Context, key string, a store.LinkedAccount) (*chain, tfparserv1.LinkedAccount_DownloadStatus, error) {
	auth, err := d.secrets.Get(secrets.AuthCode(uint64(a.SteamID)))
	if err != nil {
		return nil, 0, err
	}
	if auth == "" {
		return nil, tfparserv1.LinkedAccount_DOWNLOAD_STATUS_AUTH_CODE_INVALID, nil
	}
	c := &chain{steamID: a.SteamID}
	if a.StartPending {
		c.codes = append(c.codes, a.LastCode)
	}
	for cur := a.LastCode; len(c.codes) < maxWalk; {
		next, err := d.api.NextShareCode(ctx, key, uint64(a.SteamID), auth, cur)
		switch {
		case errors.Is(err, steamapi.ErrInvalidKey):
			return nil, 0, err
		case errors.Is(err, steamapi.ErrInvalidAuthCode), errors.Is(err, steamapi.ErrUnknownShareCode):
			return nil, tfparserv1.LinkedAccount_DOWNLOAD_STATUS_AUTH_CODE_INVALID, nil
		case errors.Is(err, steamapi.ErrRateLimited):
			// The matches found so far are downloaded; the next sync goes on from the last one.
			log.Printf("downloads: account %d: %v, after %d new matches", a.SteamID, err, len(c.codes))
			c.cut, c.wait = true, steamapi.RetryAfter(err)
			return c, 0, nil
		case err != nil:
			log.Printf("downloads: account %d: %v", a.SteamID, err)
			return nil, tfparserv1.LinkedAccount_DOWNLOAD_STATUS_STEAM_UNREACHABLE, nil
		}
		if next == "" {
			break
		}
		c.codes = append(c.codes, next)
		cur = next
	}
	return c, 0, nil
}

// advance moves an account's chain past its matches handled so far, in order: one that couldn't
// be handled yet holds the ones after it, so none is skipped.
func (d *downloadManager) advance(ctx context.Context, c *chain) error {
	for len(c.codes) > 0 {
		dl, err := d.store.DownloadOf(ctx, c.codes[0])
		if err != nil {
			return err
		}
		if dl == nil {
			return nil
		}
		if err := d.store.AdvanceChain(ctx, c.steamID, c.codes[0], dl.PlayedAt); err != nil {
			return err
		}
		c.codes = c.codes[1:]
	}
	return nil
}

// finish sets each account's status: up to date, or why matches are left.
func (d *downloadManager) finish(ctx context.Context, chains []*chain, stuck tfparserv1.LinkedAccount_DownloadStatus) {
	for _, c := range chains {
		status := tfparserv1.LinkedAccount_DOWNLOAD_STATUS_UP_TO_DATE
		switch {
		case len(c.codes) > 0:
			status = stuck
		case c.cut: // all found are handled, but Steam stopped the walk before its end
			status = tfparserv1.LinkedAccount_DOWNLOAD_STATUS_STEAM_UNREACHABLE
		}
		d.setStatus(ctx, c.steamID, status)
	}
}

func (d *downloadManager) setStatus(ctx context.Context, steamID int64, status tfparserv1.LinkedAccount_DownloadStatus) {
	if err := d.store.SetAccountStatus(ctx, steamID, int32(status)); err != nil {
		log.Printf("downloads: %v", err)
	}
	if d.steam.changed != nil {
		d.steam.changed()
	}
}
