package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"time"
)

// MatchFile is one file of a match's demos.
type MatchFile struct {
	ID      int64 // the file's row ID: an opaque ID in the API
	Path    string
	Present bool
	Size    int64
	Hash    string // BLAKE3, hex
	Source  int32  // tfparser.parse.v1.Source: 1 server, 2 POV
	Primary bool
	Partial bool
	FoundAt time.Time
}

// MatchFiles lists the files of a match's demos, the primary demo's first, present ones before
// missing ones.
func (s *Store) MatchFiles(ctx context.Context, matchID int64) ([]MatchFile, error) {
	rows, err := s.read.QueryContext(ctx, `
		SELECT f.rowid, f.path, f.present, f.size, d.hash, d.source, d.id = m.primary_demo, COALESCE(d.partial, 0), f.seen_at
		FROM matches m JOIN demos d ON d.match_id = m.id JOIN files f ON f.demo_id = d.id
		WHERE m.id = ?
		ORDER BY d.id = m.primary_demo DESC, f.present DESC, f.modified_at DESC`, matchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MatchFile
	for rows.Next() {
		var f MatchFile
		var hash []byte
		var source sql.NullInt32
		var seen int64
		if err := rows.Scan(&f.ID, &f.Path, &f.Present, &f.Size, &hash, &source, &f.Primary, &f.Partial, &seen); err != nil {
			return nil, err
		}
		f.Hash, f.Source, f.FoundAt = hex.EncodeToString(hash), source.Int32, time.UnixMilli(seen)
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		var n int
		if err := s.read.QueryRowContext(ctx, `SELECT COUNT(*) FROM matches WHERE id = ?`, matchID).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, ErrNoMatch
		}
	}
	return out, nil
}

// Reparse queues the demos of these matches for parsing again: parsed ones keep their data
// until the new parse replaces it, failed ones are tried again. Demos without a present file can't
// be read and are left alone. It returns how many demos were queued.
func (s *Store) Reparse(ctx context.Context, matchIDs []int64) (int, error) {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	total := 0
	for _, id := range matchIDs {
		res, err := tx.ExecContext(ctx, `
			UPDATE demos SET parser_version = 0, status = CASE status WHEN ? THEN ? ELSE status END
			WHERE match_id = ? AND status != ?
				AND EXISTS (SELECT 1 FROM files f WHERE f.demo_id = demos.id AND f.present = 1)`,
			DemoFailed, DemoPending, id, DemoPending)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		total += int(n)
	}
	return total, tx.Commit()
}
