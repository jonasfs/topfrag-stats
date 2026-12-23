package store

import (
	"context"
	"math"
	"slices"
)

// Aim is the aim stats' medians over encounters, each with how many encounters it's over;
// NaN without any. Placement and height in degrees, time to damage in milliseconds.
type Aim struct {
	Encounters, HeightEncounters, DamageEncounters int
	Placement, Height, TimeToDamage                float64
}

// aimGroups computes Aim per group over from/where (with demos d and demo_players p), grouped by
// group (an integer: an index, as fundamentals' groups, or a SteamID). Encounters of restored rounds don't count.
func (s *Store) aimGroups(ctx context.Context, from, where, group string, args []any) (map[int64]Aim, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+group+`, a.placement, a.height, a.ttd_ms FROM `+from+`
		JOIN aim_encounters a ON a.demo_id = d.id AND a.steam_id = p.steam_id
		JOIN rounds r ON r.demo_id = a.demo_id AND r.seq = a.seq AND r.restored = 0
		WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type values struct{ placement, height, ttd []float64 }
	got := map[int64]*values{}
	for rows.Next() {
		var g, placement int64
		var height, ttd *int64
		if err := rows.Scan(&g, &placement, &height, &ttd); err != nil {
			return nil, err
		}
		v := got[g]
		if v == nil {
			v = &values{}
			got[g] = v
		}
		v.placement = append(v.placement, float64(placement)/100)
		if height != nil {
			v.height = append(v.height, float64(*height)/100)
		}
		if ttd != nil {
			v.ttd = append(v.ttd, float64(*ttd))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := map[int64]Aim{}
	for g, v := range got {
		out[g] = Aim{
			Encounters: len(v.placement), Placement: median(v.placement),
			HeightEncounters: len(v.height), Height: median(v.height),
			DamageEncounters: len(v.ttd), TimeToDamage: median(v.ttd),
		}
	}
	return out, nil
}

// PlayerAim is f.Perspective's aim stats over the matches f selects.
func (s *Store) PlayerAim(ctx context.Context, f MatchFilter) (Aim, error) {
	f.Demos = DemosAvailable
	from, where, args := f.query()
	got, err := s.aimGroups(ctx, from, where, "0", args)
	if err != nil {
		return noAim(), err
	}
	if a, ok := got[0]; ok {
		return a, nil
	}
	return noAim(), nil
}

// MatchAim is each player's aim stats in one demo's rounds in part.
func (s *Store) MatchAim(ctx context.Context, demoID int64, part Part) (map[int64]Aim, error) {
	return s.aimGroups(ctx, `demos d JOIN demo_players p ON p.demo_id = d.id`, `d.id = ? AND EXISTS (SELECT 1 FROM round_players rp
		WHERE rp.demo_id = a.demo_id AND rp.seq = a.seq AND rp.steam_id = a.steam_id AND `+partOf+`)`, `p.steam_id`, part.args(demoID))
}

func noAim() Aim { return Aim{Placement: math.NaN(), Height: math.NaN(), TimeToDamage: math.NaN()} }

// median of v (sorted in place); NaN when empty.
func median(v []float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	slices.Sort(v)
	n := len(v)
	if n%2 == 1 {
		return v[n/2]
	}
	return (v[n/2-1] + v[n/2]) / 2
}
