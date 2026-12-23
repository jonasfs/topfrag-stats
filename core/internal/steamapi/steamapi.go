// Package steamapi calls Steam's Web API. Calls take the key as an argument; the
// package never stores or logs it.
package steamapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"time"
)

// DefaultBaseURL is Steam's Web API; tests point the client at a fake server instead.
const DefaultBaseURL = "https://api.steampowered.com"

type Client struct {
	BaseURL string
	HTTP    *http.Client
	// Spacing is the least time between two Web API requests, and Pause how long they all wait
	// after a 429 that names no wait (see pacing.go). Zero, as in tests, doesn't space or pause.
	Spacing, Pause time.Duration

	pace pacer
}

func New() *Client {
	return &Client{BaseURL: DefaultBaseURL, HTTP: &http.Client{Timeout: 15 * time.Second},
		Spacing: DefaultSpacing, Pause: DefaultPause}
}

var (
	// ErrInvalidKey means Steam refused the key.
	ErrInvalidKey = errors.New("Steam refused the API key")
	// ErrUnreachable means Steam couldn't be asked: no network, Steam down, a timeout.
	ErrUnreachable = errors.New("Steam is unreachable")
)

// keyFormat is what Steam's API keys look like: 32 hexadecimal characters.
var keyFormat = regexp.MustCompile(`^[0-9A-Fa-f]{32}$`)

// ValidKeyFormat reports whether a key could be one, before asking Steam.
func ValidKeyFormat(key string) bool { return keyFormat.MatchString(key) }

// CheckKey asks Steam whether the key works, with the cheapest call that needs one: a player
// summary (Valve's own account).
func (c *Client) CheckKey(ctx context.Context, key string) error {
	q := url.Values{"key": {key}, "steamids": {"76561197960287930"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/ISteamUser/GetPlayerSummaries/v2/?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	res, err := c.do(req, key, "GetPlayerSummaries (key check)")
	if err != nil {
		return err
	}
	res.Body.Close()
	switch {
	case res.StatusCode == http.StatusOK:
		return nil
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return ErrInvalidKey
	}
	return fmt.Errorf("%w: HTTP %d", ErrUnreachable, res.StatusCode)
}

// redact removes the key from an error, since Go's URL errors quote the whole request URL.
func redact(err error, key string) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Op + " " + ue.Err.Error()
	}
	return err.Error()
}

var (
	// ErrInvalidAuthCode means Steam refused the game authentication code for this account.
	ErrInvalidAuthCode = errors.New("Steam refused the game authentication code")
	// ErrUnknownShareCode means the known share code isn't one of this account's matches.
	ErrUnknownShareCode = errors.New("the share code isn't from this account's matches")
)

var (
	shareCodeFormat = regexp.MustCompile(`^CSGO(-[A-Za-z0-9]{5}){5}$`)
	authCodeFormat  = regexp.MustCompile(`^[A-Za-z0-9]{4}-[A-Za-z0-9]{5}-[A-Za-z0-9]{4}$`)
)

// ValidShareCode and ValidAuthCode check the formats Steam shows them in, before asking Steam.
func ValidShareCode(code string) bool { return shareCodeFormat.MatchString(code) }
func ValidAuthCode(code string) bool  { return authCodeFormat.MatchString(code) }

// NextShareCode returns the share code of the account's match after known, or "" when there's no
// newer one yet (walking the chain). Steam answers 202 with "n/a" for no newer match, 403 for
// a wrong auth code and 412 for a known code that isn't the account's.
func (c *Client) NextShareCode(ctx context.Context, key string, steamID uint64, authCode, known string) (string, error) {
	q := url.Values{"key": {key}, "steamid": {strconv.FormatUint(steamID, 10)}, "steamidkey": {authCode}, "knowncode": {known}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/ICSGOPlayers_730/GetNextMatchSharingCode/v1?"+q.Encode(), nil)
	if err != nil {
		return "", err
	}
	res, err := c.do(req, key, "GetNextMatchSharingCode")
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK, http.StatusAccepted:
	case http.StatusUnauthorized:
		return "", ErrInvalidKey
	case http.StatusForbidden:
		return "", ErrInvalidAuthCode
	case http.StatusPreconditionFailed:
		return "", ErrUnknownShareCode
	default:
		return "", fmt.Errorf("%w: HTTP %d", ErrUnreachable, res.StatusCode)
	}
	var body struct {
		Result struct {
			NextCode string `json:"nextcode"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&body); err != nil {
		return "", fmt.Errorf("%w: unexpected answer: %v", ErrUnreachable, err)
	}
	if body.Result.NextCode == "n/a" || res.StatusCode == http.StatusAccepted {
		return "", nil
	}
	if !ValidShareCode(body.Result.NextCode) {
		return "", fmt.Errorf("%w: unexpected next code %q", ErrUnreachable, body.Result.NextCode)
	}
	return body.Result.NextCode, nil
}
