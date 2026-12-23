package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/fieldmaskpb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/steamapi"
	"topfrag.org/tfparser/core/internal/store"
)

const testKey = "0123456789ABCDEF0123456789ABCDEF"

func TestAPIKey(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	steam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != testKey {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Write([]byte(`{"response":{"players":[]}}`))
	}))
	defer steam.Close()

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	st, err := store.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sec := secrets.InFileFor(t.TempDir())
	srv, err := New(ctx, st, dir, 0, Options{Secrets: sec, SteamAPI: &steamapi.Client{BaseURL: steam.URL, HTTP: steam.Client()}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); srv.Run(ctx) }()
	defer func() { cancel(); <-done }()
	base := "http://" + srv.Addr()
	client := tfparserv1connect.NewSteamServiceClient(http.DefaultClient, base)
	system := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, base)

	keyStatus := func() tfparserv1.CredentialStatus {
		t.Helper()
		res, err := client.GetApiKeyStatus(ctx, connect.NewRequest(&tfparserv1.GetApiKeyStatusRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetStatus()
	}
	steamState := func() tfparserv1.SteamConnection_State {
		t.Helper()
		res, err := system.GetStatus(ctx, connect.NewRequest(&tfparserv1.GetStatusRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetSteam().GetState()
	}
	set := func(key string) (tfparserv1.CredentialStatus, error) {
		res, err := client.SetApiKey(ctx, connect.NewRequest(&tfparserv1.SetApiKeyRequest{ApiKey: key}))
		if err != nil {
			return 0, err
		}
		return res.Msg.GetStatus(), nil
	}

	if keyStatus() != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET || steamState() != tfparserv1.SteamConnection_STATE_NOT_CONFIGURED {
		t.Error("before setting a key")
	}
	if _, err := set("not a key"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("malformed key: %v", err)
	}
	// Refused by Steam: reported, not stored.
	if s, err := set("FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF"); err != nil || s != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID {
		t.Errorf("refused key: %v, %v", s, err)
	}
	if keyStatus() != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET {
		t.Error("a refused key was stored")
	}
	if s, err := set(" " + testKey + "\n"); err != nil || s != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING {
		t.Errorf("good key: %v, %v", s, err)
	}
	if keyStatus() != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING || steamState() != tfparserv1.SteamConnection_STATE_OK {
		t.Error("after a good key")
	}
	if v, _ := sec.Get(secrets.SteamAPIKey); v != testKey {
		t.Errorf("stored %q", v)
	}

	// The key appears in no response and not in the database.
	res, _ := system.GetStatus(ctx, connect.NewRequest(&tfparserv1.GetStatusRequest{}))
	settings, _ := system.GetSettings(ctx, connect.NewRequest(&tfparserv1.GetSettingsRequest{}))
	for _, m := range []interface{ String() string }{res.Msg, settings.Msg} {
		if bytes.Contains([]byte(m.String()), []byte(testKey)) {
			t.Error("a response contains the key")
		}
	}
	for _, f := range []string{dbPath, dbPath + "-wal"} {
		if data, _ := os.ReadFile(f); bytes.Contains(data, []byte(testKey)) {
			t.Errorf("%s contains the key", filepath.Base(f))
		}
	}

	// Steam down: stored as unverified, shown as unreachable.
	steam.Close()
	if s, err := set(testKey); err != nil || s != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_UNVERIFIED {
		t.Errorf("Steam down: %v, %v", s, err)
	}
	if steamState() != tfparserv1.SteamConnection_STATE_UNREACHABLE {
		t.Error("Steam down: state")
	}
	// Offline mode: no request at all, the state says offline.
	if _, err := system.UpdateSettings(ctx, connect.NewRequest(&tfparserv1.UpdateSettingsRequest{
		Settings: &tfparserv1.Settings{OfflineMode: true}, UpdateMask: &fieldmaskpb.FieldMask{Paths: []string{"offline_mode"}},
	})); err != nil {
		t.Fatal(err)
	}
	if s, _ := set(testKey); s != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_UNVERIFIED || steamState() != tfparserv1.SteamConnection_STATE_OFFLINE_MODE {
		t.Errorf("offline: %v, %v", s, steamState())
	}

	if _, err := client.ClearApiKey(ctx, connect.NewRequest(&tfparserv1.ClearApiKeyRequest{})); err != nil {
		t.Fatal(err)
	}
	if keyStatus() != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET {
		t.Error("after clearing")
	}
	if v, _ := sec.Get(secrets.SteamAPIKey); v != "" {
		t.Error("the key is still stored")
	}
}

func TestLinkedAccounts(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	const (
		me    = 76561198000000001
		auth  = "ABCD-EFGHI-JKLM"
		known = "CSGO-aaaaa-bbbbb-ccccc-ddddd-eeeee"
	)
	unreachable := false
	steam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case unreachable:
			w.WriteHeader(http.StatusServiceUnavailable)
		case q.Get("key") != testKey:
			w.WriteHeader(http.StatusForbidden)
		case r.URL.Path == "/ISteamUser/GetPlayerSummaries/v2/":
			w.Write([]byte(`{"response":{"players":[]}}`))
		case q.Get("steamidkey") != auth:
			w.WriteHeader(http.StatusForbidden)
		case q.Get("knowncode") != known:
			w.WriteHeader(http.StatusPreconditionFailed)
		default:
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"result":{"nextcode":"n/a"}}`))
		}
	}))
	defer steam.Close()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sec := secrets.InFileFor(t.TempDir())
	srv, err := New(ctx, st, dir, 0, Options{Secrets: sec, SteamAPI: &steamapi.Client{BaseURL: steam.URL, HTTP: steam.Client()}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); srv.Run(ctx) }()
	defer func() { cancel(); <-done }()
	client := tfparserv1connect.NewSteamServiceClient(http.DefaultClient, "http://"+srv.Addr())

	link := func(id uint64, a, code string) (*tfparserv1.LinkedAccount, error) {
		res, err := client.LinkAccount(ctx, connect.NewRequest(&tfparserv1.LinkAccountRequest{SteamId: id, AuthCode: a, ShareCode: code}))
		if err != nil {
			return nil, err
		}
		return res.Msg.GetAccount(), nil
	}
	reason := func(err error) tfparserv1.ErrorReason {
		var ce *connect.Error
		if !errors.As(err, &ce) {
			return 0
		}
		for _, d := range ce.Details() {
			if m, derr := d.Value(); derr == nil {
				if e, ok := m.(*tfparserv1.ErrorDetail); ok {
					return e.GetReason()
				}
			}
		}
		return 0
	}

	// No API key yet.
	if _, err := link(me, auth, known); reason(err) != tfparserv1.ErrorReason_ERROR_REASON_API_KEY_MISSING {
		t.Errorf("without a key: %v", err)
	}
	if _, err := client.SetApiKey(ctx, connect.NewRequest(&tfparserv1.SetApiKeyRequest{ApiKey: testKey})); err != nil {
		t.Fatal(err)
	}
	if _, err := link(42, auth, known); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("not a SteamID: %v", err)
	}
	if _, err := link(me, "nope", known); reason(err) != tfparserv1.ErrorReason_ERROR_REASON_AUTH_CODE_INVALID {
		t.Errorf("malformed auth code: %v", err)
	}
	if _, err := link(me, "WXYZ-WXYZW-WXYZ", known); reason(err) != tfparserv1.ErrorReason_ERROR_REASON_AUTH_CODE_INVALID {
		t.Errorf("refused auth code: %v", err)
	}
	if _, err := link(me, auth, "CSGO-zzzzz-zzzzz-zzzzz-zzzzz-zzzzz"); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("someone else's share code: %v", err)
	}
	if v, _ := sec.Get(secrets.AuthCode(me)); v != "" {
		t.Error("a refused auth code was stored")
	}

	// Linked; no Game Coordinator login yet, so nothing can download.
	a, err := link(me, " "+auth+" ", known)
	if err != nil {
		t.Fatal(err)
	}
	if a.GetDownloadStatus() != tfparserv1.LinkedAccount_DOWNLOAD_STATUS_NO_GAME_COORDINATOR_LOGIN {
		t.Errorf("linked: %v", a)
	}
	if v, _ := sec.Get(secrets.AuthCode(me)); v != auth {
		t.Errorf("stored auth code %q", v)
	}
	if acc, _ := st.LinkedAccount(ctx, me); acc.LastCode != known || !acc.StartPending {
		t.Errorf("chain start: %+v", acc)
	}
	// With a login, and Steam down when linking a second account.
	sec.Set(secrets.RefreshToken, "token")
	unreachable = true
	const friend = 76561198000000002
	if a, err := link(friend, auth, known); err != nil || a.GetDownloadStatus() != tfparserv1.LinkedAccount_DOWNLOAD_STATUS_STEAM_UNREACHABLE {
		t.Errorf("Steam down: %v, %v", a, err)
	}
	unreachable = false

	list, err := client.ListLinkedAccounts(ctx, connect.NewRequest(&tfparserv1.ListLinkedAccountsRequest{}))
	if err != nil || len(list.Msg.GetAccounts()) != 2 {
		t.Fatalf("list: %v, %v", list, err)
	}
	// Both may be linked in the same millisecond, so don't rely on the order.
	for _, a := range list.Msg.GetAccounts() {
		if a.GetSteamId() == me && a.GetDownloadStatus() != tfparserv1.LinkedAccount_DOWNLOAD_STATUS_UP_TO_DATE {
			t.Errorf("my account: %v", a)
		}
	}
	if _, err := client.UnlinkAccount(ctx, connect.NewRequest(&tfparserv1.UnlinkAccountRequest{SteamId: me})); err != nil {
		t.Fatal(err)
	}
	if v, _ := sec.Get(secrets.AuthCode(me)); v != "" {
		t.Error("auth code kept after unlinking")
	}
	if list, _ := client.ListLinkedAccounts(ctx, connect.NewRequest(&tfparserv1.ListLinkedAccountsRequest{})); len(list.Msg.GetAccounts()) != 1 {
		t.Errorf("after unlinking: %v", list.Msg)
	}
}

func TestGameCoordinatorLogin(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sec := secrets.InFileFor(t.TempDir())
	srv, err := New(ctx, st, dir, 0, Options{Secrets: sec, DownloaderPath: os.Args[0]})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { defer close(done); srv.Run(ctx) }()
	defer func() { cancel(); <-done }()
	client := tfparserv1connect.NewSteamServiceClient(http.DefaultClient, "http://"+srv.Addr())

	login := func(mode string) []*tfparserv1.StartGameCoordinatorLoginResponse {
		t.Helper()
		t.Setenv("TFPARSER_FAKE_DOWNLOADER", mode)
		stream, err := client.StartGameCoordinatorLogin(ctx, connect.NewRequest(&tfparserv1.StartGameCoordinatorLoginRequest{
			Method: &tfparserv1.StartGameCoordinatorLoginRequest_Qr{Qr: &tfparserv1.QrLogin{}},
		}))
		if err != nil {
			t.Fatal(err)
		}
		var out []*tfparserv1.StartGameCoordinatorLoginResponse
		for stream.Receive() {
			out = append(out, stream.Msg())
		}
		if err := stream.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	status := func() *tfparserv1.GetGameCoordinatorLoginResponse {
		t.Helper()
		res, err := client.GetGameCoordinatorLogin(ctx, connect.NewRequest(&tfparserv1.GetGameCoordinatorLoginRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}

	if s := status(); s.GetStatus() != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET {
		t.Errorf("before: %v", s)
	}
	if got := login("fail"); len(got) != 1 || got[0].GetFailed() == "" {
		t.Errorf("failed login: %v", got)
	}
	got := login("qr")
	if len(got) != 3 || got[0].GetQrChallengeUrl() != "https://s.team/q/1/first" || got[1].GetQrChallengeUrl() == "" ||
		got[2].GetLoggedInAccount() != "tfparser_alt" || got[0].GetLoginId() == "" || got[0].GetLoginId() != got[2].GetLoginId() {
		t.Fatalf("QR login: %v", got)
	}
	for _, r := range got {
		if bytes.Contains([]byte(r.String()), []byte("secret.token")) {
			t.Error("the stream carries the refresh token")
		}
	}
	if v, _ := sec.Get(secrets.RefreshToken); v != "eyJ.secret.token" {
		t.Errorf("stored token %q", v)
	}
	if s := status(); s.GetStatus() != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING || s.GetAccountName() != "tfparser_alt" || s.GetIsLinkedAccount() {
		t.Errorf("after login: %v", s)
	}
	// Password login isn't there yet.
	t.Setenv("TFPARSER_FAKE_DOWNLOADER", "qr")
	pw, _ := client.StartGameCoordinatorLogin(ctx, connect.NewRequest(&tfparserv1.StartGameCoordinatorLoginRequest{
		Method: &tfparserv1.StartGameCoordinatorLoginRequest_Password{Password: &tfparserv1.PasswordLogin{Username: "a", Password: "b"}},
	}))
	for pw.Receive() {
	}
	if connect.CodeOf(pw.Err()) != connect.CodeUnimplemented {
		t.Errorf("password login: %v", pw.Err())
	}

	if _, err := client.LogOutGameCoordinator(ctx, connect.NewRequest(&tfparserv1.LogOutGameCoordinatorRequest{})); err != nil {
		t.Fatal(err)
	}
	if v, _ := sec.Get(secrets.RefreshToken); v != "" || status().GetStatus() != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET {
		t.Error("still logged in after logging out")
	}
}

// TestLeftoverToken: a refresh token left in the secure storage from an earlier install (or a
// deleted data folder), without its account name in the database, isn't a login.
func TestLeftoverToken(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sec := secrets.InFileFor(dir)
	sec.Set(secrets.RefreshToken, "eyJ.left.over")
	s := &steamService{store: st, secrets: sec}
	res, err := s.GetGameCoordinatorLogin(ctx, connect.NewRequest(&tfparserv1.GetGameCoordinatorLoginRequest{}))
	if err != nil || res.Msg.GetStatus() != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET {
		t.Errorf("status: %v, %v", res, err)
	}
}
