// Package weaponstats turns a player's per-gun numbers into rates set against the library's:
// how good someone is with a gun, with the enemy's buy taken into account. Kills on an enemy eco
// are compared with what everyone does against ecos, so farming them earns nothing extra.
package weaponstats

import (
	"sort"

	"topfrag.org/tfparser/core/internal/store"
)

// buyFull is tfparser.v1.BuyType's BUY_TYPE_FULL.
const buyFull = 4

// Stat is one rate for one gun.
type Stat struct {
	// Value is the player's rate over every enemy buy; nil without a denominator (no rounds,
	// shots or kills).
	Value *float64
	// Expected is the library's rate for the same gun, weighted by the player's own mix of enemy
	// buys: what an average player would have done in the same rounds. nil when the library has
	// nothing for the gun.
	Expected *float64
	// Full and FullExpected are the same, against full buys only.
	Full, FullExpected *float64
	// N and FullN are the player's denominators (rounds, shots, kills or first shots): the sample
	// behind Value and Full.
	N, FullN int
}

// VsExpected is Value against Expected: +0.12 for 12% above what's expected. nil when either is
// missing or Expected is 0.
func (s Stat) VsExpected() *float64 {
	if s.Value == nil || s.Expected == nil || *s.Expected == 0 {
		return nil
	}
	v := *s.Value / *s.Expected - 1
	return &v
}

// Gun is one gun's stats for a player.
type Gun struct {
	Weapon string // CS2 icon name
	// Rounds the player had the gun or fired it; FullRounds against an enemy full buy.
	Rounds, FullRounds int
	Kills              int
	KillsPerRound      Stat
	DamagePerRound     Stat
	Accuracy           Stat // shots that hit an enemy ÷ shots
	HeadshotRate       Stat // headshot kills ÷ kills
	OpeningKills       Stat // per round
	OpeningDeaths      Stat // with the gun in hand, per round
	DeathsPerRound     Stat // with the gun in hand
	Stopping           Stat // accurate first shots ÷ first shots with an enemy in view
	SwingPerRound      Stat // round swing in the gun's rounds
}

// Rating is the gun's headline: damage per round against what's expected, +0.12 for 12% above.
// Damage is the steadiest of the rates on few rounds, and counts every gun's work the same way.
func (g Gun) Rating() *float64 { return g.DamagePerRound.VsExpected() }

// rate is a stat's numerator and denominator in a bucket.
type rate func(b store.GunBucket) (num, den float64)

var rates = []struct {
	stat func(*Gun) *Stat
	rate rate
}{
	{func(g *Gun) *Stat { return &g.KillsPerRound }, func(b store.GunBucket) (float64, float64) { return float64(b.Kills), float64(b.Rounds) }},
	{func(g *Gun) *Stat { return &g.DamagePerRound }, func(b store.GunBucket) (float64, float64) { return float64(b.Damage), float64(b.Rounds) }},
	{func(g *Gun) *Stat { return &g.Accuracy }, func(b store.GunBucket) (float64, float64) { return float64(b.HitShots), float64(b.Shots) }},
	{func(g *Gun) *Stat { return &g.HeadshotRate }, func(b store.GunBucket) (float64, float64) {
		return float64(b.HeadshotKills), float64(b.Kills)
	}},
	{func(g *Gun) *Stat { return &g.OpeningKills }, func(b store.GunBucket) (float64, float64) {
		return float64(b.OpeningKills), float64(b.Rounds)
	}},
	{func(g *Gun) *Stat { return &g.OpeningDeaths }, func(b store.GunBucket) (float64, float64) {
		return float64(b.OpeningDeaths), float64(b.Rounds)
	}},
	{func(g *Gun) *Stat { return &g.DeathsPerRound }, func(b store.GunBucket) (float64, float64) { return float64(b.Deaths), float64(b.Rounds) }},
	{func(g *Gun) *Stat { return &g.Stopping }, func(b store.GunBucket) (float64, float64) {
		return float64(b.AccurateFirstShots), float64(b.FirstShots)
	}},
	{func(g *Gun) *Stat { return &g.SwingPerRound }, func(b store.GunBucket) (float64, float64) { return b.SwingSum, float64(b.SwingRounds) }},
}

// Compute sets the player's buckets against the library's: player from store.GunStats with the
// player's filter, library from the same without a perspective. Guns come most rounds first.
func Compute(player, library []store.GunBucket) []Gun {
	byGun := func(bs []store.GunBucket) map[string][]store.GunBucket {
		m := map[string][]store.GunBucket{}
		for _, b := range bs {
			m[b.Weapon] = append(m[b.Weapon], b)
		}
		return m
	}
	mine, lib := byGun(player), byGun(library)
	var out []Gun
	for weapon, bs := range mine {
		g := Gun{Weapon: weapon}
		for _, b := range bs {
			g.Rounds += b.Rounds
			g.Kills += b.Kills
			if b.EnemyBuy == buyFull {
				g.FullRounds += b.Rounds
			}
		}
		for _, r := range rates {
			*r.stat(&g) = stat(bs, lib[weapon], r.rate)
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Rounds != out[j].Rounds {
			return out[i].Rounds > out[j].Rounds
		}
		return out[i].Weapon < out[j].Weapon
	})
	return out
}

// stat computes one rate of a gun. The library's rate against each enemy buy is weighted by the
// player's denominator against it; a buy the library has no denominator for uses the library's
// rate over every buy.
func stat(mine, lib []store.GunBucket, r rate) Stat {
	var s Stat
	libRate := map[int32]float64{}
	var libNum, libDen float64
	for _, b := range lib {
		n, d := r(b)
		libNum, libDen = libNum+n, libDen+d
		if d > 0 {
			libRate[b.EnemyBuy] = n / d
		}
	}
	if libDen == 0 {
		lib = nil
	}
	var num, den, exp, fullNum, fullDen float64
	for _, b := range mine {
		n, d := r(b)
		num, den = num+n, den+d
		lr, ok := libRate[b.EnemyBuy]
		if !ok && libDen > 0 {
			lr = libNum / libDen
		}
		exp += d * lr
		if b.EnemyBuy == buyFull {
			fullNum, fullDen = fullNum+n, fullDen+d
		}
	}
	s.N, s.FullN = int(den), int(fullDen)
	if den > 0 {
		s.Value = ptr(num / den)
		if lib != nil {
			s.Expected = ptr(exp / den)
		}
	}
	if fullDen > 0 {
		s.Full = ptr(fullNum / fullDen)
		if lr, ok := libRate[buyFull]; ok {
			s.FullExpected = ptr(lr)
		}
	}
	return s
}

func ptr(v float64) *float64 { return &v }
