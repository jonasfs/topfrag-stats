// Package parser turns one demo file into a ParseResult: it detects the format, runs the
// matching adapter (demoinfocs v3 for CSGO, v5 for CS2) into the match builder, and converts
// the builder's result for the daemon.
package parser

import (
	"bufio"
	"bytes"
	"compress/bzip2"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"runtime/debug"
	"sort"
	"sync/atomic"

	"github.com/klauspost/compress/zstd"
	"google.golang.org/protobuf/types/known/durationpb"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/parser/cs2"
	"topfrag.org/tfparser/core/internal/parser/csgo"
	"topfrag.org/tfparser/core/internal/parser/match"
	"topfrag.org/tfparser/core/internal/parser/version"
)

// Version is the parser version, see package version.
const Version = version.Parser

// ErrUnknownFormat means the file is neither a CSGO nor a CS2 demo.
var ErrUnknownFormat = errors.New("not a CSGO or CS2 demo")

type format int

const (
	formatUnknown format = iota
	formatCSGO
	formatCS2
)

// openFile is replaced in tests to simulate failing reads.
var openFile = func(path string) (io.ReadCloser, error) { return os.Open(path) }

// Parse reads the demo at path. A truncated demo still yields a result, with a warning.
func Parse(path string) (*parsev1.ParseResult, error) {
	return parse(path, &Progress{})
}

func parse(path string, progress *Progress) (*parsev1.ParseResult, error) {
	b := match.NewBuilder()
	game, module, warning, err := read(path, progress, b)
	if err != nil {
		return nil, err
	}
	res := convert(b.Finish())
	res.ParserVersion = Version
	res.DemoinfocsVersion = moduleVersion(module)
	res.Game = game
	res.Warning = warning
	// A truncated demo doesn't cover the whole match, even if it was cut between two rounds.
	res.Partial = res.Partial || warning != ""
	return res, nil
}

// read parses the demo at path into b. A truncated demo isn't an error: its warning says so.
func read(path string, progress *Progress, b *match.Builder) (game tfparserv1.Game, module, warning string, err error) {
	f, err := openFile(path)
	if err != nil {
		return 0, "", "", &fileError{err}
	}
	defer f.Close()

	r, closeReader, err := decompress(bufio.NewReaderSize(&countingReader{f, progress}, 1<<20))
	if err != nil {
		return 0, "", "", err
	}
	defer closeReader()
	magic, err := r.Peek(8)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return 0, "", "", ErrUnknownFormat // shorter than any header
	} else if err != nil {
		return 0, "", "", fmt.Errorf("reading header: %w", err)
	}

	switch detect(magic) {
	case formatCSGO:
		game, module = tfparserv1.Game_GAME_CSGO, "github.com/markus-wa/demoinfocs-golang/v3"
		err = csgo.Read(r, b, &progress.Tick)
	case formatCS2:
		game, module = tfparserv1.Game_GAME_CS2, "github.com/markus-wa/demoinfocs-golang/v5"
		err = cs2.Read(r, b, &progress.Tick)
	default:
		return 0, "", "", ErrUnknownFormat
	}
	if errors.Is(err, match.ErrTruncated) {
		warning, err = err.Error(), nil
	}
	return game, module, warning, err
}

// decompress reads .zst (as FACEIT serves demos), .bz2 and .gz demos on the fly, without changing
// the file; anything else is passed through. Formats are told apart by their magic bytes, not
// the file name.
func decompress(r *bufio.Reader) (*bufio.Reader, func(), error) {
	magic, _ := r.Peek(4)
	switch {
	case bytes.HasPrefix(magic, []byte{0x28, 0xb5, 0x2f, 0xfd}):
		// One goroutine and low-memory mode: parsing, not decompression, is the bottleneck.
		z, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true))
		if err != nil {
			return nil, nil, fmt.Errorf("reading zstd: %w", err)
		}
		return bufio.NewReaderSize(z, 1<<20), z.Close, nil
	case bytes.HasPrefix(magic, []byte{0x1f, 0x8b}):
		g, err := gzip.NewReader(r)
		if err != nil {
			return nil, nil, fmt.Errorf("reading gzip: %w", err)
		}
		return bufio.NewReaderSize(g, 1<<20), func() { g.Close() }, nil
	case bytes.HasPrefix(magic, []byte("BZh")):
		return bufio.NewReaderSize(bzip2.NewReader(r), 1<<20), func() {}, nil
	}
	return r, func() {}, nil
}

func detect(magic []byte) format {
	switch string(magic) {
	case "HL2DEMO\x00":
		return formatCSGO
	case "PBDEMS2\x00":
		return formatCS2
	}
	return formatUnknown
}

// moduleVersion reports the version of a dependency compiled into this binary, recorded with each parse.
func moduleVersion(path string) string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "unknown"
	}
	for _, dep := range info.Deps {
		if dep.Path == path {
			return dep.Version
		}
	}
	return "unknown"
}

func convert(m *match.Result) *parsev1.ParseResult {
	res := &parsev1.ParseResult{
		Map:                m.Map,
		ServerName:         m.ServerName,
		Duration:           durationpb.New(m.Duration),
		Partial:            m.Partial,
		FirstRecordedRound: int32(m.FirstRecordedRound),
		LastRecordedRound:  int32(m.LastRecordedRound),
		Source:             source(m.Source),
		Mode:               mode(m.Mode),
		MatchSource:        matchSource(m.MatchSource),
	}
	for _, t := range m.Teams {
		res.Teams = append(res.Teams, &parsev1.Team{Name: t.Name, FinalSide: side(t.FinalSide), Score: int32(t.Score)})
	}
	for _, p := range m.Players {
		res.Players = append(res.Players, &parsev1.Player{
			SteamId: p.SteamID,
			Name:    p.Name,
			Team:    int32(p.Team),
			Totals: &parsev1.Totals{
				RoundsPlayed:     int32(p.Totals.RoundsPlayed),
				Kills:            int32(p.Totals.Kills),
				Deaths:           int32(p.Totals.Deaths),
				Assists:          int32(p.Totals.Assists),
				Damage:           int32(p.Totals.Damage),
				HeadshotKills:    int32(p.Totals.HeadshotKills),
				TeamKills:        int32(p.Totals.TeamKills),
				KastRounds:       int32(p.Totals.KASTRounds),
				EnemiesFlashed:   int32(p.Totals.EnemiesFlashed),
				TeammatesFlashed: int32(p.Totals.TeammatesFlashed),
				OpeningKills:     int32(p.Totals.OpeningKills),
				OpeningDeaths:    int32(p.Totals.OpeningDeaths),
				Clutches:         int32(p.Totals.Clutches),
				ClutchesWon:      int32(p.Totals.ClutchesWon),
				RoundsWith_1K:    int32(p.Totals.MultiKills[0]),
				RoundsWith_2K:    int32(p.Totals.MultiKills[1]),
				RoundsWith_3K:    int32(p.Totals.MultiKills[2]),
				RoundsWith_4K:    int32(p.Totals.MultiKills[3]),
				RoundsWith_5K:    int32(p.Totals.MultiKills[4]),
				UtilityDamage:    int32(p.Totals.UtilityDamage),
				Mvps:             int32(p.Totals.MVPs),
				Score:            int32(p.Totals.Score),
				EnemyBlindTime:   durationpb.New(p.Totals.EnemyBlindTime),
				Shots:            int32(p.Totals.Shots),
				BadShots:         int32(p.Totals.BadShots),
			},
			Rank: rank(p.Rank),
		})
	}
	for _, p := range m.Absent {
		res.Absent = append(res.Absent, &parsev1.AbsentPlayer{SteamId: p.SteamID, Name: p.Name, Team: int32(p.Team)})
	}
	for i, r := range m.Rounds {
		round := &parsev1.Round{
			Number:      int32(r.Number),
			WinnerTeam:  int32(r.WinnerTeam),
			WinnerSide:  side(r.WinnerSide),
			EndReason:   endReason(r.EndReason),
			ScoresAfter: []int32{int32(r.ScoresAfter[0]), int32(r.ScoresAfter[1])},
			Restored:    r.Restored,
			Recording:   recording(r.Recording),
			Duration:    durationpb.New(r.End - r.Start),
			BuyTypes:    []tfparserv1.BuyType{buyType(r.BuyTypes[0]), buyType(r.BuyTypes[1])},
			Signature:   r.Signature,
		}
		for _, rp := range r.Players {
			round.Players = append(round.Players, &parsev1.RoundPlayer{
				SteamId:          rp.SteamID,
				Team:             int32(rp.Team),
				Side:             side(rp.Side),
				Kills:            int32(rp.Kills),
				Deaths:           int32(rp.Deaths),
				Assists:          int32(rp.Assists),
				Damage:           int32(rp.Damage),
				HeadshotKills:    int32(rp.HeadshotKills),
				Survived:         rp.Deaths == 0,
				Traded:           rp.Traded,
				Kast:             rp.KAST,
				EnemiesFlashed:   int32(rp.EnemiesFlashed),
				TeammatesFlashed: int32(rp.TeammatesFlashed),
				OpeningKill:      rp.OpeningKill,
				OpeningDeath:     rp.OpeningDeath,
				UtilityDamage:    int32(rp.UtilityDamage),
				Mvp:              rp.MVP,
				Economy:          economy(rp.Economy),
				Gifts:            gifts(rp.Economy),
				Score:            int32(rp.Score),
				EnemyBlindTime:   durationpb.New(rp.EnemyBlindTime),
				GunShots:         gunShots(rp.GunShots),
			})
		}
		if r.HasFreezeEnd {
			round.FreezeTime = durationpb.New(r.FreezeEnd)
		}
		for _, h := range r.Hits {
			round.Hits = append(round.Hits, &parsev1.Hit{
				TimeInRound: durationpb.New(h.TimeInRound), AttackerSteamId: h.Attacker.SteamID, VictimSteamId: h.Victim.SteamID,
				AttackerSide: side(h.Attacker.Side), VictimSide: side(h.Victim.Side),
				HealthDamage: int32(h.Health), ArmorDamage: int32(h.Armor), HealthAfter: int32(h.HealthAfter),
				HitGroup: int32(h.HitGroup), Weapon: h.Weapon, RawHealthDamage: int32(h.RawHealth),
			})
		}
		for _, e := range r.Bomb {
			round.BombEvents = append(round.BombEvents, &parsev1.BombEvent{
				Kind: parsev1.BombEvent_Kind(e.Kind), TimeInRound: durationpb.New(e.TimeInRound), SteamId: e.Player.SteamID, Site: e.Site,
			})
		}
		for _, f := range r.Flashes {
			fl := &parsev1.Flash{
				TimeInRound: durationpb.New(f.TimeInRound), ThrowerSteamId: f.Thrower.SteamID, VictimSteamId: f.Victim.SteamID,
				ThrowerSide: side(f.Thrower.Side), VictimSide: side(f.Victim.Side), Duration: durationpb.New(f.Duration),
				Angle: float32(f.Angle), VictimPosition: vector(f.VictimPos),
			}
			if f.VictimSpeed >= 0 {
				speed := float32(f.VictimSpeed)
				fl.VictimSpeed = &speed
			}
			round.Flashes = append(round.Flashes, fl)
		}
		for _, t := range r.Throws {
			round.Throws = append(round.Throws, &parsev1.Throw{
				TimeInRound: durationpb.New(t.TimeInRound), SteamId: t.Thrower.SteamID, Side: side(t.Thrower.Side),
				Grenade: t.Grenade, Position: vector(t.Pos),
			})
		}
		for _, sh := range r.Shots {
			shot := &parsev1.Shot{
				TimeInRound: durationpb.New(sh.TimeInRound), SteamId: sh.Shooter.SteamID, Side: side(sh.Shooter.Side),
				Weapon: sh.Weapon, MaxSpeed: float32(match.MaxSpeed(sh.Weapon, sh.Scoped)),
				OnGround: sh.OnGround, Crouched: sh.Crouched, Scoped: sh.Scoped, EnemyInView: sh.EnemyInView,
			}
			if sh.Speed >= 0 {
				speed := float32(sh.Speed)
				shot.Speed = &speed
			}
			round.Shots = append(round.Shots, shot)
		}
		for _, a := range r.Aims {
			enc := &parsev1.AimEncounter{
				TimeInRound: durationpb.New(a.TimeInRound), SteamId: a.Player.SteamID, EnemySteamId: a.Enemy.SteamID,
				Weapon: a.Weapon, Placement: float32(a.Placement),
			}
			if !math.IsNaN(a.Height) {
				h := float32(a.Height)
				enc.Height = &h
			}
			if a.TimeToDamage >= 0 {
				enc.TimeToDamage = durationpb.New(a.TimeToDamage)
			}
			round.AimEncounters = append(round.AimEncounters, enc)
		}
		for _, c := range r.Clutches {
			round.Clutches = append(round.Clutches, &parsev1.Clutch{
				SteamId: c.SteamID, Team: int32(c.Team), Side: side(c.Side), Versus: int32(c.Versus), Won: c.Won,
			})
		}
		res.Rounds = append(res.Rounds, round)
		for _, k := range r.Kills {
			kill := &parsev1.Kill{
				Round:           int32(r.Number),
				TimeInRound:     durationpb.New(k.TimeInRound),
				KillerSteamId:   k.Killer.SteamID,
				VictimSteamId:   k.Victim.SteamID,
				AssisterSteamId: k.Assister.SteamID,
				Weapon:          k.Weapon,
				Headshot:        k.Headshot,
				Wallbang:        k.Wallbang,
				FlashAssist:     k.FlashAssist,
				TeamKill:        k.TeamKill,
				Opening:         k.Opening,
				RoundIndex:      int32(i),
				VictimGrenades:  k.VictimGrenades,
				VictimWeapon:    k.VictimWeapon,
			}
			for _, o := range k.Positions {
				kill.Others = append(kill.Others, &parsev1.PlayerPosition{SteamId: o.SteamID, Side: side(o.Side), Position: vector(o.Pos)})
			}
			if k.HasKillerPos {
				kill.KillerPosition = vector(k.KillerPos)
			}
			if k.HasVictimPos {
				kill.VictimPosition = vector(k.VictimPos)
			}
			res.Kills = append(res.Kills, kill)
		}
	}
	return res
}

// gunShots lists a player's shots per gun, sorted by gun for a stable result.
func gunShots(m map[string]int) []*parsev1.GunShots {
	guns := make([]string, 0, len(m))
	for g := range m {
		guns = append(guns, g)
	}
	sort.Strings(guns)
	out := make([]*parsev1.GunShots, 0, len(guns))
	for _, g := range guns {
		out = append(out, &parsev1.GunShots{Weapon: g, Shots: int32(m[g])})
	}
	return out
}

func mode(m match.Mode) tfparserv1.GameMode {
	return map[match.Mode]tfparserv1.GameMode{
		match.ModePremier:     tfparserv1.GameMode_GAME_MODE_PREMIER,
		match.ModeCompetitive: tfparserv1.GameMode_GAME_MODE_COMPETITIVE,
		match.ModeWingman:     tfparserv1.GameMode_GAME_MODE_WINGMAN,
		match.ModeCasual:      tfparserv1.GameMode_GAME_MODE_CASUAL,
		match.ModeOther:       tfparserv1.GameMode_GAME_MODE_OTHER,
	}[m]
}

func matchSource(s match.MatchSource) tfparserv1.MatchSource {
	return map[match.MatchSource]tfparserv1.MatchSource{
		match.MatchValve:      tfparserv1.MatchSource_MATCH_SOURCE_VALVE,
		match.MatchFACEIT:     tfparserv1.MatchSource_MATCH_SOURCE_FACEIT,
		match.MatchGamersClub: tfparserv1.MatchSource_MATCH_SOURCE_GAMERSCLUB,
		match.MatchCommunity:  tfparserv1.MatchSource_MATCH_SOURCE_COMMUNITY,
	}[s] // a missing key (unknown) gives UNSPECIFIED
}

func source(s match.Source) parsev1.Source {
	switch s {
	case match.SourceServer:
		return parsev1.Source_SOURCE_SERVER
	case match.SourcePOV:
		return parsev1.Source_SOURCE_POV
	}
	return parsev1.Source_SOURCE_UNSPECIFIED
}

func rank(r *match.Rank) *tfparserv1.Rank {
	if r == nil {
		return nil
	}
	var change *int32
	if r.ChangeKnown {
		c := int32(r.Change)
		change = &c
	}
	if r.Kind == match.RankPremier {
		return &tfparserv1.Rank{Kind: &tfparserv1.Rank_Premier{Premier: &tfparserv1.PremierRating{Rating: int32(r.Value), Change: change}}}
	}
	ladder := map[match.RankKind]tfparserv1.SkillGroup_Ladder{
		match.RankCompetitive: tfparserv1.SkillGroup_LADDER_COMPETITIVE,
		match.RankWingman:     tfparserv1.SkillGroup_LADDER_WINGMAN,
		match.RankCSGO:        tfparserv1.SkillGroup_LADDER_CSGO_MATCHMAKING,
	}[r.Kind]
	return &tfparserv1.Rank{Kind: &tfparserv1.Rank_SkillGroup{SkillGroup: &tfparserv1.SkillGroup{Ladder: ladder, Level: int32(r.Value), Change: change}}}
}

func buyType(t match.BuyType) tfparserv1.BuyType {
	switch t {
	case match.BuyPistol:
		return tfparserv1.BuyType_BUY_TYPE_PISTOL
	case match.BuyEco:
		return tfparserv1.BuyType_BUY_TYPE_ECO
	case match.BuyForce:
		return tfparserv1.BuyType_BUY_TYPE_FORCE
	case match.BuyFull:
		return tfparserv1.BuyType_BUY_TYPE_FULL
	}
	return tfparserv1.BuyType_BUY_TYPE_UNSPECIFIED
}

func economy(e *match.Economy) *tfparserv1.Economy {
	if e == nil {
		return nil
	}
	return &tfparserv1.Economy{
		MoneyAtStart:     int32(e.MoneyAtStart),
		MoneySpent:       int32(e.MoneySpent),
		EquipmentValue:   int32(e.EquipmentValue),
		PrimaryWeapon:    e.Primary,
		SecondaryWeapon:  e.Secondary,
		Armor:            e.Armor,
		Helmet:           e.Helmet,
		DefuseKit:        e.DefuseKit,
		Grenades:         e.Grenades,
		SpentOnTeammates: int32(e.SpentOnTeammates),
	}
}

func gifts(e *match.Economy) []*parsev1.Gift {
	if e == nil {
		return nil
	}
	var out []*parsev1.Gift
	for _, g := range e.Gifts {
		out = append(out, &parsev1.Gift{Item: g.Name, BuyerSteamId: g.Buyer, Count: int32(g.Count)})
	}
	return out
}

func side(s match.Side) tfparserv1.Side {
	switch s {
	case match.SideCT:
		return tfparserv1.Side_SIDE_CT
	case match.SideT:
		return tfparserv1.Side_SIDE_T
	}
	return tfparserv1.Side_SIDE_UNSPECIFIED
}

func endReason(r match.EndReason) tfparserv1.RoundEndReason {
	switch r {
	case match.EndElimination:
		return tfparserv1.RoundEndReason_ROUND_END_REASON_ELIMINATION
	case match.EndBombExploded:
		return tfparserv1.RoundEndReason_ROUND_END_REASON_BOMB_EXPLODED
	case match.EndBombDefused:
		return tfparserv1.RoundEndReason_ROUND_END_REASON_BOMB_DEFUSED
	case match.EndTimeRanOut:
		return tfparserv1.RoundEndReason_ROUND_END_REASON_TIME_RAN_OUT
	case match.EndSurrender:
		return tfparserv1.RoundEndReason_ROUND_END_REASON_SURRENDER
	case match.EndOther:
		return tfparserv1.RoundEndReason_ROUND_END_REASON_OTHER
	}
	return tfparserv1.RoundEndReason_ROUND_END_REASON_UNSPECIFIED
}

func recording(r match.Recording) tfparserv1.RoundRecording {
	if r == match.RecordingPartial {
		return tfparserv1.RoundRecording_ROUND_RECORDING_PARTIAL
	}
	return tfparserv1.RoundRecording_ROUND_RECORDING_FULL
}

func vector(v match.Vector) *tfparserv1.Vector3 {
	return &tfparserv1.Vector3{X: float32(v.X), Y: float32(v.Y), Z: float32(v.Z)}
}

// Compile-time check that the adapters accept any reader.
var _ = []func(io.Reader, *match.Builder, *atomic.Int32) error{csgo.Read, cs2.Read}

// Libraries names the demoinfocs versions this parser is built with, e.g. "v3 v3.3.1, v5 v5.3.0":
// a failure recorded with other versions is worth one more try, since a library update can fix
// demos a game update broke.
func Libraries() string {
	return "v3 " + moduleVersion("github.com/markus-wa/demoinfocs-golang/v3") + ", v5 " + moduleVersion("github.com/markus-wa/demoinfocs-golang/v5")
}
