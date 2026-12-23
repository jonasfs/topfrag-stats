package store

import (
	"context"
	"database/sql"
	"fmt"
)

// GunBucket is one gun's numbers for a player (or every player, for the library's baseline) in
// the rounds where the enemy team made one kind of buy. Only demos from parser 8 on with
// hits count: older parses lack the shots, and some old CSGO demos have no damage events at all.
type GunBucket struct {
	Weapon string
	// EnemyBuy is the enemy team's tfparser.v1.BuyType that round; 0 when unknown.
	EnemyBuy int32
	// Rounds the player had the gun after the buy period, fired it or died holding it (restored
	// rounds left out). A pistol next to a primary gun counts only when fired or held at death.
	Rounds int
	// Kills with the gun (team kills left out), their headshots, and opening kills.
	Kills, HeadshotKills, OpeningKills int
	// Deaths with the gun in hand, and the round's opening death among them.
	Deaths, OpeningDeaths int
	// Health damage to enemies with the gun.
	Damage int
	// Shots fired, and those that hit an enemy (a shotgun blast once however many pellets hit).
	Shots, HitShots int
	// First shots with an enemy in view, and the accurate ones: on the ground below 34% of
	// the gun's max speed.
	FirstShots, AccurateFirstShots int
	// Round swing over the gun's rounds that have it.
	SwingSum    float64
	SwingRounds int
}

// GunStats sums the gun rounds of the matches f selects, by gun and the enemy's buy: the
// perspective player's, or every player's without a perspective (the library's baseline). It sums
// gun_totals: demos not totaled yet are left out, and counted by GunStatsLeftOut.
func (s *Store) GunStats(ctx context.Context, f MatchFilter) ([]GunBucket, error) {
	from, where, args := f.query()
	player := ``
	if f.Perspective != 0 {
		player = ` AND t.steam_id = p.steam_id`
	}
	rows, err := s.read.QueryContext(ctx, `SELECT t.weapon, t.enemy_buy, SUM(t.rounds),
			SUM(t.kills), SUM(t.headshot_kills), SUM(t.opening_kills), SUM(t.deaths), SUM(t.opening_deaths),
			SUM(t.damage), SUM(t.shots), SUM(t.hit_shots), SUM(t.first_shots), SUM(t.accurate_first_shots),
			SUM(t.swing_sum), SUM(t.swing_rounds)
		FROM `+from+` JOIN gun_totals t ON t.demo_id = d.id`+player+`
		WHERE `+where+`
		GROUP BY t.weapon, t.enemy_buy ORDER BY t.weapon, t.enemy_buy`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GunBucket
	for rows.Next() {
		var b GunBucket
		if err := rows.Scan(&b.Weapon, &b.EnemyBuy, &b.Rounds, &b.Kills, &b.HeadshotKills, &b.OpeningKills,
			&b.Deaths, &b.OpeningDeaths, &b.Damage, &b.Shots, &b.HitShots, &b.FirstShots, &b.AccurateFirstShots,
			&b.SwingSum, &b.SwingRounds); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// gunTotalsQuery fills one demo's gun_totals (?1 is the demo): every player's gun rounds, by gun
// and the enemy's buy. Only demos from parser 8 on with hits get rows: older parses lack the shots,
// and some old CSGO demos have no damage events at all.
var gunTotalsQuery = func() string {
	// gr: one row per player, round and gun they had or fired.
	gunRounds := func(join string) string {
		return `SELECT rp.seq, rp.steam_id, g.weapon,
			CASE rp.team WHEN 0 THEN r.buy_team1 ELSE r.buy_team0 END AS buy, rp.swing
			FROM round_players rp
			JOIN rounds r ON r.demo_id = rp.demo_id AND r.seq = rp.seq AND r.restored = 0
			JOIN ` + join + ` ON g.seq = rp.seq AND g.steam_id = rp.steam_id
			WHERE rp.demo_id = ?1 AND g.weapon IN (` + guns + `)`
	}
	// A pistol in the loadout next to a primary is a spare: everyone carries one, so it counts
	// only when fired or held at death.
	loadout := `(SELECT seq, steam_id, item AS weapon FROM loadout_items li
		WHERE li.demo_id = ?1 AND (li.item NOT IN (` + pistols + `) OR NOT EXISTS (SELECT 1 FROM loadout_items o
			WHERE o.demo_id = li.demo_id AND o.seq = li.seq AND o.steam_id = li.steam_id
				AND o.item IN (` + guns + `) AND o.item NOT IN (` + pistols + `)))) g`
	return `INSERT INTO gun_totals
		WITH gr AS (` + gunRounds(loadout) +
		` UNION ` + gunRounds(`(SELECT seq, steam_id, weapon FROM gun_shots WHERE demo_id = ?1) g`) +
		` UNION ` + gunRounds(`(SELECT seq, victim AS steam_id, victim_weapon AS weapon FROM kills
			WHERE demo_id = ?1 AND victim_weapon IS NOT NULL) g`) + `)
		SELECT ?1, gr.steam_id, gr.weapon, COALESCE(gr.buy, 0), COUNT(*),
			COALESCE(SUM(k.kills), 0), COALESCE(SUM(k.hs), 0), COALESCE(SUM(k.opening), 0),
			COALESCE(SUM(dt.deaths), 0), COALESCE(SUM(dt.opening), 0),
			COALESCE(SUM(h.damage), 0), COALESCE(SUM(gs.shots), 0), COALESCE(SUM(h.hit_shots), 0),
			COALESCE(SUM(fs.n), 0), COALESCE(SUM(fs.accurate), 0),
			COALESCE(SUM(gr.swing), 0), COUNT(gr.swing)
		FROM gr
		LEFT JOIN (SELECT seq, killer, weapon, COUNT(*) AS kills, SUM(headshot) AS hs, SUM(opening) AS opening
			FROM kills WHERE demo_id = ?1 AND team_kill = 0 AND killer IS NOT NULL
			GROUP BY seq, killer, weapon) k
			ON k.seq = gr.seq AND k.killer = gr.steam_id AND k.weapon = gr.weapon
		LEFT JOIN (SELECT seq, victim, victim_weapon, COUNT(*) AS deaths, SUM(opening) AS opening
			FROM kills WHERE demo_id = ?1 AND victim IS NOT NULL AND victim_weapon IS NOT NULL
			GROUP BY seq, victim, victim_weapon) dt
			ON dt.seq = gr.seq AND dt.victim = gr.steam_id AND dt.victim_weapon = gr.weapon
		LEFT JOIN (SELECT seq, attacker, weapon, SUM(health) AS damage,
				CASE WHEN weapon IN (` + shotguns + `) THEN COUNT(DISTINCT time_ms) ELSE COUNT(*) END AS hit_shots
			FROM hits WHERE demo_id = ?1 AND attacker IS NOT NULL AND victim IS NOT NULL AND attacker_side != victim_side
			GROUP BY seq, attacker, weapon) h
			ON h.seq = gr.seq AND h.attacker = gr.steam_id AND h.weapon = gr.weapon
		LEFT JOIN gun_shots gs ON gs.demo_id = ?1 AND gs.seq = gr.seq AND gs.steam_id = gr.steam_id AND gs.weapon = gr.weapon
		LEFT JOIN (SELECT seq, steam_id, weapon, COUNT(*) AS n,
				SUM(on_ground AND speed IS NOT NULL AND speed < 0.34 * max_speed) AS accurate
			FROM shots WHERE demo_id = ?1 AND enemy_in_view = 1
			GROUP BY seq, steam_id, weapon) fs
			ON fs.seq = gr.seq AND fs.steam_id = gr.steam_id AND fs.weapon = gr.weapon
		WHERE EXISTS (SELECT 1 FROM demos WHERE id = ?1 AND parser_version >= 8)
			AND EXISTS (SELECT 1 FROM hits WHERE demo_id = ?1)
		GROUP BY gr.steam_id, gr.weapon, gr.buy`
}()

// totalGuns (re)fills a demo's gun_totals within tx.
func totalGuns(ctx context.Context, tx *sql.Tx, demoID int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM gun_totals WHERE demo_id = ?`, demoID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, gunTotalsQuery, demoID); err != nil {
		return fmt.Errorf("gun totals: %w", err)
	}
	_, err := tx.ExecContext(ctx, `UPDATE demos SET guns_totaled = 1 WHERE id = ?`, demoID)
	return err
}

// TotalGuns fills gun_totals for the demos with parsed data that lack them, one transaction each so
// parses aren't held up, and returns how many it filled.
func (s *Store) TotalGuns(ctx context.Context) (int, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT id FROM demos WHERE status != 0 AND guns_totaled = 0 ORDER BY played_at DESC`)
	if err != nil {
		return 0, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for i, id := range ids {
		tx, err := s.write.BeginTx(ctx, nil)
		if err != nil {
			return i, err
		}
		if err := totalGuns(ctx, tx, id); err != nil {
			tx.Rollback()
			return i, err
		}
		if err := tx.Commit(); err != nil {
			return i, err
		}
	}
	return len(ids), nil
}

// LibraryState changes whenever a demo is parsed, removed or regrouped: a cheap key for caches of
// whole-library numbers such as the weapon baseline.
func (s *Store) LibraryState(ctx context.Context) (string, error) {
	var n, parsed, matches, totaled int64
	err := s.read.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(MAX(parsed_at), 0), (SELECT COUNT(*) FROM matches),
			COALESCE(SUM(guns_totaled), 0)
		FROM demos WHERE status = 1`).Scan(&n, &parsed, &matches, &totaled)
	return fmt.Sprint(n, "/", parsed, "/", matches, "/", totaled), err
}

// GunStatsLeftOut counts the matches f selects that GunStats leaves out: parsed before parser 8,
// without damage events, or not totaled yet (filled at start-up).
func (s *Store) GunStatsLeftOut(ctx context.Context, f MatchFilter) (int, error) {
	from, where, args := f.query()
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+from+` WHERE `+where+` AND d.status = 1
		AND (d.parser_version < 8 OR d.guns_totaled = 0 OR NOT EXISTS (SELECT 1 FROM hits h WHERE h.demo_id = d.id))`, args...).Scan(&n)
	return n, err
}
