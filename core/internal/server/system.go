package server

import (
	"context"
	"errors"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/config"
	"topfrag.org/tfparser/core/internal/debuglog"
	"topfrag.org/tfparser/core/internal/events"
	"topfrag.org/tfparser/core/internal/store"
)

type systemService struct {
	tfparserv1connect.UnimplementedSystemServiceHandler

	store    *store.Store
	bus      *events.Bus
	dataDir  string
	shutdown func()
	// restart stops the server so the daemon starts again (after a restore); nil in tests that
	// can't restart.
	restart func()

	// onChange applies settings and the pause to background work.
	onChange  func(settings *tfparserv1.Settings, paused bool)
	game      *gameManager
	steam     *steamService
	downloads *downloadManager
	updates   *updater

	mu          sync.Mutex
	settings    *tfparserv1.Settings
	paused      bool
	pausedUntil time.Time
	resumeTimer *time.Timer

	// Why the last automatic backup failed; empty after one succeeds.
	autoMu  sync.Mutex
	autoErr string
}

func newSystemService(ctx context.Context, st *store.Store, bus *events.Bus, dataDir string, shutdown func()) (*systemService, error) {
	s := &systemService{store: st, bus: bus, dataDir: dataDir, shutdown: shutdown}
	settings := defaultSettings(dataDir)
	data, err := st.LoadSettings(ctx)
	if err != nil {
		return nil, err
	}
	if data != "" {
		if err := protojson.Unmarshal([]byte(data), settings); err != nil {
			return nil, err
		}
	}
	s.settings = settings
	return s, nil
}

func (s *systemService) status() *tfparserv1.GetStatusResponse {
	s.mu.Lock()
	defer s.mu.Unlock()

	steam := &tfparserv1.SteamConnection{State: tfparserv1.SteamConnection_STATE_NOT_CONFIGURED}
	if s.settings.GetOfflineMode() {
		steam.State = tfparserv1.SteamConnection_STATE_OFFLINE_MODE
	}
	if s.steam != nil {
		steam = s.steam.connection(context.Background(), s.settings.GetOfflineMode())
	}
	st := &tfparserv1.GetStatusResponse{
		Version:          config.Version,
		BackgroundPaused: s.paused,
		Steam:            steam,
		DebugFile:        debuglog.Default.Path(),
	}
	if s.steam != nil {
		st.SteamHistory = s.steam.historyStatus()
	}
	if s.updates != nil {
		st.Update = s.updates.status()
	}
	if s.downloads != nil {
		st.Downloads = s.downloads.status(context.Background())
	}
	if s.game != nil {
		st.Game = s.game.status()
		st.InLiveMatch = s.game.inMatch()
	}
	if s.paused && !s.pausedUntil.IsZero() {
		st.PausedUntil = timestamppb.New(s.pausedUntil)
	}
	return st
}

func (s *systemService) publishStatus() {
	s.bus.Publish(&tfparserv1.WatchEventsResponse{
		Time:  timestamppb.Now(),
		Event: &tfparserv1.WatchEventsResponse_StatusChanged{StatusChanged: s.status()},
	})
}

func (s *systemService) GetStatus(context.Context, *connect.Request[tfparserv1.GetStatusRequest]) (*connect.Response[tfparserv1.GetStatusResponse], error) {
	return connect.NewResponse(s.status()), nil
}

func (s *systemService) GetSettings(context.Context, *connect.Request[tfparserv1.GetSettingsRequest]) (*connect.Response[tfparserv1.GetSettingsResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return connect.NewResponse(&tfparserv1.GetSettingsResponse{Settings: proto.Clone(s.settings).(*tfparserv1.Settings)}), nil
}

// UpdateSettings changes only the fields named in the mask, so UIs editing different settings
// don't overwrite each other. A new port takes effect after the daemon restarts.
func (s *systemService) UpdateSettings(ctx context.Context, req *connect.Request[tfparserv1.UpdateSettingsRequest]) (*connect.Response[tfparserv1.UpdateSettingsResponse], error) {
	s.mu.Lock()
	updated := proto.Clone(s.settings).(*tfparserv1.Settings)
	s.mu.Unlock()

	src := req.Msg.GetSettings()
	if src == nil {
		src = &tfparserv1.Settings{}
	}
	if err := applyMask(updated, src, req.Msg.GetUpdateMask().GetPaths()); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	if err := validateSettings(updated); err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	data, err := protojson.Marshal(updated)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if err := s.store.SaveSettings(ctx, string(data)); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	s.mu.Lock()
	s.settings = updated
	s.mu.Unlock()
	s.changed()
	s.publishStatus() // offline mode affects the status
	return connect.NewResponse(&tfparserv1.UpdateSettingsResponse{Settings: proto.Clone(updated).(*tfparserv1.Settings)}), nil
}

// PauseBackgroundWork pauses until resume_at, or indefinitely when it's unset.
func (s *systemService) PauseBackgroundWork(_ context.Context, req *connect.Request[tfparserv1.PauseBackgroundWorkRequest]) (*connect.Response[tfparserv1.PauseBackgroundWorkResponse], error) {
	var until time.Time
	if req.Msg.GetResumeAt() != nil {
		until = req.Msg.GetResumeAt().AsTime()
		if !until.After(time.Now()) {
			return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("resume_at must be in the future"))
		}
	}

	s.mu.Lock()
	s.paused = true
	s.pausedUntil = until
	if s.resumeTimer != nil {
		s.resumeTimer.Stop()
		s.resumeTimer = nil
	}
	if !until.IsZero() {
		s.resumeTimer = time.AfterFunc(time.Until(until), s.resume)
	}
	s.mu.Unlock()

	s.changed()
	s.publishStatus()
	return connect.NewResponse(&tfparserv1.PauseBackgroundWorkResponse{}), nil
}

func (s *systemService) ResumeBackgroundWork(context.Context, *connect.Request[tfparserv1.ResumeBackgroundWorkRequest]) (*connect.Response[tfparserv1.ResumeBackgroundWorkResponse], error) {
	s.resume()
	return connect.NewResponse(&tfparserv1.ResumeBackgroundWorkResponse{}), nil
}

func (s *systemService) resume() {
	s.mu.Lock()
	s.paused = false
	s.pausedUntil = time.Time{}
	if s.resumeTimer != nil {
		s.resumeTimer.Stop()
		s.resumeTimer = nil
	}
	s.mu.Unlock()
	s.changed()
	s.publishStatus()
}

// currentSettings is a copy of the settings in force.
func (s *systemService) currentSettings() *tfparserv1.Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return proto.Clone(s.settings).(*tfparserv1.Settings)
}

// CheckForMatches starts a sync now, or right after the one under way.
func (s *systemService) CheckForMatches(context.Context, *connect.Request[tfparserv1.CheckForMatchesRequest]) (*connect.Response[tfparserv1.CheckForMatchesResponse], error) {
	if s.currentSettings().GetOfflineMode() {
		return nil, reasonError(connect.CodeFailedPrecondition, tfparserv1.ErrorReason_ERROR_REASON_OFFLINE_MODE, errors.New("offline mode is on"))
	}
	if s.downloads != nil {
		s.downloads.syncNow()
	}
	return connect.NewResponse(&tfparserv1.CheckForMatchesResponse{}), nil
}

// BypassGamePause is [Parse now]: parsing runs while CS does, until CS closes.
func (s *systemService) BypassGamePause(context.Context, *connect.Request[tfparserv1.BypassGamePauseRequest]) (*connect.Response[tfparserv1.BypassGamePauseResponse], error) {
	if s.game != nil {
		s.game.monitor.Bypass()
	}
	return connect.NewResponse(&tfparserv1.BypassGamePauseResponse{}), nil
}

// changed passes the current settings and pause to background work.
func (s *systemService) changed() {
	if s.onChange == nil {
		return
	}
	s.mu.Lock()
	settings, paused := proto.Clone(s.settings).(*tfparserv1.Settings), s.paused
	s.mu.Unlock()
	s.onChange(settings, paused)
}

// WatchEvents streams events until the client disconnects. It starts with the current status so a
// (re)connecting UI is up to date without a separate call.
func (s *systemService) WatchEvents(ctx context.Context, _ *connect.Request[tfparserv1.WatchEventsRequest], stream *connect.ServerStream[tfparserv1.WatchEventsResponse]) error {
	events, unsubscribe := s.bus.Subscribe()
	defer unsubscribe()

	if err := stream.Send(&tfparserv1.WatchEventsResponse{
		Time:  timestamppb.Now(),
		Event: &tfparserv1.WatchEventsResponse_StatusChanged{StatusChanged: s.status()},
	}); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-events:
			if !ok {
				return nil
			}
			if err := stream.Send(ev); err != nil {
				return err
			}
		}
	}
}

func (s *systemService) Shutdown(context.Context, *connect.Request[tfparserv1.ShutdownRequest]) (*connect.Response[tfparserv1.ShutdownResponse], error) {
	// Tell open windows first, so they close rather than start the service again; respond,
	// then shut down gracefully once the event had time to reach them.
	s.bus.Publish(&tfparserv1.WatchEventsResponse{
		Time:  timestamppb.Now(),
		Event: &tfparserv1.WatchEventsResponse_Quitting{Quitting: &tfparserv1.Quitting{}},
	})
	go func() {
		time.Sleep(quittingGrace)
		s.shutdown()
	}()
	return connect.NewResponse(&tfparserv1.ShutdownResponse{}), nil
}

// quittingGrace is how long Shutdown waits for the Quitting event to reach open windows.
var quittingGrace = 300 * time.Millisecond

// ShowWindow asks the open native window to come to the front.
func (s *systemService) ShowWindow(_ context.Context, req *connect.Request[tfparserv1.ShowWindowRequest]) (*connect.Response[tfparserv1.ShowWindowResponse], error) {
	s.bus.Publish(&tfparserv1.WatchEventsResponse{
		Time:  timestamppb.Now(),
		Event: &tfparserv1.WatchEventsResponse_ShowWindow{ShowWindow: &tfparserv1.ShowWindow{Open: req.Msg.GetOpen()}},
	})
	return connect.NewResponse(&tfparserv1.ShowWindowResponse{}), nil
}

// ReportError adds a UI's error to the debug file.
func (s *systemService) ReportError(_ context.Context, req *connect.Request[tfparserv1.ReportErrorRequest]) (*connect.Response[tfparserv1.ReportErrorResponse], error) {
	m := req.Msg
	component := m.GetComponent()
	if component == "" {
		component = "window"
	}
	debuglog.Default.Report(component, m.GetDoing(), m.GetMessage(), m.GetDetails(), m.GetVersion())
	return connect.NewResponse(&tfparserv1.ReportErrorResponse{}), nil
}
