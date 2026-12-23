package worker

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

func TestSupervisorLimits(t *testing.T) {
	t.Setenv("TFPARSER_FAKE_WORKER", "slow")
	var free atomic.Uint64
	free.Store(8 << 30)
	read := func() (System, error) {
		return System{Threads: 12, TotalMemory: 32 << 30, FreeMemory: free.Load()}, nil
	}
	s := newSupervisor(Options{Worker: os.Args[0], CheckInterval: 20 * time.Millisecond}, read, 10*time.Millisecond)
	if st := s.Status(); st.Workers != 2 || !st.Auto || st.AutoReason != "Your PC has 12 threads and 32 GB of memory" {
		t.Fatalf("status = %+v", st)
	}

	// Five demos, Auto's two at a time.
	var most atomic.Int32
	var wg sync.WaitGroup
	for range 5 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a, err := s.Run(context.Background(), "demo.dem", func(p *parsev1.Progress) {
				n := int32(s.Status().Running)
				for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
				}
			})
			if err != nil || a.Result == nil {
				t.Errorf("attempt: %+v, %v", a, err)
			}
		}()
	}
	wg.Wait()
	if most.Load() != 2 {
		t.Errorf("at most %d running, want 2", most.Load())
	}

	// Paused, then short on memory: nothing starts, and the status says why.
	s.SetPaused(true)
	done := make(chan Attempt)
	go func() {
		a, _ := s.Run(context.Background(), "demo.dem", nil)
		done <- a
	}()
	time.Sleep(50 * time.Millisecond)
	if st := s.Status(); !st.Paused || st.Running != 0 {
		t.Errorf("paused: %+v", st)
	}
	free.Store(300 << 20)
	s.SetPaused(false)
	time.Sleep(50 * time.Millisecond)
	if st := s.Status(); !st.WaitingForMemory || st.Running != 0 {
		t.Errorf("short on memory: %+v", st)
	}
	free.Store(4 << 30)
	select {
	case a := <-done:
		if a.Result == nil {
			t.Errorf("after memory freed: %+v", a)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("worker didn't start once memory was free")
	}

	// A manual count overrides Auto; cancelling a waiting start returns a cancelled attempt.
	s.SetWorkers(1)
	if st := s.Status(); st.Workers != 1 || st.Auto || st.AutoWorkers != 2 {
		t.Errorf("manual: %+v", st)
	}
	s.SetPaused(true)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if a, _ := s.Run(ctx, "demo.dem", nil); a.Crash.GetReason() != CrashCancelled {
		t.Errorf("cancelled while waiting: %+v", a)
	}
}
