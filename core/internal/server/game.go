package server

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/game"
	"topfrag.org/tfparser/core/internal/importer"
	"topfrag.org/tfparser/core/internal/store"
)

const gsiTokenKey = "gsi_token"

// gameManager keeps CS2's GSI config current, follows CS through the monitor, and turns its
// state into the importer's gate.
type gameManager struct {
	store    *store.Store
	port     int
	receiver *game.Receiver
	monitor  *game.Monitor
	importer *importer.Importer // nil without parsing
	changed  func()             // publishes the status
	// Set before run: a match reached game over, CS2 closed (downloads).
	matchEnded, csClosed func()

	mu      sync.Mutex
	token   string
	state   tfparserv1.GameIntegration_State
	csgo    string
	errText string
	running bool
}

func newGameManager(ctx context.Context, st *store.Store, port int, im *importer.Importer, changed func()) (*gameManager, error) {
	token, err := st.Value(ctx, gsiTokenKey)
	if err != nil {
		return nil, err
	}
	if token == "" {
		token = game.NewToken()
		if err := st.SetValue(ctx, gsiTokenKey, token); err != nil {
			return nil, err
		}
	}
	g := &gameManager{store: st, port: port, importer: im, changed: changed, token: token,
		state: tfparserv1.GameIntegration_STATE_OFF}
	g.receiver = game.NewReceiver(g.currentToken, func() { g.monitor.Check() }, func() {
		if g.matchEnded != nil {
			g.matchEnded()
		}
	})
	g.monitor = game.NewMonitor(g.receiver, g.onState)
	return g, nil
}

func (g *gameManager) currentToken() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.token
}

// onState applies a new CS state: what may parse, and the status for the UI.
func (g *gameManager) onState(s game.State) {
	if g.importer != nil {
		g.importer.SetGate(s.AllowNew(), s.AllowReparse())
	}
	g.mu.Lock()
	if g.state == tfparserv1.GameIntegration_STATE_RESTART_CS2 && s.GSIFresh {
		g.state = tfparserv1.GameIntegration_STATE_OK // CS2 restarted and reads the config
	}
	closed := g.running && !s.Running
	g.running = s.Running
	g.mu.Unlock()
	if closed && g.csClosed != nil {
		g.csClosed()
	}
	if g.changed != nil {
		g.changed()
	}
}

// apply follows the settings: the GSI config (created, kept current or removed) and the pause.
func (g *gameManager) apply(s *tfparserv1.Settings) {
	g.monitor.SetNeverPause(s.GetParseWhileCsRunning())

	state, csgo, errText := tfparserv1.GameIntegration_STATE_OFF, "", ""
	dir, err := game.FindCS2(s.GetCs2Folder())
	switch {
	case !s.GetGameIntegration():
		if err == nil {
			if rerr := game.RemoveConfig(dir); rerr != nil {
				log.Printf("game: removing the GSI config: %v", rerr)
			}
		}
	case errors.Is(err, game.ErrNotFound):
		state = tfparserv1.GameIntegration_STATE_CS2_NOT_FOUND
	default:
		csgo = dir
		state = tfparserv1.GameIntegration_STATE_OK
		if game.CheckConfig(dir, g.port, g.currentToken()) != game.ConfigCurrent {
			if werr := game.WriteConfig(dir, g.port, g.currentToken()); werr != nil {
				state, errText = tfparserv1.GameIntegration_STATE_WRITE_FAILED, werr.Error()
			} else if g.monitor.State().Running {
				state = tfparserv1.GameIntegration_STATE_RESTART_CS2 // CS2 reads it at launch
			}
		}
	}
	g.mu.Lock()
	g.state, g.csgo, g.errText = state, csgo, errText
	g.mu.Unlock()
	g.monitor.Check()
}

func (g *gameManager) status() *tfparserv1.GameStatus {
	s := g.monitor.State()
	g.mu.Lock()
	integration := &tfparserv1.GameIntegration{State: g.state, Cs2Folder: g.csgo, Error: g.errText, ReceivingEvents: s.GSIFresh}
	g.mu.Unlock()
	out := &tfparserv1.GameStatus{
		Running: s.Running, Bypassed: s.Bypassed, Integration: integration,
		ParsePause: map[game.Pause]tfparserv1.ParsePause{
			game.PauseLiveMatch: tfparserv1.ParsePause_PARSE_PAUSE_LIVE_MATCH,
			game.PauseNoGSI:     tfparserv1.ParsePause_PARSE_PAUSE_CS_RUNNING_NO_GSI,
			game.PauseReparses:  tfparserv1.ParsePause_PARSE_PAUSE_REPARSES_WAIT,
		}[s.Pause],
	}
	if g.importer != nil {
		st := g.importer.Status()
		out.HeldNew, out.HeldReparses = int32(st.HeldNew), int32(st.HeldReparses)
	}
	return out
}

func (g *gameManager) inMatch() bool { return g.monitor.State().InMatch }

func (g *gameManager) csRunning() bool { return g.monitor.State().Running }

// run follows CS until ctx ends, re-checking the GSI config now and then, e.g. after CS2 was
// reinstalled (recreated if missing or wrong).
func (g *gameManager) run(ctx context.Context, settings func() *tfparserv1.Settings) {
	go g.monitor.Run(ctx)
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			g.apply(settings())
		}
	}
}
