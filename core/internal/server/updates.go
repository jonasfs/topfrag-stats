package server

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/config"
	"topfrag.org/tfparser/core/internal/debuglog"
	"topfrag.org/tfparser/core/internal/store"
	"topfrag.org/tfparser/core/internal/update"
)

// updateNotifiedKey is the version the user was told about: once each.
const updateNotifiedKey = "update_notified"

// updater looks for new versions daily, says so once, and installs one when the user asks.
type updater struct {
	source   *update.Source // nil: no update checks
	version  string
	folder   string // where the installer is downloaded
	store    *store.Store
	settings func() *tfparserv1.Settings
	notify   func(*tfparserv1.Notification)
	changed  func()
	// Tests replace them.
	canInstall func() bool
	install    func(setup string) error

	first, every, retry, closing time.Duration

	ctx context.Context // the daemon's: an update outlives the request

	mu       sync.Mutex
	state    tfparserv1.UpdateStatus
	manifest *update.Manifest // a newer version
}

func newUpdater(ctx context.Context, src *update.Source, dataDir string, st *store.Store, settings func() *tfparserv1.Settings, notify func(*tfparserv1.Notification), changed func()) *updater {
	return &updater{ctx: ctx, source: src, version: config.Version, folder: filepath.Join(dataDir, "updates"), store: st, settings: settings, notify: notify, changed: changed,
		canInstall: update.CanInstall, install: update.Install,
		first: time.Minute, every: 24 * time.Hour, retry: time.Hour, closing: 2 * time.Minute}
}

// status is nil when this build has nowhere to look.
func (u *updater) status() *tfparserv1.UpdateStatus {
	if u.source == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return proto.Clone(&u.state).(*tfparserv1.UpdateStatus)
}

func (u *updater) set(change func(*tfparserv1.UpdateStatus)) {
	u.mu.Lock()
	change(&u.state)
	u.mu.Unlock()
	u.changed()
}

func (u *updater) run(ctx context.Context) {
	os.RemoveAll(u.folder) // the installer this version came with
	if u.source == nil {
		return
	}
	t := time.NewTimer(u.first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		next := u.every
		if u.settings().GetOfflineMode() {
			next = u.retry
		} else if err := u.check(ctx); err != nil && ctx.Err() == nil {
			debuglog.Info.Printf("update check: %v", err)
			next = u.retry
		}
		t.Reset(next)
	}
}

// check asks for the latest version. It leaves an update that's under way alone.
func (u *updater) check(ctx context.Context) error {
	m, err := u.source.Latest(ctx)
	if err != nil {
		return err
	}
	newer := update.Newer(m.Version, u.version)
	u.set(func(s *tfparserv1.UpdateStatus) {
		s.LastChecked = timestamppb.Now()
		if s.State == tfparserv1.UpdateStatus_STATE_DOWNLOADING || s.State == tfparserv1.UpdateStatus_STATE_INSTALLING {
			return
		}
		s.State, s.Error, s.Version, s.Notes, u.manifest = tfparserv1.UpdateStatus_STATE_UP_TO_DATE, "", "", "", nil
		if newer {
			s.State, s.Version, s.Notes, u.manifest = tfparserv1.UpdateStatus_STATE_AVAILABLE, m.Version, m.Since(u.version), m
			s.CanInstall, s.PageUrl = u.canInstall(), u.source.Page
		}
	})
	if !newer {
		return nil
	}
	if told, err := u.store.Value(ctx, updateNotifiedKey); err != nil || told == m.Version {
		return err
	}
	u.notify(&tfparserv1.Notification{Kind: tfparserv1.Notification_KIND_UPDATE_AVAILABLE, Title: "TopFrag Stats " + m.Version + " is available",
		Body: "Click to see what's new and update.", Target: &tfparserv1.Notification_SettingsSection{SettingsSection: tfparserv1.SettingsSection_SETTINGS_SECTION_ABOUT}})
	return u.store.SetValue(ctx, updateNotifiedKey, m.Version)
}

// start downloads the new version and runs it, in the background.
func (u *updater) start(ctx context.Context) error {
	u.mu.Lock()
	m := u.manifest
	if s := u.state.State; s == tfparserv1.UpdateStatus_STATE_DOWNLOADING || s == tfparserv1.UpdateStatus_STATE_INSTALLING {
		u.mu.Unlock()
		return nil
	}
	if m == nil || !u.canInstall() {
		u.mu.Unlock()
		return errors.New("there's no update this copy can install")
	}
	u.state.State, u.state.Percent, u.state.Error = tfparserv1.UpdateStatus_STATE_DOWNLOADING, 0, ""
	u.mu.Unlock()
	u.changed()
	go func() {
		err := u.fetchAndInstall(ctx, m)
		if err == nil {
			// The installer closes this service within seconds; still here means it couldn't.
			select {
			case <-ctx.Done():
				return
			case <-time.After(u.closing):
				err = errors.New("the installer didn't finish")
			}
		}
		if ctx.Err() != nil {
			return
		}
		log.Printf("update to %s: %v", m.Version, err)
		u.set(func(s *tfparserv1.UpdateStatus) {
			s.State, s.Error = tfparserv1.UpdateStatus_STATE_AVAILABLE, updateProblem(err)
		})
	}()
	return nil
}

func (u *updater) fetchAndInstall(ctx context.Context, m *update.Manifest) error {
	setup, err := u.source.Download(ctx, m, u.folder, func(p int) {
		if p%5 == 0 {
			u.set(func(s *tfparserv1.UpdateStatus) { s.Percent = int32(p) })
		}
	})
	if err != nil {
		return err
	}
	u.set(func(s *tfparserv1.UpdateStatus) { s.State = tfparserv1.UpdateStatus_STATE_INSTALLING })
	return u.install(setup)
}

// updateProblem is an error for the user, without its technical part.
func updateProblem(err error) string {
	if errors.Is(err, update.ErrUnreachable) {
		return "The update couldn't be downloaded. Check your connection and try again."
	}
	return "The update didn't work: " + err.Error() + "."
}

func (s *systemService) CheckForUpdate(ctx context.Context, _ *connect.Request[tfparserv1.CheckForUpdateRequest]) (*connect.Response[tfparserv1.CheckForUpdateResponse], error) {
	if s.updates == nil || s.updates.source == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("this build has no update checks"))
	}
	if s.currentSettings().GetOfflineMode() {
		return nil, reasonError(connect.CodeFailedPrecondition, tfparserv1.ErrorReason_ERROR_REASON_OFFLINE_MODE, errors.New("offline mode is on"))
	}
	if err := s.updates.check(ctx); errors.Is(err, update.ErrUnreachable) {
		return nil, connect.NewError(connect.CodeUnavailable, err)
	} else if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&tfparserv1.CheckForUpdateResponse{Update: s.updates.status()}), nil
}

func (s *systemService) InstallUpdate(context.Context, *connect.Request[tfparserv1.InstallUpdateRequest]) (*connect.Response[tfparserv1.InstallUpdateResponse], error) {
	if s.updates == nil || s.updates.source == nil {
		return nil, connect.NewError(connect.CodeUnimplemented, errors.New("this build has no updates"))
	}
	if s.currentSettings().GetOfflineMode() {
		return nil, reasonError(connect.CodeFailedPrecondition, tfparserv1.ErrorReason_ERROR_REASON_OFFLINE_MODE, errors.New("offline mode is on"))
	}
	if err := s.updates.start(s.updates.ctx); err != nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, err)
	}
	return connect.NewResponse(&tfparserv1.InstallUpdateResponse{}), nil
}
