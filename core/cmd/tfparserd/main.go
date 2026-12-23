// Command tfparserd is the TopFrag Stats background daemon: it owns the database and serves the
// RPC API to UIs on localhost.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"syscall"
	"time"
	// The IANA time zone database, for periods in the UI's zone: Windows has none Go can read.
	_ "time/tzdata"

	"topfrag.org/tfparser/core/internal/autostart"
	"topfrag.org/tfparser/core/internal/config"
	"topfrag.org/tfparser/core/internal/debuglog"
	"topfrag.org/tfparser/core/internal/importer"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/server"
	"topfrag.org/tfparser/core/internal/store"
	"topfrag.org/tfparser/core/internal/update"
)

// serviceLogName is the console output of a daemon the app started (-background).
const serviceLogName = "TopFragStats-service.log"

// exitAlreadyRunning is the exit code when another daemon has the data folder: the app then
// just connects to that one.
const exitAlreadyRunning = 3

func main() {
	dataDirFlag := flag.String("data-dir", "", "folder for the database and backups (default: per-OS data folder)")
	port := flag.Int("port", config.DefaultPort, "localhost port to listen on")
	workerFlag := flag.String("worker", "", "the tfparser-worker binary (default: next to this one)")
	background := flag.Bool("background", false, "started by the app: write console output to "+serviceLogName+" in the data folder")
	quit := flag.Bool("quit", false, "for the installer: stop the running service and exit")
	uninstallFlag := flag.Bool("uninstall", false, "for the uninstaller: stop the service, remove CS2's config and the startup entry")
	purge := flag.Bool("purge", false, "with -uninstall: also delete the saved Steam keys and logins")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Information goes to the console (a file when the app started us); errors from the log
	// package also go to the debug file.
	var console io.Writer = os.Stderr
	info := debuglog.Info
	dataDir := *dataDirFlag
	if dataDir == "" {
		var err error
		if dataDir, err = config.DataDir(); err != nil {
			info.Fatal(err)
		}
	}
	if *quit || *uninstallFlag {
		err := quitService(dataDir, *port)
		if err == nil && *uninstallFlag {
			var sec *secrets.Store
			if *purge {
				sec = secrets.OpenDefault(dataDir)
			}
			err = uninstall(dataDir, sec)
		}
		if err != nil {
			info.Fatal(err)
		}
		return
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		info.Fatal(err)
	}
	// One daemon per data folder: a second one (two windows starting it at once) exits quietly.
	lock, err := config.LockDataDir(dataDir)
	if errors.Is(err, config.ErrAlreadyRunning) {
		info.Print(err)
		os.Exit(exitAlreadyRunning)
	} else if err != nil {
		info.Fatal(err)
	}
	defer lock.Close()
	if *background {
		// Rewritten at each start: the window reads its last line if the service stops.
		if f, err := os.Create(filepath.Join(dataDir, serviceLogName)); err == nil {
			defer f.Close()
			console = f
			info.SetOutput(f)
		}
	}
	openDebugLog(dataDir, console)
	defer debuglog.Default.Flush()

	// The tray icon once the server listens, for the daemon's whole life (not per restart).
	var trayOnce sync.Once
	listening := func() {
		if *background && trayAvailable() {
			trayOnce.Do(func() { go startTray(ctx, dataDir, *port, info) })
		}
	}
	start := startupEntry(*dataDirFlag, *port)
	for {
		err := run(ctx, dataDir, *port, *workerFlag, info, listening, start)
		if errors.Is(err, server.ErrRestart) {
			info.Print("restarting")
			continue // after a restore: a fresh store and server, so nothing stale stays
		}
		if err != nil {
			debuglog.Report("daemon", "starting", err, "")
			debuglog.Default.Flush()
			lock.Close()
			info.Fatal(err)
		}
		return
	}
}

// openDebugLog starts TopFragStats-debug.log in the data folder: errors from every part of the app,
// for users to send. A crash's output goes to a file folded into it at the next start;
// the UI's crash file is folded in within a minute.
func openDebugLog(dataDir string, console io.Writer) {
	debuglog.Default = debuglog.Open(dataDir, func() string {
		return fmt.Sprintf("TopFrag Stats debug file. Send it when you report a problem: it lists errors, never keys or passwords.\n"+
			"Background service %s · %s/%s · %d threads · parser libraries %s\n\n",
			config.Version, runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), importer.Libraries())
	})
	log.SetOutput(io.MultiWriter(console, debuglog.Default.Writer(func() string { return config.Version })))
	if f, err := os.OpenFile(filepath.Join(dataDir, debuglog.CrashName), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		debug.SetCrashOutput(f, debug.CrashOptions{})
		f.Close() // SetCrashOutput keeps its own copy
	}
	debuglog.Default.FoldCrashes()
	debuglog.Default.Flush() // the file exists from the start, so users can always find it
	go func() {
		for range time.Tick(time.Minute) {
			debuglog.Default.FoldCrashes()
		}
	}()
}

// run serves until ctx ends or the server stops; listening is called once it accepts calls.
func run(ctx context.Context, dataDir string, port int, workerPath string, info *log.Logger, listening func(), start *autostart.Entry) error {

	dbPath := filepath.Join(dataDir, config.DBName)
	// A restore waiting from before a restart (or a crash right after a restore was asked for).
	if restored, err := server.ApplyRestore(dataDir, dbPath); err != nil {
		return fmt.Errorf("restoring the backup: %w", err)
	} else if restored {
		info.Print("restored the database from a backup")
	}
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		if errors.Is(err, store.ErrSchemaTooNew) {
			return errors.New("this database was created by a newer version of TopFrag Stats; please update")
		}
		return err
	}
	defer st.Close()

	if workerPath == "" {
		if workerPath, err = defaultWorker(); err != nil {
			return err
		}
	}
	if _, err := os.Stat(workerPath); err != nil {
		return fmt.Errorf("parser worker not found: %w", err)
	}

	srv, err := server.New(ctx, st, dataDir, port, server.Options{WorkerPath: workerPath, DownloaderPath: sibling(workerPath, "tfparser-downloader"), Autostart: start, Updates: update.Default()})
	if err != nil {
		if errors.Is(err, server.ErrPortInUse) {
			return fmt.Errorf("port %d is used by another program (or another copy of TopFrag Stats)", port)
		}
		return err
	}
	info.Printf("tfparserd %s listening on %s, data in %s", config.Version, srv.Addr(), dataDir)
	listening()
	return srv.Run(ctx)
}

// startupEntry runs the app beside this binary at sign-in with --background: it starts this service
// and exits without a window. The app has no console, so nothing flashes, as starting tfparserd
// directly would. The data folder and port go along when they aren't the defaults, so a test copy
// starts on its test data. Nil where the OS has no entry yet.
func startupEntry(dataDir string, port int) *autostart.Entry {
	exe, err := os.Executable()
	if err != nil {
		log.Printf("start at login: %v", err)
		return nil
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	args := []string{"--background"}
	if dataDir != "" {
		if abs, err := filepath.Abs(dataDir); err == nil {
			dataDir = abs
		}
		args = append(args, "--data-dir", dataDir)
	}
	if port != config.DefaultPort {
		args = append(args, fmt.Sprintf("http://127.0.0.1:%d/", port))
	}
	e, _ := autostart.New(sibling(exe, "tfparser-ui"), args...)
	return e
}

// defaultWorker is tfparser-worker in the daemon's own folder, where the installer puts both.
func defaultWorker() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	name := "tfparser-worker"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(exe), name), nil
}

// sibling is another of the app's binaries, in the same folder as path.
func sibling(path, name string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(filepath.Dir(path), name)
}
