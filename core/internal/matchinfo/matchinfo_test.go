package matchinfo

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/encoding/protowire"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/parser"
)

// info builds a match info like the Game Coordinator's: rounds with cumulative stats, the
// players only in some of them.
func info(rounds ...[]byte) []byte {
	b := protowire.AppendTag(nil, fieldMatchID, protowire.VarintType)
	b = protowire.AppendVarint(b, 3800000000000000002)
	b = protowire.AppendTag(b, fieldMatchTime, protowire.VarintType)
	b = protowire.AppendVarint(b, 1794431979)
	for _, r := range rounds {
		b = protowire.AppendTag(b, fieldRounds, protowire.BytesType)
		b = protowire.AppendBytes(b, r)
	}
	return b
}

func roundStats(accounts []uint64, gameType uint64, kills []uint64, packed bool, teams [2]uint64) []byte {
	var res []byte
	for _, a := range accounts {
		res = protowire.AppendTag(res, reservationAccounts, protowire.VarintType)
		res = protowire.AppendVarint(res, a)
	}
	res = protowire.AppendTag(res, reservationGameType, protowire.VarintType)
	res = protowire.AppendVarint(res, gameType)
	b := protowire.AppendTag(nil, roundReservation, protowire.BytesType)
	b = protowire.AppendBytes(b, res)
	if packed {
		var p []byte
		for _, k := range kills {
			p = protowire.AppendVarint(p, k)
		}
		b = protowire.AppendTag(b, roundKills, protowire.BytesType)
		b = protowire.AppendBytes(b, p)
	} else {
		for _, k := range kills {
			b = protowire.AppendTag(b, roundKills, protowire.VarintType)
			b = protowire.AppendVarint(b, k)
		}
	}
	for _, s := range teams {
		b = protowire.AppendTag(b, roundTeamScores, protowire.VarintType)
		b = protowire.AppendVarint(b, s)
	}
	b = protowire.AppendTag(b, roundDuration, protowire.VarintType)
	return protowire.AppendVarint(b, 1600)
}

func TestDecode(t *testing.T) {
	accounts := []uint64{1, 2, 0, 0, 0, 3, 4, 0, 0, 0} // Wingman: 2 of each team's 5 slots
	for _, packed := range []bool{false, true} {
		got, err := Decode(info(
			roundStats(accounts, 0x200a, []uint64{1, 0, 0, 0, 0, 0, 0, 0, 0, 0}, packed, [2]uint64{1, 0}),
			roundStats(accounts, 0x200a, []uint64{9, 5, 0, 0, 0, 3, 2, 0, 0, 0}, packed, [2]uint64{9, 7}),
			roundStats(nil, 0, nil, packed, [2]uint64{}), // a round without players: not the totals
		))
		if err != nil {
			t.Fatal(err)
		}
		if got.MatchID != 3800000000000000002 || got.PlayedAt.Unix() != 1794431979 || got.Scores != [2]int32{9, 7} ||
			!got.Wingman || got.Duration.Seconds() != 1600 || len(got.Players) != 4 {
			t.Fatalf("packed %v: %+v", packed, got)
		}
		if p := got.Players[2]; p.SteamID != steamID64Base+3 || p.Kills != 3 || p.Team != 1 || got.Players[1].Team != 0 {
			t.Errorf("packed %v: player 3 = %+v", packed, p)
		}
	}
	if got, err := Decode(info(roundStats([]uint64{1, 2}, 0x8008, nil, false, [2]uint64{}))); err != nil || got.Wingman {
		t.Errorf("Premier or Competitive: %+v, %v", got, err)
	}
	for _, bad := range [][]byte{nil, []byte("not protobuf at all"), info()} {
		if _, err := Decode(bad); err == nil {
			t.Errorf("Decode(%q) succeeded", bad)
		}
	}
}

// TestRealInfo compares the match info next to each CS2 demo under $TFPARSER_TEST_DEMOS with the
// parsed demo: the same players on the same teams with the same kills and team scores; assists,
// deaths and score lag the end a little (see Player).
// Needs the protobuf conflict flag (see the Makefile).
func TestRealInfo(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_DEMOS")
	if dir == "" {
		t.Skip("set TFPARSER_TEST_DEMOS to a folder of demos to run this test")
	}
	checked := 0
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".dem") {
			return nil
		}
		real, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil
		}
		b, err := os.ReadFile(real + ".info")
		if err != nil {
			return nil
		}
		checked++
		t.Run(filepath.Base(path), func(t *testing.T) {
			got, err := Decode(b)
			if err != nil {
				t.Fatal(err)
			}
			res, err := parser.Parse(real)
			if err != nil {
				t.Fatal(err)
			}
			if res.GetGame() != tfparserv1.Game_GAME_CS2 {
				// Only CS2 matches are downloaded. CSGO's info counts assists differently (4 short
				// of the scoreboard for a player in a 2022 demo).
				t.Skip("CSGO")
			}
			// The info's team 0 is the parse's team with the same final score.
			parsed := map[uint64]*parsev1.Player{}
			for _, p := range res.GetPlayers() {
				parsed[p.GetSteamId()] = p
			}
			if wingman := res.GetMode() == tfparserv1.GameMode_GAME_MODE_WINGMAN; got.Wingman != wingman {
				t.Errorf("wingman %v, parsed mode %v", got.Wingman, res.GetMode())
			}
			var teamOf [2]int32
			for _, p := range got.Players {
				pp := parsed[p.SteamID]
				if pp == nil {
					t.Errorf("%d isn't in the demo", p.SteamID)
					continue
				}
				teamOf[p.Team] = pp.GetTeam()
				tot := pp.GetTotals()
				abs := func(v int32) int32 { return max(v, -v) }
				if p.Kills != tot.GetKills() || abs(p.Assists-tot.GetAssists()) > 1 || abs(p.Deaths-tot.GetDeaths()) > 2 ||
					abs(p.Score-tot.GetScore()) > 8 {
					t.Errorf("%s: info %d/%d/%d score %d, demo %d/%d/%d score %d", pp.GetName(), p.Kills, p.Assists, p.Deaths, p.Score,
						tot.GetKills(), tot.GetAssists(), tot.GetDeaths(), tot.GetScore())
				}
			}
			for i, s := range got.Scores {
				if ps := res.GetTeams()[teamOf[i]].GetScore(); ps != s {
					t.Errorf("team %d: info score %d, demo %d", i, s, ps)
				}
			}
			if teamOf[0] == teamOf[1] {
				t.Errorf("both halves of the players are on team %d", teamOf[0])
			}
		})
		return nil
	})
	if checked == 0 {
		t.Skip("no demo with a .info file")
	}
}
