package store

import (
	"context"
	"database/sql"

	"topfrag.org/tfparser/core/internal/roundstats"
)

// TradeUtility sums the round stats (roundstats) over a player's rounds that have them, with the
// deaths and traded deaths in those rounds.
type TradeUtility struct {
	Rounds, Deaths, Traded                          int32
	TradeKills, MissedTrades, MissedTradesAttempted int32
	UntradeableDeaths                               int32
	TradeDeathOpportunities, TradeDeathAttempts     int32
	TeamFlashDeaths                                 int32
	UnusedUtility, HEDamage, FireDamage             int32
	// Null until computed (roundstats version 2).
	UtilityAssists sql.NullInt32
}

// tradeUtilityColumns aggregates round_players rp (joined to counted rounds) into a TradeUtility.
const tradeUtilityColumns = `COUNT(rp.trade_kills),
	COALESCE(SUM(CASE WHEN rp.trade_kills IS NOT NULL THEN rp.deaths END), 0),
	COALESCE(SUM(CASE WHEN rp.trade_kills IS NOT NULL THEN rp.traded END), 0),
	COALESCE(SUM(rp.trade_kills), 0), COALESCE(SUM(rp.missed_trades), 0), COALESCE(SUM(rp.missed_trades_attempted), 0),
	COALESCE(SUM(rp.untradeable_death), 0),
	COALESCE(SUM(rp.team_flash_deaths), 0), COALESCE(SUM(rp.unused_utility), 0), COALESCE(SUM(rp.he_damage), 0),
	COALESCE(SUM(rp.fire_damage), 0), SUM(rp.utility_assists),
	COALESCE(SUM(rp.trade_death_opportunities), 0), COALESCE(SUM(rp.trade_death_attempts), 0)`

func (t *TradeUtility) scanArgs() []any {
	return []any{&t.Rounds, &t.Deaths, &t.Traded, &t.TradeKills, &t.MissedTrades, &t.MissedTradesAttempted,
		&t.UntradeableDeaths, &t.TeamFlashDeaths, &t.UnusedUtility, &t.HEDamage, &t.FireDamage, &t.UtilityAssists,
		&t.TradeDeathOpportunities, &t.TradeDeathAttempts}
}

// tradeUtility is each player's TradeUtility in a demo's counted rounds in part.
func (s *Store) tradeUtility(ctx context.Context, demo int64, part Part) (map[int64]TradeUtility, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT rp.steam_id, `+tradeUtilityColumns+` FROM round_players rp
		JOIN rounds r ON r.demo_id = rp.demo_id AND r.seq = rp.seq AND r.restored = 0
		WHERE rp.demo_id = ? AND `+partOf+` GROUP BY rp.steam_id`, part.args(demo)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]TradeUtility{}
	for rows.Next() {
		var id int64
		var t TradeUtility
		if err := rows.Scan(append([]any{&id}, t.scanArgs()...)...); err != nil {
			return nil, err
		}
		out[id] = t
	}
	return out, rows.Err()
}

// StatsPending lists the demos parsed with parser 6 or later that have rounds not computed with
// roundstats version.
func (s *Store) StatsPending(ctx context.Context, version int) ([]SwingDemo, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT d.id, d.parsed_at FROM demos d
		WHERE d.parsed_at IS NOT NULL AND d.parser_version >= 6
			AND EXISTS (SELECT 1 FROM rounds r WHERE r.demo_id = d.id AND r.stats_version IS NOT ?)
		ORDER BY d.id`, version)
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

// SaveRoundStats stores a demo's round stats under roundstats version, unless it was parsed again
// meanwhile. Every player of a computed round gets values (0 when nothing happened); rounds missing
// from rounds (restored, partly recorded) stay NULL.
func (s *Store) SaveRoundStats(ctx context.Context, version int, demo SwingDemo, rounds map[int]map[int64]*roundstats.Stats) error {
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
		return nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE round_players SET trade_kills = NULL, missed_trades = NULL,
		missed_trades_attempted = NULL, untradeable_death = NULL, flash_kills = NULL, reposition_flashes = NULL,
		team_flash_deaths = NULL, unused_utility = NULL, he_damage = NULL, fire_damage = NULL, utility_kills = NULL,
		utility_assists = NULL, trade_death_opportunities = NULL, trade_death_attempts = NULL
		WHERE demo_id = ?`, demo.ID); err != nil {
		return err
	}
	zero, err := tx.PrepareContext(ctx, `UPDATE round_players SET trade_kills = 0, missed_trades = 0,
		missed_trades_attempted = 0, untradeable_death = 0, flash_kills = 0, reposition_flashes = 0,
		team_flash_deaths = 0, unused_utility = 0, he_damage = 0, fire_damage = 0, utility_kills = 0,
		utility_assists = 0, trade_death_opportunities = 0, trade_death_attempts = 0
		WHERE demo_id = ? AND seq = ?`)
	if err != nil {
		return err
	}
	defer zero.Close()
	set, err := tx.PrepareContext(ctx, `UPDATE round_players SET trade_kills = ?, missed_trades = ?,
		missed_trades_attempted = ?, untradeable_death = ?, flash_kills = ?, reposition_flashes = ?,
		team_flash_deaths = ?, unused_utility = ?, he_damage = ?, fire_damage = ?, utility_kills = ?,
		utility_assists = ?, trade_death_opportunities = ?, trade_death_attempts = ?
		WHERE demo_id = ? AND seq = ? AND steam_id = ?`)
	if err != nil {
		return err
	}
	defer set.Close()
	for seq, players := range rounds {
		if _, err := zero.ExecContext(ctx, demo.ID, seq); err != nil {
			return err
		}
		for id, st := range players {
			if _, err := set.ExecContext(ctx, st.TradeKills, st.MissedTrades, st.MissedTradesAttempted, st.UntradeableDeaths,
				st.FlashKills, st.RepositionFlashes, st.TeamFlashDeaths, st.UnusedUtility, st.HEDamage, st.FireDamage,
				st.UtilityKills, st.UtilityAssists, st.TradeDeathOpportunities, st.TradeDeathAttempts, demo.ID, seq, id); err != nil {
				return err
			}
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE rounds SET stats_version = ? WHERE demo_id = ?`, version, demo.ID); err != nil {
		return err
	}
	return tx.Commit()
}
