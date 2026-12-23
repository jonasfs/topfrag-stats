// Package cs2 reads CS2 (Source 2) demos with demoinfocs v5 and feeds the match builder.
// It only translates events; all stats rules live in the builder.
package cs2

import (
	"errors"
	"io"
	"math"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/golang/geo/r3"
	dem "github.com/markus-wa/demoinfocs-golang/v5/pkg/demoinfocs"
	"github.com/markus-wa/demoinfocs-golang/v5/pkg/demoinfocs/common"
	"github.com/markus-wa/demoinfocs-golang/v5/pkg/demoinfocs/events"
	"github.com/markus-wa/demoinfocs-golang/v5/pkg/demoinfocs/msg"
	st "github.com/markus-wa/demoinfocs-golang/v5/pkg/demoinfocs/sendtables"

	"topfrag.org/tfparser/core/internal/parser/match"
)

// Read parses the demo into b, storing each frame's tick in tick for progress reports.
func Read(r io.Reader, b *match.Builder, tick *atomic.Int32) error {
	p := dem.NewParser(r)
	defer p.Close()

	// v5 doesn't expose the parsed demo header; read the same data from the messages that carry it.
	p.RegisterNetMessageHandler(func(m *msg.CDemoFileHeader) {
		b.Map, b.ServerName, b.ClientName = m.GetMapName(), m.GetServerName(), m.GetClientName()
	})
	p.RegisterNetMessageHandler(func(m *msg.CSVCMsg_ServerInfo) {
		if b.Map == "" {
			b.Map = m.GetMapName()
		}
	})

	roundOpen := false
	// The buy period runs from round start until mp_buytime after freeze time; buyEnd is 0
	// until freeze time ends.
	buying := false
	var buyEnd time.Duration
	loadouts := func() []match.Loadout {
		var ls []match.Loadout
		for _, pl := range p.GameState().Participants().Playing() {
			if pl.Entity != nil {
				ls = append(ls, loadout(pl))
			}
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

	// Recent CS2 demos have no MVP event; the players' MVP counters rise when a round ends instead.
	// Only rises count, so a demo that starts mid-match gets no MVPs for rounds it didn't record.
	mvps := map[uint64]int{}
	watchMVPs := false
	checkMVPs := func() {
		for _, pl := range p.GameState().Participants().Playing() {
			if pl.Entity == nil || pl.IsBot {
				continue
			}
			v, ok := pl.Entity.PropertyValue("m_iMVPs")
			if !ok || v.Any == nil {
				continue
			}
			n := v.Int()
			if prev, seen := mvps[pl.SteamID64]; seen && n > prev && watchMVPs {
				b.MVP(player(pl))
			}
			mvps[pl.SteamID64] = n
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
		checkMVPs() // the last round's, before the new round opens
		watchMVPs = false
		gs := p.GameState()
		b.Server = serverInfo(gs.Rules().Entity(), gs.Rules().ConVars())
		b.Scores(scores()) // before the round opens: the rise belongs to the last round
		b.RoundStart(gs.TotalRoundsPlayed(), playing(), gs.TeamCounterTerrorists().Score(), gs.TeamTerrorists().Score())
		// Someone who disconnected before the match keeps their controller, with their team.
		for _, e := range gs.Entities() {
			if e.ServerClass().Name() == "CCSPlayerController" {
				b.OnTeam(controller(e))
			}
		}
		roundOpen = true
		buying, buyEnd = true, 0
		b.Loadouts(loadouts())
		teamNames()
	}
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
		watchMVPs = true
	})
	p.RegisterEventHandler(func(events.RoundFreezetimeEnd) {
		if !roundOpen || !live() {
			return
		}
		gs := p.GameState()
		b.FreezeTimeEnd(playing(), gs.TeamCounterTerrorists().Score(), gs.TeamTerrorists().Score())
		for _, pl := range gs.Participants().Playing() {
			if !pl.IsBot && pl.Entity != nil {
				b.SetRank(pl.SteamID64, rankKind(pl.RankType()), pl.Rank())
			}
		}
		teamNames()
		if buying {
			buyEnd = p.CurrentTime() + buyTime(gs.Rules().ConVars())
		}
	})
	// Counter-strafing and the movement chart: each player's speed in the last ticks, from positions
	// one tick apart (CS2 updates them every tick and records no velocity). A shot's own position
	// isn't updated yet when its event arrives, so its speed is the last complete tick's, about 16 ms
	// before. The active weapon's recoil index is kept from that tick too: at the shot event it
	// already counts the shot.
	type sample struct {
		tick   int
		pos    r3.Vector
		speed  float64 // since the tick before; -1 when that tick is missing
		weapon int     // the active weapon's entity, -1 for none
		recoil float64 // its recoil index; -1 when unknown
	}
	moves := map[uint64][]sample{}
	p.RegisterEventHandler(func(events.FrameDone) {
		now := p.GameState().IngameTick()
		track := b.TrackSpeeds && !p.GameState().IsWarmupPeriod()
		if track {
			b.SetTime(p.CurrentTime())
		}
		for _, pl := range p.GameState().Participants().Playing() {
			if pl.IsBot || !pl.IsAlive() {
				delete(moves, pl.SteamID64)
				continue
			}
			h := moves[pl.SteamID64]
			if len(h) > 0 && h[len(h)-1].tick == now {
				continue
			}
			s := sample{tick: now, pos: pl.Position(), speed: -1, weapon: -1, recoil: -1}
			if len(h) > 0 && h[len(h)-1].tick == now-1 {
				last := h[len(h)-1].pos
				s.speed = math.Hypot(s.pos.X-last.X, s.pos.Y-last.Y) * p.TickRate()
			}
			if w := pl.ActiveWeapon(); w != nil && w.Entity != nil {
				s.weapon = w.Entity.ID()
				if v, ok := w.Entity.PropertyValue("m_flRecoilIndex"); ok && v.Any != nil {
					s.recoil = float64(v.Float())
				}
			}
			h = append(h, s)
			if len(h) > 2 {
				h = h[len(h)-2:]
			}
			moves[pl.SteamID64] = h
			if track {
				b.Speed(player(pl), s.speed)
			}
		}
	})
	// Aim stats: every live tick, each player's view and the enemies the game says they've
	// spotted.
	var views []match.AimView
	p.RegisterEventHandler(func(events.FrameDone) {
		gs := p.GameState()
		if !roundOpen || !gs.IsMatchStarted() || gs.IsWarmupPeriod() || gs.IsFreezetimePeriod() {
			return
		}
		b.SetTime(p.CurrentTime())
		playing := gs.Participants().Playing()
		views = views[:0]
		for _, pl := range playing {
			if pl.IsBot || !pl.IsAlive() || (pl.Team != common.TeamTerrorists && pl.Team != common.TeamCounterTerrorists) {
				continue
			}
			pitch := float64(pl.ViewDirectionY())
			if pitch > 180 {
				pitch -= 360
			}
			v := match.AimView{Player: player(pl), Yaw: float64(pl.ViewDirectionX()), Pitch: pitch, Blind: pl.FlashDurationTimeRemaining() > 0}
			if e, ok := pl.PositionEyes(); ok {
				v.Eyes = vector(e)
			} else {
				v.Eyes = vector(pl.Position().Add(r3.Vector{Z: 64}))
			}
			if w := pl.ActiveWeapon(); w != nil {
				v.Weapon = match.ItemName(w.Type.String())
			}
			for _, o := range playing {
				if o.IsBot || !o.IsAlive() || o.Team == pl.Team || !spottable(o) {
					continue
				}
				if pl.HasSpotted(o) {
					v.Spotted = append(v.Spotted, o.SteamID64)
				}
			}
			views = append(views, v)
		}
		b.AimFrame(views)
	})
	p.RegisterEventHandler(func(e events.WeaponFire) {
		if !live() || e.Shooter == nil || e.Weapon == nil || e.Shooter.IsBot {
			return
		}
		syncCounter()
		now := p.GameState().IngameTick()
		speed, recoil := -1.0, -1.0
		if h := moves[e.Shooter.SteamID64]; len(h) > 0 && h[len(h)-1].tick == now-1 {
			speed = h[len(h)-1].speed
			if e.Weapon.Entity != nil && h[len(h)-1].weapon == e.Weapon.Entity.ID() {
				recoil = h[len(h)-1].recoil
			}
		}
		b.Shot(player(e.Shooter), match.Shot{
			Weapon: match.ItemName(e.Weapon.Type.String()), Speed: speed,
			OnGround: e.Shooter.Flags().OnGround(), Crouched: e.Shooter.IsDucking(), Scoped: e.Shooter.IsScoped(),
			EnemyInView: enemyInView(p.GameState().Participants().Playing(), e.Shooter),
			Reset:       match.RecoilReset(recoil),
		})
	})
	p.RegisterEventHandler(func(events.FrameDone) {
		tick.Store(int32(p.GameState().IngameTick()))
		if watchMVPs {
			checkMVPs()
		}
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
		it := item(e.Projectile.WeaponInstance)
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
	p.RegisterEventHandler(func(e events.RankUpdate) {
		b.RankUpdate(steamID64(e.SteamID32), e.RankOld, e.RankNew)
	})
	p.RegisterEventHandler(func(e events.PlayerFlashed) {
		if !live() || e.Attacker == nil || e.Player == nil || e.Projectile == nil {
			return
		}
		syncCounter()
		angle := viewAngle(e.Player, e.Projectile.Position())
		speed := -1.0
		if h := moves[e.Player.SteamID64]; !e.Player.IsBot && len(h) > 0 && h[len(h)-1].speed >= 0 {
			speed = h[len(h)-1].speed
		}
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

	err := p.ParseToEnd()
	b.Scores(scores()) // the last round's points
	if errors.Is(err, dem.ErrUnexpectedEndOfDemo) {
		return match.ErrTruncated
	}
	return err
}

// enemyInView reports whether shooter has spotted an enemy who is alive (counter-strafing counts
// only shots fired at someone). Enemies without a pawn or its spotted masks count as not spotted: the
// library's HasSpotted would crash on them.
func enemyInView(playing []*common.Player, shooter *common.Player) bool {
	for _, o := range playing {
		if !o.IsAlive() || o.Team == shooter.Team || !spottable(o) {
			continue
		}
		if shooter.HasSpotted(o) {
			return true
		}
	}
	return false
}

// spottable: o has the spotted masks that the library's HasSpotted reads (it crashes without them).
func spottable(o *common.Player) bool {
	if o.Entity == nil {
		return false
	}
	pawn := o.PlayerPawnEntity()
	return pawn != nil && pawn.Property("m_bSpottedByMask.0000") != nil && pawn.Property("m_bSpottedByMask.0001") != nil
}

// grenades lists the grenades a player holds, a name per unit (two flashbangs are one item).
func grenades(pl *common.Player) []string {
	var out []string
	for _, w := range pl.Weapons() {
		name := match.ItemName(w.Type.String())
		if !match.IsGrenade(name) {
			continue
		}
		n := 1
		if w.Type == common.EqFlash {
			n = max(int(pl.FlashbangCount()), 1)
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

// controller reads a player from their controller entity, which stays when they disconnect.
func controller(e st.Entity) match.Player {
	var p match.Player
	if v, ok := e.PropertyValue("m_steamID"); ok && v.Any != nil {
		p.SteamID, _ = v.Any.(uint64)
	}
	if v, ok := e.PropertyValue("m_iszPlayerName"); ok && v.Any != nil {
		p.Name = v.Str()
	}
	if v, ok := e.PropertyValue("m_iTeamNum"); ok && v.Any != nil {
		team, _ := v.Any.(uint64)
		p.Side = side(common.Team(team))
	}
	return p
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
		Spent:     pl.MoneySpentThisRound(),
		Armor:     pl.Armor() > 0,
		Helmet:    pl.HasHelmet(),
		DefuseKit: pl.HasDefuseKit(),
	}
	for _, w := range pl.Weapons() {
		it := item(w)
		if w.Type == common.EqFlash {
			it.Count = int(pl.FlashbangCount()) // two flashbangs are one item
		}
		l.Items = append(l.Items, it)
	}
	return l
}

func item(w *common.Equipment) match.Item {
	it := match.Item{ID: w.UniqueID2().String(), Name: match.ItemName(w.Type.String())}
	if w.Entity != nil {
		low, okLow := w.Entity.PropertyValue("m_OriginalOwnerXuidLow")
		high, okHigh := w.Entity.PropertyValue("m_OriginalOwnerXuidHigh")
		if okLow && okHigh { // missing in demos from before 2013's skins update
			it.Buyer = uint64(uint32(high.UInt64()))<<32 | uint64(uint32(low.UInt64()))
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

// rankKind maps CS2's rank types: 11 Premier, 12 Competitive (per map), 7 Wingman.
func rankKind(t int) match.RankKind {
	switch t {
	case 11:
		return match.RankPremier
	case 12:
		return match.RankCompetitive
	case 7:
		return match.RankWingman
	}
	return match.RankNone
}

// serverInfo reads the game rules' Valve server and matchmaking flags.
func serverInfo(rules st.Entity, convars map[string]string) match.Server {
	s := match.Server{GameMode: convars["game_mode"]}
	if rules == nil {
		return s
	}
	if v, ok := rules.PropertyValue("m_pGameRules.m_bIsValveDS"); ok && v.Any != nil {
		s.Valve, s.ValveKnown = v.BoolVal(), true
	}
	if v, ok := rules.PropertyValue("m_pGameRules.m_bIsQueuedMatchmaking"); ok && v.Any != nil {
		s.Queued = v.BoolVal()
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
	eyes, ok := pl.PositionEyes()
	if !ok {
		eyes = pl.Position()
	}
	yaw := float64(pl.ViewDirectionX()) * math.Pi / 180
	pitch := float64(pl.ViewDirectionY()) * math.Pi / 180
	view := r3.Vector{X: math.Cos(pitch) * math.Cos(yaw), Y: math.Cos(pitch) * math.Sin(yaw), Z: -math.Sin(pitch)}
	return view.Angle(at.Sub(eyes)).Degrees()
}

func vector(v r3.Vector) match.Vector {
	return match.Vector{X: v.X, Y: v.Y, Z: v.Z}
}
