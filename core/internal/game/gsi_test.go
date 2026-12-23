package game

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReceiver(t *testing.T) {
	changes, ends := 0, 0
	g := NewReceiver(func() string { return "secret" }, func() { changes++ }, func() { ends++ })
	post := func(body string) int {
		w := httptest.NewRecorder()
		g.ServeHTTP(w, httptest.NewRequest(http.MethodPost, GSIPath, strings.NewReader(body)))
		return w.Code
	}
	if fresh, _ := g.State(time.Now()); fresh {
		t.Error("fresh before any event")
	}
	if code := post(`{"map":{"phase":"live"},"auth":{"token":"wrong"}}`); code != http.StatusUnauthorized {
		t.Errorf("wrong token: %d", code)
	}
	if code := post(`{"map":{"phase":"live"}}`); code != http.StatusUnauthorized {
		t.Errorf("no token: %d", code)
	}
	if code := post(`not json`); code != http.StatusBadRequest {
		t.Errorf("bad body: %d", code)
	}

	// Menu, then warmup (a match), then live, then game over.
	steps := []struct {
		body    string
		inMatch bool
	}{
		{`{"provider":{"appid":730},"auth":{"token":"secret"}}`, false},
		{`{"map":{"phase":"warmup","name":"de_nuke"},"auth":{"token":"secret"}}`, true},
		{`{"map":{"phase":"live","name":"de_nuke"},"auth":{"token":"secret"}}`, true},
		{`{"map":{"phase":"gameover","name":"de_nuke"},"auth":{"token":"secret"}}`, false},
		{`{"map":{"phase":"gameover","name":"de_nuke"},"auth":{"token":"secret"}}`, false}, // heartbeat
	}
	for i, s := range steps {
		if code := post(s.body); code != http.StatusOK {
			t.Fatalf("step %d: %d", i, code)
		}
		if fresh, in := g.State(time.Now()); !fresh || in != s.inMatch {
			t.Errorf("step %d: fresh %v, in match %v", i, fresh, in)
		}
	}
	if changes != 2 || ends != 1 {
		t.Errorf("%d changes and %d match ends, want 2 and 1", changes, ends)
	}
	// Silent for longer than two heartbeats: unknown.
	if fresh, _ := g.State(time.Now().Add(3 * Heartbeat)); fresh {
		t.Error("still fresh after three heartbeats of silence")
	}
}

func TestCSRunning(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses a renamed sleep binary")
	}
	if csRunning() {
		t.Skip("CS2 is running on this machine")
	}
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip(err)
	}
	data, err := os.ReadFile(sleep)
	if err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(t.TempDir(), processName)
	if err := os.WriteFile(fake, data, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(fake, "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	time.Sleep(50 * time.Millisecond)
	if !csRunning() {
		t.Error("a process named cs2 isn't seen")
	}
	cmd.Process.Kill()
	cmd.Wait()
	if csRunning() {
		t.Error("still seen after it exited")
	}
}
