package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Download states (downloads.state).
const (
	Downloaded      = 1
	DownloadExpired = 2
	DownloadUnknown = 3
	// The download failed several times; retried every few hours while Valve keeps the demo.
	DownloadFailed = 4
	// Known only from Steam's match history: no share code, no demo.
	DownloadHistory = 5
)

// Download is a match the downloader handled.
type Download struct {
	ShareCode string
	MatchID   uint64
	PlayedAt  time.Time // zero when unknown
	State     int
	Path      string
	DemoURL   string
	Info      []byte // the match as CS2's .dem.info file
	At        time.Time
	// Decoded from Info, for "Demo unavailable" rows; nil keeps what's stored.
	Summary *MissedMatch
}

// MissedMatch is what the Game Coordinator or Steam's match history says about a match.
type MissedMatch struct {
	Scores     [2]int32
	Mode       int32 // tfparser.v1.GameMode, 0 when unknown
	DurationMs int64
	Game       int32  // tfparser.v1.Game, 0 when unknown (downloads are CS2)
	Map        string // empty when unknown
	Players    []MissedPlayer
}

type MissedPlayer struct {
	SteamID                             int64
	Team                                int32
	Kills, Assists, Deaths, Score, MVPs int32
	Name                                string // empty when unknown
	Headshots                           *int32 // nil when unknown
}

func (s *Store) RecordDownload(ctx context.Context, d Download) error {
	tx, err := s.write.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO downloads (share_code, match_id, played_at, state, path, demo_url, info, at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (share_code) DO UPDATE SET match_id = excluded.match_id, played_at = excluded.played_at,
			state = excluded.state, path = excluded.path, demo_url = excluded.demo_url, info = excluded.info, at = excluded.at`,
		d.ShareCode, int64(d.MatchID), nullTime(d.PlayedAt), d.State, nullString(d.Path), nullString(d.DemoURL), d.Info, time.Now().UnixMilli()); err != nil {
		return err
	}
	if m := d.Summary; m != nil {
		if err := saveMissed(ctx, tx, d.ShareCode, m, false); err != nil {
			return err
		}
		if err := absorbHistory(ctx, tx, d.ShareCode, d.PlayedAt, m.Players); err != nil {
			return err
		}
		if _, _, err := linkDownload(ctx, tx, d.ShareCode, 0); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixMilli()
}

const downloadColumns = `share_code, match_id, played_at, state, path, demo_url, info, at`

func scanDownload(row interface{ Scan(...any) error }) (*Download, error) {
	var d Download
	var id, at int64
	var played sql.NullInt64
	var path, url sql.NullString
	if err := row.Scan(&d.ShareCode, &id, &played, &d.State, &path, &url, &d.Info, &at); err != nil {
		return nil, err
	}
	d.MatchID, d.Path, d.DemoURL, d.At = uint64(id), path.String, url.String, time.UnixMilli(at)
	if played.Valid {
		d.PlayedAt = time.UnixMilli(played.Int64)
	}
	return &d, nil
}

// FailedDownloads lists the failed downloads last tried before the given time, oldest first.
func (s *Store) FailedDownloads(ctx context.Context, before time.Time) ([]Download, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+downloadColumns+` FROM downloads WHERE state = ? AND at < ? ORDER BY at`,
		DownloadFailed, before.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Download
	for rows.Next() {
		d, err := scanDownload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// EarlyExpiredDownloads lists the demos recorded as expired with a link, last tried less than
// `within` after their match: Valve may not have published them yet.
func (s *Store) EarlyExpiredDownloads(ctx context.Context, within time.Duration) ([]Download, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+downloadColumns+` FROM downloads WHERE state = ? AND demo_url IS NOT NULL
		AND demo_url != '' AND played_at IS NOT NULL AND at - played_at < ? ORDER BY at`, DownloadExpired, within.Milliseconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Download
	for rows.Next() {
		d, err := scanDownload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

func (s *Store) CountFailedDownloads(ctx context.Context) (int, error) {
	var n int
	err := s.read.QueryRowContext(ctx, `SELECT COUNT(*) FROM downloads WHERE state = ?`, DownloadFailed).Scan(&n)
	return n, err
}

// DownloadByRow is the download a missed match's row stands for (its ID is the negative rowid,
// see MatchFilter.missedQuery), or nil.
func (s *Store) DownloadByRow(ctx context.Context, rowid int64) (*Download, error) {
	d, err := scanDownload(s.read.QueryRowContext(ctx, `SELECT `+downloadColumns+` FROM downloads WHERE rowid = ?`, rowid))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return d, err
}

// DownloadOf is the handled match of a share code, or nil.
func (s *Store) DownloadOf(ctx context.Context, code string) (*Download, error) {
	d, err := scanDownload(s.read.QueryRowContext(ctx, `SELECT `+downloadColumns+` FROM downloads WHERE share_code = ?`, code))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return d, err
}

// Downloads lists every handled match, oldest first.
func (s *Store) Downloads(ctx context.Context) ([]Download, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT `+downloadColumns+` FROM downloads ORDER BY played_at, share_code`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Download
	for rows.Next() {
		d, err := scanDownload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}
