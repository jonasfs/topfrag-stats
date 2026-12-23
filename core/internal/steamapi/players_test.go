package steamapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPlayerSummariesAndBans(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != "good" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Query().Get("steamids") != "76561198000000001,76561198000000002" {
			t.Errorf("steamids %q", r.URL.Query().Get("steamids"))
		}
		switch r.URL.Path {
		case "/ISteamUser/GetPlayerSummaries/v2/":
			w.Write([]byte(`{"response":{"players":[{"steamid":"76561198000000001","personaname":"alice","avatarhash":"abc","avatarmedium":"https://avatars.steamstatic.com/abc_medium.jpg"}]}}`))
		case "/ISteamUser/GetPlayerBans/v1/":
			w.Write([]byte(`{"players":[{"SteamId":"76561198000000001","VACBanned":false,"NumberOfGameBans":0,"DaysSinceLastBan":0},
				{"SteamId":"76561198000000002","VACBanned":true,"NumberOfGameBans":1,"DaysSinceLastBan":12}]}`))
		}
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	ctx := context.Background()
	ids := []uint64{76561198000000001, 76561198000000002}

	s, err := c.PlayerSummaries(ctx, "good", ids)
	if err != nil || len(s) != 1 || s[0].Name != "alice" || s[0].AvatarHash != "abc" {
		t.Errorf("summaries: %+v, %v", s, err)
	}
	b, err := c.PlayerBans(ctx, "good", ids)
	if err != nil || len(b) != 2 || !b[1].VACBanned || b[1].GameBans != 1 || b[1].DaysSinceLastBan != 12 {
		t.Errorf("bans: %+v, %v", b, err)
	}
	if _, err := c.PlayerBans(ctx, "bad", ids); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("bad key: %v", err)
	}
	if _, err := c.Avatar(ctx, "https://evil.example.com/a.jpg"); err == nil {
		t.Error("fetched an avatar from outside Steam")
	}
}

func TestFriendList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("steamid") {
		case "1":
			w.Write([]byte(`{"friendslist":{"friends":[{"steamid":"76561198000000002","relationship":"friend","friend_since":1700000000}]}}`))
		case "2":
			w.WriteHeader(http.StatusUnauthorized) // private
		}
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	f, err := c.FriendList(context.Background(), "k", 1)
	if err != nil || len(f) != 1 || f[0].SteamID != 76561198000000002 || f[0].Since != 1700000000 {
		t.Errorf("friends: %+v, %v", f, err)
	}
	if _, err := c.FriendList(context.Background(), "k", 2); !errors.Is(err, ErrPrivate) {
		t.Errorf("private: %v", err)
	}
}
