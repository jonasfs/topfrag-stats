// Package download runs the downloader: the C# child process that logs into Steam and asks
// the Game Coordinator for demo links. The daemon sends one command and reads events back; secrets
// travel only through the pipes.
package download

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"

	"google.golang.org/protobuf/encoding/protodelim"

	downloadv1 "topfrag.org/tfparser/core/gen/tfparser/download/v1"
)

// Runner starts the downloader binary.
type Runner struct {
	Binary string
}

// ErrNoResult means the downloader exited without reporting a result or failure.
var ErrNoResult = errors.New("the downloader stopped without an answer")

// Run sends cmd and calls onEvent for each event until the downloader exits. Cancelling ctx kills
// it (e.g. a QR login the user abandoned).
func (r Runner) Run(ctx context.Context, cmd *downloadv1.Command, onEvent func(*downloadv1.Event)) error {
	c := exec.CommandContext(ctx, r.Binary)
	stdin, err := c.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	stderr := &tail{}
	c.Stderr = stderr
	if err := c.Start(); err != nil {
		return fmt.Errorf("starting the downloader: %w", err)
	}
	_, werr := protodelim.MarshalTo(stdin, cmd)
	stdin.Close()

	events := 0
	rd := bufio.NewReader(stdout)
	for {
		ev := &downloadv1.Event{}
		if err := (protodelim.UnmarshalOptions{MaxSize: 16 << 20}).UnmarshalFrom(rd, ev); err != nil {
			if !errors.Is(err, io.EOF) {
				io.Copy(io.Discard, rd)
			}
			break
		}
		events++
		onEvent(ev)
	}
	waitErr := c.Wait()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case werr != nil:
		return fmt.Errorf("sending the command: %w (%s)", werr, stderr.String())
	case events == 0:
		return fmt.Errorf("%w: %v %s", ErrNoResult, waitErr, stderr.String())
	}
	return nil
}

// tail keeps the end of the downloader's log for error messages.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 8<<10 {
		t.buf = t.buf[len(t.buf)-8<<10:]
	}
	return len(p), nil
}

func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.buf))
}
