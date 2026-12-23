package worker

import (
	"strings"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// Action is what the daemon does with a demo after an attempt.
type Action int

const (
	// Save the result.
	Save Action = iota + 1
	// Mark the demo failed, with Verdict.Kind.
	Fail
	// Try once more, at the end of the queue.
	Retry
	// The file couldn't be read: try again when it's reachable. Never a failure.
	WaitForFile
	// Not the demo's fault (the daemon stopped the worker): back in the queue, no attempt counted.
	Requeue
)

type Verdict struct {
	Action Action
	Kind   parsev1.FailureKind // for Fail
	// Why, for the failed list and the exported report.
	Reason string
}

// usualMemory is well above any normal worker peak (140–240 MB): a crash beyond it is our
// memory use, not a PC short on memory.
const usualMemory = 768 << 20

// Judge decides what an attempt means. prev is the demo's previous attempt when this one is a
// retry, nil otherwise. A clean failure is final right away, since the parser is deterministic.
// A crash or stall is retried once; a second one is a parser bug only with evidence that it's
// ours: a Go crash in our code, memory far above usual, or stopping at the same point twice. Any
// other repeat is outside the parser: interrupted.
func Judge(prev *Attempt, cur Attempt) Verdict {
	switch {
	case cur.Result != nil:
		return Verdict{Action: Save}
	case cur.Failure != nil:
		if cur.Failure.GetKind() == parsev1.FailureKind_FAILURE_KIND_UNREADABLE {
			return Verdict{Action: WaitForFile, Reason: cur.Failure.GetMessage()}
		}
		return Verdict{Action: Fail, Kind: cur.Failure.GetKind(), Reason: cur.Failure.GetMessage()}
	}

	c := cur.Crash
	switch c.Reason {
	case CrashCancelled:
		return Verdict{Action: Requeue}
	case CrashStalledReading:
		return Verdict{Action: WaitForFile, Reason: "reading the file stopped"}
	}
	if prev == nil || prev.Crash == nil {
		return Verdict{Action: Retry, Reason: describe(c)}
	}

	p := prev.Crash
	bug := Verdict{Action: Fail, Kind: parsev1.FailureKind_FAILURE_KIND_PARSER_BUG, Reason: describe(c)}
	switch {
	case c.GoCrash && !c.OutOfMemory && c.Origin == parsev1.FailureOrigin_FAILURE_ORIGIN_TFPARSER:
		return bug
	case c.GoCrash && !c.OutOfMemory && c.Origin == parsev1.FailureOrigin_FAILURE_ORIGIN_DEMOINFOCS:
		// As with a panic the worker caught: a damaged file or a demoinfocs bug, can't tell.
		return Verdict{Action: Fail, Kind: parsev1.FailureKind_FAILURE_KIND_CORRUPT, Reason: describe(c)}
	case overMemory(c) && overMemory(p):
		return bug
	case c.Reason == CrashStalled && p.Reason == CrashStalled && samePoint(c, p):
		return bug
	// Exited twice at the same point by itself: deterministic, so the parser. Killed by a signal
	// (the OS, antivirus, the user) is outside, even if it happens to land on the same point.
	case c.Reason == CrashExited && p.Reason == CrashExited && c.Signal == "" && p.Signal == "" && samePoint(c, p):
		return bug
	}
	return Verdict{Action: Fail, Kind: parsev1.FailureKind_FAILURE_KIND_INTERRUPTED, Reason: describe(c)}
}

func overMemory(c *Crash) bool {
	return c.Reason == CrashOverMemory || c.OutOfMemory && c.Last.GetMemory() > usualMemory
}

// samePoint reports whether two attempts stopped at about the same tick. Progress comes once per
// check, so the last report is up to one check's worth of ticks before where it stopped.
func samePoint(a, b *Crash) bool {
	d := a.Last.GetTick() - b.Last.GetTick()
	return max(d, -d) <= max(a.TicksPerCheck, b.TicksPerCheck, 1)
}

func describe(c *Crash) string {
	switch c.Reason {
	case CrashStalled:
		return "the parser stopped making progress"
	case CrashOverMemory:
		return "the parser used too much memory"
	}
	switch {
	case c.OutOfMemory:
		return "the parser ran out of memory"
	case c.GoCrash:
		return "the parser crashed: " + firstLine(c.Stderr)
	case c.Signal != "":
		return "the parser was stopped by the system (" + c.Signal + ")"
	}
	return "the parser exited unexpectedly"
}

// firstLine returns the first line of Go's crash output: the panic or fatal error message.
func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}
