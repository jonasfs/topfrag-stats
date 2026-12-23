// Package autostart keeps TopFrag Stats' startup entry in step with the "Start at login" setting:
// the service manages it, not the installer, so the setting's toggle
// works and a moved install fixes its own path at the next start. Windows only for now: a value
// under the user's Run key. On Linux the entry isn't built yet.
package autostart

import (
	"errors"
	"strings"
)

// ValueName is the startup entry's name, as Windows shows it in Task Manager's Startup apps.
const ValueName = "TopFrag Stats"

// oldValueName is what it was up to 0.9.1: replaced by the new one.
const oldValueName = "TFParser"

// ErrUnsupported: this OS has no startup entry yet.
var ErrUnsupported = errors.New("start at login isn't available on this system yet")

// runKey is where the entry lives: the user's Run key on Windows, a fake in tests.
type runKey interface {
	get(name string) (string, bool, error)
	set(name, value string) error
	remove(name string) error
	// copyDisabled gives entry to what the user chose for entry from in Task Manager (turned off there).
	copyDisabled(from, to string) error
}

// Entry starts the service at login with the same setup as the running one.
type Entry struct {
	Exe  string   // what runs at sign-in (the app, which starts the service), absolute
	Args []string // e.g. --background, and --data-dir when it isn't the default
	key  runKey
}

// New is the entry for this OS; ok is false where there's none yet.
func New(exe string, args ...string) (e *Entry, ok bool) {
	k := systemKey()
	if k == nil {
		return nil, false
	}
	return &Entry{Exe: exe, Args: args, key: k}, true
}

// Command is the entry's command line, each part quoted as Windows expects.
func (e *Entry) Command() string {
	parts := []string{quote(e.Exe)}
	for _, a := range e.Args {
		parts = append(parts, quote(a))
	}
	return strings.Join(parts, " ")
}

// Apply makes the entry match the setting. On, it's written unless already current (the last
// service to start owns it). Off, it's removed only if it starts this binary: another install's
// entry (say, the real one while a test copy runs) is left alone.
func (e *Entry) Apply(on bool) error {
	cur, exists, err := e.key.get(ValueName)
	if err != nil {
		return err
	}
	want := e.Command()
	old, oldExists, err := e.key.get(oldValueName)
	if err != nil {
		return err
	}
	replaces := oldExists && e.ours(old)
	switch {
	case on && (!exists || cur != want):
		if replaces && !exists {
			if err := e.key.copyDisabled(oldValueName, ValueName); err != nil {
				return err
			}
		}
		err = e.key.set(ValueName, want)
	case !on && exists && e.ours(cur):
		err = e.key.remove(ValueName)
	}
	if err == nil && replaces { // only once the new one is there
		err = e.key.remove(oldValueName)
	}
	return err
}

// ours says whether a command line starts this entry's binary (paths compare case-insensitively,
// as on Windows).
func (e *Entry) ours(cmd string) bool {
	exe := quote(e.Exe)
	return len(cmd) >= len(exe) && strings.EqualFold(cmd[:len(exe)], exe) &&
		(len(cmd) == len(exe) || cmd[len(exe)] == ' ')
}

// quote wraps an argument in double quotes when it has spaces or quotes, with Windows' rules for
// backslashes before a quote.
func quote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			slashes++
		case '"':
			b.WriteString(strings.Repeat(`\`, slashes+1))
			slashes = 0
		default:
			slashes = 0
		}
		b.WriteByte(c)
	}
	b.WriteString(strings.Repeat(`\`, slashes))
	b.WriteByte('"')
	return b.String()
}
