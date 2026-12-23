package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protodelim"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// messages runs the worker on path and decodes everything it wrote.
func messages(t *testing.T, path string, interval time.Duration) []*parsev1.WorkerMessage {
	t.Helper()
	var buf bytes.Buffer
	if err := run(path, &buf, interval); err != nil {
		t.Fatal(err)
	}
	var out []*parsev1.WorkerMessage
	r := bufio.NewReader(&buf)
	for {
		m := &parsev1.WorkerMessage{}
		if err := (protodelim.UnmarshalOptions{MaxSize: -1}).UnmarshalFrom(r, m); errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
}

func TestWorkerFailure(t *testing.T) {
	msgs := messages(t, filepath.Join(t.TempDir(), "missing.dem"), time.Hour)
	if len(msgs) != 1 || msgs[0].GetFailure().GetKind() != parsev1.FailureKind_FAILURE_KIND_UNREADABLE {
		t.Fatalf("got %v, want one unreadable failure", msgs)
	}
}

func TestWorkerProgress(t *testing.T) {
	dir := os.Getenv("TFPARSER_TEST_DEMOS")
	if dir == "" {
		t.Skip("TFPARSER_TEST_DEMOS not set")
	}
	demos, _ := filepath.Glob(filepath.Join(dir, "*.dem"))
	if len(demos) == 0 {
		t.Skip("no demos")
	}
	path := demos[len(demos)-1]
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	msgs := messages(t, path, 20*time.Millisecond)
	last := msgs[len(msgs)-1]
	if last.GetResult() == nil {
		t.Fatalf("last message = %v, want a result", last)
	}
	var tick int32
	var read int64
	progress := 0
	for _, m := range msgs[:len(msgs)-1] {
		p := m.GetProgress()
		if p == nil {
			t.Fatalf("%v before the result, want only progress", m)
		}
		if p.GetTick() < tick || p.GetBytesRead() < read || p.GetMemory() <= 0 || p.GetBytesRead() > info.Size() {
			t.Errorf("progress went from tick %d, %d bytes to %v (file: %d bytes)", tick, read, p, info.Size())
		}
		tick, read = p.GetTick(), p.GetBytesRead()
		progress++
	}
	if progress < 5 || tick == 0 {
		t.Errorf("%d progress messages, last tick %d: want regular progress", progress, tick)
	}
}
