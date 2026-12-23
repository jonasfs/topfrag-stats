package store

import (
	"context"
	"database/sql"
	"slices"
	"strconv"
	"time"
)

// Friends list statuses.
const (
	FriendsRead    = 1
	FriendsPrivate = 2
)

// RegularTeammateMatches is how many matches on someone's team make them a regular teammate when
// their friends list can't be read.
const RegularTeammateMatches = 5

// groupQuery selects owner's regular teammates: their Steam friends who've been on their team when
// the friends list was read, otherwise anyone on their team in RegularTeammateMatches or more
// matches; minus hidden ones.
func groupQuery(owner int64) (string, []any) {
	return `SELECT x.steam_id FROM demo_players x
		JOIN demo_players o ON o.demo_id = x.demo_id AND o.steam_id = ? AND o.team = x.team
		JOIN matches mm ON mm.primary_demo = x.demo_id
		WHERE x.steam_id != ? AND x.steam_id NOT IN (SELECT steam_id FROM hidden_teammates WHERE owner = ?)
		GROUP BY x.steam_id
		HAVING CASE WHEN EXISTS (SELECT 1 FROM friend_lists WHERE owner = ? AND status = 1)
			THEN x.steam_id IN (SELECT steam_id FROM friends WHERE owner = ?)
			ELSE COUNT(*) >= ` + strconv.Itoa(RegularTeammateMatches) + ` END`, []any{owner, owner, owner, owner, owner}
}

// soloCondition is true for a match where none of the perspective player's regular teammates was
// on their team ("Solo queue").
func soloCondition(owner int64) (string, []any) {
	group, args := groupQuery(owner)
	return `NOT EXISTS (SELECT 1 FROM demo_players w WHERE w.demo_id = d.id AND w.team = p.team
		AND w.steam_id != p.steam_id AND w.steam_id IN (` + group + `))`, args
}

// missedSoloCondition is soloCondition for the matches without their demo (see MatchFilter.missed).
func missedSoloCondition(owner int64) (string, []any) {
	group, args := groupQuery(owner)
	return `NOT EXISTS (SELECT 1 FROM download_players w WHERE w.share_code = x.share_code AND w.team = p.team
		AND w.steam_id != p.steam_id AND w.steam_id IN (` + group + `))`, args
}

// TeammateStats is the perspective player's results in the selected matches with one regular
// teammate on their team (or in the solo ones).
type TeammateStats struct {
	SteamID                       int64 // 0 for solo
	Name                          string
	Matches, Wins, Losses, Ties   int
	RoundsWon, RoundsLost         int
	WithoutDemo                   int // of Matches; K/D and ADR lack them
	Kills, Deaths, Damage, Rounds int
}

// Teammates is the Teammates tab: each regular teammate, the solo matches, where the group came
// from, and who's hidden.
type Teammates struct {
	Members     []TeammateStats
	Solo        TeammateStats
	FromFriends bool
	// The friends list couldn't be read because it's private (FromFriends is then false).
	FriendsPrivate bool
	Hidden         []int64
}

const teammateColumns = `COUNT(*),
	COALESCE(SUM(` + outcome + ` = 1), 0), COALESCE(SUM(` + outcome + ` = -1), 0), COALESCE(SUM(` + outcome + ` = 0), 0),
	COALESCE(SUM((SELECT COUNT(*) FROM rounds r WHERE r.demo_id = d.id AND r.restored = 0 AND r.winner_team = p.team)), 0),
	COALESCE(SUM((SELECT COUNT(*) FROM rounds r WHERE r.demo_id = d.id AND r.restored = 0 AND r.winner_team >= 0
		AND r.winner_team != p.team)), 0),
	COALESCE(SUM(p.kills), 0), COALESCE(SUM(p.deaths), 0), COALESCE(SUM(p.damage), 0), COALESCE(SUM(p.rounds_played), 0)`

func (t *TeammateStats) scan(row interface{ Scan(...any) error }, withID bool) error {
	dest := []any{&t.Matches, &t.Wins, &t.Losses, &t.Ties, &t.RoundsWon, &t.RoundsLost, &t.Kills, &t.Deaths, &t.Damage, &t.Rounds}
	if withID {
		dest = append([]any{&t.SteamID}, dest...)
	}
	return row.Scan(dest...)
}

// missedTeammateColumns are the results in the matches without their demo, the rounds from the score.
const missedTeammateColumns = `COUNT(*),
	COALESCE(SUM(` + missedOutcome + ` = 1), 0), COALESCE(SUM(` + missedOutcome + ` = -1), 0), COALESCE(SUM(` + missedOutcome + ` = 0), 0),
	COALESCE(SUM(CASE p.team WHEN 0 THEN x.score0 ELSE x.score1 END), 0), COALESCE(SUM(CASE p.team WHEN 0 THEN x.score1 ELSE x.score0 END), 0)`

func scanMissedTeammate(row interface{ Scan(...any) error }, withID bool) (TeammateStats, error) {
	var t TeammateStats
	dest := []any{&t.WithoutDemo, &t.Wins, &t.Losses, &t.Ties, &t.RoundsWon, &t.RoundsLost}
	if withID {
		dest = append([]any{&t.SteamID}, dest...)
	}
	err := row.Scan(dest...)
	t.Matches = t.WithoutDemo
	return t, err
}

// add counts the matches without their demo in.
func (t *TeammateStats) add(m TeammateStats) {
	t.Matches, t.WithoutDemo = t.Matches+m.Matches, t.WithoutDemo+m.WithoutDemo
	t.Wins, t.Losses, t.Ties = t.Wins+m.Wins, t.Losses+m.Losses, t.Ties+m.Ties
	t.RoundsWon, t.RoundsLost = t.RoundsWon+m.RoundsWon, t.RoundsLost+m.RoundsLost
}

// Teammates groups the matches f selects (f.Perspective is the player) by regular teammate, most
// matches together first.
func (s *Store) Teammates(ctx context.Context, f MatchFilter) (Teammates, error) {
	var out Teammates
	owner := f.Perspective
	var status sql.NullInt32
	if err := s.read.QueryRowContext(ctx, `SELECT status FROM friend_lists WHERE owner = ?`, owner).Scan(&status); err != nil && err != sql.ErrNoRows {
		return out, err
	}
	out.FromFriends, out.FriendsPrivate = status.Int32 == FriendsRead, status.Int32 == FriendsPrivate

	from, where, args := f.query()
	group, gargs := groupQuery(owner)
	rows, err := s.read.QueryContext(ctx, `SELECT g.steam_id, `+teammateColumns+`
		FROM `+from+` JOIN demo_players g ON g.demo_id = d.id AND g.team = p.team AND g.steam_id != p.steam_id
		WHERE `+where+` AND g.steam_id IN (`+group+`)
		GROUP BY g.steam_id ORDER BY 2 DESC, g.steam_id`, append(args, gargs...)...)
	if err != nil {
		return out, err
	}
	var ids []int64
	for rows.Next() {
		var t TeammateStats
		if err := t.scan(rows, true); err != nil {
			rows.Close()
			return out, err
		}
		out.Members = append(out.Members, t)
		ids = append(ids, t.SteamID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	// The matches without their demo: the results, not the player's numbers.
	if mfrom, mwhere, margs, ok := f.missed(); ok {
		rows, err := s.read.QueryContext(ctx, `SELECT g.steam_id, `+missedTeammateColumns+`
			FROM `+mfrom+` JOIN download_players g ON g.share_code = x.share_code AND g.team = p.team AND g.steam_id != p.steam_id
			WHERE `+mwhere+` AND g.steam_id IN (`+group+`) GROUP BY g.steam_id`, append(margs, gargs...)...)
		if err != nil {
			return out, err
		}
		for rows.Next() {
			t, err := scanMissedTeammate(rows, true)
			if err != nil {
				rows.Close()
				return out, err
			}
			i := slices.Index(ids, t.SteamID)
			if i < 0 {
				i = len(ids)
				ids = append(ids, t.SteamID)
				out.Members = append(out.Members, TeammateStats{SteamID: t.SteamID})
			}
			out.Members[i].add(t)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return out, err
		}
	}
	names, err := s.CurrentNames(ctx, ids)
	if err != nil {
		return out, err
	}
	for i := range out.Members {
		out.Members[i].Name = names[out.Members[i].SteamID]
	}
	slices.SortStableFunc(out.Members, func(a, b TeammateStats) int { return b.Matches - a.Matches })

	// The solo ones among the selected matches: with recent form, the last n matches, then those
	// without a regular teammate (not the last n solo matches).
	base := f
	base.Solo = false
	from, where, args = base.query()
	cond, cargs := soloCondition(owner)
	if err := out.Solo.scan(s.read.QueryRowContext(ctx, `SELECT `+teammateColumns+` FROM `+from+` WHERE `+where+` AND `+cond,
		append(args, cargs...)...), false); err != nil {
		return out, err
	}

	if mfrom, mwhere, margs, ok := base.missed(); ok {
		cond, cargs := missedSoloCondition(owner)
		t, err := scanMissedTeammate(s.read.QueryRowContext(ctx, `SELECT `+missedTeammateColumns+` FROM `+mfrom+` WHERE `+mwhere+` AND `+cond,
			append(margs, cargs...)...), false)
		if err != nil {
			return out, err
		}
		out.Solo.add(t)
	}

	hidden, err := s.read.QueryContext(ctx, `SELECT steam_id FROM hidden_teammates WHERE owner = ? ORDER BY steam_id`, owner)
	if err != nil {
		return out, err
	}
	defer hidden.Close()
	for hidden.Next() {
		var id int64
		if err := hidden.Scan(&id); err != nil {
			return out, err
		}
		out.Hidden = append(out.Hidden, id)
	}
	return out, hidden.Err()
}

// SetTeammateHidden hides a player from owner's regular teammates, or shows them again.
func (s *Store) SetTeammateHidden(ctx context.Context, owner, steamID int64, hidden bool) error {
	q := `DELETE FROM hidden_teammates WHERE owner = ? AND steam_id = ?`
	if hidden {
		q = `INSERT OR IGNORE INTO hidden_teammates VALUES (?, ?)`
	}
	_, err := s.write.ExecContext(ctx, q, owner, steamID)
	return err
}

// Friend is one Steam friend.
type Friend struct {
	SteamID int64
	Since   time.Time
}

// SaveFriends stores a fetch of owner's friends list: the friends when it could be read, only the
// status when it's private (the previous list is dropped then: it's no longer known to be right).
func (s *Store) SaveFriends(ctx context.Context, owner int64, status int, friends []Friend, now time.Time) error {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM friends WHERE owner = ?`, owner); err != nil {
		return err
	}
	for _, f := range friends {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO friends VALUES (?, ?, ?)`, owner, f.SteamID, f.Since.UnixMilli()); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO friend_lists VALUES (?, ?, ?)`, owner, status, now.UnixMilli()); err != nil {
		return err
	}
	return tx.Commit()
}

// FriendsFetchedAt is when owner's friends list was last fetched (read or private); zero if never.
func (s *Store) FriendsFetchedAt(ctx context.Context, owner int64) (time.Time, error) {
	var at int64
	err := s.read.QueryRowContext(ctx, `SELECT fetched_at FROM friend_lists WHERE owner = ?`, owner).Scan(&at)
	if err == sql.ErrNoRows {
		return time.Time{}, nil
	}
	return time.UnixMilli(at), err
}
