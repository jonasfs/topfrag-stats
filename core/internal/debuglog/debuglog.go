// Package debuglog keeps TopFragStats-debug.log in the data folder: every error from any part of the
// app, added as it happens, for users to send when something goes wrong. Nothing is sent
// automatically. Repeats of an error collapse into a count, the file stays under MaxSize (oldest
// entries dropped), and secrets are filtered out before anything is written.
package debuglog

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// FileName is the file users send; entries are kept as JSON next to it, to survive restarts.
const (
	FileName  = "TopFragStats-debug.log"
	stateName = "TopFragStats-debug.json"
	// CrashName is where a crash's output lands: the daemon's (Go's crash output) and the UI's (its
	// panic hook). They're added to the log at the next start, or within a minute.
	CrashName = "TopFragStats-crash.txt"
	MaxSize   = 5 << 20
	maxStack  = 32 << 10
	writeWait = 2 * time.Second
)

// Info is for information that isn't an error: it goes to the console (the service log when the
// app started the daemon) and never into the debug file, unlike the log package's lines.
var Info = log.New(os.Stderr, "", log.LstdFlags)

// Entry is one error, with how often and when it happened.
type Entry struct {
	Component string    `json:"component"`
	Doing     string    `json:"doing,omitempty"`
	Message   string    `json:"message"`
	Details   string    `json:"details,omitempty"`
	First     time.Time `json:"first"`
	Last      time.Time `json:"last"`
	Count     int       `json:"count"`
	Version   string    `json:"version,omitempty"`
}

// Log is the debug file. A nil *Log ignores everything.
type Log struct {
	dir    string
	header func() string

	mu      sync.Mutex
	entries map[string]*Entry
	timer   *time.Timer
}

// Default is the daemon's log, set at start; Report and Reportf use it.
var Default *Log

// Open loads the entries kept in dir and returns the log; header gives the system details written
// at the top of the file.
func Open(dir string, header func() string) *Log {
	// Files from 0.9.1 and before, when the app was called TFParser, go on under the new names.
	for _, name := range []string{FileName, stateName, CrashName} {
		old := filepath.Join(dir, strings.Replace(name, "TopFragStats", "TFParser", 1))
		if _, err := os.Stat(filepath.Join(dir, name)); os.IsNotExist(err) {
			os.Rename(old, filepath.Join(dir, name))
		}
	}
	l := &Log{dir: dir, header: header, entries: map[string]*Entry{}}
	if data, err := os.ReadFile(filepath.Join(dir, stateName)); err == nil {
		var list []*Entry
		if json.Unmarshal(data, &list) == nil {
			for _, e := range list {
				l.entries[key(e.Component, e.Doing, e.Message)] = e
			}
		}
	}
	return l
}

// Path is the debug file's full path.
func (l *Log) Path() string {
	if l == nil {
		return ""
	}
	return filepath.Join(l.dir, FileName)
}

var digits = regexp.MustCompile(`\d+`)

// key groups repeats of an error: numbers (match IDs, ticks, sizes) don't make it a new one.
func key(component, doing, message string) string {
	return component + "\x00" + digits.ReplaceAllString(doing, "#") + "\x00" + digits.ReplaceAllString(message, "#")
}

// Report adds an error. component is the part of the app ("daemon", "parser", "downloads",
// "steam", "window", …), doing what it was doing, details a stack trace or other context.
func (l *Log) Report(component, doing, message, details, version string) {
	if l == nil || message == "" {
		return
	}
	doing, message, details = Redact(doing), Redact(message), Redact(details)
	if len(details) > maxStack {
		details = details[:maxStack] + "\n…"
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	k := key(component, doing, message)
	if e, ok := l.entries[k]; ok {
		e.Count++
		e.Last = now
		e.Doing, e.Message = doing, message // the latest numbers
		if details != "" {
			e.Details = details
		}
		if version != "" {
			e.Version = version
		}
	} else {
		l.entries[k] = &Entry{Component: component, Doing: doing, Message: message, Details: details, First: now, Last: now, Count: 1, Version: version}
	}
	if l.timer == nil {
		l.timer = time.AfterFunc(writeWait, l.Flush)
	}
}

// Report adds an error to the daemon's log.
func Report(component, doing string, err error, details string) {
	if err != nil {
		Default.Report(component, doing, err.Error(), details, "")
	}
}

// Flush writes the file now (it's otherwise written a moment after an error).
func (l *Log) Flush() {
	if l == nil {
		return
	}
	l.mu.Lock()
	l.timer = nil
	list := make([]*Entry, 0, len(l.entries))
	for _, e := range l.entries {
		list = append(list, e)
	}
	l.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].Last.After(list[j].Last) })

	// Newest first, dropping the oldest until the file fits.
	head := l.header()
	var b strings.Builder
	kept := list[:0]
	size := len(head)
	for _, e := range list {
		s := render(e)
		if size+len(s) > MaxSize {
			break
		}
		size += len(s)
		kept = append(kept, e)
	}
	b.WriteString(head)
	if len(kept) == 0 {
		b.WriteString("No errors so far.\n")
	}
	for _, e := range kept {
		b.WriteString(render(e))
	}
	writeAtomic(filepath.Join(l.dir, FileName), []byte(b.String()))
	if data, err := json.Marshal(kept); err == nil {
		writeAtomic(filepath.Join(l.dir, stateName), data)
	}
	l.mu.Lock()
	if len(kept) < len(list) { // forget what no longer fits
		l.entries = map[string]*Entry{}
		for _, e := range kept {
			l.entries[key(e.Component, e.Doing, e.Message)] = e
		}
	}
	l.mu.Unlock()
}

func render(e *Entry) string {
	var b strings.Builder
	when := e.Last.Format("2006-01-02 15:04:05")
	if e.Count > 1 {
		when += fmt.Sprintf(" (%d times since %s)", e.Count, e.First.Format("2006-01-02 15:04:05"))
	}
	fmt.Fprintf(&b, "=== %s · %s\n", when, e.Component)
	if e.Version != "" {
		fmt.Fprintf(&b, "version: %s\n", e.Version)
	}
	if e.Doing != "" {
		fmt.Fprintf(&b, "while: %s\n", e.Doing)
	}
	fmt.Fprintf(&b, "error: %s\n", e.Message)
	if e.Details != "" {
		fmt.Fprintf(&b, "%s\n", strings.TrimRight(e.Details, "\n"))
	}
	b.WriteString("\n")
	return b.String()
}

func writeAtomic(path string, data []byte) {
	tmp := path + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		os.Rename(tmp, path)
	}
}

// FoldCrashes adds crash output left in the data folder (a crashed daemon or UI) and removes it.
func (l *Log) FoldCrashes() {
	if l == nil {
		return
	}
	path := filepath.Join(l.dir, CrashName)
	data, err := os.ReadFile(path)
	if err != nil || len(strings.TrimSpace(string(data))) == 0 {
		return
	}
	text := string(data)
	first, rest, _ := strings.Cut(strings.TrimSpace(text), "\n")
	l.Report("crash", "", first, rest, "")
	os.Remove(path)
}

// Writer captures log lines ("component: message") as errors, for code that logs with the log
// package.
func (l *Log) Writer(version func() string) *lineWriter {
	return &lineWriter{l: l, version: version}
}

type lineWriter struct {
	l       *Log
	version func() string
}

var logPrefix = regexp.MustCompile(`^\d{4}/\d\d/\d\d \d\d:\d\d:\d\d `)

func (w *lineWriter) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimRight(string(p), "\n"), "\n") {
		line = logPrefix.ReplaceAllString(line, "")
		component, msg, ok := strings.Cut(line, ": ")
		if !ok || strings.Contains(component, " ") {
			component, msg = "daemon", line
		}
		w.l.Report(component, "", msg, "", w.version())
	}
	return len(p), nil
}

// Secrets never belong in the file; the code doesn't log them, and this catches mistakes:
// Steam Web API keys, game authentication codes, JWTs (Steam's refresh tokens) and key=… query
// values.
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\b[0-9A-Fa-f]{32}\b`),
	regexp.MustCompile(`\b[A-Za-z0-9]{4}-[A-Za-z0-9]{5}-[A-Za-z0-9]{4}\b`),
	regexp.MustCompile(`eyJ[A-Za-z0-9_\-]*\.[A-Za-z0-9_\-]*\.?[A-Za-z0-9_\-]*`),
	regexp.MustCompile(`(?i)((?:key|token|password|code)=)[^&\s"]+`),
}

// Redact removes anything shaped like a secret.
func Redact(s string) string {
	for i, re := range secretPatterns {
		if i == len(secretPatterns)-1 {
			s = re.ReplaceAllString(s, "${1}[removed]")
		} else {
			s = re.ReplaceAllString(s, "[removed]")
		}
	}
	return s
}
