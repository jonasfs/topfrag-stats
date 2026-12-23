// Package secrets keeps the daemon's secrets: the Steam API key, the Game Coordinator
// login's refresh token and the game authentication codes. They go to the OS secure storage
// (Windows Credential Manager, Linux Secret Service), or, where there is none, to a file only the
// user can read. Never to the database: copying it must not leak them.
package secrets

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/zalando/go-keyring"
)

// Names of the secrets.
const (
	SteamAPIKey  = "steam_api_key"
	RefreshToken = "gc_refresh_token"
)

// AuthCode is the name of a linked account's game authentication code.
func AuthCode(steamID uint64) string { return "auth_code_" + strconv.FormatUint(steamID, 10) }

// Store holds secrets under a service name in the OS secure storage, or in a file.
type Store struct {
	service string
	old     string // an earlier service name, still read; "" for none
	file    string // set when the OS storage isn't available

	mu sync.Mutex
}

// probe is looked up to check that the OS storage answers; it's never written.
const probe = "availability_check"

// Open uses the OS secure storage under service if it answers, otherwise the file
// secrets.json in dataDir.
func Open(service, dataDir string) *Store {
	s := &Store{service: service}
	if _, err := keyring.Get(service, probe); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		s.file = filepath.Join(dataDir, "secrets.json")
	}
	return s
}

// OpenDefault opens the app's own secrets. The app was called TFParser up to 0.9.1: secrets saved then
// are copied to the new name when they're first read.
func OpenDefault(dataDir string) *Store {
	s := Open("TopFrag Stats", dataDir)
	s.old = "TFParser"
	return s
}

// InFileFor makes a Store that keeps its secrets in a file in dir, as the fallback does: for tests,
// which must never touch the user's real secrets.
func InFileFor(dir string) *Store {
	return &Store{service: "unused", file: filepath.Join(dir, "secrets.json")}
}

// InFile reports whether secrets go to the fallback file, for the settings page.
func (s *Store) InFile() bool { return s.file != "" }

// Get returns a secret, "" if it isn't set.
func (s *Store) Get(name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != "" {
		m, err := s.readFile()
		return m[name], err
	}
	v, err := keyring.Get(s.service, name)
	if errors.Is(err, keyring.ErrNotFound) && s.old != "" {
		if v, err = keyring.Get(s.old, name); err == nil {
			// If the copy fails, the old one is read again next time.
			_ = keyring.Set(s.service, name, v)
		}
	}
	if errors.Is(err, keyring.ErrNotFound) {
		return "", nil
	}
	return v, err
}

func (s *Store) Set(name, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != "" {
		m, err := s.readFile()
		if err != nil {
			return err
		}
		m[name] = value
		return s.writeFile(m)
	}
	return keyring.Set(s.service, name, value)
}

// Delete removes a secret; removing one that isn't set is fine.
func (s *Store) Delete(name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file != "" {
		m, err := s.readFile()
		if err != nil {
			return err
		}
		delete(m, name)
		return s.writeFile(m)
	}
	// The old name's first: with only the new one gone, it would come back.
	for _, service := range []string{s.old, s.service} {
		if service == "" {
			continue
		}
		if err := keyring.Delete(service, name); err != nil && !errors.Is(err, keyring.ErrNotFound) {
			return err
		}
	}
	return nil
}

func (s *Store) readFile() (map[string]string, error) {
	m := map[string]string{}
	data, err := os.ReadFile(s.file)
	if errors.Is(err, fs.ErrNotExist) {
		return m, nil
	} else if err != nil {
		return nil, err
	}
	return m, json.Unmarshal(data, &m)
}

// writeFile replaces the file atomically, readable and writable by the user only.
func (s *Store) writeFile(m map[string]string) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.file), ".secrets-*.tmp")
	if err != nil {
		return err
	}
	if err := tmp.Chmod(0o600); err != nil && !isWindows() {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	_, err = tmp.Write(data)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), s.file)
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
	return err
}
