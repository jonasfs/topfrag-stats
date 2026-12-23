package server

import (
	"context"
	"path/filepath"
	"testing"

	"topfrag.org/tfparser/core/internal/store"
	"topfrag.org/tfparser/core/internal/swing"
)

func TestSwingJobStartsFromStarter(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	j := &swingJob{st: st, importing: func() bool { return true }}
	for range 2 {
		if err := j.update(ctx); err != nil {
			t.Fatal(err)
		}
	}
	m, err := j.model(ctx)
	if err != nil || m == nil {
		t.Fatalf("model = %v, %v", m, err)
	}
	// An empty library keeps the starter model, and doesn't refit it on every pass.
	if m.Generation != 1 || m.Rounds != 0 || m.Version != swing.ModelVersion || m.Weights[1] != swing.Starter.Weights[1] {
		t.Errorf("model = generation %d, %d rounds, version %d; want the starter, generation 1", m.Generation, m.Rounds, m.Version)
	}
}
