package parser

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// TestRealDemos parses every .dem file under $TFPARSER_TEST_DEMOS and checks invariants that hold
// for complete, ordinary matches. Demos can't live in the repository, so the test is skipped without
// the variable. Run with the protobuf conflict flag (see the Makefile).
func TestRealDemos(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_DEMOS")
	if dir == "" {
		t.Skip("set TFPARSER_TEST_DEMOS to a folder of demos to run this test")
	}
	var files []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".dem") {
			files = append(files, path)
		}
		return nil
	})
	if len(files) == 0 {
		t.Fatalf("no .dem files under %s", dir)
	}

	for _, f := range files {
		t.Run(filepath.Base(f), func(t *testing.T) {
			res, err := Parse(f)
			if err != nil {
				t.Fatal(err)
			}
			if res.GetPartial() {
				t.Errorf("marked partial (rounds %d-%d)", res.GetFirstRecordedRound(), res.GetLastRecordedRound())
			}

			decided := 0
			for _, r := range res.GetRounds() {
				if !r.GetRestored() && r.GetWinnerTeam() >= 0 {
					decided++
				}
			}
			score := res.GetTeams()[0].GetScore() + res.GetTeams()[1].GetScore()
			if int(score) != decided {
				t.Errorf("score %d-%d but %d decided rounds", res.GetTeams()[0].GetScore(), res.GetTeams()[1].GetScore(), decided)
			}

			var perTeam [2]int
			for _, p := range res.GetPlayers() {
				perTeam[p.GetTeam()]++
			}
			if perTeam != [2]int{5, 5} {
				t.Errorf("players per team = %v, want 5 vs 5", perTeam)
			}

			// Every kill has a victim: a tracked player or a bot (bots aren't players, e.g. one
			// taking over a disconnected player's slot in CSGO matchmaking).
			kills, deaths := 0, 0
			for _, p := range res.GetPlayers() {
				kills += int(p.GetTotals().GetKills())
				deaths += int(p.GetTotals().GetDeaths())
			}
			restored := map[int32]bool{}
			for _, r := range res.GetRounds() {
				restored[r.GetNumber()] = r.GetRestored()
			}
			for _, k := range res.GetKills() {
				if k.GetVictimSteamId() == 0 && !k.GetTeamKill() && !restored[k.GetRound()] {
					deaths++
				}
			}
			if kills > deaths {
				t.Errorf("%d kills but only %d deaths (bots included)", kills, deaths)
			}

			// No game counter for blind time: at least it can't exceed the longest flash per enemy
			// flashed.
			for _, pl := range res.GetPlayers() {
				tot := pl.GetTotals()
				if blind := tot.GetEnemyBlindTime().AsDuration(); blind > time.Duration(tot.GetEnemiesFlashed())*6*time.Second || blind < 0 {
					t.Errorf("%s: blind %v for %d enemies flashed", pl.GetName(), blind, tot.GetEnemiesFlashed())
				}
			}

			// Every fully recorded round has a buy period; spending on teammates is part of spending.
			// Some 2013 demos lack the spending counter: no economy in the whole demo then.
			var short []int32
			anyEconomy := false
			for _, r := range res.GetRounds() {
				if r.GetRecording() != tfparserv1.RoundRecording_ROUND_RECORDING_FULL {
					continue
				}
				withEconomy := 0
				teams := map[uint64]int32{}
				for _, rp := range r.GetPlayers() {
					teams[rp.GetSteamId()] = rp.GetTeam()
				}
				for _, rp := range r.GetPlayers() {
					e := rp.GetEconomy()
					if e == nil {
						continue
					}
					withEconomy++
					if e.GetSpentOnTeammates() > e.GetMoneySpent() || e.GetMoneySpent() < 0 {
						t.Errorf("round %d: player %d spent %d, %d of it on teammates", r.GetNumber(), rp.GetSteamId(), e.GetMoneySpent(), e.GetSpentOnTeammates())
					}
					for _, g := range rp.GetGifts() {
						if team, ok := teams[g.GetBuyerSteamId()]; !ok || team != rp.GetTeam() || g.GetBuyerSteamId() == rp.GetSteamId() {
							t.Errorf("round %d: player %d has a %s from %d, not a teammate", r.GetNumber(), rp.GetSteamId(), g.GetItem(), g.GetBuyerSteamId())
						}
					}
				}
				anyEconomy = anyEconomy || withEconomy > 0
				if withEconomy < 8 {
					short = append(short, r.GetNumber())
				}
			}
			if anyEconomy && len(short) > 0 {
				t.Errorf("rounds %v: fewer than 8 players have an economy", short)
			}
			checkRoundEvents(t, res)
		})
	}
}

// checkRoundEvents checks round swing's events against what the demo already says: each
// player's hits on enemies add up to their damage, and the bomb's events match how rounds ended.
func checkRoundEvents(t *testing.T, res *parsev1.ParseResult) {
	t.Helper()
	planted, hits := 0, 0
	for _, r := range res.GetRounds() {
		full := r.GetRecording() == tfparserv1.RoundRecording_ROUND_RECORDING_FULL
		if full && r.GetFreezeTime() == nil {
			t.Errorf("round %d: fully recorded without freeze time", r.GetNumber())
		}
		dealt := map[uint64]int32{}
		for _, h := range r.GetHits() {
			hits++
			if h.GetHealthDamage() < 0 || h.GetHealthAfter() < 0 || h.GetHealthAfter() > 100 {
				t.Errorf("round %d: hit %+v", r.GetNumber(), h)
			}
			if h.GetAttackerSteamId() != 0 && h.GetAttackerSide() != h.GetVictimSide() && h.GetVictimSide() != tfparserv1.Side_SIDE_UNSPECIFIED {
				dealt[h.GetAttackerSteamId()] += h.GetHealthDamage()
			}
		}
		for _, rp := range r.GetPlayers() {
			if got := dealt[rp.GetSteamId()]; got != rp.GetDamage() {
				t.Errorf("round %d: player %d's hits on enemies add up to %d, damage %d", r.GetNumber(), rp.GetSteamId(), got, rp.GetDamage())
			}
		}
		kinds := map[parsev1.BombEvent_Kind]int{}
		for _, e := range r.GetBombEvents() {
			kinds[e.GetKind()]++
		}
		planted += kinds[parsev1.BombEvent_KIND_PLANTED]
		if !full || r.GetRestored() {
			continue
		}
		switch r.GetEndReason() {
		case tfparserv1.RoundEndReason_ROUND_END_REASON_BOMB_EXPLODED:
			if kinds[parsev1.BombEvent_KIND_PLANTED] != 1 || kinds[parsev1.BombEvent_KIND_EXPLODED] != 1 {
				t.Errorf("round %d exploded with bomb events %v", r.GetNumber(), kinds)
			}
		case tfparserv1.RoundEndReason_ROUND_END_REASON_BOMB_DEFUSED:
			if kinds[parsev1.BombEvent_KIND_PLANTED] != 1 || kinds[parsev1.BombEvent_KIND_DEFUSED] != 1 {
				t.Errorf("round %d defused with bomb events %v", r.GetNumber(), kinds)
			}
		}
	}
	if hits == 0 {
		t.Error("no hits recorded")
	}
	// Parser 6: at each kill everyone else alive has a position; grenades held are grenades.
	withGrenades, flashes, throws, flashThrows := 0, 0, 0, 0
	for _, k := range res.GetKills() {
		if len(k.GetOthers()) > 9 {
			t.Errorf("kill in round %d: %d others alive", k.GetRound(), len(k.GetOthers()))
		}
		for _, g := range k.GetVictimGrenades() {
			switch g {
			case "flashbang", "hegrenade", "smokegrenade", "molotov", "incgrenade", "decoy":
			default:
				t.Errorf("kill in round %d: victim held %q", k.GetRound(), g)
			}
		}
		if len(k.GetVictimGrenades()) > 0 {
			withGrenades++
		}
	}
	for _, r := range res.GetRounds() {
		flashes += len(r.GetFlashes())
		throws += len(r.GetThrows())
		for _, th := range r.GetThrows() {
			if th.GetGrenade() == "flashbang" {
				flashThrows++
			}
		}
	}
	if throws == 0 || flashes == 0 || withGrenades == 0 {
		t.Errorf("%d throws, %d flashes, %d victims with grenades", throws, flashes, withGrenades)
	}
	t.Logf("%d hits, %d plants, %d throws (%d flashbangs), %d players flashed, %d of %d victims held grenades",
		hits, planted, throws, flashThrows, flashes, withGrenades, len(res.GetKills()))
}
