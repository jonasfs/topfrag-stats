package secrets

import (
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

func exercise(t *testing.T, s *Store) {
	t.Helper()
	if v, err := s.Get(SteamAPIKey); err != nil || v != "" {
		t.Fatalf("unset: %q, %v", v, err)
	}
	if err := s.Set(SteamAPIKey, "ABCDEF0123456789ABCDEF0123456789"); err != nil {
		t.Fatal(err)
	}
	if err := s.Set(AuthCode(76561198000000001), "AAAA-AAAAA-AAAA"); err != nil {
		t.Fatal(err)
	}
	if v, _ := s.Get(SteamAPIKey); v != "ABCDEF0123456789ABCDEF0123456789" {
		t.Errorf("api key = %q", v)
	}
	if v, _ := s.Get(AuthCode(76561198000000001)); v != "AAAA-AAAAA-AAAA" {
		t.Errorf("auth code = %q", v)
	}
	for _, name := range []string{SteamAPIKey, AuthCode(76561198000000001)} {
		if err := s.Delete(name); err != nil {
			t.Fatal(err)
		}
		if err := s.Delete(name); err != nil { // twice is fine
			t.Fatal(err)
		}
		if v, _ := s.Get(name); v != "" {
			t.Errorf("%s after delete: %q", name, v)
		}
	}
}

func TestOSStorage(t *testing.T) {
	// A service of its own, so the user's real TopFrag Stats secrets are never touched.
	s := Open("TopFragStats-test-"+strconv.FormatInt(time.Now().UnixNano(), 36), t.TempDir())
	if s.InFile() {
		t.Skip("no OS secure storage here")
	}
	exercise(t, s)
}

func TestFileFallback(t *testing.T) {
	dir := t.TempDir()
	s := &Store{service: "unused", file: filepath.Join(dir, "secrets.json")}
	exercise(t, s)
	s.Set(SteamAPIKey, "x")
	info, err := os.Stat(s.file)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("file mode %v, want 0600", info.Mode().Perm())
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("leftover temporary files: %v", entries)
	}
}

// Last in this file: the fake OS storage stays for the tests after it.
func TestSecretsFromTheOldName(t *testing.T) {
	keyring.MockInit()
	keyring.Set("TFParser", SteamAPIKey, "key")
	keyring.Set("TFParser", RefreshToken, "old login")
	s := OpenDefault(t.TempDir())
	if v, err := s.Get(SteamAPIKey); err != nil || v != "key" {
		t.Fatalf("old key: %q, %v", v, err)
	}
	if v, _ := keyring.Get("TopFrag Stats", SteamAPIKey); v != "key" {
		t.Errorf("not copied: %q", v)
	}
	// A newer one wins over the old name's.
	s.Set(RefreshToken, "new login")
	if v, _ := s.Get(RefreshToken); v != "new login" {
		t.Errorf("login = %q", v)
	}
	// Deleted is deleted under both names.
	for _, name := range []string{SteamAPIKey, RefreshToken} {
		if err := s.Delete(name); err != nil {
			t.Fatal(err)
		}
		if v, err := s.Get(name); err != nil || v != "" {
			t.Errorf("%s came back: %q, %v", name, v, err)
		}
	}
}
