package steamapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// TestPacing spaces requests out, turns a 429 into ErrRateLimited (still ErrUnreachable) with
// what the log needs, and pauses every request after it.
func TestPacing(t *testing.T) {
	var limit atomic.Value // the Retry-After to answer with, "" for 200, "none" for a 429 without one
	limit.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch h := limit.Load().(string); h {
		case "":
			w.Write([]byte(`{"players":[]}`))
		case "none":
			w.WriteHeader(http.StatusTooManyRequests)
		default:
			w.Header().Set("Retry-After", h)
			w.WriteHeader(http.StatusTooManyRequests)
		}
	}))
	defer srv.Close()
	ctx := context.Background()
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client(), Spacing: 40 * time.Millisecond, Pause: 300 * time.Millisecond}
	ids := []uint64{76561198000000001}

	start := time.Now()
	for range 3 {
		if _, err := c.PlayerBans(ctx, goodKey, ids); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 80*time.Millisecond {
		t.Errorf("3 requests took %v, want them 40ms apart", d)
	}

	limit.Store("none")
	_, err := c.PlayerBans(ctx, goodKey, ids)
	if !errors.Is(err, ErrRateLimited) || !errors.Is(err, ErrUnreachable) {
		t.Fatalf("429: %v", err)
	}
	var rl *RateLimitError
	if !errors.As(err, &rl) || rl.Method != "GetPlayerBans" || rl.RetryAfter != 0 || rl.LastMinute != 3 || rl.Spacing != 40*time.Millisecond {
		t.Errorf("429: %+v", rl)
	}
	if msg := err.Error(); !strings.Contains(msg, "HTTP 429 on GetPlayerBans") || strings.Contains(msg, goodKey) {
		t.Errorf("message %q", msg)
	}

	// The pause holds the next request, whichever method it is.
	limit.Store("")
	start = time.Now()
	if _, err := c.PlayerSummaries(ctx, goodKey, ids); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 250*time.Millisecond {
		t.Errorf("request after a 429 went after %v, want the 300ms pause", d)
	}

	// Steam's wait wins over the default pause, and a cancelled wait gives up.
	limit.Store("1")
	if _, err := c.PlayerBans(ctx, goodKey, ids); RetryAfter(err) != time.Second {
		t.Errorf("Retry-After 1: %v", err)
	}
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	if _, err := c.PlayerBans(short, goodKey, ids); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("during the pause: %v", err)
	}
}

func TestRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 19, 21, 0, 0, 0, time.UTC)
	for h, want := range map[string]time.Duration{
		"":                              0,
		"30":                            30 * time.Second,
		"-5":                            0,
		"999999":                        time.Hour,
		"Thu, 19 Nov 2026 21:02:00 GMT": 2 * time.Minute,
		"soon":                          0,
	} {
		if got := retryAfter(h, now); got != want {
			t.Errorf("retryAfter(%q) = %v, want %v", h, got, want)
		}
	}
}
