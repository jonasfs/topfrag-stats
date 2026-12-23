package match

import "sort"

// Item is a piece of equipment a player holds, identified across rounds for as long as it exists.
type Item struct {
	ID   string
	Name string // CS2 icon name, see ItemName
	// The player who bought it (the game's original owner); 0 when unknown, e.g. in old CSGO demos.
	Buyer uint64
	// How many: a second flashbang is the same item with a count of 2. 0 means 1.
	Count int
}

func (it Item) count() int { return max(it.Count, 1) }

// floorID marks bought items nobody held when the buy period ended (see buyPeriod.purchased).
const floorID = "floor"

// Loadout is a player's economy as the game reports it at one moment.
type Loadout struct {
	Player Player
	Money  int
	// Spent this round, net of refunds.
	Spent                    int
	Items                    []Item
	Armor, Helmet, DefuseKit bool
}

// Economy is a player's buy for one round.
type Economy struct {
	MoneyAtStart   int
	MoneySpent     int
	EquipmentValue int
	// Part of MoneySpent: items a teammate took while the buyer was alive and connected.
	SpentOnTeammates int
	Primary          string
	Secondary        string
	Armor, Helmet    bool
	DefuseKit        bool
	Grenades         []string
	// Items in this loadout that a teammate bought.
	Gifts []Gift
}

// Gift is an item, or units of a grenade, in a player's loadout bought by a teammate.
type Gift struct {
	Name  string
	Buyer uint64
	Count int
}

// buyPeriod is the ledger of the round being bought, from round start until the buy period ends.
// The game reports each player's money, spending and loadout; the ledger adds what those
// counters lose: grenades thrown before the buy period ends, and who bought what for whom.
type buyPeriod struct {
	// Freeze time is running: no kill rewards yet, so money plus spending is the starting money.
	frozen bool
	// Items held when the round started: never bought this round.
	carried map[string]bool
	start   map[uint64]int
	last    map[uint64]Loadout
	// Players in the latest snapshot; anyone missing has left (disconnect, spectator).
	present map[uint64]bool
	dead    map[uint64]bool
	thrown  map[uint64][]Item
	// Items bought this round: they appeared in the buyer's hands while the buyer's spending rose.
	// CSGO's original owner is whoever first bought an item, possibly rounds ago, and items carried
	// over may only show up a few ticks after the round starts, so neither alone proves a purchase.
	bought map[string]bool
	// batch counts snapshots; spentRose and spentFell are the batches in which each player's
	// spending last rose (a purchase) or fell (a refund).
	batch     int
	spent     map[uint64]int
	spentRose map[uint64]int
	spentFell map[uint64]int
	// Units of each item a player bought this round, by name, and how many of their own new items
	// they held in the latest snapshot. Counted in units, not items: dropping one of two flashbangs
	// splits the item in two. Bought units nobody holds when the buy period ends are on the floor,
	// e.g. dropped to get around the grenade limit, and stay in the buyer's loadout.
	purchased map[uint64]map[string]int
	ownUnits  map[uint64]map[string]int
	// Who bought each item a teammate took, decided the first time someone other than the buyer
	// holds it; 0 when it doesn't count, e.g. picked up from a dead or disconnected buyer.
	gifts map[string]uint64
}

// Loadouts reports every player's loadout. Adapters call it right after RoundStart (which fixes the
// items carried over) and then on every tick until the buy period ends; other calls are ignored.
func (b *Builder) Loadouts(ls []Loadout) {
	bp := b.buy
	if bp == nil {
		return
	}
	first := bp.carried == nil
	if first {
		bp.carried = map[string]bool{}
	}
	bp.batch++
	present := map[uint64]bool{}
	for _, l := range ls {
		id := l.Player.SteamID
		if !l.Player.tracked() {
			continue
		}
		present[id] = true
		if first {
			for _, it := range l.Items {
				bp.carried[it.ID] = true
			}
		}
		if bp.dead[id] {
			continue // keeps what they had when they died
		}
		if _, ok := bp.start[id]; !ok || bp.frozen {
			bp.start[id] = l.Money + l.Spent
		}
		if prev, ok := bp.spent[id]; ok && l.Spent > prev {
			bp.spentRose[id] = bp.batch
		} else if ok && l.Spent < prev {
			bp.spentFell[id] = bp.batch
		}
		bp.spent[id] = l.Spent
		bp.countPurchases(id, l)
		for _, it := range l.Items {
			if it.Buyer == id && !bp.carried[it.ID] {
				if rose, ok := bp.spentRose[id]; ok && bp.batch-rose <= 2 {
					bp.bought[it.ID] = true
				}
			}
		}
		for _, it := range l.Items {
			// Bought this round: seen bought, or split from a bought flashbang stack.
			thisRound := !bp.carried[it.ID] && (bp.bought[it.ID] || bp.purchased[it.Buyer][it.Name] > 0)
			if _, decided := bp.gifts[it.ID]; decided || !thisRound || it.Buyer == id {
				continue
			}
			buyer, known := bp.last[it.Buyer]
			if known && bp.present[it.Buyer] && !bp.dead[it.Buyer] && buyer.Player.Side == l.Player.Side {
				bp.gifts[it.ID] = it.Buyer
			} else {
				bp.gifts[it.ID] = 0
			}
		}
		bp.last[id] = l
	}
	bp.present = present
}

// GrenadeThrown records a grenade thrown during the buy period: it stays in the thrower's loadout.
func (b *Builder) GrenadeThrown(thrower Player, it Item) {
	if b.buy != nil && thrower.tracked() {
		bp := b.buy
		bp.thrown[thrower.SteamID] = append(bp.thrown[thrower.SteamID], it)
	}
}

// BuyPeriodEnd closes the ledger: each player's economy is their last loadout. A round that ends
// first closes it too.
func (b *Builder) BuyPeriodEnd() {
	bp := b.buy
	if bp == nil || b.cur == nil {
		return
	}
	b.buy = nil

	held := map[uint64][]Item{}
	econ := map[uint64]*Economy{}
	for id, l := range bp.last {
		e := &Economy{MoneyAtStart: bp.start[id], MoneySpent: l.Spent}
		if bp.present[id] || bp.dead[id] {
			held[id] = append(held[id], l.Items...)
			e.Armor, e.Helmet, e.DefuseKit = l.Armor, l.Helmet, l.DefuseKit
		}
		// Otherwise they left during the buy period: what they held counts as dropped.
		// Snapshots are taken after each tick's throws, so a thrown grenade is never in one.
		for _, it := range bp.thrown[id] {
			it.Count = 1
			held[id] = append(held[id], it)
		}
		if bp.present[id] || bp.dead[id] {
			for name, n := range bp.onFloor(id) {
				held[id] = append(held[id], Item{ID: floorID, Name: name, Buyer: id, Count: n})
			}
		}
		e.EquipmentValue = value(held[id], e.Armor, e.Helmet, e.DefuseKit)
		for _, it := range held[id] {
			switch items[it.Name].slot {
			// Two weapons in a slot happen for a tick while swapping one for another on the floor:
			// show the more valuable one.
			// A weapon on the floor only fills an empty slot: the one in hand is what they play with.
			case slotPrimary:
				if it.ID != floorID || e.Primary == "" {
					e.Primary = better(e.Primary, it.Name)
				}
			case slotSecondary:
				if it.ID != floorID || e.Secondary == "" {
					e.Secondary = better(e.Secondary, it.Name)
				}
			case slotGrenade:
				for range it.count() {
					e.Grenades = append(e.Grenades, it.Name)
				}
			}
		}
		sort.Strings(e.Grenades)
		econ[id] = e
	}
	// Once per item: a teammate can die holding a gift (keeping it) and another player pick it
	// up, possibly an enemy. The gift is listed under one holder on the buyer's side: alive over
	// dead, then the lowest SteamID, so the result doesn't depend on map order.
	holder := map[string]uint64{}
	for id, its := range held {
		for _, it := range its {
			buyer := bp.gifts[it.ID]
			if buyer == 0 || buyer == id || econ[buyer] == nil {
				continue
			}
			if _, counted := holder[it.ID]; !counted {
				holder[it.ID] = 0
				econ[buyer].SpentOnTeammates += items[it.Name].price
			}
			if !shown(econ[id], it) || bp.last[id].Player.Side != bp.last[buyer].Player.Side {
				continue
			}
			if cur := holder[it.ID]; cur == 0 || bp.dead[cur] && !bp.dead[id] || bp.dead[cur] == bp.dead[id] && id < cur {
				holder[it.ID] = id
			}
		}
	}
	for id, its := range held {
		e := econ[id]
		for _, it := range its {
			if holder[it.ID] == id {
				e.Gifts = append(e.Gifts, Gift{Name: it.Name, Buyer: bp.gifts[it.ID], Count: it.count()})
				holder[it.ID] = 0 // an item listed twice in one loadout counts once
			}
		}
		sort.Slice(e.Gifts, func(i, j int) bool {
			if e.Gifts[i].Name != e.Gifts[j].Name {
				return e.Gifts[i].Name < e.Gifts[j].Name
			}
			return e.Gifts[i].Buyer < e.Gifts[j].Buyer
		})
	}
	for id, e := range econ {
		b.roundPlayer(b.cur, bp.last[id].Player).Economy = e
	}
}

// shown reports whether a held item is part of the economy shown, not a weapon that lost its slot.
func shown(e *Economy, it Item) bool {
	switch items[it.Name].slot {
	case slotPrimary:
		return it.Name == e.Primary
	case slotSecondary:
		return it.Name == e.Secondary
	}
	return items[it.Name].slot == slotGrenade
}

func newBuyPeriod() *buyPeriod {
	return &buyPeriod{
		frozen:    true,
		start:     map[uint64]int{},
		last:      map[uint64]Loadout{},
		present:   map[uint64]bool{},
		dead:      map[uint64]bool{},
		thrown:    map[uint64][]Item{},
		gifts:     map[string]uint64{},
		bought:    map[string]bool{},
		spent:     map[uint64]int{},
		spentRose: map[uint64]int{},
		spentFell: map[uint64]int{},
		purchased: map[uint64]map[string]int{},
		ownUnits:  map[uint64]map[string]int{},
	}
}

// value prices a loadout. The game's own equipment value can't be used: it keeps a thrown grenade's
// price but not always that of a grenade picked up afterwards, so it drifts from the ledger.
func value(held []Item, armor, helmet, kit bool) int {
	v := 0
	for _, it := range held {
		v += items[it.Name].price * it.count()
	}
	switch {
	case armor && helmet:
		v += 1000
	case armor:
		v += 650
	}
	if kit {
		v += 400
	}
	return v
}

type BuyType int

const (
	BuyUnknown BuyType = iota
	BuyPistol
	BuyEco
	BuyForce
	BuyFull
)

// buyType classifies a team's buy by its average equipment value per player: under $1,500 is
// an eco, under $4,000 a force buy, otherwise a full buy. A half's first round is a pistol round when
// the team starts with pistol-round money ($1,000 or less on average).
func buyType(r *Round, team int, halfStart bool) BuyType {
	players, value, start := 0, 0, 0
	for _, rp := range r.Players {
		if rp.Team == team && rp.Economy != nil {
			players++
			value += rp.Economy.EquipmentValue
			start += rp.Economy.MoneyAtStart
		}
	}
	switch {
	case players == 0:
		return BuyUnknown
	case halfStart && start <= 1000*players:
		return BuyPistol
	case value < 1500*players:
		return BuyEco
	case value < 4000*players:
		return BuyForce
	}
	return BuyFull
}

// better picks the more valuable item, by name on equal prices, so the choice doesn't depend on
// the order items were reported in.
func better(current, candidate string) string {
	pc, pn := items[current].price, items[candidate].price
	if current == "" || pn > pc || (pn == pc && candidate < current) {
		return candidate
	}
	return current
}

// countPurchases updates a player's bought units from one snapshot: their own new items gaining
// units while their spending rises are purchases, losing units while it falls are refunds; other
// changes are drops, throws or pickups.
func (bp *buyPeriod) countPurchases(id uint64, l Loadout) {
	cur := map[string]int{}
	for _, it := range l.Items {
		if it.Buyer == id && !bp.carried[it.ID] {
			cur[it.Name] += it.count()
		}
	}
	prev := bp.ownUnits[id]
	if bp.purchased[id] == nil {
		bp.purchased[id] = map[string]int{}
	}
	recent := func(batches map[uint64]int) bool {
		b, ok := batches[id]
		return ok && bp.batch-b <= 2
	}
	for name := range union(cur, prev) {
		switch d := cur[name] - prev[name]; {
		case d > 0 && recent(bp.spentRose):
			bp.purchased[id][name] += d
		case d < 0 && recent(bp.spentFell):
			bp.purchased[id][name] = max(0, bp.purchased[id][name]+d)
		}
	}
	bp.ownUnits[id] = cur
}

// onFloor returns, by name, units buyer bought this round that nobody holds or threw.
func (bp *buyPeriod) onFloor(buyer uint64) map[string]int {
	floor := map[string]int{}
	for name, n := range bp.purchased[buyer] {
		floor[name] = n
	}
	for _, l := range bp.last {
		for _, it := range l.Items {
			if it.Buyer == buyer && !bp.carried[it.ID] {
				floor[it.Name] -= it.count()
			}
		}
	}
	for _, its := range bp.thrown {
		for _, it := range its {
			if it.Buyer == buyer && !bp.carried[it.ID] {
				floor[it.Name]--
			}
		}
	}
	for name, n := range floor {
		if n <= 0 {
			delete(floor, name)
		}
	}
	return floor
}

func union(a, b map[string]int) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}
