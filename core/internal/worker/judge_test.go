package worker

import (
	"testing"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

func crash(reason CrashReason, tick int32, f func(*Crash)) *Attempt {
	c := &Crash{Reason: reason, Last: &parsev1.Progress{Tick: tick, Memory: 200 << 20}, TicksPerCheck: 500}
	if f != nil {
		f(c)
	}
	return &Attempt{Crash: c}
}

func TestJudge(t *testing.T) {
	ours := func(c *Crash) {
		c.GoCrash, c.Origin, c.Stderr = true, parsev1.FailureOrigin_FAILURE_ORIGIN_TFPARSER, "panic: assignment to entry in nil map\n\ngoroutine 1 [running]:\n"
	}
	theirs := func(c *Crash) { c.GoCrash, c.Origin = true, parsev1.FailureOrigin_FAILURE_ORIGIN_DEMOINFOCS }
	signal := func(c *Crash) { c.Signal = "killed" }
	oom := func(mem int64) func(*Crash) {
		return func(c *Crash) { c.GoCrash, c.OutOfMemory, c.Last.Memory = true, true, mem }
	}
	const (
		bug         = parsev1.FailureKind_FAILURE_KIND_PARSER_BUG
		corrupt     = parsev1.FailureKind_FAILURE_KIND_CORRUPT
		interrupted = parsev1.FailureKind_FAILURE_KIND_INTERRUPTED
	)

	for _, tc := range []struct {
		name      string
		prev, cur *Attempt
		action    Action
		kind      parsev1.FailureKind
	}{
		{"result", nil, &Attempt{Result: &parsev1.ParseResult{}}, Save, 0},
		{"clean failure is final", nil, &Attempt{Failure: &parsev1.Failure{Kind: corrupt}}, Fail, corrupt},
		{"unreadable waits", nil, &Attempt{Failure: &parsev1.Failure{Kind: parsev1.FailureKind_FAILURE_KIND_UNREADABLE}}, WaitForFile, 0},
		{"blocked reading waits", nil, crash(CrashStalledReading, 100, nil), WaitForFile, 0},
		{"cancelled is requeued", crash(CrashStalled, 100, nil), crash(CrashCancelled, 0, nil), Requeue, 0},
		{"first crash retries", nil, crash(CrashExited, 100, ours), Retry, 0},
		{"first stall retries", nil, crash(CrashStalled, 100, nil), Retry, 0},

		{"our panic twice", crash(CrashExited, 100, ours), crash(CrashExited, 9000, ours), Fail, bug},
		{"demoinfocs panic twice", crash(CrashExited, 100, theirs), crash(CrashExited, 100, theirs), Fail, corrupt},
		{"stalled at the same point", crash(CrashStalled, 10000, nil), crash(CrashStalled, 10300, nil), Fail, bug},
		{"stalled at different points", crash(CrashStalled, 10000, nil), crash(CrashStalled, 30000, nil), Fail, interrupted},
		{"exited at the same point", crash(CrashExited, 10000, nil), crash(CrashExited, 10200, nil), Fail, bug},
		{"killed at the same point is outside", crash(CrashExited, 10000, signal), crash(CrashExited, 10000, signal), Fail, interrupted},
		{"killed twice", crash(CrashExited, 100, signal), crash(CrashExited, 50000, signal), Fail, interrupted},
		{"over the memory cap twice", crash(CrashOverMemory, 100, nil), crash(CrashOverMemory, 900, nil), Fail, bug},
		{"out of memory, worker huge", crash(CrashExited, 100, oom(900<<20)), crash(CrashExited, 9000, oom(900<<20)), Fail, bug},
		{"out of memory, PC short", crash(CrashExited, 100, oom(200<<20)), crash(CrashExited, 9000, oom(200<<20)), Fail, interrupted},
		{"different crashes", crash(CrashStalled, 100, nil), crash(CrashExited, 9000, signal), Fail, interrupted},
	} {
		got := Judge(tc.prev, *tc.cur)
		if got.Action != tc.action || got.Kind != tc.kind {
			t.Errorf("%s: got %v %v (%q), want %v %v", tc.name, got.Action, got.Kind, got.Reason, tc.action, tc.kind)
		}
	}

	if got := Judge(crash(CrashExited, 1, ours), *crash(CrashExited, 2, ours)).Reason; got != "the parser crashed: panic: assignment to entry in nil map" {
		t.Errorf("reason = %q", got)
	}
}
