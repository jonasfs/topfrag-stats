package server

import (
	"testing"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// TestNotifier checks the per-kind switches and holding notifications during a match.
func TestNotifier(t *testing.T) {
	var sent []tfparserv1.Notification_Kind
	settings := &tfparserv1.Settings{Notifications: &tfparserv1.NotificationSettings{NewBans: true}}
	playing := false
	n := &notifier{
		publish:  func(e *tfparserv1.WatchEventsResponse) { sent = append(sent, e.GetNotification().GetKind()) },
		settings: func() *tfparserv1.Settings { return settings },
		inMatch:  func() bool { return playing },
	}
	ban := &tfparserv1.Notification{Kind: tfparserv1.Notification_KIND_PLAYER_BANNED}
	stats := &tfparserv1.Notification{Kind: tfparserv1.Notification_KIND_STATS_READY}
	stopped := &tfparserv1.Notification{Kind: tfparserv1.Notification_KIND_DOWNLOADS_STOPPED}

	n.notify(ban)
	n.notify(stats) // turned off
	n.notify(stopped)
	if len(sent) != 2 || sent[0] != ban.Kind || sent[1] != stopped.Kind {
		t.Fatalf("sent %v, want the ban and the stopped downloads", sent)
	}

	sent, playing = nil, true
	for range maxHeld + 5 {
		n.notify(ban)
	}
	n.flush()
	if len(sent) != 0 {
		t.Fatalf("sent %v during a match", sent)
	}
	playing = false
	n.flush()
	if len(sent) != maxHeld {
		t.Errorf("after the match: %d sent, want %d", len(sent), maxHeld)
	}

	// A kind turned off while held isn't sent.
	sent, playing = nil, true
	n.notify(ban)
	settings.Notifications.NewBans, playing = false, false
	n.flush()
	if len(sent) != 0 {
		t.Errorf("sent %v after turning bans off", sent)
	}
}
