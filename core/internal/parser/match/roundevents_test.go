package match

import (
	"testing"
	"time"
)

// TestRoundEvents: freeze time's end, every hit (the world's too) and the bomb, timed from the
// round's start.
func TestRoundEvents(t *testing.T) {
	s := newScript(t)
	s.tick()
	s.b.RoundStart(0, s.players(), 0, 0)
	s.tick() // freeze time: 1 s
	s.b.FreezeTimeEnd(s.players(), 0, 0)
	a, b := s.teamA, s.teamB
	s.tick()
	s.b.Hurt(Hit{Attacker: s.p(b[0]), Victim: s.p(a[0]), Health: 27, Armor: 3, HealthAfter: 73, HitGroup: 2, Weapon: "ak47"})
	s.b.Hurt(Hit{Victim: s.p(b[1]), Health: 12, HealthAfter: 88, Weapon: "world"}) // a fall
	s.b.Throw(Throw{Thrower: s.p(a[1]), Grenade: "flashbang"})
	s.b.FlashEvent(Flash{Thrower: s.p(a[1]), Victim: s.p(b[2]), Duration: 2 * time.Second, Angle: 120, VictimSpeed: -1})
	s.tick()
	s.b.Bomb(BombPlanted, s.p(b[0]), "B")
	s.b.FreezeTimeEnd(s.players(), 0, 0) // a second report doesn't move it
	s.tick()
	s.b.Bomb(BombExploded, Player{}, "B")
	s.b.RoundEnd(s.sideB, EndBombExploded)

	r := s.b.Finish().Rounds[0]
	if !r.HasFreezeEnd || r.FreezeEnd != time.Second {
		t.Errorf("freeze end %v (%v), want 1s", r.FreezeEnd, r.HasFreezeEnd)
	}
	if len(r.Hits) != 2 || r.Hits[0].TimeInRound != 2*time.Second || r.Hits[0].Health != 27 || r.Hits[0].Attacker.SteamID != b[0] ||
		r.Hits[1].Attacker.tracked() || r.Hits[1].HealthAfter != 88 {
		t.Errorf("hits: %+v", r.Hits)
	}
	if len(r.Bomb) != 2 || r.Bomb[0].Kind != BombPlanted || r.Bomb[0].Player.SteamID != b[0] || r.Bomb[0].Site != "B" ||
		r.Bomb[0].TimeInRound != 3*time.Second || r.Bomb[1].Kind != BombExploded || r.Bomb[1].TimeInRound != 4*time.Second {
		t.Errorf("bomb: %+v", r.Bomb)
	}
	// A flash behind the victim is still recorded (it may have forced them to move); the
	// scoreboard's Flashed rules don't apply to it.
	if len(r.Throws) != 1 || r.Throws[0].Grenade != "flashbang" || len(r.Flashes) != 1 || r.Flashes[0].Angle != 120 ||
		r.Flashes[0].TimeInRound != 2*time.Second {
		t.Errorf("throws %+v, flashes %+v", r.Throws, r.Flashes)
	}
	// Damage only counts what the hits from enemies dealt: the scoreboard is unchanged.
	if got := s.player(s.b.Finish(), b[0]).Totals.Damage; got != 0 {
		t.Errorf("Hurt alone changed the scoreboard's damage: %d", got)
	}
}
