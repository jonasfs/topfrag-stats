package weaponstats

import (
	"math"
	"testing"

	"topfrag.org/tfparser/core/internal/store"
)

const buyEco = 2

func near(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-9 {
		if got == nil {
			t.Errorf("%s = nil; want %v", name, want)
			return
		}
		t.Errorf("%s = %v; want %v", name, *got, want)
	}
}

// TestEcoKillsEarnNothingExtra: the user's case. An AWPer whose many kills come against
// ecos is exactly as expected when the library does the same against ecos.
func TestEcoKillsEarnNothingExtra(t *testing.T) {
	library := []store.GunBucket{
		{Weapon: "awp", EnemyBuy: buyEco, Rounds: 100, Kills: 100, Damage: 10000},
		{Weapon: "awp", EnemyBuy: buyFull, Rounds: 100, Kills: 50, Damage: 6000},
	}
	farmer := []store.GunBucket{
		{Weapon: "awp", EnemyBuy: buyEco, Rounds: 30, Kills: 30, Damage: 3000},
		{Weapon: "awp", EnemyBuy: buyFull, Rounds: 10, Kills: 5, Damage: 600},
	}
	g := Compute(farmer, library)[0]
	near(t, "kills per round", g.KillsPerRound.Value, 35.0/40)
	near(t, "expected", g.KillsPerRound.Expected, (30*1.0+10*0.5)/40)
	near(t, "vs expected", g.KillsPerRound.VsExpected(), 0)
	near(t, "rating", g.Rating(), 0)
	near(t, "vs full buys", g.KillsPerRound.Full, 0.5)
	near(t, "library vs full buys", g.KillsPerRound.FullExpected, 0.5)
	if g.Rounds != 40 || g.FullRounds != 10 || g.KillsPerRound.FullN != 10 {
		t.Errorf("rounds %d, full %d, full n %d; want 40, 10, 10", g.Rounds, g.FullRounds, g.KillsPerRound.FullN)
	}

	// The same kills spread over full buys: well above expected.
	good := []store.GunBucket{{Weapon: "awp", EnemyBuy: buyFull, Rounds: 40, Kills: 35, Damage: 3600}}
	near(t, "full-buy AWPer vs expected", Compute(good, library)[0].KillsPerRound.VsExpected(), 35.0/40/0.5-1)
}

// TestMissingBuckets: a buy the library hasn't seen uses its rate over every buy; a gun it hasn't
// seen has no expectation; a rate without a denominator is nil.
func TestMissingBuckets(t *testing.T) {
	library := []store.GunBucket{{Weapon: "ak47", EnemyBuy: buyFull, Rounds: 10, Kills: 8}}
	player := []store.GunBucket{
		{Weapon: "ak47", EnemyBuy: 0, Rounds: 2, Kills: 1},
		{Weapon: "negev", EnemyBuy: buyFull, Rounds: 1},
		{Weapon: "ak47", EnemyBuy: buyFull, Rounds: 1},
	}
	guns := Compute(player, library)
	if len(guns) != 2 || guns[0].Weapon != "ak47" {
		t.Fatalf("guns = %+v", guns)
	}
	near(t, "ak47 expected", guns[0].KillsPerRound.Expected, 0.8)
	if guns[0].HeadshotRate.Value == nil || guns[0].Accuracy.Value != nil {
		t.Errorf("headshot rate %v (1 kill), accuracy %v (no shots)", guns[0].HeadshotRate.Value, guns[0].Accuracy.Value)
	}
	if guns[1].KillsPerRound.Expected != nil || guns[1].Rating() != nil {
		t.Errorf("negev without a library: expected %v", guns[1].KillsPerRound.Expected)
	}
}
