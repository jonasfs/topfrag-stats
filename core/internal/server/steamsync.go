package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/steamapi"
	"topfrag.org/tfparser/core/internal/store"
)

const (
	// syncEvery is how often due players are looked for: a new match's players are checked
	// within this.
	syncEvery = time.Minute
	// syncBatches caps one run at 1,000 players (20 requests), so a first sync of a large
	// library spreads over several minutes.
	syncBatches = 10
	// avatarsPerRun caps the image downloads of one run.
	avatarsPerRun = 100
)

// steamSync keeps current names, avatars and bans from Steam's Web API, on a schedule:
// players never checked first, then recent players hourly and everyone else daily.
type steamSync struct {
	store    *store.Store
	steam    *steamService
	api      *steamapi.Client
	secrets  *secrets.Store
	settings func() *tfparserv1.Settings
	publish  func(*tfparserv1.WatchEventsResponse)
	notify   func(*tfparserv1.Notification) // the notifier's
	avatars  string                         // folder of the cached images
	// Closed when the downloads' first match check is over: a start's player checks wait for it,
	// so their burst doesn't get the match check rate-limited. nil doesn't wait.
	after <-chan struct{}
}

func (y *steamSync) run(ctx context.Context) {
	if y.after != nil {
		select {
		case <-ctx.Done():
			return
		case <-y.after:
		}
	}
	t := time.NewTicker(syncEvery)
	defer t.Stop()
	for {
		y.once(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// once checks the players due now and downloads missing avatars. Nothing happens in offline
// mode, without a key, or with a key Steam refused (until a new one is set).
func (y *steamSync) once(ctx context.Context) {
	if y.settings().GetOfflineMode() {
		return
	}
	key, err := y.secrets.Get(secrets.SteamAPIKey)
	if err != nil || key == "" {
		return
	}
	if status, _, err := y.steam.keyStatus(ctx); err != nil || status == tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID {
		return
	}
	changed := false
	for range syncBatches {
		now := time.Now()
		ids, err := y.store.PlayersToSync(ctx, now, steamapi.MaxPlayers)
		if err != nil || len(ids) == 0 {
			break
		}
		if !y.check(ctx, key, now, ids) {
			return
		}
		changed = true
	}
	if y.fetchAvatars(ctx) {
		changed = true
	}
	if y.fetchFriends(ctx, key) {
		changed = true
	}
	if changed && y.publish != nil {
		// Names, avatars or bans may have changed: UIs refetch what they show.
		y.publish(&tfparserv1.WatchEventsResponse{
			Time:  timestamppb.Now(),
			Event: &tfparserv1.WatchEventsResponse_PlayerChanged{PlayerChanged: &tfparserv1.PlayerChanged{}},
		})
	}
}

// check asks Steam about one batch and stores the answer; false when Steam can't be used now.
func (y *steamSync) check(ctx context.Context, key string, now time.Time, ids []int64) bool {
	u := make([]uint64, len(ids))
	for i, id := range ids {
		u[i] = uint64(id)
	}
	summaries, err := y.api.PlayerSummaries(ctx, key, u)
	var bans []steamapi.Bans
	if err == nil {
		bans, err = y.api.PlayerBans(ctx, key, u)
	}
	switch {
	case errors.Is(err, steamapi.ErrInvalidKey):
		y.steam.setKeyStatus(ctx, tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID)
		return false
	case err != nil:
		if errors.Is(err, steamapi.ErrRateLimited) {
			log.Printf("steam sync: %v", err) // the spacing may need to grow
		}
		if ctx.Err() == nil {
			y.steam.setKeyStatus(ctx, tfparserv1.CredentialStatus_CREDENTIAL_STATUS_UNVERIFIED) // shown as unreachable
		}
		return false
	}
	if status, _, _ := y.steam.keyStatus(ctx); status != tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING {
		y.steam.setKeyStatus(ctx, tfparserv1.CredentialStatus_CREDENTIAL_STATUS_WORKING)
	}

	profiles := make([]store.SteamProfile, len(summaries))
	for i, p := range summaries {
		profiles[i] = store.SteamProfile{SteamID: int64(p.SteamID), Name: p.Name, AvatarURL: p.AvatarURL}
		if validHash.MatchString(p.AvatarHash) {
			profiles[i].AvatarHash = p.AvatarHash
		}
	}
	states := make([]store.BanState, len(bans))
	for i, b := range bans {
		states[i] = store.BanState{SteamID: int64(b.SteamID), VAC: b.VACBanned, GameBans: b.GameBans, DaysSinceLastBan: b.DaysSinceLastBan}
	}
	notify, err := y.store.SaveSync(ctx, now, ids, profiles, states)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("steam sync: %v", err)
		}
		return false
	}
	for _, b := range notify {
		y.notifyBan(ctx, b)
	}
	return true
}

// notifyBan notifies a new or lifted ban: the tray shows it.
func (y *steamSync) notifyBan(ctx context.Context, b store.NewBan) {
	if y.notify == nil {
		return
	}
	name := fmt.Sprint(b.SteamID)
	if names, err := y.store.CurrentNames(ctx, []int64{b.SteamID}); err == nil && names[b.SteamID] != "" {
		name = names[b.SteamID]
	}
	kind := "a game ban"
	if b.Kind == store.BanVAC {
		kind = "a VAC ban"
	}
	n := &tfparserv1.Notification{
		Kind:   tfparserv1.Notification_KIND_PLAYER_BANNED,
		Title:  name + " was banned",
		Body:   "Someone you played with got " + kind + ".",
		Target: &tfparserv1.Notification_SteamId{SteamId: uint64(b.SteamID)},
	}
	if b.Kind == store.BanUnbanned {
		n.Kind = tfparserv1.Notification_KIND_PLAYER_UNBANNED
		n.Title = name + " is no longer banned"
		n.Body = "Their game ban was lifted."
		if b.WasVAC {
			n.Body = "Their VAC ban was lifted."
		}
	}
	// In one match only: that match, as a click on their Banned tab row opens it.
	if id, err := y.store.OnlyMatch(ctx, b.SteamID); err == nil && id != 0 {
		n.Target = &tfparserv1.Notification_MatchId{MatchId: strconv.FormatInt(id, 10)}
	}
	y.notify(n)
}

// validHash is what Steam's avatar hashes look like; only these become file names.
var validHash = regexp.MustCompile(`^[0-9a-f]{40}$`)

func avatarPath(dir, hash string) string {
	return filepath.Join(dir, hash+".jpg")
}

// fetchAvatars downloads avatars known from Steam but not cached yet; true if any was.
func (y *steamSync) fetchAvatars(ctx context.Context) bool {
	if err := os.MkdirAll(y.avatars, 0o700); err != nil {
		return false
	}
	cached := func(hash string) bool {
		_, err := os.Stat(avatarPath(y.avatars, hash))
		return err == nil
	}
	todo, err := y.store.AvatarsToFetch(ctx, cached, avatarsPerRun)
	if err != nil {
		return false
	}
	got := false
	for hash, url := range todo {
		data, err := y.api.Avatar(ctx, url)
		if err != nil {
			return got // unreachable: the next run tries again
		}
		tmp := avatarPath(y.avatars, hash) + ".tmp"
		if os.WriteFile(tmp, data, 0o600) == nil && os.Rename(tmp, avatarPath(y.avatars, hash)) == nil {
			got = true
		}
	}
	return got
}

// friendsEvery is how often the "Viewing as" player's friends list is read again.
const friendsEvery = 24 * time.Hour

// fetchFriends reads the "Viewing as" player's Steam friends daily, for their regular teammates
// ('s Teammates tab): a private list is recorded as such, and the match history is used instead.
func (y *steamSync) fetchFriends(ctx context.Context, key string) bool {
	owner := int64(y.settings().GetViewingAsSteamId())
	if owner == 0 {
		return false
	}
	if at, err := y.store.FriendsFetchedAt(ctx, owner); err != nil || time.Since(at) < friendsEvery {
		return false
	}
	friends, err := y.api.FriendList(ctx, key, uint64(owner))
	status := store.FriendsRead
	switch {
	case errors.Is(err, steamapi.ErrPrivate):
		status = store.FriendsPrivate
	case errors.Is(err, steamapi.ErrInvalidKey):
		y.steam.setKeyStatus(ctx, tfparserv1.CredentialStatus_CREDENTIAL_STATUS_INVALID)
		return false
	case err != nil:
		if errors.Is(err, steamapi.ErrRateLimited) {
			log.Printf("steam sync: friends: %v", err)
		}
		return false // unreachable: the next run tries again
	}
	list := make([]store.Friend, len(friends))
	for i, f := range friends {
		list[i] = store.Friend{SteamID: int64(f.SteamID), Since: time.Unix(f.Since, 0)}
	}
	if err := y.store.SaveFriends(ctx, owner, status, list, time.Now()); err != nil {
		log.Printf("steam sync: friends: %v", err)
		return false
	}
	return true
}
