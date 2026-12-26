package server

import (
	"context"
	"errors"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/store"
	"topfrag.org/tfparser/core/internal/weaponstats"
)

// playerService serves profiles, profile stats and player search. Avatars,
// bans and custom profile URLs need Steam and come later.
type playerService struct {
	tfparserv1connect.UnimplementedPlayerServiceHandler
	store *store.Store
	// The Steam sync's avatar cache; empty in tests without one.
	avatars string
	// The Steam key's status and the settings, for the Banned tab's status line; nil in tests
	// without them.
	steam    *steamService
	settings func() *tfparserv1.Settings
	// The weapon stats' library baseline; made on first use when nil.
	weapons     *weaponstats.Library
	weaponsOnce sync.Once
	// The Premier tiers' fundamentals; made on first use when nil.
	tiers     *store.TierCache
	tiersOnce sync.Once
}

func (s *playerService) GetPlayer(ctx context.Context, req *connect.Request[tfparserv1.GetPlayerRequest]) (*connect.Response[tfparserv1.GetPlayerResponse], error) {
	p, err := s.store.Player(ctx, int64(req.Msg.GetSteamId()))
	if errors.Is(err, store.ErrNoPlayer) {
		return nil, connect.NewError(connect.CodeNotFound, err)
	} else if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.GetPlayerResponse{
		SteamId: uint64(p.SteamID), CurrentName: p.Name, MatchCount: int32(p.Matches),
		ProfileUrl: "https://steamcommunity.com/profiles/" + strconv.FormatInt(p.SteamID, 10),
	}
	if info, err := s.store.SteamInfo(ctx, p.SteamID); err == nil {
		res.AvatarUrl = info.AvatarURL
		for _, c := range info.History {
			res.BanHistory = append(res.BanHistory, &tfparserv1.BanChange{Kind: tfparserv1.BanChange_Kind(c.Kind), NoticedAt: timestamppb.New(c.NoticedAt)})
		}
	}
	for _, n := range p.Names {
		past := &tfparserv1.PastName{Name: n.Name, MatchCount: int32(n.Matches)}
		if n.FirstSeen.Valid {
			past.FirstSeen = timestamppb.New(time.UnixMilli(n.FirstSeen.Int64))
			past.LastSeen = timestamppb.New(time.UnixMilli(n.LastSeen.Int64))
		}
		res.PastNames = append(res.PastNames, past)
	}
	return connect.NewResponse(res), nil
}

func (s *playerService) GetPlayerStats(ctx context.Context, req *connect.Request[tfparserv1.GetPlayerStatsRequest]) (*connect.Response[tfparserv1.GetPlayerStatsResponse], error) {
	if req.Msg.GetSteamId() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("steam_id is required"))
	}
	f, err := matchFilter(req.Msg.GetFilter(), req.Msg.GetSteamId(), time.Now())
	if err != nil {
		return nil, err
	}
	st, err := s.store.PlayerStats(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	t := st.Totals
	stats := playerStats(&t)
	rated := st.Ratings
	var before *store.RatedMatch
	every := true
	if len(rated) > 0 {
		first, last := rated[0].PlayedAt, rated[len(rated)-1].PlayedAt
		if before, err = s.store.RatingBefore(ctx, f.Perspective, first); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		n, err := s.store.RatedBetween(ctx, f.Perspective, first, last)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		every = n <= len(rated)
	}
	res := &tfparserv1.GetPlayerStatsResponse{
		Matches: int32(st.Matches), Wins: int32(st.Wins), Losses: int32(st.Losses), Ties: int32(st.Ties),
		MatchesWithoutDemo: int32(st.WithoutDemo),
		Kills:              t.Kills, Deaths: t.Deaths, Assists: t.Assists, Mvps: t.MVPs, RoundsPlayed: t.RoundsPlayed,
		HsPct: stats.HsPct, Adr: stats.Adr, KastPct: stats.KastPct, LatestRank: rankMessage(st.LatestRank),
		CounterStrafingPct: st.Totals.CounterStrafing(), HsDeathsPct: st.Totals.HSDeathsPct(),
		SwingPct: st.Totals.SwingPct(), TradeUtility: tradeUtility(st.TradeUtility),
		BannedPlayers: int32(st.Banned), BannedOpponents: int32(st.BannedOpponents), BannedTeammates: int32(st.BannedTeammates),
		Clutches: t.Clutches, ClutchesWon: t.ClutchesWon, RatingChange: ratingChange(rated, before, every),
		OpeningKills: t.OpeningKills, OpeningDeaths: t.OpeningDeaths,
		MatchesWithBannedPlayers: int32(st.MatchesWithBanned),
	}
	for _, r := range rated {
		m := &tfparserv1.RatedMatch{
			MatchId: strconv.FormatInt(r.MatchID, 10), PlayedAt: timestamppb.New(r.PlayedAt), Map: r.Map,
			Result: result(int32(r.Outcome), 0), Rating: r.Rating,
		}
		if r.Change.Valid {
			m.Change = &r.Change.Int32
		}
		res.Ratings = append(res.Ratings, m)
	}
	aim, err := s.store.PlayerAim(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res.Aim = aimStats(aim)
	res.Dates = shownDates(f, &st, time.Now())
	if t.RoundsPlayed > 0 { // none when every selected match lacks its demo
		res.KdRatio = stats.KdRatio
	}
	if st.Matches > 0 {
		win := float64(st.Wins) / float64(st.Matches) * 100
		res.WinPct = &win
	}
	return connect.NewResponse(res), nil
}

func (s *playerService) GetHeadToHead(ctx context.Context, req *connect.Request[tfparserv1.GetHeadToHeadRequest]) (*connect.Response[tfparserv1.GetHeadToHeadResponse], error) {
	if req.Msg.GetSteamId() == 0 || req.Msg.GetOtherSteamId() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("both players are required"))
	}
	f, err := matchFilter(req.Msg.GetFilter(), req.Msg.GetSteamId(), time.Now())
	if err != nil {
		return nil, err
	}
	h, err := s.store.HeadToHead(ctx, f, int64(req.Msg.GetOtherSteamId()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&tfparserv1.GetHeadToHeadResponse{
		MatchesAsTeammates: int32(h.Together), WinsAsTeammates: int32(h.WinsTogether), TiesAsTeammates: int32(h.TiesTogether),
		MatchesAsOpponents: int32(h.Against), WinsAsOpponents: int32(h.WinsAgainst), TiesAsOpponents: int32(h.TiesAgainst),
	}), nil
}

// steamProfile matches a SteamID64 profile link; custom /id/ links need the Steam API.
var steamProfile = regexp.MustCompile(`steamcommunity\.com/profiles/(\d{17})`)

func (s *playerService) SearchPlayers(ctx context.Context, req *connect.Request[tfparserv1.SearchPlayersRequest]) (*connect.Response[tfparserv1.SearchPlayersResponse], error) {
	query := strings.TrimSpace(req.Msg.GetQuery())
	var steamID int64
	if m := steamProfile.FindStringSubmatch(query); m != nil {
		steamID, _ = strconv.ParseInt(m[1], 10, 64)
	} else if len(query) == 17 && strings.HasPrefix(query, "7656") {
		steamID, _ = strconv.ParseInt(query, 10, 64)
	} else if strings.Contains(query, "steamcommunity.com/id/") {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("custom profile links need a Steam API key"))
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
	byMatches := req.Msg.GetOrder() == tfparserv1.SearchPlayersRequest_ORDER_MATCH_COUNT
	hits, more, err := s.store.SearchPlayers(ctx, query, steamID, byMatches, offset, size)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.SearchPlayersResponse{}
	for _, h := range hits {
		summary := &tfparserv1.PlayerSummary{
			SteamId: uint64(h.SteamID), CurrentName: h.Name, MatchedName: h.MatchedName, MatchCount: int32(h.Matches), Banned: h.Banned, VacBanned: h.VAC,
		}
		if info, err := s.store.SteamInfo(ctx, h.SteamID); err == nil {
			summary.AvatarUrl = info.AvatarURL
		}
		res.Players = append(res.Players, summary)
	}
	if more {
		res.NextPageToken = encodePageToken(offset + len(hits))
	}
	return connect.NewResponse(res), nil
}

// GetAvatar serves a player's avatar from the Steam sync's cache.
func (s *playerService) GetAvatar(ctx context.Context, req *connect.Request[tfparserv1.GetAvatarRequest]) (*connect.Response[tfparserv1.GetAvatarResponse], error) {
	info, err := s.store.SteamInfo(ctx, int64(req.Msg.GetSteamId()))
	if errors.Is(err, store.ErrNoPlayer) || err == nil && (info.AvatarHash == "" || s.avatars == "") {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("no avatar"))
	} else if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	data, err := os.ReadFile(avatarPath(s.avatars, info.AvatarHash))
	if err != nil {
		return nil, connect.NewError(connect.CodeNotFound, errors.New("avatar not downloaded yet"))
	}
	return connect.NewResponse(&tfparserv1.GetAvatarResponse{Image: data, ContentType: "image/jpeg"}), nil
}

// GetMapStats serves the profile's Maps tab: per map, the selected matches' results and rounds.
func (s *playerService) GetMapStats(ctx context.Context, req *connect.Request[tfparserv1.GetMapStatsRequest]) (*connect.Response[tfparserv1.GetMapStatsResponse], error) {
	if req.Msg.GetSteamId() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("steam_id is required"))
	}
	f, err := matchFilter(req.Msg.GetFilter(), req.Msg.GetSteamId(), time.Now())
	if err != nil {
		return nil, err
	}
	maps, err := s.store.MapStats(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	pct := func(a, b int) *float64 {
		if b == 0 {
			return nil
		}
		v := float64(a) / float64(b) * 100
		return &v
	}
	res := &tfparserv1.GetMapStatsResponse{}
	for _, m := range maps {
		ms := &tfparserv1.MapStats{
			Map: m.Map, Matches: int32(m.Matches), Wins: int32(m.Wins), Losses: int32(m.Losses), Ties: int32(m.Ties),
			MatchesWithoutDemo: int32(m.WithoutDemo),
			RoundsWon:          int32(m.RoundsWon), RoundsLost: int32(m.RoundsLost),
			WinPct: pct(m.Wins, m.Matches), RoundWinPct: pct(m.RoundsWon, m.RoundsWon+m.RoundsLost),
			CtRoundsWon: int32(m.CTWon), CtRoundsLost: int32(m.CTLost), TRoundsWon: int32(m.TWon), TRoundsLost: int32(m.TLost),
			CtRoundWinPct: pct(m.CTWon, m.CTWon+m.CTLost), TRoundWinPct: pct(m.TWon, m.TWon+m.TLost),
			SwingPct: m.SwingPct(), RatingChanges: m.RatingChanges,
		}
		if m.RatingChanges > 0 {
			ms.RatingChange = &m.RatingChange
		}
		if m.RoundsPlayed > 0 { // none when every match there lacks its demo's stats
			st := playerStats(&store.Totals{RoundsPlayed: m.RoundsPlayed, Kills: m.Kills, Deaths: m.Deaths, Damage: m.Damage,
				HeadshotKills: m.HeadshotKills, KASTRounds: m.KASTRounds})
			ms.KdRatio, ms.Adr, ms.HsPct, ms.KastPct = st.KdRatio, st.Adr, st.HsPct, st.KastPct
		}
		res.Maps = append(res.Maps, ms)
	}
	return connect.NewResponse(res), nil
}

// The map chart (GetMapWinRecord): CS2 counts a window of each player's most recent Premier wins (10
// according to players; Valve's servers decide it, the game's code doesn't say), and draws one
// spoke per map of the pool. The library's pool is the maps of its Premier matches in the last
// mapPoolDays, at most mapPoolSize (Premier's pool is 7 maps).
const (
	mapWinWindow = 10
	mapPoolDays  = 60
	mapPoolSize  = 7
)

// GetMapWinRecord serves the profile panel's map chart: the player's most recent Premier wins of
// the current season, per map of the Premier pool, as CS2's "Most Recent Wins" chart.
func (s *playerService) GetMapWinRecord(ctx context.Context, req *connect.Request[tfparserv1.GetMapWinRecordRequest]) (*connect.Response[tfparserv1.GetMapWinRecordResponse], error) {
	if req.Msg.GetSteamId() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("steam_id is required"))
	}
	now := time.Now()
	res := &tfparserv1.GetMapWinRecordResponse{Window: mapWinWindow}
	pool, err := s.store.PremierMapPool(ctx, now.AddDate(0, 0, -mapPoolDays), mapPoolSize)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	wins := map[string]int32{}
	start := premierSeasonStart(now)
	if !start.IsZero() {
		res.Season = int32(slices.Index(premierSeasons, start) + 1)
		f := store.MatchFilter{Perspective: int64(req.Msg.GetSteamId()), From: start, Modes: []int32{int32(tfparserv1.GameMode_GAME_MODE_PREMIER)}}
		if res.Rated, err = s.store.HasPremierRating(ctx, f); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		if res.Rated {
			maps, err := s.store.RecentWinMaps(ctx, f, mapWinWindow)
			if err != nil {
				return nil, connect.NewError(connect.CodeInternal, err)
			}
			for _, m := range maps {
				if slices.Contains(pool, m) { // a win on a map out of the pool has no spoke
					wins[m]++
					res.Wins++
				}
			}
		}
	}
	for _, m := range pool {
		res.Maps = append(res.Maps, &tfparserv1.MapWins{Map: m, Wins: wins[m]})
	}
	return connect.NewResponse(res), nil
}

// GetTeammates serves the profile's Teammates tab: each regular teammate and the solo matches.
func (s *playerService) GetTeammates(ctx context.Context, req *connect.Request[tfparserv1.GetTeammatesRequest]) (*connect.Response[tfparserv1.GetTeammatesResponse], error) {
	if req.Msg.GetSteamId() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("steam_id is required"))
	}
	f, err := matchFilter(req.Msg.GetFilter(), req.Msg.GetSteamId(), time.Now())
	if err != nil {
		return nil, err
	}
	f.Solo = false // the tab shows the solo row itself
	tm, err := s.store.Teammates(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.GetTeammatesResponse{
		Source: tfparserv1.GetTeammatesResponse_SOURCE_MATCH_HISTORY, FriendsListPrivate: tm.FriendsPrivate,
		Solo: teammateStats(&tm.Solo, nil),
	}
	if tm.FromFriends {
		res.Source = tfparserv1.GetTeammatesResponse_SOURCE_STEAM_FRIENDS
	}
	summary := func(id int64, name string) *tfparserv1.PlayerSummary {
		p := &tfparserv1.PlayerSummary{SteamId: uint64(id), CurrentName: name}
		if info, err := s.store.SteamInfo(ctx, id); err == nil {
			p.AvatarUrl, p.Banned, p.VacBanned = info.AvatarURL, info.Banned, info.VAC
		}
		return p
	}
	for i := range tm.Members {
		m := &tm.Members[i]
		res.Teammates = append(res.Teammates, teammateStats(m, summary(m.SteamID, m.Name)))
	}
	names, err := s.store.CurrentNames(ctx, tm.Hidden)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	for _, id := range tm.Hidden {
		res.Hidden = append(res.Hidden, summary(id, names[id]))
	}
	return connect.NewResponse(res), nil
}

// GetBannedPlayers fills the own profile's Banned tab.
func (s *playerService) GetBannedPlayers(ctx context.Context, req *connect.Request[tfparserv1.GetBannedPlayersRequest]) (*connect.Response[tfparserv1.GetBannedPlayersResponse], error) {
	if req.Msg.GetSteamId() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("steam_id is required"))
	}
	f, err := matchFilter(req.Msg.GetFilter(), req.Msg.GetSteamId(), time.Now())
	if err != nil {
		return nil, err
	}
	list, err := s.store.BannedPlayers(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	unbanned, err := s.store.UnbannedPlayers(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.GetBannedPlayersResponse{}
	for _, p := range append(list, unbanned...) {
		lifted := !p.UnbannedAt.IsZero()
		b := &tfparserv1.BannedPlayer{
			Player: &tfparserv1.PlayerSummary{SteamId: uint64(p.SteamID), CurrentName: p.Name, AvatarUrl: p.AvatarURL,
				MatchCount: int32(p.Matches), Banned: !lifted, VacBanned: p.VAC && !lifted},
			BannedAt: timestamppb.New(p.BannedAt), Vac: p.VAC, LastSeen: timestamppb.New(p.LastSeen), Matches: int32(p.Matches),
		}
		if p.OnlyMatch != 0 {
			b.OnlyMatchId = strconv.FormatInt(p.OnlyMatch, 10)
		}
		if lifted {
			b.UnbannedAt = timestamppb.New(p.UnbannedAt)
			res.Unbanned = append(res.Unbanned, b)
		} else {
			res.Players = append(res.Players, b)
		}
	}
	if res.Sync, err = s.banSync(ctx); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(res), nil
}

// banSync is the Banned tab's status line: whether the ban checks run, as steamSync.once decides.
func (s *playerService) banSync(ctx context.Context) (*tfparserv1.BanSyncStatus, error) {
	st, err := s.store.BanSyncStatus(ctx)
	if err != nil {
		return nil, err
	}
	out := &tfparserv1.BanSyncStatus{Players: int32(st.Players), Checked: int32(st.Checked)}
	if !st.LastCheck.IsZero() {
		out.LastCheck = timestamppb.New(st.LastCheck)
	}
	if s.settings != nil && s.settings().GetOfflineMode() {
		out.Stopped = tfparserv1.BanSyncStatus_STOPPED_OFFLINE
	} else if s.steam != nil {
		status, _, err := s.steam.keyStatus(ctx)
		if err != nil {
			return nil, err
		}
		switch status {
		case tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET:
			out.Stopped = tfparserv1.BanSyncStatus_STOPPED_NO_KEY
		case tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID:
			out.Stopped = tfparserv1.BanSyncStatus_STOPPED_KEY_REFUSED
		case tfparserv1.CredentialStatus_CREDENTIAL_STATUS_UNVERIFIED:
			if st.Checked > 0 { // a key never checked yet is about to be
				out.Stopped = tfparserv1.BanSyncStatus_STOPPED_UNREACHABLE
			}
		}
	}
	return out, nil
}

func teammateStats(t *store.TeammateStats, who *tfparserv1.PlayerSummary) *tfparserv1.TeammateStats {
	ratio := func(a, b int, scale float64) *float64 {
		if b == 0 {
			return nil
		}
		v := float64(a) / float64(b) * scale
		return &v
	}
	out := &tfparserv1.TeammateStats{
		Teammate: who, Matches: int32(t.Matches), Wins: int32(t.Wins), Losses: int32(t.Losses), Ties: int32(t.Ties),
		MatchesWithoutDemo: int32(t.WithoutDemo),
		RoundsWon:          int32(t.RoundsWon), RoundsLost: int32(t.RoundsLost),
		WinPct: ratio(t.Wins, t.Matches, 100), RoundWinPct: ratio(t.RoundsWon, t.RoundsWon+t.RoundsLost, 100),
		Adr: ratio(t.Damage, t.Rounds, 1),
	}
	if t.Matches > 0 {
		out.KdRatio = ratio(t.Kills, max(t.Deaths, 1), 1) // K/D divides by at least one death
	}
	return out
}

func (s *playerService) SetTeammateHidden(ctx context.Context, req *connect.Request[tfparserv1.SetTeammateHiddenRequest]) (*connect.Response[tfparserv1.SetTeammateHiddenResponse], error) {
	if req.Msg.GetSteamId() == 0 || req.Msg.GetTeammateSteamId() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("both players are required"))
	}
	if err := s.store.SetTeammateHidden(ctx, int64(req.Msg.GetSteamId()), int64(req.Msg.GetTeammateSteamId()), req.Msg.GetHidden()); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&tfparserv1.SetTeammateHiddenResponse{}), nil
}

// shownDates is the selection's dates for the window's From and To fields (see
// GetPlayerStatsResponse.dates): end is exclusive, so the newest match's day is the last one.
func shownDates(f store.MatchFilter, st *store.PlayerStats, now time.Time) *tfparserv1.DateRange {
	switch {
	case !f.From.IsZero():
		end := f.To
		if end.IsZero() {
			end = now
		}
		return &tfparserv1.DateRange{Start: timestamppb.New(f.From), End: timestamppb.New(end)}
	case st.First.IsZero():
		return nil
	case f.Recent > 0:
		return &tfparserv1.DateRange{Start: timestamppb.New(st.First), End: timestamppb.New(st.Last.Add(time.Millisecond))}
	}
	return &tfparserv1.DateRange{Start: timestamppb.New(st.First), End: timestamppb.New(now)}
}

// GetWeaponStats serves the profile's Weapons section.
func (s *playerService) GetWeaponStats(ctx context.Context, req *connect.Request[tfparserv1.GetWeaponStatsRequest]) (*connect.Response[tfparserv1.GetWeaponStatsResponse], error) {
	if req.Msg.GetSteamId() == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("steam_id is required"))
	}
	f, err := matchFilter(req.Msg.GetFilter(), req.Msg.GetSteamId(), time.Now())
	if err != nil {
		return nil, err
	}
	s.weaponsOnce.Do(func() {
		if s.weapons == nil {
			s.weapons = weaponstats.NewLibrary(s.store)
		}
	})
	guns, err := s.weapons.Player(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	leftOut, err := s.store.GunStatsLeftOut(ctx, f)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.GetWeaponStatsResponse{MatchesLeftOut: int32(leftOut)}
	for _, g := range guns {
		res.Weapons = append(res.Weapons, &tfparserv1.WeaponStats{
			Weapon: g.Weapon, Rounds: int32(g.Rounds), FullBuyRounds: int32(g.FullRounds), Kills: int32(g.Kills),
			RatingPct:             scaled(g.Rating(), 100),
			KillsPerRound:         weaponRate(g.KillsPerRound, 1),
			DamagePerRound:        weaponRate(g.DamagePerRound, 1),
			AccuracyPct:           weaponRate(g.Accuracy, 100),
			HeadshotPct:           weaponRate(g.HeadshotRate, 100),
			OpeningKillsPerRound:  weaponRate(g.OpeningKills, 1),
			OpeningDeathsPerRound: weaponRate(g.OpeningDeaths, 1),
			DeathsPerRound:        weaponRate(g.DeathsPerRound, 1),
			StoppingPct:           weaponRate(g.Stopping, 100),
			SwingPct:              weaponRate(g.SwingPerRound, 100),
		})
	}
	return connect.NewResponse(res), nil
}

// weaponRate is a weapon stat for the API, its values times scale (100 for percentages).
func weaponRate(st weaponstats.Stat, scale float64) *tfparserv1.WeaponRate {
	return &tfparserv1.WeaponRate{
		Value: scaled(st.Value, scale), Expected: scaled(st.Expected, scale), VsExpectedPct: scaled(st.VsExpected(), 100),
		FullBuy: scaled(st.Full, scale), FullBuyExpected: scaled(st.FullExpected, scale),
		Sample: int32(st.N), FullBuySample: int32(st.FullN),
	}
}

func scaled(v *float64, scale float64) *float64 {
	if v == nil {
		return nil
	}
	x := *v * scale
	return &x
}

// ratingChange is how the Premier rating moved over the selected rated matches (oldest first).
// before is the player's last rated match before them, and every tells that the selection has all
// their rated matches from the first to the last. Then it goes from the rating before the first one
// to the one after the last: before the season's first match, the rating the player finished an
// earlier season with. When the filters leave matches out, their changes
// don't count: the selected ones' are added up. Nil without a change to count.
func ratingChange(rated []store.RatedMatch, before *store.RatedMatch, every bool) *tfparserv1.RatingChange {
	if len(rated) == 0 {
		return nil
	}
	first, last := rated[0], rated[len(rated)-1]
	c := &tfparserv1.RatingChange{Since: timestamppb.New(first.PlayedAt), Until: timestamppb.New(last.PlayedAt), Matches: int32(len(rated))}
	if !every {
		c.Basis, c.Matches = tfparserv1.RatingChange_BASIS_ADDED_UP, 0
		for _, r := range rated {
			if r.Change.Valid {
				c.Change += r.Change.Int32
				c.Matches++
			}
		}
		if c.Matches == 0 {
			return nil
		}
		return c
	}
	switch {
	case before != nil && before.PlayedAt.Before(premierSeasonStart(first.PlayedAt)):
		c.Basis, c.From = tfparserv1.RatingChange_BASIS_SEASON_END, before.Rating
		c.FromAt, c.FromSeason = timestamppb.New(before.PlayedAt), int32(premierSeasonNumber(before.PlayedAt))
	case first.Change.Valid:
		c.Basis, c.From = tfparserv1.RatingChange_BASIS_BEFORE, first.Rating-first.Change.Int32
	case before != nil:
		c.Basis, c.From = tfparserv1.RatingChange_BASIS_BEFORE, before.Rating
	default:
		c.Basis, c.From = tfparserv1.RatingChange_BASIS_FIRST_MATCH, first.Rating
		if c.Matches--; c.Matches == 0 {
			return nil
		}
	}
	c.To = last.Rating
	c.Change = c.To - c.From
	return c
}
