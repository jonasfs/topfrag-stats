// Package swing computes round swing: each round's chance that CT wins, from the situation at
// every moment, and how much each player's actions moved it.
package swing

import (
	"context"
	"database/sql"
	"sort"
	"strings"
)

// Sides as stored (tfparser.v1.Side).
const (
	CT = 1
	T  = 2
)

// Player is one player's start of a round.
type Player struct {
	SteamID int64
	Side    int
	// Equipment value at the start of the round, and whether they carry a defuse kit and an AWP.
	Equipment int
	Kit, AWP  bool
}

// EventKind is what changed the situation.
type EventKind int

const (
	Kill EventKind = iota + 1
	Plant
	Defuse
)

// Event is a kill, the plant or the defuse, at TimeMs from the round's start.
type Event struct {
	Kind   EventKind
	TimeMs int
	// N is a kill's order in the demo (kills.n).
	N int
	// Player is the killer, planter or defuser (0 when unknown); Victim the player killed.
	Player, Victim int64
	// For a kill: the assister, whether they assisted with a flash, and the weapon.
	Assister    int64
	FlashAssist bool
	Weapon      string
}

// Hit is damage dealt to a player during the round.
type Hit struct {
	TimeMs           int
	Attacker, Victim int64
	Health           int
}

// Round is what the model needs of one round.
type Round struct {
	Demo int64
	Seq  int
	// Clean: five players a side, the rounds the model is fitted on. Rounds with fewer (a player
	// left) still get swing.
	Clean    bool
	CS2      bool
	CTWon    bool
	FreezeMs int
	// EndMs is when the round ended; events after it (exit frags) don't change the result.
	EndMs   int
	Players []Player
	Events  []Event
	Hits    []Hit
}

// Load says which rounds LoadRounds reads.
type Load struct {
	// Demos limits it to these demos; nil reads all.
	Demos []int64
	// Hits reads the damage too, which Credits needs and fitting doesn't.
	Hits bool
}

// LoadRounds reads the rounds swing can be computed for: decided, fully recorded, not restored, with
// freeze time known (parser 5), every player's economy, one to five players a side, and no bots.
func LoadRounds(ctx context.Context, db *sql.DB, load Load) ([]*Round, error) {
	type key struct {
		demo int64
		seq  int
	}
	in, args := "", []any{}
	if load.Demos != nil {
		if len(load.Demos) == 0 {
			return nil, nil
		}
		in = " AND demo_id IN (?" + strings.Repeat(", ?", len(load.Demos)-1) + ")"
		for _, d := range load.Demos {
			args = append(args, d)
		}
	}
	query := func(q string) (*sql.Rows, error) { return db.QueryContext(ctx, q, args...) }

	rounds := map[key]*Round{}
	bad := map[key]bool{} // a player without economy, a kill of a bot or by the world on an untracked player
	rows, err := query(`SELECT r.demo_id, r.seq, d.game, r.winner_side, r.freeze_ms, r.duration_ms
		FROM rounds r JOIN demos d ON d.id = r.demo_id
		WHERE r.winner_team >= 0 AND r.restored = 0 AND r.recording = 1 AND r.freeze_ms IS NOT NULL AND r.winner_side IN (1, 2)` +
		strings.ReplaceAll(in, "demo_id", "r.demo_id"))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		r := &Round{}
		var game, winner int
		if err := rows.Scan(&r.Demo, &r.Seq, &game, &winner, &r.FreezeMs, &r.EndMs); err != nil {
			rows.Close()
			return nil, err
		}
		r.CS2, r.CTWon = game == 2, winner == CT
		rounds[key{r.Demo, r.Seq}] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = query(`SELECT rp.demo_id, rp.seq, rp.steam_id, rp.side, rp.equipment_value, COALESCE(rp.defuse_kit, 0),
		EXISTS (SELECT 1 FROM loadout_items l WHERE l.demo_id = rp.demo_id AND l.seq = rp.seq AND l.steam_id = rp.steam_id AND l.item = 'awp')
		FROM round_players rp WHERE 1 = 1` + strings.ReplaceAll(in, "demo_id", "rp.demo_id"))
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k key
		var p Player
		var equipment sql.NullInt64
		if err := rows.Scan(&k.demo, &k.seq, &p.SteamID, &p.Side, &equipment, &p.Kit, &p.AWP); err != nil {
			rows.Close()
			return nil, err
		}
		r := rounds[k]
		if r == nil {
			continue
		}
		if !equipment.Valid {
			bad[k] = true
		}
		p.Equipment = int(equipment.Int64)
		r.Players = append(r.Players, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = query(`SELECT demo_id, seq, n, time_ms, COALESCE(killer, 0), victim, COALESCE(assister, 0), flash_assist, weapon
		FROM kills WHERE 1 = 1` + in + ` ORDER BY demo_id, n`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k key
		var e Event
		var victim sql.NullInt64
		if err := rows.Scan(&k.demo, &k.seq, &e.N, &e.TimeMs, &e.Player, &victim, &e.Assister, &e.FlashAssist, &e.Weapon); err != nil {
			rows.Close()
			return nil, err
		}
		r := rounds[k]
		if r == nil {
			continue
		}
		if !victim.Valid {
			bad[k] = true
			continue
		}
		e.Kind, e.Victim = Kill, victim.Int64
		r.Events = append(r.Events, e)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	rows, err = query(`SELECT demo_id, seq, kind, time_ms, COALESCE(steam_id, 0) FROM bomb_events WHERE kind IN (1, 2)` + in + ` ORDER BY demo_id, seq, n`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var k key
		var kind int
		var e Event
		if err := rows.Scan(&k.demo, &k.seq, &kind, &e.TimeMs, &e.Player); err != nil {
			rows.Close()
			return nil, err
		}
		if r := rounds[k]; r != nil {
			e.Kind = Plant
			if kind == 2 {
				e.Kind = Defuse
			}
			r.Events = append(r.Events, e)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if load.Hits {
		rows, err = query(`SELECT demo_id, seq, time_ms, attacker, victim, health FROM hits
			WHERE attacker IS NOT NULL AND victim IS NOT NULL AND attacker_side != victim_side` + in + ` ORDER BY demo_id, seq, n`)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var k key
			var h Hit
			if err := rows.Scan(&k.demo, &k.seq, &h.TimeMs, &h.Attacker, &h.Victim, &h.Health); err != nil {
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
	}

	var out []*Round
	for k, r := range rounds {
		if bad[k] || !sides(r) {
			continue
		}
		sort.SliceStable(r.Events, func(i, j int) bool { return r.Events[i].TimeMs < r.Events[j].TimeMs })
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

// sides checks a round has one to five players a side, and marks it clean with exactly five.
func sides(r *Round) bool {
	n := map[int]int{}
	for _, p := range r.Players {
		n[p.Side]++
	}
	if n[CT] < 1 || n[CT] > 5 || n[T] < 1 || n[T] > 5 || n[CT]+n[T] != len(r.Players) {
		return false
	}
	r.Clean = n[CT] == 5 && n[T] == 5
	return true
}
