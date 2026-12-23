// Package matchinfo reads the Game Coordinator's match info (CDataGCCStrike15_v2_MatchInfo, CS2's
// .dem.info file), decoded by hand so the daemon doesn't link Valve's protobufs. It gives what
// a match without its demo shows: the players' kills, assists, deaths and score, the result.
package matchinfo

import (
	"errors"
	"time"

	"google.golang.org/protobuf/encoding/protowire"
)

// steamID64Base turns a 32-bit account ID into a SteamID64 (individual accounts, public universe).
const steamID64Base = 76561197960265728

// Info is a match as the Game Coordinator reports it at its end.
type Info struct {
	MatchID  uint64
	PlayedAt time.Time
	Duration time.Duration
	Scores   [2]int32 // team 0 is the first half of the players
	Wingman  bool     // the queue's game type; Premier and Competitive can't be told apart
	Players  []Player
}

// Player is one player's totals. The Game Coordinator's totals lag the match's very end a little
// (32 demos against their parse): kills are exact, but assists can be 1
// short, deaths 2 and the score 6.
type Player struct {
	SteamID                       uint64
	Team                          int32
	Kills, Assists, Deaths, Score int32
	MVPs                          int32
	Headshots                     int32 // of the kills; exact (177 matches)
}

var ErrInvalid = errors.New("not a match info")

// Field numbers of CDataGCCStrike15_v2_MatchInfo and CMsgGCCStrike15_v2_MatchmakingServerRoundStats.
const (
	fieldMatchID   = 1
	fieldMatchTime = 2
	fieldRounds    = 5

	roundReservation = 2
	roundKills       = 5
	roundAssists     = 6
	roundDeaths      = 7
	roundScores      = 8
	roundTeamScores  = 12
	roundDuration    = 15
	roundHeadshots   = 17
	roundMVPs        = 21

	reservationAccounts = 1
	reservationGameType = 2
)

// The reservation's game type: its low 4 bits are 0xa in Wingman queues and 0x8 in Premier and
// Competitive ones alike (over 581 CS2 demos). The other bits name a
// map, but in Premier it's not the one picked: not used.
const (
	gameTypeModeMask = 0xf
	gameTypeWingman  = 0xa
)

// Decode reads a match info. The round stats are cumulative: the last round with players holds the
// match's totals.
func Decode(b []byte) (*Info, error) {
	info := &Info{}
	var last *round
	err := fields(b, func(num protowire.Number, v []byte, u uint64) error {
		switch num {
		case fieldMatchID:
			info.MatchID = u
		case fieldMatchTime:
			info.PlayedAt = time.Unix(int64(u), 0)
		case fieldRounds:
			r, err := decodeRound(v)
			if err != nil {
				return err
			}
			if len(r.accounts) > 0 {
				last = r
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if last == nil {
		return nil, ErrInvalid
	}
	info.Duration = time.Duration(last.duration) * time.Second
	info.Wingman = last.gameType&gameTypeModeMask == gameTypeWingman
	for i := range 2 {
		if i < len(last.teamScores) {
			info.Scores[i] = int32(last.teamScores[i])
		}
	}
	at := func(s []uint64, i int) int32 {
		if i < len(s) {
			return int32(s[i])
		}
		return 0
	}
	// Five slots per team, the first five team 0; Wingman leaves 3 of each empty (account 0).
	half := len(last.accounts) / 2
	for i, acc := range last.accounts {
		if acc == 0 {
			continue
		}
		p := Player{SteamID: steamID64Base + acc, Kills: at(last.kills, i), Assists: at(last.assists, i),
			Deaths: at(last.deaths, i), Score: at(last.scores, i), MVPs: at(last.mvps, i), Headshots: at(last.headshots, i)}
		if i >= half {
			p.Team = 1
		}
		info.Players = append(info.Players, p)
	}
	return info, nil
}

type round struct {
	accounts                             []uint64
	gameType, duration                   uint64
	kills, assists, deaths, scores, mvps []uint64
	headshots                            []uint64
	teamScores                           []uint64
}

func decodeRound(b []byte) (*round, error) {
	r := &round{}
	err := fields(b, func(num protowire.Number, v []byte, u uint64) error {
		switch num {
		case roundReservation:
			r.accounts = nil
			return fields(v, func(num protowire.Number, v []byte, u uint64) error {
				switch num {
				case reservationAccounts:
					r.accounts = appendValues(r.accounts, v, u)
				case reservationGameType:
					r.gameType = u
				}
				return nil
			})
		case roundKills:
			r.kills = appendValues(r.kills, v, u)
		case roundAssists:
			r.assists = appendValues(r.assists, v, u)
		case roundDeaths:
			r.deaths = appendValues(r.deaths, v, u)
		case roundScores:
			r.scores = appendValues(r.scores, v, u)
		case roundMVPs:
			r.mvps = appendValues(r.mvps, v, u)
		case roundHeadshots:
			r.headshots = appendValues(r.headshots, v, u)
		case roundTeamScores:
			r.teamScores = appendValues(r.teamScores, v, u)
		case roundDuration:
			r.duration = u
		}
		return nil
	})
	return r, err
}

// appendValues adds a repeated number's value: one varint, or several packed in v.
func appendValues(to []uint64, v []byte, u uint64) []uint64 {
	if v == nil {
		return append(to, u)
	}
	for len(v) > 0 {
		x, n := protowire.ConsumeVarint(v)
		if n < 0 {
			break
		}
		to = append(to, x)
		v = v[n:]
	}
	return to
}

// fields calls fn for each field: v holds a length-delimited value (nil otherwise), u a varint.
func fields(b []byte, fn func(num protowire.Number, v []byte, u uint64) error) error {
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return ErrInvalid
		}
		b = b[n:]
		var v []byte
		var u uint64
		switch typ {
		case protowire.VarintType:
			u, n = protowire.ConsumeVarint(b)
		case protowire.BytesType:
			v, n = protowire.ConsumeBytes(b)
			if v == nil {
				v = []byte{}
			}
		default:
			n = protowire.ConsumeFieldValue(num, typ, b)
		}
		if n < 0 {
			return ErrInvalid
		}
		b = b[n:]
		if err := fn(num, v, u); err != nil {
			return err
		}
	}
	return nil
}
