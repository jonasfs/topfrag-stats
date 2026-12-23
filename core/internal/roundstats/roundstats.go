// Package roundstats computes the trade, flash and utility stats from a
// round's stored events: kills with everyone's positions, flashes, and hits.
package roundstats

import (
	"context"
	"database/sql"
	"math"
	"sort"
	"strings"
)

// Rules are the thresholds the stats depend on, tuned on real rounds.
type Rules struct {
	// TradeWindowMs: a death is traded if a teammate kills the killer this soon (the parser's
	// match.TradeWindow).
	TradeWindowMs int
	// Reach: a living teammate this close to the killer (straight line, units) could have traded;
	// one not within NoTradeReach couldn't. Measured on the developer's library (CS2, parser 6):
	// deaths are traded 21-59% of the time with the nearest teammate within 1,000 units, 14% at
	// 1,000-1,250, 8% at 1,250-1,500, under 4% beyond.
	Reach, NoTradeReach float64
	// A repositioning flash: the victim was moving slower than StillSpeed when it went off, then
	// died within RepositionMs more than RepositionMove units away.
	StillSpeed     float64
	RepositionMs   int
	RepositionMove float64
}

// Version changes with Default or Compute's rules: the daemon computes every round again.
const Version = 2

// Default is what the daemon uses.
var Default = Rules{TradeWindowMs: 5000, Reach: 1000, NoTradeReach: 1500, StillSpeed: 50, RepositionMs: 4000, RepositionMove: 200}

// Stats are one player's counts in one round.
type Stats struct {
	// TradeKills: kills of an enemy who had just killed a teammate.
	TradeKills int
	// MissedTrades: a teammate died, their killer lived on past the trade window, and this player
	// was alive within reach of the killer; Attempted when they damaged the killer meanwhile, or
	// died to them.
	MissedTrades, MissedTradesAttempted int
	// TradeDeathOpportunities: deaths a teammate traded, or was alive within reach of the killer
	// for; Attempts: those a teammate traded or tried to, as in MissedTradesAttempted.
	TradeDeathOpportunities, TradeDeathAttempts int
	// UntradeableDeaths: died with teammates alive, none within NoTradeReach of the killer.
	UntradeableDeaths int
	// FlashKills: enemies killed (by anyone) while still blind from this player's flash.
	FlashKills int
	// RepositionFlashes: enemies who stood still, were flashed by this player, moved and died soon
	// after (not blind any more, else it's a flash kill).
	RepositionFlashes int
	// TeamFlashDeaths: teammates killed while still blind from this player's flash.
	TeamFlashDeaths int
	// UnusedUtility: grenades held at death.
	UnusedUtility int
	// HEDamage and FireDamage: health damage to enemies.
	HEDamage, FireDamage int
	// UtilityKills: kills that the finishing hit alone wouldn't have made without the HE or fire
	// damage this player dealt the victim earlier in the round.
	UtilityKills int
	// UtilityAssists: teammates' kills this player's grenades set up, as a flash kill, a reposition
	// flash or a utility kill, or by the game's own flash assist (a quarter of those come just
	// after the blindness ends); a kill counts once.
	UtilityAssists int
}

type vec struct{ x, y, z float64 }

func dist(a, b vec) float64 {
	return math.Sqrt((a.x-b.x)*(a.x-b.x) + (a.y-b.y)*(a.y-b.y) + (a.z-b.z)*(a.z-b.z))
}

// Kill is a kill with where everyone stood.
type Kill struct {
	N, TimeMs      int
	Killer, Victim int64 // 0: bot or world
	FlashAssister  int64 // who the game gave a flash assist; 0: nobody
	KillerSide     int
	VictimSide     int
	KillerPos      *vec
	VictimPos      *vec
	VictimGrenades int
	Others         []At // everyone else alive
}

// At is a player's position at a kill.
type At struct {
	SteamID int64 // 0 for bots
	Side    int
	Pos     vec
}

// Flash is a flashbang reaching a player.
type Flash struct {
	TimeMs, DurationMs      int
	Thrower, Victim         int64
	ThrowerSide, VictimSide int
	VictimPos               vec
	VictimSpeed             float64 // -1 when unknown
}

// Hit is damage dealt to a player.
type Hit struct {
	TimeMs                   int
	Attacker, Victim         int64
	AttackerSide, VictimSide int
	Health, Damage           int // capped, raw (raw 0 when unknown)
	Weapon                   string
}

// Round is one round's events.
type Round struct {
	Demo    int64
	Seq     int
	Kills   []Kill
	Flashes []Flash
	Hits    []Hit
}

// Load reads the rounds of these demos parsed with parser 6 or later: counted (not restored) and
// fully recorded.
func Load(ctx context.Context, db *sql.DB, demos []int64) ([]*Round, error) {
	if len(demos) == 0 {
		return nil, nil
	}
	in := "(?" + strings.Repeat(", ?", len(demos)-1) + ")"
	args := make([]any, len(demos))
	for i, d := range demos {
		args[i] = d
	}
	type key struct {
		demo int64
		seq  int
	}
	rounds := map[key]*Round{}
	rows, err := db.QueryContext(ctx, `SELECT r.demo_id, r.seq FROM rounds r JOIN demos d ON d.id = r.demo_id
		WHERE d.parser_version >= 6 AND r.restored = 0 AND r.recording = 1 AND r.demo_id IN `+in, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		r := &Round{}
		if err := rows.Scan(&r.Demo, &r.Seq); err != nil {
			rows.Close()
			return nil, err
		}
		rounds[key{r.Demo, r.Seq}] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Sides by player, from the round's players.
	sides := map[key]map[int64]int{}
	rows, err = db.QueryContext(ctx, `SELECT demo_id, seq, steam_id, side FROM round_players WHERE demo_id IN `+in, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k key
		var id int64
		var side int
		if err := rows.Scan(&k.demo, &k.seq, &id, &side); err != nil {
			rows.Close()
			return nil, err
		}
		if sides[k] == nil {
			sides[k] = map[int64]int{}
		}
		sides[k][id] = side
	}
	rows.Close()

	type kref struct {
		demo int64
		n    int
	}
	kills := map[kref]*Kill{}
	rows, err = db.QueryContext(ctx, `SELECT demo_id, seq, n, time_ms, COALESCE(killer, 0), COALESCE(victim, 0),
		killer_x, killer_y, killer_z, victim_x, victim_y, victim_z, COALESCE(victim_grenades, ''),
		CASE WHEN flash_assist = 1 THEN COALESCE(assister, 0) ELSE 0 END
		FROM kills WHERE demo_id IN `+in+` ORDER BY demo_id, n`, args...)
	if err != nil {
		return nil, err
	}
	type ordered struct {
		round key
		kill  kref
	}
	var order []ordered
	for rows.Next() {
		var k key
		var kl Kill
		var kx, ky, kz, vx, vy, vz sql.NullFloat64
		var grenades string
		if err := rows.Scan(&k.demo, &k.seq, &kl.N, &kl.TimeMs, &kl.Killer, &kl.Victim, &kx, &ky, &kz, &vx, &vy, &vz, &grenades, &kl.FlashAssister); err != nil {
			rows.Close()
			return nil, err
		}
		if rounds[k] == nil {
			continue
		}
		if kx.Valid {
			kl.KillerPos = &vec{kx.Float64, ky.Float64, kz.Float64}
		}
		if vx.Valid {
			kl.VictimPos = &vec{vx.Float64, vy.Float64, vz.Float64}
		}
		if grenades != "" {
			kl.VictimGrenades = strings.Count(grenades, ",") + 1
		}
		kl.KillerSide, kl.VictimSide = sides[k][kl.Killer], sides[k][kl.Victim]
		kills[kref{k.demo, kl.N}] = &kl
		order = append(order, ordered{k, kref{k.demo, kl.N}})
	}
	rows.Close()

	rows, err = db.QueryContext(ctx, `SELECT demo_id, kill_n, COALESCE(steam_id, 0), side, x, y, z FROM kill_positions
		WHERE demo_id IN `+in+` ORDER BY demo_id, kill_n, i`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r kref
		var a At
		if err := rows.Scan(&r.demo, &r.n, &a.SteamID, &a.Side, &a.Pos.x, &a.Pos.y, &a.Pos.z); err != nil {
			rows.Close()
			return nil, err
		}
		if kl := kills[r]; kl != nil {
			kl.Others = append(kl.Others, a)
		}
	}
	rows.Close()
	for _, o := range order {
		rounds[o.round].Kills = append(rounds[o.round].Kills, *kills[o.kill])
	}

	rows, err = db.QueryContext(ctx, `SELECT demo_id, seq, time_ms, duration_ms, COALESCE(thrower, 0), COALESCE(victim, 0),
		thrower_side, victim_side, victim_x, victim_y, victim_z, COALESCE(victim_speed, -1)
		FROM flashes WHERE demo_id IN `+in+` ORDER BY demo_id, seq, n`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k key
		var f Flash
		if err := rows.Scan(&k.demo, &k.seq, &f.TimeMs, &f.DurationMs, &f.Thrower, &f.Victim, &f.ThrowerSide, &f.VictimSide,
			&f.VictimPos.x, &f.VictimPos.y, &f.VictimPos.z, &f.VictimSpeed); err != nil {
			rows.Close()
			return nil, err
		}
		if r := rounds[k]; r != nil {
			r.Flashes = append(r.Flashes, f)
		}
	}
	rows.Close()

	rows, err = db.QueryContext(ctx, `SELECT demo_id, seq, time_ms, COALESCE(attacker, 0), COALESCE(victim, 0),
		attacker_side, victim_side, health, COALESCE(damage, 0), weapon
		FROM hits WHERE demo_id IN `+in+` ORDER BY demo_id, seq, n`, args...)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k key
		var h Hit
		if err := rows.Scan(&k.demo, &k.seq, &h.TimeMs, &h.Attacker, &h.Victim, &h.AttackerSide, &h.VictimSide,
			&h.Health, &h.Damage, &h.Weapon); err != nil {
			rows.Close()
			return nil, err
		}
		if r := rounds[k]; r != nil {
			r.Hits = append(r.Hits, h)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var out []*Round
	for _, r := range rounds {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Demo != out[j].Demo {
			return out[i].Demo < out[j].Demo
		}
		return out[i].Seq < out[j].Seq
	})
	return out, nil
}

func isFire(w string) bool { return w == "molotov" || w == "incgrenade" || w == "inferno" }

// enemyKill: a kill of a player by a player of the other side.
func enemyKill(k *Kill) bool {
	return k.Killer != 0 && k.Victim != 0 && k.Killer != k.Victim && k.KillerSide != 0 && k.VictimSide != 0 && k.KillerSide != k.VictimSide
}

// Compute is each player's Stats in the round.
func Compute(r *Round, rules Rules) map[int64]*Stats {
	out := map[int64]*Stats{}
	get := func(id int64) *Stats {
		if out[id] == nil {
			out[id] = &Stats{}
		}
		return out[id]
	}

	for i := range r.Kills {
		k := &r.Kills[i]
		if k.Victim != 0 {
			get(k.Victim).UnusedUtility += k.VictimGrenades
		}
		if !enemyKill(k) {
			continue
		}
		// A trade kill: the victim had killed one of the killer's teammates within the window.
		for j := i - 1; j >= 0; j-- {
			p := &r.Kills[j]
			if k.TimeMs-p.TimeMs > rules.TradeWindowMs {
				break
			}
			if p.Killer == k.Victim && enemyKill(p) && p.VictimSide == k.KillerSide {
				get(k.Killer).TradeKills++
				break
			}
		}
		traded := Traded(r, i, rules)
		chance, tried := traded, traded
		if k.KillerPos != nil {
			mates, near := 0, 0
			for _, o := range k.Others {
				if o.Side != k.VictimSide {
					continue
				}
				mates++
				d := dist(o.Pos, *k.KillerPos)
				if d <= rules.NoTradeReach {
					near++
				}
				if d > rules.Reach {
					continue
				}
				if traded || o.SteamID == 0 {
					continue
				}
				chance = true
				s := get(o.SteamID)
				s.MissedTrades++
				if engaged(r, o.SteamID, k.Killer, k.TimeMs, k.TimeMs+rules.TradeWindowMs) {
					s.MissedTradesAttempted++
					tried = true
				}
			}
			if mates > 0 && near == 0 {
				get(k.Victim).UntradeableDeaths++
			}
		}
		if chance {
			get(k.Victim).TradeDeathOpportunities++
		}
		if tried {
			get(k.Victim).TradeDeathAttempts++
		}
	}

	setUp := map[[2]int64]bool{} // thrower, victim
	assist := func(thrower, killer, victim int64) {
		if thrower != killer && !setUp[[2]int64{thrower, victim}] {
			setUp[[2]int64{thrower, victim}] = true
			get(thrower).UtilityAssists++
		}
	}

	// Flashes at each death: blind from whose flash, and repositioning.
	for i := range r.Kills {
		k := &r.Kills[i]
		if k.Victim == 0 || k.Killer == 0 || k.Killer == k.Victim {
			continue
		}
		if k.FlashAssister != 0 && enemyKill(k) {
			assist(k.FlashAssister, k.Killer, k.Victim)
		}
		blindBy := map[int64]int{} // thrower: their side
		for _, f := range r.Flashes {
			if f.Victim == k.Victim && f.Thrower != 0 && f.Thrower != k.Victim && f.TimeMs <= k.TimeMs && k.TimeMs <= f.TimeMs+f.DurationMs {
				blindBy[f.Thrower] = f.ThrowerSide
			}
		}
		for thrower, side := range blindBy {
			switch {
			case side != k.VictimSide && enemyKill(k):
				get(thrower).FlashKills++
				assist(thrower, k.Killer, k.Victim)
			case side == k.VictimSide && k.KillerSide != k.VictimSide:
				get(thrower).TeamFlashDeaths++
			}
		}
		if !enemyKill(k) || k.VictimPos == nil || len(blindBy) > 0 && hasEnemy(blindBy, k.VictimSide) {
			continue
		}
		for _, e := range Repositions(r, *k, rules) {
			get(e.Thrower).RepositionFlashes++
			assist(e.Thrower, k.Killer, k.Victim)
		}
	}

	// Utility damage, and kills it made possible.
	taken := map[int64]map[int64]int{} // victim: thrower: HE and fire damage so far
	for _, h := range r.Hits {
		if h.Attacker == 0 || h.Victim == 0 || h.AttackerSide == h.VictimSide || h.AttackerSide == 0 {
			continue
		}
		he, fire := h.Weapon == "hegrenade", isFire(h.Weapon)
		if he {
			get(h.Attacker).HEDamage += h.Health
		}
		if fire {
			get(h.Attacker).FireDamage += h.Health
		}
		if he || fire {
			if taken[h.Victim] == nil {
				taken[h.Victim] = map[int64]int{}
			}
			taken[h.Victim][h.Attacker] += h.Health
			continue
		}
		// A finishing hit by a gun or knife: would it have killed without the utility damage?
		if h.Damage == 0 || len(taken[h.Victim]) == 0 || !killedBy(r, h) {
			continue
		}
		util := 0
		for _, d := range taken[h.Victim] {
			util += d
		}
		if h.Damage < min(100, h.Health+util) {
			for thrower := range taken[h.Victim] {
				get(thrower).UtilityKills++
				assist(thrower, h.Attacker, h.Victim)
			}
		}
	}
	return out
}

func hasEnemy(blindBy map[int64]int, victimSide int) bool {
	for _, side := range blindBy {
		if side != victimSide {
			return true
		}
	}
	return false
}

// killedBy reports whether hit h was the one that killed its victim (a kill by its attacker at its
// time).
func killedBy(r *Round, h Hit) bool {
	for i := range r.Kills {
		k := &r.Kills[i]
		if k.Victim == h.Victim && k.Killer == h.Attacker && k.TimeMs == h.TimeMs {
			return true
		}
	}
	return false
}

// Reposition is an enemy flash that moved a player who then died (see Stats.RepositionFlashes).
type Reposition struct {
	Thrower          int64
	FlashMs, BlindMs int
	// The victim's speed when it went off, and how far from there they died.
	Speed, Moved float64
}

// Repositions lists the repositioning flashes behind kill k, one per thrower. Compute counts them
// only when the victim wasn't blind any more.
func Repositions(r *Round, k Kill, rules Rules) []Reposition {
	if !enemyKill(&k) || k.VictimPos == nil {
		return nil
	}
	var out []Reposition
	credited := map[int64]bool{}
	for _, f := range r.Flashes {
		if f.Victim != k.Victim || f.Thrower == 0 || f.ThrowerSide == k.VictimSide || credited[f.Thrower] {
			continue
		}
		if f.TimeMs > k.TimeMs || k.TimeMs-f.TimeMs > rules.RepositionMs || k.TimeMs <= f.TimeMs+f.DurationMs {
			continue
		}
		moved := dist(f.VictimPos, *k.VictimPos)
		if f.VictimSpeed < 0 || f.VictimSpeed > rules.StillSpeed || moved < rules.RepositionMove {
			continue
		}
		credited[f.Thrower] = true
		out = append(out, Reposition{Thrower: f.Thrower, FlashMs: f.TimeMs, BlindMs: f.DurationMs, Speed: f.VictimSpeed, Moved: moved})
	}
	return out
}

// engaged reports whether player a damaged enemy e, or died to them, in (from, to].
func engaged(r *Round, a, e int64, from, to int) bool {
	for _, h := range r.Hits {
		if h.TimeMs > from && h.TimeMs <= to && (h.Attacker == a && h.Victim == e || h.Attacker == e && h.Victim == a && killedBy(r, h)) {
			return true
		}
	}
	return false
}

// Nearest is the distance from kill k's killer to the victim's nearest living teammate, and whether
// any was alive (for tuning Reach).
func Nearest(k Kill) (float64, bool) {
	if k.KillerPos == nil {
		return 0, false
	}
	best, any := math.Inf(1), false
	for _, o := range k.Others {
		if o.Side == k.VictimSide {
			any = true
			best = math.Min(best, dist(o.Pos, *k.KillerPos))
		}
	}
	return best, any
}

// Traded reports whether kill i's victim was traded: their killer killed by a teammate within the
// window.
func Traded(r *Round, i int, rules Rules) bool {
	k := &r.Kills[i]
	for j := i + 1; j < len(r.Kills); j++ {
		n := &r.Kills[j]
		if n.TimeMs-k.TimeMs > rules.TradeWindowMs {
			break
		}
		if n.Victim == k.Killer && enemyKill(n) && n.KillerSide == k.VictimSide {
			return true
		}
	}
	return false
}

// EnemyKill reports whether k is a kill of a player by one of the other side.
func EnemyKill(k Kill) bool { return enemyKill(&k) }
