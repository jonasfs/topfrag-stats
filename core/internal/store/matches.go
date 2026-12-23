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

// ErrNoMatch means no match has the given ID.
var ErrNoMatch = errors.New("no such match")

// MatchFilter selects matches. Zero values mean "any".
type MatchFilter struct {
	id       int64     // one match, for Match
	From, To time.Time // played in [From, To)
	// Only the most recent n matches that pass the other filters ("recent form"), with or without
	// their demo; Demos then filters those n.
	Recent int
	Demos  int // DemosAll, DemosAvailable or DemosUnavailable
	// Whose matches, and whose point of view; 0 lists every match, from a neutral view.
	Perspective int64
	// Players on the perspective player's team, and on the other one. Without a perspective,
	// matches with these players at all.
	With, Against []int64
	Maps          []string
	Sources       []int32 // tfparser.v1.MatchSource
	Modes         []int32 // tfparser.v1.GameMode; none means every mode
	// Only matches where another player was banned after the match.
	WithBanned bool
	// Only matches where none of the perspective player's regular teammates was on their team
	// ("Solo queue"); needs a perspective.
	Solo bool
	// One game's matches (tfparser.v1.Game); 0 both.
	Game int32
}

// bannedLater is true for a match where a player other than the perspective one was banned after
// it; from a neutral view, any player.
func (f MatchFilter) bannedLater() string { return f.bannedLaterWhere(``) }

// vacBannedLater is bannedLater for VAC bans only.
func (f MatchFilter) vacBannedLater() string { return f.bannedLaterWhere(` AND pb.vac_banned`) }

func (f MatchFilter) bannedLaterWhere(extra string) string {
	other := ``
	if f.Perspective != 0 {
		other = ` AND b.steam_id != p.steam_id`
	}
	return `EXISTS (SELECT 1 FROM demo_players b JOIN players pb ON pb.steam_id = b.steam_id
		WHERE b.demo_id = d.id AND pb.banned_since > m.played_at` + other + extra + `)`
}

// MatchFilter.Demos: every match, only the ones with their demo, or only the ones known from the
// Game Coordinator whose demo is missing. Same values as tfparser.v1.DemoFilter.
const (
	DemosAll = iota
	DemosAvailable
	DemosUnavailable // any of the ones below
	DemosFailed
	DemosExpired
	DemosHistory // only in Steam's match history
)

// MatchSort orders the list; the stat fields need a perspective and fall back to the date.
type MatchSort int

const (
	SortDate MatchSort = iota
	SortMap
	SortKills
	SortKD
	SortHS
	SortADR
	SortRank
)

// Totals are a player's stats in one match (demo_players), with flash assists from the kills.
type Totals struct {
	SteamID                              int64
	Name                                 string
	Team                                 int32
	RoundsPlayed, Kills, Deaths, Assists int32
	Damage, HeadshotKills, TeamKills     int32
	KASTRounds                           int32
	EnemiesFlashed, TeammatesFlashed     int32
	OpeningKills, OpeningDeaths          int32
	Clutches, ClutchesWon                int32
	// 1v1 to 1v5; only from Match and PartStats.
	ClutchSizes, ClutchSizesWon [5]int32
	MultiKills                  [5]int32
	UtilityDamage, MVPs         int32
	RankType, Rank, RankChange  sql.NullInt32
	FlashAssists                int32
	// NULL for demos parsed before parser version 2.
	Score        sql.NullInt32
	EnemyBlindMs sql.NullInt64
	// Counter-strafing: counted rifle shots and the bad ones among them; NULL for demos parsed
	// before parser version 4.
	Shots, BadShots sql.NullInt64
	// Deaths to an enemy's bullet (gunDeath), and how many were headshots.
	GunDeaths, HSDeaths int32
	// Round swing: the sum over the rounds that have it, and how many do.
	Swing
}

// Swing is round swing summed over rounds, in win probability.
type Swing struct {
	SwingSum    float64
	SwingRounds int32
}

// SwingPct is the average swing per round in percent; nil when no round has it (older parses).
func (s Swing) SwingPct() *float64 {
	if s.SwingRounds == 0 {
		return nil
	}
	v := 100 * s.SwingSum / float64(s.SwingRounds)
	return &v
}

// swingSum and swingCount sum round swing for player p (demo_players) over their demo's counted
// rounds, and count the rounds that have it.
const (
	swingSum = `(SELECT COALESCE(SUM(rp.swing), 0) FROM round_players rp JOIN rounds r ON r.demo_id = rp.demo_id AND r.seq = rp.seq AND r.restored = 0
		WHERE rp.demo_id = p.demo_id AND rp.steam_id = p.steam_id)`
	swingCount = `(SELECT COUNT(rp.swing) FROM round_players rp JOIN rounds r ON r.demo_id = rp.demo_id AND r.seq = rp.seq AND r.restored = 0
		WHERE rp.demo_id = p.demo_id AND rp.steam_id = p.steam_id)`
	swingOf = swingSum + `, ` + swingCount
)

// HSDeathsPct is the share of deaths to an enemy's bullet that were headshots, in percent; nil
// without any.
func (t *Totals) HSDeathsPct() *float64 {
	if t.GunDeaths == 0 {
		return nil
	}
	v := 100 * float64(t.HSDeaths) / float64(t.GunDeaths)
	return &v
}

// guns are every gun's CS2 icon name, as an SQL list: pistols, SMGs, shotguns, machine guns,
// rifles and snipers.
const guns = `'glock', 'hkp2000', 'usp_silencer', 'elite', 'p250', 'tec9', 'fiveseven',
	'cz75a', 'deagle', 'revolver', 'mac10', 'mp9', 'mp7', 'mp5sd', 'ump45', 'p90', 'bizon', 'nova',
	'xm1014', 'sawedoff', 'mag7', 'm249', 'negev', 'galilar', 'famas', 'ak47', 'm4a1', 'm4a1_silencer',
	'ssg08', 'sg556', 'aug', 'awp', 'g3sg1', 'scar20'`

// pistols are the guns of the secondary slot.
const pistols = `'glock', 'hkp2000', 'usp_silencer', 'elite', 'p250', 'tec9', 'fiveseven', 'cz75a', 'deagle', 'revolver'`

// shotguns fire pellets: each pellet that lands is a hit, so a blast counts as one hit.
const shotguns = `'nova', 'xm1014', 'sawedoff', 'mag7'`

// gunDeath selects kills k by an enemy's gun: every pistol, SMG, shotgun,
// machine gun, rifle and sniper. Grenades, fire, knives, the zeus, the bomb, falls, suicides and team
// kills don't count: they can't be headshots, or rarely, and would only dilute the share.
const gunDeath = `k.weapon IN (` + guns + `)
	AND k.team_kill = 0 AND k.killer IS NOT NULL AND k.killer != k.victim`

// CounterStrafing is the share of counted rifle shots fired slow enough to be accurate, in percent
// (Leetify's rule, see match.CounterStrafe). nil without counted shots.
func (t *Totals) CounterStrafing() *float64 {
	if !t.Shots.Valid || t.Shots.Int64 == 0 || !t.BadShots.Valid {
		return nil
	}
	v := 100 * float64(t.Shots.Int64-t.BadShots.Int64) / float64(t.Shots.Int64)
	return &v
}

const totalsColumns = `p.steam_id, p.name, p.team, p.rounds_played, p.kills, p.deaths, p.assists, p.damage,
	p.headshot_kills, p.team_kills, p.kast_rounds, p.enemies_flashed, p.teammates_flashed, p.opening_kills,
	p.opening_deaths, p.clutches, p.clutches_won, p.rounds_with_1k, p.rounds_with_2k, p.rounds_with_3k,
	p.rounds_with_4k, p.rounds_with_5k, p.utility_damage, p.mvps, p.rank_type, p.rank, p.rank_change,
	p.score, p.enemy_blind_ms, p.shots, p.bad_shots,
	(SELECT COUNT(*) FROM kills k JOIN rounds r ON r.demo_id = k.demo_id AND r.seq = k.seq AND r.restored = 0
		WHERE k.demo_id = p.demo_id AND k.assister = p.steam_id AND k.flash_assist = 1),
	(SELECT COUNT(*) FROM kills k JOIN rounds r ON r.demo_id = k.demo_id AND r.seq = k.seq AND r.restored = 0
		WHERE k.demo_id = p.demo_id AND k.victim = p.steam_id AND ` + gunDeath + `),
	(SELECT COUNT(*) FROM kills k JOIN rounds r ON r.demo_id = k.demo_id AND r.seq = k.seq AND r.restored = 0
		WHERE k.demo_id = p.demo_id AND k.victim = p.steam_id AND k.headshot = 1 AND ` + gunDeath + `), ` + swingOf

func (t *Totals) scanArgs() []any {
	return []any{&t.SteamID, &t.Name, &t.Team, &t.RoundsPlayed, &t.Kills, &t.Deaths, &t.Assists, &t.Damage,
		&t.HeadshotKills, &t.TeamKills, &t.KASTRounds, &t.EnemiesFlashed, &t.TeammatesFlashed, &t.OpeningKills,
		&t.OpeningDeaths, &t.Clutches, &t.ClutchesWon, &t.MultiKills[0], &t.MultiKills[1], &t.MultiKills[2],
		&t.MultiKills[3], &t.MultiKills[4], &t.UtilityDamage, &t.MVPs, &t.RankType, &t.Rank, &t.RankChange,
		&t.Score, &t.EnemyBlindMs, &t.Shots, &t.BadShots, &t.FlashAssists, &t.GunDeaths, &t.HSDeaths, &t.SwingSum, &t.SwingRounds}
}

// MatchRow is one match from its primary demo, with the perspective player's stats when they
// played.
type MatchRow struct {
	ID, DemoID         int64
	Game, Mode, Source int32
	Map                string
	PlayedAt           sql.NullInt64 // Unix ms
	DurationMs         int64
	Partial            bool
	First, Last        int32
	Status             int
	ParserVersion      int32
	SourceMissing      bool
	Scores             [2]int32
	// Set for a match without its demo, known from the Game Coordinator or Steam's history:
	// the download state, DownloadFailed, DownloadExpired or DownloadHistory. ID is then
	// negative and Perspective has only kills, deaths, assists, MVPs, score and headshots (-1 when
	// unknown).
	Missed int
	// A missed match with its demo link: it can be asked for again.
	MissedLink bool
	// Someone in the match was banned after it.
	BannedLater bool
	// One of them was VAC banned (not only game banned).
	VACBannedLater bool
	Perspective    *Totals // nil from a neutral view
	// Every player's rank, for the match's average.
	Ranks []Rank
}

// Rank is a stored rank: type as in demo_players.rank_type.
type Rank struct {
	Type, Value int32
	Change      sql.NullInt32
}

// ListMatches returns a page of matches and whether there are more. Matches known only from the
// Game Coordinator, their demo missing, are listed among them.
func (s *Store) ListMatches(ctx context.Context, f MatchFilter, sortBy MatchSort, ascending bool, offset, limit int) ([]MatchRow, bool, error) {
	from, where, args := f.query()

	order := sortColumn(sortBy, f.Perspective != 0)
	dir := " DESC"
	if ascending {
		dir = " ASC"
	}
	q, args := f.listQuery(listColumns(f), from, where, args)
	q = `SELECT * FROM (` + q + `) ORDER BY ` + order + dir + `, played_at` + dir + `, id` + dir + ` LIMIT ? OFFSET ?`
	args = append(args, limit+1, offset)

	rows, err := s.read.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, false, err
	}
	var out []MatchRow
	for rows.Next() {
		var r MatchRow
		var game, mode, source, first, last, version sql.NullInt32
		var mapName sql.NullString
		var duration sql.NullInt64
		var partial sql.NullBool
		dest := []any{&r.ID, &r.DemoID, &game, &mode, &source, &mapName, &r.PlayedAt, &duration, &partial,
			&first, &last, &r.Status, &version, &r.SourceMissing, &r.Scores[0], &r.Scores[1], &r.Missed, &r.MissedLink, &r.BannedLater, &r.VACBannedLater}
		if f.Perspective != 0 {
			r.Perspective = &Totals{}
			dest = append(dest, r.Perspective.scanArgs()...)
		}
		if err := rows.Scan(dest...); err != nil {
			rows.Close()
			return nil, false, err
		}
		r.Game, r.Mode, r.Source, r.Map = game.Int32, mode.Int32, source.Int32, mapName.String
		r.DurationMs, r.Partial, r.First, r.Last, r.ParserVersion = duration.Int64, partial.Bool, first.Int32, last.Int32, version.Int32
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	for i := range out {
		if out[i].Missed != 0 {
			continue // no ranks without the demo
		}
		if out[i].Ranks, err = s.ranks(ctx, out[i].DemoID); err != nil {
			return nil, false, err
		}
	}
	return out, more, nil
}

// listColumns is the list's columns for the matches in the library; missedQuery has the same ones.
func listColumns(f MatchFilter) string {
	cols := `m.id AS id, d.id AS demo_id, d.game AS game, d.mode AS mode, d.match_source AS source, d.map AS map,
		m.played_at AS played_at, d.duration_ms, d.partial, d.first_recorded_round, d.last_recorded_round, d.status,
		d.parser_version, NOT EXISTS (SELECT 1 FROM files f WHERE f.demo_id = d.id AND f.present = 1),
		(SELECT score FROM demo_teams WHERE demo_id = d.id AND team = 0),
		(SELECT score FROM demo_teams WHERE demo_id = d.id AND team = 1), 0 AS missed, 0 AS missed_link,
		` + f.bannedLater() + ` AS banned_later, ` + f.vacBannedLater() + ` AS vac_banned_later`
	if f.Perspective != 0 {
		cols += `, ` + totalsColumns
	}
	return cols
}

// listQuery is the list's rows before ordering: the matches in the library, then the ones without a
// demo.
func (f MatchFilter) listQuery(cols, from, where string, args []any) (string, []any) {
	q := `SELECT ` + cols + ` FROM ` + from + ` WHERE ` + where
	if mq, margs, ok := f.missedQuery(); ok {
		q += ` UNION ALL ` + mq
		args = append(args, margs...)
	}
	return q, args
}

// CountMatches is how many rows ListMatches has for f in all, for page numbers.
func (s *Store) CountMatches(ctx context.Context, f MatchFilter) (int, error) {
	from, where, args := f.query()
	q, args := f.listQuery(listColumns(f), from, where, args)
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+q+`)`, args...).Scan(&n)
	return n, err
}

// missedQuery selects the matches whose demo failed to download or expired, with the list's
// columns: what the Game Coordinator told, the rest empty. One that's in the library after all
// (linkDownload) isn't listed twice. ok is false when the filter can't match any: another source,
// only matches with their demo, or players banned later.
func (f MatchFilter) missedQuery() (q string, args []any, ok bool) {
	from, where, args, ok := f.missed()
	if !ok {
		return "", nil, false
	}
	cols := `-x.rowid, 0, x.game, x.mode, ` + strconv.Itoa(matchSourceValve) + `, x.map,
		x.played_at, x.duration_ms, 0, 0, 0, ` + strconv.Itoa(DemoParsed) + `, NULL, 0, x.score0, x.score1, x.state,
		COALESCE(x.demo_url, '') != '', 0, 0`
	if f.Perspective != 0 {
		// Totals' columns: only kills, deaths, assists, headshots, MVPs and score are known.
		cols += `, p.steam_id, COALESCE(p.name, ''), p.team, 0, p.kills, p.deaths, p.assists, 0, COALESCE(p.headshots, -1), 0, 0, 0, 0, 0, 0, 0, 0,
			0, 0, 0, 0, 0, 0, p.mvps, NULL, NULL, NULL, p.score, NULL, NULL, NULL, 0, 0, 0, 0, 0`
	}
	return `SELECT ` + cols + ` FROM ` + from + ` WHERE ` + where, args, true
}

// missed is the FROM and WHERE clauses of the missed matches f selects (see missedQuery), with their
// arguments: x is the download, p the perspective player's row when there is one.
func (f MatchFilter) missed() (from, where string, args []any, ok bool) {
	if f.id > 0 || f.Demos == DemosAvailable || f.WithBanned {
		return "", "", nil, false
	}
	if len(f.Sources) > 0 && !slices.Contains(f.Sources, matchSourceValve) {
		return "", "", nil, false
	}
	from = `downloads x`
	if f.Perspective != 0 {
		from += ` JOIN download_players p ON p.share_code = x.share_code AND p.steam_id = ?`
		args = append(args, f.Perspective)
	}
	states := strconv.Itoa(DownloadExpired) + `, ` + strconv.Itoa(DownloadFailed) + `, ` + strconv.Itoa(DownloadHistory)
	switch f.Demos {
	case DemosFailed:
		states = strconv.Itoa(DownloadFailed)
	case DemosExpired:
		states = strconv.Itoa(DownloadExpired)
	case DemosHistory:
		states = strconv.Itoa(DownloadHistory)
	}
	conds := []string{
		`x.state IN (` + states + `)`,
		`x.score0 IS NOT NULL`,
		`x.demo_id IS NULL`, // see linkDownload
	}
	if f.id != 0 {
		conds = append(conds, "x.rowid = ?")
		args = append(args, -f.id)
	}
	if f.Game != 0 {
		conds = append(conds, "x.game = ?")
		args = append(args, f.Game)
	}
	if len(f.Maps) > 0 {
		conds = append(conds, `x.map IN (`+strings.TrimSuffix(strings.Repeat("?,", len(f.Maps)), ",")+`)`)
		for _, m := range f.Maps {
			args = append(args, m)
		}
	}
	if f.Solo && f.Perspective != 0 {
		cond, cargs := missedSoloCondition(f.Perspective)
		conds = append(conds, cond)
		args = append(args, cargs...)
	}
	if len(f.Modes) > 0 {
		conds = append(conds, `x.mode IN (`+strings.TrimSuffix(strings.Repeat("?,", len(f.Modes)), ",")+`)`)
		for _, m := range f.Modes {
			args = append(args, m)
		}
	}
	if !f.From.IsZero() {
		conds = append(conds, "x.played_at >= ?")
		args = append(args, f.From.UnixMilli())
	}
	if !f.To.IsZero() {
		conds = append(conds, "x.played_at < ?")
		args = append(args, f.To.UnixMilli())
	}
	for _, list := range []struct {
		ids  []int64
		same string
	}{{f.With, "="}, {f.Against, "!="}} {
		for _, id := range list.ids {
			team := ""
			if f.Perspective != 0 {
				team = " AND w.team " + list.same + " p.team"
			}
			conds = append(conds, "EXISTS (SELECT 1 FROM download_players w WHERE w.share_code = x.share_code AND w.steam_id = ?"+team+")")
			args = append(args, id)
		}
	}
	if f.Recent > 0 {
		q, rargs := f.recent()
		conds = append(conds, "-x.rowid IN ("+q+")")
		args = append(args, rargs...)
	}
	return from, strings.Join(conds, " AND "), args, true
}

// Enum values of tfparser.v1 used in queries.
const (
	matchSourceValve = 1 // MatchSource
)

// sortColumn is the list's sort, on the columns of ListMatches' query.
func sortColumn(s MatchSort, perspective bool) string {
	switch s {
	case SortMap:
		return "map"
	}
	if !perspective {
		return "played_at"
	}
	switch s {
	case SortKills:
		return "kills"
	case SortKD:
		return "CAST(kills AS REAL) / MAX(deaths, 1)"
	case SortHS:
		return "CASE WHEN headshot_kills >= 0 THEN CAST(headshot_kills AS REAL) / NULLIF(kills, 0) END"
	case SortADR:
		return "CAST(damage AS REAL) / NULLIF(rounds_played, 0)"
	case SortRank:
		return "rank_type, rank" // Premier ratings and skill groups don't compare: grouped by type
	}
	return "played_at"
}

// query is the FROM and WHERE clauses of the matches f selects, with their arguments: m is the
// match, d its primary demo, p the perspective player's row when there is one.
func (f MatchFilter) query() (from, where string, args []any) {
	where, args = f.where()
	from = `matches m JOIN demos d ON d.id = m.primary_demo`
	if f.Perspective != 0 {
		from += ` JOIN demo_players p ON p.demo_id = d.id AND p.steam_id = ?`
		args = append([]any{f.Perspective}, args...)
	}
	if f.Recent > 0 {
		q, rargs := f.recent()
		where += ` AND m.id IN (` + q + `)`
		args = append(args, rargs...)
	}
	return from, where, args
}

// recent selects the IDs of the most recent f.Recent matches that pass the other filters, with or
// without their demo: the list's IDs, negative for the missed ones (see missedQuery).
func (f MatchFilter) recent() (string, []any) {
	all := f
	all.Recent, all.Demos = 0, DemosAll
	from, where, args := all.query()
	q := `SELECT m.id AS id, m.played_at AS played_at FROM ` + from + ` WHERE ` + where
	if mfrom, mwhere, margs, ok := all.missed(); ok {
		q += ` UNION ALL SELECT -x.rowid, x.played_at FROM ` + mfrom + ` WHERE ` + mwhere
		args = append(args, margs...)
	}
	return `SELECT id FROM (` + q + `) ORDER BY played_at DESC, id DESC LIMIT ?`, append(args, f.Recent)
}

func (f MatchFilter) where() (string, []any) {
	conds := []string{"d.status != 0"}
	if f.Demos >= DemosUnavailable {
		conds = append(conds, "0") // only matches without their demo, which missed() selects
	}
	var args []any
	if f.id != 0 {
		conds = append(conds, "m.id = ?")
		args = append(args, f.id)
	}
	in := func(col string, n int) string {
		return col + " IN (" + strings.TrimSuffix(strings.Repeat("?,", n), ",") + ")"
	}
	if f.Game != 0 {
		conds = append(conds, "d.game = ?")
		args = append(args, f.Game)
	}
	if len(f.Modes) > 0 { // none: every mode
		conds = append(conds, in("d.mode", len(f.Modes)))
		for _, m := range f.Modes {
			args = append(args, m)
		}
	}
	if len(f.Maps) > 0 {
		conds = append(conds, in("d.map", len(f.Maps)))
		for _, m := range f.Maps {
			args = append(args, m)
		}
	}
	if len(f.Sources) > 0 {
		conds = append(conds, in("d.match_source", len(f.Sources)))
		for _, src := range f.Sources {
			args = append(args, src)
		}
	}
	if f.WithBanned {
		conds = append(conds, f.bannedLater())
	}
	if f.Solo && f.Perspective != 0 {
		cond, cargs := soloCondition(f.Perspective)
		conds = append(conds, cond)
		args = append(args, cargs...)
	}
	if !f.From.IsZero() {
		conds = append(conds, "m.played_at >= ?")
		args = append(args, f.From.UnixMilli())
	}
	if !f.To.IsZero() {
		conds = append(conds, "m.played_at < ?")
		args = append(args, f.To.UnixMilli())
	}
	for _, id := range f.With {
		if f.Perspective != 0 {
			conds = append(conds, "EXISTS (SELECT 1 FROM demo_players w WHERE w.demo_id = d.id AND w.steam_id = ? AND w.team = p.team)")
		} else {
			conds = append(conds, "EXISTS (SELECT 1 FROM demo_players w WHERE w.demo_id = d.id AND w.steam_id = ?)")
		}
		args = append(args, id)
	}
	for _, id := range f.Against {
		if f.Perspective != 0 {
			conds = append(conds, "EXISTS (SELECT 1 FROM demo_players w WHERE w.demo_id = d.id AND w.steam_id = ? AND w.team != p.team)")
		} else {
			conds = append(conds, "EXISTS (SELECT 1 FROM demo_players w WHERE w.demo_id = d.id AND w.steam_id = ?)")
		}
		args = append(args, id)
	}
	return strings.Join(conds, " AND "), args
}

func (s *Store) ranks(ctx context.Context, demoID int64) ([]Rank, error) {
	rows, err := s.read.QueryContext(ctx,
		`SELECT rank_type, rank, rank_change FROM demo_players WHERE demo_id = ? AND rank IS NOT NULL AND rank > 0`, demoID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Rank
	for rows.Next() {
		var r Rank
		if err := rows.Scan(&r.Type, &r.Value, &r.Change); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MatchDetail is a match's scoreboard data, from its primary demo.
type MatchDetail struct {
	MatchRow
	Teams [2]struct {
		Name      string
		FinalSide int32
		Score     int32
	}
	Players []Totals
	// Players who never played a round: only their id, name and team are set.
	Absent []Totals
	// Round numbers each player played (counted rounds), for stand-ins' ranges.
	PlayedRounds map[int64][]int32
	Rounds       []RoundRow // counted rounds, for halves
	// Trade and utility stats by player; Rounds 0 until computed (parser 6).
	TradeUtility map[int64]TradeUtility
	// Each player's aim stats; none for CS:GO or demos parsed before parser 9.
	Aim map[int64]Aim
}

// RoundRow is one round of a demo.
type RoundRow struct {
	Seq, Number            int32
	WinnerTeam, WinnerSide int32
	EndReason              int32
	Scores                 [2]int32
	Restored               bool
	Recording              int32
	Buys                   [2]int32
	Team0Side              int32 // 0 when nobody of team 0 was recorded
	Players                []RoundPlayerRow
	Duels                  []Duel
}

// Duel is a player's kill of an enemy player.
type Duel struct{ Killer, Victim int64 }

type RoundPlayerRow struct {
	SteamID             int64
	Name                string
	Team, Side          int32
	Kills, Damage       int32
	Headshots           int32 // of the kills
	Survived            bool
	HasEconomy          bool
	MoneyAtStart, Spent int32
	EquipmentValue      int32
	SpentOnTeammates    int32
	Armor, Helmet, Kit  bool
	Items               []LoadoutItem
	// Round swing; NULL when not computed.
	Swing sql.NullFloat64
}

type LoadoutItem struct {
	Item  string
	Count int32
	Buyer int64 // 0: bought by the player
}

// Match returns a match's scoreboard data. perspective fills MatchRow.Perspective when that
// player played; otherwise the view is neutral.
func (s *Store) Match(ctx context.Context, id, perspective int64) (*MatchDetail, error) {
	f := MatchFilter{id: id, Perspective: perspective}
	rows, _, err := s.ListMatches(ctx, f, SortDate, false, 0, 1)
	if err == nil && len(rows) == 0 && perspective != 0 {
		f.Perspective = 0
		rows, _, err = s.ListMatches(ctx, f, SortDate, false, 0, 1)
	}
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrNoMatch
	}
	m := &MatchDetail{MatchRow: rows[0], PlayedRounds: map[int64][]int32{}}
	demo := m.DemoID
	if m.Missed != 0 {
		return m, s.missedPlayers(ctx, m)
	}

	teams, err := s.read.QueryContext(ctx, `SELECT team, name, final_side, score FROM demo_teams WHERE demo_id = ?`, demo)
	if err != nil {
		return nil, err
	}
	for teams.Next() {
		var t int
		var name string
		var side, score int32
		if err := teams.Scan(&t, &name, &side, &score); err != nil {
			teams.Close()
			return nil, err
		}
		if t == 0 || t == 1 {
			m.Teams[t].Name, m.Teams[t].FinalSide, m.Teams[t].Score = name, side, score
		}
	}
	teams.Close()

	players, err := s.read.QueryContext(ctx, `SELECT `+totalsColumns+` FROM demo_players p WHERE p.demo_id = ?
		ORDER BY p.team, p.kills DESC, p.deaths, p.steam_id`, demo)
	if err != nil {
		return nil, err
	}
	for players.Next() {
		var t Totals
		if err := players.Scan(t.scanArgs()...); err != nil {
			players.Close()
			return nil, err
		}
		m.Players = append(m.Players, t)
	}
	players.Close()
	if err := players.Err(); err != nil {
		return nil, err
	}
	absent, err := s.read.QueryContext(ctx, `SELECT steam_id, name, team FROM demo_absent WHERE demo_id = ? ORDER BY steam_id`, demo)
	if err != nil {
		return nil, err
	}
	for absent.Next() {
		var t Totals
		if err := absent.Scan(&t.SteamID, &t.Name, &t.Team); err != nil {
			absent.Close()
			return nil, err
		}
		m.Absent = append(m.Absent, t)
	}
	absent.Close()
	if err := absent.Err(); err != nil {
		return nil, err
	}
	clutches, err := s.clutchSizes(ctx, demo, WholeMatch)
	if err != nil {
		return nil, err
	}
	for i := range m.Players {
		p := &m.Players[i]
		c := clutches[p.SteamID]
		p.ClutchSizes, p.ClutchSizesWon = c[0], c[1]
	}
	if m.TradeUtility, err = s.tradeUtility(ctx, demo, WholeMatch); err != nil {
		return nil, err
	}
	if m.Aim, err = s.MatchAim(ctx, demo, WholeMatch); err != nil {
		return nil, err
	}

	played, err := s.read.QueryContext(ctx, `SELECT rp.steam_id, r.number FROM round_players rp
		JOIN rounds r ON r.demo_id = rp.demo_id AND r.seq = rp.seq AND r.restored = 0
		WHERE rp.demo_id = ? ORDER BY rp.steam_id, r.number`, demo)
	if err != nil {
		return nil, err
	}
	for played.Next() {
		var id int64
		var n int32
		if err := played.Scan(&id, &n); err != nil {
			played.Close()
			return nil, err
		}
		m.PlayedRounds[id] = append(m.PlayedRounds[id], n)
	}
	played.Close()

	if m.Rounds, err = s.Rounds(ctx, demo, false); err != nil {
		return nil, err
	}
	return m, nil
}

// missedPlayers fills the scoreboard of a match without its demo: the players' totals, no rounds.
func (s *Store) missedPlayers(ctx context.Context, m *MatchDetail) error {
	m.Teams[0].Score, m.Teams[1].Score = m.Scores[0], m.Scores[1]
	rows, err := s.read.QueryContext(ctx, `SELECT p.steam_id, COALESCE(p.name, ''), p.team, p.kills, p.deaths, p.assists, p.mvps, p.score,
		COALESCE(p.headshots, -1) FROM download_players p JOIN downloads x ON x.share_code = p.share_code
		WHERE x.rowid = ? ORDER BY p.team, p.kills DESC, p.deaths, p.steam_id`, -m.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var t Totals
		if err := rows.Scan(&t.SteamID, &t.Name, &t.Team, &t.Kills, &t.Deaths, &t.Assists, &t.MVPs, &t.Score, &t.HeadshotKills); err != nil {
			return err
		}
		m.Players = append(m.Players, t)
	}
	return rows.Err()
}

// Rounds returns a demo's rounds in order with who played them; restored rounds only if asked.
func (s *Store) Rounds(ctx context.Context, demoID int64, withRestored bool) ([]RoundRow, error) {
	q := `SELECT seq, number, winner_team, winner_side, end_reason, score_team0, score_team1, restored,
		recording, buy_team0, buy_team1 FROM rounds WHERE demo_id = ?`
	if !withRestored {
		q += ` AND restored = 0`
	}
	rows, err := s.read.QueryContext(ctx, q+` ORDER BY seq`, demoID)
	if err != nil {
		return nil, err
	}
	var out []RoundRow
	index := map[int32]int{}
	for rows.Next() {
		var r RoundRow
		if err := rows.Scan(&r.Seq, &r.Number, &r.WinnerTeam, &r.WinnerSide, &r.EndReason, &r.Scores[0], &r.Scores[1],
			&r.Restored, &r.Recording, &r.Buys[0], &r.Buys[1]); err != nil {
			rows.Close()
			return nil, err
		}
		index[r.Seq] = len(out)
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	players, err := s.read.QueryContext(ctx, `SELECT rp.seq, rp.steam_id, COALESCE(p.name, ''), rp.team, rp.side,
		rp.kills, rp.damage, rp.headshot_kills, rp.survived, rp.money_at_start IS NOT NULL, COALESCE(rp.money_at_start, 0),
		COALESCE(rp.money_spent, 0), COALESCE(rp.equipment_value, 0), COALESCE(rp.spent_on_teammates, 0),
		COALESCE(rp.armor, 0), COALESCE(rp.helmet, 0), COALESCE(rp.defuse_kit, 0), rp.swing
		FROM round_players rp LEFT JOIN demo_players p ON p.demo_id = rp.demo_id AND p.steam_id = rp.steam_id
		WHERE rp.demo_id = ? ORDER BY rp.seq, rp.team, rp.steam_id`, demoID)
	if err != nil {
		return nil, err
	}
	defer players.Close()
	for players.Next() {
		var seq int32
		var p RoundPlayerRow
		if err := players.Scan(&seq, &p.SteamID, &p.Name, &p.Team, &p.Side, &p.Kills, &p.Damage, &p.Headshots, &p.Survived,
			&p.HasEconomy, &p.MoneyAtStart, &p.Spent, &p.EquipmentValue, &p.SpentOnTeammates, &p.Armor, &p.Helmet, &p.Kit, &p.Swing); err != nil {
			return nil, err
		}
		i, ok := index[seq]
		if !ok {
			continue
		}
		r := &out[i]
		r.Players = append(r.Players, p)
		if p.Team == 0 && r.Team0Side == 0 {
			r.Team0Side = p.Side
		}
	}
	if err := players.Err(); err != nil {
		return nil, err
	}

	kills, err := s.read.QueryContext(ctx, `SELECT seq, killer, victim FROM kills
		WHERE demo_id = ? AND killer != 0 AND victim != 0 AND killer != victim AND team_kill = 0 ORDER BY n`, demoID)
	if err != nil {
		return nil, err
	}
	defer kills.Close()
	for kills.Next() {
		var seq int32
		var d Duel
		if err := kills.Scan(&seq, &d.Killer, &d.Victim); err != nil {
			return nil, err
		}
		if i, ok := index[seq]; ok {
			out[i].Duels = append(out[i].Duels, d)
		}
	}
	return out, kills.Err()
}

// RoundDetail is one round with its kills and each player's loadout.
type RoundDetail struct {
	RoundRow
	Kills []KillRow
}

type KillRow struct {
	TimeMs                    int64
	Killer, Victim, Assister  int64 // 0: bot, world or none
	Weapon                    string
	Headshot, Wallbang, Flash bool
	KillerPos, VictimPos      *[3]float32
	// The kill's swing for the killer's side; NULL when not computed.
	Swing sql.NullFloat64
}

// Round returns the counted round with this number in a demo, or nil.
func (s *Store) Round(ctx context.Context, demoID int64, number int32) (*RoundDetail, error) {
	rounds, err := s.Rounds(ctx, demoID, false)
	if err != nil {
		return nil, err
	}
	var d *RoundDetail
	for _, r := range rounds {
		if r.Number == number {
			d = &RoundDetail{RoundRow: r}
		}
	}
	if d == nil {
		return nil, nil
	}
	items, err := s.read.QueryContext(ctx, `SELECT steam_id, item, count, COALESCE(buyer, 0) FROM loadout_items
		WHERE demo_id = ? AND seq = ? ORDER BY steam_id, rowid`, demoID, d.Seq)
	if err != nil {
		return nil, err
	}
	for items.Next() {
		var id int64
		var it LoadoutItem
		if err := items.Scan(&id, &it.Item, &it.Count, &it.Buyer); err != nil {
			items.Close()
			return nil, err
		}
		for i := range d.Players {
			if d.Players[i].SteamID == id {
				d.Players[i].Items = append(d.Players[i].Items, it)
			}
		}
	}
	items.Close()

	kills, err := s.read.QueryContext(ctx, `SELECT time_ms, COALESCE(killer, 0), COALESCE(victim, 0), COALESCE(assister, 0),
		weapon, headshot, wallbang, flash_assist, killer_x, killer_y, killer_z, victim_x, victim_y, victim_z, swing
		FROM kills WHERE demo_id = ? AND seq = ? ORDER BY n`, demoID, d.Seq)
	if err != nil {
		return nil, err
	}
	defer kills.Close()
	for kills.Next() {
		var k KillRow
		var kx, ky, kz, vx, vy, vz sql.NullFloat64
		if err := kills.Scan(&k.TimeMs, &k.Killer, &k.Victim, &k.Assister, &k.Weapon, &k.Headshot, &k.Wallbang, &k.Flash,
			&kx, &ky, &kz, &vx, &vy, &vz, &k.Swing); err != nil {
			return nil, err
		}
		if kx.Valid {
			k.KillerPos = &[3]float32{float32(kx.Float64), float32(ky.Float64), float32(kz.Float64)}
		}
		if vx.Valid {
			k.VictimPos = &[3]float32{float32(vx.Float64), float32(vy.Float64), float32(vz.Float64)}
		}
		d.Kills = append(d.Kills, k)
	}
	return d, kills.Err()
}

// CurrentNames returns each player's name from their most recent demo.
func (s *Store) CurrentNames(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	for _, id := range ids {
		var name string
		// The current Steam name when the sync knows it, else the most recent demo's.
		err := s.read.QueryRowContext(ctx, `SELECT COALESCE(steam_name, name) FROM players WHERE steam_id = ?`, id).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			if name, err = s.historyName(ctx, id); name == "" && err == nil {
				continue
			}
		}
		if err != nil {
			return nil, err
		}
		out[id] = name
	}
	return out, nil
}
