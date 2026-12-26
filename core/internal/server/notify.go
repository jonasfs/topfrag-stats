package server

import (
	"context"
	"os"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/config"
)

// notifier sends notifications as Notification events: the tray shows them as the OS's
// notifications, open windows can show them too. Kinds the user turned off in Settings are
// dropped; while the user plays a match they're held, and sent once it's over.
type notifier struct {
	publish  func(*tfparserv1.WatchEventsResponse)
	settings func() *tfparserv1.Settings
	inMatch  func() bool // nil: never in a match

	mu   sync.Mutex
	held []*tfparserv1.Notification
}

// maxHeld bounds the notifications kept during a match; the oldest go first.
const maxHeld = 20

// heldCheck is how often held notifications look for the match's end.
const heldCheck = 10 * time.Second

func (n *notifier) notify(x *tfparserv1.Notification) {
	if !n.wanted(x.GetKind()) {
		return
	}
	if n.inMatch != nil && n.inMatch() {
		n.mu.Lock()
		n.held = append(n.held, x)
		if len(n.held) > maxHeld {
			n.held = n.held[len(n.held)-maxHeld:]
		}
		n.mu.Unlock()
		return
	}
	n.send(x)
}

// wanted says whether the user wants this kind (Settings > Notifications). Kinds without a
// switch, such as a stopped download, always go out.
func (n *notifier) wanted(kind tfparserv1.Notification_Kind) bool {
	s := n.settings().GetNotifications()
	switch kind {
	case tfparserv1.Notification_KIND_PLAYER_BANNED, tfparserv1.Notification_KIND_PLAYER_UNBANNED:
		return s.GetNewBans()
	case tfparserv1.Notification_KIND_STATS_READY:
		return s.GetStatsReady()
	case tfparserv1.Notification_KIND_UPDATE_AVAILABLE:
		return s.GetUpdateAvailable()
	}
	return true
}

func (n *notifier) send(x *tfparserv1.Notification) {
	n.publish(&tfparserv1.WatchEventsResponse{Time: timestamppb.Now(),
		Event: &tfparserv1.WatchEventsResponse_Notification{Notification: x}})
}

// testNotificationAfter is when a development build sends its test notification.
const testNotificationAfter = 15 * time.Second

// run sends the held notifications once the match is over, until ctx ends.
func (n *notifier) run(ctx context.Context) {
	t := time.NewTicker(heldCheck)
	defer t.Stop()
	test := time.NewTimer(testNotificationAfter)
	defer test.Stop()
	if config.Version != "dev" || os.Getenv("TFPARSER_TEST_NOTIFICATION") == "" {
		test.Stop()
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n.flush()
		case <-test.C:
			n.notify(testNotification(n.settings().GetViewingAsSteamId()))
		}
	}
}

// flush sends the held notifications unless a match is on; a kind turned off meanwhile is dropped.
func (n *notifier) flush() {
	if n.inMatch != nil && n.inMatch() {
		return
	}
	n.mu.Lock()
	held := n.held
	n.held = nil
	n.mu.Unlock()
	for _, x := range held {
		if n.wanted(x.GetKind()) {
			n.send(x)
		}
	}
}

// testNotification is what TFPARSER_TEST_NOTIFICATION sends in development builds, to try the
// notifications without waiting for a real ban: a ban notice that opens your own profile.
func testNotification(me uint64) *tfparserv1.Notification {
	x := &tfparserv1.Notification{Kind: tfparserv1.Notification_KIND_PLAYER_BANNED,
		Title: "Test: a player was banned",
		Body:  "Not a real ban: TopFrag Stats' test notification. Click it to open your profile."}
	if me != 0 {
		x.Target = &tfparserv1.Notification_SteamId{SteamId: me}
	}
	return x
}
