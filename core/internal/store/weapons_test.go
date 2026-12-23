package store

import (
	"context"
	"testing"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// TestGunStats: a player's gun rounds come from the loadout or from firing; kills, damage, hits,
// first shots and deaths in hand go to the gun, by the enemy's buy. Parses before 8 don't count.
func TestGunStats(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	res := testResult(8, "alice")
	res.Kills[1].VictimWeapon = "glock" // Carol died holding a glock she had neither bought nor fired
	// Bob bought an AWP and kept his USP-S: the spare pistol isn't one of his gun rounds.
	res.Rounds[1].Players[1].Economy = &tfparserv1.Economy{PrimaryWeapon: "awp", SecondaryWeapon: "usp_silencer"}
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	if err := st.SaveParse(ctx, id, res); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, id); err != nil {
		t.Fatal(err)
	}

	got, err := st.GunStats(ctx, MatchFilter{Perspective: alice})
	if err != nil {
		t.Fatal(err)
	}
	const pistol = 1
	want := []GunBucket{
		{Weapon: "deagle", EnemyBuy: pistol, Rounds: 1, Shots: 1},
		{Weapon: "glock", EnemyBuy: pistol, Rounds: 1, Kills: 1, Damage: 100, Shots: 7, HitShots: 1, FirstShots: 1, AccurateFirstShots: 1},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v; want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("got %+v\nwant %+v", got[i], want[i])
		}
	}

	// The library: everyone's rounds. Carol's glock counts: she died holding it (a pickup).
	lib, err := st.GunStats(ctx, MatchFilter{})
	libGlock := want[1]
	libGlock.Rounds, libGlock.Deaths = 2, 1
	awp := GunBucket{Weapon: "awp", EnemyBuy: pistol, Rounds: 1}
	if err != nil || len(lib) != 3 || lib[0] != awp || lib[2] != libGlock {
		t.Errorf("library = %+v, %v; want awp %+v, glock %+v", lib, err, awp, libGlock)
	}

	// An older parse has no gun shots: left out.
	if err := st.SaveParse(ctx, id, testResult(7, "alice")); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GunStats(ctx, MatchFilter{Perspective: alice}); err != nil || len(got) != 0 {
		t.Errorf("parser 7: %+v, %v", got, err)
	}
}

// TestGunTotals: the Weapons tab sums gun_totals. Swing saved after the parse reaches them,
// and demos without totals (parsed) are left out until TotalGuns fills them.
func TestGunTotals(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	if err := st.SaveParse(ctx, id, testResult(8, "alice")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, id); err != nil {
		t.Fatal(err)
	}
	mine := MatchFilter{Perspective: alice}
	glock := func() GunBucket {
		t.Helper()
		got, err := st.GunStats(ctx, mine)
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range got {
			if b.Weapon == "glock" {
				return b
			}
		}
		t.Fatalf("no glock in %+v", got)
		return GunBucket{}
	}
	if g := glock(); g.SwingRounds != 0 {
		t.Errorf("before swing: %+v", g)
	}

	pending, err := st.SwingPending(ctx, 1)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending = %v, %v", pending, err)
	}
	var seq int
	if err := st.read.QueryRow(`SELECT seq FROM kills WHERE demo_id = ? AND killer = ?`, id, int64(alice)).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSwing(ctx, 1, pending[0], []RoundSwing{{Seq: seq, Players: map[int64]float64{alice: 0.25}}}); err != nil {
		t.Fatal(err)
	}
	want := glock()
	if want.SwingRounds != 1 || want.SwingSum != 0.25 {
		t.Errorf("after swing: %+v; want swing 0.25 over 1 round", want)
	}

	// As if parsed before gun totals: no totals yet.
	if _, err := st.write.Exec(`DELETE FROM gun_totals; UPDATE demos SET guns_totaled = 0`); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GunStats(ctx, mine); err != nil || len(got) != 0 {
		t.Errorf("without totals: %+v, %v; want none", got, err)
	}
	if n, err := st.GunStatsLeftOut(ctx, mine); err != nil || n != 1 {
		t.Errorf("left out without totals = %d, %v; want 1", n, err)
	}
	if n, err := st.TotalGuns(ctx); err != nil || n != 1 {
		t.Fatalf("TotalGuns = %d, %v; want 1", n, err)
	}
	if g := glock(); g != want {
		t.Errorf("after TotalGuns: %+v; want %+v", g, want)
	}
	if n, err := st.GunStatsLeftOut(ctx, mine); err != nil || n != 0 {
		t.Errorf("left out after TotalGuns = %d, %v; want 0", n, err)
	}
	if n, err := st.TotalGuns(ctx); err != nil || n != 0 {
		t.Errorf("TotalGuns again = %d, %v; want 0", n, err)
	}
}
