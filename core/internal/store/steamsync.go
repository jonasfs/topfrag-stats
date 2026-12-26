package store

import (
	"context"
	"database/sql"
	"time"
)

// Ban change kinds, as tfparser.v1.BanChange.Kind.
const (
	BanVAC      = 1
	BanGame     = 2
	BanUnbanned = 3
)

// SteamProfile is what the sync learned about a player's Steam profile.
type SteamProfile struct {
	SteamID               int64
	Name                  string
	AvatarHash, AvatarURL string
}

// BanState is a player's ban state at a check.
type BanState struct {
	SteamID          int64
	VAC              bool
	GameBans         int
	DaysSinceLastBan int
}

// NewBan is a ban noticed after the baseline, or a ban lifted (BanUnbanned): it notifies.
type NewBan struct {
	SteamID int64
	Kind    int
	WasVAC  bool // of a lifted ban: it was a VAC ban
}

// Sync schedule: players never checked first (new matches' players), then those seen in
// the last two weeks hourly, everyone else daily.
const (
	recentPlayers = 14 * 24 * time.Hour
	recentEvery   = time.Hour
	othersEvery   = 24 * time.Hour
)

// PlayersToSync lists up to limit players due for a Steam check, most urgent first.
func (s *Store) PlayersToSync(ctx context.Context, now time.Time, limit int) ([]int64, error) {
	rows, err := s.read.QueryContext(ctx, `
		SELECT steam_id FROM players
		WHERE synced_at IS NULL
			OR (last_seen_at >= ? AND synced_at < ?)
			OR synced_at < ?
		ORDER BY synced_at IS NOT NULL, last_seen_at DESC, synced_at
		LIMIT ?`,
		now.Add(-recentPlayers).UnixMilli(), now.Add(-recentEvery).UnixMilli(), now.Add(-othersEvery).UnixMilli(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SaveSync stores one check of these players: their Steam profiles (deleted accounts have
// none) and bans. A player's first check records a silent baseline; afterwards, a new ban or an
// unban is recorded with today's date, and both are returned for notifications.
func (s *Store) SaveSync(ctx context.Context, now time.Time, ids []int64, profiles []SteamProfile, bans []BanState) ([]NewBan, error) {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	for _, p := range profiles {
		if _, err := tx.ExecContext(ctx, `UPDATE players SET steam_name = ?, avatar_hash = ?, avatar_url = ? WHERE steam_id = ?`,
			nullString(p.Name), nullString(p.AvatarHash), nullString(p.AvatarURL), p.SteamID); err != nil {
			return nil, err
		}
	}
	day := 24 * time.Hour
	var notify []NewBan
	for _, b := range bans {
		var synced sql.NullInt64
		var vac bool
		var games int
		err := tx.QueryRowContext(ctx, `SELECT synced_at, vac_banned, game_bans FROM players WHERE steam_id = ?`, b.SteamID).Scan(&synced, &vac, &games)
		if err == sql.ErrNoRows {
			continue
		} else if err != nil {
			return nil, err
		}
		baseline := !synced.Valid
		since := now.Add(-time.Duration(b.DaysSinceLastBan) * day)
		wasBanned, isBanned := vac || games > 0, b.VAC || b.GameBans > 0
		record := func(kind int, at time.Time) error {
			_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO ban_changes VALUES (?, ?, ?, ?)`, b.SteamID, kind, at.UnixMilli(), baseline)
			return err
		}
		at := now // when the new ban started: dated by Steam at the baseline
		if baseline {
			at = since
		}
		var kind int
		switch {
		case b.VAC && !vac:
			kind = BanVAC
		case b.GameBans > games:
			kind = BanGame
		}
		switch {
		case kind != 0:
			if err := record(kind, at); err != nil {
				return nil, err
			}
			if !baseline {
				notify = append(notify, NewBan{SteamID: b.SteamID, Kind: kind})
			}
		case wasBanned && !isBanned:
			if err := record(BanUnbanned, now); err != nil { // Valve or the game's developer reversed it
				return nil, err
			}
			notify = append(notify, NewBan{SteamID: b.SteamID, Kind: BanUnbanned, WasVAC: vac})
		}
		// When the current ban started, kept while it lasts, cleared by an unban. A VAC ban comes
		// before a game ban, so a later game ban doesn't change its date.
		update := `UPDATE players SET vac_banned = ?, game_bans = ?, banned_since = ? WHERE steam_id = ?`
		var bannedSince any
		switch {
		case !isBanned:
		case kind == BanVAC || kind == BanGame && !vac:
			bannedSince = at.UnixMilli()
		default:
			update = `UPDATE players SET vac_banned = ?, game_bans = ?, banned_since = COALESCE(banned_since, ?) WHERE steam_id = ?`
			bannedSince = since.UnixMilli()
		}
		if _, err := tx.ExecContext(ctx, update, b.VAC, b.GameBans, bannedSince, b.SteamID); err != nil {
			return nil, err
		}
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE players SET synced_at = ? WHERE steam_id = ?`, now.UnixMilli(), id); err != nil {
			return nil, err
		}
	}
	return notify, tx.Commit()
}

// BanSyncStatus is how the ban checks are doing over the whole library.
type BanSyncStatus struct {
	Players, Checked int
	LastCheck        time.Time // zero before the first
}

func (s *Store) BanSyncStatus(ctx context.Context) (BanSyncStatus, error) {
	var st BanSyncStatus
	var last sql.NullInt64
	err := s.read.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(synced_at), MAX(synced_at) FROM players`).
		Scan(&st.Players, &st.Checked, &last)
	if last.Valid {
		st.LastCheck = time.UnixMilli(last.Int64)
	}
	return st, err
}

// BanChange is one entry of a player's ban history.
type BanChange struct {
	Kind      int
	NoticedAt time.Time
}

// SteamInfo is what the sync knows about a player, for profiles.
type SteamInfo struct {
	AvatarHash, AvatarURL string
	Banned                bool // VAC or game banned
	VAC                   bool
	History               []BanChange // oldest first
}

func (s *Store) SteamInfo(ctx context.Context, steamID int64) (SteamInfo, error) {
	var info SteamInfo
	var hash, url sql.NullString
	err := s.read.QueryRowContext(ctx, `SELECT avatar_hash, avatar_url, vac_banned OR game_bans > 0, vac_banned FROM players WHERE steam_id = ?`, steamID).
		Scan(&hash, &url, &info.Banned, &info.VAC)
	if err == sql.ErrNoRows {
		return info, ErrNoPlayer
	} else if err != nil {
		return info, err
	}
	info.AvatarHash, info.AvatarURL = hash.String, url.String
	rows, err := s.read.QueryContext(ctx, `SELECT kind, noticed_at FROM ban_changes WHERE steam_id = ? ORDER BY noticed_at`, steamID)
	if err != nil {
		return info, err
	}
	defer rows.Close()
	for rows.Next() {
		var c BanChange
		var at int64
		if err := rows.Scan(&c.Kind, &at); err != nil {
			return info, err
		}
		c.NoticedAt = time.UnixMilli(at)
		info.History = append(info.History, c)
	}
	return info, rows.Err()
}

// AvatarsToFetch lists avatars known from Steam but not cached yet: hash and URL. cached says
// whether a hash's file exists.
func (s *Store) AvatarsToFetch(ctx context.Context, cached func(hash string) bool, limit int) (map[string]string, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT DISTINCT avatar_hash, avatar_url FROM players
		WHERE avatar_hash IS NOT NULL AND avatar_url IS NOT NULL ORDER BY last_seen_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() && len(out) < limit {
		var hash, url string
		if err := rows.Scan(&hash, &url); err != nil {
			return nil, err
		}
		if !cached(hash) {
			out[hash] = url
		}
	}
	return out, rows.Err()
}
