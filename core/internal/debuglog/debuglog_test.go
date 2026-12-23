package debuglog

import (
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLog(t *testing.T) {
	dir := t.TempDir()
	l := Open(dir, func() string { return "TopFrag Stats debug file\n\n" })
	l.Report("downloads", "fetching match 66", "unexpected EOF", "", "dev")
	l.Report("downloads", "fetching match 67", "unexpected EOF", "", "dev") // a repeat: numbers don't count
	l.Report("steam", "", "key ABCDEF0123456789ABCDEF0123456789 refused, code AAAA-BBBBB-CCCC, token eyJhbGc.eyJzdWIi.sig, url ?key=secret&x=1", "", "")
	l.Flush()
	data, err := os.ReadFile(filepath.Join(dir, FileName))
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{"TopFrag Stats debug file", "· downloads", "2 times since", "while: fetching match 67", "· steam"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	for _, secret := range []string{"ABCDEF0123456789", "AAAA-BBBBB", "eyJhbGc", "key=secret"} {
		if strings.Contains(s, secret) {
			t.Errorf("secret %q in the file:\n%s", secret, s)
		}
	}

	// Entries survive a restart; log lines and crash output are captured.
	l = Open(dir, func() string { return "" })
	logger := log.New(l.Writer(func() string { return "dev" }), "", log.LstdFlags)
	logger.Printf("import: scanning %s: %v", `D:\demos`, errors.New("access denied"))
	os.WriteFile(filepath.Join(dir, CrashName), []byte("panic: boom\n\ngoroutine 1 [running]:\nmain.main()\n"), 0o600)
	l.FoldCrashes()
	l.Flush()
	data, _ = os.ReadFile(filepath.Join(dir, FileName))
	s = string(data)
	for _, want := range []string{"2 times since", "· import", "access denied", "· crash", "error: panic: boom", "goroutine 1"} {
		if !strings.Contains(s, want) {
			t.Errorf("after restart, missing %q in:\n%s", want, s)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, CrashName)); err == nil {
		t.Error("crash output not removed after folding it in")
	}
	var nilLog *Log
	nilLog.Report("x", "", "y", "", "") // a nil log ignores everything
}
