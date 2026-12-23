package store

import (
	"context"
	"time"
)

// ActivityMatch is a match for the activity tracker: when, and the player's result (1 win,
// -1 loss, 0 tie).
type ActivityMatch struct {
	PlayedAt time.Time
	Outcome  int
	Game     int32 // tfparser.v1.Game
}

// PlayerActivity lists every dated match of f.Perspective that f selects, with or without its demo,
// oldest first. The UI groups them into local days.
func (s *Store) PlayerActivity(ctx context.Context, f MatchFilter) ([]ActivityMatch, error) {
	from, where, args := f.query()
	q := `SELECT m.played_at, ` + outcome + `, d.game FROM ` + from + ` WHERE ` + where + ` AND m.played_at > 0`
	if mfrom, mwhere, margs, ok := f.missed(); ok {
		q += ` UNION ALL SELECT x.played_at, ` + missedOutcome + `, x.game FROM ` + mfrom + ` WHERE ` + mwhere + ` AND x.played_at > 0`
		args = append(args, margs...)
	}
	rows, err := s.read.QueryContext(ctx, `SELECT * FROM (`+q+`) ORDER BY 1`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ActivityMatch
	for rows.Next() {
		var at int64
		var o int
		var g int32
		if err := rows.Scan(&at, &o, &g); err != nil {
			return nil, err
		}
		out = append(out, ActivityMatch{PlayedAt: time.UnixMilli(at), Outcome: o, Game: g})
	}
	return out, rows.Err()
}
