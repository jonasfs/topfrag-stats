package weaponstats

import (
	"context"
	"sync"
	"time"

	"topfrag.org/tfparser/core/internal/debuglog"
	"topfrag.org/tfparser/core/internal/store"
)

// maxAge bounds how long the baseline is kept when the library looks unchanged: round swing is
// filled in after a parse, without changing the library's state.
const maxAge = 10 * time.Minute

// Library caches the library's baseline (store.GunStats over every player and match): it reads
// every gun round in the library (about 7 ms a demo, measured on 40 CS2 demos), too slow to repeat
// for each profile view. A stale baseline is served while a fresh one is read in the background:
// during a reparse the library changes every few seconds.
type Library struct {
	st *store.Store

	read    sync.Mutex // one read of the baseline at a time
	mu      sync.Mutex // guards the fields below
	state   string
	at      time.Time
	buckets []store.GunBucket
	reading bool
}

func NewLibrary(st *store.Store) *Library { return &Library{st: st} }

// Buckets returns the baseline. The first call reads it; later ones get the last one read, and
// start a read in the background when the library changed or it's old.
func (l *Library) Buckets(ctx context.Context) ([]store.GunBucket, error) {
	state, err := l.st.LibraryState(ctx)
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	b, fresh := l.buckets, state == l.state && time.Since(l.at) < maxAge
	if b != nil && !fresh && !l.reading {
		l.reading = true
		go func() {
			if _, err := l.refresh(context.Background(), state); err != nil {
				debuglog.Info.Printf("weapon stats: library baseline: %v", err)
			}
		}()
	}
	l.mu.Unlock()
	if b != nil {
		return b, nil
	}
	return l.refresh(ctx, state)
}

// refresh reads the baseline, unless a read that started meanwhile already got state.
func (l *Library) refresh(ctx context.Context, state string) ([]store.GunBucket, error) {
	l.read.Lock()
	defer l.read.Unlock()
	defer func() {
		l.mu.Lock()
		l.reading = false
		l.mu.Unlock()
	}()
	l.mu.Lock()
	if l.buckets != nil && l.state == state && time.Since(l.at) < maxAge {
		b := l.buckets
		l.mu.Unlock()
		return b, nil
	}
	l.mu.Unlock()
	b, err := l.st.GunStats(ctx, store.MatchFilter{})
	if err != nil {
		return nil, err
	}
	if b == nil {
		b = []store.GunBucket{}
	}
	l.mu.Lock()
	l.state, l.at, l.buckets = state, time.Now(), b
	l.mu.Unlock()
	return b, nil
}

// Player computes a player's gun stats over the matches f selects (f.Perspective is the player).
func (l *Library) Player(ctx context.Context, f store.MatchFilter) ([]Gun, error) {
	lib, err := l.Buckets(ctx)
	if err != nil {
		return nil, err
	}
	mine, err := l.st.GunStats(ctx, f)
	if err != nil {
		return nil, err
	}
	return Compute(mine, lib), nil
}
