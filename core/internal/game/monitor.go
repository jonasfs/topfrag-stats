package game

import (
	"context"
	"sync"
	"time"
)

// Pause is why parsing waits for CS.
type Pause int

const (
	PauseNone Pause = iota
	// A match is on (GSI): nothing new starts.
	PauseLiveMatch
	// CS runs but GSI isn't heard from, so a match can't be told from the menu: nothing starts.
	PauseNoGSI
	// CS is in the menu: new demos are parsed, reparses wait until CS closes.
	PauseReparses
)

// State is what the daemon knows about CS now.
type State struct {
	Running  bool // the cs2 process
	GSIFresh bool // GSI events arrive
	InMatch  bool
	// The user chose [Parse now] for this game session, or turned pausing off in settings.
	Bypassed bool
	Pause    Pause
}

// AllowNew and AllowReparse say what may start under the pause.
func (s State) AllowNew() bool     { return s.Pause == PauseNone || s.Pause == PauseReparses }
func (s State) AllowReparse() bool { return s.Pause == PauseNone }

// Monitor follows CS: it polls for the process and reads the GSI receiver's state, and calls
// onChange when the resulting state changes.
type Monitor struct {
	gsi      *Receiver
	running  func() bool
	interval time.Duration
	onChange func(State)

	mu         sync.Mutex
	csOn       bool
	bypass     bool // [Parse now]: until CS closes
	neverPause bool // the setting
	last       State
}

// NewMonitor checks for CS every 5 s: a directory listing of running processes, cheap enough for
// the idle daemon.
func NewMonitor(gsi *Receiver, onChange func(State)) *Monitor {
	return &Monitor{gsi: gsi, running: csRunning, interval: 5 * time.Second, onChange: onChange}
}

// SetProcessCheck replaces the process check, for tests.
func (m *Monitor) SetProcessCheck(running func() bool) {
	m.mu.Lock()
	m.running = running
	m.mu.Unlock()
}

// Run polls until ctx ends.
func (m *Monitor) Run(ctx context.Context) {
	t := time.NewTicker(m.interval)
	defer t.Stop()
	m.Check()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.Check()
		}
	}
}

// Check re-evaluates the state now, e.g. after a GSI event, and reports a change.
func (m *Monitor) Check() {
	m.mu.Lock()
	running := m.running
	m.mu.Unlock()
	on := running()
	m.mu.Lock()
	m.csOn = on
	if !on {
		m.bypass = false // one game session only
	}
	st := m.stateLocked(time.Now())
	changed := st != m.last
	m.last = st
	m.mu.Unlock()
	if changed && m.onChange != nil {
		m.onChange(st)
	}
}

// Bypass lifts the pause until CS closes ([Parse now]).
func (m *Monitor) Bypass() {
	m.mu.Lock()
	m.bypass = m.csOn
	m.mu.Unlock()
	m.Check()
}

// SetNeverPause applies the setting "Pause parsing while CS is running" (off: never pause).
func (m *Monitor) SetNeverPause(never bool) {
	m.mu.Lock()
	m.neverPause = never
	m.mu.Unlock()
	m.Check()
}

func (m *Monitor) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.stateLocked(time.Now())
}

func (m *Monitor) stateLocked(now time.Time) State {
	fresh, inMatch := m.gsi.State(now)
	st := State{Running: m.csOn, GSIFresh: fresh, InMatch: inMatch, Bypassed: m.bypass || m.neverPause}
	switch {
	case st.Bypassed:
	case inMatch:
		st.Pause = PauseLiveMatch
	case m.csOn && !fresh:
		st.Pause = PauseNoGSI
	case m.csOn:
		st.Pause = PauseReparses
	}
	return st
}
