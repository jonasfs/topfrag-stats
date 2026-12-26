package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/steamapi"
	"topfrag.org/tfparser/core/internal/store"
)

// TestSteamSync runs the sync against a fake Steam: names and avatars arrive, the first check is a
// silent baseline, and a later ban notifies and marks the match.
func TestSteamSync(t *testing.T) {
	ctx := context.Background()
	st := storeWithMatch(t)
	// The match was played a week ago (the fixture has no date).
	if err := st.SetDemoDate(ctx, 1, time.Now().Add(-7*24*time.Hour), store.DateFromInfo); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, 1); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	var enemyBanned atomic.Bool
	steam := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/avatars/"):
			w.Write([]byte("JPEG"))
		case r.URL.Path == "/ISteamUser/GetPlayerSummaries/v2/":
			fmt.Fprintf(w, `{"response":{"players":[{"steamid":"%d","personaname":"Me on Steam","avatarhash":"%s","avatarmedium":"http://%s/avatars/a.jpg"}]}}`,
				me, strings.Repeat("ab", 20), r.Host)
		case r.URL.Path == "/ISteamUser/GetFriendList/v1/":
			fmt.Fprintf(w, `{"friendslist":{"friends":[{"steamid":"%d","friend_since":1700000000}]}}`, mate)
		case r.URL.Path == "/ISteamUser/GetPlayerBans/v1/":
			fmt.Fprintf(w, `{"players":[{"SteamId":"%d","VACBanned":%v,"NumberOfGameBans":0,"DaysSinceLastBan":0}]}`, enemy, enemyBanned.Load())
		}
	}))
	defer steam.Close()

	sec := secrets.InFileFor(dir)
	if err := sec.Set(secrets.SteamAPIKey, strings.Repeat("A", 32)); err != nil {
		t.Fatal(err)
	}
	var events []*tfparserv1.WatchEventsResponse
	y := &steamSync{
		store: st, steam: &steamService{store: st, secrets: sec}, secrets: sec,
		api:      &steamapi.Client{BaseURL: steam.URL, HTTP: steam.Client()},
		settings: func() *tfparserv1.Settings { return &tfparserv1.Settings{ViewingAsSteamId: me} },
		publish:  func(e *tfparserv1.WatchEventsResponse) { events = append(events, e) },
		notify: func(n *tfparserv1.Notification) {
			events = append(events, &tfparserv1.WatchEventsResponse{Event: &tfparserv1.WatchEventsResponse_Notification{Notification: n}})
		},
		avatars: filepath.Join(dir, "avatars"),
	}
	y.once(ctx)

	players := &playerService{store: st, avatars: y.avatars, steam: y.steam, settings: y.settings}
	p, err := players.GetPlayer(ctx, connect.NewRequest(&tfparserv1.GetPlayerRequest{SteamId: me}))
	if err != nil || p.Msg.GetCurrentName() != "Me on Steam" || p.Msg.GetAvatarUrl() == "" {
		t.Fatalf("player: %v, %v", p, err)
	}
	a, err := players.GetAvatar(ctx, connect.NewRequest(&tfparserv1.GetAvatarRequest{SteamId: me}))
	if err != nil || string(a.Msg.GetImage()) != "JPEG" {
		t.Fatalf("avatar: %v, %v", a, err)
	}
	if _, err := players.GetAvatar(ctx, connect.NewRequest(&tfparserv1.GetAvatarRequest{SteamId: mate})); connect.CodeOf(err) != connect.CodeNotFound {
		t.Errorf("no avatar: %v", err)
	}
	for _, e := range events {
		if e.GetNotification() != nil {
			t.Errorf("the baseline notified: %v", e)
		}
	}
	// The friends list was read: the mate, a friend who played on my team, is my regular teammate.
	tm, err := players.GetTeammates(ctx, connect.NewRequest(&tfparserv1.GetTeammatesRequest{SteamId: me}))
	if err != nil || tm.Msg.GetSource() != tfparserv1.GetTeammatesResponse_SOURCE_STEAM_FRIENDS || len(tm.Msg.GetTeammates()) != 1 ||
		tm.Msg.GetTeammates()[0].GetTeammate().GetSteamId() != mate || tm.Msg.GetSolo().GetMatches() != 0 {
		t.Errorf("teammates: %v, %v", tm, err)
	}
	if _, err := players.GetPlayerStats(ctx, connect.NewRequest(&tfparserv1.GetPlayerStatsRequest{SteamId: me,
		Filter: &tfparserv1.MatchFilter{SoloQueue: true, PlayedWith: []uint64{mate}}})); connect.CodeOf(err) != connect.CodeInvalidArgument {
		t.Errorf("solo with a teammate: %v", err)
	}
	if status, _, _ := y.steam.keyStatus(ctx); status != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING {
		t.Errorf("key status %v", status)
	}

	// The enemy is banned later: once they're due again, it notifies and marks the match.
	enemyBanned.Store(true)
	if _, err := st.SaveSync(ctx, time.Now().Add(-48*time.Hour), []int64{enemy}, nil, nil); err != nil { // make them due
		t.Fatal(err)
	}
	events = nil
	y.once(ctx)
	var notified bool
	for _, e := range events {
		// In one match only: the notification opens it, not their profile.
		if n := e.GetNotification(); n != nil && n.GetMatchId() != "" && n.GetKind() == tfparserv1.Notification_KIND_PLAYER_BANNED {
			notified = true
		}
	}
	if !notified {
		t.Errorf("no ban notification: %v", events)
	}
	list, err := (&matchService{store: st}).ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{PerspectiveSteamId: me}))
	if err != nil || len(list.Msg.GetMatches()) != 1 || !list.Msg.GetMatches()[0].GetHasBannedPlayer() || !list.Msg.GetMatches()[0].GetHasVacBannedPlayer() {
		t.Errorf("banned-later marker: %v, %v", list, err)
	}
	// Then it's lifted: that notifies too, on the same switch in Settings.
	defer func() {
		enemyBanned.Store(false)
		if _, err := st.SaveSync(ctx, time.Now().Add(-48*time.Hour), []int64{enemy}, nil, nil); err != nil {
			t.Fatal(err)
		}
		events = nil
		y.once(ctx)
		text := ""
		for _, e := range events {
			if n := e.GetNotification(); n.GetKind() == tfparserv1.Notification_KIND_PLAYER_UNBANNED {
				text = n.GetBody()
			}
		}
		if text != "Their VAC ban was lifted." {
			t.Errorf("unban notification %q in %v", text, events)
		}
	}()
	// The Banned tab's status line: the checks run, everyone checked.
	b, err := players.GetBannedPlayers(ctx, connect.NewRequest(&tfparserv1.GetBannedPlayersRequest{SteamId: me}))
	if s := b.Msg.GetSync(); err != nil || s.GetStopped() != tfparserv1.BanSyncStatus_STOPPED_UNSPECIFIED || s.GetChecked() == 0 ||
		s.GetChecked() != s.GetPlayers() || s.GetLastCheck() == nil || len(b.Msg.GetPlayers()) != 1 {
		t.Errorf("banned players: %v, %v", b, err)
	}
	y.steam.setKeyStatus(ctx, tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID)
	if b, _ := players.GetBannedPlayers(ctx, connect.NewRequest(&tfparserv1.GetBannedPlayersRequest{SteamId: me})); b.Msg.GetSync().GetStopped() != tfparserv1.BanSyncStatus_STOPPED_KEY_REFUSED {
		t.Errorf("refused key: %v", b.Msg.GetSync())
	}
	y.steam.setKeyStatus(ctx, tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING)
	// The scoreboard marks the enemy as VAC banned, and only them.
	m, err := (&matchService{store: st}).GetMatch(ctx, connect.NewRequest(&tfparserv1.GetMatchRequest{Id: list.Msg.GetMatches()[0].GetId(), PerspectiveSteamId: me}))
	if err != nil {
		t.Fatal(err)
	}
	for _, team := range m.Msg.GetTeams() {
		for _, p := range team.GetPlayers() {
			if want := p.GetSteamId() == uint64(enemy); p.GetBanned() != want || p.GetVacBanned() != want {
				t.Errorf("player %d: banned %v, VAC %v", p.GetSteamId(), p.GetBanned(), p.GetVacBanned())
			}
		}
	}
}
