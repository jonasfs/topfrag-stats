package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"runtime"
	"time"
)

// The tray icon is its own small program, tfparser-tray next to the daemon: the daemon starts
// it when it runs in the background, so it's there whoever started the daemon (the app, or the
// login item). The tray quits by itself when the daemon stops answering, removing its icon
// cleanly; the daemon starts it again if it crashes.

// trayAvailable reports whether this OS has a tray program yet: Windows only for now; on Linux the
// app already works without one (GNOME hides tray icons).
func trayAvailable() bool { return runtime.GOOS == "windows" }

const (
	trayRestarts      = 5                // crashes in a row before giving up
	trayRestartWindow = 10 * time.Minute // a tray that ran this long resets the count
)

// startTray runs tfparser-tray from the daemon's folder for this daemon (see superviseTray).
func startTray(ctx context.Context, dataDir string, port int, info *log.Logger) {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	path := sibling(exe, "tfparser-tray")
	if _, err := os.Stat(path); err != nil {
		info.Printf("no tray icon: %v", err)
		return
	}
	superviseTray(ctx, path, "--data-dir", dataDir, fmt.Sprintf("http://127.0.0.1:%d", port))
}

// trayRetryDelay is the wait before starting a crashed tray again.
var trayRetryDelay = 2 * time.Second

// superviseTray runs the tray until it exits by itself (Quit, the daemon gone, another tray
// already running) or ctx ends; it starts it again after a crash, up to trayRestarts times in a row.
func superviseTray(ctx context.Context, path string, args ...string) {
	crashes := 0
	for ctx.Err() == nil {
		started := time.Now()
		err := exec.Command(path, args...).Run()
		var exit *exec.ExitError
		switch {
		case err == nil:
			return // it quit by itself
		case !errors.As(err, &exit):
			log.Printf("tray: starting %s: %v", path, err) // also goes to the debug file
			return
		}
		if time.Since(started) > trayRestartWindow {
			crashes = 0
		}
		crashes++
		log.Printf("tray: stopped (%v), %d of %d restarts", err, crashes, trayRestarts)
		if crashes >= trayRestarts {
			return
		}
		select {
		case <-ctx.Done():
		case <-time.After(trayRetryDelay):
		}
	}
}
