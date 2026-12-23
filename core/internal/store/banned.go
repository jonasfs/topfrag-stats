package store

import (
	"context"
	"database/sql"
	"time"
)

// BannedPlayer is a player banned after the last selected demo they're in (the own
// profile's Banned tab).
type BannedPlayer struct {
	SteamID   int64
	Name      string // current Steam name, else the most recent demo's
	AvatarURL string
	BannedAt  time.Time // when the current ban was noticed
	VAC       bool
	LastSeen  time.Time // their last selected demo before the ban
	Matches   int       // their selected demos before the ban
	OnlyMatch int64     // the match when Matches is 1
}

// BannedPlayers lists every player banned after a selected demo they're in, newest ban first,
// leaving out f.Perspective (the profile's player). The demos come from the whole library: the
// perspective is dropped unless a filter is defined from the player's side (played with or against,
// solo queue, recent form), which keeps to their own matches. Matches without their demo have no
// roster, so a filter for those finds nobody.
func (s *Store) BannedPlayers(ctx context.Context, f MatchFilter) ([]BannedPlayer, error) {
	if f.Demos >= DemosUnavailable {
		return nil, nil
	}
	owner := f.Perspective
	if f.Recent == 0 && len(f.With) == 0 && len(f.Against) == 0 && !f.Solo {
		f.Perspective = 0
	}
	f.WithBanned = false
	from, where, args := f.query()
	rows, err := s.read.QueryContext(ctx, `SELECT b.steam_id, COALESCE(pb.steam_name, pb.name), pb.avatar_url,
			pb.banned_since, pb.vac_banned, COUNT(DISTINCT m.id), MAX(m.played_at), MIN(m.id)
		FROM `+from+` JOIN demo_players b ON b.demo_id = d.id JOIN players pb ON pb.steam_id = b.steam_id
		WHERE `+where+` AND pb.banned_since > m.played_at AND b.steam_id != ?
		GROUP BY b.steam_id
		ORDER BY pb.banned_since DESC, b.steam_id`, append(args, owner)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BannedPlayer
	for rows.Next() {
		var p BannedPlayer
		var avatar sql.NullString
		var banned, last, only int64
		if err := rows.Scan(&p.SteamID, &p.Name, &avatar, &banned, &p.VAC, &p.Matches, &last, &only); err != nil {
			return nil, err
		}
		p.AvatarURL, p.BannedAt, p.LastSeen = avatar.String, time.UnixMilli(banned), time.UnixMilli(last)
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
