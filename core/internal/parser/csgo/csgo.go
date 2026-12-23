// Package csgo reads CSGO (Source 1) demos with demoinfocs v3 and feeds the match builder.
// It only translates events; all stats rules live in the builder.
package csgo

import (
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/golang/geo/r3"
	dem "github.com/markus-wa/demoinfocs-golang/v3/pkg/demoinfocs"
	"github.com/markus-wa/demoinfocs-golang/v3/pkg/demoinfocs/common"
	"github.com/markus-wa/demoinfocs-golang/v3/pkg/demoinfocs/events"
	st "github.com/markus-wa/demoinfocs-golang/v3/pkg/demoinfocs/sendtables"

	"topfrag.org/tfparser/core/internal/parser/match"
)

// Read parses the demo into b, storing each frame's tick in tick for progress reports.
func Read(r io.Reader, b *match.Builder, tick *atomic.Int32) error {
	p := dem.NewParser(r)
	defer p.Close()

	header, err := p.ParseHeader()
	if err != nil {
		return err
	}
	b.Map = header.MapName
	b.ServerName = header.ServerName
	b.ClientName = header.ClientName

	roundOpen := false
	// The buy period runs from round start until mp_buytime after freeze time; buyEnd is 0
	// until freeze time ends.
	buying := false
	var buyEnd time.Duration
	loadouts := func() []match.Loadout {
		var ls []match.Loadout
		res := p.GameState().PlayerResourceEntity()
		for _, pl := range p.GameState().Participants().Playing() {
			// Spending comes from the player resource, missing in some 2013 demos: no economy then.
			spent, ok := spentThisRound(res, pl)
			if !ok || pl.Entity == nil {
				continue
			}
			l := loadout(pl)
			l.Spent = spent
			ls = append(ls, l)
		}
		return ls
	}
	live := func() bool {
		b.SetTime(p.CurrentTime())
		return !p.GameState().IsWarmupPeriod()
	}
	// Before the first round start, keep the builder's counter and scores current, in case the
	// demo started mid-round.
	syncCounter := func() {
		if !roundOpen {
			gs := p.GameState()
			b.SetRoundsPlayed(gs.TotalRoundsPlayed())
			b.SetScores(gs.TeamCounterTerrorists().Score(), gs.TeamTerrorists().Score())
		}
	}

	playing := func() []match.Player {
		var players []match.Player
		for _, pl := range p.GameState().Participants().Playing() {
			players = append(players, player(pl))
		}
		return players
	}
	// The in-game score of everyone playing, reported at each round start and at the end.
	scores := func() map[uint64]int {
		out := map[uint64]int{}
		for _, pl := range p.GameState().Participants().Playing() {
			if id := player(pl).SteamID; id != 0 {
				out[id] = pl.Score()
			}
		}
		return out
	}
	teamNames := func() {
		gs := p.GameState()
		b.SetTeamName(match.SideCT, gs.TeamCounterTerrorists().ClanName())
		b.SetTeamName(match.SideT, gs.TeamTerrorists().ClanName())
	}

	startRound := func() {
		gs := p.GameState()
		b.Server = serverInfo(gs.Rules().Entity(), gs.Rules().ConVars())
		b.Scores(scores()) // before the round opens: the rise belongs to the last round
		b.RoundStart(gs.TotalRoundsPlayed(), playing(), gs.TeamCounterTerrorists().Score(), gs.TeamTerrorists().Score())
		roundOpen = true
		buying, buyEnd = true, 0
		b.Loadouts(loadouts())
		teamNames()
	}
	// Who's on a team, also in the warmup: someone can leave before the first round. A disconnect
	// clears the player's team, so everyone is looked at each time someone connects.
	p.RegisterEventHandler(func(events.PlayerConnect) {
		for _, pl := range p.GameState().Participants().All() {
			b.OnTeam(player(pl))
		}
	})
	p.RegisterEventHandler(func(e events.PlayerTeamChange) {
		pl := player(e.Player)
		pl.Side = side(e.NewTeam)
		b.OnTeam(pl)
	})
	p.RegisterEventHandler(func(events.RoundStart) {
		if live() {
			startRound()
		}
	})
	// In matchmaking demos, round 1 often starts in the same tick the warmup ends, so its round start
	// arrives while the warmup flag is still on. Start the round when the warmup ends instead.
	p.RegisterEventHandler(func(e events.IsWarmupPeriodChanged) {
		if e.OldIsWarmupPeriod && !e.NewIsWarmupPeriod && !roundOpen {
			b.SetTime(p.CurrentTime())
			startRound()
		}
	})
	p.RegisterEventHandler(func(e events.RoundEnd) {
		if !live() {
			return
		}
		b.RoundEnd(side(e.Winner), reason(e.Reason))
		roundOpen, buying = false, false
	})
	p.RegisterEventHandler(func(events.RoundFreezetimeEnd) {
		if !roundOpen || !live() {
			return
		}
		gs := p.GameState()
		b.FreezeTimeEnd(playing(), gs.TeamCounterTerrorists().Score(), gs.TeamTerrorists().Score())
		for _, pl := range gs.Participants().Playing() {
			if !pl.IsBot && pl.Entity != nil {
				kind, value := rank(gs.PlayerResourceEntity(), pl)
				b.SetRank(pl.SteamID64, kind, value)
			}
		}
		teamNames()
		if buying {
			buyEnd = p.CurrentTime() + buyTime(gs.Rules().ConVars())
		}
	})
	p.RegisterEventHandler(func(events.FrameDone) {
		tick.Store(int32(p.GameState().IngameTick()))
		if !buying {
			return
		}
		b.SetTime(p.CurrentTime())
		b.Loadouts(loadouts())
		if buyEnd > 0 && p.CurrentTime() >= buyEnd {
			b.BuyPeriodEnd()
			buying = false
			return
		}
	})
	p.RegisterEventHandler(func(e events.GrenadeProjectileThrow) {
		if e.Projectile.Thrower == nil || e.Projectile.WeaponInstance == nil {
			return
		}
		it := item(thrown(e.Projectile.WeaponInstance, e.Projectile.Thrower))
		if buying {
			b.GrenadeThrown(player(e.Projectile.Thrower), it)
		}
		if live() {
			syncCounter()
			b.Throw(match.Throw{Thrower: player(e.Projectile.Thrower), Grenade: it.Name, Pos: vector(e.Projectile.Thrower.Position())})
		}
	})
	p.RegisterEventHandler(func(e events.Kill) {
		if !live() || e.Victim == nil {
			return
		}
		syncCounter()
		k := match.Kill{
			Killer:      player(e.Killer),
			Victim:      player(e.Victim),
			Assister:    player(e.Assister),
			Headshot:    e.IsHeadshot,
			Wallbang:    e.IsWallBang(),
			FlashAssist: e.AssistedFlash,
			VictimPos:   vector(e.Victim.Position()), HasVictimPos: true,
		}
		if e.Weapon != nil {
			k.Weapon = match.ItemName(e.Weapon.Type.String())
		}
		if e.Killer != nil {
			k.KillerPos, k.HasKillerPos = vector(e.Killer.Position()), true
		}
		for _, pl := range p.GameState().Participants().Playing() {
			if pl.IsAlive() && pl != e.Victim {
				k.Alive = append(k.Alive, player(pl))
				k.Positions = append(k.Positions, match.PlayerAt{Player: player(pl), Pos: vector(pl.Position())})
			}
		}
		k.VictimGrenades = grenades(e.Victim)
		if w := e.Victim.ActiveWeapon(); w != nil {
			k.VictimWeapon = match.ItemName(w.Type.String())
		}
		b.Kill(k)
	})
	p.RegisterEventHandler(func(e events.RoundMVPAnnouncement) {
		if live() && e.Player != nil {
			b.MVP(player(e.Player))
		}
	})
	p.RegisterEventHandler(func(e events.RankUpdate) {
		b.RankUpdate(steamID64(e.SteamID32), e.RankOld, e.RankNew)
	})
	p.RegisterEventHandler(func(e events.PlayerFlashed) {
		if !live() || e.Attacker == nil || e.Player == nil || e.Projectile == nil {
			return
		}
		syncCounter()
		angle := viewAngle(e.Player, e.Projectile.Position())
		v := e.Player.Velocity()
		speed := math.Hypot(v.X, v.Y)
		b.FlashEvent(match.Flash{Thrower: player(e.Attacker), Victim: player(e.Player), Duration: e.FlashDuration(), Angle: angle,
			VictimPos: vector(e.Player.Position()), VictimSpeed: speed})
		b.Flashed(player(e.Attacker), player(e.Player), e.FlashDuration(), angle)
	})
	p.RegisterEventHandler(func(e events.PlayerHurt) {
		if !live() || e.Player == nil {
			return
		}
		syncCounter()
		dmg := e.HealthDamageTaken
		if dmg == 0 { // not recorded in some old demos
			dmg = min(e.HealthDamage, 100)
		}
		weapon := ""
		if e.Weapon != nil {
			weapon = match.ItemName(e.Weapon.Type.String())
		}
		// Every hit for round swing, world damage too; the scoreboard's damage needs an
		// attacker.
		b.Hurt(match.Hit{Attacker: player(e.Attacker), Victim: player(e.Player), Health: dmg, Armor: e.ArmorDamageTaken,
			HealthAfter: e.Health, HitGroup: int(e.HitGroup), Weapon: weapon, RawHealth: e.HealthDamage})
		if e.Attacker != nil {
			b.Damage(player(e.Attacker), player(e.Player), dmg, weapon)
		}
	})
	// The bomb: who planted or defused it, where and when.
	p.RegisterEventHandler(func(e events.BombPlanted) {
		if live() {
			syncCounter()
			b.Bomb(match.BombPlanted, player(e.Player), bombsite(rune(e.Site)))
		}
	})
	p.RegisterEventHandler(func(e events.BombDefused) {
		if live() {
			syncCounter()
			b.Bomb(match.BombDefused, player(e.Player), bombsite(rune(e.Site)))
		}
	})
	p.RegisterEventHandler(func(e events.BombExplode) {
		if live() {
			syncCounter()
			b.Bomb(match.BombExploded, match.Player{}, bombsite(rune(e.Site)))
		}
	})
	// Counter-strafing and the movement chart: CSGO records each player's velocity, the game's own
	// value (positions there don't update every tick, so speeds measured from them are
	// unreliable). Each player's active weapon and its recoil index are kept from the last frame, as
	// in CS2.
	type held struct {
		weapon int
		recoil float64 // -1 when unknown
	}
	weapons := map[uint64]held{}
	p.RegisterEventHandler(func(events.FrameDone) {
		track := b.TrackSpeeds && !p.GameState().IsWarmupPeriod()
		if track {
			b.SetTime(p.CurrentTime())
		}
		for _, pl := range p.GameState().Participants().Playing() {
			if pl.IsBot || !pl.IsAlive() {
				delete(weapons, pl.SteamID64)
				continue
			}
			h := held{weapon: -1, recoil: -1}
			if w := pl.ActiveWeapon(); w != nil && w.Entity != nil {
				h.weapon = w.Entity.ID()
				if pr := w.Entity.Property("m_flRecoilIndex"); pr != nil {
					h.recoil = float64(pr.Value().FloatVal)
				}
			}
			weapons[pl.SteamID64] = h
			if track && pl.Entity != nil {
				v := pl.Velocity()
				b.Speed(player(pl), math.Hypot(v.X, v.Y))
			}
		}
	})
	p.RegisterEventHandler(func(e events.WeaponFire) {
		if !live() || e.Shooter == nil || e.Weapon == nil || e.Shooter.IsBot {
			return
		}
		syncCounter()
		recoil := -1.0
		if h, ok := weapons[e.Shooter.SteamID64]; ok && e.Weapon.Entity != nil && h.weapon == e.Weapon.Entity.ID() {
			recoil = h.recoil
		}
		v := e.Shooter.Velocity()
		b.Shot(player(e.Shooter), match.Shot{
			Weapon: match.ItemName(e.Weapon.Type.String()), Speed: math.Hypot(v.X, v.Y),
			OnGround: e.Shooter.Flags().OnGround(), Crouched: e.Shooter.IsDucking(), Scoped: e.Shooter.IsScoped(),
			EnemyInView: enemyInView(p.GameState().Participants().Playing(), e.Shooter),
			Reset:       match.RecoilReset(recoil),
		})
	})

	err = p.ParseToEnd()
	b.Scores(scores()) // the last round's points
	if errors.Is(err, dem.ErrUnexpectedEndOfDemo) {
		return match.ErrTruncated
	}
	return err
}

// enemyInView reports whether shooter has spotted an enemy who is alive (counter-strafing counts
// only shots fired at someone). Players without an entity (disconnected), and demos without the
// spotted masks, count as not spotted: the library's HasSpotted would crash on them.
func enemyInView(playing []*common.Player, shooter *common.Player) bool {
	if shooter.Entity == nil {
		return false
	}
	for _, o := range playing {
		if o.Entity == nil || !o.IsAlive() || o.Team == shooter.Team {
			continue
		}
		if o.Entity.Property("m_bSpottedByMask.000") == nil || o.Entity.Property("m_bSpottedByMask.001") == nil {
			return false
		}
		if shooter.HasSpotted(o) {
			return true
		}
	}
	return false
}

// grenades lists the grenades a player holds, a name per unit (two flashbangs are one item).
func grenades(pl *common.Player) []string {
	var out []string
	for _, w := range pl.Weapons() {
		name := match.ItemName(w.Type.String())
		if !match.IsGrenade(name) || !ownedBy(w, pl) {
			continue
		}
		n := 1
		if w.Entity != nil { // a count per type, as loadout reads it; 0 for one just thrown
			n = pl.AmmoLeft[w.AmmoType()]
		}
		for range n {
			out = append(out, name)
		}
	}
	return out
}

// bombsite is "A" or "B", or "" when the demo doesn't say.
func bombsite(site rune) string {
	if site == 'A' || site == 'B' {
		return string(site)
	}
	return ""
}

func player(pl *common.Player) match.Player {
	if pl == nil {
		return match.Player{}
	}
	out := match.Player{Name: pl.Name, Side: side(pl.Team)}
	if !pl.IsBot {
		out.SteamID = pl.SteamID64
	}
	return out
}

func loadout(pl *common.Player) match.Loadout {
	l := match.Loadout{
		Player:    player(pl),
		Money:     pl.Money(),
		Armor:     pl.Armor() > 0,
		Helmet:    pl.HasHelmet(),
		DefuseKit: pl.HasDefuseKit(),
	}
	for _, w := range pl.Weapons() {
		if !ownedBy(w, pl) {
			continue
		}
		it := item(w)
		if w.Class() == common.EqClassGrenade && w.Entity != nil {
			// Two flashbangs are one item with a count of 2. A thrown grenade's item lingers for a
			// moment with a count of 0: it's no longer held.
			if it.Count = pl.AmmoLeft[w.AmmoType()]; it.Count == 0 {
				continue
			}
		}
		l.Items = append(l.Items, it)
	}
	return l
}

// ownedBy reports whether the player holds w. demoinfocs can keep a dropped item in the
// inventory for a while: on the floor its owner handle no longer points to the player, and as a
// grenade it shares the ammo count of the one still held, which counted it twice.
func ownedBy(w *common.Equipment, pl *common.Player) bool {
	if w.Entity == nil {
		return true
	}
	owner, ok := w.Entity.PropertyValue("m_hOwnerEntity")
	return !ok || owner.IntVal&0x7ff == pl.EntityID
}

// thrown returns the grenade the player threw. demoinfocs finds it by type in the inventory, so
// with a stale dropped one of the same type there (see ownedBy) it can pick either.
func thrown(w *common.Equipment, pl *common.Player) *common.Equipment {
	if ownedBy(w, pl) {
		return w
	}
	var held *common.Equipment // the lowest entity, so the choice doesn't depend on map order
	for _, x := range pl.Weapons() {
		if x.Type == w.Type && x.Entity != nil && ownedBy(x, pl) && (held == nil || x.Entity.ID() < held.Entity.ID()) {
			held = x
		}
	}
	if held == nil {
		return w
	}
	return held
}

// spentThisRound reads what demoinfocs' MoneySpentThisRound does, without panicking when the
// property doesn't exist.
func spentThisRound(res st.Entity, pl *common.Player) (int, bool) {
	if res == nil {
		return 0, false
	}
	v, ok := res.PropertyValue(fmt.Sprintf("m_iCashSpentThisRound.%03d", pl.EntityID))
	return v.IntVal, ok
}

func item(w *common.Equipment) match.Item {
	it := match.Item{ID: w.UniqueID2().String(), Name: match.ItemName(w.Type.String())}
	if w.Entity != nil {
		low, okLow := w.Entity.PropertyValue("m_OriginalOwnerXuidLow")
		high, okHigh := w.Entity.PropertyValue("m_OriginalOwnerXuidHigh")
		if okLow && okHigh { // missing in demos from before 2013's skins update
			it.Buyer = uint64(uint32(high.IntVal))<<32 | uint64(uint32(low.IntVal))
		}
	}
	return it
}

// buyTime reads mp_buytime (seconds), defaulting to competitive's 20.
func buyTime(convars map[string]string) time.Duration {
	if s, err := strconv.ParseFloat(convars["mp_buytime"], 64); err == nil && s > 0 {
		return time.Duration(s * float64(time.Second))
	}
	return 20 * time.Second
}

// rank reads a player's rank from the player resource. Rank types: 6 matchmaking, 7 Wingman (10,
// Danger Zone, has no skill groups); demos from before 2019 have no type and only matchmaking.
func rank(res st.Entity, pl *common.Player) (match.RankKind, int) {
	if res == nil {
		return match.RankNone, 0
	}
	value, ok := res.PropertyValue(fmt.Sprintf("m_iCompetitiveRanking.%03d", pl.EntityID))
	if !ok {
		return match.RankNone, 0
	}
	kind := match.RankCSGO
	if t, ok := res.PropertyValue(fmt.Sprintf("m_iCompetitiveRankType.%03d", pl.EntityID)); ok {
		switch t.IntVal {
		case 6:
		case 7:
			kind = match.RankWingman
		default:
			kind = match.RankNone
		}
	}
	return kind, value.IntVal
}

// serverInfo reads the game rules' Valve server and matchmaking flags; 2013 demos have neither.
func serverInfo(rules st.Entity, convars map[string]string) match.Server {
	s := match.Server{GameMode: convars["game_mode"]}
	if rules == nil {
		return s
	}
	if v, ok := rules.PropertyValue("cs_gamerules_data.m_bIsValveDS"); ok {
		s.Valve, s.ValveKnown = v.IntVal != 0, true
	}
	if v, ok := rules.PropertyValue("cs_gamerules_data.m_bIsQueuedMatchmaking"); ok {
		s.Queued = v.IntVal != 0
	}
	return s
}

// steamID64 converts the 32-bit account ID in rank updates (individual accounts, public universe).
func steamID64(id32 int32) uint64 { return 76561197960265728 + uint64(uint32(id32)) }

func side(t common.Team) match.Side {
	switch t {
	case common.TeamCounterTerrorists:
		return match.SideCT
	case common.TeamTerrorists:
		return match.SideT
	}
	return match.SideNone
}

func reason(r events.RoundEndReason) match.EndReason {
	switch r {
	case events.RoundEndReasonCTWin, events.RoundEndReasonTerroristsWin:
		return match.EndElimination
	case events.RoundEndReasonTargetBombed:
		return match.EndBombExploded
	case events.RoundEndReasonBombDefused:
		return match.EndBombDefused
	case events.RoundEndReasonTargetSaved:
		return match.EndTimeRanOut
	case events.RoundEndReasonTerroristsSurrender, events.RoundEndReasonCTSurrender:
		return match.EndSurrender
	}
	return match.EndOther
}

// viewAngle is the angle in degrees between where pl looks and the point at.
func viewAngle(pl *common.Player, at r3.Vector) float64 {
	eyes := pl.PositionEyes()
	yaw := float64(pl.ViewDirectionX()) * math.Pi / 180
	pitch := float64(pl.ViewDirectionY()) * math.Pi / 180
	view := r3.Vector{X: math.Cos(pitch) * math.Cos(yaw), Y: math.Cos(pitch) * math.Sin(yaw), Z: -math.Sin(pitch)}
	return view.Angle(at.Sub(eyes)).Degrees()
}

func vector(v r3.Vector) match.Vector {
	return match.Vector{X: v.X, Y: v.Y, Z: v.Z}
}
