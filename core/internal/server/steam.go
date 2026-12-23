package server

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	downloadv1 "topfrag.org/tfparser/core/gen/tfparser/download/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/download"
	"topfrag.org/tfparser/core/internal/game"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/steamapi"
	"topfrag.org/tfparser/core/internal/store"
)

// Where the API key's last known status is kept (daemon_state), so status calls don't ask Steam.
const (
	apiKeyStatusKey = "api_key_status"
	apiKeySinceKey  = "api_key_status_since"
)

// steamService handles the Steam credentials. Secrets go to the secret store and are
// never returned; linked accounts and the Game Coordinator login come next.
type steamService struct {
	tfparserv1connect.UnimplementedSteamServiceHandler

	store      *store.Store
	secrets    *secrets.Store
	api        *steamapi.Client
	downloader download.Runner
	csgoDir    func() string // CS2's game/csgo folder when known, for its client version
	settings   func() *tfparserv1.Settings
	changed    func() // publishes the daemon status
	syncNow    func() // starts a download sync

	mu sync.Mutex // one key change at a time

	ctx          context.Context // the daemon's, for work that outlives a request
	matchChanged func()
	history      historyJob
	historyNow   func() // looks whether an account's history is to be read (autoHistory)
}

func (s *steamService) SetApiKey(ctx context.Context, req *connect.Request[tfparserv1.SetApiKeyRequest]) (*connect.Response[tfparserv1.SetApiKeyResponse], error) {
	key := strings.TrimSpace(req.Msg.GetApiKey())
	if !steamapi.ValidKeyFormat(key) {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a Steam API key is 32 letters and digits (0–9, A–F)"))
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	status := tfparserv1.CredentialStatus_CREDENTIAL_STATUS_UNVERIFIED // offline mode: no request
	if !s.settings().GetOfflineMode() {
		switch err := s.api.CheckKey(ctx, key); {
		case err == nil:
			status = tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING
		case errors.Is(err, steamapi.ErrInvalidKey):
			// Not stored: a key Steam refuses is a typo or revoked.
			return connect.NewResponse(&tfparserv1.SetApiKeyResponse{Status: tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID}), nil
		case errors.Is(err, steamapi.ErrUnreachable):
		default:
			return nil, connect.NewError(connect.CodeInternal, err)
		}
	}
	if err := s.secrets.Set(secrets.SteamAPIKey, key); err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("couldn't store the key in the system's secure storage"))
	}
	if err := s.setKeyStatus(ctx, status); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&tfparserv1.SetApiKeyResponse{Status: status}), nil
}

func (s *steamService) ClearApiKey(ctx context.Context, _ *connect.Request[tfparserv1.ClearApiKeyRequest]) (*connect.Response[tfparserv1.ClearApiKeyResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.secrets.Delete(secrets.SteamAPIKey); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if err := s.setKeyStatus(ctx, tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&tfparserv1.ClearApiKeyResponse{}), nil
}

func (s *steamService) GetApiKeyStatus(ctx context.Context, _ *connect.Request[tfparserv1.GetApiKeyStatusRequest]) (*connect.Response[tfparserv1.GetApiKeyStatusResponse], error) {
	status, _, err := s.keyStatus(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&tfparserv1.GetApiKeyStatusResponse{Status: status}), nil
}

// keyStatus is the key's last known status and since when; NOT_SET when there's no key.
func (s *steamService) keyStatus(ctx context.Context) (tfparserv1.CredentialStatus, time.Time, error) {
	key, err := s.secrets.Get(secrets.SteamAPIKey)
	if err != nil {
		return 0, time.Time{}, err
	}
	if key == "" {
		return tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET, time.Time{}, nil
	}
	v, err := s.store.Value(ctx, apiKeyStatusKey)
	if err != nil {
		return 0, time.Time{}, err
	}
	n, _ := strconv.Atoi(v)
	status := tfparserv1.CredentialStatus(n)
	if status == tfparserv1.CredentialStatus_CREDENTIAL_STATUS_UNSPECIFIED || status == tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET {
		status = tfparserv1.CredentialStatus_CREDENTIAL_STATUS_UNVERIFIED // stored, never checked
	}
	since, _ := s.store.Value(ctx, apiKeySinceKey)
	ms, _ := strconv.ParseInt(since, 10, 64)
	return status, time.UnixMilli(ms), nil
}

func (s *steamService) setKeyStatus(ctx context.Context, status tfparserv1.CredentialStatus) error {
	old, err := s.store.Value(ctx, apiKeyStatusKey)
	if err != nil {
		return err
	}
	if old != strconv.Itoa(int(status)) {
		if err := s.store.SetValue(ctx, apiKeyStatusKey, strconv.Itoa(int(status))); err != nil {
			return err
		}
		if err := s.store.SetValue(ctx, apiKeySinceKey, strconv.FormatInt(time.Now().UnixMilli(), 10)); err != nil {
			return err
		}
	}
	if s.changed != nil {
		s.changed()
	}
	return nil
}

// connection is the Steam state for GetStatus.
func (s *steamService) connection(ctx context.Context, offline bool) *tfparserv1.SteamConnection {
	if offline {
		return &tfparserv1.SteamConnection{State: tfparserv1.SteamConnection_STATE_OFFLINE_MODE}
	}
	status, since, err := s.keyStatus(ctx)
	if err != nil {
		return &tfparserv1.SteamConnection{State: tfparserv1.SteamConnection_STATE_UNSPECIFIED}
	}
	state := map[tfparserv1.CredentialStatus]tfparserv1.SteamConnection_State{
		tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET:    tfparserv1.SteamConnection_STATE_NOT_CONFIGURED,
		tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING:    tfparserv1.SteamConnection_STATE_OK,
		tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID:    tfparserv1.SteamConnection_STATE_API_KEY_INVALID,
		tfparserv1.CredentialStatus_CREDENTIAL_STATUS_UNVERIFIED: tfparserv1.SteamConnection_STATE_UNREACHABLE,
	}[status]
	c := &tfparserv1.SteamConnection{State: state}
	if !since.IsZero() && since.UnixMilli() > 0 {
		c.Since = timestamppb.New(since)
	}
	return c
}

// reasonError is a Connect error carrying an ErrorDetail reason the UI handles.
func reasonError(code connect.Code, reason tfparserv1.ErrorReason, err error) error {
	e := connect.NewError(code, err)
	if detail, derr := connect.NewErrorDetail(&tfparserv1.ErrorDetail{Reason: reason}); derr == nil {
		e.AddDetail(detail)
	}
	return e
}

// LinkAccount checks the account with Steam: the auth code must open its chain of share codes
// from the given one. If Steam can't be reached, the account is linked and checked later.
func (s *steamService) LinkAccount(ctx context.Context, req *connect.Request[tfparserv1.LinkAccountRequest]) (*connect.Response[tfparserv1.LinkAccountResponse], error) {
	steamID, auth, code := req.Msg.GetSteamId(), strings.TrimSpace(req.Msg.GetAuthCode()), strings.TrimSpace(req.Msg.GetShareCode())
	switch {
	case steamID>>52 != 0x011: // individual accounts start with 7656119…
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("not a SteamID64"))
	case !steamapi.ValidAuthCode(auth):
		return nil, reasonError(connect.CodeInvalidArgument, tfparserv1.ErrorReason_ERROR_REASON_AUTH_CODE_INVALID,
			errors.New("the game authentication code looks like AAAA-AAAAA-AAAA"))
	case !steamapi.ValidShareCode(code):
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("a share code looks like CSGO-xxxxx-xxxxx-xxxxx-xxxxx-xxxxx"))
	case s.settings().GetOfflineMode():
		return nil, reasonError(connect.CodeFailedPrecondition, tfparserv1.ErrorReason_ERROR_REASON_OFFLINE_MODE, errors.New("offline mode is on"))
	}
	key, err := s.secrets.Get(secrets.SteamAPIKey)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if key == "" {
		return nil, reasonError(connect.CodeFailedPrecondition, tfparserv1.ErrorReason_ERROR_REASON_API_KEY_MISSING,
			errors.New("downloads need a Steam API key"))
	}

	status := tfparserv1.LinkedAccount_DOWNLOAD_STATUS_UP_TO_DATE
	switch _, err := s.api.NextShareCode(ctx, key, steamID, auth, code); {
	case err == nil:
	case errors.Is(err, steamapi.ErrInvalidAuthCode):
		return nil, reasonError(connect.CodeInvalidArgument, tfparserv1.ErrorReason_ERROR_REASON_AUTH_CODE_INVALID,
			errors.New("Steam refused the game authentication code for this account"))
	case errors.Is(err, steamapi.ErrUnknownShareCode):
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("the share code isn't from one of this account's matches"))
	case errors.Is(err, steamapi.ErrInvalidKey):
		s.setKeyStatus(ctx, tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID)
		return nil, reasonError(connect.CodeFailedPrecondition, tfparserv1.ErrorReason_ERROR_REASON_API_KEY_INVALID, err)
	case errors.Is(err, steamapi.ErrUnreachable):
		status = tfparserv1.LinkedAccount_DOWNLOAD_STATUS_STEAM_UNREACHABLE
	default:
		return nil, connect.NewError(connect.CodeInternal, err)
	}

	if err := s.secrets.Set(secrets.AuthCode(steamID), auth); err != nil {
		return nil, connect.NewError(connect.CodeInternal, errors.New("couldn't store the code in the system's secure storage"))
	}
	if err := s.store.LinkAccount(ctx, int64(steamID), code, int32(status)); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	a, err := s.store.LinkedAccount(ctx, int64(steamID))
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	s.startSync()
	s.readHistoryNow()
	return connect.NewResponse(&tfparserv1.LinkAccountResponse{Account: s.linkedAccount(a)}), nil
}

func (s *steamService) UnlinkAccount(ctx context.Context, req *connect.Request[tfparserv1.UnlinkAccountRequest]) (*connect.Response[tfparserv1.UnlinkAccountResponse], error) {
	if err := s.secrets.Delete(secrets.AuthCode(req.Msg.GetSteamId())); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if err := s.store.UnlinkAccount(ctx, int64(req.Msg.GetSteamId())); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	return connect.NewResponse(&tfparserv1.UnlinkAccountResponse{}), nil
}

func (s *steamService) ListLinkedAccounts(ctx context.Context, _ *connect.Request[tfparserv1.ListLinkedAccountsRequest]) (*connect.Response[tfparserv1.ListLinkedAccountsResponse], error) {
	accounts, err := s.store.LinkedAccounts(ctx)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.ListLinkedAccountsResponse{}
	for i := range accounts {
		res.Accounts = append(res.Accounts, s.linkedAccount(&accounts[i]))
	}
	return connect.NewResponse(res), nil
}

// linkedAccount is an account for the API. Without a Game Coordinator login nothing can be
// downloaded, which comes before any other status but a refused auth code.
func (s *steamService) linkedAccount(a *store.LinkedAccount) *tfparserv1.LinkedAccount {
	status := tfparserv1.LinkedAccount_DownloadStatus(a.Status)
	if status != tfparserv1.LinkedAccount_DOWNLOAD_STATUS_AUTH_CODE_INVALID {
		if token, err := s.secrets.Get(secrets.RefreshToken); err == nil && token == "" {
			status = tfparserv1.LinkedAccount_DOWNLOAD_STATUS_NO_GAME_COORDINATOR_LOGIN
		}
	}
	out := &tfparserv1.LinkedAccount{SteamId: uint64(a.SteamID), Name: a.Name, DownloadStatus: status}
	if a.LastMatchAt.Valid {
		out.LastMatchAt = timestamppb.New(time.UnixMilli(a.LastMatchAt.Int64))
	}
	return out
}

// The Game Coordinator login's account, kept with the refresh token (which is in the secret store).
const (
	gcAccountKey = "gc_account_name"
	gcSteamIDKey = "gc_steam_id"
	gcStatusKey  = "gc_status" // a CredentialStatus: invalid after Steam refused the token
)

// StartGameCoordinatorLogin logs the downloader's account in with a QR code: the stream
// carries each QR code until the user scans it, then the account name. The refresh token is stored,
// never sent. Closing the stream abandons the login.
func (s *steamService) StartGameCoordinatorLogin(ctx context.Context, req *connect.Request[tfparserv1.StartGameCoordinatorLoginRequest], stream *connect.ServerStream[tfparserv1.StartGameCoordinatorLoginResponse]) error {
	if req.Msg.GetPassword() != nil {
		return connect.NewError(connect.CodeUnimplemented, errors.New("password login isn't available yet; use the QR code"))
	}
	if s.settings().GetOfflineMode() {
		return reasonError(connect.CodeFailedPrecondition, tfparserv1.ErrorReason_ERROR_REASON_OFFLINE_MODE, errors.New("offline mode is on"))
	}
	loginID := game.NewToken()[:12]
	send := func(r *tfparserv1.StartGameCoordinatorLoginResponse) {
		r.LoginId = loginID
		stream.Send(r) // a closed stream ends ctx, which stops the downloader
	}
	var loggedIn *downloadv1.LoggedIn
	var failure string
	err := s.downloader.Run(ctx, &downloadv1.Command{Command: &downloadv1.Command_Login{Login: &downloadv1.Login{}}, ClientVersion: s.clientVersion()},
		func(ev *downloadv1.Event) {
			switch {
			case ev.GetQrChallenge() != nil:
				send(&tfparserv1.StartGameCoordinatorLoginResponse{Event: &tfparserv1.StartGameCoordinatorLoginResponse_QrChallengeUrl{QrChallengeUrl: ev.GetQrChallenge().GetUrl()}})
			case ev.GetLoggedIn() != nil:
				loggedIn = ev.GetLoggedIn()
			case ev.GetFailure() != nil:
				failure = ev.GetFailure().GetMessage()
			}
		})
	switch {
	case ctx.Err() != nil:
		return nil // the user closed the login
	case err != nil:
		failure = err.Error()
	case loggedIn != nil && loggedIn.GetRefreshToken() != "":
		if err := s.saveGCLogin(context.WithoutCancel(ctx), loggedIn); err != nil {
			failure = "couldn't store the login in the system's secure storage"
			break
		}
		send(&tfparserv1.StartGameCoordinatorLoginResponse{Event: &tfparserv1.StartGameCoordinatorLoginResponse_LoggedInAccount{LoggedInAccount: loggedIn.GetAccountName()}})
		return nil
	case failure == "":
		failure = "the login didn't finish"
	}
	send(&tfparserv1.StartGameCoordinatorLoginResponse{Event: &tfparserv1.StartGameCoordinatorLoginResponse_Failed{Failed: failure}})
	return nil
}

func (s *steamService) saveGCLogin(ctx context.Context, l *downloadv1.LoggedIn) error {
	if err := s.secrets.Set(secrets.RefreshToken, l.GetRefreshToken()); err != nil {
		return err
	}
	for k, v := range map[string]string{
		gcAccountKey: l.GetAccountName(), gcSteamIDKey: strconv.FormatUint(l.GetSteamId(), 10),
		gcStatusKey: strconv.Itoa(int(tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING)),
	} {
		if err := s.store.SetValue(ctx, k, v); err != nil {
			return err
		}
	}
	if s.changed != nil {
		s.changed()
	}
	s.startSync()
	s.readHistoryNow()
	return nil
}

func (s *steamService) readHistoryNow() {
	if s.historyNow != nil {
		s.historyNow()
	}
}

func (s *steamService) startSync() {
	if s.syncNow != nil {
		s.syncNow()
	}
}

func (s *steamService) GetGameCoordinatorLogin(ctx context.Context, _ *connect.Request[tfparserv1.GetGameCoordinatorLoginRequest]) (*connect.Response[tfparserv1.GetGameCoordinatorLoginResponse], error) {
	token, err := s.secrets.Get(secrets.RefreshToken)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res := &tfparserv1.GetGameCoordinatorLoginResponse{Status: tfparserv1.CredentialStatus_CREDENTIAL_STATUS_NOT_SET}
	name, _ := s.store.Value(ctx, gcAccountKey)
	// The token lives in the OS secure storage, the account name in the database: a token left
	// from an earlier install or a deleted data folder isn't a login without its name.
	if token == "" || name == "" {
		return connect.NewResponse(res), nil
	}
	id, _ := s.store.Value(ctx, gcSteamIDKey)
	status, _ := s.store.Value(ctx, gcStatusKey)
	n, _ := strconv.Atoi(status)
	res.Status, res.AccountName = tfparserv1.CredentialStatus(n), name
	if steamID, err := strconv.ParseInt(id, 10, 64); err == nil {
		if _, err := s.store.LinkedAccount(ctx, steamID); err == nil {
			res.IsLinkedAccount = true // its downloads wait while CS2 runs
		}
	}
	return connect.NewResponse(res), nil
}

func (s *steamService) LogOutGameCoordinator(ctx context.Context, _ *connect.Request[tfparserv1.LogOutGameCoordinatorRequest]) (*connect.Response[tfparserv1.LogOutGameCoordinatorResponse], error) {
	if err := s.secrets.Delete(secrets.RefreshToken); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	for _, k := range []string{gcAccountKey, gcSteamIDKey, gcStatusKey} {
		if err := s.store.SetValue(ctx, k, ""); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
	}
	if s.changed != nil {
		s.changed()
	}
	return connect.NewResponse(&tfparserv1.LogOutGameCoordinatorResponse{}), nil
}

// clientVersion is CS2's version for the Game Coordinator hello, from the install's steam.inf
// (the GC may start refusing old versions); 0 lets the downloader use its default.
func (s *steamService) clientVersion() uint32 {
	if s.csgoDir == nil {
		return 0
	}
	dir := s.csgoDir()
	if dir == "" {
		return 0
	}
	return game.ClientVersion(dir)
}
