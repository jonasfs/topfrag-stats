package server

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/game"
	"topfrag.org/tfparser/core/internal/parser/match"
	"topfrag.org/tfparser/core/internal/parser/version"
	"topfrag.org/tfparser/core/internal/store"
)

// matchService serves the match list, scoreboard and rounds, from each match's
// primary demo.
type matchService struct {
	tfparserv1connect.UnimplementedMatchServiceHandler
	store *store.Store
	// Where CS2 is (Settings.cs2_folder) for the map badges; nil in tests without one.
	settings func() *tfparserv1.Settings
	// Tries a failed download again (RetryDownload); nil without downloads.
	tryAgain func(shareCode string)
	// Reads demos' speed traces for the round movement chart.
	tracer *tracer
}

func (s *matchService) RetryDownload(ctx context.Context, req *connect.Request[tfparserv1.RetryDownloadRequest]) (*connect.Response[tfparserv1.RetryDownloadResponse], error) {
	n, err := strconv.ParseInt(req.Msg.GetMatchId(), 10, 64)
	if err != nil || n >= 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("not a match without its demo"))
	}
	dl, err := s.store.DownloadByRow(ctx, -n)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	switch {
	case dl == nil:
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no such match"))
	case dl.State == store.DownloadExpired && dl.DemoURL == "":
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("no link to the demo"))
	case dl.State != store.DownloadFailed && dl.State != store.DownloadExpired:
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("the demo isn't missing"))
	case s.tryAgain == nil:
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("downloads aren't running"))
	case s.settings != nil && s.settings().GetOfflineMode():
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("offline mode is on"))
	}
	s.tryAgain(dl.ShareCode)
	return connect.NewResponse(&tfparserv1.RetryDownloadResponse{}), nil
}

// GetMapIcon serves a map's badge from the user's CS2 install.
func (s *matchService) GetMapIcon(ctx context.Context, req *connect.Request[tfparserv1.GetMapIconRequest]) (*connect.Response[tfparserv1.GetMapIconResponse], error) {
	if s.settings == nil {
		return nil, connect.NewError(connect.CodeNotFound, game.ErrNotFound)
	}
	dir, err := game.FindCS2(s.settings().GetCs2Folder())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	svg, err := game.MapIcon(dir, req.Msg.GetMap())
	if errors.Is(err, game.ErrNoMapIcon) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	} else if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	return connect.NewResponse(&tfparserv1.GetMapIconResponse{Svg: svg}), nil
}

// GetWeaponIcon serves a weapon's icon from the user's CS2 install.
func (s *matchService) GetWeaponIcon(ctx context.Context, req *connect.Request[tfparserv1.GetWeaponIconRequest]) (*connect.Response[tfparserv1.GetWeaponIconResponse], error) {
	if s.settings == nil {
		return nil, connect.NewError(connect.CodeNotFound, game.ErrNotFound)
	}
	dir, err := game.FindCS2(s.settings().GetCs2Folder())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	svg, err := game.WeaponIcon(dir, req.Msg.GetWeapon())
	if errors.Is(err, game.ErrNoWeaponIcon) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	} else if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	return connect.NewResponse(&tfparserv1.GetWeaponIconResponse{Svg: svg}), nil
}

// GetMapImage serves a map's loading screenshot from the user's CS2 install (Valve's art is
// read from the game, never shipped).
func (s *matchService) GetMapImage(ctx context.Context, req *connect.Request[tfparserv1.GetMapImageRequest]) (*connect.Response[tfparserv1.GetMapImageResponse], error) {
	if s.settings == nil {
		return nil, connect.NewError(connect.CodeNotFound, game.ErrNotFound)
	}
	dir, err := game.FindCS2(s.settings().GetCs2Folder())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	png, err := game.MapImage(dir, req.Msg.GetMap())
	if errors.Is(err, game.ErrNoMapIcon) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	} else if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	return connect.NewResponse(&tfparserv1.GetMapImageResponse{Png: png}), nil
}

// GetRankIcon serves a skill group's icon or a Premier tier's background from the user's CS2 install.
func (s *matchService) GetRankIcon(ctx context.Context, req *connect.Request[tfparserv1.GetRankIconRequest]) (*connect.Response[tfparserv1.GetRankIconResponse], error) {
	if s.settings == nil {
		return nil, connect.NewError(connect.CodeNotFound, game.ErrNotFound)
	}
	dir, err := game.FindCS2(s.settings().GetCs2Folder())
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, err)
	}
	var out tfparserv1.GetRankIconResponse
	switch r := req.Msg.GetRank().GetKind().(type) {
	case *tfparserv1.Rank_Premier:
		out.Svg, out.Tint, err = game.PremierBackground(dir, int(r.Premier.GetRating()))
	case *tfparserv1.Rank_SkillGroup:
		out.Svg, err = game.SkillGroupIcon(dir, int(r.SkillGroup.GetLadder()), int(r.SkillGroup.GetLevel()))
	default:
		err = game.ErrNoRankIcon
	}
	if errors.Is(err, game.ErrNoRankIcon) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	} else if err != nil {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	}
	return connect.NewResponse(&out), nil
}

const (
	defaultPageSize = 50
	maxPageSize     = 200
	recentMatches   = 10 // "recent form"
)

func (s *matchService) ListMatches(ctx context.Context, req *connect.Request[tfparserv1.ListMatchesRequest]) (*connect.Response[tfparserv1.ListMatchesResponse], error) {
	f, err := matchFilter(req.Msg.GetFilter(), req.Msg.GetPerspectiveSteamId(), time.Now())
	if err != nil {
		return nil, err
	}
	offset, err := decodePageToken(req.Msg.GetPageToken())
	if err != nil {
		return nil, err
	}
	size := int(req.Msg.GetPageSize())
	if size <= 0 {
		size = defaultPageSize
	}
	size = min(size, maxPageSize)
	sortBy := map[tfparserv1.MatchSort_Field]store.MatchSort{
		tfparserv1.MatchSort_FIELD_MAP: store.SortMap, tfparserv1.MatchSort_FIELD_KILLS: store.SortKills,
		tfparserv1.MatchSort_FIELD_KD_RATIO: store.SortKD, tfparserv1.MatchSort_FIELD_HS_PCT: store.SortHS,
		tfparserv1.MatchSort_FIELD_ADR: store.SortADR, tfparserv1.MatchSort_FIELD_RANK: store.SortRank,
	}[req.Msg.GetSort().GetField()]

	if req.Msg.GetSkip() < 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("skip must not be negative"))
	}
	offset += int(req.Msg.GetSkip())
	rows, more, err := s.store.ListMatches(ctx, f, sortBy, req.Msg.GetSort().GetAscending(), offset, size)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	total, err := s.store.CountMatches(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.ListMatchesResponse{TotalSize: int32(total)}
	for i := range rows {
		res.Matches = append(res.Matches, matchSummary(&rows[i]))
	}
	if more {
		res.NextPageToken = encodePageToken(offset + len(rows))
	}
	return connect.NewResponse(res), nil
}

func (s *matchService) GetMatch(ctx context.Context, req *connect.Request[tfparserv1.GetMatchRequest]) (*connect.Response[tfparserv1.GetMatchResponse], error) {
	m, err := s.match(ctx, req.Msg.GetId(), req.Msg.GetPerspectiveSteamId())
	if err != nil {
		return nil, err
	}
	own := perspectiveTeam(&m.MatchRow)
	res := &tfparserv1.GetMatchResponse{Summary: matchSummary(&m.MatchRow)}
	for _, h := range halves(m.Rounds) {
		res.Halves = append(res.Halves, &tfparserv1.HalfScore{Own: h[own], Opponent: h[1-own]})
	}

	ids := make([]int64, 0, len(m.Players)+len(m.Absent))
	for _, p := range slices.Concat(m.Players, m.Absent) {
		ids = append(ids, p.SteamID)
	}
	names, err := s.store.CurrentNames(ctx, ids)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	// From the Steam sync.
	steamInfo := func(id int64, mp *tfparserv1.MatchPlayer) {
		if info, err := s.store.SteamInfo(ctx, id); err == nil {
			mp.AvatarUrl, mp.Banned, mp.VacBanned = info.AvatarURL, info.Banned, info.VAC
		}
	}
	parts := map[store.Part]store.PartStats{}
	first, second, overtime := matchParts(m.Rounds)
	ct, tSide := store.WholeMatch, store.WholeMatch
	ct.Side, tSide.Side = 1, 2
	for _, p := range []store.Part{ct, tSide, first, second, overtime} {
		if p.To > 0 {
			if parts[p], err = s.store.PartStats(ctx, m.DemoID, p); err != nil {
				return nil, connect.NewError(connect.CodeInternal, err)
			}
		}
	}
	for _, t := range []int32{own, 1 - own} {
		team := &tfparserv1.MatchTeam{Name: m.Teams[t].Name, FinalSide: tfparserv1.Side(m.Teams[t].FinalSide), Score: m.Teams[t].Score}
		var ranks []store.Rank
		for _, p := range m.Players {
			if p.Team != t {
				continue
			}
			r := storedRank(p)
			if r != nil {
				ranks = append(ranks, *r)
			}
			mp := &tfparserv1.MatchPlayer{
				SteamId:      uint64(p.SteamID),
				Name:         &tfparserv1.PlayerName{InMatch: p.Name, Current: names[p.SteamID]},
				Rank:         rankMessage(r),
				Stats:        playerStats(&p),
				PlayedRounds: ranges(m.PlayedRounds[p.SteamID]),
				TradeUtility: tradeUtility(m.TradeUtility[p.SteamID]),
			}
			if m.Missed != 0 {
				mp.Stats, mp.TradeUtility = missedStats(&p), nil
			}
			if a, ok := m.Aim[p.SteamID]; ok && p.SteamID != 0 {
				mp.Aim = aimStats(a)
			}
			mp.Ct, mp.T = partStats(parts[ct], p.SteamID), partStats(parts[tSide], p.SteamID)
			mp.FirstHalf, mp.SecondHalf = partStats(parts[first], p.SteamID), partStats(parts[second], p.SteamID)
			mp.Overtime = partStats(parts[overtime], p.SteamID)
			if p.SteamID != 0 {
				steamInfo(p.SteamID, mp)
			}
			team.Players = append(team.Players, mp)
		}
		for _, p := range m.Absent {
			if p.Team == t {
				mp := &tfparserv1.MatchPlayer{SteamId: uint64(p.SteamID), Name: &tfparserv1.PlayerName{InMatch: p.Name, Current: names[p.SteamID]}}
				steamInfo(p.SteamID, mp)
				team.Players = append(team.Players, mp)
			}
		}
		team.AverageRank = averageRank(ranks)
		res.Teams = append(res.Teams, team)
	}
	return connect.NewResponse(res), nil
}

func (s *matchService) ListRounds(ctx context.Context, req *connect.Request[tfparserv1.ListRoundsRequest]) (*connect.Response[tfparserv1.ListRoundsResponse], error) {
	m, err := s.match(ctx, req.Msg.GetMatchId(), req.Msg.GetPerspectiveSteamId())
	if err != nil {
		return nil, err
	}
	rounds := m.Rounds
	if req.Msg.GetIncludeRestored() {
		if rounds, err = s.store.Rounds(ctx, m.DemoID, true); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
	}
	own := perspectiveTeam(&m.MatchRow)
	res := &tfparserv1.ListRoundsResponse{}
	// Rounds before the recording started, so the timeline shows the gap.
	for n := int32(1); len(m.Rounds) > 0 && n < m.Rounds[0].Number; n++ {
		res.Rounds = append(res.Rounds, &tfparserv1.RoundSummary{Number: n, Recording: tfparserv1.RoundRecording_ROUND_RECORDING_NOT_RECORDED})
	}
	for i := range rounds {
		res.Rounds = append(res.Rounds, roundSummary(&rounds[i], own, m.Perspective))
	}
	for _, b := range breaks(m.Rounds) {
		res.BreaksAfterRounds = append(res.BreaksAfterRounds, b)
	}
	return connect.NewResponse(res), nil
}

func (s *matchService) GetRound(ctx context.Context, req *connect.Request[tfparserv1.GetRoundRequest]) (*connect.Response[tfparserv1.GetRoundResponse], error) {
	m, err := s.match(ctx, req.Msg.GetMatchId(), 0)
	if err != nil {
		return nil, err
	}
	r, err := s.store.Round(ctx, m.DemoID, req.Msg.GetNumber())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if r == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("round %d isn't in this match's demo", req.Msg.GetNumber()))
	}
	res := &tfparserv1.GetRoundResponse{Summary: roundSummary(&r.RoundRow, 0, nil)}
	for _, k := range r.Kills {
		res.Kills = append(res.Kills, &tfparserv1.KillEvent{
			TimeInRound:   durationpb.New(time.Duration(k.TimeMs) * time.Millisecond),
			KillerSteamId: uint64(k.Killer), VictimSteamId: uint64(k.Victim), AssisterSteamId: uint64(k.Assister),
			Weapon: k.Weapon, Headshot: k.Headshot, Wallbang: k.Wallbang, FlashAssist: k.Flash,
			KillerPosition: vector(k.KillerPos), VictimPosition: vector(k.VictimPos), SwingPct: pctOf(k.Swing),
		})
	}
	for _, p := range r.Players {
		res.Players = append(res.Players, &tfparserv1.RoundPlayer{
			SteamId: uint64(p.SteamID), Name: &tfparserv1.PlayerName{InMatch: p.Name}, Side: tfparserv1.Side(p.Side),
			Kills: p.Kills, Damage: p.Damage, Survived: p.Survived, Economy: economy(&p),
			SwingPct: pctOf(p.Swing),
		})
	}
	events, err := s.store.RoundEvents(ctx, m.DemoID, r)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	for i := range events {
		res.Events = append(res.Events, roundEvent(&events[i]))
	}
	return connect.NewResponse(res), nil
}

func roundEvent(e *store.RoundEvent) *tfparserv1.RoundEvent {
	ms := func(v int64) *durationpb.Duration { return durationpb.New(time.Duration(v) * time.Millisecond) }
	blind := func(b *store.BlindFrom) *tfparserv1.RoundEvent_Blind {
		if b == nil {
			return nil
		}
		return &tfparserv1.RoundEvent_Blind{ThrowerSteamId: uint64(b.Thrower), Before: ms(b.BeforeMs), Duration: ms(b.BlindMs)}
	}
	out := &tfparserv1.RoundEvent{
		Kind: tfparserv1.RoundEvent_Kind(e.Kind), TimeInRound: ms(e.TimeMs), SteamId: uint64(e.Player), TargetSteamId: uint64(e.Target),
		Weapon: e.Weapon, Kill: int32(e.Kill), Hits: int32(e.Hits), Damage: int32(e.Damage),
		HealthBefore: int32(e.HealthBefore), HealthAfter: int32(e.HealthAfter), Teammate: e.Teammate,
		TargetBlind: blind(e.TargetBlind), PlayerBlind: blind(e.PlayerBlind), BombSite: e.Site,
	}
	for _, g := range e.HitGroups {
		out.HitGroups = append(out.HitGroups, int32(g))
	}
	if e.Opening != nil {
		out.Opening = firstShot(*e.Opening)
	}
	for _, b := range e.Blinded {
		out.Blinded = append(out.Blinded, &tfparserv1.RoundEvent_Blinded{SteamId: uint64(b.SteamID), Duration: ms(b.Ms), Teammate: b.Teammate})
	}
	return out
}

func (s *matchService) match(ctx context.Context, id string, perspective uint64) (*store.MatchDetail, error) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid match id"))
	}
	m, err := s.store.Match(ctx, n, int64(perspective))
	if errors.Is(err, store.ErrNoMatch) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	} else if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return m, nil
}

// matchFilter turns the API's filter into the store's; periods are computed in the UI's time zone.
func matchFilter(f *tfparserv1.MatchFilter, perspective uint64, now time.Time) (store.MatchFilter, error) {
	out := store.MatchFilter{Perspective: int64(perspective), Maps: f.GetMaps(), WithBanned: f.GetWithBannedPlayers(), Solo: f.GetSoloQueue(),
		Demos: int(f.GetDemos()), Game: int32(f.GetGame())}
	if out.Demos < store.DemosAll || out.Demos > store.DemosHistory {
		return out, connect.NewError(connect.CodeInvalidArgument, errors.New("unknown demos filter"))
	}
	if out.Solo && len(f.GetPlayedWith()) > 0 {
		return out, connect.NewError(connect.CodeInvalidArgument, errors.New("solo_queue can't be combined with played_with"))
	}
	for _, id := range f.GetPlayedWith() {
		out.With = append(out.With, int64(id))
	}
	for _, id := range f.GetPlayedAgainst() {
		out.Against = append(out.Against, int64(id))
	}
	for _, src := range f.GetSources() {
		out.Sources = append(out.Sources, int32(src))
	}
	for _, m := range f.GetModes() {
		out.Modes = append(out.Modes, int32(m))
	}
	if _, ok := f.GetRange().(*tfparserv1.MatchFilter_PremierSeason); ok {
		start, end, ok := premierSeason(int(f.GetPremierSeason()), now)
		if !ok {
			return out, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("no Premier season %d", f.GetPremierSeason()))
		}
		out.From, out.To = start, end
		return out, nil
	}
	if r := f.GetDateRange(); r != nil {
		if r.GetStart() != nil {
			out.From = r.GetStart().AsTime()
		}
		if r.GetEnd() != nil {
			out.To = r.GetEnd().AsTime()
		}
		return out, nil
	}

	loc := time.Local
	if tz := f.GetTimeZone(); tz != "" {
		var err error
		if loc, err = time.LoadLocation(tz); err != nil {
			return out, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown time zone %q", tz))
		}
	}
	now = now.In(loc)
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	switch f.GetPeriod() {
	case tfparserv1.Period_PERIOD_RECENT:
		out.Recent = recentMatches
	case tfparserv1.Period_PERIOD_THIS_WEEK: // weeks start on Monday
		out.From = day.AddDate(0, 0, -(int(now.Weekday())+6)%7)
	case tfparserv1.Period_PERIOD_THIS_MONTH:
		out.From = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc)
	case tfparserv1.Period_PERIOD_THIS_YEAR:
		out.From = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, loc)
	case tfparserv1.Period_PERIOD_LAST_12_MONTHS:
		out.From = now.AddDate(-1, 0, 0)
	case tfparserv1.Period_PERIOD_THIS_PREMIER_SEASON:
		out.From = premierSeasonStart(now).In(loc)
	}
	return out, nil
}

func encodePageToken(offset int) string {
	return base64.RawURLEncoding.EncodeToString([]byte(strconv.Itoa(offset)))
}

func decodePageToken(token string) (int, error) {
	if token == "" {
		return 0, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(token)
	n, err2 := strconv.Atoi(string(b))
	if err != nil || err2 != nil || n < 0 {
		return 0, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid page token"))
	}
	return n, nil
}

// perspectiveTeam is the perspective player's team index, or team 0 from a neutral view.
func perspectiveTeam(m *store.MatchRow) int32 {
	if m.Perspective != nil && (m.Perspective.Team == 0 || m.Perspective.Team == 1) {
		return m.Perspective.Team
	}
	return 0
}

func matchSummary(m *store.MatchRow) *tfparserv1.MatchSummary {
	if m.Missed != 0 {
		return missedSummary(m)
	}
	own := perspectiveTeam(m)
	s := &tfparserv1.MatchSummary{
		Id: strconv.FormatInt(m.ID, 10), Game: tfparserv1.Game(m.Game), Mode: tfparserv1.GameMode(m.Mode),
		Source: tfparserv1.MatchSource(m.Source), Map: m.Map,
		Duration: durationpb.New(time.Duration(m.DurationMs) * time.Millisecond),
		OwnScore: m.Scores[own], OpponentScore: m.Scores[1-own],
		HasBannedPlayer: m.BannedLater, HasVacBannedPlayer: m.VACBannedLater,
		ParseState: parseState(m), Partial: m.Partial, FirstRecordedRound: m.First, LastRecordedRound: m.Last,
	}
	if m.PlayedAt.Valid {
		s.StartTime = timestamppb.New(time.UnixMilli(m.PlayedAt.Int64))
	}
	if m.Perspective != nil {
		s.PerspectiveStats = playerStats(m.Perspective)
		s.PerspectiveRank = rankMessage(storedRank(*m.Perspective))
		s.Result = result(s.OwnScore, s.OpponentScore)
	}
	s.AverageRank = averageRank(m.Ranks)
	return s
}

// missedSummary is a match without its demo: what Steam told, nothing more.
func missedSummary(m *store.MatchRow) *tfparserv1.MatchSummary {
	own := perspectiveTeam(m)
	s := &tfparserv1.MatchSummary{
		Id: strconv.FormatInt(m.ID, 10), Game: tfparserv1.Game(m.Game), Mode: tfparserv1.GameMode(m.Mode),
		Source: tfparserv1.MatchSource(m.Source), Map: m.Map, OwnScore: m.Scores[own], OpponentScore: m.Scores[1-own],
		DemoUnavailable: tfparserv1.DemoUnavailable_DEMO_UNAVAILABLE_EXPIRED,
	}
	switch m.Missed {
	case store.DownloadFailed:
		s.DemoUnavailable = tfparserv1.DemoUnavailable_DEMO_UNAVAILABLE_DOWNLOAD_FAILED
	case store.DownloadHistory:
		s.DemoUnavailable = tfparserv1.DemoUnavailable_DEMO_UNAVAILABLE_HISTORY_ONLY
	default:
		s.CanCheckAgain = m.MissedLink
	}
	if m.DurationMs > 0 {
		s.Duration = durationpb.New(time.Duration(m.DurationMs) * time.Millisecond)
	}
	if m.PlayedAt.Valid {
		s.StartTime = timestamppb.New(time.UnixMilli(m.PlayedAt.Int64))
	}
	if t := m.Perspective; t != nil {
		s.PerspectiveStats = missedStats(t)
		s.Result = result(s.OwnScore, s.OpponentScore)
	}
	return s
}

// missedStats is a player of a match without its demo.
func missedStats(t *store.Totals) *tfparserv1.PlayerMatchStats {
	kd := float64(t.Kills) / float64(max(t.Deaths, 1))
	s := &tfparserv1.PlayerMatchStats{Kills: t.Kills, Deaths: t.Deaths, Assists: t.Assists, KdRatio: &kd, Mvps: t.MVPs, Score: t.Score.Int32}
	if t.HeadshotKills >= 0 && t.Kills > 0 {
		hs := float64(t.HeadshotKills) / float64(t.Kills) * 100
		s.HsPct = &hs
	}
	return s
}

func result(own, opponent int32) tfparserv1.MatchResult {
	switch {
	case own > opponent:
		return tfparserv1.MatchResult_MATCH_RESULT_WIN
	case own < opponent:
		return tfparserv1.MatchResult_MATCH_RESULT_LOSS
	}
	return tfparserv1.MatchResult_MATCH_RESULT_TIE
}

func parseState(m *store.MatchRow) tfparserv1.ParseState {
	switch {
	case m.Status == store.DemoFailed:
		return tfparserv1.ParseState_PARSE_STATE_FAILED
	case m.Status == store.DemoPending:
		return tfparserv1.ParseState_PARSE_STATE_PARSING
	case m.ParserVersion < version.Parser && m.SourceMissing:
		return tfparserv1.ParseState_PARSE_STATE_OUTDATED_SOURCE_MISSING
	case m.ParserVersion < version.Parser:
		return tfparserv1.ParseState_PARSE_STATE_OUTDATED
	}
	return tfparserv1.ParseState_PARSE_STATE_READY
}

// longestHalf is MR15's: sides first seen changing later than that are overtime's, in a recording
// that starts late.
const longestHalf = 15

// matchParts are the halves and overtime; To is 0 for the ones the match doesn't have (none at all
// when halftime isn't recorded).
func matchParts(rounds []store.RoundRow) (first, second, overtime store.Part) {
	b := breaks(rounds)
	if len(b) == 0 || b[0] > longestHalf {
		return
	}
	half := b[0]
	first, second = store.Part{From: 1, To: half}, store.Part{From: half + 1, To: 2 * half}
	if rounds[len(rounds)-1].Number > 2*half {
		overtime = store.Part{From: 2*half + 1, To: store.WholeMatch.To}
	}
	return
}

// partStats is a player's stats in a part of the match; nil without rounds in it.
func partStats(s store.PartStats, id int64) *tfparserv1.PartStats {
	t, ok := s.Totals[id]
	if !ok {
		return nil
	}
	out := &tfparserv1.PartStats{Stats: playerStats(&t), TradeUtility: tradeUtility(s.TradeUtility[id])}
	if a, ok := s.Aim[id]; ok && id != 0 {
		out.Aim = aimStats(a)
	}
	return out
}

// tradeUtility is the message for t; nil without counted rounds.
func tradeUtility(t store.TradeUtility) *tfparserv1.TradeUtilityStats {
	if t.Rounds == 0 {
		return nil
	}
	var utilityAssists *int32
	if t.UtilityAssists.Valid {
		utilityAssists = &t.UtilityAssists.Int32
	}
	return &tfparserv1.TradeUtilityStats{
		Rounds: t.Rounds, Deaths: t.Deaths, TradedDeaths: t.Traded, TradeKills: t.TradeKills,
		MissedTrades: t.MissedTrades, MissedTradesAttempted: t.MissedTradesAttempted, UntradeableDeaths: t.UntradeableDeaths,
		TeamFlashDeaths: t.TeamFlashDeaths, UnusedUtility: t.UnusedUtility,
		HeDamage: t.HEDamage, FireDamage: t.FireDamage, UtilityAssists: utilityAssists,
		TradedDeathOpportunities: t.TradeDeathOpportunities, TradedDeathAttempts: t.TradeDeathAttempts,
	}
}

// pctOf turns a stored swing (win probability) into percentage points; nil when NULL.
func pctOf(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	p := 100 * v.Float64
	return &p
}

// playerStats derives the scoreboard's rates: per-round values over the rounds the
// player played. The score is 0 for demos parsed before parser version 2, until reparsed.
func playerStats(t *store.Totals) *tfparserv1.PlayerMatchStats {
	ratio := func(a, b int32, scale float64) *float64 {
		if b == 0 {
			return nil
		}
		v := float64(a) / float64(b) * scale
		return &v
	}
	i := func(v int32) *int32 { return &v }
	kd := float64(t.Kills) / float64(max(t.Deaths, 1))
	var blind *float32
	if t.EnemyBlindMs.Valid {
		v := float32(t.EnemyBlindMs.Int64) / 1000
		blind = &v
	}
	return &tfparserv1.PlayerMatchStats{
		Score: t.Score.Int32, EnemyBlindSeconds: blind, CounterStrafingPct: t.CounterStrafing(), HsDeathsPct: t.HSDeathsPct(),
		Kills: t.Kills, Deaths: t.Deaths, Assists: t.Assists, KdRatio: &kd,
		HsPct: ratio(t.HeadshotKills, t.Kills, 100), Adr: ratio(t.Damage, t.RoundsPlayed, 1),
		KastPct: ratio(t.KASTRounds, t.RoundsPlayed, 100), Mvps: t.MVPs,
		EnemiesFlashed: i(t.EnemiesFlashed), TeammatesFlashed: i(t.TeammatesFlashed),
		EntryKills: i(t.OpeningKills), OpeningDeaths: i(t.OpeningDeaths), ClutchesWon: i(t.ClutchesWon),
		Clutches: t.ClutchSizes[:], ClutchesWonBySize: t.ClutchSizesWon[:],
		Kills_2K: i(t.MultiKills[1]), Kills_3K: i(t.MultiKills[2]), Kills_4K: i(t.MultiKills[3]), Kills_5K: i(t.MultiKills[4]),
		UtilityDamage: i(t.UtilityDamage), FlashAssists: i(t.FlashAssists), RoundsPlayed: t.RoundsPlayed,
		SwingPct: t.SwingPct(),
	}
}

func storedRank(t store.Totals) *store.Rank {
	if !t.Rank.Valid || t.Rank.Int32 <= 0 {
		return nil
	}
	return &store.Rank{Type: t.RankType.Int32, Value: t.Rank.Int32, Change: t.RankChange}
}

// Rank types as stored.
const (
	rankPremier     = 1
	rankCompetitive = 2
	rankWingman     = 3
	rankCSGO        = 4
)

func rankMessage(r *store.Rank) *tfparserv1.Rank {
	if r == nil {
		return nil
	}
	var change *int32
	if r.Change.Valid {
		c := r.Change.Int32
		change = &c
	}
	if r.Type == rankPremier {
		return &tfparserv1.Rank{Kind: &tfparserv1.Rank_Premier{Premier: &tfparserv1.PremierRating{Rating: r.Value, Change: change}}}
	}
	ladder := map[int32]tfparserv1.SkillGroup_Ladder{
		rankCompetitive: tfparserv1.SkillGroup_LADDER_COMPETITIVE, rankWingman: tfparserv1.SkillGroup_LADDER_WINGMAN,
		rankCSGO: tfparserv1.SkillGroup_LADDER_CSGO_MATCHMAKING,
	}[r.Type]
	return &tfparserv1.Rank{Kind: &tfparserv1.Rank_SkillGroup{SkillGroup: &tfparserv1.SkillGroup{Ladder: ladder, Level: r.Value, Change: change}}}
}

// averageRank averages the ranks of the most common rank type: Premier ratings as numbers,
// skill groups on their order, rounded to the nearest.
func averageRank(ranks []store.Rank) *tfparserv1.Rank {
	count := map[int32]int{}
	for _, r := range ranks {
		count[r.Type]++
	}
	best := int32(-1)
	for t, n := range count {
		if best < 0 || n > count[best] || n == count[best] && t < best {
			best = t
		}
	}
	if best < 0 {
		return nil
	}
	sum, n := 0, 0
	for _, r := range ranks {
		if r.Type == best {
			sum += int(r.Value)
			n++
		}
	}
	return rankMessage(&store.Rank{Type: best, Value: int32((sum + n/2) / n)})
}

// breaks are the round numbers after which the sides change (halftime, overtime halves), from the
// recorded rounds, so MR12, MR15 and any overtime format come out right.
func breaks(rounds []store.RoundRow) []int32 {
	var out []int32
	for i := 1; i < len(rounds); i++ {
		a, b := rounds[i-1].Team0Side, rounds[i].Team0Side
		if a != 0 && b != 0 && a != b {
			out = append(out, rounds[i-1].Number)
		}
	}
	return out
}

// halves are each half's (and overtime half's) score, by team index.
func halves(rounds []store.RoundRow) [][2]int32 {
	if len(rounds) == 0 {
		return nil
	}
	var out [][2]int32
	var start [2]int32
	if first := rounds[0]; first.WinnerTeam == 0 || first.WinnerTeam == 1 {
		start = first.Scores
		start[first.WinnerTeam]-- // the score before the first recorded round
	}
	ends := append(breaks(rounds), rounds[len(rounds)-1].Number)
	j := 0
	for _, r := range rounds {
		if r.Number == ends[j] {
			out = append(out, [2]int32{r.Scores[0] - start[0], r.Scores[1] - start[1]})
			start = r.Scores
			j++
			if j == len(ends) {
				break
			}
		}
	}
	return out
}

// ranges turns sorted round numbers into inclusive ranges.
func ranges(numbers []int32) []*tfparserv1.RoundRange {
	var out []*tfparserv1.RoundRange
	for _, n := range numbers {
		if k := len(out); k > 0 && out[k-1].Last == n-1 {
			out[k-1].Last = n
			continue
		}
		out = append(out, &tfparserv1.RoundRange{First: n, Last: n})
	}
	return out
}

func roundSummary(r *store.RoundRow, own int32, perspective *store.Totals) *tfparserv1.RoundSummary {
	s := &tfparserv1.RoundSummary{
		Number: r.Number, WinnerSide: tfparserv1.Side(r.WinnerSide), WonByPerspectiveTeam: r.WinnerTeam == own,
		EndReason: tfparserv1.RoundEndReason(r.EndReason), OwnScoreAfter: r.Scores[own], OpponentScoreAfter: r.Scores[1-own],
		OwnBuy: tfparserv1.BuyType(r.Buys[own]), OpponentBuy: tfparserv1.BuyType(r.Buys[1-own]),
		Restored: r.Restored, Recording: tfparserv1.RoundRecording(r.Recording),
	}
	for _, p := range r.Players {
		if p.Survived {
			s.Survivors = append(s.Survivors, uint64(p.SteamID))
		}
		if perspective != nil && p.SteamID == perspective.SteamID {
			s.PerspectiveKills = p.Kills
		}
		if p.Kills > 0 {
			s.Kills = append(s.Kills, &tfparserv1.RoundKills{SteamId: uint64(p.SteamID), Kills: p.Kills, Headshots: p.Headshots})
		}
	}
	for _, d := range r.Duels {
		s.KillPairs = append(s.KillPairs, &tfparserv1.KillPair{KillerSteamId: uint64(d.Killer), VictimSteamId: uint64(d.Victim)})
	}
	return s
}

// economy rebuilds a player's Economy from the stored columns and loadout rows.
func economy(p *store.RoundPlayerRow) *tfparserv1.Economy {
	if !p.HasEconomy {
		return nil
	}
	e := &tfparserv1.Economy{
		MoneyAtStart: p.MoneyAtStart, MoneySpent: p.Spent, EquipmentValue: p.EquipmentValue,
		SpentOnTeammates: p.SpentOnTeammates, Armor: p.Armor, Helmet: p.Helmet, DefuseKit: p.Kit,
	}
	for _, it := range p.Items {
		switch match.ItemSlot(it.Item) {
		case match.SlotPrimary:
			e.PrimaryWeapon = it.Item
		case match.SlotSecondary:
			e.SecondaryWeapon = it.Item
		case match.SlotGrenade:
			for range it.Count {
				e.Grenades = append(e.Grenades, it.Item)
			}
		}
	}
	return e
}

func vector(v *[3]float32) *tfparserv1.Vector3 {
	if v == nil {
		return nil
	}
	return &tfparserv1.Vector3{X: v[0], Y: v[1], Z: v[2]}
}

// ListFilterOptions lists what the main window's filters offer: the maps, sources and modes
// of the perspective player's matches.
func (s *matchService) ListFilterOptions(ctx context.Context, req *connect.Request[tfparserv1.ListFilterOptionsRequest]) (*connect.Response[tfparserv1.ListFilterOptionsResponse], error) {
	maps, sources, modes, games, err := s.store.FilterOptions(ctx, int64(req.Msg.GetPerspectiveSteamId()), int32(req.Msg.GetGame()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.ListFilterOptionsResponse{}
	for _, m := range maps {
		res.Maps = append(res.Maps, &tfparserv1.MapOption{Map: m.Value, Matches: int32(m.Matches)})
	}
	for _, o := range sources {
		res.Sources = append(res.Sources, &tfparserv1.SourceOption{Source: tfparserv1.MatchSource(o.Number), Matches: int32(o.Matches)})
	}
	for _, o := range modes {
		res.Modes = append(res.Modes, &tfparserv1.ModeOption{Mode: tfparserv1.GameMode(o.Number), Matches: int32(o.Matches)})
	}
	for _, o := range games {
		res.Games = append(res.Games, &tfparserv1.GameOption{Game: tfparserv1.Game(o.Number), Matches: int32(o.Matches)})
	}
	now := time.Now()
	for n := 1; ; n++ {
		start, end, ok := premierSeason(n, now)
		if !ok {
			break
		}
		season := &tfparserv1.PremierSeason{Number: int32(n), Start: timestamppb.New(start)}
		if !end.IsZero() {
			season.End = timestamppb.New(end)
		}
		res.PremierSeasons = append(res.PremierSeasons, season)
	}
	return connect.NewResponse(res), nil
}
