package steamapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// MaxPlayers is the most SteamIDs one GetPlayerSummaries or GetPlayerBans request takes.
const MaxPlayers = 100

// Summary is what Steam says about a player's profile.
type Summary struct {
	SteamID uint64
	Name    string
	// Avatar's hash identifies the image; AvatarURL is its 64×64 version.
	AvatarHash, AvatarURL string
}

// Bans is a player's ban state now.
type Bans struct {
	SteamID          uint64
	VACBanned        bool
	GameBans         int
	DaysSinceLastBan int
}

// get calls one Web API method with the key and SteamIDs, decoding the JSON answer into out.
func (c *Client) get(ctx context.Context, method, key string, ids []uint64, out any) error {
	if len(ids) > MaxPlayers {
		return fmt.Errorf("at most %d players per request", MaxPlayers)
	}
	s := make([]string, len(ids))
	for i, id := range ids {
		s[i] = strconv.FormatUint(id, 10)
	}
	q := url.Values{"key": {key}, "steamids": {strings.Join(s, ",")}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+method+"?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	res, err := c.do(req, key, methodName(method))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden:
		return ErrInvalidKey
	case res.StatusCode != http.StatusOK:
		return fmt.Errorf("%w: HTTP %d", ErrUnreachable, res.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out); err != nil {
		return fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	return nil
}

// methodName is a Web API method's name for the log: "/ISteamUser/GetPlayerBans/v1/" → "GetPlayerBans".
func methodName(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 {
		return path
	}
	return parts[1]
}

// PlayerSummaries returns the profiles of up to MaxPlayers players. Deleted accounts are missing
// from the answer.
func (c *Client) PlayerSummaries(ctx context.Context, key string, ids []uint64) ([]Summary, error) {
	var body struct {
		Response struct {
			Players []struct {
				SteamID     string `json:"steamid"`
				PersonaName string `json:"personaname"`
				AvatarHash  string `json:"avatarhash"`
				AvatarMed   string `json:"avatarmedium"`
			} `json:"players"`
		} `json:"response"`
	}
	if err := c.get(ctx, "/ISteamUser/GetPlayerSummaries/v2/", key, ids, &body); err != nil {
		return nil, err
	}
	out := make([]Summary, 0, len(body.Response.Players))
	for _, p := range body.Response.Players {
		id, err := strconv.ParseUint(p.SteamID, 10, 64)
		if err != nil {
			continue
		}
		out = append(out, Summary{SteamID: id, Name: p.PersonaName, AvatarHash: p.AvatarHash, AvatarURL: p.AvatarMed})
	}
	return out, nil
}

// PlayerBans returns the ban state of up to MaxPlayers players.
func (c *Client) PlayerBans(ctx context.Context, key string, ids []uint64) ([]Bans, error) {
	var body struct {
		Players []struct {
			SteamID          string `json:"SteamId"`
			VACBanned        bool   `json:"VACBanned"`
			NumberOfGameBans int    `json:"NumberOfGameBans"`
			DaysSinceLastBan int    `json:"DaysSinceLastBan"`
		} `json:"players"`
	}
	if err := c.get(ctx, "/ISteamUser/GetPlayerBans/v1/", key, ids, &body); err != nil {
		return nil, err
	}
	out := make([]Bans, 0, len(body.Players))
	for _, p := range body.Players {
		id, err := strconv.ParseUint(p.SteamID, 10, 64)
		if err != nil {
			continue
		}
		out = append(out, Bans{SteamID: id, VACBanned: p.VACBanned, GameBans: p.NumberOfGameBans, DaysSinceLastBan: p.DaysSinceLastBan})
	}
	return out, nil
}

// Avatar downloads an avatar image from Steam's image server (no key needed).
func (c *Client) Avatar(ctx context.Context, imageURL string) ([]byte, error) {
	u, err := url.Parse(imageURL)
	steam := err == nil && u.Scheme == "https" && strings.HasSuffix(u.Hostname(), ".steamstatic.com")
	if !steam && !strings.HasPrefix(imageURL, c.BaseURL+"/") { // the fake server in tests

		return nil, fmt.Errorf("not a Steam avatar URL: %q", imageURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, imageURL, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP %d", ErrUnreachable, res.StatusCode)
	}
	return io.ReadAll(io.LimitReader(res.Body, 1<<20))
}

// ErrPrivate means Steam won't show the friends list: the profile's friends list is private.
var ErrPrivate = errors.New("the friends list is private")

// Friend is one entry of a friends list.
type Friend struct {
	SteamID uint64
	Since   int64 // Unix seconds
}

// FriendList returns a player's Steam friends. A private list answers HTTP 401 (ErrPrivate); a
// refused key answers 403 (ErrInvalidKey).
func (c *Client) FriendList(ctx context.Context, key string, steamID uint64) ([]Friend, error) {
	q := url.Values{"key": {key}, "steamid": {strconv.FormatUint(steamID, 10)}, "relationship": {"friend"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/ISteamUser/GetFriendList/v1/?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	res, err := c.do(req, key, "GetFriendList")
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return nil, ErrPrivate
	case http.StatusForbidden:
		return nil, ErrInvalidKey
	default:
		return nil, fmt.Errorf("%w: HTTP %d", ErrUnreachable, res.StatusCode)
	}
	var body struct {
		FriendsList struct {
			Friends []struct {
				SteamID     string `json:"steamid"`
				FriendSince int64  `json:"friend_since"`
			} `json:"friends"`
		} `json:"friendslist"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(&body); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	out := make([]Friend, 0, len(body.FriendsList.Friends))
	for _, f := range body.FriendsList.Friends {
		if id, err := strconv.ParseUint(f.SteamID, 10, 64); err == nil {
			out = append(out, Friend{SteamID: id, Since: f.FriendSince})
		}
	}
	return out, nil
}
