package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// HistoryMatch is a match from Steam's match history.
type HistoryMatch struct {
	PlayedAt time.Time
	MissedMatch
}

// HistoryResult is what an import did.
type HistoryResult struct {
	Matches int // in the history
	Added   int // new to the library, without a demo
	Dated   int // demos whose date was only a guess, now Steam's
}

// historyKey stands for the share code Steam's page doesn't give: the same match gets the same one
// from every account's history.
func historyKey(m HistoryMatch) string {
	low := int64(0)
	for _, p := range m.Players {
		if low == 0 || p.SteamID < low {
			low = p.SteamID
		}
	}
	return fmt.Sprintf("steam:%d:%d", m.PlayedAt.Unix(), low)
}

// sameStart is how far apart the Game Coordinator's and the history's times of one match may be.
const sameStart = 2 * time.Minute

// ImportHistory saves matches from Steam's history. One the Game Coordinator told about already
// gets the map, mode, names and headshots it lacks; the others become matches without a demo, or
// date the demo the library has of them.
func (s *Store) ImportHistory(ctx context.Context, matches []HistoryMatch) (HistoryResult, error) {
	res := HistoryResult{Matches: len(matches)}
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	for _, m := range matches {
		key := historyKey(m)
		known, err := twin(ctx, tx, m.PlayedAt, m.Players, false)
		if err != nil {
			return res, err
		}
		added := false
		if known != "" {
			key = known
		} else {
			r, err := tx.ExecContext(ctx, `INSERT INTO downloads (share_code, match_id, played_at, state, at) VALUES (?, 0, ?, ?, ?)
				ON CONFLICT (share_code) DO NOTHING`, key, m.PlayedAt.UnixMilli(), DownloadHistory, time.Now().UnixMilli())
			if err != nil {
				return res, err
			}
			n, _ := r.RowsAffected()
			added = n > 0
		}
		// The Game Coordinator's own numbers stay when it told about the match.
		if err := saveMissed(ctx, tx, key, &m.MissedMatch, known != ""); err != nil {
			return res, err
		}
		linked, dated, err := linkDownload(ctx, tx, key, 0)
		if err != nil {
			return res, err
		}
		if added && !linked {
			res.Added++
		}
		if dated {
			res.Dated++
		}
	}
	return res, tx.Commit()
}

// twin finds the stored row of a match that started at `at` with these players: one from the
// history, or one from the Game Coordinator; "" without one.
func twin(ctx context.Context, q querier, at time.Time, players []MissedPlayer, history bool) (string, error) {
	if at.IsZero() || len(players) == 0 {
		return "", nil
	}
	ids := map[int64]bool{}
	for _, p := range players {
		ids[p.SteamID] = true
	}
	op := "!="
	if history {
		op = "="
	}
	rows, err := q.QueryContext(ctx, `SELECT x.share_code, p.steam_id FROM downloads x JOIN download_players p ON p.share_code = x.share_code
		WHERE x.played_at BETWEEN ? AND ? AND x.state `+op+` ?`,
		at.Add(-sameStart).UnixMilli(), at.Add(sameStart).UnixMilli(), DownloadHistory)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	shared := map[string]int{}
	found := ""
	for rows.Next() {
		var code string
		var id int64
		if err := rows.Scan(&code, &id); err != nil {
			return "", err
		}
		if ids[id] {
			if shared[code]++; shared[code]*10 >= 6*len(ids) {
				found = code
			}
		}
	}
	return found, rows.Err()
}

// saveMissed stores what's known about a match without its demo. What m doesn't know keeps its
// stored value; fill only adds what's missing.
func saveMissed(ctx context.Context, q querier, code string, m *MissedMatch, fill bool) error {
	set := func(col string) string {
		if fill {
			return col + ` = COALESCE(` + col + `, ?)`
		}
		return col + ` = COALESCE(?, ` + col + `)`
	}
	if _, err := q.ExecContext(ctx, `UPDATE downloads SET `+set("score0")+`, `+set("score1")+`, `+set("mode")+`, `+set("duration_ms")+`, `+
		set("map")+`, game = CASE WHEN ? = 0 THEN game ELSE ? END WHERE share_code = ?`,
		m.Scores[0], m.Scores[1], nullInt(m.Mode), m.DurationMs, nullString(m.Map), m.Game, m.Game, code); err != nil {
		return err
	}
	if !fill {
		// Players the new list doesn't have go; the others keep their name and headshots.
		in, args := ``, []any{code}
		for _, p := range m.Players {
			in += `,?`
			args = append(args, p.SteamID)
		}
		if _, err := q.ExecContext(ctx, `DELETE FROM download_players WHERE share_code = ? AND steam_id NOT IN (0`+in+`)`, args...); err != nil {
			return err
		}
	}
	numbers := `team = excluded.team, kills = excluded.kills, assists = excluded.assists, deaths = excluded.deaths,
		score = excluded.score, mvps = excluded.mvps, `
	if fill {
		numbers = ``
	}
	for _, p := range m.Players {
		var hs any
		if p.Headshots != nil {
			hs = *p.Headshots
		}
		if _, err := q.ExecContext(ctx, `INSERT INTO download_players (share_code, steam_id, team, kills, assists, deaths, score, mvps, name, headshots)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (share_code, steam_id) DO UPDATE SET `+numbers+`name = COALESCE(excluded.name, name),
				headshots = COALESCE(headshots, excluded.headshots)`,
			code, p.SteamID, p.Team, p.Kills, p.Assists, p.Deaths, p.Score, p.MVPs, nullString(p.Name), hs); err != nil {
			return err
		}
	}
	return nil
}

func nullInt(v int32) any {
	if v == 0 {
		return nil
	}
	return v
}

// absorbHistory moves what Steam's history said about a match into the Game Coordinator's row of
// it, recorded after the history: one match, one row.
func absorbHistory(ctx context.Context, q querier, code string, at time.Time, players []MissedPlayer) error {
	old, err := twin(ctx, q, at, players, true)
	if err != nil || old == "" {
		return err
	}
	for _, sql := range []string{
		`UPDATE downloads SET (map, mode, game) = (SELECT o.map, COALESCE(downloads.mode, o.mode), o.game FROM downloads o WHERE o.share_code = ?1) WHERE share_code = ?2`,
		`UPDATE download_players SET (name, headshots) = (SELECT o.name, COALESCE(download_players.headshots, o.headshots) FROM download_players o
			WHERE o.share_code = ?1 AND o.steam_id = download_players.steam_id) WHERE share_code = ?2
			AND EXISTS (SELECT 1 FROM download_players o WHERE o.share_code = ?1 AND o.steam_id = download_players.steam_id)`,
	} {
		if _, err := q.ExecContext(ctx, sql, old, code); err != nil {
			return err
		}
	}
	_, err = q.ExecContext(ctx, `DELETE FROM downloads WHERE share_code = ?`, old)
	return err
}

// linkDownload finds the library's demo of a match known without one, among all demos or only
// demoID, and remembers it. They're the same match when most of the players are, and:
//   - the demo has Valve's own date: it's the same, or
//   - its date is a guess (the file's): the kills agree, the dates are close, or it's the same
//     players on the same map within a month, or
//   - all of it agrees but the date: one .info file was 4 days off.
//
// Party members who queue again and again share teammates, not opponents, so 6 of 10 players aren't
// enough by themselves. A demo with a guessed or wrong date takes Steam's.
func linkDownload(ctx context.Context, q querier, code string, demoID int64) (linked, dated bool, err error) {
	var at sql.NullInt64
	var mapName sql.NullString
	var players int
	var known sql.NullInt64
	if err := q.QueryRowContext(ctx, `SELECT played_at, map, demo_id, (SELECT COUNT(*) FROM download_players p WHERE p.share_code = x.share_code)
		FROM downloads x WHERE share_code = ?`, code).Scan(&at, &mapName, &known, &players); err != nil {
		return false, false, err
	}
	if known.Valid || players == 0 {
		return known.Valid, false, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT d.id, d.match_id, d.map, d.played_at, d.date_source, COUNT(*), SUM(ABS(dp.kills - p.kills) <= 2)
		FROM download_players p JOIN demo_players dp ON dp.steam_id = p.steam_id JOIN demos d ON d.id = dp.demo_id
		WHERE p.share_code = ? AND d.status = ? AND (? = 0 OR d.id = ?)
		GROUP BY d.id HAVING COUNT(*) * 10 >= ?`, code, DemoParsed, demoID, demoID, 6*players)
	if err != nil {
		return false, false, err
	}
	var demo, match int64
	weak, best := false, 0
	for rows.Next() {
		var id int64
		var in, played, source sql.NullInt64
		var m sql.NullString
		var shared, agree int
		if err := rows.Scan(&id, &in, &m, &played, &source, &shared, &agree); err != nil {
			rows.Close()
			return false, false, err
		}
		apart := time.Duration(1<<63 - 1)
		if at.Valid && played.Valid {
			apart = (time.Duration(at.Int64-played.Int64) * time.Millisecond).Abs()
		}
		exact := source.Int64 == DateFromInfo && apart <= 15*time.Minute
		sameMap := !mapName.Valid || m.String == "" || mapName.String == m.String
		full := shared == players && players >= 8
		switch {
		case !sameMap && (!exact || apart > sameStart): // Steam's name for a map may be another
			continue
		case exact:
		case full && agree == shared:
		case source.Int64 == DateFromInfo:
			continue
		case agree*10 >= 8*shared, apart <= 3*time.Hour, full && mapName.Valid && apart <= 30*24*time.Hour:
		default:
			continue
		}
		score := shared + agree
		if exact {
			score += 100
		}
		if score > best {
			demo, match, weak, best = id, in.Int64, !exact, score
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil || demo == 0 {
		return false, false, err
	}
	if _, err := q.ExecContext(ctx, `UPDATE downloads SET demo_id = ? WHERE share_code = ?`, demo, code); err != nil {
		return false, false, err
	}
	if !weak || !at.Valid {
		return true, false, nil
	}
	if _, err := q.ExecContext(ctx, `UPDATE demos SET played_at = ?, date_source = ? WHERE id = ?`, at.Int64, DateFromInfo, demo); err != nil {
		return true, false, err
	}
	if match != 0 {
		err = refreshMatch(ctx, q, match)
	}
	return true, true, err
}

// linkDemo gives the matches known without a demo that share players with demoID the chance to be
// its match.
func linkDemo(ctx context.Context, q querier, demoID int64) error {
	rows, err := q.QueryContext(ctx, `SELECT p.share_code FROM demo_players dp JOIN download_players p ON p.steam_id = dp.steam_id
		JOIN downloads x ON x.share_code = p.share_code AND x.demo_id IS NULL
		WHERE dp.demo_id = ? GROUP BY p.share_code HAVING COUNT(*) >= 3`, demoID)
	if err != nil {
		return err
	}
	var codes []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			rows.Close()
			return err
		}
		codes = append(codes, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range codes {
		if _, _, err := linkDownload(ctx, q, c, demoID); err != nil {
			return err
		}
	}
	return nil
}

// LinkDownloads links the matches recorded before downloads.demo_id existed; done once per library.
func (s *Store) LinkDownloads(ctx context.Context) error {
	const done = "downloads_linked"
	if v, err := s.Value(ctx, done); err != nil || v != "" {
		return err
	}
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT share_code FROM downloads WHERE demo_id IS NULL`)
	if err != nil {
		return err
	}
	var codes []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			rows.Close()
			return err
		}
		codes = append(codes, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, c := range codes {
		if _, _, err := linkDownload(ctx, tx, c, 0); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.SetValue(ctx, done, "1")
}

// historyName is a player's name in Steam's history, for one never seen in a demo; "" without one.
func (s *Store) historyName(ctx context.Context, steamID int64) (string, error) {
	var name string
	err := s.read.QueryRowContext(ctx, `SELECT p.name FROM download_players p JOIN downloads x ON x.share_code = p.share_code
		WHERE p.steam_id = ? AND p.name IS NOT NULL ORDER BY x.played_at DESC LIMIT 1`, steamID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return name, err
}
