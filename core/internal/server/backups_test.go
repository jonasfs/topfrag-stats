package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/store"
)

// TestRestoreBackup backs up, changes a setting, restores, and checks the daemon asks to restart
// and comes back with the backup's data and a backup of what it replaced.
func TestRestoreBackup(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "tfparser.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(ctx, st, dir, 0, Options{Secrets: secrets.InFileFor(dir)})
	if err != nil {
		t.Fatal(err)
	}
	ran := make(chan error, 1)
	go func() { ran <- srv.Run(ctx) }()
	base := "http://" + srv.Addr()
	client := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)
	setViewingAs := func(id uint64) {
		t.Helper()
		if _, err := client.UpdateSettings(ctx, connect.NewRequest(&tfparserv1.UpdateSettingsRequest{
			Settings:   &tfparserv1.Settings{ViewingAsSteamId: id},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"viewing_as_steam_id"}},
		})); err != nil {
			t.Fatal(err)
		}
	}

	setViewingAs(111)
	made, err := client.CreateBackup(ctx, connect.NewRequest(&tfparserv1.CreateBackupRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	b := made.Msg.GetBackup()
	if !strings.HasPrefix(b.GetId(), backupPrefix) || b.GetSizeBytes() == 0 || b.GetAppVersion() == "" {
		t.Errorf("backup: %+v", b)
	}
	setViewingAs(222)

	junk := filepath.Join(dir, "junk.db")
	os.WriteFile(junk, []byte("not a database"), 0o644)
	if _, err := client.RestoreBackup(ctx, connect.NewRequest(&tfparserv1.RestoreBackupRequest{
		Source: &tfparserv1.RestoreBackupRequest_Path{Path: junk}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("junk file: %v", err)
	}
	if _, err := client.RestoreBackup(ctx, connect.NewRequest(&tfparserv1.RestoreBackupRequest{
		Source: &tfparserv1.RestoreBackupRequest_BackupId{BackupId: "../tfparser.db"}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("path in the ID: %v", err)
	}

	res, err := client.RestoreBackup(ctx, connect.NewRequest(&tfparserv1.RestoreBackupRequest{
		Source: &tfparserv1.RestoreBackupRequest_BackupId{BackupId: b.GetId()}}))
	if err != nil {
		t.Fatal(err)
	}
	if err := <-ran; !errors.Is(err, ErrRestart) {
		t.Fatalf("Run returned %v, want a restart", err)
	}
	st.Close()
	if ok, err := ApplyRestore(dir, dbPath); !ok || err != nil {
		t.Fatalf("apply: %v %v", ok, err)
	}
	st, err = store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if s, _ := st.LoadSettings(ctx); !strings.Contains(s, `"111"`) {
		t.Errorf("restored settings: %s", s)
	}
	// The data it replaced is in the backup made first.
	prev, err := store.Open(ctx, res.Msg.GetPrevious().GetPath())
	if err != nil {
		t.Fatal(err)
	}
	defer prev.Close()
	if s, _ := prev.LoadSettings(ctx); !strings.Contains(s, `"222"`) {
		t.Errorf("backup made before restoring: %s", s)
	}
	if ok, _ := ApplyRestore(dir, dbPath); ok {
		t.Error("restore applied twice")
	}
}

func TestListBackups(t *testing.T) {
	base, _ := startServer(t)
	client := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)
	ctx := context.Background()
	if res, err := client.ListBackups(ctx, connect.NewRequest(&tfparserv1.ListBackupsRequest{})); err != nil || len(res.Msg.GetBackups()) != 0 {
		t.Fatalf("empty: %v %v", res, err)
	}
	if _, err := client.CreateBackup(ctx, connect.NewRequest(&tfparserv1.CreateBackupRequest{})); err != nil {
		t.Fatal(err)
	}
	res, err := client.ListBackups(ctx, connect.NewRequest(&tfparserv1.ListBackupsRequest{}))
	if err != nil || len(res.Msg.GetBackups()) != 1 {
		t.Fatalf("after one: %v %v", res, err)
	}
}

// TestAutoBackups checks the schedule (a backup when the newest is older than the interval),
// pruning (only automatic ones, beyond keep_count) and the failure message.
func TestAutoBackups(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "tfparser.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := New(ctx, st, dir, 0, Options{Secrets: secrets.InFileFor(dir)})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.listener.Close()
	sys := srv.system
	folder := filepath.Join(dir, "backups")
	setBackup := func(folder string) {
		t.Helper()
		if _, err := sys.UpdateSettings(ctx, connect.NewRequest(&tfparserv1.UpdateSettingsRequest{
			Settings:   &tfparserv1.Settings{Backup: &tfparserv1.BackupSettings{Folder: folder, IntervalDays: 7, KeepCount: 2}},
			UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"backup"}},
		})); err != nil {
			t.Fatal(err)
		}
	}
	setBackup(folder)
	list := func() (auto, manual int, failed string) {
		t.Helper()
		res, err := sys.ListBackups(ctx, connect.NewRequest(&tfparserv1.ListBackupsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		for _, b := range res.Msg.GetBackups() {
			if b.GetAutomatic() != strings.HasSuffix(b.GetId(), "-auto.db") || b.GetAppVersion() == "" || strings.Contains(b.GetAppVersion(), "auto") {
				t.Errorf("backup %+v", b)
			}
			if b.GetAutomatic() {
				auto++
			} else {
				manual++
			}
		}
		return auto, manual, res.Msg.GetAutomaticError()
	}
	day := 24 * time.Hour
	now := time.Now()

	sys.autoBackup(ctx, now) // none yet: one now
	sys.autoBackup(ctx, now) // the newest is new: none
	if a, m, _ := list(); a != 1 || m != 0 {
		t.Fatalf("after the first: %d automatic, %d manual", a, m)
	}
	if _, err := sys.CreateBackup(ctx, connect.NewRequest(&tfparserv1.CreateBackupRequest{})); err != nil {
		t.Fatal(err)
	}
	sys.autoBackup(ctx, now.Add(6*day)) // a manual backup counts as the newest
	if a, _, _ := list(); a != 1 {
		t.Errorf("made one %d days before it was due", 6)
	}
	for i := range 3 {
		time.Sleep(2 * time.Millisecond) // distinct names
		sys.autoBackup(ctx, now.Add(time.Duration(8*(i+1))*day))
	}
	if a, m, _ := list(); a != 2 || m != 1 {
		t.Errorf("after pruning: %d automatic, %d manual; want 2 and 1", a, m)
	}

	// A folder that can't be made: the error shows until a backup works.
	blocker := filepath.Join(dir, "a-file")
	os.WriteFile(blocker, nil, 0o600)
	setBackup(filepath.Join(blocker, "backups"))
	sys.autoBackup(ctx, now.Add(100*day))
	if _, _, failed := list(); failed == "" {
		t.Error("no error after a failed automatic backup")
	}
	setBackup(folder)
	sys.autoBackup(ctx, now.Add(100*day))
	if _, _, failed := list(); failed != "" {
		t.Errorf("error %q after a working backup", failed)
	}
}
