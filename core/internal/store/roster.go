package store

import (
	"context"
	"time"
)

// RosterPlayer is one player the quick scan found in a demo.
type RosterPlayer struct {
	SteamID int64
	Name    string
}

// RosterQueue lists the demos the quick scan hasn't read and full parsing hasn't reached, with
// their newest present file, newest first ('s order).
func (s *Store) RosterQueue(ctx context.Context) ([]QueueItem, error) {
	rows, err := s.read.QueryContext(ctx, `
		SELECT d.id, f.path, MAX(f.modified_at)
		FROM demos d JOIN files f ON f.demo_id = d.id AND f.present = 1
		WHERE d.status = ? AND d.roster_scanned = 0
		GROUP BY d.id
		ORDER BY 3 DESC, d.id DESC`, DemoPending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QueueItem
	for rows.Next() {
		var it QueueItem
		var mod int64
		if err := rows.Scan(&it.DemoID, &it.Path, &mod); err != nil {
			return nil, err
		}
		it.ModifiedAt = time.UnixMilli(mod)
		out = append(out, it)
	}
	return out, rows.Err()
}

// SaveRoster stores a demo's players from the quick scan and marks it read, also when it found
// none, so it isn't read again. Names follow the same rule as parses: the most recent demo wins.
func (s *Store) SaveRoster(ctx context.Context, demoID int64, players []RosterPlayer) error {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var playedAt *int64
	if err := tx.QueryRowContext(ctx, `SELECT played_at FROM demos WHERE id = ?`, demoID).Scan(&playedAt); err != nil {
		return err
	}
	for _, p := range players {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO players (steam_id, name, last_seen_at) VALUES (?, ?, ?)
			ON CONFLICT (steam_id) DO UPDATE SET name = excluded.name, last_seen_at = excluded.last_seen_at
			WHERE excluded.last_seen_at >= COALESCE(players.last_seen_at, 0)`,
			p.SteamID, p.Name, playedAt); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO demo_roster VALUES (?, ?, ?)`,
			demoID, p.SteamID, p.Name); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE demos SET roster_scanned = 1 WHERE id = ?`, demoID); err != nil {
		return err
	}
	return tx.Commit()
}
