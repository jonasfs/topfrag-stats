package match

import (
	"reflect"
	"testing"
)

// buyRound starts a round of the script and returns a helper that snapshots loadouts.
func (s *script) buyRound(roundsPlayed int) {
	s.tick()
	s.b.RoundStart(roundsPlayed, s.players(), 0, 0)
}

func (s *script) freezeEnd() { s.b.FreezeTimeEnd(s.players(), 0, 0) }

func (s *script) loadout(id uint64, money, spent int, armor bool, its ...Item) Loadout {
	return Loadout{Player: s.p(id), Money: money, Spent: spent, Armor: armor, Items: its}
}

func (s *script) snapshot(ls ...Loadout) {
	s.tick()
	s.b.Loadouts(ls)
}

func (s *script) economy(id uint64) *Economy {
	s.t.Helper()
	r := s.b.rounds[len(s.b.rounds)-1]
	for _, rp := range r.Players {
		if rp.SteamID == id {
			return rp.Economy
		}
	}
	s.t.Fatalf("player %d not in round %d", id, r.Number)
	return nil
}

func item(id, name string, buyer uint64) Item { return Item{ID: id, Name: name, Buyer: buyer} }

func TestEconomyLedger(t *testing.T) {
	s := newScript(t)
	glock1, glock2 := item("g1", "glock", 1), item("g2", "glock", 2)
	carriedAK := item("ak-old", "ak47", 2) // player 2's rifle from last round, now held by player 1
	s.buyRound(3)
	s.snapshot(s.loadout(1, 3000, 0, false, glock1, carriedAK), s.loadout(2, 4000, 0, false, glock2))

	// During freeze time: player 1 buys armor and a smoke, buys and sells a flash (refunds lower
	// spending); player 2 buys an AK for player 1, who drops the carried one.
	smoke, flash := item("s1", "smokegrenade", 1), item("f1", "flashbang", 1)
	ak := item("ak-new", "ak47", 2)
	s.snapshot(s.loadout(1, 1950, 1050, true, glock1, carriedAK, smoke, flash), s.loadout(2, 1300, 2700, false, glock2, ak))
	s.snapshot(s.loadout(1, 2150, 850, true, glock1, carriedAK, smoke), s.loadout(2, 1300, 2700, false, glock2, ak))
	s.snapshot(s.loadout(1, 2150, 850, true, glock1, smoke, ak), s.loadout(2, 1300, 2700, false, glock2, carriedAK))
	s.freezeEnd()

	// After freeze time: player 1 throws the smoke and gets a kill reward, which isn't starting money.
	s.b.GrenadeThrown(s.p(1), smoke)
	s.b.Kill(Kill{Killer: s.p(1), Victim: s.p(11), Weapon: "glock"})
	s.snapshot(s.loadout(1, 2450, 850, true, glock1, ak), s.loadout(2, 1300, 2700, false, glock2, carriedAK))
	s.b.BuyPeriodEnd()
	// Changes after the buy period don't count.
	s.snapshot(s.loadout(1, 0, 3000, true, glock1, ak, item("x", "awp", 1)))
	s.tick()
	s.b.RoundEnd(s.sideA, EndElimination)

	want1 := &Economy{MoneyAtStart: 3000, MoneySpent: 850, EquipmentValue: 200 + 2700 + 300 + 650,
		Primary: "ak47", Secondary: "glock", Armor: true, Grenades: []string{"smokegrenade"},
		Gifts: []Gift{{Name: "ak47", Buyer: 2, Count: 1}}}
	if got := s.economy(1); !reflect.DeepEqual(got, want1) {
		t.Errorf("player 1 economy = %+v, want %+v", got, want1)
	}
	want2 := &Economy{MoneyAtStart: 4000, MoneySpent: 2700, EquipmentValue: 200 + 2700, SpentOnTeammates: 2700,
		Primary: "ak47", Secondary: "glock"}
	if got := s.economy(2); !reflect.DeepEqual(got, want2) {
		t.Errorf("player 2 economy = %+v, want %+v", got, want2)
	}
}

func TestEconomyDeathAndDisconnect(t *testing.T) {
	s := newScript(t)
	awp, ak, m4 := item("awp", "awp", 1), item("ak", "ak47", 11), item("m4", "m4a1", 2)
	s.buyRound(5)
	s.snapshot(s.loadout(1, 5000, 0, false), s.loadout(2, 5000, 0, false), s.loadout(11, 5000, 0, false))
	s.snapshot(s.loadout(1, 250, 4750, false, awp), s.loadout(2, 1900, 3100, false, m4), s.loadout(11, 2300, 2700, false, ak))
	s.freezeEnd()

	// Player 1 dies during the buy period: keeps the AWP in their economy; player 2 picking it up
	// isn't spending on a teammate. Player 11 disconnects: spending stays, the AK counts as dropped,
	// and a teammate picking it up isn't spending on a teammate either.
	s.b.Kill(Kill{Killer: s.p(12), Victim: s.p(1), Weapon: "awp"})
	s.snapshot(s.loadout(1, 250, 4750, false), s.loadout(2, 1900, 3100, false, m4, awp))
	s.snapshot(s.loadout(1, 250, 4750, false), s.loadout(2, 1900, 3100, false, m4, awp), s.loadout(12, 5000, 0, false, ak))
	s.tick()
	s.b.RoundEnd(s.sideB, EndElimination) // before the buy period ends: closes it

	if got := s.economy(1); got.EquipmentValue != 4750 || got.Primary != "awp" || got.MoneySpent != 4750 {
		t.Errorf("dead player economy = %+v, want the AWP they died with", got)
	}
	if got := s.economy(2); got.SpentOnTeammates != 0 || got.EquipmentValue != 3100+4750 {
		t.Errorf("player 2 economy = %+v, want both rifles and nothing spent on teammates", got)
	}
	if got := s.economy(11); got.MoneySpent != 2700 || got.EquipmentValue != 0 || got.Primary != "" || got.SpentOnTeammates != 0 {
		t.Errorf("disconnected player economy = %+v, want spending kept and the AK dropped", got)
	}
}

func TestEconomyUnknownWithoutBuyPeriod(t *testing.T) {
	s := newScript(t)
	// The demo starts mid-round: no round start, so no buy period.
	s.b.SetRoundsPlayed(4)
	s.b.Loadouts([]Loadout{s.loadout(1, 100, 0, true, item("ak", "ak47", 1))})
	s.b.Kill(Kill{Killer: s.p(1), Victim: s.p(11), Weapon: "ak47"})
	s.tick()
	s.b.RoundEnd(s.sideA, EndElimination)
	if got := s.economy(1); got != nil {
		t.Errorf("economy = %+v, want none for a partially recorded round", got)
	}
}

func TestEconomyGiftCountedOnce(t *testing.T) {
	s := newScript(t)
	awp := item("awp", "awp", 1)
	s.buyRound(2)
	s.snapshot(s.loadout(1, 5000, 0, false), s.loadout(2, 0, 0, false), s.loadout(3, 0, 0, false))
	s.snapshot(s.loadout(1, 250, 4750, false, awp), s.loadout(2, 0, 0, false), s.loadout(3, 0, 0, false))
	// Player 1 drops the AWP to player 2, who dies with it; player 3 picks it up.
	s.snapshot(s.loadout(1, 250, 4750, false), s.loadout(2, 0, 0, false, awp), s.loadout(3, 0, 0, false))
	s.b.Kill(Kill{Killer: s.p(11), Victim: s.p(2), Weapon: "ak47"})
	s.snapshot(s.loadout(1, 250, 4750, false), s.loadout(2, 0, 0, false), s.loadout(3, 0, 0, false, awp))
	s.b.BuyPeriodEnd()
	s.tick()
	s.b.RoundEnd(s.sideA, EndElimination)
	if got := s.economy(1).SpentOnTeammates; got != 4750 {
		t.Errorf("spent on teammates = %d, want the AWP once (4750)", got)
	}
}

func TestEconomyGiftTakenByEnemy(t *testing.T) {
	s := newScript(t)
	ak := item("ak", "ak47", 1)
	s.buyRound(2)
	s.snapshot(s.loadout(1, 5000, 0, false), s.loadout(2, 0, 0, false), s.loadout(11, 0, 0, false))
	s.snapshot(s.loadout(1, 2300, 2700, false, ak), s.loadout(2, 0, 0, false), s.loadout(11, 0, 0, false))
	// Player 1 drops the AK to player 2, who dies in a rush; player 11 takes it.
	s.snapshot(s.loadout(1, 2300, 2700, false), s.loadout(2, 0, 0, false, ak), s.loadout(11, 0, 0, false))
	s.b.Kill(Kill{Killer: s.p(11), Victim: s.p(2), Weapon: "glock"})
	s.snapshot(s.loadout(1, 2300, 2700, false), s.loadout(2, 0, 0, false), s.loadout(11, 0, 0, false, ak))
	s.b.BuyPeriodEnd()
	s.tick()
	s.b.RoundEnd(s.sideB, EndElimination)
	if got := s.economy(1).SpentOnTeammates; got != 2700 {
		t.Errorf("spent on teammates = %d, want the AK (2700)", got)
	}
	if got := s.economy(11).Gifts; len(got) != 0 {
		t.Errorf("enemy's gifts = %+v, want none", got)
	}
	// Player 2 died with it, so it stays in their loadout.
	if got, want := s.economy(2).Gifts, []Gift{{Name: "ak47", Buyer: 1, Count: 1}}; !reflect.DeepEqual(got, want) {
		t.Errorf("teammate's gifts = %+v, want %+v", got, want)
	}
}

func TestBuyType(t *testing.T) {
	round := func(start, value int) *Round {
		r := &Round{}
		for i := range 5 {
			r.Players = append(r.Players, &RoundPlayer{SteamID: uint64(i + 1), Economy: &Economy{MoneyAtStart: start, EquipmentValue: value}})
		}
		r.Players = append(r.Players, &RoundPlayer{SteamID: 99, Team: 1}) // other team, no economy
		return r
	}
	for _, c := range []struct {
		start, value int
		halfStart    bool
		want         BuyType
	}{
		{800, 850, true, BuyPistol},
		{800, 850, false, BuyEco},    // not a half's first round
		{16000, 5500, true, BuyFull}, // overtime: sides swap, but it's no pistol round
		{3000, 1499, false, BuyEco},
		{3000, 1500, false, BuyForce},
		{5000, 3999, false, BuyForce},
		{5000, 4000, false, BuyFull},
	} {
		if got := buyType(round(c.start, c.value), 0, c.halfStart); got != c.want {
			t.Errorf("start %d, value %d, half start %v: got %v, want %v", c.start, c.value, c.halfStart, got, c.want)
		}
	}
	if got := buyType(round(800, 850), 1, true); got != BuyUnknown {
		t.Errorf("team without economy: got %v, want unknown", got)
	}
}

func TestEconomyFloorItems(t *testing.T) {
	s := newScript(t)
	glock := item("g", "glock", 1)
	s.buyRound(4)
	s.snapshot(s.loadout(1, 4000, 0, false, glock), s.loadout(2, 0, 0, false))
	// Buys an HE and drops it on the floor, buys another, then four grenades more than the limit
	// would allow: a smoke is bought and refunded.
	he1, he2 := item("he1", "hegrenade", 1), item("he2", "hegrenade", 1)
	smoke := item("s", "smokegrenade", 1)
	s.snapshot(s.loadout(1, 3700, 300, false, glock, he1), s.loadout(2, 0, 0, false))
	s.snapshot(s.loadout(1, 3700, 300, false, glock), s.loadout(2, 0, 0, false))
	s.snapshot(s.loadout(1, 3400, 600, false, glock, he2), s.loadout(2, 0, 0, false))
	s.snapshot(s.loadout(1, 3100, 900, false, glock, he2, smoke), s.loadout(2, 0, 0, false))
	s.snapshot(s.loadout(1, 3400, 600, false, glock, he2), s.loadout(2, 0, 0, false))
	// Two flashbangs are one item; dropping one splits it, and player 2 picks that one up.
	flashes := Item{ID: "f", Name: "flashbang", Buyer: 1, Count: 2}
	s.snapshot(s.loadout(1, 3000, 1000, false, glock, he2, flashes), s.loadout(2, 0, 0, false))
	flashes.Count = 1
	split := Item{ID: "f2", Name: "flashbang", Buyer: 1, Count: 1}
	s.snapshot(s.loadout(1, 3000, 1000, false, glock, he2, flashes), s.loadout(2, 0, 0, false))
	s.snapshot(s.loadout(1, 3000, 1000, false, glock, he2, flashes), s.loadout(2, 0, 0, false, split))
	s.b.BuyPeriodEnd()
	s.tick()
	s.b.RoundEnd(s.sideA, EndElimination)

	e := s.economy(1)
	want := []string{"flashbang", "hegrenade", "hegrenade"}
	if !reflect.DeepEqual(e.Grenades, want) || e.EquipmentValue != 200+300+300+200 || e.SpentOnTeammates != 200 {
		t.Errorf("economy = %+v; want grenades %v (one HE on the floor), value 1000, 200 spent on teammates", e, want)
	}
	if got := s.economy(2).Grenades; !reflect.DeepEqual(got, []string{"flashbang"}) {
		t.Errorf("player 2 grenades = %v, want the split flashbang", got)
	}
}

func TestEconomyFloorWeaponKeepsHeldOne(t *testing.T) {
	s := newScript(t)
	s.buyRound(4)
	s.snapshot(s.loadout(1, 5000, 0, false), s.loadout(2, 0, 0, false, item("ak", "ak47", 2)))
	// Buys a FAMAS, drops it, and takes a teammate's AK instead (bought last round, not a gift).
	famas := item("famas", "famas", 1)
	s.snapshot(s.loadout(1, 2950, 2050, false, famas), s.loadout(2, 0, 0, false, item("ak", "ak47", 2)))
	s.snapshot(s.loadout(1, 2950, 2050, false), s.loadout(2, 0, 0, false, item("ak", "ak47", 2)))
	s.snapshot(s.loadout(1, 2950, 2050, false, item("ak", "ak47", 2)), s.loadout(2, 0, 0, false))
	s.b.BuyPeriodEnd()
	s.tick()
	s.b.RoundEnd(s.sideA, EndElimination)
	if e := s.economy(1); e.Primary != "ak47" || e.EquipmentValue != 2700+2050 {
		t.Errorf("economy = %+v, want the AK in hand and the FAMAS on the floor counted in value", e)
	}
}
