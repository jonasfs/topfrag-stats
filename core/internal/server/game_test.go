package server

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/game"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/store"
)

func TestGameIntegration(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := New(ctx, st, dir, 0, Options{Secrets: secrets.InFileFor(dir)})
	if err != nil {
		t.Fatal(err)
	}
	var running atomic.Bool
	srv.game.monitor.SetProcessCheck(running.Load)
	done := make(chan struct{})
	go func() { defer close(done); srv.Run(ctx) }()
	defer func() { cancel(); <-done }()
	base := "http://" + srv.Addr()
	system := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)

	// A CS2 install the user picked, with the game/csgo layout.
	install := filepath.Join(t.TempDir(), "Counter-Strike Global Offensive")
	csgo := filepath.Join(install, "game", "csgo")
	os.MkdirAll(filepath.Join(csgo, "cfg"), 0o755)
	os.WriteFile(filepath.Join(csgo, "gameinfo.gi"), nil, 0o644)

	status := func() *tfparserv1.GameStatus {
		t.Helper()
		res, err := system.GetStatus(ctx, connect.NewRequest(&tfparserv1.GetStatusRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetGame()
	}
	if s := status().GetIntegration().GetState(); s != tfparserv1.GameIntegration_STATE_OFF {
		t.Errorf("before agreeing: %v", s)
	}

	// CS2 is running when the user agrees: the config takes effect at the next start.
	running.Store(true)
	srv.game.monitor.Check()
	if _, err := system.UpdateSettings(ctx, connect.NewRequest(&tfparserv1.UpdateSettingsRequest{
		Settings:   &tfparserv1.Settings{GameIntegration: true, Cs2Folder: install},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"game_integration", "cs2_folder"}},
	})); err != nil {
		t.Fatal(err)
	}
	g := status()
	if g.GetIntegration().GetState() != tfparserv1.GameIntegration_STATE_RESTART_CS2 || g.GetIntegration().GetCs2Folder() != csgo {
		t.Errorf("after agreeing with CS2 open: %v", g.GetIntegration())
	}
	if g.GetParsePause() != tfparserv1.ParsePause_PARSE_PAUSE_CS_RUNNING_NO_GSI {
		t.Errorf("CS2 running without GSI: %v", g.GetParsePause())
	}

	// CS2 restarted and sends events with the token from the config.
	cfg, err := os.ReadFile(filepath.Join(csgo, "cfg", game.ConfigName))
	if err != nil {
		t.Fatal(err)
	}
	token := regexp.MustCompile(`"token" "([0-9a-f]+)"`).FindSubmatch(cfg)[1]
	post := func(body string) int {
		res, err := http.Post(base+game.GSIPath, "application/json", bytes.NewBufferString(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if code := post(`{"map":{"phase":"live"},"auth":{"token":"guess"}}`); code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", code)
	}
	if code := post(`{"map":{"phase":"live"},"auth":{"token":"` + string(token) + `"}}`); code != http.StatusOK {
		t.Fatalf("event: %d", code)
	}
	g = status()
	if g.GetParsePause() != tfparserv1.ParsePause_PARSE_PAUSE_LIVE_MATCH || g.GetIntegration().GetState() != tfparserv1.GameIntegration_STATE_OK ||
		!g.GetIntegration().GetReceivingEvents() {
		t.Errorf("live match: %v", g)
	}
	res, _ := system.GetStatus(ctx, connect.NewRequest(&tfparserv1.GetStatusRequest{}))
	if !res.Msg.GetInLiveMatch() {
		t.Error("in_live_match not set")
	}

	// [Parse now], then the menu.
	if _, err := system.BypassGamePause(ctx, connect.NewRequest(&tfparserv1.BypassGamePauseRequest{})); err != nil {
		t.Fatal(err)
	}
	if g := status(); g.GetParsePause() != tfparserv1.ParsePause_PARSE_PAUSE_UNSPECIFIED || !g.GetBypassed() {
		t.Errorf("bypassed: %v", g)
	}

	// Turned off: the config is removed.
	if _, err := system.UpdateSettings(ctx, connect.NewRequest(&tfparserv1.UpdateSettingsRequest{
		Settings: &tfparserv1.Settings{}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"game_integration"}},
	})); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(csgo, "cfg", game.ConfigName)); !os.IsNotExist(err) {
		t.Errorf("config still there after turning it off: %v", err)
	}
}
