package server

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/gen/tfparser/v1/tfparserv1connect"
	"topfrag.org/tfparser/core/internal/secrets"
	"topfrag.org/tfparser/core/internal/store"
	"topfrag.org/tfparser/core/internal/update"
)

// TestUpdates: a new version is told about once, and installed only when asked, by a copy that can.
func TestUpdates(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	pub, priv, _ := ed25519.GenerateKey(nil)
	setup := []byte("the installer")
	sum := sha256.Sum256(setup)
	files := map[string][]byte{"setup.exe": setup}
	publish := func(version string) {
		data, _ := json.Marshal(update.Manifest{App: update.AppID, Version: version, File: "setup.exe", Size: int64(len(setup)), SHA256: hex.EncodeToString(sum[:]), Changes: []update.Change{{Version: version, Text: "New."}, {Version: "0.9.0", Text: "Old."}}})
		files[update.ManifestName], files[update.SignatureName] = data, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, data)))
	}
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write(files[strings.TrimPrefix(r.URL.Path, "/")]) }))
	defer web.Close()

	dir := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv, err := New(ctx, st, dir, 0, Options{Secrets: secrets.InFileFor(t.TempDir()),
		Updates: &update.Source{URL: web.URL, Page: "https://example.com/", Key: base64.StdEncoding.EncodeToString(pub), HTTP: web.Client()}})
	if err != nil {
		t.Fatal(err)
	}
	u := srv.system.updates
	u.version, u.first, u.closing = "0.9.0", time.Hour, 20*time.Millisecond
	can := false
	u.canInstall = func() bool { return can }
	installed := make(chan string, 1)
	u.install = func(path string) error { b, _ := os.ReadFile(path); installed <- string(b); return nil }
	var told []string
	u.notify = func(n *tfparserv1.Notification) { told = append(told, n.GetTitle()) }
	done := make(chan struct{})
	go func() { defer close(done); srv.Run(ctx) }()
	defer func() { cancel(); <-done }()
	client := tfparserv1connect.NewSystemServiceClient(http.DefaultClient, "http://"+srv.Addr())
	check := func() *tfparserv1.UpdateStatus {
		t.Helper()
		res, err := client.CheckForUpdate(ctx, connect.NewRequest(&tfparserv1.CheckForUpdateRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg.GetUpdate()
	}
	install := func() error {
		_, err := client.InstallUpdate(ctx, connect.NewRequest(&tfparserv1.InstallUpdateRequest{}))
		return err
	}

	publish("0.9.0")
	if s := check(); s.GetState() != tfparserv1.UpdateStatus_STATE_UP_TO_DATE || install() == nil {
		t.Errorf("the same version: %v", s)
	}
	publish("0.9.1")
	check()
	if s := check(); s.GetState() != tfparserv1.UpdateStatus_STATE_AVAILABLE || s.GetVersion() != "0.9.1" || s.GetNotes() != "New." || s.GetCanInstall() ||
		s.GetPageUrl() == "" || len(told) != 1 || told[0] != "TopFrag Stats 0.9.1 is available" {
		t.Errorf("a new version: %v, told %v", s, told)
	}
	if install() == nil {
		t.Error("a copy without the installer's files updated itself")
	}
	can = true
	if s := check(); !s.GetCanInstall() {
		t.Errorf("an installed copy: %v", s)
	}
	if err := install(); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-installed:
		if got != string(setup) {
			t.Errorf("ran %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the installer didn't run")
	}
	// The installer didn't close the service: it says so, and can be tried again.
	for range 200 {
		if u.status().GetError() != "" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if s := u.status(); s.GetState() != tfparserv1.UpdateStatus_STATE_AVAILABLE || s.GetError() == "" {
		t.Errorf("an installer that didn't finish: %v", s)
	}
}
