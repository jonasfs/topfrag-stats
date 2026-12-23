package store

import (
	"context"
	"sync"
	"time"
)

// Fundamentals are the Compare tab's counts: a player's over the matches a filter selects, or
// a Premier tier's over every player's rounds at a rating in it. Counted rounds only (not restored
// ones); rates are made from them by the UI, so a player and a tier are counted the same way.
type Fundamentals struct {
	Rounds int
	// By side: [0] CT, [1] T.
	Sides [2]SideFundamentals
	// Rounds the player's team won after their opening kill, and after their opening death.
	OpeningKillWins, OpeningDeathWins int
	EnemiesFlashed, TeammatesFlashed  int
	EnemyBlindMs                      int64
	// As in TradeUtility.
	UtilityAssists int
	// Rounds with trade data, and in them: trade kills, missed trade chances (and those
	// attempted), deaths and traded deaths.
	TradeRounds, TradeKills, MissedTrades, MissedTradesAttempted, TradeDeaths, TradedDeaths int
	// Of those deaths: with teammates alive but none near enough the killer to trade.
	UntradeableDeaths int
	// Rounds with 2, 3, 4 and 5 kills.
	MultiKills [4]int
	// 1v1 to 1v5: clutches and clutches won.
	Clutches, ClutchesWon [5]int
	// Grenades thrown.
	Flashbangs, Smokes, HEGrenades, FireGrenades, Decoys int
	// Rounds with utility data, and in them HE and fire damage and grenades held at death.
	UtilityRounds, HEDamage, FireDamage, UnusedUtility int
	// In those rounds: teammates killed while still blind from the player's flash.
	TeamFlashDeaths int
	// Times from the end of the freeze time, before the round was decided: the first enemy kill of
	// each round with one, and the deaths. The rounds and the times added up. A player's only, not
	// a tier's: nothing shows those, and they take seconds.
	FirstKillRounds, TimedDeaths int
	FirstKillMs, DeathMs         int64
	// Aim stats' medians, over the CS2 demos.
	Aim Aim
}

type SideFundamentals struct {
	Rounds, Kills, Deaths, Damage, Survived, OpeningKills, OpeningDeaths int
	KASTRounds                                                           int // a kill, an assist, survived or traded
	// As Fundamentals' trade counts, on this side.
	TradeRounds, TradeKills, MissedTrades, TradeDeaths, UntradeableDeaths int
	// As Fundamentals' flash counts, on this side.
	Flashbangs, EnemiesFlashed, TeammatesFlashed, UtilityRounds, TeamFlashDeaths int
	// Flashbangs, HE and fire grenades thrown, and the teammates' kills they set up.
	UtilityThrown, UtilityAssists int
}

// Tier is a Premier rating band: Min up to Max (0: no top).
type Tier struct {
	Min, Max int
}

// Tiers are CS2's Premier rating colors' bands.
var Tiers = []Tier{{0, 5000}, {5000, 10000}, {10000, 15000}, {15000, 20000}, {20000, 25000}, {25000, 0}}

// tierCase is the Tiers index of demo_players p's rating.
const tierCase = `CASE WHEN p.rank >= 25000 THEN 5 WHEN p.rank >= 20000 THEN 4 WHEN p.rank >= 15000 THEN 3
	WHEN p.rank >= 10000 THEN 2 WHEN p.rank >= 5000 THEN 1 ELSE 0 END`

// PlayerFundamentals counts f.Perspective's fundamentals over the matches f selects.
func (s *Store) PlayerFundamentals(ctx context.Context, f MatchFilter) (Fundamentals, error) {
	f.Demos = DemosAvailable // the rounds are in the demos
	from, where, args := f.query()
	got, err := s.fundamentals(ctx, from, where, "0", args)
	if err != nil {
		return got[0], err
	}
	aim, err := s.aimGroups(ctx, from, where, "0", args)
	out := got[0]
	out.Aim = aimOf(aim, 0)
	if err != nil {
		return out, err
	}
	return out, s.times(ctx, from, where, args, &out)
}

// aimOf is group g's aim stats, or none.
func aimOf(groups map[int64]Aim, g int64) Aim {
	if a, ok := groups[g]; ok {
		return a
	}
	return noAim()
}

// TierFundamentals is a Premier tier's fundamentals, with the players and matches behind them.
type TierFundamentals struct {
	Tier
	Players, Matches int
	Fundamentals
}

// TierFundamentals counts every player's fundamentals in the library's Premier matches, by their
// rating's tier in each match.
func (s *Store) TierFundamentals(ctx context.Context) ([]TierFundamentals, error) {
	from := `matches m JOIN demos d ON d.id = m.primary_demo JOIN demo_players p ON p.demo_id = d.id`
	where := `d.status != 0 AND p.rank_type = ? AND p.rank > 0`
	args := []any{rankPremier}
	got, err := s.fundamentals(ctx, from, where, tierCase, args)
	if err != nil {
		return nil, err
	}
	aim, err := s.aimGroups(ctx, from, where, tierCase, args)
	if err != nil {
		return nil, err
	}
	out := make([]TierFundamentals, len(Tiers))
	for i, t := range Tiers {
		out[i] = TierFundamentals{Tier: t, Fundamentals: got[i]}
		out[i].Aim = aimOf(aim, int64(i))
	}
	rows, err := s.read.QueryContext(ctx, `SELECT `+tierCase+`, COUNT(DISTINCT p.steam_id), COUNT(DISTINCT m.id)
		FROM `+from+` WHERE `+where+` GROUP BY 1`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i, players, matches int
		if err := rows.Scan(&i, &players, &matches); err != nil {
			return nil, err
		}
		if i >= 0 && i < len(out) {
			out[i].Players, out[i].Matches = players, matches
		}
	}
	return out, rows.Err()
}

// fundamentals runs the counts over from/where (with demo_players p), grouped by group (an index
// into the result, 0 to 5).
func (s *Store) fundamentals(ctx context.Context, from, where, group string, args []any) (map[int]Fundamentals, error) {
	out := map[int]Fundamentals{}
	get := func(i int) *Fundamentals {
		f := out[i]
		return &f
	}
	put := func(i int, f *Fundamentals) { out[i] = *f }
	rounds := ` JOIN round_players rp ON rp.demo_id = d.id AND rp.steam_id = p.steam_id
		JOIN rounds r ON r.demo_id = rp.demo_id AND r.seq = rp.seq AND r.restored = 0`

	// Per round, by side.
	rows, err := s.read.QueryContext(ctx, `SELECT `+group+`, rp.side, COUNT(*),
		COALESCE(SUM(rp.kills), 0), COALESCE(SUM(rp.deaths), 0), COALESCE(SUM(rp.damage), 0), COALESCE(SUM(rp.survived), 0),
		COALESCE(SUM(rp.opening_kill), 0), COALESCE(SUM(rp.opening_death), 0),
		COALESCE(SUM(rp.opening_kill * (r.winner_team = rp.team)), 0), COALESCE(SUM(rp.opening_death * (r.winner_team = rp.team)), 0),
		COALESCE(SUM(rp.enemies_flashed), 0), COALESCE(SUM(rp.teammates_flashed), 0), COALESCE(SUM(rp.enemy_blind_ms), 0),
		COALESCE(SUM(rp.utility_assists), 0),
		COUNT(rp.trade_kills), COALESCE(SUM(rp.trade_kills), 0), COALESCE(SUM(rp.missed_trades), 0),
		COALESCE(SUM(rp.missed_trades_attempted), 0),
		COALESCE(SUM(CASE WHEN rp.trade_kills IS NOT NULL THEN rp.deaths END), 0),
		COALESCE(SUM(CASE WHEN rp.trade_kills IS NOT NULL THEN rp.traded END), 0),
		COALESCE(SUM(rp.kills = 2), 0), COALESCE(SUM(rp.kills = 3), 0), COALESCE(SUM(rp.kills = 4), 0), COALESCE(SUM(rp.kills >= 5), 0),
		COUNT(rp.unused_utility), COALESCE(SUM(rp.he_damage), 0), COALESCE(SUM(rp.fire_damage), 0), COALESCE(SUM(rp.unused_utility), 0),
		COALESCE(SUM(rp.team_flash_deaths), 0), COALESCE(SUM(rp.untradeable_death), 0), COALESCE(SUM(rp.kast), 0)
		FROM `+from+rounds+` WHERE `+where+` GROUP BY 1, 2`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var i, side int
		var sd SideFundamentals
		var f Fundamentals
		var ow, dw, ef, tf, ua, tr, tk, mt, mta, td, ttd, m2, m3, m4, m5, ur, he, fire, unused, tfd, untr int
		var blind int64
		err := rows.Scan(&i, &side, &sd.Rounds, &sd.Kills, &sd.Deaths, &sd.Damage, &sd.Survived, &sd.OpeningKills, &sd.OpeningDeaths,
			&ow, &dw, &ef, &tf, &blind, &ua, &tr, &tk, &mt, &mta, &td, &ttd, &m2, &m3, &m4, &m5, &ur, &he, &fire, &unused, &tfd, &untr, &sd.KASTRounds)
		if err != nil {
			rows.Close()
			return nil, err
		}
		sd.TradeRounds, sd.TradeKills, sd.MissedTrades, sd.TradeDeaths, sd.UntradeableDeaths = tr, tk, mt, td, untr
		sd.EnemiesFlashed, sd.TeammatesFlashed, sd.UtilityRounds, sd.UtilityAssists, sd.TeamFlashDeaths = ef, tf, ur, ua, tfd
		g := get(i)
		g.Rounds += sd.Rounds
		if side == 1 || side == 2 { // CT, T
			g.Sides[side-1] = sd
		}
		f = *g
		f.OpeningKillWins += ow
		f.OpeningDeathWins += dw
		f.EnemiesFlashed += ef
		f.TeammatesFlashed += tf
		f.EnemyBlindMs += blind
		f.UtilityAssists += ua
		f.TradeRounds += tr
		f.TradeKills += tk
		f.MissedTrades += mt
		f.MissedTradesAttempted += mta
		f.TradeDeaths += td
		f.TradedDeaths += ttd
		for j, n := range []int{m2, m3, m4, m5} {
			f.MultiKills[j] += n
		}
		f.UtilityRounds += ur
		f.HEDamage += he
		f.FireDamage += fire
		f.UnusedUtility += unused
		f.TeamFlashDeaths += tfd
		f.UntradeableDeaths += untr
		put(i, &f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Grenades thrown.
	rows, err = s.read.QueryContext(ctx, `SELECT `+group+`, t.side, t.grenade, COUNT(*)
		FROM `+from+` JOIN throws t ON t.demo_id = d.id AND t.thrower = p.steam_id
		JOIN rounds r ON r.demo_id = t.demo_id AND r.seq = t.seq AND r.restored = 0
		WHERE `+where+` GROUP BY 1, 2, 3`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var i, side, n int
		var grenade string
		if err := rows.Scan(&i, &side, &grenade, &n); err != nil {
			rows.Close()
			return nil, err
		}
		f := get(i)
		switch grenade {
		case "flashbang", "hegrenade", "molotov", "incgrenade":
			if side == 1 || side == 2 { // CT, T
				f.Sides[side-1].UtilityThrown += n
			}
		}
		switch grenade {
		case "flashbang":
			f.Flashbangs += n
			if side == 1 || side == 2 { // CT, T
				f.Sides[side-1].Flashbangs += n
			}
		case "smokegrenade":
			f.Smokes += n
		case "hegrenade":
			f.HEGrenades += n
		case "molotov", "incgrenade":
			f.FireGrenades += n
		case "decoy":
			f.Decoys += n
		}
		put(i, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Clutches, 1v1 to 1v5.
	rows, err = s.read.QueryContext(ctx, `SELECT `+group+`, c.versus, COUNT(*), COALESCE(SUM(c.won), 0)
		FROM `+from+` JOIN clutches c ON c.demo_id = d.id AND c.steam_id = p.steam_id
		JOIN rounds r ON r.demo_id = c.demo_id AND r.seq = c.seq AND r.restored = 0
		WHERE `+where+` GROUP BY 1, 2`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var i, versus, n, won int
		if err := rows.Scan(&i, &versus, &n, &won); err != nil {
			return nil, err
		}
		if versus < 1 || versus > 5 {
			continue
		}
		f := get(i)
		f.Clutches[versus-1] += n
		f.ClutchesWon[versus-1] += won
		put(i, f)
	}
	return out, rows.Err()
}

// times adds when f.Perspective gets their first kill of a round, and when they die. A kill after
// the round was decided says nothing about how they played it. The stored times start with the
// freeze time, which isn't as long everywhere; fully recorded rounds only, so it's known.
// CROSS JOIN: the matches first, or SQLite goes through all the player's kills ever.
func (s *Store) times(ctx context.Context, from, where string, args []any, f *Fundamentals) error {
	return s.read.QueryRowContext(ctx, `SELECT COUNT(first), COALESCE(SUM(first), 0), COALESCE(SUM(deaths), 0), COALESCE(SUM(death_ms), 0) FROM (
		SELECT MIN(CASE WHEN k.killer = p.steam_id AND k.victim != k.killer AND k.team_kill = 0 THEN k.time_ms - r.freeze_ms END) AS first,
			SUM(k.victim = p.steam_id) AS deaths, SUM(CASE WHEN k.victim = p.steam_id THEN k.time_ms - r.freeze_ms END) AS death_ms
		FROM `+from+` CROSS JOIN kills k ON k.demo_id = d.id AND (k.killer = p.steam_id OR k.victim = p.steam_id)
		JOIN rounds r ON r.demo_id = k.demo_id AND r.seq = k.seq AND r.restored = 0 AND r.recording = 1
			AND k.time_ms BETWEEN r.freeze_ms AND r.duration_ms
		WHERE `+where+` GROUP BY k.demo_id, k.seq)`, args...).
		Scan(&f.FirstKillRounds, &f.FirstKillMs, &f.TimedDeaths, &f.DeathMs)
}

// TierCache keeps the tiers' fundamentals until the library changes or they're old; a stale copy
// is served while a fresh one is read in the background, as the weapon baseline.
type TierCache struct {
	st      *Store
	mu      sync.Mutex
	state   string
	at      time.Time
	tiers   []TierFundamentals
	reading bool
	// Held during the first read: a profile, Home and Compare ask at the same time, and one answer
	// serves them all.
	first sync.Mutex
}

func NewTierCache(st *Store) *TierCache { return &TierCache{st: st} }

func (c *TierCache) Get(ctx context.Context) ([]TierFundamentals, error) {
	state, err := c.st.LibraryState(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	tiers, fresh := c.tiers, state == c.state && time.Since(c.at) < 10*time.Minute
	if tiers != nil && !fresh && !c.reading {
		c.reading = true
		go func() {
			t, err := c.st.TierFundamentals(context.Background())
			c.mu.Lock()
			defer c.mu.Unlock()
			c.reading = false
			if err == nil {
				c.tiers, c.state, c.at = t, state, time.Now()
			}
		}()
	}
	c.mu.Unlock()
	if tiers != nil {
		return tiers, nil
	}
	c.first.Lock()
	defer c.first.Unlock()
	c.mu.Lock()
	tiers = c.tiers
	c.mu.Unlock()
	if tiers != nil {
		return tiers, nil
	}
	if err := ctx.Err(); err != nil { // gave up while waiting
		return nil, err
	}
	t, err := c.st.TierFundamentals(ctx)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.tiers, c.state, c.at = t, state, time.Now()
	c.mu.Unlock()
	return t, nil
}
