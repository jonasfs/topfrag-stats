package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/config"
	"topfrag.org/tfparser/core/internal/store"
)

// RestoreFile is where a backup being restored waits in the data folder until the daemon
// restarts and puts it in place of the database.
const RestoreFile = "restore.db"

// ErrRestart is what Server.Run returns when the daemon must restart, after a restore: the
// caller closes the store, moves RestoreFile over the database and starts again.
var ErrRestart = errors.New("restart requested")

// backupName is a backup's file name: when it was made and by which app version, so listing
// backups doesn't open each one; automatic ones end in -auto. The ID the API uses is the name.
func backupName(at time.Time, automatic bool) string {
	auto := ""
	if automatic {
		auto = autoSuffix
	}
	return fmt.Sprintf(backupPrefix+"%s-v%s%s.db", at.UTC().Format("20060102-150405.000"), config.Version, auto)
}

const (
	autoSuffix   = "-auto"
	backupPrefix = "topfrag-stats-"
	// The prefix up to 0.9.1: those backups are listed too.
	oldBackupPrefix = "tfparser-"
)

// Automatic backups: checked hourly, the first a minute after start.
const (
	autoBackupCheck = time.Hour
	autoBackupFirst = time.Minute
)

func (s *systemService) backupFolder() string {
	return s.currentSettings().GetBackup().GetFolder()
}

// CreateBackup copies the database into the backup folder now.
func (s *systemService) CreateBackup(ctx context.Context, _ *connect.Request[tfparserv1.CreateBackupRequest]) (*connect.Response[tfparserv1.CreateBackupResponse], error) {
	b, err := s.backup(ctx, false)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&tfparserv1.CreateBackupResponse{Backup: b}), nil
}

func (s *systemService) backup(ctx context.Context, automatic bool) (*tfparserv1.Backup, error) {
	dir := s.backupFolder()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, backupName(time.Now(), automatic))
	// Written under a name the listing skips, and renamed once complete: a backup still being
	// written is never listed, restored or pruned.
	part := path + ".part"
	if err := s.store.BackupTo(ctx, part); err != nil {
		os.Remove(part)
		os.Remove(part + "-journal")
		return nil, err
	}
	if err := os.Rename(part, path); err != nil {
		os.Remove(part)
		return nil, err
	}
	return backupInfo(path)
}

func backupInfo(path string) (*tfparserv1.Backup, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	name := filepath.Base(path)
	b := &tfparserv1.Backup{Id: name, Path: path, SizeBytes: info.Size(), CreatedAt: timestamppb.New(info.ModTime())}
	rest, ok := strings.CutPrefix(name, backupPrefix)
	if !ok {
		rest, ok = strings.CutPrefix(name, oldBackupPrefix)
	}
	if ok {
		rest = strings.TrimSuffix(rest, ".db")
		rest, b.Automatic = strings.CutSuffix(rest, autoSuffix)
		stamp, version, _ := strings.Cut(rest, "-v")
		if at, err := time.Parse("20060102-150405.000", stamp); err == nil {
			b.CreatedAt = timestamppb.New(at)
		}
		b.AppVersion = version
	}
	return b, nil
}

// ListBackups lists the backups in the backup folder, newest first.
func (s *systemService) ListBackups(context.Context, *connect.Request[tfparserv1.ListBackupsRequest]) (*connect.Response[tfparserv1.ListBackupsResponse], error) {
	s.autoMu.Lock()
	failed := s.autoErr
	s.autoMu.Unlock()
	return connect.NewResponse(&tfparserv1.ListBackupsResponse{Backups: s.backups(), AutomaticError: failed}), nil
}

// backups are the backups in the backup folder, newest first.
func (s *systemService) backups() []*tfparserv1.Backup {
	paths, _ := filepath.Glob(filepath.Join(s.backupFolder(), backupPrefix+"*.db"))
	old, _ := filepath.Glob(filepath.Join(s.backupFolder(), oldBackupPrefix+"*.db"))
	paths = append(paths, old...)
	var out []*tfparserv1.Backup
	for _, p := range paths {
		if b, err := backupInfo(p); err == nil {
			out = append(out, b)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].GetCreatedAt().AsTime().After(out[j].GetCreatedAt().AsTime()) })
	return out
}

// runAutoBackups makes the automatic backups until ctx ends.
func (s *systemService) runAutoBackups(ctx context.Context) {
	t := time.NewTimer(autoBackupFirst)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.autoBackup(ctx, time.Now())
			t.Reset(autoBackupCheck)
		}
	}
}

// autoBackup makes a backup when the newest one, of any kind, is older than the interval, then
// keeps only the newest keep_count automatic ones. Not during a match: it waits for the next check.
func (s *systemService) autoBackup(ctx context.Context, now time.Time) {
	if s.game != nil && s.game.inMatch() {
		return
	}
	cfg := s.currentSettings().GetBackup()
	interval := time.Duration(max(cfg.GetIntervalDays(), 1)) * 24 * time.Hour
	if list := s.backups(); len(list) > 0 && now.Sub(list[0].GetCreatedAt().AsTime()) < interval {
		return
	}
	_, err := s.backup(ctx, true)
	s.autoMu.Lock()
	s.autoErr = ""
	if err != nil {
		s.autoErr = err.Error()
	}
	s.autoMu.Unlock()
	if err != nil {
		log.Printf("backups: automatic backup: %v", err) // also goes to the debug file
		return
	}
	s.pruneAutoBackups(int(max(cfg.GetKeepCount(), 1)))
}

// pruneAutoBackups deletes the automatic backups beyond the newest keep; others are never deleted.
func (s *systemService) pruneAutoBackups(keep int) {
	n := 0
	for _, b := range s.backups() {
		if !b.GetAutomatic() {
			continue
		}
		if n++; n > keep {
			if err := os.Remove(b.GetPath()); err != nil {
				log.Printf("backups: removing an old automatic backup: %v", err)
			}
		}
	}
}

// RestoreBackup replaces the database with a backup: the backup is checked, the current
// database is backed up first, and the daemon restarts with the restored one, so every UI
// reconnects and refetches.
func (s *systemService) RestoreBackup(ctx context.Context, req *connect.Request[tfparserv1.RestoreBackupRequest]) (*connect.Response[tfparserv1.RestoreBackupResponse], error) {
	var src string
	switch {
	case req.Msg.GetBackupId() != "":
		id := req.Msg.GetBackupId()
		if id != filepath.Base(id) || !strings.HasSuffix(id, ".db") {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("invalid backup ID"))
		}
		src = filepath.Join(s.backupFolder(), id)
	case req.Msg.GetPath() != "":
		src = filepath.Clean(req.Msg.GetPath())
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("no backup given"))
	}
	if s.restart == nil {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("restoring isn't possible here"))
	}
	switch _, err := store.CheckBackup(ctx, src); {
	case errors.Is(err, os.ErrNotExist):
		return nil, connect.NewError(connect.CodeNotFound, errors.New("backup not found"))
	case errors.Is(err, store.ErrSchemaTooNew):
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	case err != nil:
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	// Copy it into the data folder first: the source may be on a drive that's gone by the restart.
	pending := filepath.Join(s.dataDir, RestoreFile)
	if err := copyFile(src, pending); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	previous, err := s.backup(ctx, false)
	if err != nil {
		os.Remove(pending)
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("backing up the current data first: %w", err))
	}
	go s.restart() // after the response is sent
	return connect.NewResponse(&tfparserv1.RestoreBackupResponse{Previous: previous}), nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

// ApplyRestore puts a pending restore in place of the database at dbPath; the store must be
// closed. It reports whether there was one.
func ApplyRestore(dataDir, dbPath string) (bool, error) {
	pending := filepath.Join(dataDir, RestoreFile)
	if _, err := os.Stat(pending); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return true, os.Rename(pending, dbPath)
}
