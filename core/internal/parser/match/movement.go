package match

import (
	"math"
	"time"
)

// Counter-strafing, by Leetify's published rule: of a player's rifle shots fired with an enemy in
// view and not fully crouched, the share fired slow enough to be accurate. A shot is good on the ground below 34% of the weapon's max
// speed, where the game's movement inaccuracy starts (the crouch-walk factor); a shot in the air is
// bad. Our speeds were checked against Leetify's numbers for the same match: 3.2 points apart on
// average.
const (
	accurateBelow = 0.34
	// maxGroundSpeed: a measured speed above it is a teleport or a respawn, not movement.
	maxGroundSpeed = 300
)

// gunSpeeds is every gun's max player speed, unscoped and scoped (the R8's second value is its
// alternate fire), from CS2's scripts/weapons.vdata (m_flMaxSpeed). The game's
// movement inaccuracy starts at 34% of it for every gun.
var gunSpeeds = map[string][2]float64{
	// Rifles
	"ak47": {215, 215}, "m4a1": {225, 225}, "m4a1_silencer": {225, 225}, "galilar": {215, 215},
	"famas": {220, 220}, "aug": {220, 150}, "sg556": {210, 150},
	// Snipers
	"awp": {200, 100}, "ssg08": {230, 230}, "scar20": {215, 120}, "g3sg1": {215, 120},
	// Pistols
	"glock": {240, 240}, "hkp2000": {240, 240}, "usp_silencer": {240, 240}, "elite": {240, 240},
	"p250": {240, 240}, "tec9": {240, 240}, "fiveseven": {240, 240}, "cz75a": {240, 240},
	"deagle": {230, 230}, "revolver": {180, 220},
	// SMGs
	"mac10": {240, 240}, "mp9": {240, 240}, "mp7": {220, 220}, "mp5sd": {235, 220}, "ump45": {230, 230},
	"p90": {230, 230}, "bizon": {240, 240},
	// Heavy
	"nova": {220, 220}, "xm1014": {215, 215}, "sawedoff": {210, 210}, "mag7": {225, 225},
	"m249": {195, 195}, "negev": {150, 150},
}

// counterStrafeRifles are the guns counter-strafing counts. Only rifles count, as in Leetify's rule:
// moving makes them 13 to 28 times less accurate than standing, while most SMGs and pistols lose
// little (a MAC-10 almost nothing). Snipers, shotguns and machine guns have their own rules.
var counterStrafeRifles = map[string]bool{
	"ak47": true, "m4a1": true, "m4a1_silencer": true, "galilar": true, "famas": true, "aug": true, "sg556": true,
}

// MaxSpeed is a gun's max player speed with the scope as given, or 0 for what isn't a gun.
func MaxSpeed(weapon string, scoped bool) float64 {
	s := gunSpeeds[weapon]
	if scoped {
		return s[1]
	}
	return s[0]
}

// Shot is one shot as the counter-strafing rule sees it.
type Shot struct {
	Weapon string // CS2 icon name
	// The shooter's horizontal speed when firing, in units per second; negative when unknown.
	Speed                      float64
	OnGround, Crouched, Scoped bool
	EnemyInView                bool // the shooter has spotted an enemy who is alive
	// Reset: the weapon's recoil had fully recovered, so this is the first shot of a spray or a tap
	// (the round's movement chart, parser 7).
	Reset bool
}

// CounterStrafe says whether a shot counts for counter-strafing and, if so, whether it was good.
func CounterStrafe(s Shot) (good, counted bool) {
	if !counterStrafeRifles[s.Weapon] || !s.EnemyInView || s.Crouched {
		return false, false
	}
	if !s.OnGround {
		return false, true
	}
	if s.Speed < 0 || s.Speed > maxGroundSpeed {
		return false, false
	}
	return s.Speed < MaxSpeed(s.Weapon, s.Scoped)*accurateBelow, true
}

// Shot records a shot for counter-strafing (see CounterStrafe), a gun's first shots for the
// round's movement chart, and every gun's shots for accuracy (parser 8).
func (b *Builder) Shot(shooter Player, s Shot) {
	r := b.eventRound()
	if !shooter.tracked() || shooter.Side == SideNone {
		return
	}
	gun := MaxSpeed(s.Weapon, false) > 0
	if s.Reset && gun {
		r.Shots = append(r.Shots, ShotRecord{Shot: s, Shooter: shooter, TimeInRound: b.now - r.Start})
	}
	if gun {
		rp := b.roundPlayer(r, shooter)
		if rp.GunShots == nil {
			rp.GunShots = map[string]int{}
		}
		rp.GunShots[s.Weapon]++
	}
	good, ok := CounterStrafe(s)
	if !ok {
		return
	}
	rp := b.roundPlayer(r, shooter)
	rp.Shots++
	if !good {
		rp.BadShots++
	}
}

// ShotRecord is a gun's first shot after its recoil reset (parser 7).
type ShotRecord struct {
	Shot
	Shooter     Player
	TimeInRound time.Duration
}

// recoilReset is the recoil index below which a weapon's recoil has recovered: the game decays it
// to 0 (a few millionths in practice) once the gun's recovery time has passed; a burst fired
// sooner starts from a fraction like 0.6.
const recoilReset = 0.1

// RecoilReset says whether a shot fired with the weapon's recoil index at recoil, as of the tick
// before the shot, is a first shot.
func RecoilReset(recoil float64) bool { return recoil >= 0 && recoil < recoilReset }

// SpeedRate is how many speed samples a second a SpeedTrace keeps.
const SpeedRate = 32

// SpeedUnknown marks a sample without a speed (a missing tick, a teleport, or no sample in time).
const SpeedUnknown = 255

// SpeedTrace is a player's horizontal speed through a round, SpeedRate samples a second.
type SpeedTrace struct {
	// First is the first sample's slot: its time in the round is First / SpeedRate seconds.
	First int
	// Samples are speeds in units per second, rounded and capped at 254, or SpeedUnknown.
	Samples []byte
}

// Speed records a player's speed in units per second (negative when unknown) at the current time,
// when the builder tracks speeds. The last known speed reported within a sample's slot is kept.
func (b *Builder) Speed(p Player, speed float64) {
	r := b.cur
	if !b.TrackSpeeds || r == nil || !p.tracked() {
		return
	}
	slot := int((b.now - r.Start) * SpeedRate / time.Second)
	if slot < 0 {
		return
	}
	if r.Speeds == nil {
		r.Speeds = map[uint64]*SpeedTrace{}
	}
	t := r.Speeds[p.SteamID]
	if t == nil {
		t = &SpeedTrace{First: slot}
		r.Speeds[p.SteamID] = t
	}
	i := slot - t.First
	if i < 0 {
		return
	}
	for len(t.Samples) <= i {
		t.Samples = append(t.Samples, SpeedUnknown)
	}
	v := byte(SpeedUnknown)
	if speed >= 0 && speed <= maxGroundSpeed {
		v = byte(min(math.Round(speed), SpeedUnknown-1))
	}
	if v != SpeedUnknown || t.Samples[i] == SpeedUnknown {
		t.Samples[i] = v
	}
}
