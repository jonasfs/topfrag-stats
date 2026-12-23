package match

import (
	"math"
	"time"
)

// Aim stats: crosshair placement, crosshair height and time to damage, from the game's
// spotted flag. An encounter starts when the flag for an enemy turns on for a player after being
// off for aimGap or longer (or never on before), and ends aimHold after it turns off, when either
// dies, or at the round's end. It counts when, at its start, the player held a gun that isn't a
// scoped sniper and wasn't blind, the enemy was more than aimMinDist away, and the flag stayed on
// for aimMinSeen. The rules are the research probe's, which went with
// rank in every rank system.
const (
	aimGap     = 500 * time.Millisecond
	aimHold    = 250 * time.Millisecond
	aimMinSeen = 100 * time.Millisecond
	aimMinDist = 150.0
	aimMaxDist = 4000.0
	// AimMaxPlacement caps an encounter's placement; AimHeightWithin is the placement under which
	// its height counts; AimMaxTimeToDamage caps time to damage.
	AimMaxPlacement    = 90.0
	AimHeightWithin    = 45.0
	AimMaxTimeToDamage = 2 * time.Second
)

// aimScoped are the snipers left out: they hold far tighter angles.
var aimScoped = map[string]bool{"awp": true, "ssg08": true, "scar20": true, "g3sg1": true}

// AimView is a live player in one tick, for the aim stats: where they look from and to, what
// they hold, and which enemies the game says they've spotted.
type AimView struct {
	Player
	Eyes       Vector
	Yaw, Pitch float64 // degrees; pitch positive down, as the game's
	Weapon     string  // CS2 icon name of the active weapon, "" for none
	Blind      bool
	Spotted    []uint64 // SteamIDs of the enemies this player has spotted
}

// AimRecord is a counted encounter.
type AimRecord struct {
	Player, Enemy Player
	Weapon        string
	TimeInRound   time.Duration
	// Placement: the angle from the player's view to the enemy's eyes at the start, capped at
	// AimMaxPlacement. Height: its vertical part, NaN when the placement isn't under
	// AimHeightWithin.
	Placement, Height float64
	// TimeToDamage: to the player's first gun damage to the enemy in the encounter, capped at
	// AimMaxTimeToDamage; negative without damage.
	TimeToDamage time.Duration
}

type aimPair struct{ player, enemy uint64 }

type aimState struct {
	lastSeen time.Duration // -1: never spotted
	open     *aimOpen
}

type aimOpen struct {
	rec      AimRecord
	start    time.Duration // builder time
	dist     float64
	blind    bool
	lastSeen time.Duration
}

// AimFrame takes one live tick's views (no warmup or freeze time): it opens and closes encounters.
func (b *Builder) AimFrame(views []AimView) {
	r := b.cur
	if r == nil {
		return
	}
	if b.aim == nil {
		b.aim = map[aimPair]*aimState{}
	}
	byID := make(map[uint64]*AimView, len(views))
	for i := range views {
		if views[i].tracked() {
			byID[views[i].SteamID] = &views[i]
		}
	}
	for i := range views {
		a := &views[i]
		if !a.tracked() {
			continue
		}
		for _, id := range a.Spotted {
			e := byID[id]
			if e == nil || e.Side == a.Side {
				continue
			}
			to := Vector{e.Eyes.X - a.Eyes.X, e.Eyes.Y - a.Eyes.Y, e.Eyes.Z - a.Eyes.Z}
			dist := math.Sqrt(to.X*to.X + to.Y*to.Y + to.Z*to.Z)
			if dist > aimMaxDist {
				continue
			}
			k := aimPair{a.SteamID, e.SteamID}
			s := b.aim[k]
			if s == nil {
				s = &aimState{lastSeen: -1}
				b.aim[k] = s
			}
			if s.open == nil && (s.lastSeen < 0 || b.now-s.lastSeen > aimGap) {
				placement, height := aimAngles(a.Yaw, a.Pitch, to)
				s.open = &aimOpen{
					rec: AimRecord{Player: a.Player, Enemy: e.Player, Weapon: a.Weapon, TimeInRound: b.now - r.Start,
						Placement: placement, Height: height, TimeToDamage: -1},
					start: b.now, dist: dist, blind: a.Blind,
				}
			}
			s.lastSeen = b.now
			if s.open != nil {
				s.open.lastSeen = b.now
			}
		}
	}
	for _, s := range b.aim {
		if s.open != nil && b.now-s.lastSeen > aimHold {
			b.aimClose(s)
		}
	}
}

// aimAngles: the angle between a view (yaw, pitch in degrees, pitch positive down) and the
// direction to, capped at AimMaxPlacement, and its vertical part when under AimHeightWithin.
func aimAngles(yaw, pitch float64, to Vector) (placement, height float64) {
	y, p := yaw*math.Pi/180, pitch*math.Pi/180
	view := Vector{math.Cos(p) * math.Cos(y), math.Cos(p) * math.Sin(y), -math.Sin(p)}
	n := math.Sqrt(to.X*to.X + to.Y*to.Y + to.Z*to.Z)
	if n == 0 {
		return 0, 0
	}
	c := (view.X*to.X + view.Y*to.Y + view.Z*to.Z) / n
	placement = math.Min(math.Acos(math.Max(-1, math.Min(1, c)))*180/math.Pi, AimMaxPlacement)
	height = math.NaN()
	if placement < AimHeightWithin {
		elev := -math.Atan2(to.Z, math.Hypot(to.X, to.Y)) * 180 / math.Pi
		height = math.Abs(elev - pitch)
	}
	return placement, height
}

// aimDamage times the first gun damage of an open encounter.
func (b *Builder) aimDamage(attacker, victim Player, weapon string) {
	if MaxSpeed(weapon, false) == 0 { // not a gun
		return
	}
	if s := b.aim[aimPair{attacker.SteamID, victim.SteamID}]; s != nil && s.open != nil && s.open.rec.TimeToDamage < 0 {
		s.open.rec.TimeToDamage = min(b.now-s.open.start, AimMaxTimeToDamage)
	}
}

// aimDeath closes the encounters of a player who died, on both sides.
func (b *Builder) aimDeath(id uint64) {
	for k, s := range b.aim {
		if s.open != nil && (k.player == id || k.enemy == id) {
			b.aimClose(s)
		}
	}
}

// aimRoundEnd closes every encounter and forgets the round's sightings.
func (b *Builder) aimRoundEnd() {
	for _, s := range b.aim {
		if s.open != nil {
			b.aimClose(s)
		}
	}
	clear(b.aim)
}

// aimClose ends an encounter, keeping it in the round if it counts.
func (b *Builder) aimClose(s *aimState) {
	o := s.open
	s.open = nil
	r := b.cur
	if r == nil || !aimCounts(o) {
		return
	}
	r.Aims = append(r.Aims, o.rec)
}

func aimCounts(o *aimOpen) bool {
	w := o.rec.Weapon
	return MaxSpeed(w, false) > 0 && !aimScoped[w] && !o.blind && o.dist > aimMinDist && o.lastSeen-o.start >= aimMinSeen &&
		o.rec.Player.tracked() && o.rec.Enemy.tracked()
}
