package weaponstats

import (
	"context"
	"path/filepath"
	"testing"

	"topfrag.org/tfparser/core/internal/store"
)

// TestLibraryCache: the first read returns the baseline; later reads return it at once.
func TestLibraryCache(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	l := NewLibrary(st)
	for i := 0; i < 3; i++ {
		b, err := l.Buckets(ctx)
		if err != nil || b == nil {
			t.Fatalf("read %d: %v, %v", i, b, err)
		}
	}
	l.mu.Lock()
	l.state = "changed" // as if the library changed: served stale, read again behind
	l.mu.Unlock()
	if b, err := l.Buckets(ctx); err != nil || b == nil {
		t.Fatal(b, err)
	}
	l.read.Lock() // the background read is done once it releases the lock
	l.read.Unlock()
	if guns, err := l.Player(ctx, store.MatchFilter{Perspective: 1}); err != nil || len(guns) != 0 {
		t.Errorf("player = %v, %v", guns, err)
	}
}
