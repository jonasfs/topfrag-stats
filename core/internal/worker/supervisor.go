package worker

import (
	"context"
	"sync"
	"time"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// MinFreeMemory is the memory that must be free before a worker starts: enough for one
// worker's peak, so a busy PC holds off instead of swapping.
const MinFreeMemory = 500 << 20

// Supervisor limits how many workers run at once and when one may start.
type Supervisor struct {
	opts       Options
	readSystem func() (System, error)
	recheck    time.Duration // how often a waiting start checks memory again

	auto       int
	autoReason string

	mu        sync.Mutex
	setting   int // 0: Auto
	paused    bool
	running   int // slots held
	active    int // workers parsing
	lowMemory bool
	changed   chan struct{} // closed when settings change or a worker finishes
}

// Status is what the UI shows about parsing: the worker count and why, and why nothing is
// starting when that's the case.
type Status struct {
	Workers int
	Auto    bool
	// What Auto picks and why ("Your PC has 12 threads and 32 GB of memory"); also shown when a
	// manual setting is lower, for the "Speed up" hint.
	AutoWorkers int
	AutoReason  string
	Running     int
	// Paused while CS is running.
	Paused bool
	// Waiting until MinFreeMemory is free.
	WaitingForMemory bool
}

// NewSupervisor reads the PC once: Auto is re-evaluated at every start of the daemon.
func NewSupervisor(opts Options) *Supervisor {
	return newSupervisor(opts, readSystem, 2*time.Second)
}

func newSupervisor(opts Options, read func() (System, error), recheck time.Duration) *Supervisor {
	s := &Supervisor{opts: opts, readSystem: read, recheck: recheck, changed: make(chan struct{})}
	sys, err := read()
	if err != nil {
		sys = System{Threads: 1} // unknown: be careful
	}
	s.auto, s.autoReason = Auto(sys)
	return s
}

// SetWorkers sets the worker count: 1 to 4, or 0 for Auto. Running workers aren't stopped; the
// new count applies as they finish.
func (s *Supervisor) SetWorkers(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setting = min(max(n, 0), 4)
	s.notify()
}

// SetPaused pauses starting workers, while CS is running. A running worker finishes its demo,
// already at the lowest priority.
func (s *Supervisor) SetPaused(paused bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = paused
	s.notify()
}

func (s *Supervisor) Status() Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Status{
		Workers: s.limit(), Auto: s.setting == 0, AutoWorkers: s.auto, AutoReason: s.autoReason,
		Running: s.active, Paused: s.paused, WaitingForMemory: s.lowMemory && !s.paused,
	}
}

func (s *Supervisor) limit() int {
	if s.setting == 0 {
		return s.auto
	}
	return s.setting
}

// notify wakes waiting starts; s.mu must be held.
func (s *Supervisor) notify() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// Run waits until a worker may start, then parses path. onProgress may be nil.
func (s *Supervisor) Run(ctx context.Context, path string, onProgress func(*parsev1.Progress)) (Attempt, error) {
	slot, err := s.Acquire(ctx)
	if err != nil {
		return Attempt{Crash: &Crash{Reason: CrashCancelled}}, nil
	}
	defer slot.Release()
	return slot.Run(ctx, path, onProgress)
}

// Slot is permission to run one worker. Taking the slot before choosing the demo keeps the
// queue's order: the first demo in line goes next, not whichever waiting caller wakes first.
type Slot struct {
	s    *Supervisor
	once sync.Once
}

// Acquire waits until a worker may start.
func (s *Supervisor) Acquire(ctx context.Context) (*Slot, error) {
	if err := s.acquire(ctx); err != nil {
		return nil, err
	}
	return &Slot{s: s}, nil
}

// Run parses path in a worker; a slot runs one demo at a time.
func (sl *Slot) Run(ctx context.Context, path string, onProgress func(*parsev1.Progress)) (Attempt, error) {
	sl.s.mu.Lock()
	sl.s.active++
	sl.s.mu.Unlock()
	defer func() {
		sl.s.mu.Lock()
		sl.s.active--
		sl.s.mu.Unlock()
	}()
	opts := sl.s.opts
	opts.OnProgress = onProgress
	return opts.Run(ctx, path)
}

// Release gives the slot back; releasing twice is harmless.
func (sl *Slot) Release() { sl.once.Do(sl.s.release) }

func (s *Supervisor) acquire(ctx context.Context) error {
	for {
		s.mu.Lock()
		if !s.paused && s.running < s.limit() {
			sys, err := s.readSystem()
			if err != nil || sys.FreeMemory >= MinFreeMemory {
				s.running++
				s.lowMemory = false
				s.mu.Unlock()
				return nil
			}
			s.lowMemory = true
		}
		changed := s.changed
		s.mu.Unlock()

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		case <-time.After(s.recheck):
		}
	}
}

func (s *Supervisor) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running--
	s.notify()
}

// Rosters runs the quick scan outside the worker slots: it reads a fraction of each demo
// and is over in a minute or two, so it doesn't wait behind full parses. It doesn't start while
// background work is paused; answered is then 0.
func (s *Supervisor) Rosters(ctx context.Context, paths []string, each func(*parsev1.Roster)) (answered int, err error) {
	s.mu.Lock()
	paused := s.paused
	s.mu.Unlock()
	if paused {
		return 0, nil
	}
	return s.opts.Rosters(ctx, paths, each)
}

// Libraries is the worker's parser library versions, "" if it can't be asked.
func (s *Supervisor) Libraries(ctx context.Context) string {
	v, err := s.opts.Libraries(ctx)
	if err != nil {
		return ""
	}
	return v
}
