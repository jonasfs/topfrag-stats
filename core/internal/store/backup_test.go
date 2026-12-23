package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBackup(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	if err := st.SaveSettings(ctx, `{"port":1234}`); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "backup.db")
	if err := st.BackupTo(ctx, path); err != nil {
		t.Fatal(err)
	}
	latest, _ := LatestSchema()
	if v, err := CheckBackup(ctx, path); err != nil || v != latest {
		t.Errorf("check: %d, %v", v, err)
	}
	restored, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if s, err := restored.LoadSettings(ctx); err != nil || s != `{"port":1234}` {
		t.Errorf("settings in the backup: %q, %v", s, err)
	}

	junk := filepath.Join(t.TempDir(), "junk.db")
	os.WriteFile(junk, []byte("hello"), 0o644)
	if _, err := CheckBackup(ctx, junk); !errors.Is(err, ErrNotABackup) {
		t.Errorf("junk: %v", err)
	}
	if _, err := restored.write.Exec(`INSERT INTO schema_migrations VALUES (?, 'later')`, latest+1); err != nil {
		t.Fatal(err)
	}
	if _, err := CheckBackup(ctx, path); !errors.Is(err, ErrSchemaTooNew) {
		t.Errorf("newer schema: %v", err)
	}
}
