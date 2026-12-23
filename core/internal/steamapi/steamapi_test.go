package steamapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const goodKey = "0123456789ABCDEF0123456789ABCDEF"

func TestCheckKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ISteamUser/GetPlayerSummaries/v2/" {
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("key") {
		case goodKey:
			w.Write([]byte(`{"response":{"players":[]}}`))
		case "FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusForbidden)
		}
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	ctx := context.Background()

	if err := c.CheckKey(ctx, goodKey); err != nil {
		t.Errorf("good key: %v", err)
	}
	if err := c.CheckKey(ctx, "00000000000000000000000000000000"); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("refused key: %v", err)
	}
	if err := c.CheckKey(ctx, "FFFFFFFFFFFFFFFFFFFFFFFFFFFFFFFF"); !errors.Is(err, ErrUnreachable) {
		t.Errorf("Steam failing: %v", err)
	}
	srv.Close()
	err := c.CheckKey(ctx, goodKey)
	if !errors.Is(err, ErrUnreachable) {
		t.Errorf("Steam down: %v", err)
	}
	if strings.Contains(err.Error(), goodKey) {
		t.Errorf("the error leaks the key: %v", err)
	}

	if !ValidKeyFormat(goodKey) || ValidKeyFormat("short") || ValidKeyFormat(strings.Repeat("G", 32)) {
		t.Error("key format check")
	}
}

func TestNextShareCode(t *testing.T) {
	const (
		steamID = 76561198000000001
		auth    = "ABCD-EFGHI-JKLM"
		first   = "CSGO-aaaaa-bbbbb-ccccc-ddddd-eeeee"
		second  = "CSGO-fffff-ggggg-hhhhh-iiiii-jjjjj"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.URL.Path != "/ICSGOPlayers_730/GetNextMatchSharingCode/v1" || q.Get("steamid") != "76561198000000001":
			http.NotFound(w, r)
		case q.Get("steamidkey") != auth:
			w.WriteHeader(http.StatusForbidden)
		case q.Get("knowncode") == first:
			w.Write([]byte(`{"result":{"nextcode":"` + second + `"}}`))
		case q.Get("knowncode") == second:
			w.WriteHeader(http.StatusAccepted)
			w.Write([]byte(`{"result":{"nextcode":"n/a"}}`))
		default:
			w.WriteHeader(http.StatusPreconditionFailed)
		}
	}))
	defer srv.Close()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	ctx := context.Background()

	if next, err := c.NextShareCode(ctx, goodKey, steamID, auth, first); err != nil || next != second {
		t.Errorf("next: %q, %v", next, err)
	}
	if next, err := c.NextShareCode(ctx, goodKey, steamID, auth, second); err != nil || next != "" {
		t.Errorf("no newer match: %q, %v", next, err)
	}
	if _, err := c.NextShareCode(ctx, goodKey, steamID, "WXYZ-WXYZW-WXYZ", first); !errors.Is(err, ErrInvalidAuthCode) {
		t.Errorf("wrong auth code: %v", err)
	}
	if _, err := c.NextShareCode(ctx, goodKey, steamID, auth, "CSGO-zzzzz-zzzzz-zzzzz-zzzzz-zzzzz"); !errors.Is(err, ErrUnknownShareCode) {
		t.Errorf("someone else's code: %v", err)
	}
	if !ValidShareCode(first) || ValidShareCode("CSGO-abc") || !ValidAuthCode(auth) || ValidAuthCode("ABCD") {
		t.Error("format checks")
	}
}
