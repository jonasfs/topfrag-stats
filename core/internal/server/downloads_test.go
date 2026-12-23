package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/steamapi"
	"topfrag.org/tfparser/core/internal/store"
)

// Share codes for the fake downloader: the sixth character is the match, 'E' an expired demo.
const (
	codeA = "CSGO-Aaaaa-aaaaa-aaaaa-aaaaa-aaaaa"
	codeE = "CSGO-Eaaaa-aaaaa-aaaaa-aaaaa-aaaaa"
	codeC = "CSGO-Caaaa-aaaaa-aaaaa-aaaaa-aaaaa"
	codeD = "CSGO-Daaaa-aaaaa-aaaaa-aaaaa-aaaaa"
)

const (
	player1 = 76561198000000001
	player2 = 76561198000000002
)

// TestDownloads walks two accounts' chains through a fake Web API and downloads their matches with
// the fake downloader: each match once, in CS2's file names, expired ones recorded, chains moved on.
// downloadEnv is a server with two linked accounts, a fake Web API whose chains the test sets,
// a fake demo server, and the fake downloader.
type downloadEnv struct {
	srv              *Server
	st               *store.Store
	sec              *secrets.Store
	replays, fetched string

	mu       sync.Mutex
	chains   map[string]map[string]string // steamid → known code → next code
	apiCalls int
	broken   map[string]bool // demo paths served cut short
	missing  map[string]bool // demo paths answered 404
	limited  map[string]bool // known codes Steam answers with 429
	// Called as the Web API or a demo is asked for, while the sync waits for it.
	onAPI, onDemo func()
}

func (e *downloadEnv) setNext(steamID, known, next string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.chains[steamID][known] = next
}

func (e *downloadEnv) calls() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.apiCalls
}

func newDownloadEnv(t *testing.T, ctx context.Context) *downloadEnv {
	t.Helper()
	e := &downloadEnv{chains: map[string]map[string]string{"76561198000000001": {}, "76561198000000002": {}}, broken: map[string]bool{}, missing: map[string]bool{}, limited: map[string]bool{}}
	steam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("steamidkey") != "AAAA-BBBBB-CCCC" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		e.mu.Lock()
		e.apiCalls++
		next := e.chains[q.Get("steamid")][q.Get("knowncode")]
		hook := e.onAPI
		limited := e.limited[q.Get("knowncode")]
		e.mu.Unlock()
		if limited {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if hook != nil {
			hook()
		}
		if next == "" {
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"result":{"nextcode":"n/a"}}`))
			return
		}
		w.Write([]byte(`{"result":{"nextcode":"` + next + `"}}`))
	}))
	t.Cleanup(steam.Close)
	bz, err := os.ReadFile("../download/testdata/tiny.dem.bz2")
	if err != nil {
		t.Fatal(err)
	}
	demos := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.mu.Lock()
		broken, missing := e.broken[r.URL.Path], e.missing[r.URL.Path]
		hook := e.onDemo
		e.mu.Unlock()
		if hook != nil {
			hook()
		}
		if missing {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if broken {
			w.Write(bz[:len(bz)/2])
			return
		}
		w.Write(bz)
	}))
	t.Cleanup(demos.Close)

	dir := t.TempDir()
	e.fetched = filepath.Join(dir, "fetched.txt")
	t.Setenv("TFPARSER_FAKE_DOWNLOADER", "fetch")
	t.Setenv("TFPARSER_FAKE_DEMOS", demos.URL)
	t.Setenv("TFPARSER_FAKE_FETCHED", e.fetched)

	if e.st, err = store.Open(ctx, filepath.Join(dir, "test.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.st.Close() })
	e.sec = secrets.InFileFor(t.TempDir())
	if e.srv, err = New(ctx, e.st, dir, 0, Options{Secrets: e.sec, DownloaderPath: os.Args[0],
		SteamAPI: &steamapi.Client{BaseURL: steam.URL, HTTP: steam.Client()}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.srv.listener.Close() })
	e.replays = filepath.Join(dir, "replays")
	os.Mkdir(e.replays, 0o755)
	if _, err := e.srv.system.UpdateSettings(ctx, connect.NewRequest(&tfparserv1.UpdateSettingsRequest{
		Settings:   &tfparserv1.Settings{DownloadFolder: e.replays},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"download_folder"}},
	})); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{secrets.SteamAPIKey: testKey, secrets.RefreshToken: "eyJ.secret.token",
		secrets.AuthCode(player1): "AAAA-BBBBB-CCCC", secrets.AuthCode(player2): "AAAA-BBBBB-CCCC"} {
		e.sec.Set(k, v)
	}
	e.st.SetValue(ctx, gcAccountKey, "tfparser_alt")
	return e
}

func (e *downloadEnv) files() string {
	entries, _ := os.ReadDir(e.replays)
	var names []string
	for _, f := range entries {
		names = append(names, f.Name())
	}
	return strings.Join(names, " ")
}

func TestDownloads(t *testing.T) {
	ctx := context.Background()
	e := newDownloadEnv(t, ctx)
	srv, st, sec, replays, fetched := e.srv, e.st, e.sec, e.replays, e.fetched

	// Player 1 played A, E (expired) and C; player 2 played C with them, then D alone.
	e.setNext("76561198000000001", codeA, codeE)
	e.setNext("76561198000000001", codeE, codeC)
	st.LinkAccount(ctx, player1, codeA, 0)
	st.LinkAccount(ctx, player2, codeC, 0)

	syncNow := func() {
		t.Helper()
		if _, err := srv.downloads.sync(ctx); err != nil {
			t.Fatal(err)
		}
	}
	files := e.files
	account := func(id int64) *store.LinkedAccount {
		a, err := st.LinkedAccount(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	upToDate := int32(tfparserv1.LinkedAccount_DOWNLOAD_STATUS_UP_TO_DATE)

	syncNow()
	// A (65), C (67) once; E expired; the start codes included.
	if got, want := files(), "match730_65_1.dem match730_65_1.dem.info match730_67_1.dem match730_67_1.dem.info"; got != want {
		t.Errorf("replays holds %q, want %q", got, want)
	}
	if got, _ := os.ReadFile(fetched); string(got) != codeA+" "+codeE+" "+codeC+"\n" {
		t.Errorf("fetched %q", got)
	}
	if dl, _ := st.DownloadOf(ctx, codeE); dl == nil || dl.State != store.DownloadExpired {
		t.Errorf("expired match: %+v", dl)
	}
	for id, last := range map[int64]string{player1: codeC, player2: codeC} {
		if a := account(id); a.LastCode != last || a.StartPending || a.Status != upToDate || !a.LastMatchAt.Valid {
			t.Errorf("account %d: %+v", id, a)
		}
	}
	if folders, _ := st.Folders(ctx); len(folders) != 1 || folders[0].Path != replays {
		t.Errorf("watched folders: %+v", folders)
	}

	// Nothing new: no downloader at all.
	os.Remove(fetched)
	syncNow()
	if _, err := os.Stat(fetched); err == nil {
		t.Error("the downloader ran without new matches")
	}

	// Player 2's next match, while their account plays CS2 elsewhere: it waits, then downloads.
	e.setNext("76561198000000002", codeC, codeD)
	cs2 := true
	srv.downloads.csRunning = func() bool { return cs2 }
	banner := func() *tfparserv1.DownloadsStatus { return srv.system.status().GetDownloads() }
	if b := banner(); b.GetWaitingForCs2ToClose() {
		t.Errorf("banner with CS2 open but nothing to download: %v", b)
	}
	t.Setenv("TFPARSER_FAKE_DOWNLOADER", "elsewhere")
	syncNow()
	if b := banner(); !b.GetWaitingForCs2ToClose() || b.GetWaitingMatches() != 1 || b.GetDownloadAccountIsLinked() {
		t.Errorf("banner while a match waits for CS2: %v", b)
	}
	st.SetValue(ctx, gcSteamIDKey, "76561198000000002") // the download account is player 2's own
	if b := banner(); !b.GetDownloadAccountIsLinked() {
		t.Errorf("banner with the user's own download account: %v", b)
	}
	waiting := int32(tfparserv1.LinkedAccount_DOWNLOAD_STATUS_WAITING_FOR_CS2_TO_CLOSE)
	if a := account(player2); a.LastCode != codeC || a.Status != waiting {
		t.Errorf("while CS2 runs: %+v", a)
	}
	if a := account(player1); a.Status != upToDate {
		t.Errorf("player 1 while player 2 waits: %+v", a)
	}
	// While CS2 stays open, the downloader isn't started again (it would log in for nothing).
	t.Setenv("TFPARSER_FAKE_DOWNLOADER", "fetch")
	syncNow()
	if _, err := os.Stat(fetched); err == nil || account(player2).Status != waiting {
		t.Errorf("the downloader ran while CS2 was still open: %+v", account(player2))
	}
	cs2 = false
	if b := banner(); b.GetWaitingForCs2ToClose() {
		t.Errorf("banner after CS2 closed: %v", b)
	}
	syncNow()
	if a := account(player2); a.LastCode != codeD || a.Status != upToDate {
		t.Errorf("after CS2 closed: %+v", a)
	}
	if !strings.Contains(files(), "match730_68_1.dem ") {
		t.Errorf("replays holds %q", files())
	}

	// A refused login stops downloads until the user logs in again.
	e.setNext("76561198000000002", codeD, "CSGO-Faaaa-aaaaa-aaaaa-aaaaa-aaaaa")
	sec.Set(secrets.RefreshToken, "eyJ.revoked")
	syncNow()
	if a := account(player2); a.Status != int32(tfparserv1.LinkedAccount_DOWNLOAD_STATUS_NO_GAME_COORDINATOR_LOGIN) {
		t.Errorf("after a refused login: %+v", a)
	}
	res, err := srv.steam.GetGameCoordinatorLogin(ctx, connect.NewRequest(&tfparserv1.GetGameCoordinatorLoginRequest{}))
	if err != nil || res.Msg.GetStatus() != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID {
		t.Errorf("login status after a refusal: %v, %v", res.Msg, err)
	}

	// A refused auth code: that account stops until it's linked again.
	sec.Set(secrets.RefreshToken, "eyJ.secret.token")
	st.SetValue(ctx, gcStatusKey, "")
	sec.Set(secrets.AuthCode(player1), "ZZZZ-ZZZZZ-ZZZZ")
	syncNow()
	if a := account(player1); a.Status != int32(tfparserv1.LinkedAccount_DOWNLOAD_STATUS_AUTH_CODE_INVALID) {
		t.Errorf("refused auth code: %+v", a)
	}
}

// TestDownloadAfterMatch follows a match's end: retries until Valve publishes the share code and
// uploads the demo, then stop.
func TestDownloadAfterMatch(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := newDownloadEnv(t, ctx)
	d := e.srv.downloads
	d.retryFirst, d.retryMax, d.retryFor = 20*time.Millisecond, 80*time.Millisecond, 5*time.Second
	e.st.LinkAccount(ctx, player1, codeA, 0)
	codeP := "CSGO-Paaaa-aaaaa-aaaaa-aaaaa-aaaaa" // the fake has no demo link for it until READY

	done := make(chan struct{})
	go func() { defer close(done); d.run(ctx) }()
	defer func() { cancel(); <-done }()
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
		}
	}
	waitFor("the start's sync", func() bool { return strings.Contains(e.files(), "match730_65_1.dem") })
	before := e.calls()

	// Game over: Steam doesn't know the match yet for a few tries, then has it without a demo.
	d.matchEnded()
	waitFor("retries", func() bool { return e.calls() >= before+2 })
	e.setNext("76561198000000001", codeA, codeP)
	waitFor("the demo-less match asked twice", func() bool {
		b, _ := os.ReadFile(e.fetched)
		return strings.Count(string(b), codeP) >= 2
	})
	if dl, _ := e.st.DownloadOf(ctx, codeP); dl != nil {
		t.Errorf("a match just played was recorded without its demo: %+v", dl)
	}
	t.Setenv("TFPARSER_FAKE_READY", "1")
	waitFor("the demo", func() bool { return strings.Contains(e.files(), "match730_80_1.dem") })

	// Downloaded: the retries stop.
	time.Sleep(50 * time.Millisecond)
	after := e.calls()
	time.Sleep(300 * time.Millisecond)
	if e.calls() != after {
		t.Errorf("still retrying after the download: %d more Web API calls", e.calls()-after)
	}
}

// TestFailedDownload: a demo that keeps failing doesn't hold the account's later matches. It's
// recorded as failed, shown in the status, and retried later with the link it had.
func TestFailedDownload(t *testing.T) {
	ctx := context.Background()
	e := newDownloadEnv(t, ctx)
	d := e.srv.downloads
	codeB := "CSGO-Baaaa-aaaaa-aaaaa-aaaaa-aaaaa" // match 66
	e.setNext("76561198000000001", codeA, codeB)
	e.setNext("76561198000000001", codeB, codeC)
	e.mu.Lock()
	e.broken["/730/66_1.dem.bz2"] = true
	e.mu.Unlock()
	e.st.LinkAccount(ctx, player1, codeA, 0)
	syncNow := func() {
		t.Helper()
		if _, err := d.sync(ctx); err != nil {
			t.Fatal(err)
		}
	}
	failed := func() int32 { return e.srv.system.status().GetDownloads().GetFailed() }

	for i := 1; i < maxAttempts; i++ {
		syncNow()
		// C is downloaded already, but B holds the chain.
		if a, _ := e.st.LinkedAccount(ctx, player1); a.LastCode != codeA || strings.Contains(e.files(), "match730_66_1") {
			t.Fatalf("after %d failures: at %s, files %s", i, a.LastCode, e.files())
		}
	}
	syncNow()
	if a, _ := e.st.LinkedAccount(ctx, player1); a.LastCode != codeC || !strings.Contains(e.files(), "match730_67_1.dem.info") {
		t.Errorf("after %d failures the chain should move on: at %s, files %s", maxAttempts, a.LastCode, e.files())
	}
	if dl, _ := e.st.DownloadOf(ctx, codeB); dl == nil || dl.State != store.DownloadFailed || dl.DemoURL == "" || len(dl.Info) == 0 {
		t.Errorf("failed match: %+v", dl)
	}
	if failed() != 1 {
		t.Errorf("status: %d failed, want 1", failed())
	}
	if strings.Contains(e.files(), ".part") || strings.Contains(e.files(), "match730_66_1") {
		t.Errorf("a failed download left files: %s", e.files())
	}

	// Not retried before its time (15 minutes); then after the waits, 15 minutes, an hour, 6 hours.
	if d.failedWait(0) != 15*time.Minute || d.failedWait(1) != time.Hour || d.failedWait(2) != 6*time.Hour || d.failedWait(9) != 6*time.Hour {
		t.Errorf("waits: %v %v %v %v", d.failedWait(0), d.failedWait(1), d.failedWait(2), d.failedWait(9))
	}
	t.Setenv("TFPARSER_FAKE_DOWNLOADER", "fail")
	syncNow()
	if failed() != 1 || d.retried[codeB] != 0 {
		t.Errorf("retried before its wait: %d failed, %d retries", failed(), d.retried[codeB])
	}
	changed := 0
	d.matchChanged = func() { changed++ }
	d.failedRetries = []time.Duration{0, time.Hour}
	if err := d.retryAlone(ctx); err != nil {
		t.Fatal(err)
	}
	if d.retried[codeB] != 1 || failed() != 1 || changed != 1 {
		t.Errorf("first automatic retry, still broken: %d retries, %d failed, %d changes", d.retried[codeB], failed(), changed)
	}
	if err := d.retryAlone(ctx); err != nil {
		t.Fatal(err)
	}
	if d.retried[codeB] != 1 || changed != 1 {
		t.Errorf("retried again before the hour: %d retries, %d changes", d.retried[codeB], changed)
	}

	// "Try again": at once, with the link it had, without the Game Coordinator.
	e.mu.Lock()
	e.broken["/730/66_1.dem.bz2"] = false
	e.mu.Unlock()
	d.tryAgain(codeB)
	if err := d.retryAlone(ctx); err != nil {
		t.Fatal(err)
	}
	if dl, _ := e.st.DownloadOf(ctx, codeB); dl == nil || dl.State != store.Downloaded || !strings.Contains(e.files(), "match730_66_1.dem.info") {
		t.Errorf("after trying again: %+v, files %s", dl, e.files())
	}
	if failed() != 0 || changed != 2 {
		t.Errorf("status after trying again: %d failed, %d changes", failed(), changed)
	}
	if _, ok := d.retried[codeB]; ok {
		t.Error("the retries' count outlived the failure")
	}
}

// TestDemoNotPublishedYet: Valve gives a just-played match's link before its demo is on the
// replay server. A 404 then isn't an expired demo: the match waits, the
// account is up to date, and the next sync downloads it. An old match's 404 is still expired, and
// demos recorded as expired that way before the fix are checked again.
func TestDemoNotPublishedYet(t *testing.T) {
	ctx := context.Background()
	e := newDownloadEnv(t, ctx)
	d := e.srv.downloads
	codeU := "CSGO-Uaaaa-aaaaa-aaaaa-aaaaa-aaaaa" // match 85, played an hour ago
	e.setNext("76561198000000001", codeA, codeU)
	e.mu.Lock()
	e.missing["/730/85_1.dem.bz2"] = true
	e.mu.Unlock()
	e.st.LinkAccount(ctx, player1, codeA, 0)
	syncNow := func() {
		t.Helper()
		if _, err := d.sync(ctx); err != nil {
			t.Fatal(err)
		}
	}

	syncNow()
	if dl, _ := e.st.DownloadOf(ctx, codeU); dl != nil {
		t.Errorf("a demo not published yet was recorded: %+v", dl)
	}
	if a, _ := e.st.LinkedAccount(ctx, player1); a.LastCode != codeA || a.Status != int32(tfparserv1.LinkedAccount_DOWNLOAD_STATUS_UP_TO_DATE) {
		t.Errorf("waiting for Valve: %+v", a)
	}
	e.mu.Lock()
	e.missing["/730/85_1.dem.bz2"] = false
	e.mu.Unlock()
	syncNow()
	if dl, _ := e.st.DownloadOf(ctx, codeU); dl == nil || dl.State != store.Downloaded {
		t.Errorf("once published: %+v", dl)
	}

	// Recorded as expired minutes after its match (before the fix): checked again, downloaded.
	early := store.Download{ShareCode: "CSGO-Xaaaa-aaaaa-aaaaa-aaaaa-aaaaa", MatchID: 88, PlayedAt: time.Now().Add(-time.Hour),
		State: store.DownloadExpired, DemoURL: os.Getenv("TFPARSER_FAKE_DEMOS") + "/730/88_1.dem.bz2", Info: []byte{0x10, 88}}
	old := early
	old.ShareCode, old.MatchID, old.PlayedAt, old.DemoURL = "CSGO-Yaaaa-aaaaa-aaaaa-aaaaa-aaaaa", 89, time.Now().Add(-48*time.Hour), os.Getenv("TFPARSER_FAKE_DEMOS")+"/730/89_1.dem.bz2"
	for _, dl := range []store.Download{early, old} {
		if err := e.st.RecordDownload(ctx, dl); err != nil {
			t.Fatal(err)
		}
	}
	d.failedCheck = 0
	if err := d.retryAlone(ctx); err != nil {
		t.Fatal(err)
	}
	if dl, _ := e.st.DownloadOf(ctx, early.ShareCode); dl == nil || dl.State != store.Downloaded {
		t.Errorf("expired too early: %+v", dl)
	}
	if dl, _ := e.st.DownloadOf(ctx, old.ShareCode); dl == nil || dl.State != store.DownloadExpired {
		t.Errorf("an old expired demo was tried again: %+v", dl)
	}
	// "Check again" on it: asked for at once with its link.
	d.tryAgain(old.ShareCode)
	if err := d.retryAlone(ctx); err != nil {
		t.Fatal(err)
	}
	if dl, _ := e.st.DownloadOf(ctx, old.ShareCode); dl == nil || dl.State != store.Downloaded {
		t.Errorf("checked again: %+v", dl)
	}
}

// TestDownloadActivity checks the status line's activity: checking while asking Steam,
// "demo i of n" while downloading, and when the last check was.
func TestDownloadActivity(t *testing.T) {
	ctx := context.Background()
	e := newDownloadEnv(t, ctx)
	e.setNext("76561198000000001", codeA, codeC)
	e.st.LinkAccount(ctx, player1, codeA, 0)
	if got := e.srv.downloads.status(ctx); got.GetChecking() || got.GetDownloadingIndex() != 0 || got.GetLastChecked() != nil {
		t.Errorf("before any sync: %v", got)
	}

	var checking []bool
	var downloading [][2]int32
	e.mu.Lock()
	e.onAPI = func() { checking = append(checking, e.srv.downloads.status(ctx).GetChecking()) }
	e.onDemo = func() {
		s := e.srv.downloads.status(ctx)
		downloading = append(downloading, [2]int32{s.GetDownloadingIndex(), s.GetDownloadingCount()})
		if s.GetChecking() {
			t.Error("still checking while downloading")
		}
	}
	e.mu.Unlock()

	before := time.Now()
	if _, err := e.srv.downloads.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(checking) == 0 || !checking[0] {
		t.Errorf("checking while asking Steam: %v", checking)
	}
	if want := [][2]int32{{1, 2}, {2, 2}}; len(downloading) != 2 || downloading[0] != want[0] || downloading[1] != want[1] {
		t.Errorf("downloading = %v, want %v", downloading, want)
	}
	got := e.srv.downloads.status(ctx)
	if got.GetChecking() || got.GetDownloadingIndex() != 0 || got.DownloadingPercent != nil {
		t.Errorf("after the sync: %v", got)
	}
	if lc := got.GetLastChecked(); lc == nil || lc.AsTime().Before(before.Truncate(time.Second)) {
		t.Errorf("last checked = %v, want after %v", lc, before)
	}
}

// TestDownloadRateLimited: a 429 partway through a walk keeps the matches found so far, which are
// downloaded, and the sync comes back soon (not after the hour) to go on from the last one.
func TestDownloadRateLimited(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	e := newDownloadEnv(t, ctx)
	d := e.srv.downloads
	d.limitedFirst = 30 * time.Millisecond
	e.setNext("76561198000000001", codeA, codeC)
	e.setNext("76561198000000001", codeC, codeD)
	e.mu.Lock()
	e.limited[codeC] = true // Steam refuses the next match after C
	e.mu.Unlock()
	e.st.LinkAccount(ctx, player1, codeA, 0)

	res, err := d.sync(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !res.limited {
		t.Errorf("result %+v, want rate limited", res)
	}
	if got, want := e.files(), "match730_65_1.dem match730_65_1.dem.info match730_67_1.dem match730_67_1.dem.info"; got != want {
		t.Errorf("replays holds %q, want %q", got, want)
	}
	a, err := e.st.LinkedAccount(ctx, player1)
	if err != nil {
		t.Fatal(err)
	}
	if a.LastCode != codeC || a.Status != int32(tfparserv1.LinkedAccount_DOWNLOAD_STATUS_STEAM_UNREACHABLE) {
		t.Errorf("account after the 429: %+v", a)
	}
	select {
	case <-d.checked:
	default:
		t.Error("the player sync is still held after the match check")
	}

	// The loop's own retry, with no trigger: still refused, then let through.
	done := make(chan struct{})
	go func() { defer close(done); d.run(ctx) }()
	defer func() { cancel(); <-done }()
	before := e.calls()
	for deadline := time.Now().Add(5 * time.Second); e.calls() < before+2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no sync again after the 429")
		}
	}
	e.mu.Lock()
	e.limited[codeC] = false
	e.mu.Unlock()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(e.files(), "match730_68_1.dem"); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("D never downloaded after the rate limit ended")
		}
	}
}

// TestDownloadScansEachDemo: the folder is scanned after each demo is saved, so a match is parsed
// while the next one downloads, not after the whole batch.
func TestDownloadScansEachDemo(t *testing.T) {
	ctx := context.Background()
	e := newDownloadEnv(t, ctx)
	d := e.srv.downloads
	e.setNext("76561198000000001", codeA, codeC)
	e.setNext("76561198000000001", codeC, codeD)
	e.st.LinkAccount(ctx, player1, codeA, 0)
	var seen []int // demos on disk at each scan
	d.written = func(string) {
		n := 0
		for _, f := range strings.Fields(e.files()) {
			if strings.HasSuffix(f, ".dem") {
				n++
			}
		}
		seen = append(seen, n)
	}
	if _, err := d.sync(ctx); err != nil {
		t.Fatal(err)
	}
	if len(seen) != 3 || seen[0] != 1 || seen[1] != 2 || seen[2] != 3 {
		t.Errorf("demos on disk at each scan: %v, want [1 2 3]", seen)
	}
}
