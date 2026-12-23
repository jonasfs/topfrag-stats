package store

import (
	"context"
	"database/sql"
)

// Reader is the read-only pool, for packages that read the library in bulk (round swing).
func (s *Store) Reader() *sql.DB { return s.read }

// SwingDemo is a parsed demo whose rounds' swing is out of date.
type SwingDemo struct {
	ID int64
	// ParsedAt tells whether the demo was parsed again since its rounds were read.
	ParsedAt int64
}

// SwingPending lists the parsed demos with rounds not computed with model generation.
func (s *Store) SwingPending(ctx context.Context, generation int) ([]SwingDemo, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT d.id, d.parsed_at FROM demos d
		WHERE d.parsed_at IS NOT NULL AND EXISTS (SELECT 1 FROM rounds r WHERE r.demo_id = d.id AND r.swing_generation IS NOT ?)
		ORDER BY d.id`, generation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SwingDemo
	for rows.Next() {
		var d SwingDemo
		if err := rows.Scan(&d.ID, &d.ParsedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// SwingRounds counts the rounds the swing model can learn from: decided, fully recorded, not
// restored, with freeze time known. It decides when to refit.
func (s *Store) SwingRounds(ctx context.Context) (int, error) {
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT COUNT(*) FROM rounds
		WHERE winner_side IN (1, 2) AND restored = 0 AND recording = 1 AND freeze_ms IS NOT NULL`).Scan(&n)
	return n, err
}

// RoundSwing is one round's computed swing: each player's, and each kill's for the killer's side by
// kills.n.
type RoundSwing struct {
	Seq     int
	Players map[int64]float64
	Kills   map[int]float64
}

// SaveSwing stores a demo's swing under model generation, unless it was parsed again meanwhile. Its
// rounds missing from rounds get none (NULL) and are marked done too.
func (s *Store) SaveSwing(ctx context.Context, generation int, demo SwingDemo, rounds []RoundSwing) error {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var parsedAt sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT parsed_at FROM demos WHERE id = ?`, demo.ID).Scan(&parsedAt); err == sql.ErrNoRows {
		return nil
	} else if err != nil {
		return err
	}
	if !parsedAt.Valid || parsedAt.Int64 != demo.ParsedAt {
		return nil // parsed again: the next pass computes it
	}
	for _, q := range []string{`UPDATE round_players SET swing = NULL WHERE demo_id = ?`, `UPDATE kills SET swing = NULL WHERE demo_id = ?`} {
		if _, err := tx.ExecContext(ctx, q, demo.ID); err != nil {
			return err
		}
	}
	player, err := tx.PrepareContext(ctx, `UPDATE round_players SET swing = ? WHERE demo_id = ? AND seq = ? AND steam_id = ?`)
	if err != nil {
		return err
	}
	defer player.Close()
	kill, err := tx.PrepareContext(ctx, `UPDATE kills SET swing = ? WHERE demo_id = ? AND n = ?`)
	if err != nil {
		return err
	}
	defer kill.Close()
	for _, r := range rounds {
		for id, v := range r.Players {
			if _, err := player.ExecContext(ctx, v, demo.ID, r.Seq, id); err != nil {
				return err
			}
		}
		for n, v := range r.Kills {
			if _, err := kill.ExecContext(ctx, v, demo.ID, n); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE rounds SET swing_generation = ? WHERE demo_id = ?`, generation, demo.ID); err != nil {
		return err
	}
	if err := totalGuns(ctx, tx, demo.ID); err != nil { // the Weapons tab sums swing too
		return err
	}
	return tx.Commit()
}
