package steamapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// Valve rate-limits the Web API without publishing how much is too much: only the 100,000 calls a
// day of its terms. The match history endpoint is "strictly" limited, and bursts from one IP get
// HTTP 429 well below the daily figure. So the daemon's requests are spaced out, and a 429 pauses
// all of them.
const (
	// DefaultSpacing is the least time between two Web API requests.
	DefaultSpacing = time.Second
	// DefaultPause is how long every request waits after a 429 that names no wait.
	DefaultPause = time.Minute
	// maxPause caps the wait Steam asks for, so a bad header can't stop syncing for days.
	maxPause = time.Hour
)

// ErrRateLimited means Steam answered HTTP 429: too many requests. It's also ErrUnreachable, so
// callers that only know that one treat it as Steam being unavailable for now.
var ErrRateLimited = errors.New("Steam is rate limiting requests")

// RateLimitError is a 429, with what the log needs to tell whether the spacing is enough.
type RateLimitError struct {
	Method string // e.g. "GetNextMatchSharingCode"
	// RetryAfter is the wait Steam asked for; zero when it named none.
	RetryAfter time.Duration
	// The requests sent before this one in the minute and in the five minutes before it, and the
	// spacing in use.
	LastMinute, Last5Minutes int
	Spacing                  time.Duration
}

func (e *RateLimitError) Error() string {
	wait := "no wait given"
	if e.RetryAfter > 0 {
		wait = "Steam asked to wait " + e.RetryAfter.String()
	}
	return fmt.Sprintf("%v: HTTP 429 on %s (%s; %d requests in the minute before, %d in 5 minutes, spaced %v)",
		ErrUnreachable, e.Method, wait, e.LastMinute, e.Last5Minutes, e.Spacing)
}

func (e *RateLimitError) Is(target error) bool {
	return target == ErrRateLimited || target == ErrUnreachable
}

// RetryAfter is the wait a rate-limited err asks for, or zero.
func RetryAfter(err error) time.Duration {
	var rl *RateLimitError
	if errors.As(err, &rl) {
		return rl.RetryAfter
	}
	return 0
}

// pacer spaces requests and remembers the recent ones for the log.
type pacer struct {
	mu     sync.Mutex
	next   time.Time   // when the next request may go
	recent []time.Time // requests sent in the last 5 minutes
}

// do sends one Web API request: Spacing after the previous one and not during a pause after a
// 429. A 429 is returned as a *RateLimitError and pauses every request. Other answers are the
// caller's to read and close.
func (c *Client) do(req *http.Request, key, method string) (*http.Response, error) {
	if err := c.wait(req.Context()); err != nil {
		return nil, err
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnreachable, redact(err, key))
	}
	if res.StatusCode != http.StatusTooManyRequests {
		return res, nil
	}
	res.Body.Close()
	now := time.Now()
	rl := &RateLimitError{Method: method, RetryAfter: retryAfter(res.Header.Get("Retry-After"), now), Spacing: c.Spacing}
	c.pace.mu.Lock()
	defer c.pace.mu.Unlock()
	for _, t := range c.pace.recent[:max(len(c.pace.recent)-1, 0)] { // not this request
		if now.Sub(t) < time.Minute {
			rl.LastMinute++
		}
		rl.Last5Minutes++
	}
	pause := c.Pause
	if rl.RetryAfter > 0 {
		pause = rl.RetryAfter
	}
	if until := now.Add(pause); until.After(c.pace.next) {
		c.pace.next = until
	}
	return nil, rl
}

// wait takes the next slot and sleeps until it, or until ctx ends.
func (c *Client) wait(ctx context.Context) error {
	c.pace.mu.Lock()
	now := time.Now()
	at := now
	if c.pace.next.After(at) {
		at = c.pace.next
	}
	c.pace.next = at.Add(c.Spacing)
	keep := c.pace.recent[:0]
	for _, t := range c.pace.recent {
		if at.Sub(t) < 5*time.Minute {
			keep = append(keep, t)
		}
	}
	c.pace.recent = append(keep, at)
	c.pace.mu.Unlock()

	if d := at.Sub(now); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

// retryAfter reads a Retry-After header: seconds, or an HTTP date. Zero when absent or unreadable.
func retryAfter(h string, now time.Time) time.Duration {
	if h == "" {
		return 0
	}
	var d time.Duration
	if s, err := strconv.Atoi(h); err == nil {
		d = time.Duration(s) * time.Second
	} else if t, err := http.ParseTime(h); err == nil {
		d = t.Sub(now)
	}
	return min(max(d, 0), maxPause)
}
