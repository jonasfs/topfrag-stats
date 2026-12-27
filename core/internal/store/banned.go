package store

import (
	"context"
	"database/sql"
	"math"
	"time"
)

// BannedPlayer is a player banned after the last selected demo they're in (the own
// profile's Banned tab), whether or not the ban was lifted since.
type BannedPlayer struct {
	SteamID    int64
	Name       string // current Steam name, else the most recent demo's
	AvatarURL  string
	BannedAt   time.Time // when the current ban, or the one lifted, was noticed
	UnbannedAt time.Time // when it was noticed lifted; zero for a current ban
	VAC        bool
	LastSeen   time.Time // their last selected demo before the ban
	Matches    int       // their selected demos before the ban
	OnlyMatch  int64     // the match when Matches is 1
}

// BannedPlayers lists every player banned after a selected demo they're in, newest ban first,
// leaving out f.Perspective (the profile's player). The demos come from the whole library: the
// perspective is dropped unless a filter is defined from the player's side (played with or against,
// solo queue, recent form), which keeps to their own matches. Matches without their demo have no
// roster, so a filter for those finds nobody. f.From and f.To are when the player was banned, not
// when the demos were played: the demos can be from any time before the ban.
func (s *Store) BannedPlayers(ctx context.Context, f MatchFilter) ([]BannedPlayer, error) {
	return s.bannedPlayers(ctx, f, `SELECT steam_id, banned_since AS banned_at, vac_banned AS vac, 0 AS unbanned_at
		FROM players WHERE banned_since IS NOT NULL`)
}

// UnbannedPlayers lists the players whose last ban was lifted and who have no other, as
// BannedPlayers does, latest lifted first. A VAC ban comes before a game ban lifted with it.
func (s *Store) UnbannedPlayers(ctx context.Context, f MatchFilter) ([]BannedPlayer, error) {
	return s.bannedPlayers(ctx, f, `SELECT c.steam_id, COALESCE(MAX(CASE WHEN c.kind = 1 THEN c.noticed_at END), MAX(c.noticed_at)) AS banned_at,
			MAX(c.kind = 1) AS vac, u.at AS unbanned_at
		FROM (SELECT steam_id, MAX(noticed_at) AS at FROM ban_changes WHERE kind = 3 GROUP BY steam_id) u
		JOIN players p ON p.steam_id = u.steam_id AND p.banned_since IS NULL
		JOIN ban_changes c ON c.steam_id = u.steam_id AND c.kind != 3 AND c.noticed_at <= u.at
			AND NOT EXISTS (SELECT 1 FROM ban_changes e WHERE e.steam_id = c.steam_id AND e.kind = 3
				AND e.noticed_at >= c.noticed_at AND e.noticed_at < u.at)
		GROUP BY c.steam_id`)
}

// bannedPlayers lists the players of the query bans: steam_id, banned_at, vac, unbanned_at.
func (s *Store) bannedPlayers(ctx context.Context, f MatchFilter, bans string) ([]BannedPlayer, error) {
	if f.Demos >= DemosUnavailable {
		return nil, nil
	}
	owner := f.Perspective
	if f.Recent == 0 && len(f.With) == 0 && len(f.Against) == 0 && !f.Solo {
		f.Perspective = 0
	}
	f.WithBanned = false
	start, end := int64(math.MinInt64), int64(math.MaxInt64)
	if !f.From.IsZero() {
		start = f.From.UnixMilli()
	}
	if !f.To.IsZero() {
		end = f.To.UnixMilli()
	}
	f.From, f.To = time.Time{}, time.Time{}
	from, where, args := f.query()
	rows, err := s.read.QueryContext(ctx, `SELECT b.steam_id, COALESCE(pb.steam_name, pb.name), pb.avatar_url,
			x.banned_at, x.vac, x.unbanned_at, COUNT(DISTINCT m.id), MAX(m.played_at), MIN(m.id)
		FROM `+from+` JOIN demo_players b ON b.demo_id = d.id JOIN players pb ON pb.steam_id = b.steam_id
			JOIN (`+bans+`) x ON x.steam_id = b.steam_id
		WHERE `+where+` AND x.banned_at > m.played_at AND x.banned_at >= ? AND x.banned_at < ? AND b.steam_id != ?
		GROUP BY b.steam_id
		ORDER BY x.unbanned_at DESC, x.banned_at DESC, b.steam_id`, append(args, start, end, owner)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BannedPlayer
	for rows.Next() {
		var p BannedPlayer
		var avatar sql.NullString
		var banned, unbanned, last, only int64
		if err := rows.Scan(&p.SteamID, &p.Name, &avatar, &banned, &p.VAC, &unbanned, &p.Matches, &last, &only); err != nil {
			return nil, err
		}
		p.AvatarURL, p.BannedAt, p.LastSeen = avatar.String, time.UnixMilli(banned), time.UnixMilli(last)
		if unbanned != 0 {
			p.UnbannedAt = time.UnixMilli(unbanned)
		}
		if p.Matches == 1 {
			p.OnlyMatch = only
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// OnlyMatch is the one match a player is in, for a ban notification to open it instead of their
// profile; 0 when they're in several (or none).
func (s *Store) OnlyMatch(ctx context.Context, steamID int64) (int64, error) {
	var n, id int64
	err := s.read.QueryRowContext(ctx, `SELECT COUNT(DISTINCT m.id), COALESCE(MIN(m.id), 0)
		FROM demo_players b JOIN demos d ON d.id = b.demo_id JOIN matches m ON m.primary_demo = d.id
		WHERE b.steam_id = ? AND d.status != 0`, steamID).Scan(&n, &id)
	if err != nil || n != 1 {
		return 0, err
	}
	return id, nil
}
