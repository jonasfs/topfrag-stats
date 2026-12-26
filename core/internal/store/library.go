package store

import (
	"context"
	"database/sql"
	"strconv"
	"strings"
	"time"
)

// Date sources in demos.date_source and matches.date_source, best first.
const (
	DateFromInfo     = 1 // Valve's .info file
	DateFromFileName = 2 // e.g. GamersClub's file names
	DateFromModified = 3 // the file's modification time
)

// AddFolder starts watching a folder. Adding one twice is fine.
func (s *Store) AddFolder(ctx context.Context, path string) error {
	_, err := s.write.ExecContext(ctx,
		`INSERT INTO demo_folders (path, added_at) VALUES (?, ?) ON CONFLICT (path) DO NOTHING`, path, time.Now().UnixMilli())
	return err
}

// RemoveFolder stops watching a folder. Its files and stats are kept.
func (s *Store) RemoveFolder(ctx context.Context, path string) error {
	_, err := s.write.ExecContext(ctx, `DELETE FROM demo_folders WHERE path = ?`, path)
	return err
}

// FolderStats is a watched folder with what was found in it.
type FolderStats struct {
	Path       string
	Demos      int
	TotalBytes int64
}

// Folders lists the watched folders, oldest first, with the present files under each.
func (s *Store) Folders(ctx context.Context) ([]FolderStats, error) {
	rows, err := s.read.QueryContext(ctx, `SELECT path FROM demo_folders ORDER BY added_at, path`)
	if err != nil {
		return nil, err
	}
	var out []FolderStats
	for rows.Next() {
		var f FolderStats
		if err := rows.Scan(&f.Path); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		lo, hi := prefixRange(out[i].Path)
		if err := s.read.QueryRowContext(ctx,
			`SELECT COUNT(*), COALESCE(SUM(size), 0) FROM files WHERE present = 1 AND path >= ? AND path < ?`, lo, hi,
		).Scan(&out[i].Demos, &out[i].TotalBytes); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// prefixRange is the range of paths inside folder, for an indexed search: "/a/b/" up to "/a/b0"
// ('0' follows '/').
func prefixRange(folder string) (lo, hi string) {
	sep := "/"
	if strings.Contains(folder, `\`) && !strings.Contains(folder, "/") {
		sep = `\`
	}
	lo = strings.TrimRight(folder, sep) + sep
	return lo, lo[:len(lo)-1] + string(rune(sep[0]+1))
}

// KnownFile is what a scan needs about a file it has seen before.
type KnownFile struct {
	Size       int64
	ModifiedAt time.Time
	DemoID     int64
	Present    bool
}

// FilesIn returns the known files inside folder, by path.
func (s *Store) FilesIn(ctx context.Context, folder string) (map[string]KnownFile, error) {
	lo, hi := prefixRange(folder)
	rows, err := s.read.QueryContext(ctx,
		`SELECT path, size, modified_at, demo_id, present FROM files WHERE path >= ? AND path < ?`, lo, hi)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]KnownFile{}
	for rows.Next() {
		var path string
		var f KnownFile
		var mod int64
		if err := rows.Scan(&path, &f.Size, &mod, &f.DemoID, &f.Present); err != nil {
			return nil, err
		}
		f.ModifiedAt = time.UnixMilli(mod)
		out[path] = f
	}
	return out, rows.Err()
}

// SetFilePresent records whether a scan found the file.
func (s *Store) SetFilePresent(ctx context.Context, path string, present bool) error {
	_, err := s.write.ExecContext(ctx, `UPDATE files SET present = ? WHERE path = ?`, present, path)
	return err
}

// SetDemoDate records when a demo's match was played, unless a better source already did.
func (s *Store) SetDemoDate(ctx context.Context, demoID int64, playedAt time.Time, source int) error {
	_, err := s.write.ExecContext(ctx, `
		UPDATE demos SET played_at = ?, date_source = ?
		WHERE id = ? AND (date_source IS NULL OR date_source >= ?)`,
		playedAt.UnixMilli(), source, demoID, source)
	return err
}

// QueueItem is a demo waiting to be parsed.
type QueueItem struct {
	DemoID int64
	Path   string // a present file with its content
	// Newest modification time among its files: the queue's order.
	ModifiedAt time.Time
	// Parsed before by an older parser version: queued after new demos.
	Outdated bool
}

// Queue lists the demos to parse: pending ones, and ones an older parser version parsed or
// failed on because of the parser (a newer one may fix it). Failures caused by the file aren't
// retried. Demos without a present file are skipped (source missing).
// Failures of the kinds in retriedKinds are retried by a newer parser version; those of the kinds in
// libraryKinds (a "corrupt" file, which a game update can cause) also when the parser libraries
// differ from the ones they failed with, once per library update. An empty libraries disables that.
func (s *Store) Queue(ctx context.Context, parserVersion int32, retriedKinds, libraryKinds []int32, libraries string) ([]QueueItem, error) {
	list := func(ks []int32) string {
		out := "0"
		for _, k := range ks {
			out += "," + strconv.Itoa(int(k))
		}
		return out
	}
	kinds, libKinds := list(retriedKinds), list(libraryKinds)
	rows, err := s.read.QueryContext(ctx, `
		SELECT d.id, d.status != ?, f.path, f.modified_at
		FROM demos d JOIN files f ON f.demo_id = d.id AND f.present = 1
		WHERE d.status = ?
			OR (d.status = ? AND d.parser_version < ?)
			OR (d.status = ? AND d.parser_version < ? AND d.failure_kind IN (`+kinds+`))
			OR (d.status = ? AND ? != '' AND d.failure_kind IN (`+libKinds+`) AND COALESCE(d.demoinfocs_version, '') != ?)
		ORDER BY d.id, f.modified_at DESC`,
		DemoPending, DemoPending, DemoParsed, parserVersion, DemoFailed, parserVersion, DemoFailed, libraries, libraries)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QueueItem
	for rows.Next() {
		var it QueueItem
		var mod int64
		if err := rows.Scan(&it.DemoID, &it.Outdated, &it.Path, &mod); err != nil {
			return nil, err
		}
		it.ModifiedAt = time.UnixMilli(mod)
		if n := len(out); n > 0 && out[n-1].DemoID == it.DemoID {
			continue // the newest file of each demo
		}
		out = append(out, it)
	}
	return out, rows.Err()
}

// DemoStatus is a demo's parse status, for the scanner's "is this one new?" check.
func (s *Store) DemoStatus(ctx context.Context, demoID int64) (status int, parserVersion int32, err error) {
	var v sql.NullInt32
	err = s.read.QueryRowContext(ctx, `SELECT status, parser_version FROM demos WHERE id = ?`, demoID).Scan(&status, &v)
	return status, v.Int32, err
}

// LibraryCounts is a summary for the library status.
type LibraryCounts struct {
	Demos, Parsed, Failed, Pending, Outdated, SourceMissing int
	Matches                                                 int
	// Present files and their total size.
	Files int
	Bytes int64
}

func (s *Store) LibraryCounts(ctx context.Context, parserVersion int32) (LibraryCounts, error) {
	var c LibraryCounts
	err := s.read.QueryRowContext(ctx, `
		SELECT COUNT(*),
			COALESCE(SUM(status = ?), 0), COALESCE(SUM(status = ?), 0), COALESCE(SUM(status = ?), 0),
			COALESCE(SUM(status = ? AND parser_version < ?), 0),
			COALESCE(SUM(NOT EXISTS (SELECT 1 FROM files f WHERE f.demo_id = demos.id AND f.present = 1)), 0)
		FROM demos`,
		DemoParsed, DemoFailed, DemoPending, DemoParsed, parserVersion,
	).Scan(&c.Demos, &c.Parsed, &c.Failed, &c.Pending, &c.Outdated, &c.SourceMissing)
	if err != nil {
		return c, err
	}
	err = s.read.QueryRowContext(ctx, `
		SELECT (SELECT COUNT(*) FROM matches), COUNT(*), COALESCE(SUM(size), 0) FROM files WHERE present = 1`,
	).Scan(&c.Matches, &c.Files, &c.Bytes)
	return c, err
}

// ParseOrder returns the newest file time of each parsed demo, in the order they were parsed. For
// tests of the queue's order.
func (s *Store) ParseOrder(ctx context.Context) ([]time.Time, error) {
	rows, err := s.read.QueryContext(ctx, `
		SELECT MAX(f.modified_at) FROM demos d JOIN files f ON f.demo_id = d.id
		WHERE d.status = ? GROUP BY d.id ORDER BY d.parsed_at, d.id`, DemoParsed)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []time.Time
	for rows.Next() {
		var ms int64
		if err := rows.Scan(&ms); err != nil {
			return nil, err
		}
		out = append(out, time.UnixMilli(ms))
	}
	return out, rows.Err()
}

// LatestDownload is a match whose demo was downloaded, with the score from the player's side.
type LatestDownload struct {
	MatchID, AtMs        int64
	Map                  string
	OwnScore, EnemyScore int32
}

// LatestDownloads lists the last n matches downloaded and parsed, newest first. For a match the
// player isn't in, the score is the first team's.
func (s *Store) LatestDownloads(ctx context.Context, player int64, n int) ([]LatestDownload, error) {
	rows, err := s.read.QueryContext(ctx, `
		SELECT d.match_id, w.at, COALESCE(d.map, ''), own.score, enemy.score
		FROM downloads w JOIN demos d ON d.id = w.demo_id
		LEFT JOIN demo_players p ON p.demo_id = d.id AND p.steam_id = ?
		JOIN demo_teams own ON own.demo_id = d.id AND own.team = COALESCE(p.team, 0)
		JOIN demo_teams enemy ON enemy.demo_id = d.id AND enemy.team = 1 - own.team
		WHERE w.state = 1 AND d.status = ? AND d.match_id IS NOT NULL
		ORDER BY w.at DESC LIMIT ?`, player, DemoParsed, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LatestDownload
	for rows.Next() {
		var m LatestDownload
		if err := rows.Scan(&m.MatchID, &m.AtMs, &m.Map, &m.OwnScore, &m.EnemyScore); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
