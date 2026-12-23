package game

import (
	"testing"
	"time"
)

func TestMonitor(t *testing.T) {
	g := NewReceiver(func() string { return "t" }, nil, nil)
	running := false
	var changes []State
	m := &Monitor{gsi: g, running: func() bool { return running }, onChange: func(s State) { changes = append(changes, s) }}
	event := func(phase string) {
		ev := gsiEvent{}
		if phase != "" {
			ev.Map = &struct {
				Phase string `json:"phase"`
				Name  string `json:"name"`
			}{Phase: phase}
		}
		g.update(ev, time.Now())
		m.Check()
	}

	m.Check()
	if s := m.State(); s.Pause != PauseNone || !s.AllowReparse() {
		t.Errorf("CS closed: %+v", s)
	}
	running = true
	m.Check()
	if s := m.State(); s.Pause != PauseNoGSI || s.AllowNew() {
		t.Errorf("CS running without GSI: %+v", s)
	}
	event("") // the menu
	if s := m.State(); s.Pause != PauseReparses || !s.AllowNew() || s.AllowReparse() {
		t.Errorf("menu: %+v", s)
	}
	event("live")
	if s := m.State(); s.Pause != PauseLiveMatch || s.AllowNew() {
		t.Errorf("live match: %+v", s)
	}

	// [Parse now]: until CS closes.
	m.Bypass()
	if s := m.State(); s.Pause != PauseNone || !s.Bypassed {
		t.Errorf("bypassed: %+v", s)
	}
	running = false
	m.Check()
	running = true
	m.Check()
	if s := m.State(); s.Pause != PauseLiveMatch || s.Bypassed {
		t.Errorf("next game session: %+v", s)
	}
	// Bypassing while CS is closed does nothing.
	running = false
	m.Bypass()
	running = true
	m.Check()
	if s := m.State(); s.Bypassed {
		t.Errorf("bypass while closed carried over: %+v", s)
	}

	// The setting turns pausing off for good.
	m.SetNeverPause(true)
	if s := m.State(); s.Pause != PauseNone {
		t.Errorf("never pause: %+v", s)
	}
	if len(changes) < 6 {
		t.Errorf("only %d changes reported", len(changes))
	}
}
