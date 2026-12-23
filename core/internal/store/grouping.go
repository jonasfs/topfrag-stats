package store

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"time"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// maxDateGap is how far apart two reliable dates (.info or file name) may be for the same match:
// a long match plus the uncertain time zone of GamersClub names. Modification times
// aren't compared: copies and downloads move them by days.
const maxDateGap = 12 * time.Hour

// minSharedRounds is how many identical fully recorded rounds two files must share, unless one
// has fewer.
const minSharedRounds = 3

// groupInfo is what grouping compares about a demo.
type groupInfo struct {
	id         int64
	mapName    string
	source     int
	first      int
	match      sql.NullInt64
	playedAt   sql.NullInt64
	dateSource sql.NullInt64
	rounds     map[int32]int64 // round number → signature, fully recorded counted rounds
	players    map[int64]bool
}

func (g *groupInfo) reliableDate() bool {
	return g.dateSource.Valid && g.dateSource.Int64 <= DateFromFileName && g.playedAt.Valid
}

// sameMatch reports whether two files recorded the same match: same map, the same
// signature in every round both recorded fully (a signature covers the round's number, scores and
// every kill in order), enough of them, mostly the same players, and close dates when both are
// reliable.
func sameMatch(a, b *groupInfo) bool {
	if conflicts(a, b) {
		return false
	}
	shared := 0
	for n := range a.rounds {
		if _, ok := b.rounds[n]; ok {
			shared++
		}
	}
	if need := min(minSharedRounds, len(a.rounds), len(b.rounds)); need == 0 || shared < need {
		return false
	}
	common := 0
	for p := range a.players {
		if b.players[p] {
			common++
		}
	}
	return 2*common >= min(len(a.players), len(b.players))
}

// betterPrimary reports whether a is a better primary file than b: the server's recording
// over a player's, then the more complete one (more rounds, recorded from the start), then the
// one found first.
func betterPrimary(a, b *groupInfo) bool {
	as, bs := a.source == int(parsev1.Source_SOURCE_SERVER), b.source == int(parsev1.Source_SOURCE_SERVER)
	if as != bs {
		return as
	}
	if len(a.rounds) != len(b.rounds) {
		return len(a.rounds) > len(b.rounds)
	}
	if (a.first == 1) != (b.first == 1) {
		return a.first == 1
	}
	return a.id < b.id
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func loadGroupInfo(ctx context.Context, q querier, id int64) (*groupInfo, error) {
	g := &groupInfo{id: id, rounds: map[int32]int64{}, players: map[int64]bool{}}
	var status int
	var mapName sql.NullString
	var source, first sql.NullInt64
	if err := q.QueryRowContext(ctx, `
		SELECT status, map, source, first_recorded_round, match_id, played_at, date_source FROM demos WHERE id = ?`, id,
	).Scan(&status, &mapName, &source, &first, &g.match, &g.playedAt, &g.dateSource); err != nil {
		return nil, err
	}
	if status != DemoParsed {
		return nil, nil
	}
	g.mapName, g.source, g.first = mapName.String, int(source.Int64), int(first.Int64)

	rows, err := q.QueryContext(ctx, `
		SELECT number, signature FROM rounds WHERE demo_id = ? AND restored = 0 AND signature != 0`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n int32
		var sig int64
		if err := rows.Scan(&n, &sig); err != nil {
			rows.Close()
			return nil, err
		}
		g.rounds[n] = sig
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = q.QueryContext(ctx, `SELECT steam_id FROM demo_players WHERE demo_id = ?`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p int64
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		g.players[p] = true
	}
	return g, rows.Err()
}

// Group puts a parsed demo into its match: with the files of the same match, merging matches
// it connects, or alone. Run after each parse; a reparsed demo that no longer matches its match's
// other files gets a match of its own. Pairs the user split (never_merge) are never joined, and a
// primary the user picked is kept. Returns the demo's match, 0 if it isn't parsed.
func (s *Store) Group(ctx context.Context, demoID int64) (int64, error) {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	me, err := loadGroupInfo(ctx, tx, demoID)
	if err != nil || me == nil {
		return 0, err
	}

	// Candidates share at least one round signature (indexed).
	rows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT o.demo_id FROM rounds r
		JOIN rounds o ON o.signature = r.signature AND o.demo_id != r.demo_id
		WHERE r.demo_id = ? AND r.signature != 0`, demoID)
	if err != nil {
		return 0, err
	}
	var candidates []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		candidates = append(candidates, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	var matched []*groupInfo
	for _, id := range candidates {
		if split, err := neverMerge(ctx, tx, demoID, id); err != nil {
			return 0, err
		} else if split {
			continue
		}
		other, err := loadGroupInfo(ctx, tx, id)
		if err != nil {
			return 0, err
		}
		if other != nil && sameMatch(me, other) {
			matched = append(matched, other)
		}
	}

	// Stay in the current match if it still fits: alone, or matching one of its files.
	var target int64
	var ours []*groupInfo // the files in target
	var touched []int64
	if me.match.Valid {
		members, err := loadMatch(ctx, tx, me.match.Int64)
		if err != nil {
			return 0, err
		}
		stays := len(members) == 1
		for _, m := range matched {
			if m.match.Valid && m.match.Int64 == me.match.Int64 {
				stays = true
			}
		}
		if stays {
			target, ours = me.match.Int64, members
		} else {
			touched = append(touched, me.match.Int64) // left behind, keeps the others
		}
	}
	if target == 0 {
		ours = []*groupInfo{me}
	}

	// Join the matched files' matches, oldest first so match IDs the UI holds stay valid. A group
	// joins only if none of its files conflicts with ours: a check against one file isn't enough,
	// since another file of the match may have a reliable date far away or have been split from it
	// by the user.
	sort.Slice(matched, func(i, j int) bool { return groupKey(matched[i]) < groupKey(matched[j]) })
	for _, m := range matched {
		if m.match.Valid && m.match.Int64 == target {
			continue
		}
		others := []*groupInfo{m} // parsed but not grouped yet
		if m.match.Valid {
			if others, err = loadMatch(ctx, tx, m.match.Int64); err != nil {
				return 0, err
			}
		}
		if ok, err := compatible(ctx, tx, ours, others); err != nil {
			return 0, err
		} else if !ok {
			continue
		}
		if target == 0 && m.match.Valid {
			target = m.match.Int64 // join it: the files moving are ours
			for _, g := range ours {
				if err := setMatch(ctx, tx, g.id, target); err != nil {
					return 0, err
				}
			}
		} else {
			if target == 0 {
				if target, err = newMatch(ctx, tx, ours); err != nil {
					return 0, err
				}
			}
			for _, g := range others {
				if err := setMatch(ctx, tx, g.id, target); err != nil {
					return 0, err
				}
			}
			if m.match.Valid {
				touched = append(touched, m.match.Int64)
			}
		}
		ours = append(ours, others...)
	}
	if target == 0 { // matches nothing: a match of its own
		if target, err = newMatch(ctx, tx, ours); err != nil {
			return 0, err
		}
	}

	for _, id := range append(touched, target) {
		if err := refreshMatch(ctx, tx, id); err != nil {
			return 0, err
		}
	}
	// It may be the demo of a match known without one.
	if err := linkDemo(ctx, tx, demoID); err != nil {
		return 0, err
	}
	return target, tx.Commit()
}

// groupKey orders matched files by their match, oldest first; ungrouped files last.
func groupKey(g *groupInfo) int64 {
	if g.match.Valid {
		return g.match.Int64
	}
	return 1<<62 + g.id
}

// conflicts reports whether two files can't be the same match: another map, a round both recorded
// that went differently, or reliable dates too far apart. Unlike sameMatch, sharing no round is
// fine: two halves of a match recorded separately.
func conflicts(a, b *groupInfo) bool {
	if a.mapName != b.mapName {
		return true
	}
	for n, sig := range a.rounds {
		if other, ok := b.rounds[n]; ok && other != sig {
			return true
		}
	}
	if a.reliableDate() && b.reliableDate() {
		gap := time.Duration(a.playedAt.Int64-b.playedAt.Int64) * time.Millisecond
		return max(gap, -gap) > maxDateGap
	}
	return false
}

func compatible(ctx context.Context, q querier, as, bs []*groupInfo) (bool, error) {
	for _, a := range as {
		for _, b := range bs {
			if conflicts(a, b) {
				return false, nil
			}
			if split, err := neverMerge(ctx, q, a.id, b.id); err != nil || split {
				return false, err
			}
		}
	}
	return true, nil
}

func loadMatch(ctx context.Context, q querier, matchID int64) ([]*groupInfo, error) {
	ids, err := matchDemos(ctx, q, matchID)
	if err != nil {
		return nil, err
	}
	var out []*groupInfo
	for _, id := range ids {
		g, err := loadGroupInfo(ctx, q, id)
		if err != nil {
			return nil, err
		}
		if g != nil {
			out = append(out, g)
		}
	}
	return out, nil
}

func newMatch(ctx context.Context, q querier, members []*groupInfo) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO matches DEFAULT VALUES`)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, g := range members {
		if err := setMatch(ctx, q, g.id, id); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func setMatch(ctx context.Context, q querier, demoID, matchID int64) error {
	_, err := q.ExecContext(ctx, `UPDATE demos SET match_id = ? WHERE id = ?`, matchID, demoID)
	return err
}

func matchDemos(ctx context.Context, q querier, matchID int64) ([]int64, error) {
	rows, err := q.QueryContext(ctx, `SELECT id FROM demos WHERE match_id = ? ORDER BY id`, matchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func neverMerge(ctx context.Context, q querier, a, b int64) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM never_merge WHERE demo_a = ? AND demo_b = ?`, min(a, b), max(a, b)).Scan(&n)
	return n > 0, err
}

// refreshMatch picks a match's primary file and date after its files changed, and deletes it if
// none are left. A primary the user picked stays while it's still one of the match's files.
func refreshMatch(ctx context.Context, q querier, matchID int64) error {
	members, err := matchDemos(ctx, q, matchID)
	if err != nil {
		return err
	}
	if len(members) == 0 {
		_, err := q.ExecContext(ctx, `DELETE FROM matches WHERE id = ?`, matchID)
		return err
	}
	var primary sql.NullInt64
	var manual bool
	if err := q.QueryRowContext(ctx, `SELECT primary_demo, primary_manual FROM matches WHERE id = ?`, matchID).Scan(&primary, &manual); err != nil {
		return err
	}
	var best, bestDate *groupInfo
	keep := false
	for _, id := range members {
		g, err := loadGroupInfo(ctx, q, id)
		if err != nil {
			return err
		}
		if g == nil {
			continue
		}
		if manual && primary.Valid && primary.Int64 == id {
			keep = true
		}
		if best == nil || betterPrimary(g, best) {
			best = g
		}
		if g.dateSource.Valid && (bestDate == nil || g.dateSource.Int64 < bestDate.dateSource.Int64) {
			bestDate = g
		}
	}
	if best == nil {
		return errors.New("match without a parsed demo")
	}
	chosen, isManual := best.id, false
	if keep {
		chosen, isManual = primary.Int64, true
	}
	var playedAt, dateSource any
	if bestDate != nil {
		playedAt, dateSource = bestDate.playedAt, bestDate.dateSource
	}
	_, err = q.ExecContext(ctx, `UPDATE matches SET primary_demo = ?, primary_manual = ?, played_at = ?, date_source = ? WHERE id = ?`,
		chosen, isManual, playedAt, dateSource, matchID)
	return err
}

// Ungrouped lists parsed demos without a match, e.g. parsed before grouping existed.
func (s *Store) Ungrouped(ctx context.Context) ([]int64, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT id FROM demos WHERE status = ? AND match_id IS NULL ORDER BY id`, DemoParsed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
