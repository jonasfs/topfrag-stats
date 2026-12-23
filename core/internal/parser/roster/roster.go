// Package roster reads just enough of a demo to find who played in it, for the setup wizard's
// quick scan: it stops at the first live round's end of freeze time instead of reading the
// whole match.
package roster

import (
	"errors"
	"io"

	dem1 "github.com/markus-wa/demoinfocs-golang/v3/pkg/demoinfocs"
	ev1 "github.com/markus-wa/demoinfocs-golang/v3/pkg/demoinfocs/events"
	dem2 "github.com/markus-wa/demoinfocs-golang/v5/pkg/demoinfocs"
	ev2 "github.com/markus-wa/demoinfocs-golang/v5/pkg/demoinfocs/events"
)

// Player is one human player found in a demo.
type Player struct {
	SteamID uint64
	Name    string
}

var errDone = errors.New("roster complete")

// CS2 reads a CS2 demo's players.
func CS2(r io.Reader) ([]Player, error) {
	p := dem2.NewParser(r)
	defer p.Close()
	seen := map[uint64]Player{}
	collect := func() {
		for _, pl := range p.GameState().Participants().Playing() {
			if !pl.IsBot && pl.SteamID64 != 0 {
				seen[pl.SteamID64] = Player{pl.SteamID64, pl.Name}
			}
		}
	}
	p.RegisterEventHandler(func(ev2.RoundFreezetimeEnd) {
		collect()
		if !p.GameState().IsWarmupPeriod() && len(seen) > 0 {
			p.Cancel()
		}
	})
	err := p.ParseToEnd()
	if errors.Is(err, dem2.ErrCancelled) {
		err = nil
	} else {
		collect()
	}
	return list(seen), err
}

// CSGO reads a CSGO demo's players.
func CSGO(r io.Reader) ([]Player, error) {
	p := dem1.NewParser(r)
	defer p.Close()
	seen := map[uint64]Player{}
	collect := func() {
		for _, pl := range p.GameState().Participants().Playing() {
			if !pl.IsBot && pl.SteamID64 != 0 {
				seen[pl.SteamID64] = Player{pl.SteamID64, pl.Name}
			}
		}
	}
	p.RegisterEventHandler(func(ev1.RoundFreezetimeEnd) {
		collect()
		if !p.GameState().IsWarmupPeriod() && len(seen) > 0 {
			p.Cancel()
		}
	})
	err := p.ParseToEnd()
	if errors.Is(err, dem1.ErrCancelled) {
		err = nil
	} else {
		collect()
	}
	return list(seen), err
}

func list(m map[uint64]Player) []Player {
	out := make([]Player, 0, len(m))
	for _, p := range m {
		out = append(out, p)
	}
	return out
}
