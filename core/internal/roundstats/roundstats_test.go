package roundstats

import (
	"sort"
	"testing"
)

// CT 1, 2, 3 against T 6, 7.
const (
	ct1, ct2, ct3 = 1, 2, 3
	t6, t7        = 6, 7
)

func at(id int64, side int, x float64) At { return At{SteamID: id, Side: side, Pos: vec{x, 0, 0}} }

func kill(n, ms int, killer, victim int64, ks, vs int, kx, vx float64, others ...At) Kill {
	return Kill{N: n, TimeMs: ms, Killer: killer, Victim: victim, KillerSide: ks, VictimSide: vs,
		KillerPos: &vec{kx, 0, 0}, VictimPos: &vec{vx, 0, 0}, Others: others}
}

func TestTrades(t *testing.T) {
	r := &Round{Kills: []Kill{
		// T 6 kills CT 1: CT 2 is near (500), CT 3 far (2000).
		kill(1, 10000, t6, ct1, 2, 1, 0, 100, at(ct2, 1, 500), at(ct3, 1, 2000), at(t7, 2, 50)),
		// CT 2 trades within 5 s.
		kill(2, 12000, ct2, t6, 1, 2, 500, 0, at(ct3, 1, 2000), at(t7, 2, 50)),
		// T 7 kills CT 2: only CT 3 alive, 2000 away; never traded.
		kill(3, 20000, t7, ct2, 2, 1, 0, 300, at(ct3, 1, 2000)),
	}}
	s := Compute(r, Default)
	if of(s, ct2).TradeKills != 1 {
		t.Errorf("CT 2 trade kills = %d, want 1", of(s, ct2).TradeKills)
	}
	if of(s, ct2).MissedTrades != 0 || of(s, ct3).MissedTrades != 0 {
		t.Errorf("missed trades: CT 2 %d, CT 3 %d; want none (traded, and too far)", of(s, ct2).MissedTrades, of(s, ct3).MissedTrades)
	}
	// CT 1's death was traded; CT 2's nobody could trade.
	if a, b := of(s, ct1), of(s, ct2); a.TradeDeathOpportunities != 1 || a.TradeDeathAttempts != 1 || b.TradeDeathOpportunities != 0 || b.TradeDeathAttempts != 0 {
		t.Errorf("traded deaths: CT 1 %d chances, %d tried, CT 2 %d, %d; want 1, 1, 0, 0", a.TradeDeathOpportunities, a.TradeDeathAttempts, b.TradeDeathOpportunities, b.TradeDeathAttempts)
	}
	if of(s, ct2).UntradeableDeaths != 1 || of(s, ct1).UntradeableDeaths != 0 {
		t.Errorf("untradeable: CT 2 %d, CT 1 %d; want 1 and 0", of(s, ct2).UntradeableDeaths, of(s, ct1).UntradeableDeaths)
	}
}

func TestMissedTradeAttempted(t *testing.T) {
	r := &Round{
		Kills: []Kill{
			kill(1, 10000, t6, ct1, 2, 1, 0, 100, at(ct2, 1, 600), at(ct3, 1, 900)),
			// CT 3 dies to the same killer: they went for it.
			kill(2, 11000, t6, ct3, 2, 1, 0, 900, at(ct2, 1, 600)),
		},
		Hits: []Hit{
			{TimeMs: 11000, Attacker: t6, Victim: ct3, AttackerSide: 2, VictimSide: 1, Health: 100, Damage: 110, Weapon: "ak47"},
		},
	}
	s := Compute(r, Default)
	// CT 1: CT 3 tried. CT 3: CT 2 was near and didn't.
	if a, b := of(s, ct1), of(s, ct3); a.TradeDeathOpportunities != 1 || a.TradeDeathAttempts != 1 || b.TradeDeathOpportunities != 1 || b.TradeDeathAttempts != 0 {
		t.Errorf("untraded deaths: CT 1 %d chances, %d tried, CT 3 %d, %d; want 1, 1, 1, 0", a.TradeDeathOpportunities, a.TradeDeathAttempts, b.TradeDeathOpportunities, b.TradeDeathAttempts)
	}
	if of(s, ct2).MissedTrades != 2 || of(s, ct2).MissedTradesAttempted != 0 {
		t.Errorf("CT 2: %d missed, %d attempted; want 2, 0", of(s, ct2).MissedTrades, of(s, ct2).MissedTradesAttempted)
	}
	if of(s, ct3).MissedTrades != 1 || of(s, ct3).MissedTradesAttempted != 1 {
		t.Errorf("CT 3: %d missed, %d attempted; want 1, 1", of(s, ct3).MissedTrades, of(s, ct3).MissedTradesAttempted)
	}
}

func TestFlashes(t *testing.T) {
	r := &Round{
		Kills: []Kill{
			kill(1, 10000, ct1, t6, 1, 2, 0, 100),  // T 6 blind from CT 2's flash
			kill(2, 10500, t7, ct3, 2, 1, 0, 100),  // CT 3 blind from CT 2's flash too
			kill(3, 20000, ct1, t7, 1, 2, 0, 1000), // T 7 flashed standing at 0, moved, died later
		},
		Flashes: []Flash{
			{TimeMs: 9000, DurationMs: 2000, Thrower: ct2, Victim: t6, ThrowerSide: 1, VictimSide: 2, VictimSpeed: 200},
			{TimeMs: 9000, DurationMs: 2000, Thrower: ct2, Victim: ct3, ThrowerSide: 1, VictimSide: 1, VictimSpeed: 0},
			{TimeMs: 17000, DurationMs: 1000, Thrower: ct3, Victim: t7, ThrowerSide: 1, VictimSide: 2, VictimSpeed: 10, VictimPos: vec{700, 0, 0}},
		},
	}
	s := Compute(r, Default)
	if of(s, ct2).FlashKills != 1 || of(s, ct2).TeamFlashDeaths != 1 {
		t.Errorf("CT 2: %d flash kills, %d team flash deaths; want 1, 1", of(s, ct2).FlashKills, of(s, ct2).TeamFlashDeaths)
	}
	if of(s, ct3).RepositionFlashes != 1 {
		t.Errorf("CT 3 repositioning flashes = %d, want 1", of(s, ct3).RepositionFlashes)
	}
	if of(s, ct2).UtilityAssists != 1 || of(s, ct3).UtilityAssists != 1 {
		t.Errorf("utility assists: CT 2 %d, CT 3 %d; want 1 each", of(s, ct2).UtilityAssists, of(s, ct3).UtilityAssists)
	}

	// The game's flash assist counts though the blindness was over, and only once when it wasn't.
	r.Flashes[0].DurationMs = 900
	r.Kills[0].FlashAssister = ct2
	if s := Compute(r, Default); of(s, ct2).FlashKills != 0 || of(s, ct2).UtilityAssists != 1 {
		t.Errorf("game's flash assist: %d flash kills, %d utility assists; want 0, 1", of(s, ct2).FlashKills, of(s, ct2).UtilityAssists)
	}
	r.Flashes[0].DurationMs = 2000
	if s := Compute(r, Default); of(s, ct2).UtilityAssists != 1 {
		t.Errorf("both: %d utility assists, want 1", of(s, ct2).UtilityAssists)
	}
	r.Kills[0].FlashAssister = 0

	// The flasher's own kill is a flash kill, not an assist.
	r.Kills[0].Killer = ct2
	if s := Compute(r, Default); of(s, ct2).FlashKills != 1 || of(s, ct2).UtilityAssists != 0 {
		t.Errorf("own kill: %d flash kills, %d utility assists; want 1, 0", of(s, ct2).FlashKills, of(s, ct2).UtilityAssists)
	}
}

func TestUtility(t *testing.T) {
	r := &Round{
		Kills: []Kill{
			{N: 1, TimeMs: 30000, Killer: ct1, Victim: t6, KillerSide: 1, VictimSide: 2, VictimGrenades: 2},
		},
		Hits: []Hit{
			{TimeMs: 10000, Attacker: ct2, Victim: t6, AttackerSide: 1, VictimSide: 2, Health: 40, Damage: 40, Weapon: "hegrenade"},
			{TimeMs: 20000, Attacker: ct3, Victim: t6, AttackerSide: 1, VictimSide: 2, Health: 12, Damage: 12, Weapon: "molotov"},
			// 48 left; a 30 damage body shot would have left 30 without the utility.
			{TimeMs: 25000, Attacker: ct1, Victim: t6, AttackerSide: 1, VictimSide: 2, Health: 18, Damage: 18, Weapon: "ak47"},
			{TimeMs: 30000, Attacker: ct1, Victim: t6, AttackerSide: 1, VictimSide: 2, Health: 30, Damage: 30, Weapon: "ak47"},
		},
	}
	s := Compute(r, Default)
	if of(s, ct2).HEDamage != 40 || of(s, ct3).FireDamage != 12 {
		t.Errorf("HE %d, fire %d; want 40, 12", of(s, ct2).HEDamage, of(s, ct3).FireDamage)
	}
	if of(s, ct2).UtilityKills != 1 || of(s, ct3).UtilityKills != 1 {
		t.Errorf("utility kills: CT 2 %d, CT 3 %d; want 1 each", of(s, ct2).UtilityKills, of(s, ct3).UtilityKills)
	}
	if of(s, t6).UnusedUtility != 2 {
		t.Errorf("unused = %d, want 2", of(s, t6).UnusedUtility)
	}

	// Teammates' kills are assists, once each even with a flash behind them too; one's own aren't.
	r.Flashes = []Flash{{TimeMs: 29000, DurationMs: 2000, Thrower: ct2, Victim: t6, ThrowerSide: 1, VictimSide: 2}}
	r.Hits = append(r.Hits, Hit{TimeMs: 5000, Attacker: ct1, Victim: t6, AttackerSide: 1, VictimSide: 2, Health: 1, Damage: 1, Weapon: "inferno"})
	sort.Slice(r.Hits, func(i, j int) bool { return r.Hits[i].TimeMs < r.Hits[j].TimeMs })
	s = Compute(r, Default)
	if of(s, ct1).UtilityAssists != 0 || of(s, ct2).UtilityAssists != 1 || of(s, ct3).UtilityAssists != 1 {
		t.Errorf("utility assists: CT 1 %d, CT 2 %d, CT 3 %d; want 0, 1, 1", of(s, ct1).UtilityAssists, of(s, ct2).UtilityAssists, of(s, ct3).UtilityAssists)
	}
	if of(s, ct1).UtilityKills != 1 {
		t.Errorf("CT 1's own utility kill = %d, want 1", of(s, ct1).UtilityKills)
	}

	// A headshot that would have killed anyway: no credit.
	r.Flashes = nil
	r.Hits[len(r.Hits)-1].Damage = 110
	if s := Compute(r, Default); of(s, ct2).UtilityKills != 0 || of(s, ct2).UtilityAssists != 0 {
		t.Errorf("utility kill credited for a one-shot")
	}
}

// of is a player's stats, zero when they have none.
func of(s map[int64]*Stats, id int64) Stats {
	if s[id] == nil {
		return Stats{}
	}
	return *s[id]
}
