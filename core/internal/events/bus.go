// Package events is the in-process bus behind SystemService.WatchEvents.
package events

import (
	"sync"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// subscriberBuffer is how many events a slow subscriber may lag behind before events are dropped
// for it. Dropping is safe: events only say what changed, and UIs refetch on reconnect.
const subscriberBuffer = 64

type Bus struct {
	mu   sync.Mutex
	subs map[chan *tfparserv1.WatchEventsResponse]struct{}
}

func NewBus() *Bus {
	return &Bus{subs: map[chan *tfparserv1.WatchEventsResponse]struct{}{}}
}

// Subscribe returns a channel of events and a function to stop receiving them.
func (b *Bus) Subscribe() (<-chan *tfparserv1.WatchEventsResponse, func()) {
	ch := make(chan *tfparserv1.WatchEventsResponse, subscriberBuffer)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, ch)
			b.mu.Unlock()
			close(ch)
		})
	}
}

// Publish sends an event to every subscriber without blocking.
func (b *Bus) Publish(ev *tfparserv1.WatchEventsResponse) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- ev:
		default: // subscriber too slow; it will refetch
		}
	}
}
