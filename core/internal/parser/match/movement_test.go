package match

import (
	"testing"
	"time"
)

func TestCounterStrafe(t *testing.T) {
	// AK-47: max 215, good below 73.1.
	ak := func(speed float64) Shot { return Shot{Weapon: "ak47", Speed: speed, OnGround: true, EnemyInView: true} }
	with := func(s Shot, f func(*Shot)) Shot { f(&s); return s }
	for _, c := range []struct {
		name          string
		shot          Shot
		good, counted bool
	}{
		{"standing", ak(0), true, true},
		{"just below the window", ak(73), true, true},
		{"just above it", ak(74), false, true},
		{"running", ak(215), false, true},
		{"in the air", with(ak(0), func(s *Shot) { s.OnGround = false }), false, true},
		{"no enemy in view", with(ak(0), func(s *Shot) { s.EnemyInView = false }), false, false},
		{"fully crouched", with(ak(200), func(s *Shot) { s.Crouched = true }), false, false},
		{"speed unknown", ak(-1), false, false},
		{"a teleport", ak(5000), false, false},
		{"scoped AUG: max 150", Shot{Weapon: "aug", Speed: 60, OnGround: true, Scoped: true, EnemyInView: true}, false, true},
		{"unscoped AUG: max 220", Shot{Weapon: "aug", Speed: 60, OnGround: true, EnemyInView: true}, true, true},
		{"not a rifle", Shot{Weapon: "glock", Speed: 0, OnGround: true, EnemyInView: true}, false, false},
		{"a sniper", Shot{Weapon: "awp", Speed: 0, OnGround: true, EnemyInView: true}, false, false},
	} {
		good, counted := CounterStrafe(c.shot)
		if good != c.good || counted != c.counted {
			t.Errorf("%s: good %v, counted %v; want %v, %v", c.name, good, counted, c.good, c.counted)
		}
	}
}

// TestShots: counted shots and bad ones go into the totals; bots and uncounted shots don't.
func TestShots(t *testing.T) {
	b := NewBuilder()
	a := Player{SteamID: 1, Name: "a", Side: SideCT}
	bot := Player{Name: "bot", Side: SideT}
	b.RoundStart(0, []Player{a, bot}, 0, 0)
	shot := func(speed float64, inView bool) Shot {
		return Shot{Weapon: "ak47", Speed: speed, OnGround: true, EnemyInView: inView}
	}
	b.Shot(a, shot(0, true))     // good
	b.Shot(a, shot(215, true))   // bad
	b.Shot(a, shot(215, false))  // nobody in view: not counted
	b.Shot(bot, shot(215, true)) // a bot
	b.Shot(a, Shot{Weapon: "knife", OnGround: true, EnemyInView: true})
	b.Shot(a, Shot{Weapon: "awp", Scoped: true})
	b.RoundEnd(SideCT, EndElimination)
	res := b.Finish()
	// Parser 8: every gun shot counts for accuracy, knives don't.
	for _, rp := range res.Rounds[0].Players {
		if rp.SteamID == 1 && (len(rp.GunShots) != 2 || rp.GunShots["ak47"] != 3 || rp.GunShots["awp"] != 1) {
			t.Errorf("gun shots %v; want 3 ak47, 1 awp", rp.GunShots)
		}
	}
	found := false
	for _, p := range res.Players {
		if p.SteamID != 1 {
			continue
		}
		found = true
		if p.Totals.Shots != 2 || p.Totals.BadShots != 1 {
			t.Errorf("totals: %d shots, %d bad; want 2, 1", p.Totals.Shots, p.Totals.BadShots)
		}
	}
	if !found {
		t.Errorf("player 1 missing: %+v", res.Players)
	}
}

func TestRecoilReset(t *testing.T) {
	for _, c := range []struct {
		recoil float64
		want   bool
	}{{0, true}, {1e-6, true}, {0.0147, true}, {0.6, false}, {1, false}, {-1, false}} {
		if got := RecoilReset(c.recoil); got != c.want {
			t.Errorf("RecoilReset(%v) = %v, want %v", c.recoil, got, c.want)
		}
	}
}

// TestFirstShots: guns' first shots are recorded with their time in the round; other shots, other
// items and bots' aren't.
func TestFirstShots(t *testing.T) {
	b := NewBuilder()
	a := Player{SteamID: 1, Name: "a", Side: SideCT}
	bot := Player{Name: "bot", Side: SideT}
	b.SetTime(10 * time.Second)
	b.RoundStart(0, []Player{a, bot}, 0, 0)
	b.SetTime(30 * time.Second)
	b.Shot(a, Shot{Weapon: "glock", Speed: 20, OnGround: true, Reset: true})
	b.Shot(a, Shot{Weapon: "glock", Speed: 20, OnGround: true})                 // the spray's second bullet
	b.Shot(a, Shot{Weapon: "hegrenade", Speed: 0, OnGround: true, Reset: true}) // not a gun
	b.Shot(a, Shot{Weapon: "knife", Speed: 0, OnGround: true, Reset: true})
	b.Shot(bot, Shot{Weapon: "ak47", Speed: 0, OnGround: true, Reset: true})
	b.RoundEnd(SideCT, EndElimination)
	res := b.Finish()
	shots := res.Rounds[0].Shots
	if len(shots) != 1 || shots[0].Weapon != "glock" || shots[0].TimeInRound != 20*time.Second || shots[0].Shooter.SteamID != 1 {
		t.Errorf("shots = %+v; want a's first glock shot at 20 s", shots)
	}
	if MaxSpeed("aug", true) != 150 || MaxSpeed("aug", false) != 220 || MaxSpeed("knife", false) != 0 {
		t.Errorf("max speeds: scoped AUG %v, AUG %v, knife %v", MaxSpeed("aug", true), MaxSpeed("aug", false), MaxSpeed("knife", false))
	}
}

func TestSpeedTrace(t *testing.T) {
	a := Player{SteamID: 1, Name: "a", Side: SideCT}
	tick := time.Second / 64
	run := func(track bool) *Round {
		b := NewBuilder()
		b.TrackSpeeds = track
		b.SetTime(10 * time.Second)
		b.RoundStart(0, []Player{a}, 0, 0)
		at := func(n int, speed float64) {
			b.SetTime(10*time.Second + time.Duration(n)*tick)
			b.Speed(a, speed)
		}
		at(64, 100)  // 1 s: slot 32
		at(65, 120)  // the same slot: the last known speed wins
		at(66, -1)   // slot 33 unknown
		at(68, 230)  // slot 34
		at(69, -1)   // the same slot: unknown doesn't replace it
		at(72, 5000) // slot 36, a teleport; slot 35 has no sample
		at(74, 260.4)
		b.Speed(Player{Name: "bot"}, 50)
		b.RoundEnd(SideCT, EndElimination)
		return b.Finish().Rounds[0]
	}
	if r := run(false); r.Speeds != nil {
		t.Errorf("speeds tracked without TrackSpeeds: %+v", r.Speeds)
	}
	r := run(true)
	tr := r.Speeds[1]
	if len(r.Speeds) != 1 || tr == nil {
		t.Fatalf("traces = %+v; want a's only", r.Speeds)
	}
	want := []byte{120, SpeedUnknown, 230, SpeedUnknown, SpeedUnknown, 254}
	if tr.First != 32 || string(tr.Samples) != string(want) {
		t.Errorf("trace from slot %d: %v; want from 32: %v", tr.First, tr.Samples, want)
	}
}
