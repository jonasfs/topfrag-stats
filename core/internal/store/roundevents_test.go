package store

import "testing"

func TestRoundEvents(t *testing.T) {
	const me, foe, foe2, mate = 1, 2, 3, 4
	flashes := []eventFlash{
		{timeMs: 1000, thrower: me, victim: foe, ms: 4000, throwerSide: 1, victimSide: 2},
		{timeMs: 1000, thrower: me, victim: foe2, ms: 2000, throwerSide: 1, victimSide: 2},
		{timeMs: 1000, thrower: me, victim: mate, ms: 1500, throwerSide: 1, victimSide: 1},
		{timeMs: 1000, thrower: me, victim: me, ms: 400, throwerSide: 1, victimSide: 1}, // hardly
	}
	hit := func(at, by, on int64, dmg, after int, weapon string) eventHit {
		return eventHit{timeMs: at, attacker: by, victim: on, attackerSide: 1, victimSide: 2, health: dmg, healthAfter: after, group: 2, weapon: weapon}
	}
	hits := []eventHit{
		hit(500, me, foe, 1, 99, "flashbang"), // the can itself
		hit(2000, me, foe, 30, 69, "ak47"),
		hit(2100, me, foe, 69, 0, "ak47"),
		hit(2500, me, foe2, 40, 60, "ak47"),
		hit(2600, me, foe2, 20, 40, "ak47"),
		hit(9000, me, foe2, 10, 30, "ak47"), // another fight
	}
	shots := []Shot{
		{TimeMs: 1950, SteamID: me, Weapon: "ak47", Crouched: true},
		{TimeMs: 2450, SteamID: me, Weapon: "ak47"},
		{TimeMs: 5000, SteamID: me, Weapon: "ak47"},
	}
	kills := []KillRow{{TimeMs: 2100, Killer: me, Victim: foe, Weapon: "ak47"}}
	es := roundEvents(kills, hits, flashes, shots)
	if len(es) != 4 {
		t.Fatalf("%d events: %+v", len(es), es)
	}
	kill, dmg, later, flash := es[0], es[1], es[2], es[3]
	if kill.Kind != EventKill || kill.Hits != 2 || kill.Damage != 99 || kill.HealthBefore != 99 || kill.Opening == nil || !kill.Opening.Crouched {
		t.Errorf("kill: %+v", kill)
	}
	if b := kill.TargetBlind; b == nil || *b != (BlindFrom{Thrower: me, BeforeMs: 1100, BlindMs: 4000}) || kill.PlayerBlind != nil {
		t.Errorf("kill's flashes: %+v %+v", kill.TargetBlind, kill.PlayerBlind)
	}
	if dmg.Kind != EventDamage || dmg.TimeMs != 2500 || dmg.Hits != 2 || dmg.Damage != 60 || dmg.HealthAfter != 40 || dmg.TargetBlind == nil || dmg.Opening.Crouched {
		t.Errorf("damage: %+v", dmg)
	}
	if later.Damage != 10 || later.TargetBlind != nil || later.Opening != nil {
		t.Errorf("later damage: %+v", later)
	}
	if flash.Kind != EventFlash || len(flash.Blinded) != 3 || !flash.Blinded[2].Teammate || flash.Blinded[0].Teammate {
		t.Errorf("flash: %+v", flash)
	}
}
