package update

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"0.9.1", "0.9.0", true}, {"0.10.0", "0.9.9", true}, {"1.0.0", "0.9.0", true}, {"0.9.0", "0.9.0", false}, {"0.8.9", "0.9.0", false},
		{"0.9.1", "dev", false}, {"0.9", "0.8.0", false}, {"0.9.01", "0.9.0", false}, {"", "0.9.0", false}} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestKey(t *testing.T) {
	if k, err := base64.StdEncoding.DecodeString(Key); err != nil || len(k) != ed25519.PublicKeySize {
		t.Errorf("the built-in key isn't one: %v", err)
	}
}

// TestSource: only what the key signed is accepted, and only the signed installer is kept.
func TestSource(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	_, other, _ := ed25519.GenerateKey(nil)
	setup := []byte(strings.Repeat("setup", 1000))
	sum := sha256.Sum256(setup)
	good := Manifest{App: AppID, Version: "0.9.1", File: "setup.exe", Size: int64(len(setup)), SHA256: hex.EncodeToString(sum[:])}
	files := map[string][]byte{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if b, ok := files[strings.TrimPrefix(r.URL.Path, "/dl/")]; ok {
			w.Write(b)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	serve := func(m Manifest, by ed25519.PrivateKey) {
		data, _ := json.Marshal(m)
		files[ManifestName], files[SignatureName] = data, []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(by, data))+"\n")
	}
	s := &Source{URL: srv.URL + "/dl/", Key: base64.StdEncoding.EncodeToString(pub), HTTP: srv.Client()}
	ctx := context.Background()

	if _, err := s.Latest(ctx); !errors.Is(err, ErrUnreachable) {
		t.Errorf("nothing published: %v", err)
	}
	serve(good, other)
	if _, err := s.Latest(ctx); err == nil || errors.Is(err, ErrUnreachable) {
		t.Errorf("signed with another key: %v", err)
	}
	serve(good, priv)
	files[ManifestName] = append(files[ManifestName], ' ')
	if _, err := s.Latest(ctx); err == nil {
		t.Error("a changed file was accepted")
	}
	for name, change := range map[string]func(*Manifest){
		"another app": func(m *Manifest) { m.App = "x" }, "a path": func(m *Manifest) { m.File = "../setup.exe" }, "a Windows path": func(m *Manifest) { m.File = `..\setup.exe` },
		"a version": func(m *Manifest) { m.Version = "new" }, "no hash": func(m *Manifest) { m.SHA256 = "" }, "a huge file": func(m *Manifest) { m.Size = 1 << 40 },
	} {
		m := good
		change(&m)
		serve(m, priv)
		if _, err := s.Latest(ctx); err == nil {
			t.Errorf("accepted: %s", name)
		}
	}
	serve(good, priv)
	m, err := s.Latest(ctx)
	if err != nil || !reflect.DeepEqual(*m, good) {
		t.Fatalf("latest: %v, %v", m, err)
	}

	dir := t.TempDir()
	left := func() int { e, _ := os.ReadDir(dir); return len(e) }
	for name, body := range map[string][]byte{"longer": append([]byte("x"), setup...), "shorter": setup[1:], "other": append([]byte("x"), setup[1:]...)} {
		files["setup.exe"] = body
		if _, err := s.Download(ctx, m, dir, func(int) {}); err == nil || left() != 0 {
			t.Errorf("%s: %v, %d files left", name, err, left())
		}
	}
	files["setup.exe"] = setup
	last := 0
	path, err := s.Download(ctx, m, dir, func(p int) { last = p })
	if got, _ := os.ReadFile(path); err != nil || string(got) != string(setup) || last != 100 {
		t.Errorf("download: %v, %d%%", err, last)
	}
}
