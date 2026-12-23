package worker

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"google.golang.org/protobuf/encoding/protodelim"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// rosterTimeout is the longest one demo may take in the quick scan: they take well under a second.
const rosterTimeout = 30 * time.Second

// Rosters runs one worker in roster mode ('s quick scan) over paths, calling each with every
// demo's roster as it arrives. It returns how many demos were answered: fewer than len(paths) means
// the worker crashed or hung on paths[answered] (or ctx ended), and the caller decides what to do
// with that demo and the rest.
func (o Options) Rosters(ctx context.Context, paths []string, each func(*parsev1.Roster)) (answered int, err error) {
	o = o.withDefaults()
	cmd := exec.Command(o.Worker, "-roster")
	cmd.Env = append(os.Environ(), "GOMEMLIMIT="+o.MemoryLimit)
	prepare(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("starting worker: %w", err)
	}
	lowerPriority(cmd)
	go func() {
		w := bufio.NewWriter(stdin)
		for _, p := range paths {
			fmt.Fprintln(w, p)
		}
		w.Flush()
		stdin.Close()
	}()

	msgs := make(chan *parsev1.Roster)
	go func() {
		defer close(msgs)
		r := bufio.NewReader(stdout)
		for {
			m := &parsev1.Roster{}
			if err := (protodelim.UnmarshalOptions{MaxSize: 1 << 20}).UnmarshalFrom(r, m); err != nil {
				return
			}
			msgs <- m
		}
	}()

	timer := time.NewTimer(rosterTimeout)
	defer timer.Stop()
loop:
	for answered < len(paths) {
		select {
		case m, ok := <-msgs:
			if !ok {
				break loop
			}
			each(m)
			answered++
			timer.Reset(rosterTimeout)
		case <-timer.C:
			break loop
		case <-ctx.Done():
			break loop
		}
	}
	cmd.Process.Kill() // finished, crashed or stuck: it has nothing more to say
	for range msgs {
	}
	cmd.Wait()
	return answered, nil
}

// Libraries asks the worker which parser library versions it's built with.
func (o Options) Libraries(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, o.Worker, "-libraries")
	prepare(cmd)
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// movementTimeout is the longest reading a demo's speed traces may take: a normal parse takes
// 5–10 s.
const movementTimeout = 3 * time.Minute

// Movement runs a worker in movement mode: everyone's speed through each round of the demo at path,
// for the round movement chart.
func (o Options) Movement(ctx context.Context, path string) (*parsev1.Movement, error) {
	o = o.withDefaults()
	ctx, cancel := context.WithTimeout(ctx, movementTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, o.Worker, "-movement", path)
	cmd.Env = append(os.Environ(), "GOMEMLIMIT="+o.MemoryLimit)
	prepare(cmd)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("reading speeds: %w", ctx.Err())
		}
		return nil, fmt.Errorf("reading speeds: %v: %s", err, firstLines(stderr.String()))
	}
	m := &parsev1.Movement{}
	if err := (protodelim.UnmarshalOptions{MaxSize: 256 << 20}).UnmarshalFrom(bufio.NewReader(bytes.NewReader(out)), m); err != nil {
		return nil, fmt.Errorf("reading speeds: %w", err)
	}
	return m, nil
}

// firstLines is the start of a crashed worker's error output.
func firstLines(s string) string {
	if len(s) > 500 {
		s = s[:500]
	}
	return strings.TrimSpace(s)
}
