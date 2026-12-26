package store

import (
	"context"
	"database/sql"
	"sort"
)

// A round's events, for its event feed: the kills with how they came about, damage that didn't
// kill, flashes that blinded somebody, and the bomb. Put together from what the parser stored.

// EventKind is what happened, as tfparser.v1.RoundEvent.Kind.
type EventKind int

const (
	EventKill EventKind = iota + 1
	EventDamage
	EventFlash
	EventBombPlanted
	EventBombDefused
	EventBombExploded
)

const (
	// hitGapMs: hits on the same player with the same weapon this close together are one event.
	hitGapMs = 3000
	// openingMs: how long before the last hit the gun's opening shot may be.
	openingMs = 3000
	// blindMinMs: shorter flashes are a glance at the corner of the eye.
	blindMinMs = 1000
	// blindAfterMs: a flash that wore off this recently is still worth telling.
	blindAfterMs = 1000
)

// Blinded is a player a flash blinded.
type Blinded struct {
	SteamID, Ms int64
	Teammate    bool
}

// BlindFrom is the flash that had blinded a player: how long before, and for how long.
type BlindFrom struct {
	Thrower, BeforeMs, BlindMs int64
}

// RoundEvent is one line of the feed. Players are 0 for bots, the world or nobody.
type RoundEvent struct {
	Kind           EventKind
	TimeMs         int64
	Player, Target int64
	Weapon         string
	// Kill is the kill's index in RoundDetail.Kills.
	Kill int
	// The hits the event is made of, the damage they did, and the target's health before and after.
	Hits, Damage, HealthBefore, HealthAfter int
	HitGroups                               []int
	Teammate                                bool
	// The gun's opening shot: a spray's first bullet, or a tap.
	Opening *Shot
	// TargetBlind and PlayerBlind: a flash that had them blind, or until just before.
	TargetBlind, PlayerBlind *BlindFrom
	Blinded                  []Blinded
	Site                     string
}

type eventHit struct {
	timeMs, attacker, victim int64
	attackerSide, victimSide int
	health, healthAfter      int
	group                    int
	weapon                   string
}

type eventFlash struct {
	timeMs, thrower, victim, ms int64
	throwerSide, victimSide     int
}

// RoundEvents lists what happened in a round, in order.
func (s *Store) RoundEvents(ctx context.Context, demoID int64, r *RoundDetail) ([]RoundEvent, error) {
	each := func(query string, scan func(*sql.Rows) error) error {
		rows, err := s.read.QueryContext(ctx, query, demoID, r.Seq)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	var hits []eventHit
	if err := each(`SELECT time_ms, attacker, COALESCE(victim, 0), attacker_side, victim_side, health, health_after, hit_group, weapon
		FROM hits WHERE demo_id = ? AND seq = ? AND attacker IS NOT NULL ORDER BY n`, func(rows *sql.Rows) error {
		var h eventHit
		err := rows.Scan(&h.timeMs, &h.attacker, &h.victim, &h.attackerSide, &h.victimSide, &h.health, &h.healthAfter, &h.group, &h.weapon)
		hits = append(hits, h)
		return err
	}); err != nil {
		return nil, err
	}
	var flashes []eventFlash
	if err := each(`SELECT time_ms, COALESCE(thrower, 0), COALESCE(victim, 0), duration_ms, thrower_side, victim_side
		FROM flashes WHERE demo_id = ? AND seq = ? ORDER BY n`, func(rows *sql.Rows) error {
		var f eventFlash
		err := rows.Scan(&f.timeMs, &f.thrower, &f.victim, &f.ms, &f.throwerSide, &f.victimSide)
		flashes = append(flashes, f)
		return err
	}); err != nil {
		return nil, err
	}
	shots, err := s.RoundShots(ctx, demoID, int(r.Seq))
	if err != nil {
		return nil, err
	}
	events := roundEvents(r.Kills, hits, flashes, shots)
	if err := each(`SELECT kind, time_ms, COALESCE(steam_id, 0), site FROM bomb_events WHERE demo_id = ? AND seq = ? ORDER BY n`, func(rows *sql.Rows) error {
		var kind int
		var e RoundEvent
		err := rows.Scan(&kind, &e.TimeMs, &e.Player, &e.Site)
		if kind >= 1 && kind <= 3 {
			e.Kind = EventBombPlanted + EventKind(kind-1)
			events = append(events, e)
		}
		return err
	}); err != nil {
		return nil, err
	}
	sort.SliceStable(events, func(i, j int) bool { return events[i].TimeMs < events[j].TimeMs })
	return events, nil
}

func roundEvents(kills []KillRow, hits []eventHit, flashes []eventFlash, shots []Shot) []RoundEvent {
	blind := func(id, at int64) *BlindFrom {
		var best *BlindFrom
		var until int64
		for _, f := range flashes {
			end := f.timeMs + f.ms
			if id == 0 || f.victim != id || f.ms < blindMinMs || at < f.timeMs || at > end+blindAfterMs || best != nil && end <= until {
				continue
			}
			best, until = &BlindFrom{Thrower: f.thrower, BeforeMs: at - f.timeMs, BlindMs: f.ms}, end
		}
		return best
	}
	opening := func(id int64, weapon string, at int64) *Shot {
		var last *Shot
		for i, sh := range shots {
			if sh.SteamID == id && sh.Weapon == weapon && sh.TimeMs <= at && sh.TimeMs >= at-openingMs {
				last = &shots[i]
			}
		}
		return last
	}

	// Hits in groups: the same two players and weapon, without a long break.
	type key struct {
		attacker, victim int64
		weapon           string
	}
	type group struct {
		event        RoundEvent
		last         int64
		killed, mate bool
	}
	var groups []*group
	open := map[key]*group{}
	for _, h := range hits {
		switch h.weapon {
		case "flashbang", "smokegrenade", "decoy": // bumped by the can
			continue
		}
		k := key{h.attacker, h.victim, h.weapon}
		g := open[k]
		if g == nil || h.timeMs-g.last > hitGapMs || g.killed {
			g = &group{mate: h.attackerSide == h.victimSide}
			g.event = RoundEvent{Kind: EventDamage, TimeMs: h.timeMs, Player: h.attacker, Target: h.victim, Weapon: h.weapon,
				HealthBefore: h.healthAfter + h.health, Teammate: g.mate && h.attacker != h.victim}
			open[k] = g
			groups = append(groups, g)
		}
		g.last, g.killed = h.timeMs, h.healthAfter <= 0
		g.event.Hits++
		g.event.Damage += h.health
		g.event.HealthAfter = h.healthAfter
		g.event.HitGroups = append(g.event.HitGroups, h.group)
	}

	var events []RoundEvent
	used := map[*group]bool{}
	for i, k := range kills {
		e := RoundEvent{Player: k.Killer, Target: k.Victim}
		for _, g := range groups {
			if g.killed && !used[g] && g.event.Player == k.Killer && g.event.Target == k.Victim && abs(g.last-k.TimeMs) <= 100 {
				used[g] = true
				e = g.event
				break
			}
		}
		e.Kind, e.Kill, e.TimeMs, e.Weapon = EventKill, i, k.TimeMs, k.Weapon
		e.Opening = opening(k.Killer, k.Weapon, k.TimeMs)
		e.TargetBlind = blind(k.Victim, k.TimeMs)
		if k.Killer != k.Victim {
			e.PlayerBlind = blind(k.Killer, k.TimeMs)
		}
		events = append(events, e)
	}
	for _, g := range groups {
		if used[g] {
			continue
		}
		e := g.event
		e.Opening = opening(e.Player, e.Weapon, g.last)
		e.TargetBlind = blind(e.Target, g.last)
		if e.Player != e.Target {
			e.PlayerBlind = blind(e.Player, g.last)
		}
		events = append(events, e)
	}

	// A flashbang blinds everybody at once.
	type bang struct{ at, thrower int64 }
	at := map[bang]int{}
	for _, f := range flashes {
		if f.ms < blindMinMs {
			continue
		}
		b := bang{f.timeMs, f.thrower}
		i, ok := at[b]
		if !ok {
			i = len(events)
			at[b] = i
			events = append(events, RoundEvent{Kind: EventFlash, TimeMs: f.timeMs, Player: f.thrower, Weapon: "flashbang"})
		}
		events[i].Blinded = append(events[i].Blinded, Blinded{SteamID: f.victim, Ms: f.ms, Teammate: f.throwerSide == f.victimSide})
	}
	for i := range events {
		b := events[i].Blinded
		sort.SliceStable(b, func(i, j int) bool { return !b[i].Teammate && b[j].Teammate }) // enemies first
	}
	return events
}

func abs(v int64) int64 {
	if v < 0 {
		return -v
	}
	return v
}
