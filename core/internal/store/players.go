package store

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ErrNoPlayer means no demo has this player.
var ErrNoPlayer = errors.New("no such player")

// PlayerStats sums a player's matches selected by f (f.Perspective is the player): totals over
// all rounds and kills, so rates are weighted by rounds played. Matches without their demo
// count toward the matches and results only: their other numbers are the Game Coordinator's,
// which lag the match's end and lack the rounds.
type PlayerStats struct {
	Matches, Wins, Losses, Ties int
	WithoutDemo                 int // of Matches, the ones without their demo
	Totals                      Totals
	// The rank from the most recent selected match that has one.
	LatestRank *Rank
	// Different players banned after one of the matches with this player, by side, and how many
	// matches had one.
	Banned, BannedOpponents, BannedTeammates, MatchesWithBanned int
	// When the oldest and the newest dated selected match were played; zero without one.
	First, Last  time.Time
	TradeUtility TradeUtility
	// The selected matches' Premier ratings, oldest first.
	Ratings []RatedMatch
}

// RatedMatch is a Premier rating after a match, and the change the match made when the demo has it.
type RatedMatch struct {
	MatchID  int64
	Map      string
	Outcome  int // 1 win, -1 loss, 0 tie
	PlayedAt time.Time
	Rating   int32
	Change   sql.NullInt32
}

// RatingBefore is the player's last rated Premier match before at, in any of their matches; nil
// without one.
func (s *Store) RatingBefore(ctx context.Context, steamID int64, at time.Time) (*RatedMatch, error) {
	from, where, args := MatchFilter{Perspective: steamID, To: at}.query()
	var r RatedMatch
	var played int64
	err := s.read.QueryRowContext(ctx, `SELECT m.id, m.played_at, p.rank, p.rank_change FROM `+from+` WHERE `+where+
		` AND p.rank_type = ? AND p.rank > 0 AND m.played_at IS NOT NULL ORDER BY m.played_at DESC, m.id DESC LIMIT 1`,
		append(args, rankPremier)...).Scan(&r.MatchID, &played, &r.Rating, &r.Change)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	r.PlayedAt = time.UnixMilli(played)
	return &r, nil
}

// RatedBetween counts the player's rated Premier matches played from first to last, both included,
// in any of their matches.
func (s *Store) RatedBetween(ctx context.Context, steamID int64, first, last time.Time) (int, error) {
	from, where, args := MatchFilter{Perspective: steamID, From: first, To: last.Add(time.Millisecond)}.query()
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+from+` WHERE `+where+
		` AND p.rank_type = ? AND p.rank > 0`, append(args, rankPremier)...).Scan(&n)
	return n, err
}

// outcome is the perspective player's result in SQL: 1 win, -1 loss, 0 tie.
const outcome = `SIGN((SELECT score FROM demo_teams WHERE demo_id = d.id AND team = p.team) -
	(SELECT score FROM demo_teams WHERE demo_id = d.id AND team != p.team))`

// missedOutcome is outcome for a missed match (see MatchFilter.missed).
const missedOutcome = `SIGN(CASE p.team WHEN 0 THEN x.score0 - x.score1 ELSE x.score1 - x.score0 END)`

func (s *Store) PlayerStats(ctx context.Context, f MatchFilter) (PlayerStats, error) {
	var st PlayerStats
	from, where, args := f.query()
	t := &st.Totals
	var first, last sql.NullInt64
	err := s.read.QueryRowContext(ctx, `SELECT COUNT(*), MIN(m.played_at), MAX(m.played_at),
		COALESCE(SUM(`+outcome+` = 1), 0), COALESCE(SUM(`+outcome+` = -1), 0), COALESCE(SUM(`+outcome+` = 0), 0),
		COALESCE(SUM(p.rounds_played), 0), COALESCE(SUM(p.kills), 0), COALESCE(SUM(p.deaths), 0),
		COALESCE(SUM(p.assists), 0), COALESCE(SUM(p.damage), 0), COALESCE(SUM(p.headshot_kills), 0),
		COALESCE(SUM(p.kast_rounds), 0), COALESCE(SUM(p.mvps), 0), SUM(p.shots), SUM(p.bad_shots),
		COALESCE(SUM(p.clutches), 0), COALESCE(SUM(p.clutches_won), 0),
		COALESCE(SUM(p.opening_kills), 0), COALESCE(SUM(p.opening_deaths), 0)
		FROM `+from+` WHERE `+where, args...,
	).Scan(&st.Matches, &first, &last, &st.Wins, &st.Losses, &st.Ties, &t.RoundsPlayed, &t.Kills, &t.Deaths, &t.Assists,
		&t.Damage, &t.HeadshotKills, &t.KASTRounds, &t.MVPs, &t.Shots, &t.BadShots, &t.Clutches, &t.ClutchesWon,
		&t.OpeningKills, &t.OpeningDeaths)
	if err != nil {
		return st, err
	}
	if from, where, args, ok := f.missed(); ok {
		var n, wins, losses, ties int
		var mfirst, mlast sql.NullInt64
		err := s.read.QueryRowContext(ctx, `SELECT COUNT(*), MIN(x.played_at), MAX(x.played_at), COALESCE(SUM(`+missedOutcome+` = 1), 0),
			COALESCE(SUM(`+missedOutcome+` = -1), 0), COALESCE(SUM(`+missedOutcome+` = 0), 0)
			FROM `+from+` WHERE `+where, args...).Scan(&n, &mfirst, &mlast, &wins, &losses, &ties)
		if err != nil {
			return st, err
		}
		if mfirst.Valid && (!first.Valid || mfirst.Int64 < first.Int64) {
			first = mfirst
		}
		if mlast.Valid && (!last.Valid || mlast.Int64 > last.Int64) {
			last = mlast
		}
		st.WithoutDemo = n
		st.Matches, st.Wins, st.Losses, st.Ties = st.Matches+n, st.Wins+wins, st.Losses+losses, st.Ties+ties
	}
	if first.Valid {
		st.First, st.Last = time.UnixMilli(first.Int64), time.UnixMilli(last.Int64)
	}
	err = s.read.QueryRowContext(ctx, `SELECT COUNT(DISTINCT b.steam_id),
		COUNT(DISTINCT CASE WHEN b.team != p.team THEN b.steam_id END),
		COUNT(DISTINCT CASE WHEN b.team = p.team THEN b.steam_id END), COUNT(DISTINCT m.id)
		FROM `+from+` JOIN demo_players b ON b.demo_id = d.id AND b.steam_id != p.steam_id
		JOIN players pb ON pb.steam_id = b.steam_id
		WHERE `+where+` AND pb.banned_since > m.played_at`, args...).
		Scan(&st.Banned, &st.BannedOpponents, &st.BannedTeammates, &st.MatchesWithBanned)
	if err != nil {
		return st, err
	}
	// Round swing, trades and utility over the selected matches' rounds that have them.
	err = s.read.QueryRowContext(ctx, `SELECT COALESCE(SUM(rp.swing), 0), COUNT(rp.swing), `+tradeUtilityColumns+`
		FROM `+from+` JOIN round_players rp ON rp.demo_id = d.id AND rp.steam_id = p.steam_id
		JOIN rounds r ON r.demo_id = rp.demo_id AND r.seq = rp.seq AND r.restored = 0
		WHERE `+where, args...).Scan(append([]any{&t.SwingSum, &t.SwingRounds}, st.TradeUtility.scanArgs()...)...)
	if err != nil {
		return st, err
	}
	// HS deaths over the matches with their demo (the kills).
	err = s.read.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(k.headshot), 0)
		FROM `+from+` JOIN kills k ON k.demo_id = d.id AND k.victim = p.steam_id
		JOIN rounds r ON r.demo_id = k.demo_id AND r.seq = k.seq AND r.restored = 0
		WHERE `+where+` AND `+gunDeath, args...).Scan(&t.GunDeaths, &t.HSDeaths)
	if err != nil {
		return st, err
	}
	rows, err := s.read.QueryContext(ctx, `SELECT m.id, COALESCE(d.map, ''), `+outcome+`, m.played_at, p.rank, p.rank_change FROM `+from+` WHERE `+where+
		` AND p.rank_type = ? AND p.rank > 0 AND m.played_at IS NOT NULL ORDER BY m.played_at, m.id`, append(args, rankPremier)...)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var r RatedMatch
		var at int64
		if err := rows.Scan(&r.MatchID, &r.Map, &r.Outcome, &at, &r.Rating, &r.Change); err != nil {
			return st, err
		}
		r.PlayedAt = time.UnixMilli(at)
		st.Ratings = append(st.Ratings, r)
	}
	if err := rows.Err(); err != nil {
		return st, err
	}
	var r Rank
	err = s.read.QueryRowContext(ctx, `SELECT p.rank_type, p.rank, p.rank_change FROM `+from+` WHERE `+where+
		` AND p.rank > 0 ORDER BY m.played_at DESC, m.id DESC LIMIT 1`, args...).Scan(&r.Type, &r.Value, &r.Change)
	if err == nil {
		st.LatestRank = &r
	} else if !errors.Is(err, sql.ErrNoRows) {
		return st, err
	}
	return st, nil
}

// HeadToHead counts the selected matches (f.Perspective is the first player) where other was a
// teammate and an opponent, with the first player's results. Matches without their demo count.
type HeadToHead struct {
	Together, WinsTogether, TiesTogether int
	Against, WinsAgainst, TiesAgainst    int
}

func (s *Store) HeadToHead(ctx context.Context, f MatchFilter, other int64) (HeadToHead, error) {
	var h HeadToHead
	from, where, args := f.query()
	from += ` JOIN demo_players o ON o.demo_id = d.id AND o.steam_id = ?`
	args = append([]any{args[0], other}, args[1:]...) // after the perspective's join
	err := s.read.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(o.team = p.team), 0), COALESCE(SUM(o.team = p.team AND `+outcome+` = 1), 0),
		COALESCE(SUM(o.team = p.team AND `+outcome+` = 0), 0),
		COALESCE(SUM(o.team != p.team), 0), COALESCE(SUM(o.team != p.team AND `+outcome+` = 1), 0),
		COALESCE(SUM(o.team != p.team AND `+outcome+` = 0), 0)
		FROM `+from+` WHERE `+where, args...,
	).Scan(&h.Together, &h.WinsTogether, &h.TiesTogether, &h.Against, &h.WinsAgainst, &h.TiesAgainst)
	if err != nil {
		return h, err
	}
	if from, where, args, ok := f.missed(); ok {
		var m HeadToHead
		from += ` JOIN download_players o ON o.share_code = x.share_code AND o.steam_id = ?`
		args = append([]any{args[0], other}, args[1:]...)
		err = s.read.QueryRowContext(ctx, `SELECT
			COALESCE(SUM(o.team = p.team), 0), COALESCE(SUM(o.team = p.team AND `+missedOutcome+` = 1), 0),
			COALESCE(SUM(o.team = p.team AND `+missedOutcome+` = 0), 0),
			COALESCE(SUM(o.team != p.team), 0), COALESCE(SUM(o.team != p.team AND `+missedOutcome+` = 1), 0),
			COALESCE(SUM(o.team != p.team AND `+missedOutcome+` = 0), 0)
			FROM `+from+` WHERE `+where, args...,
		).Scan(&m.Together, &m.WinsTogether, &m.TiesTogether, &m.Against, &m.WinsAgainst, &m.TiesAgainst)
		h.Together, h.WinsTogether, h.TiesTogether = h.Together+m.Together, h.WinsTogether+m.WinsTogether, h.TiesTogether+m.TiesTogether
		h.Against, h.WinsAgainst, h.TiesAgainst = h.Against+m.Against, h.WinsAgainst+m.WinsAgainst, h.TiesAgainst+m.TiesAgainst
	}
	return h, err
}

// PlayerName is a name a player used, with when (from match dates) and how often.
type PlayerName struct {
	Name                string
	FirstSeen, LastSeen sql.NullInt64 // Unix ms
	Matches             int
}

// Player is a profile header: the current name, past names most recent first, and match count.
type Player struct {
	SteamID int64
	Name    string
	Names   []PlayerName
	Matches int
}

func (s *Store) Player(ctx context.Context, steamID int64) (*Player, error) {
	p := &Player{SteamID: steamID}
	err := s.read.QueryRowContext(ctx, `SELECT COALESCE(steam_name, name) FROM players WHERE steam_id = ?`, steamID).Scan(&p.Name)
	if errors.Is(err, sql.ErrNoRows) { // perhaps only in matches without their demo
		if p.Name, err = s.historyName(ctx, steamID); p.Name == "" && err == nil {
			return nil, ErrNoPlayer
		}
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.read.QueryContext(ctx, `SELECT dp.name, MIN(m.played_at), MAX(m.played_at), COUNT(*)
		FROM demo_players dp JOIN matches m ON m.primary_demo = dp.demo_id
		WHERE dp.steam_id = ? GROUP BY dp.name ORDER BY MAX(m.played_at) DESC, dp.name`, steamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var n PlayerName
		if err := rows.Scan(&n.Name, &n.FirstSeen, &n.LastSeen, &n.Matches); err != nil {
			return nil, err
		}
		p.Matches += n.Matches
		if n.Name != p.Name {
			p.Names = append(p.Names, n)
		}
	}
	return p, rows.Err()
}

// PlayerHit is a search result.
type PlayerHit struct {
	SteamID     int64
	Name        string
	MatchedName string // a past name that matched, when the current one didn't
	Matches     int
	Banned      bool // VAC or game banned
	VAC         bool
}

// SearchPlayers finds players by any name they used (case-insensitive substring) or by SteamID.
// byMatches orders by match count, otherwise by how well the name matches; an empty query lists
// everyone (the setup wizard's "Who are you?").
func (s *Store) SearchPlayers(ctx context.Context, query string, steamID int64, byMatches bool, offset, limit int) ([]PlayerHit, bool, error) {
	// Parsed matches, plus demos only the quick scan has read so far.
	matches := `((SELECT COUNT(*) FROM demo_players x JOIN matches m ON m.primary_demo = x.demo_id WHERE x.steam_id = pl.steam_id)
		+ (SELECT COUNT(*) FROM demo_roster r JOIN demos d ON d.id = r.demo_id
			WHERE r.steam_id = pl.steam_id AND d.status = 0))`
	var cond string
	var args []any
	switch {
	case steamID != 0:
		cond, args = `pl.steam_id = ?`, []any{steamID}
	case query != "":
		like := "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(query)) + "%"
		cond = `(LOWER(pl.name) LIKE ? ESCAPE '\' OR LOWER(COALESCE(pl.steam_name, '')) LIKE ? ESCAPE '\' OR EXISTS (SELECT 1 FROM demo_players x
			WHERE x.steam_id = pl.steam_id AND LOWER(x.name) LIKE ? ESCAPE '\') OR EXISTS (SELECT 1 FROM demo_roster x
			WHERE x.steam_id = pl.steam_id AND LOWER(x.name) LIKE ? ESCAPE '\'))`
		args = []any{like, like, like, like}
	default:
		cond = `1`
	}
	order := matches + ` DESC, pl.name`
	if !byMatches && query != "" {
		// Exact name, then names starting with the query, then the rest; more matches first.
		q := strings.ToLower(query)
		order = `(LOWER(pl.name) = ?) DESC, (LOWER(pl.name) LIKE ? ESCAPE '\') DESC, ` + order
		args = append(args, q, strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(q)+"%")
	}
	rows, err := s.read.QueryContext(ctx, `SELECT pl.steam_id, COALESCE(pl.steam_name, pl.name), `+matches+`,
		pl.vac_banned OR pl.game_bans > 0, pl.vac_banned FROM players pl
		WHERE `+cond+` ORDER BY `+order+` LIMIT ? OFFSET ?`, append(args, limit+1, offset)...)
	if err != nil {
		return nil, false, err
	}
	var out []PlayerHit
	for rows.Next() {
		var h PlayerHit
		if err := rows.Scan(&h.SteamID, &h.Name, &h.Matches, &h.Banned, &h.VAC); err != nil {
			rows.Close()
			return nil, false, err
		}
		out = append(out, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	if query != "" && steamID == 0 {
		q := strings.ToLower(query)
		for i := range out {
			if !strings.Contains(strings.ToLower(out[i].Name), q) {
				if err := s.read.QueryRowContext(ctx, `SELECT name FROM (SELECT name FROM demo_players WHERE steam_id = ?
					UNION ALL SELECT name FROM demo_roster WHERE steam_id = ?) WHERE INSTR(LOWER(name), ?) > 0
					LIMIT 1`, out[i].SteamID, out[i].SteamID, q).Scan(&out[i].MatchedName); err != nil && !errors.Is(err, sql.ErrNoRows) {
					return nil, false, err
				}
			}
		}
	}
	return out, more, nil
}

// MapStats is one map's results from the perspective player's side (the profile's Maps tab).
type MapStats struct {
	Map                   string
	Matches               int
	WithoutDemo           int // of Matches; the sides and the averages lack them
	Wins, Losses, Ties    int
	RoundsWon, RoundsLost int
	// The counted rounds by the player's side: won as CT (their team won on the CT side) and lost
	// as CT (the other team won on the T side), and the same as T.
	CTWon, CTLost, TWon, TLost int
	// The player's totals over the matches with their demo there, for the averages.
	RoundsPlayed, Kills, Deaths, Damage, HeadshotKills, KASTRounds int32
	// The Premier rating changes added up, and how many matches have one.
	RatingChange, RatingChanges int32
	Swing
}

// ratedChange is true for a match with a Premier rating and its change.
var ratedChange = `(p.rank_type = ` + strconv.Itoa(rankPremier) + ` AND p.rank > 0 AND p.rank_change IS NOT NULL)`

// MapStats groups the matches f selects (f.Perspective is the player) by map, most matches first.
// Rounds are the counted ones; the sides are the player's (SIDE_CT = 1, SIDE_T = 2).
func (s *Store) MapStats(ctx context.Context, f MatchFilter) ([]MapStats, error) {
	from, where, args := f.query()
	rows, err := s.read.QueryContext(ctx, `SELECT d.map, COUNT(*),
		COALESCE(SUM(`+outcome+` = 1), 0), COALESCE(SUM(`+outcome+` = -1), 0), COALESCE(SUM(`+outcome+` = 0), 0),
		COALESCE(SUM((SELECT COUNT(*) FROM rounds r WHERE r.demo_id = d.id AND r.restored = 0 AND r.winner_team = p.team)), 0),
		COALESCE(SUM((SELECT COUNT(*) FROM rounds r WHERE r.demo_id = d.id AND r.restored = 0 AND r.winner_team >= 0
			AND r.winner_team != p.team)), 0),
		COALESCE(SUM((SELECT COUNT(*) FROM rounds r WHERE r.demo_id = d.id AND r.restored = 0 AND r.winner_team = p.team
			AND r.winner_side = 1)), 0),
		COALESCE(SUM((SELECT COUNT(*) FROM rounds r WHERE r.demo_id = d.id AND r.restored = 0 AND r.winner_team >= 0
			AND r.winner_team != p.team AND r.winner_side = 2)), 0),
		COALESCE(SUM((SELECT COUNT(*) FROM rounds r WHERE r.demo_id = d.id AND r.restored = 0 AND r.winner_team = p.team
			AND r.winner_side = 2)), 0),
		COALESCE(SUM((SELECT COUNT(*) FROM rounds r WHERE r.demo_id = d.id AND r.restored = 0 AND r.winner_team >= 0
			AND r.winner_team != p.team AND r.winner_side = 1)), 0),
		COALESCE(SUM(p.rounds_played), 0), COALESCE(SUM(p.kills), 0), COALESCE(SUM(p.deaths), 0),
		COALESCE(SUM(p.damage), 0), COALESCE(SUM(p.headshot_kills), 0), COALESCE(SUM(p.kast_rounds), 0),
		COALESCE(SUM(`+swingSum+`), 0), COALESCE(SUM(`+swingCount+`), 0),
		COALESCE(SUM(CASE WHEN `+ratedChange+` THEN p.rank_change END), 0), COUNT(CASE WHEN `+ratedChange+` THEN 1 END)
		FROM `+from+` WHERE `+where+` AND d.map IS NOT NULL AND d.map != ''
		GROUP BY d.map ORDER BY 2 DESC, d.map`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MapStats
	for rows.Next() {
		var m MapStats
		if err := rows.Scan(&m.Map, &m.Matches, &m.Wins, &m.Losses, &m.Ties, &m.RoundsWon, &m.RoundsLost,
			&m.CTWon, &m.CTLost, &m.TWon, &m.TLost, &m.RoundsPlayed, &m.Kills, &m.Deaths, &m.Damage, &m.HeadshotKills, &m.KASTRounds, &m.SwingSum, &m.SwingRounds,
			&m.RatingChange, &m.RatingChanges); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	mfrom, mwhere, margs, ok := f.missed()
	if !ok {
		return out, nil
	}
	// The matches without their demo: their results, and the rounds from the score.
	rows, err = s.read.QueryContext(ctx, `SELECT x.map, COUNT(*),
		SUM(`+missedOutcome+` = 1), SUM(`+missedOutcome+` = -1), SUM(`+missedOutcome+` = 0),
		SUM(CASE p.team WHEN 0 THEN x.score0 ELSE x.score1 END), SUM(CASE p.team WHEN 0 THEN x.score1 ELSE x.score0 END)
		FROM `+mfrom+` WHERE `+mwhere+` AND x.map IS NOT NULL GROUP BY x.map ORDER BY x.map`, margs...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var m MapStats
		if err := rows.Scan(&m.Map, &m.WithoutDemo, &m.Wins, &m.Losses, &m.Ties, &m.RoundsWon, &m.RoundsLost); err != nil {
			return nil, err
		}
		i := slices.IndexFunc(out, func(o MapStats) bool { return o.Map == m.Map })
		if i < 0 {
			i = len(out)
			out = append(out, MapStats{Map: m.Map})
		}
		o := &out[i]
		o.Matches, o.WithoutDemo = o.Matches+m.WithoutDemo, m.WithoutDemo
		o.Wins, o.Losses, o.Ties = o.Wins+m.Wins, o.Losses+m.Losses, o.Ties+m.Ties
		o.RoundsWon, o.RoundsLost = o.RoundsWon+m.RoundsWon, o.RoundsLost+m.RoundsLost
	}
	slices.SortStableFunc(out, func(a, b MapStats) int { return b.Matches - a.Matches })
	return out, rows.Err()
}
