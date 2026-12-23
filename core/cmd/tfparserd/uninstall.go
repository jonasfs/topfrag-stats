package main

// The installer's helpers: the NSIS installer runs these hidden, so what the
// service knows (where CS2 is, which startup entry is this copy's, which secrets exist) isn't
// repeated in the installer script.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/autostart"
	"topfrag.org/tfparser/core/internal/config"
	"topfrag.org/tfparser/core/internal/game"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/store"
)

// quitWait is how long -quit waits for the service to stop.
const quitWait = 20 * time.Second

// quitService asks the service on port to shut down, as Quit in the app does, and waits until the
// port is free and the data folder's lock is released. Nothing running is fine.
func quitService(dataDir string, port int) error {
	if _, err := os.Stat(dataDir); errors.Is(err, os.ErrNotExist) {
		dataDir = "" // never set up: only the port to wait for
	}
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	client := tfparserv1connect.NewSystemServiceClient(&http.Client{Timeout: 5 * time.Second}, "http://"+addr)
	_, err := client.Shutdown(context.Background(), connect.NewRequest(&tfparserv1.ShutdownRequest{}))
	if err != nil && !listening(addr) {
		err = nil // nothing there
	}
	if err != nil {
		return fmt.Errorf("asking the service to stop: %w", err)
	}
	deadline := time.Now().Add(quitWait)
	for time.Now().Before(deadline) {
		if !listening(addr) {
			if dataDir == "" {
				return nil
			}
			lock, err := config.LockDataDir(dataDir)
			if err == nil {
				lock.Close()
				return nil
			}
			if !errors.Is(err, config.ErrAlreadyRunning) {
				return err
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("the service didn't stop in time")
}

func listening(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, time.Second)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// uninstall undoes what the service set up outside its data folder: CS2's GSI config and the
// startup entry (only if it starts this copy). With purge, it also deletes the secrets (the API key,
// the Game Coordinator login, each linked account's authentication code); the installer then
// deletes the data folder. The service must be stopped (quitService) first. sec is nil when the
// secrets are kept.
func uninstall(dataDir string, sec *secrets.Store) error {
	var errs []error
	if exe, err := os.Executable(); err == nil {
		if e, ok := autostart.New(sibling(exe, "tfparser-ui")); ok {
			errs = append(errs, e.Apply(false))
		}
	}
	if _, err := os.Stat(filepath.Join(dataDir, config.DBName)); err != nil {
		return errors.Join(errs...) // no library: nothing else was set up
	}
	lock, err := config.LockDataDir(dataDir)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	defer lock.Close()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(dataDir, config.DBName))
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	defer st.Close()

	settings := &tfparserv1.Settings{}
	if data, err := st.LoadSettings(ctx); err != nil {
		errs = append(errs, err)
	} else if data != "" {
		errs = append(errs, protojson.Unmarshal([]byte(data), settings))
	}
	if dir, err := game.FindCS2(settings.GetCs2Folder()); err == nil {
		errs = append(errs, game.RemoveConfig(dir))
	}
	if sec != nil {
		errs = append(errs, sec.Delete(secrets.SteamAPIKey), sec.Delete(secrets.RefreshToken))
		accounts, err := st.LinkedAccounts(ctx)
		errs = append(errs, err)
		for _, a := range accounts {
			errs = append(errs, sec.Delete(secrets.AuthCode(uint64(a.SteamID))))
		}
	}
	return errors.Join(errs...)
}
