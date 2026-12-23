package server

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/config"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/store"
)

// startServer runs a daemon on a free port with a fresh database. It returns the base URL and a
// channel that is closed when the server has stopped.
func startServer(t *testing.T) (baseURL string, stopped <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	srv, err := New(ctx, st, dir, 0, Options{Secrets: secrets.InFileFor(dir)})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Run(ctx); err != nil {
			t.Errorf("Run: %v", err)
		}
	}()
	t.Cleanup(func() {
		cancel()
		<-done
		st.Close()
	})
	return "http://" + srv.Addr(), done
}

func TestGuard(t *testing.T) {
	base, _ := startServer(t)
	url := base + "/tfparser.v1.SystemService/GetStatus"

	tests := []struct {
		name   string
		host   string
		origin string
		want   int
	}{
		{"native client", "", "", http.StatusOK},
		{"same-origin page", "", base, http.StatusOK},
		{"other website", "", "https://evil.example", http.StatusForbidden},
		{"DNS rebinding", "evil.example:" + base[len("http://127.0.0.1:"):], "", http.StatusForbidden},
		{"loopback on another port", "", "http://127.0.0.1:1", http.StatusForbidden},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, url, strings.NewReader("{}"))
			req.Header.Set("Content-Type", "application/json")
			if tt.host != "" {
				req.Host = tt.host
			}
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != tt.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tt.want)
			}
		})
	}
}

func TestUpdateSettingsOnlyChangesMaskedFields(t *testing.T) {
	base, _ := startServer(t)
	client := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)
	ctx := context.Background()

	_, err := client.UpdateSettings(ctx, connect.NewRequest(&tfparserv1.UpdateSettingsRequest{
		Settings: &tfparserv1.Settings{
			Port:          50000,                                            // not in the mask: ignored
			Notifications: &tfparserv1.NotificationSettings{NewBans: false}, // in the mask
			OfflineMode:   true,                                             // in the mask
		},
		UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"notifications.new_bans", "offline_mode"}},
	}))
	if err != nil {
		t.Fatal(err)
	}

	got, err := client.GetSettings(ctx, connect.NewRequest(&tfparserv1.GetSettingsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	s := got.Msg.GetSettings()
	if s.GetPort() != config.DefaultPort {
		t.Errorf("port = %d, want unchanged %d", s.GetPort(), config.DefaultPort)
	}
	if s.GetNotifications().GetNewBans() {
		t.Error("new_bans should be off")
	}
	if !s.GetNotifications().GetStatsReady() {
		t.Error("stats_ready should be unchanged (on)")
	}
	if !s.GetOfflineMode() {
		t.Error("offline_mode should be on")
	}

	status, err := client.GetStatus(ctx, connect.NewRequest(&tfparserv1.GetStatusRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if st := status.Msg.GetSteam().GetState(); st != tfparserv1.SteamConnection_STATE_OFFLINE_MODE {
		t.Errorf("steam state = %v, want OFFLINE_MODE", st)
	}
}

func TestUpdateSettingsRejectsBadInput(t *testing.T) {
	base, _ := startServer(t)
	client := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)

	for name, req := range map[string]*tfparserv1.UpdateSettingsRequest{
		"empty mask":    {Settings: &tfparserv1.Settings{Port: 50000}},
		"unknown field": {UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"nope"}}},
		"invalid port":  {Settings: &tfparserv1.Settings{Port: 80}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"port"}}},
	} {
		_, err := client.UpdateSettings(context.Background(), connect.NewRequest(req))
		if connect.CodeOf(err) != connect.CodeInvalidArgument {
			t.Errorf("%s: err = %v, want invalid_argument", name, err)
		}
	}
}

func TestWatchEventsReportsPauseAndResume(t *testing.T) {
	base, _ := startServer(t)
	client := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stream, err := client.WatchEvents(ctx, connect.NewRequest(&tfparserv1.WatchEventsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()

	nextStatus := func() *tfparserv1.GetStatusResponse {
		t.Helper()
		if !stream.Receive() {
			t.Fatalf("stream ended: %v", stream.Err())
		}
		return stream.Msg().GetStatusChanged()
	}

	if st := nextStatus(); st.GetBackgroundPaused() {
		t.Fatal("initial status: paused")
	}

	until := time.Now().Add(time.Hour)
	if _, err := client.PauseBackgroundWork(ctx, connect.NewRequest(&tfparserv1.PauseBackgroundWorkRequest{
		ResumeAt: timestamppb.New(until),
	})); err != nil {
		t.Fatal(err)
	}
	st := nextStatus()
	if !st.GetBackgroundPaused() || !st.GetPausedUntil().AsTime().Equal(until.UTC().Truncate(time.Nanosecond)) {
		t.Errorf("after pause: paused=%v until=%v", st.GetBackgroundPaused(), st.GetPausedUntil().AsTime())
	}

	if _, err := client.ResumeBackgroundWork(ctx, connect.NewRequest(&tfparserv1.ResumeBackgroundWorkRequest{})); err != nil {
		t.Fatal(err)
	}
	if st := nextStatus(); st.GetBackgroundPaused() || st.GetPausedUntil() != nil {
		t.Errorf("after resume: paused=%v until=%v", st.GetBackgroundPaused(), st.GetPausedUntil())
	}
}

func TestPauseRejectsPastResumeTime(t *testing.T) {
	base, _ := startServer(t)
	client := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)
	_, err := client.PauseBackgroundWork(context.Background(), connect.NewRequest(&tfparserv1.PauseBackgroundWorkRequest{
		ResumeAt: timestamppb.New(time.Now().Add(-time.Minute)),
	}))
	if connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("err = %v, want invalid_argument", err)
	}
}

func TestUnimplementedServices(t *testing.T) {
	base, _ := startServer(t)
	client := tfparserv1connect.NewSteamServiceClient(http.DefaultClient, base)
	_, err := client.SubmitSteamGuardCode(context.Background(), connect.NewRequest(&tfparserv1.SubmitSteamGuardCodeRequest{}))
	if connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Errorf("err = %v, want unimplemented", err)
	}
}

func TestShutdownStopsServer(t *testing.T) {
	base, stopped := startServer(t)
	client := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)
	if _, err := client.Shutdown(context.Background(), connect.NewRequest(&tfparserv1.ShutdownRequest{})); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("server still running 5 s after Shutdown")
	}
	if _, err := client.GetStatus(context.Background(), connect.NewRequest(&tfparserv1.GetStatusRequest{})); err == nil {
		t.Error("server still answering after Shutdown")
	}
}

func TestShowWindowReachesWatchers(t *testing.T) {
	base, _ := startServer(t)
	client := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stream, err := client.WatchEvents(ctx, connect.NewRequest(&tfparserv1.WatchEventsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Receive() { // the initial status: subscribed from here on
		t.Fatalf("stream ended: %v", stream.Err())
	}
	if _, err := client.ShowWindow(ctx, connect.NewRequest(&tfparserv1.ShowWindowRequest{})); err != nil {
		t.Fatal(err)
	}
	for stream.Receive() {
		if stream.Msg().GetShowWindow() != nil {
			return
		}
	}
	t.Fatalf("no ShowWindow event: %v", stream.Err())
}

// Shutdown tells open windows before stopping, so they close rather than start the service again.
func TestShutdownTellsWatchers(t *testing.T) {
	base, _ := startServer(t)
	client := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stream, err := client.WatchEvents(ctx, connect.NewRequest(&tfparserv1.WatchEventsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if !stream.Receive() {
		t.Fatalf("stream ended: %v", stream.Err())
	}
	if _, err := client.Shutdown(ctx, connect.NewRequest(&tfparserv1.ShutdownRequest{})); err != nil {
		t.Fatal(err)
	}
	for stream.Receive() {
		if stream.Msg().GetQuitting() != nil {
			return
		}
	}
	t.Fatalf("no Quitting event: %v", stream.Err())
}
