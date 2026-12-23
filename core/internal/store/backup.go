package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
)

// ErrNotABackup means a file isn't a TopFrag Stats database.
var ErrNotABackup = errors.New("not a TopFrag Stats backup")

// BackupTo writes a consistent copy of the database to path while the app keeps running.
// path must not exist yet.
func (s *Store) BackupTo(ctx context.Context, path string) error {
	_, err := s.write.ExecContext(ctx, `VACUUM INTO ?`, path)
	return err
}

// LatestSchema is the highest migration this build knows.
func LatestSchema() (int, error) {
	ms, err := loadMigrations()
	if err != nil {
		return 0, err
	}
	return ms[len(ms)-1].version, nil
}

// CheckBackup reads a backup's schema version without changing the file, and refuses one from a
// newer version of the app. An older one is upgraded by the migrations once restored.
func CheckBackup(ctx context.Context, path string) (int, error) {
	if _, err := os.Stat(path); err != nil {
		return 0, err
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&_pragma=query_only(1)")
	if err != nil {
		return 0, err
	}
	defer db.Close()
	var v int
	if err := db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM schema_migrations`).Scan(&v); err != nil {
		return 0, fmt.Errorf("%w: %v", ErrNotABackup, err)
	}
	latest, err := LatestSchema()
	if err != nil {
		return 0, err
	}
	if v > latest {
		return v, fmt.Errorf("%w (schema %d, this build knows up to %d)", ErrSchemaTooNew, v, latest)
	}
	return v, nil
}
