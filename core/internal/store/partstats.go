package store

import (
	"context"
	"math"
)

// Part is some of a match's rounds: the ones a player played on a side (1 CT, 2 T; 0 both),
// numbered From to To.
type Part struct {
	Side     int32
	From, To int32
}

// WholeMatch is every round.
var WholeMatch = Part{To: math.MaxInt32}

// partOf selects a Part of rounds r and their players rp; its arguments are args'.
const partOf = `(? = 0 OR rp.side = ?) AND r.number BETWEEN ? AND ?`

func (p Part) args(before ...any) []any { return append(before, p.Side, p.Side, p.From, p.To) }

// PartStats is what each player did in a Part, as MatchDetail's Players, TradeUtility and Aim are for
// the whole match. Players without rounds in it are missing.
type PartStats struct {
	// Rank and Name stay empty, and Shots NULL: counter-strafing's counts are kept per match only.
	Totals       map[int64]Totals
	TradeUtility map[int64]TradeUtility
	Aim          map[int64]Aim
}

// PartStats is the players' stats over a demo's counted rounds in part.
func (s *Store) PartStats(ctx context.Context, demo int64, part Part) (PartStats, error) {
	out := PartStats{Totals: map[int64]Totals{}}
	rows, err := s.read.QueryContext(ctx, `SELECT rp.steam_id, MAX(rp.team), COUNT(*), SUM(rp.kills), SUM(rp.deaths), SUM(rp.assists), SUM(rp.damage),
		SUM(rp.headshot_kills), SUM(rp.kast), SUM(rp.enemies_flashed), SUM(rp.teammates_flashed), SUM(rp.opening_kill), SUM(rp.opening_death),
		SUM(rp.kills = 2), SUM(rp.kills = 3), SUM(rp.kills = 4), SUM(rp.kills >= 5), SUM(rp.utility_damage), SUM(rp.mvp), SUM(rp.score), SUM(rp.enemy_blind_ms),
		COALESCE(SUM(rp.swing), 0), COUNT(rp.swing),
		SUM(EXISTS (SELECT 1 FROM clutches c WHERE c.demo_id = rp.demo_id AND c.seq = rp.seq AND c.steam_id = rp.steam_id AND c.won = 1))
		FROM round_players rp JOIN rounds r ON r.demo_id = rp.demo_id AND r.seq = rp.seq AND r.restored = 0
		WHERE rp.demo_id = ? AND `+partOf+` GROUP BY rp.steam_id`, part.args(demo)...)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var t Totals
		if err := rows.Scan(&t.SteamID, &t.Team, &t.RoundsPlayed, &t.Kills, &t.Deaths, &t.Assists, &t.Damage,
			&t.HeadshotKills, &t.KASTRounds, &t.EnemiesFlashed, &t.TeammatesFlashed, &t.OpeningKills, &t.OpeningDeaths,
			&t.MultiKills[1], &t.MultiKills[2], &t.MultiKills[3], &t.MultiKills[4], &t.UtilityDamage, &t.MVPs, &t.Score, &t.EnemyBlindMs,
			&t.SwingSum, &t.SwingRounds, &t.ClutchesWon); err != nil {
			return out, err
		}
		out.Totals[t.SteamID] = t
	}
	if err := rows.Err(); err != nil {
		return out, err
	}

	// From the kills, by the player they count for: the victim, or the assister.
	count := func(who, where string, add func(t *Totals, n, headshots int32)) error {
		rows, err := s.read.QueryContext(ctx, `SELECT rp.steam_id, COUNT(*), SUM(k.headshot) FROM kills k
			JOIN rounds r ON r.demo_id = k.demo_id AND r.seq = k.seq AND r.restored = 0
			JOIN round_players rp ON rp.demo_id = k.demo_id AND rp.seq = k.seq AND rp.steam_id = `+who+`
			WHERE k.demo_id = ? AND `+partOf+` AND `+where+` GROUP BY rp.steam_id`, part.args(demo)...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int64
			var n, headshots int32
			if err := rows.Scan(&id, &n, &headshots); err != nil {
				return err
			}
			if t, ok := out.Totals[id]; ok {
				add(&t, n, headshots)
				out.Totals[id] = t
			}
		}
		return rows.Err()
	}
	if err := count(`k.victim`, gunDeath, func(t *Totals, n, hs int32) { t.GunDeaths, t.HSDeaths = n, hs }); err != nil {
		return out, err
	}
	if err := count(`k.assister`, `k.flash_assist = 1`, func(t *Totals, n, _ int32) { t.FlashAssists = n }); err != nil {
		return out, err
	}
	clutches, err := s.clutchSizes(ctx, demo, part)
	if err != nil {
		return out, err
	}
	for id, c := range clutches {
		if t, ok := out.Totals[id]; ok {
			t.ClutchSizes, t.ClutchSizesWon = c[0], c[1]
			out.Totals[id] = t
		}
	}
	if out.TradeUtility, err = s.tradeUtility(ctx, demo, part); err != nil {
		return out, err
	}
	out.Aim, err = s.MatchAim(ctx, demo, part)
	return out, err
}

// clutchSizes is each player's clutches in a demo's counted rounds in part, by the enemies left
// (1v1 to 1v5): all, and won.
func (s *Store) clutchSizes(ctx context.Context, demo int64, part Part) (map[int64][2][5]int32, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT c.steam_id, c.versus, COUNT(*), SUM(c.won) FROM clutches c
		JOIN rounds r ON r.demo_id = c.demo_id AND r.seq = c.seq AND r.restored = 0
		JOIN round_players rp ON rp.demo_id = c.demo_id AND rp.seq = c.seq AND rp.steam_id = c.steam_id
		WHERE c.demo_id = ? AND c.versus BETWEEN 1 AND 5 AND `+partOf+` GROUP BY 1, 2`, part.args(demo)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][2][5]int32{}
	for rows.Next() {
		var id int64
		var versus, n, won int32
		if err := rows.Scan(&id, &versus, &n, &won); err != nil {
			return nil, err
		}
		c := out[id]
		c[0][versus-1], c[1][versus-1] = n, won
		out[id] = c
	}
	return out, rows.Err()
}
