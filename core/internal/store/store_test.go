package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestOpenAppliesMigrationsOnce(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")

	for i := 0; i < 2; i++ { // reopening must not re-run migrations
		st, err := Open(ctx, path)
		if err != nil {
			t.Fatalf("open #%d: %v", i+1, err)
		}
		v, err := st.SchemaVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if v != 28 {
			t.Errorf("open #%d: schema version = %d, want 28", i+1, v)
		}
		st.Close()
	}
}

func TestOpenRefusesNewerSchema(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "test.db")

	st, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.write.ExecContext(ctx, `INSERT INTO schema_migrations (version, applied_at) VALUES (999, 'later')`); err != nil {
		t.Fatal(err)
	}
	st.Close()

	if _, err := Open(ctx, path); !errors.Is(err, ErrSchemaTooNew) {
		t.Fatalf("open newer database: err = %v, want ErrSchemaTooNew", err)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if got, err := st.LoadSettings(ctx); err != nil || got != "" {
		t.Fatalf("empty database: got %q, %v", got, err)
	}
	for _, want := range []string{`{"port":1}`, `{"port":2}`} {
		if err := st.SaveSettings(ctx, want); err != nil {
			t.Fatal(err)
		}
		if got, err := st.LoadSettings(ctx); err != nil || got != want {
			t.Fatalf("got %q, %v; want %q", got, err, want)
		}
	}
}
