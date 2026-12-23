package worker

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protodelim"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// The test binary doubles as a fake worker: with TFPARSER_FAKE_WORKER set, it behaves as that
// mode says instead of running tests.
func TestMain(m *testing.M) {
	if mode := os.Getenv("TFPARSER_FAKE_WORKER"); mode != "" {
		fakeWorker(mode)
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func fakeWorker(mode string) {
	if strings.HasPrefix(mode, "roster") {
		fakeRoster(mode)
		return
	}
	out := bufio.NewWriter(os.Stdout)
	send := func(m *parsev1.WorkerMessage) {
		protodelim.MarshalTo(out, m)
		out.Flush()
	}
	progress := func(tick int32, memory int64) {
		send(&parsev1.WorkerMessage{Message: &parsev1.WorkerMessage_Progress{Progress: &parsev1.Progress{
			Tick: tick, BytesRead: int64(tick) * 100, Memory: memory,
		}}})
	}
	for tick := int32(1000); tick <= 3000; tick += 1000 {
		progress(tick, 100<<20)
		time.Sleep(5 * time.Millisecond)
	}
	switch mode {
	case "result":
		send(&parsev1.WorkerMessage{Message: &parsev1.WorkerMessage_Result{Result: &parsev1.ParseResult{Map: "de_nuke"}}})
	case "slow": // a result after a while, to test limits
		time.Sleep(150 * time.Millisecond)
		send(&parsev1.WorkerMessage{Message: &parsev1.WorkerMessage_Result{Result: &parsev1.ParseResult{Map: "de_nuke"}}})
	case "unreadable":
		send(&parsev1.WorkerMessage{Message: &parsev1.WorkerMessage_Failure{Failure: &parsev1.Failure{
			Kind: parsev1.FailureKind_FAILURE_KIND_UNREADABLE, Message: "input/output error",
		}}})
	case "panic":
		fakeBug()
	case "busy": // stuck in a loop: progress stops, CPU keeps going
		for {
		}
	case "blocked": // stuck reading a file: no progress, no CPU
		time.Sleep(time.Hour)
	case "memory":
		progress(3500, 2<<30)
		time.Sleep(time.Hour)
	case "killed": // as the OS's out-of-memory killer or antivirus would
		self, _ := os.FindProcess(os.Getpid())
		self.Kill()
	case "exit":
		os.Exit(3)
	}
}

func fakeBug() {
	var m map[string]int
	m["x"]++
}

func runFake(t *testing.T, mode string) Attempt {
	t.Helper()
	t.Setenv("TFPARSER_FAKE_WORKER", mode)
	// Short enough for the stall tests, long enough for a slow start (race detector builds).
	stall := 10 * time.Second
	if mode == "busy" || mode == "blocked" {
		stall = 500 * time.Millisecond
	}
	o := Options{Worker: os.Args[0], StallTimeout: stall, CheckInterval: 20 * time.Millisecond}
	a, err := o.Run(context.Background(), "demo.dem")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestRun(t *testing.T) {
	if a := runFake(t, "result"); a.Result.GetMap() != "de_nuke" {
		t.Errorf("result: %+v", a)
	}
	if a := runFake(t, "unreadable"); a.Failure.GetKind() != parsev1.FailureKind_FAILURE_KIND_UNREADABLE {
		t.Errorf("failure: %+v", a)
	}

	a := runFake(t, "panic")
	if c := a.Crash; c == nil || c.Reason != CrashExited || !c.GoCrash || c.Origin != parsev1.FailureOrigin_FAILURE_ORIGIN_TFPARSER ||
		c.ExitCode != 2 || c.Last.GetTick() != 3000 || c.TicksPerCheck != 1000 {
		t.Errorf("panic: %+v", a.Crash)
	}
	if c := runFake(t, "busy").Crash; c == nil || c.Reason != CrashStalled {
		t.Errorf("busy loop: %+v", c)
	}
	if c := runFake(t, "blocked").Crash; c == nil || c.Reason != CrashStalledReading {
		t.Errorf("blocked: %+v", c)
	}
	if c := runFake(t, "memory").Crash; c == nil || c.Reason != CrashOverMemory {
		t.Errorf("memory: %+v", c)
	}
	if runtime.GOOS == "linux" {
		if c := runFake(t, "killed").Crash; c == nil || c.Reason != CrashExited || c.Signal != "killed" || c.GoCrash {
			t.Errorf("killed: %+v", c)
		}
	}
	if c := runFake(t, "exit").Crash; c == nil || c.Reason != CrashExited || c.ExitCode != 3 || c.GoCrash {
		t.Errorf("exit: %+v", c)
	}
}

// TestRealWorker runs the real tfparser-worker, when built: TFPARSER_WORKER is its path.
func TestRealWorker(t *testing.T) {
	worker, demos := os.Getenv("TFPARSER_WORKER"), os.Getenv("TFPARSER_TEST_DEMOS")
	paths, _ := filepath.Glob(filepath.Join(demos, "*.dem"))
	if worker == "" || len(paths) == 0 {
		t.Skip("TFPARSER_WORKER or TFPARSER_TEST_DEMOS not set")
	}
	progress := 0
	o := Options{Worker: worker, OnProgress: func(*parsev1.Progress) { progress++ }}
	a, err := o.Run(context.Background(), paths[len(paths)-1])
	if err != nil || a.Result == nil || progress == 0 {
		t.Fatalf("got %+v, %v after %d progress reports", a, err, progress)
	}
	a, err = o.Run(context.Background(), filepath.Join(t.TempDir(), "missing.dem"))
	if err != nil || Judge(nil, a).Action != WaitForFile {
		t.Errorf("missing file: %+v, %v", a, err)
	}
}

func TestRunCancelled(t *testing.T) {
	t.Setenv("TFPARSER_FAKE_WORKER", "blocked")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	o := Options{Worker: os.Args[0], CheckInterval: 20 * time.Millisecond}
	a, err := o.Run(ctx, "demo.dem")
	if err != nil || a.Crash.GetReason() != CrashCancelled {
		t.Errorf("got %+v, %v; want cancelled", a.Crash, err)
	}
}

func (c *Crash) GetReason() CrashReason {
	if c == nil {
		return 0
	}
	return c.Reason
}

func TestWatch(t *testing.T) {
	start := time.Now()
	w := watch{interval: time.Second, lastCheck: start}
	at := func(d time.Duration) time.Time { return start.Add(d) }

	w.check(at(time.Second), procState{cpu: time.Second, runnable: true}) // busy, no progress
	if w.stalled != time.Second {
		t.Errorf("busy: stalled %v, want 1s", w.stalled)
	}
	// The PC slept for an hour between two checks: at most two intervals count.
	w.check(at(time.Hour), procState{cpu: 2 * time.Second, runnable: true})
	if w.stalled != 3*time.Second {
		t.Errorf("after sleep: stalled %v, want 3s", w.stalled)
	}
	// Ready to run but starved of CPU: doesn't count.
	w.check(at(time.Hour+time.Second), procState{cpu: 2*time.Second + time.Millisecond, runnable: true})
	if w.stalled != 3*time.Second {
		t.Errorf("starved: stalled %v, want 3s", w.stalled)
	}
	// Waiting on the disk: counts, with no CPU.
	w.check(at(time.Hour+2*time.Second), procState{cpu: 2*time.Second + time.Millisecond, runnable: false})
	if w.stalled != 4*time.Second {
		t.Errorf("waiting on disk: stalled %v, want 4s", w.stalled)
	}
	w.progressed()
	if w.stalled != 0 || w.stallCPU != 0 {
		t.Errorf("progress didn't reset the stall: %+v", w)
	}
}
