// Package match turns a stream of normalized demo events into a match result. It applies the
// rules and never imports demoinfocs: the adapters translate each library
// version's events into calls on Builder.
package match

import (
	"errors"
	"slices"
	"sort"
	"time"
)

// ErrTruncated is returned by adapters when a demo ends unexpectedly. Everything read up to that
// point is valid, so the result is still used (the last round is partially recorded).
var ErrTruncated = errors.New("demo ends unexpectedly")

type Side int

const (
	SideNone Side = iota
	SideCT
	SideT
)

func (s Side) other() Side {
	switch s {
	case SideCT:
		return SideT
	case SideT:
		return SideCT
	}
	return SideNone
}

type EndReason int

const (
	EndUnknown EndReason = iota
	EndElimination
	EndBombExploded
	EndBombDefused
	EndTimeRanOut
	EndSurrender
	EndOther
)

type Recording int

const (
	RecordingFull Recording = iota
	// Recording started during the round.
	RecordingPartial
)

type Vector struct{ X, Y, Z float64 }

// Player identifies someone in an event. Bots have SteamID 0 and are never tracked as players.
type Player struct {
	SteamID uint64
	Name    string
	Side    Side
}

func (p Player) tracked() bool { return p.SteamID != 0 }

type Kill struct {
	Killer, Victim, Assister   Player
	Weapon                     string
	Headshot, Wallbang         bool
	FlashAssist                bool
	KillerPos, VictimPos       Vector
	HasKillerPos, HasVictimPos bool
	// Alive lists everyone still alive after the kill, bots included, for clutches.
	Alive []Player
	// Positions has everyone else alive at the kill and where they stood, for trades (parser 6):
	// who could have traded, who had no one near.
	Positions []PlayerAt
	// VictimGrenades are the grenades the victim still held, a name per unit: unused utility.
	VictimGrenades []string
	// VictimWeapon is what the victim held when they died, a CS2 icon name; empty when unknown
	// (parser 8, weapon stats).
	VictimWeapon string
}

// PlayerAt is a player and where they stood.
type PlayerAt struct {
	Player
	Pos Vector
}

// RoundPlayer is one player's numbers in one round.
type RoundPlayer struct {
	SteamID       uint64
	Team          int
	Side          Side
	Kills         int
	Deaths        int
	Assists       int
	Damage        int
	HeadshotKills int
	TeamKills     int
	// Traded: a teammate killed this player's killer within TradeWindow. KAST: kill, assist,
	// survived or traded.
	Traded, KAST bool
	// Players this player's flashbangs blinded, by side relative to the thrower.
	EnemiesFlashed, TeammatesFlashed int
	// This player won or lost the round's opening duel.
	OpeningKill, OpeningDeath bool
	UtilityDamage             int
	MVP                       bool
	// Points on the in-game scoreboard earned in this round: the rise of the game's own counter.
	Score int
	// Sum of the durations of this player's enemy flashes, counted as EnemiesFlashed is.
	EnemyBlindTime time.Duration
	// Counter-strafing: counted rifle shots, and the bad ones among them (see CounterStrafe).
	Shots, BadShots int
	// GunShots counts every shot fired per gun (CS2 icon name), for accuracy (parser 8).
	GunShots map[string]int
	// nil when the buy period wasn't recorded, e.g. the demo started during the round.
	Economy *Economy
}

type Round struct {
	Number      int
	WinnerTeam  int // -1 when the round has no result
	WinnerSide  Side
	EndReason   EndReason
	ScoresAfter [2]int
	Restored    bool
	Recording   Recording
	// TeamSide is each team's side in this round; BuyTypes each team's buy, by team.
	TeamSide   [2]Side
	BuyTypes   [2]BuyType
	Start, End time.Duration
	// FreezeEnd is when freeze time ended, after Start; HasFreezeEnd is false when it wasn't seen
	// (a demo that started during the round).
	FreezeEnd    time.Duration
	HasFreezeEnd bool
	Players      []*RoundPlayer
	Kills        []KillRecord
	Clutches     []Clutch
	// Every hit and the bomb's events, in order, for round swing.
	Hits []HitRecord
	Bomb []BombRecord
	// Every flashbang reaching a player and every grenade thrown, in order (parser 6).
	Flashes []FlashRecord
	Throws  []ThrowRecord
	// Every gun's first shots (recoil reset), in order (parser 7).
	Shots []ShotRecord
	// Counted aim encounters, in the order they ended.
	Aims []AimRecord
	// Speeds has each player's speed through the round when the builder tracks them (TrackSpeeds).
	Speeds map[uint64]*SpeedTrace
	// Signature fingerprints the round for matching files of one match; 0 when partial.
	Signature uint64
}

type KillRecord struct {
	Kill
	TimeInRound time.Duration
	TeamKill    bool
	// The round's first kill between enemies.
	Opening bool
}

// Hit is damage dealt to a player: by an enemy, a teammate, themselves, or the world (no attacker).
type Hit struct {
	Attacker, Victim Player
	// Damage taken, without over-damage, and the victim's health after it.
	Health, Armor, HealthAfter int
	// The game's hit group: 1 head, 2 chest, 3 stomach, 4 left arm, 5 right arm, 6 left leg, 7 right
	// leg, 8 neck; 0 for grenades, fire and the world.
	HitGroup int
	Weapon   string
	// RawHealth is the hit's health damage before it was capped at the health left: whether the
	// hit alone would have killed a healthier victim (utility that made a kill possible).
	RawHealth int
}

// Flash is a flashbang reaching a player, any side, any angle (parser 6): flashes that led to kills
// or got a teammate killed, and ones that forced a player to move. Angle is between the victim's
// view and the flashbang in degrees; VictimSpeed is their speed when it went off, units/s, or -1
// when unknown.
type Flash struct {
	Thrower, Victim Player
	Duration        time.Duration
	Angle           float64
	VictimPos       Vector
	VictimSpeed     float64
}

type FlashRecord struct {
	Flash
	TimeInRound time.Duration
}

// Throw is a grenade thrown, and where the thrower stood.
type Throw struct {
	Thrower Player
	Grenade string
	Pos     Vector
}

type ThrowRecord struct {
	Throw
	TimeInRound time.Duration
}

type HitRecord struct {
	Hit
	TimeInRound time.Duration
}

type BombKind int

const (
	BombPlanted BombKind = iota + 1
	BombDefused
	BombExploded
)

// BombRecord is a plant, defuse or explosion. Player is the planter or defuser (none for an
// explosion, or when a POV demo doesn't say); Site is "A", "B" or "" when unknown.
type BombRecord struct {
	Kind        BombKind
	Player      Player
	Site        string
	TimeInRound time.Duration
}

// counted reports whether a round's numbers go into the stats.
func (r *Round) counted() bool { return !r.Restored }

type Builder struct {
	// Map, ServerName and Duration are set by the adapter.
	Map        string
	ServerName string
	// ClientName is the demo header's recorder: "GOTV Demo" or a player's name.
	ClientName string
	Server     Server
	// TrackSpeeds keeps everyone's speed through each round (Speed): the worker's movement mode,
	// for the round's movement chart. Normal parses don't.
	TrackSpeeds bool

	rounds []*Round
	cur    *Round
	// roundsPlayed is the game's own counter, the source of truth for round numbers.
	roundsPlayed int
	// scores at the start of the current round, by side, as reported by the game.
	startScore map[Side]int
	gameScore  map[uint64]int // each player's in-game score when last reported

	// teamSide is the side each team plays on now. Team 0 is the team that was CT in the first
	// recorded round.
	teamSide   [2]Side
	teamsKnown bool
	teamNames  [2]string
	// playerTeam remembers each player's team across rounds, disconnects and side swaps.
	playerTeam map[uint64]int
	names      map[uint64]string
	// onTeam is everyone reported on a team, playing or not (OnTeam).
	onTeam map[uint64]teamMember
	now    time.Duration
	// buy is the open buy period of the current round, nil once it ended.
	buy   *buyPeriod
	ranks map[uint64]*rankState
	// Aim encounters by player and enemy, this round's.
	aim map[aimPair]*aimState
}

func NewBuilder() *Builder {
	return &Builder{
		playerTeam: map[uint64]int{},
		names:      map[uint64]string{},
		onTeam:     map[uint64]teamMember{},
		startScore: map[Side]int{},
		ranks:      map[uint64]*rankState{},
	}
}

// SetTime advances the in-game clock; adapters call it before each event.
func (b *Builder) SetTime(t time.Duration) { b.now = t }

// SetRoundsPlayed reports the game's rounds-played counter, e.g. at the first tick of a demo that
// started mid-match.
func (b *Builder) SetRoundsPlayed(n int) {
	b.roundsPlayed = n
}

// teamMember is a player reported on a team; team is -1 when it was before the first round.
type teamMember struct {
	name string
	side Side
	team int
}

// OnTeam reports a player who is on a team, connected or not. Those who never play a round are the
// match's absent players.
func (b *Builder) OnTeam(p Player) {
	if _, known := b.onTeam[p.SteamID]; known || !p.tracked() || p.Side == SideNone {
		return
	}
	m := teamMember{name: p.Name, side: p.Side, team: -1}
	if b.teamsKnown {
		m.team = b.teamOnSide(p.Side)
	}
	b.onTeam[p.SteamID] = m
}

// absent are the players on a team who never played a counted round, as many as each team is short
// of. Only for Valve's matches: elsewhere coaches and spectators can sit on a team.
func (b *Builder) absent(res *Result) []PlayerResult {
	if res.MatchSource != MatchValve {
		return nil
	}
	size := 5
	if res.Mode == ModeWingman {
		size = 2
	}
	var n [2]int
	played := map[uint64]bool{}
	for _, p := range res.Players {
		n[p.Team]++
		played[p.SteamID] = true
	}
	var out []PlayerResult
	for id, m := range b.onTeam {
		if played[id] {
			continue
		}
		team := m.team
		if team < 0 { // team 0 is the one that was CT in the first round
			team = 0
			if m.side == SideT {
				team = 1
			}
		}
		out = append(out, PlayerResult{SteamID: id, Name: m.name, Team: team})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].SteamID < out[j].SteamID })
	return slices.DeleteFunc(out, func(p PlayerResult) bool {
		n[p.Team]++
		return n[p.Team] > size
	})
}

// SetTeamName records the name of the team currently on side s, when the demo has one.
func (b *Builder) SetTeamName(s Side, name string) {
	if name != "" && b.teamsKnown {
		b.teamNames[b.teamOnSide(s)] = name
	}
}

// SetScores reports the team scores by side, for a demo that started mid-round (no round start).
func (b *Builder) SetScores(scoreCT, scoreT int) {
	b.startScore = map[Side]int{SideCT: scoreCT, SideT: scoreT}
}

// RoundStart opens a round. roundsPlayed is the game's counter at the start of the round, so the
// round's number is roundsPlayed+1. players are the players on a team at that moment, and
// scoreCT / scoreT the team scores the game reports.
func (b *Builder) RoundStart(roundsPlayed int, players []Player, scoreCT, scoreT int) {
	if b.cur != nil {
		// A new round started without the previous one ending (e.g. an admin restart mid-round).
		b.closeRound(-1, SideNone, EndUnknown)
	}
	b.SetRoundsPlayed(roundsPlayed)
	number := roundsPlayed + 1
	b.rewindTo(number)

	b.startScore = map[Side]int{SideCT: scoreCT, SideT: scoreT}
	b.assignTeams(players)
	b.cur = &Round{Number: number, WinnerTeam: -1, Start: b.now, Recording: RecordingFull, TeamSide: b.teamSide}
	b.buy = newBuyPeriod()
	for _, p := range players {
		if p.tracked() {
			b.roundPlayer(b.cur, p)
		}
	}
}

// FreezeTimeEnd marks the end of freeze time (buying continues until BuyPeriodEnd) and reports the
// players and scores again. Sides can reach players a few ticks after the round starts (CSGO's
// halftime swap does), so they are checked again here, before any kill can happen.
func (b *Builder) FreezeTimeEnd(players []Player, scoreCT, scoreT int) {
	if b.buy != nil {
		b.buy.frozen = false
	}
	if b.cur == nil {
		return
	}
	b.startScore = map[Side]int{SideCT: scoreCT, SideT: scoreT}
	b.assignTeams(players)
	b.cur.TeamSide = b.teamSide
	if !b.cur.HasFreezeEnd {
		b.cur.FreezeEnd, b.cur.HasFreezeEnd = b.now-b.cur.Start, true
	}
	for _, p := range players {
		if !p.tracked() {
			continue
		}
		rp := b.roundPlayer(b.cur, p)
		rp.Team = b.playerTeam[p.SteamID]
		if p.Side != SideNone {
			rp.Side = p.Side
		}
	}
}

// rewindTo handles rounds being replayed. A restart (back to round 1) discards everything
// before it, which also drops knife rounds and warmup-like rounds before "live". Restoring an
// earlier round marks the aborted rounds as restored: kept, but excluded from stats.
func (b *Builder) rewindTo(number int) {
	if len(b.rounds) == 0 || number > b.rounds[len(b.rounds)-1].Number {
		return
	}
	if number == 1 {
		b.rounds = nil
		b.playerTeam = map[uint64]int{}
		b.teamsKnown = false
		for id, m := range b.onTeam {
			m.team = -1
			b.onTeam[id] = m
		}
		return
	}
	for _, r := range b.rounds {
		if r.Number >= number && !r.Restored {
			r.Restored = true
		}
	}
}

// assignTeams keeps team identity stable across halftime, manual side swaps, stand-ins and team
// switches. If most known players changed side, the teams swapped sides; a player whose side
// disagrees with their team's new side switched teams; new players join the team on their side.
func (b *Builder) assignTeams(players []Player) {
	if !b.teamsKnown {
		b.teamSide = [2]Side{SideCT, SideT}
		b.teamsKnown = true
	} else {
		flipped, kept := 0, 0
		for _, p := range players {
			team, known := b.playerTeam[p.SteamID]
			if !p.tracked() || !known || p.Side == SideNone {
				continue
			}
			if p.Side == b.teamSide[team] {
				kept++
			} else {
				flipped++
			}
		}
		if flipped > kept {
			b.teamSide[0], b.teamSide[1] = b.teamSide[1], b.teamSide[0]
		}
	}
	for _, p := range players {
		if p.tracked() && p.Side != SideNone {
			b.playerTeam[p.SteamID] = b.teamOnSide(p.Side)
		}
	}
}

func (b *Builder) teamOnSide(s Side) int {
	if b.teamSide[0] == s {
		return 0
	}
	return 1
}

// eventRound returns the round an event belongs to. Between a round's end and the next round's start
// (e.g. exit frags), that is the round that just ended. Before any round start, it opens an implicit,
// partially recorded round: the demo's recording began during a round.
func (b *Builder) eventRound() *Round {
	if b.cur != nil {
		return b.cur
	}
	if len(b.rounds) > 0 {
		return b.rounds[len(b.rounds)-1]
	}
	if !b.teamsKnown {
		b.teamSide = [2]Side{SideCT, SideT}
		b.teamsKnown = true
	}
	b.cur = &Round{Number: b.roundsPlayed + 1, WinnerTeam: -1, Start: b.now, Recording: RecordingPartial}
	return b.cur
}

// roundPlayer returns the player's row in round r, creating it on first sight.
func (b *Builder) roundPlayer(r *Round, p Player) *RoundPlayer {
	if p.Name != "" {
		b.names[p.SteamID] = p.Name
	}
	for _, rp := range r.Players {
		if rp.SteamID == p.SteamID {
			return rp
		}
	}
	team, known := b.playerTeam[p.SteamID]
	if !known && p.Side != SideNone {
		team = b.teamOnSide(p.Side)
		b.playerTeam[p.SteamID] = team
	}
	side := p.Side
	if side == SideNone {
		side = b.teamSide[team]
	}
	rp := &RoundPlayer{SteamID: p.SteamID, Team: team, Side: side}
	r.Players = append(r.Players, rp)
	return rp
}

func (b *Builder) Kill(k Kill) {
	r := b.eventRound()
	teamKill := k.Killer.tracked() && k.Victim.Side != SideNone && k.Killer.Side == k.Victim.Side &&
		k.Killer.SteamID != k.Victim.SteamID

	if k.Victim.tracked() {
		b.aimDeath(k.Victim.SteamID)
		b.roundPlayer(r, k.Victim).Deaths++
		if b.buy != nil {
			b.buy.dead[k.Victim.SteamID] = true
		}
	}
	if k.Killer.tracked() && k.Killer.SteamID != k.Victim.SteamID {
		rp := b.roundPlayer(r, k.Killer)
		if teamKill {
			rp.TeamKills++
		} else {
			rp.Kills++
			if k.Headshot {
				rp.HeadshotKills++
			}
		}
	}
	if k.Assister.tracked() && k.Assister.Side != k.Victim.Side {
		b.roundPlayer(r, k.Assister).Assists++
	}
	if k.Weapon == "molotov" || k.Weapon == "incgrenade" {
		k.Weapon = "inferno" // the kill feed shows burns with the fire icon
	}
	r.Kills = append(r.Kills, KillRecord{Kill: k, TimeInRound: b.now - r.Start, TeamKill: teamKill})
	if b.cur == r {
		b.clutch(r, k.Alive)
	}
}

// Damage records health damage dealt to an enemy; damage to teammates or oneself is ignored.
// weapon is the CS2 icon name of what dealt it. HE grenades and fire also count as utility damage,
// as on CS2's scoreboard; a grenade merely hitting someone doesn't.
func (b *Builder) Damage(attacker, victim Player, amount int, weapon string) {
	r := b.eventRound()
	if !attacker.tracked() || attacker.Side == SideNone || attacker.Side == victim.Side {
		return
	}
	b.aimDamage(attacker, victim, weapon)
	rp := b.roundPlayer(r, attacker)
	rp.Damage += amount
	switch weapon {
	case "hegrenade", "molotov", "incgrenade":
		rp.UtilityDamage += amount
	}
	if victim.tracked() {
		b.roundPlayer(r, victim)
	}
}

// Hurt records a hit for round swing: any damage to a player, enemies' or not. Damage keeps
// the scoreboard's totals.
func (b *Builder) Hurt(h Hit) {
	r := b.eventRound()
	r.Hits = append(r.Hits, HitRecord{Hit: h, TimeInRound: b.now - r.Start})
}

// FlashEvent records a flashbang reaching a player, whatever the scoreboard counts (Flashed).
func (b *Builder) FlashEvent(f Flash) {
	r := b.eventRound()
	r.Flashes = append(r.Flashes, FlashRecord{Flash: f, TimeInRound: b.now - r.Start})
}

// Throw records a grenade thrown during the round.
func (b *Builder) Throw(t Throw) {
	r := b.eventRound()
	r.Throws = append(r.Throws, ThrowRecord{Throw: t, TimeInRound: b.now - r.Start})
}

// Bomb records the bomb being planted, defused or exploding.
func (b *Builder) Bomb(kind BombKind, p Player, site string) {
	r := b.eventRound()
	r.Bomb = append(r.Bomb, BombRecord{Kind: kind, Player: p, Site: site, TimeInRound: b.now - r.Start})
}

// Flashed records a flashbang blinding victim. angle is between the victim's view and the
// flashbang, in degrees. CS2's scoreboard rule, measured against its own counter: a flash
// counts when it goes off in front of the victim (under 90°), for any blind duration. Self-flashes
// and players already dead are ignored.
func (b *Builder) Flashed(attacker, victim Player, duration time.Duration, angle float64) {
	r := b.eventRound()
	if duration <= 0 || angle >= 90 || !attacker.tracked() || attacker.Side == SideNone ||
		victim.Side == SideNone || attacker.SteamID == victim.SteamID {
		return
	}
	if victim.tracked() && b.roundPlayer(r, victim).Deaths > 0 {
		return
	}
	rp := b.roundPlayer(r, attacker)
	if attacker.Side == victim.Side {
		rp.TeammatesFlashed++
	} else {
		rp.EnemiesFlashed++
		rp.EnemyBlindTime += duration
	}
}

// RoundEnd closes the current round. winner is the winning side (SideNone for a draw or no result).
func (b *Builder) RoundEnd(winner Side, reason EndReason) {
	if b.cur == nil {
		return // a round end with nothing recorded, e.g. right at the start of a demo
	}
	team := -1
	if winner != SideNone {
		team = b.teamOnSide(winner)
	}
	b.closeRound(team, winner, reason)
}

func (b *Builder) closeRound(winnerTeam int, winnerSide Side, reason EndReason) {
	b.BuyPeriodEnd()
	b.aimRoundEnd()
	r := b.cur
	b.cur = nil
	r.WinnerTeam = winnerTeam
	for i := range r.Clutches {
		r.Clutches[i].Won = r.Clutches[i].Team == winnerTeam
	}
	r.WinnerSide = winnerSide
	r.EndReason = reason
	r.End = b.now
	for team := 0; team < 2; team++ {
		r.ScoresAfter[team] = b.startScore[b.teamSide[team]]
	}
	if winnerTeam >= 0 {
		r.ScoresAfter[winnerTeam]++
	}
	b.rounds = append(b.rounds, r)
}

// Finish closes a round left open by the end of the demo as partially recorded, without a result.
func (b *Builder) Finish() *Result {
	if b.cur != nil {
		b.cur.Recording = RecordingPartial
		b.closeRound(-1, SideNone, EndUnknown)
	}
	return b.result()
}
