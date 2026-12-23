package worker

import "testing"

func TestAuto(t *testing.T) {
	for _, tc := range []struct {
		threads int
		memGB   float64 // as the OS reports it
		want    int
	}{
		{4, 7.7, 1},   // a weak laptop
		{8, 7.7, 1},   // enough threads, not enough memory
		{16, 15.6, 2}, // a 16 GB PC reports a bit less
		{8, 15.6, 2},
		{6, 31.2, 1}, // plenty of memory, few threads
		{16, 31.2, 3},
		{32, 62.5, 3},
	} {
		got, reason := Auto(System{Threads: tc.threads, TotalMemory: uint64(tc.memGB * gib)})
		if got != tc.want || reason == "" {
			t.Errorf("%d threads, %.1f GB: %d workers (%q), want %d", tc.threads, tc.memGB, got, reason, tc.want)
		}
	}
}

func TestReadSystem(t *testing.T) {
	s, err := readSystem()
	if err != nil {
		t.Fatal(err)
	}
	if s.Threads < 1 || s.TotalMemory < 1<<28 || s.FreeMemory == 0 || s.FreeMemory > s.TotalMemory {
		t.Errorf("implausible system: %+v", s)
	}
}
