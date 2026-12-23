package game

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

// Heartbeat is how often CS2 sends GSI even without changes. Silence for longer than twice that
// while CS2 runs means GSI isn't working (not set up, or CS2 started before the config existed).
const Heartbeat = 10 * time.Second

// gsiEvent is the part of CS2's GSI payload the daemon reads.
type gsiEvent struct {
	Map *struct {
		Phase string `json:"phase"` // warmup, live, intermission, gameover; no map in the menu
		Name  string `json:"name"`
	} `json:"map"`
	Auth struct {
		Token string `json:"token"`
	} `json:"auth"`
}

// Receiver handles CS2's GSI events.
type Receiver struct {
	token func() string
	// onChange is called when the match state changes; onMatchEnd when a match reaches game over.
	onChange, onMatchEnd func()

	mu       sync.Mutex
	last     time.Time
	inMatch  bool
	mapName  string
	gameOver bool
}

func NewReceiver(token func() string, onChange, onMatchEnd func()) *Receiver {
	return &Receiver{token: token, onChange: onChange, onMatchEnd: onMatchEnd}
}

func (g *Receiver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var ev gsiEvent
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&ev); err != nil {
		http.Error(w, "invalid event", http.StatusBadRequest)
		return
	}
	want := g.token()
	if want == "" || subtle.ConstantTimeCompare([]byte(ev.Auth.Token), []byte(want)) != 1 {
		http.Error(w, "invalid token", http.StatusUnauthorized)
		return
	}
	g.update(ev, time.Now())
	w.WriteHeader(http.StatusOK)
}

func (g *Receiver) update(ev gsiEvent, now time.Time) {
	inMatch := ev.Map != nil && ev.Map.Phase != "gameover"
	gameOver := ev.Map != nil && ev.Map.Phase == "gameover"

	g.mu.Lock()
	changed := inMatch != g.inMatch
	ended := gameOver && !g.gameOver
	g.last, g.inMatch, g.gameOver = now, inMatch, gameOver
	if ev.Map != nil {
		g.mapName = ev.Map.Name
	}
	g.mu.Unlock()

	if ended && g.onMatchEnd != nil {
		g.onMatchEnd()
	}
	if changed && g.onChange != nil {
		g.onChange()
	}
}

// State is what GSI says now: whether it's been heard from recently, and whether a match (warmup
// included) is on.
func (g *Receiver) State(now time.Time) (fresh, inMatch bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	fresh = !g.last.IsZero() && now.Sub(g.last) <= 2*Heartbeat+5*time.Second
	return fresh, fresh && g.inMatch
}
