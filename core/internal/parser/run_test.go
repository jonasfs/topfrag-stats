package parser

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"testing"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	"topfrag.org/tfparser/core/internal/stacks"
)

func TestRunClassifiesFiles(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	garbage := make([]byte, 4096)
	for i := range garbage {
		garbage[i] = byte(i * 7)
	}
	for _, tc := range []struct {
		name string
		path string
		want parsev1.FailureKind
	}{
		{"missing", filepath.Join(dir, "missing.dem"), parsev1.FailureKind_FAILURE_KIND_UNREADABLE},
		{"directory", dir, parsev1.FailureKind_FAILURE_KIND_UNREADABLE},
		{"empty", write("empty.dem", nil), parsev1.FailureKind_FAILURE_KIND_NOT_A_DEMO},
		{"tiny", write("tiny.dem", []byte("HL2")), parsev1.FailureKind_FAILURE_KIND_NOT_A_DEMO},
		{"text", write("notes.dem", garbage), parsev1.FailureKind_FAILURE_KIND_NOT_A_DEMO},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, failure := Run(tc.path, &Progress{})
			if res != nil || failure.GetKind() != tc.want {
				t.Errorf("got %v, %v; want %v", res != nil, failure, tc.want)
			}
		})
	}

	// A valid magic followed by garbage: any failure is fine, but Run must return one, not panic.
	for _, magic := range []string{"HL2DEMO\x00", "PBDEMS2\x00"} {
		path := write("bad.dem", append([]byte(magic), garbage...))
		if res, failure := Run(path, &Progress{}); failure == nil && res.GetWarning() == "" {
			t.Errorf("%q + garbage: parsed without a failure or warning", magic[:7])
		}
	}
}

// failingFile returns its data, then an I/O error, like a shared folder that disconnects.
type failingFile struct{ r io.Reader }

func (f *failingFile) Read(b []byte) (int, error) {
	n, err := f.r.Read(b)
	if err == io.EOF {
		return n, syscall.EIO
	}
	return n, err
}
func (f *failingFile) Close() error { return nil }

func TestRunReadErrorIsNotTruncation(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_DEMOS")
	demos, _ := filepath.Glob(filepath.Join(dir, "*.dem"))
	if len(demos) == 0 {
		t.Skip("TFPARSER_TEST_DEMOS not set")
	}
	defer func(orig func(string) (io.ReadCloser, error)) { openFile = orig }(openFile)
	for _, path := range []string{demos[0], demos[len(demos)-1]} { // the oldest CSGO and newest CS2
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		openFile = func(string) (io.ReadCloser, error) {
			return &failingFile{bytes.NewReader(data[:len(data)/2])}, nil
		}
		res, failure := Run(path, &Progress{})
		if res != nil || failure.GetKind() != parsev1.FailureKind_FAILURE_KIND_UNREADABLE {
			t.Errorf("%s, read error halfway: got result %v, failure %v; want unreadable", filepath.Base(path), res != nil, failure.GetKind())
		}
	}
}

// A demo cut off between two rounds is still partial.
func TestTruncatedIsPartial(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_DEMOS")
	demos, _ := filepath.Glob(filepath.Join(dir, "*.dem"))
	if len(demos) == 0 {
		t.Skip("TFPARSER_TEST_DEMOS not set")
	}
	defer func(orig func(string) (io.ReadCloser, error)) { openFile = orig }(openFile)
	for _, path := range []string{demos[0], demos[len(demos)-1]} {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		openFile = func(string) (io.ReadCloser, error) {
			return io.NopCloser(bytes.NewReader(data[:len(data)/2])), nil
		}
		res, failure := Run(path, &Progress{})
		if failure != nil || res.GetWarning() == "" || !res.GetPartial() {
			t.Errorf("%s cut in half: failure %v, warning %q, partial %v", filepath.Base(path), failure, res.GetWarning(), res.GetPartial())
		}
	}
}

func panicHere() (stack string) {
	defer func() {
		recover()
		stack = string(debug.Stack())
	}()
	var m map[string]int
	m["x"]++ // nil map: a typical bug
	return ""
}

func TestOrigin(t *testing.T) {
	if got := stacks.Origin(panicHere()); got != parsev1.FailureOrigin_FAILURE_ORIGIN_TFPARSER {
		t.Errorf("our panic: origin %v", got)
	}

	// A panic in demoinfocs, re-raised by a deferred function in our code: the innermost panic
	// counts.
	stack := `goroutine 1 [running]:
runtime/debug.Stack()
	/go/src/runtime/debug/stack.go:26 +0x5e
topfrag.org/tfparser/core/internal/parser.Run.func1()
	/src/core/internal/parser/run.go:46 +0x3a
panic({0x8a2b40?, 0xc0000a2000?})
	/go/src/runtime/panic.go:785 +0x132
topfrag.org/tfparser/core/internal/parser/csgo.Read.func1()
	/src/core/internal/parser/csgo/csgo.go:40 +0x25
panic({0x8a2b40?, 0xc0000a2000?})
	/go/src/runtime/panic.go:785 +0x132
github.com/markus-wa/demoinfocs-golang/v3/pkg/demoinfocs/sendtables.(*Entity).ApplyUpdate(...)
	/mod/github.com/markus-wa/demoinfocs-golang/v3@v3.3.0/pkg/demoinfocs/sendtables/entity.go:120 +0x8b
topfrag.org/tfparser/core/internal/parser/csgo.Read(...)
	/src/core/internal/parser/csgo/csgo.go:200 +0x1f
`
	if got := stacks.Origin(stack); got != parsev1.FailureOrigin_FAILURE_ORIGIN_DEMOINFOCS {
		t.Errorf("demoinfocs panic: origin %v", got)
	}
	// It's most likely a damaged file, not a bug of ours.
	if got := panicked("index out of range", stack); got.GetKind() != parsev1.FailureKind_FAILURE_KIND_CORRUPT || got.GetStack() == "" {
		t.Errorf("demoinfocs panic: %v", got)
	}

	// demoinfocs reports a panic in an event handler (our adapter code) as an error.
	err := fmt.Errorf("assignment to entry in nil map%s%s", stackMarker, panicHere())
	failure := classify(err)
	if failure.GetKind() != parsev1.FailureKind_FAILURE_KIND_PARSER_BUG || failure.GetOrigin() != parsev1.FailureOrigin_FAILURE_ORIGIN_TFPARSER ||
		failure.GetMessage() != "assignment to entry in nil map" || failure.GetStack() == "" {
		t.Errorf("handler panic: %v", failure)
	}
	if got := classify(errors.New("invalid entity class")).GetKind(); got != parsev1.FailureKind_FAILURE_KIND_CORRUPT {
		t.Errorf("plain demoinfocs error: kind %v", got)
	}
}
