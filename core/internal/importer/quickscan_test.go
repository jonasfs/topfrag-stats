package importer

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"topfrag.org/tfparser/core/internal/worker"
)

// TestQuickScan reads the players of three real demos and a broken file with the real worker,
// before any full parse.
func TestQuickScan(t *testing.T) {
	workerPath, demos := os.Getenv("TFPARSER_WORKER"), os.Getenv("TFPARSER_TEST_DEMOS")
	paths, _ := filepath.Glob(filepath.Join(demos, "*.dem"))
	if workerPath == "" || len(paths) < 3 {
		t.Skip("TFPARSER_WORKER or TFPARSER_TEST_DEMOS not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	st := openStore(t)
	dir := t.TempDir()
	for _, p := range paths[:3] {
		if err := os.Symlink(p, filepath.Join(dir, filepath.Base(p))); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(dir, "broken.dem"), "not really a demo", time.Hour)
	if _, err := Scan(ctx, st, dir); err != nil {
		t.Fatal(err)
	}

	im := New(st, worker.NewSupervisor(worker.Options{Worker: workerPath}), nil)
	start := time.Now()
	im.quickScan(ctx)
	t.Logf("quick scan of 4 files: %v", time.Since(start))
	if q, err := st.RosterQueue(ctx); err != nil || len(q) != 0 {
		t.Errorf("left to scan: %+v, %v", q, err)
	}
	hits, _, err := st.SearchPlayers(ctx, "", 0, true, 0, 100)
	if err != nil || len(hits) < 20 {
		t.Fatalf("players: %d, %v", len(hits), err)
	}
	total := 0
	for _, h := range hits {
		total += h.Matches
	}
	if total < 27 { // about ten per demo
		t.Errorf("player-matches: %d", total)
	}
}
