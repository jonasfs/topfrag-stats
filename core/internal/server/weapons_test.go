package server

import (
	"context"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// TestGetWeaponStats: a parser 8 match next to storeWithMatch's older one, which is left out.
// Against an enemy full buy, I killed with the AK and hit 1 of 10 shots; the enemy fired 10 and
// missed. The library's AK: 1 kill in 2 rounds.
func TestGetWeaponStats(t *testing.T) {
	ctx := context.Background()
	st := storeWithMatch(t)
	full := tfparserv1.BuyType_BUY_TYPE_FULL
	res := &parsev1.ParseResult{
		ParserVersion: 8, Game: tfparserv1.Game_GAME_CS2, Map: "de_inferno", Source: parsev1.Source_SOURCE_SERVER,
		FirstRecordedRound: 1, LastRecordedRound: 1,
		Teams: []*parsev1.Team{{Score: 0}, {Score: 1}},
		Players: []*parsev1.Player{
			{SteamId: me, Name: "me", Team: 1, Totals: &parsev1.Totals{RoundsPlayed: 1, Kills: 1, Damage: 100}},
			{SteamId: enemy, Name: "enemy", Team: 0, Totals: &parsev1.Totals{RoundsPlayed: 1, Deaths: 1}},
		},
		Rounds: []*parsev1.Round{{Number: 1, WinnerTeam: 1, WinnerSide: tfparserv1.Side_SIDE_CT, ScoresAfter: []int32{0, 1},
			Signature: 77, BuyTypes: []tfparserv1.BuyType{full, full},
			Players: []*parsev1.RoundPlayer{
				{SteamId: me, Team: 1, Side: tfparserv1.Side_SIDE_CT, Kills: 1, Survived: true, GunShots: []*parsev1.GunShots{{Weapon: "ak47", Shots: 10}}},
				{SteamId: enemy, Team: 0, Side: tfparserv1.Side_SIDE_T, Deaths: 1, GunShots: []*parsev1.GunShots{{Weapon: "ak47", Shots: 10}}},
			},
			Hits: []*parsev1.Hit{{TimeInRound: durationpb.New(0), AttackerSteamId: me, VictimSteamId: enemy,
				AttackerSide: tfparserv1.Side_SIDE_CT, VictimSide: tfparserv1.Side_SIDE_T, HealthDamage: 100, Weapon: "ak47"}},
		}},
		Kills: []*parsev1.Kill{{Round: 1, KillerSteamId: me, VictimSteamId: enemy, Weapon: "ak47", VictimWeapon: "ak47"}},
	}
	id, _, _ := st.AddDemo(ctx, []byte("parser 8"))
	if err := st.SaveParse(ctx, id, res); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, id); err != nil {
		t.Fatal(err)
	}

	svc := &playerService{store: st}
	got, err := svc.GetWeaponStats(ctx, connect.NewRequest(&tfparserv1.GetWeaponStatsRequest{SteamId: me}))
	if err != nil {
		t.Fatal(err)
	}
	if got.Msg.GetMatchesLeftOut() != 1 || len(got.Msg.GetWeapons()) != 1 {
		t.Fatalf("response = %v", got.Msg)
	}
	ak := got.Msg.GetWeapons()[0]
	kpr, acc := ak.GetKillsPerRound(), ak.GetAccuracyPct()
	if ak.GetWeapon() != "ak47" || ak.GetRounds() != 1 || ak.GetFullBuyRounds() != 1 || ak.GetKills() != 1 ||
		kpr.GetValue() != 1 || kpr.GetExpected() != 0.5 || kpr.GetVsExpectedPct() != 100 || kpr.GetFullBuy() != 1 ||
		kpr.GetSample() != 1 || acc.GetValue() != 10 || acc.GetExpected() != 5 || ak.GetRatingPct() != 100 {
		t.Errorf("ak47 = %v", ak)
	}
	if ak.GetStoppingPct().Value != nil || ak.GetSwingPct().Value != nil {
		t.Errorf("no first shots or swing, yet %v", ak)
	}

	if _, err := svc.GetWeaponStats(ctx, connect.NewRequest(&tfparserv1.GetWeaponStatsRequest{})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("without a player: %v", err)
	}
}
