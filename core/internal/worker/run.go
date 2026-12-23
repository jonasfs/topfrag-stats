package worker

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"google.golang.org/protobuf/encoding/protodelim"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	"topfrag.org/tfparser/core/internal/stacks"
)

// Options configure how a worker is run. The zero value of each field means its default.
type Options struct {
	// Path of the tfparser-worker binary.
	Worker string
	// A worker that makes no progress for this long is stuck: 60 s. Time the PC was suspended and
	// time the worker wanted the CPU but didn't get it aren't counted.
	StallTimeout time.Duration
	// How often the worker is checked: 1 s.
	CheckInterval time.Duration
	// A worker reporting more memory than this is killed: 1 GiB. Normal peaks are 140–240 MB.
	MemoryCap int64
	// GOMEMLIMIT for the worker: Go collects garbage harder near it instead of growing.
	MemoryLimit string
	// Called with each progress report.
	OnProgress func(*parsev1.Progress)
}

func (o Options) withDefaults() Options {
	if o.StallTimeout == 0 {
		o.StallTimeout = 60 * time.Second
	}
	if o.CheckInterval == 0 {
		o.CheckInterval = time.Second
	}
	if o.MemoryCap == 0 {
		o.MemoryCap = 1 << 30
	}
	if o.MemoryLimit == "" {
		o.MemoryLimit = "512MiB"
	}
	return o
}

// Attempt is one run of a worker on one demo: a result, a failure the worker reported, or a crash.
type Attempt struct {
	Result  *parsev1.ParseResult
	Failure *parsev1.Failure
	Crash   *Crash
}

// CrashReason says how a worker ended without a result or failure.
type CrashReason int

const (
	// The process exited by itself, or was killed by someone else (the OS, antivirus, the user).
	CrashExited CrashReason = iota + 1
	// No progress for StallTimeout while using the CPU: the parser is stuck in a loop.
	CrashStalled
	// No progress and almost no CPU: it's waiting on the file (a slow or disconnected drive).
	CrashStalledReading
	// Over MemoryCap.
	CrashOverMemory
	// The daemon stopped it (shutting down): not the demo's fault.
	CrashCancelled
)

type Crash struct {
	Reason CrashReason
	// Exit code, or the signal that killed it ("killed"); both empty when we killed it.
	ExitCode int
	Signal   string
	// The beginning of standard error: where Go writes a crash's message and stacks.
	Stderr string
	// Go's own crash output: a panic or fatal error with stacks, and which code it points at.
	GoCrash     bool
	OutOfMemory bool
	Origin      parsev1.FailureOrigin
	// The last progress report, and the most ticks parsed between two reports, to compare where
	// two attempts stopped.
	Last          *parsev1.Progress
	TicksPerCheck int32
}

// stderrMax is how much of standard error is kept. The crashing goroutine is printed first.
const stderrMax = 64 << 10

type headWriter struct {
	mu  sync.Mutex
	buf []byte
}

func (w *headWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if room := stderrMax - len(w.buf); room > 0 {
		w.buf = append(w.buf, p[:min(len(p), room)]...)
	}
	return len(p), nil
}

func (w *headWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.buf)
}

// Run parses one demo in a new worker process and returns what came of it. It returns early with
// a CrashCancelled attempt when ctx is cancelled.
func (o Options) Run(ctx context.Context, path string) (Attempt, error) {
	o = o.withDefaults()
	cmd := exec.Command(o.Worker, path)
	cmd.Env = append(os.Environ(), "GOMEMLIMIT="+o.MemoryLimit)
	stderr := &headWriter{}
	cmd.Stderr = stderr
	prepare(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Attempt{}, err
	}
	if err := cmd.Start(); err != nil {
		return Attempt{}, fmt.Errorf("starting worker: %w", err)
	}
	lowerPriority(cmd) // best effort

	msgs := make(chan *parsev1.WorkerMessage)
	go func() {
		defer close(msgs)
		r := bufio.NewReader(stdout)
		for {
			m := &parsev1.WorkerMessage{}
			if err := (protodelim.UnmarshalOptions{MaxSize: -1}).UnmarshalFrom(r, m); err != nil {
				io.Copy(io.Discard, r) // a partial message: let the process finish
				return
			}
			msgs <- m
		}
	}()

	var (
		final    *parsev1.WorkerMessage
		killed   CrashReason
		last     = &parsev1.Progress{}
		perCheck int32
		w        = watch{interval: o.CheckInterval, lastCheck: time.Now()}
	)
	kill := func(reason CrashReason) {
		if killed == 0 {
			killed = reason
			cmd.Process.Kill()
		}
	}
	ticker := time.NewTicker(o.CheckInterval)
	defer ticker.Stop()
loop:
	for {
		select {
		case m, ok := <-msgs:
			if !ok {
				break loop
			}
			switch {
			case m.GetProgress() != nil:
				p := m.GetProgress()
				if p.GetTick() != last.GetTick() || p.GetBytesRead() != last.GetBytesRead() {
					w.progressed()
				}
				perCheck = max(perCheck, p.GetTick()-last.GetTick())
				last = p
				if p.GetMemory() > o.MemoryCap {
					kill(CrashOverMemory)
				}
				if o.OnProgress != nil {
					o.OnProgress(p)
				}
			default:
				final = m
			}
		case now := <-ticker.C:
			st, err := readProc(cmd.Process.Pid)
			if err != nil {
				st = procState{cpu: w.lastCPU, runnable: false} // exiting: count the time
			}
			if w.check(now, st) >= o.StallTimeout {
				if w.stallCPU > o.StallTimeout/10 {
					kill(CrashStalled)
				} else {
					kill(CrashStalledReading)
				}
			}
		case <-ctx.Done():
			kill(CrashCancelled)
		}
	}
	waitErr := cmd.Wait()

	if final != nil && killed == 0 {
		return Attempt{Result: final.GetResult(), Failure: final.GetFailure()}, nil
	}
	c := &Crash{Reason: killed, Stderr: stderr.String(), Last: last, TicksPerCheck: perCheck}
	if killed == 0 {
		c.Reason = CrashExited
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
				c.Signal = ws.Signal().String()
			} else {
				c.ExitCode = exitErr.ExitCode()
			}
		}
		readCrash(c)
	}
	return Attempt{Crash: c}, nil
}

// readCrash reads Go's crash output: "panic: ..." or "fatal error: ..." followed by stacks.
func readCrash(c *Crash) {
	s := c.Stderr
	c.GoCrash = strings.Contains(s, "goroutine ") &&
		(strings.HasPrefix(s, "panic: ") || strings.Contains(s, "\npanic: ") || strings.Contains(s, "fatal error: "))
	c.OutOfMemory = strings.Contains(s, "fatal error: runtime: out of memory")
	if c.GoCrash {
		c.Origin = stacks.Origin(s)
	}
}

// watch measures how long a worker has made no progress, counting only time it could have used:
// not while the PC was suspended or the daemon itself wasn't scheduled (a long gap between checks),
// and not while the worker was ready to run but got almost no CPU (a busy PC, low priority).
type watch struct {
	interval  time.Duration
	lastCheck time.Time
	lastCPU   time.Duration
	stalled   time.Duration
	stallCPU  time.Duration // CPU used while stalled
}

func (w *watch) progressed() { w.stalled, w.stallCPU = 0, 0 }

// check records one check and returns how long the worker has been stalled.
func (w *watch) check(now time.Time, st procState) time.Duration {
	gap := now.Sub(w.lastCheck)
	w.lastCheck = now
	counted := min(gap, 2*w.interval)
	used := max(0, st.cpu-w.lastCPU)
	w.lastCPU = st.cpu
	if !(st.runnable && used < counted/20) {
		w.stalled += counted
	}
	w.stallCPU += used
	return w.stalled
}
