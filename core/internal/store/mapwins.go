package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// gamePremier is tfparser.v1.GameMode's Premier in demos.mode.
const gamePremier = 1

// PremierMapPool is Premier's map pool as the library knows it, for the profile's map chart: the
// maps of the library's Premier matches played since `since`, most played first, then the maps
// played before it, most recent first, until there are n; sorted by name. Valve changes the pool
// between seasons, so it follows what's being played rather than a list in the app.
func (s *Store) PremierMapPool(ctx context.Context, since time.Time, n int) ([]string, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT d.map FROM matches m JOIN demos d ON d.id = m.primary_demo
		WHERE d.status != 0 AND d.mode = ? AND d.map IS NOT NULL AND d.map != ''
		GROUP BY d.map ORDER BY SUM(m.played_at >= ?) DESC, MAX(m.played_at) DESC, d.map LIMIT ?`,
		gamePremier, since.UnixMilli(), n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	slices.Sort(out)
	return out, rows.Err()
}

// RecentWinMaps is the map of each of the n most recent wins among the matches f selects (it needs
// a perspective), newest first. Only matches with their demo: the others have no map.
func (s *Store) RecentWinMaps(ctx context.Context, f MatchFilter, n int) ([]string, error) {
	if f.Perspective == 0 {
		return nil, errors.New("RecentWinMaps needs a perspective")
	}
	from, where, args := f.query()
	rows, err := s.read.QueryContext(ctx, `SELECT d.map FROM `+from+` WHERE `+where+` AND `+outcome+` = 1
		AND d.map IS NOT NULL AND d.map != '' ORDER BY m.played_at DESC, m.id DESC LIMIT ?`, append(args, n)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// HasPremierRating is true when the perspective player has a Premier rating in one of the matches
// f selects.
func (s *Store) HasPremierRating(ctx context.Context, f MatchFilter) (bool, error) {
	from, where, args := f.query()
	var one int
	err := s.read.QueryRowContext(ctx, `SELECT 1 FROM `+from+` WHERE `+where+` AND p.rank_type = ? AND p.rank > 0 LIMIT 1`,
		append(args, rankPremier)...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
