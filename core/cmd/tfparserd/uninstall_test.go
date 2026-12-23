package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"topfrag.org/tfparser/core/internal/game"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/store"
)

// TestQuitNothingRunning: the installer's -quit with no service and no data folder returns at once.
func TestQuitNothingRunning(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if err := quitService(filepath.Join(t.TempDir(), "missing"), port); err != nil {
		t.Fatal(err)
	}
	if err := quitService(t.TempDir(), port); err != nil {
		t.Fatal(err)
	}
}

// TestUninstall: CS2's config goes, another tool's stays; with purge the secrets go too.
func TestUninstall(t *testing.T) {
	ctx := context.Background()
	data, cs2 := t.TempDir(), t.TempDir()
	cfg := filepath.Join(cs2, "game", "csgo", "cfg")
	if err := os.MkdirAll(cfg, 0o700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(cs2, "game", "csgo", "gameinfo.gi"), nil, 0o600) // what FindCS2 looks for
	if err := game.WriteConfig(filepath.Join(cs2, "game", "csgo"), 47610, "t"); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(cfg, "gamestate_integration_other.cfg")
	os.WriteFile(other, []byte("x"), 0o600)
	st, err := store.Open(ctx, filepath.Join(data, "tfparser.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSettings(ctx, `{"cs2Folder":`+quoteJSON(cs2)+`}`); err != nil {
		t.Fatal(err)
	}
	if err := st.LinkAccount(ctx, 76561198000000001, "CSGO-x", 0); err != nil {
		t.Fatal(err)
	}
	st.Close()
	sec := secrets.InFileFor(data)
	sec.Set(secrets.SteamAPIKey, "k")
	sec.Set(secrets.AuthCode(76561198000000001), "a")

	if err := uninstall(data, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cfg, game.ConfigName)); !os.IsNotExist(err) {
		t.Errorf("our config: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("other tool's config: %v", err)
	}
	if v, _ := sec.Get(secrets.SteamAPIKey); v != "k" {
		t.Errorf("kept secrets: key %q", v)
	}
	if err := uninstall(data, sec); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{secrets.SteamAPIKey, secrets.AuthCode(76561198000000001)} {
		if v, _ := sec.Get(n); v != "" {
			t.Errorf("purged %s: %q", n, v)
		}
	}
}

func quoteJSON(s string) string { b, _ := json.Marshal(s); return string(b) }
