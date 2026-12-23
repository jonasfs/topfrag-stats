// Package server exposes the daemon's RPC API on localhost.
package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/autostart"
	"topfrag.org/tfparser/core/internal/debuglog"
	"topfrag.org/tfparser/core/internal/download"
	"topfrag.org/tfparser/core/internal/events"
	"topfrag.org/tfparser/core/internal/game"
	"topfrag.org/tfparser/core/internal/importer"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/steamapi"
	"topfrag.org/tfparser/core/internal/store"
	"topfrag.org/tfparser/core/internal/update"
	"topfrag.org/tfparser/core/internal/weaponstats"
	"topfrag.org/tfparser/core/internal/worker"
)

// ErrPortInUse means another program (or another daemon) already listens on the port.
var ErrPortInUse = errors.New("port already in use")

type Server struct {
	http      *http.Server
	listener  net.Listener
	system    *systemService
	importer  *importer.Importer // nil without a worker
	game      *gameManager
	steam     *steamService
	downloads *downloadManager
	history   *autoHistory
	sync      *steamSync
	notifier  *notifier
	swing     *swingJob
	// ctx ends when the server should stop: cancelled by Run's caller or by a Shutdown call.
	ctx  context.Context
	stop context.CancelFunc
	// Set when the server stopped for a restart rather than a shutdown.
	restarting atomic.Bool
}

// reportErrors puts the daemon's own failures behind API calls into the debug file: internal and
// unknown errors, which mean a bug or a broken environment rather than a bad request.
var reportErrors = connect.WithInterceptors(connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		res, err := next(ctx, req)
		if code := connect.CodeOf(err); err != nil && (code == connect.CodeInternal || code == connect.CodeUnknown || code == connect.CodeDataLoss) {
			debuglog.Report("api", req.Spec().Procedure, err, "")
		}
		return res, err
	}
}))

// Options are the daemon's parts that tests replace.
type Options struct {
	// The tfparser-worker binary; empty turns parsing off (tests of the API alone).
	WorkerPath string
	// Secrets, by default the OS secure storage under "TopFrag Stats". Tests pass their own, so
	// they never touch the user's real secrets.
	Secrets *secrets.Store
	// Steam's Web API, by default the real one.
	SteamAPI *steamapi.Client
	// The tfparser-downloader binary.
	DownloaderPath string
	// The startup entry kept in step with start_at_login; nil leaves it alone (tests, and
	// systems without one).
	Autostart *autostart.Entry
	// Where new versions come from; nil doesn't look for any (tests).
	Updates *update.Source
}

// New builds the server and binds to 127.0.0.1:port; port 0 picks a free port (used by tests).
func New(ctx context.Context, st *store.Store, dataDir string, port int, opts Options) (*Server, error) {
	workerPath := opts.WorkerPath
	if opts.Secrets == nil {
		opts.Secrets = secrets.OpenDefault(dataDir)
	}
	if opts.SteamAPI == nil {
		opts.SteamAPI = steamapi.New()
	}
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		var opErr *net.OpError
		if errors.As(err, &opErr) && opErr.Op == "listen" {
			return nil, fmt.Errorf("%w: %d: %v", ErrPortInUse, port, err)
		}
		return nil, err
	}
	port = ln.Addr().(*net.TCPAddr).Port

	ctx, stop := context.WithCancel(ctx)
	s := &Server{listener: ln, ctx: ctx, stop: stop}

	bus := events.NewBus()
	s.system, err = newSystemService(ctx, st, bus, dataDir, stop)
	if err != nil {
		ln.Close()
		return nil, err
	}
	var sup *worker.Supervisor
	if workerPath != "" {
		sup = worker.NewSupervisor(worker.Options{Worker: workerPath})
		s.importer = importer.New(st, sup, bus.Publish)
	}
	if s.game, err = newGameManager(ctx, st, port, s.importer, s.system.publishStatus); err != nil {
		ln.Close()
		return nil, err
	}
	s.system.game = s.game
	s.system.restart = func() {
		s.restarting.Store(true)
		stop()
	}
	s.steam = &steamService{store: st, secrets: opts.Secrets, api: opts.SteamAPI,
		downloader: download.Runner{Binary: opts.DownloaderPath},
		csgoDir: func() string {
			dir, _ := game.FindCS2(s.system.currentSettings().GetCs2Folder())
			return dir
		},
		settings: s.system.currentSettings, changed: s.system.publishStatus,
		ctx: ctx, matchChanged: func() {
			bus.Publish(&tfparserv1.WatchEventsResponse{Time: timestamppb.Now(),
				Event: &tfparserv1.WatchEventsResponse_MatchChanged{MatchChanged: &tfparserv1.MatchChanged{}}})
		}}
	if err := st.LinkDownloads(ctx); err != nil {
		return nil, err
	}
	s.system.steam = s.steam
	var scan func(string)
	if s.importer != nil {
		scan = func(folder string) { s.importer.ScanFolder(ctx, folder) }
	}
	s.downloads = newDownloadManager(st, s.steam, s.system.currentSettings, scan)
	s.downloads.csRunning = s.game.csRunning
	s.downloads.matchChanged = func() {
		bus.Publish(&tfparserv1.WatchEventsResponse{Time: timestamppb.Now(),
			Event: &tfparserv1.WatchEventsResponse_MatchChanged{MatchChanged: &tfparserv1.MatchChanged{}}})
	}
	s.system.downloads = s.downloads
	s.steam.syncNow = s.downloads.syncNow
	s.history = newAutoHistory(s.steam, s.downloads)
	s.steam.historyNow = s.history.now
	s.game.matchEnded, s.game.csClosed = s.downloads.matchEnded, s.downloads.syncNow
	s.system.onChange = func(settings *tfparserv1.Settings, paused bool) {
		if sup != nil {
			sup.SetWorkers(int(settings.GetParseWorkers()))
			sup.SetPaused(paused)
		}
		s.game.apply(settings)
		if opts.Autostart != nil {
			if err := opts.Autostart.Apply(settings.GetStartAtLogin()); err != nil {
				log.Printf("start at login: %v", err)
			}
		}
	}
	s.system.changed()

	mux := http.NewServeMux()
	mux.Handle(game.GSIPath, s.game.receiver) // CS2's events
	mux.Handle(tfparserv1connect.NewSystemServiceHandler(s.system, reportErrors))
	// Not implemented yet: these answer with Connect's "unimplemented" code.
	tr := &tracer{st: st}
	if workerPath != "" {
		tr.read = worker.Options{Worker: workerPath}.Movement
	}
	mux.Handle(tfparserv1connect.NewMatchServiceHandler(&matchService{store: st, settings: s.system.currentSettings, tryAgain: s.downloads.tryAgain,
		tracer: tr}, reportErrors))
	avatars := filepath.Join(dataDir, "avatars")
	s.swing = &swingJob{st: st, subscribe: bus.Subscribe, publish: bus.Publish, importing: func() bool {
		return s.importer != nil && s.importer.Status().Queued > 0
	}}
	s.notifier = &notifier{publish: bus.Publish, settings: s.system.currentSettings, inMatch: s.game.inMatch}
	s.system.updates = newUpdater(ctx, opts.Updates, dataDir, st, s.system.currentSettings, s.notifier.notify, s.system.publishStatus)
	s.sync = &steamSync{store: st, steam: s.steam, api: opts.SteamAPI, secrets: opts.Secrets,
		settings: s.system.currentSettings, publish: bus.Publish, notify: s.notifier.notify, avatars: avatars,
		after: s.downloads.checked}
	mux.Handle(tfparserv1connect.NewPlayerServiceHandler(&playerService{store: st, avatars: avatars, weapons: weaponstats.NewLibrary(st),
		steam: s.steam, settings: s.system.currentSettings}, reportErrors))
	mux.Handle(tfparserv1connect.NewLibraryServiceHandler(&libraryService{ctx: ctx, store: st, importer: s.importer, settings: s.system.currentSettings}, reportErrors))
	mux.Handle(tfparserv1connect.NewSteamServiceHandler(s.steam, reportErrors))

	// HTTP/1.1 for browsers and HTTP/2 without TLS for gRPC clients such as the Rust UI's tonic.
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	protocols.SetUnencryptedHTTP2(true)

	s.http = &http.Server{
		Handler:           guard(port, mux),
		Protocols:         protocols,
		ReadHeaderTimeout: 10 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	return s, nil
}

// Addr is the address the server listens on.
func (s *Server) Addr() string { return s.listener.Addr().String() }

// Run serves until ctx is cancelled or a client calls Shutdown, then stops gracefully.
func (s *Server) Run(ctx context.Context) error {
	errc := make(chan error, 1)
	go func() { errc <- s.http.Serve(s.listener) }()
	go s.game.run(s.ctx, s.system.currentSettings)
	go s.downloads.run(s.ctx)
	go s.history.run(s.ctx)
	go s.system.updates.run(s.ctx)
	go s.sync.run(s.ctx)
	go s.notifier.run(s.ctx)
	go s.swing.run(s.ctx)
	go func() { // gun totals for demos parsed before there were any, once
		t := time.Now()
		if n, err := s.swing.st.TotalGuns(s.ctx); err != nil && s.ctx.Err() == nil {
			log.Printf("weapon stats: totals: %v", err)
		} else if n > 0 {
			log.Printf("weapon stats: totaled %d demos in %s", n, time.Since(t).Round(time.Second))
		}
	}()
	go s.system.runAutoBackups(s.ctx)
	if s.importer != nil {
		done := make(chan struct{})
		go func() {
			defer close(done)
			s.importer.Run(s.ctx)
		}()
		defer func() { <-done }() // workers are stopped before returning
	}

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	case <-s.ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	s.stop() // ends open event streams
	if err := s.http.Shutdown(shutdownCtx); err != nil {
		// Connections still open after the grace period, e.g. a client's spare connection that never
		// sent a request (Go waits up to 5 s for those): close them rather than hang or fail.
		s.http.Close()
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	if s.restarting.Load() {
		return ErrRestart
	}
	return nil
}
