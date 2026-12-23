// Package worker runs parser workers for the daemon: how many at once, when to start one,
// and what each attempt amounted to. It starts the tfparser-worker binary and never links the
// parser itself, so the daemon stays small.
package worker

import "time"

// System is what the OS reports about the PC.
type System struct {
	Threads     int
	TotalMemory uint64
	FreeMemory  uint64 // available to programs without swapping
}

// procState is what the OS reports about a running worker.
type procState struct {
	cpu time.Duration // user + system time so far
	// runnable is true when the process wants the CPU (Linux "R"); false when it sleeps or waits for
	// the disk. Unknown on Windows: assumed true.
	runnable bool
}
