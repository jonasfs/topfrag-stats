package server

import (
	"context"
	"errors"
	"math"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/store"
)

func (s *playerService) GetPlayerFundamentals(ctx context.Context, req *connect.Request[tfparserv1.GetPlayerFundamentalsRequest]) (*connect.Response[tfparserv1.GetPlayerFundamentalsResponse], error) {
	if req.Msg.GetSteamId() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("steam_id is required"))
	}
	f, err := matchFilter(req.Msg.GetFilter(), req.Msg.GetSteamId(), time.Now())
	if err != nil {
		return nil, err
	}
	got, err := s.store.PlayerFundamentals(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&tfparserv1.GetPlayerFundamentalsResponse{Fundamentals: fundamentals(got)}), nil
}

func (s *playerService) GetTierFundamentals(ctx context.Context, _ *connect.Request[tfparserv1.GetTierFundamentalsRequest]) (*connect.Response[tfparserv1.GetTierFundamentalsResponse], error) {
	s.tiersOnce.Do(func() {
		if s.tiers == nil {
			s.tiers = store.NewTierCache(s.store)
		}
	})
	tiers, err := s.tiers.Get(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.GetTierFundamentalsResponse{}
	for _, t := range tiers {
		res.Tiers = append(res.Tiers, &tfparserv1.TierFundamentals{
			MinRating: int32(t.Min), MaxRating: int32(t.Max), Players: int32(t.Players), Matches: int32(t.Matches),
			Fundamentals: fundamentals(t.Fundamentals),
		})
	}
	return connect.NewResponse(res), nil
}

func fundamentals(f store.Fundamentals) *tfparserv1.Fundamentals {
	side := func(s store.SideFundamentals) *tfparserv1.SideFundamentals {
		return &tfparserv1.SideFundamentals{
			Rounds: int32(s.Rounds), Kills: int32(s.Kills), Deaths: int32(s.Deaths), Damage: int32(s.Damage),
			Survived: int32(s.Survived), OpeningKills: int32(s.OpeningKills), OpeningDeaths: int32(s.OpeningDeaths),
			TradeRounds: int32(s.TradeRounds), TradeKills: int32(s.TradeKills), MissedTrades: int32(s.MissedTrades),
			TradeDeaths: int32(s.TradeDeaths), UntradeableDeaths: int32(s.UntradeableDeaths),
			Flashbangs: int32(s.Flashbangs), EnemiesFlashed: int32(s.EnemiesFlashed), TeammatesFlashed: int32(s.TeammatesFlashed),
			UtilityRounds: int32(s.UtilityRounds), TeamFlashDeaths: int32(s.TeamFlashDeaths),
			KastRounds: int32(s.KASTRounds), UtilityThrown: int32(s.UtilityThrown), UtilityAssists: int32(s.UtilityAssists),
		}
	}
	ints := func(xs []int) []int32 {
		out := make([]int32, len(xs))
		for i, x := range xs {
			out[i] = int32(x)
		}
		return out
	}
	return &tfparserv1.Fundamentals{
		Rounds: int32(f.Rounds), Ct: side(f.Sides[0]), T: side(f.Sides[1]),
		OpeningKillWins: int32(f.OpeningKillWins), OpeningDeathWins: int32(f.OpeningDeathWins),
		EnemiesFlashed: int32(f.EnemiesFlashed), TeammatesFlashed: int32(f.TeammatesFlashed), EnemyBlindMs: f.EnemyBlindMs,
		UtilityAssists: int32(f.UtilityAssists),
		TradeRounds:    int32(f.TradeRounds), TradeKills: int32(f.TradeKills), MissedTrades: int32(f.MissedTrades),
		MissedTradesAttempted: int32(f.MissedTradesAttempted), TradeDeaths: int32(f.TradeDeaths), TradedDeaths: int32(f.TradedDeaths),
		MultiKills: ints(f.MultiKills[:]), Clutches: ints(f.Clutches[:]), ClutchesWon: ints(f.ClutchesWon[:]),
		Flashbangs: int32(f.Flashbangs), Smokes: int32(f.Smokes), HeGrenades: int32(f.HEGrenades), FireGrenades: int32(f.FireGrenades),
		Decoys:        int32(f.Decoys),
		UtilityRounds: int32(f.UtilityRounds), HeDamage: int32(f.HEDamage), FireDamage: int32(f.FireDamage), UnusedUtility: int32(f.UnusedUtility),
		TeamFlashDeaths:   int32(f.TeamFlashDeaths),
		UntradeableDeaths: int32(f.UntradeableDeaths),
		FirstKillRounds:   int32(f.FirstKillRounds), FirstKillMs: f.FirstKillMs,
		TimedDeaths: int32(f.TimedDeaths), DeathMs: f.DeathMs,
		Aim: aimStats(f.Aim),
	}
}

// aimStats is the API's aim stats; nil without encounters.
func aimStats(a store.Aim) *tfparserv1.AimStats {
	if a.Encounters == 0 {
		return nil
	}
	opt := func(v float64) *float64 {
		if math.IsNaN(v) {
			return nil
		}
		return &v
	}
	return &tfparserv1.AimStats{
		Encounters: int32(a.Encounters), Placement: opt(a.Placement),
		HeightEncounters: int32(a.HeightEncounters), Height: opt(a.Height),
		DamageEncounters: int32(a.DamageEncounters), TimeToDamageMs: opt(a.TimeToDamage),
	}
}

func (s *playerService) GetActivity(ctx context.Context, req *connect.Request[tfparserv1.GetActivityRequest]) (*connect.Response[tfparserv1.GetActivityResponse], error) {
	if req.Msg.GetSteamId() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("steam_id is required"))
	}
	f, err := matchFilter(&tfparserv1.MatchFilter{Range: &tfparserv1.MatchFilter_Period{Period: tfparserv1.Period_PERIOD_ALL_TIME}}, req.Msg.GetSteamId(), time.Now())
	if err != nil {
		return nil, err
	}
	matches, err := s.store.PlayerActivity(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.GetActivityResponse{Matches: make([]*tfparserv1.ActivityMatch, 0, len(matches))}
	for _, m := range matches {
		res.Matches = append(res.Matches, &tfparserv1.ActivityMatch{PlayedAt: timestamppb.New(m.PlayedAt), Result: result(int32(m.Outcome), 0), Game: tfparserv1.Game(m.Game)})
	}
	return connect.NewResponse(res), nil
}
