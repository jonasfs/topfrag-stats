package worker

import "fmt"

const gib = 1 << 30

// Auto picks how many demos to parse at once from the PC. A worker uses ~140–240 MB at peak
// and mostly one core; weak PCs get one, so TopFrag Stats never makes them slow. Memory is compared
// with 15/16 of the advertised size, since the OS reports a little less than what's installed.
func Auto(s System) (workers int, reason string) {
	mem := s.TotalMemory * 16 / 15
	switch {
	case s.Threads >= 16 && mem >= 32*gib:
		workers = 3
	case s.Threads >= 8 && mem >= 16*gib:
		workers = 2
	default:
		workers = 1
	}
	return workers, fmt.Sprintf("Your PC has %d threads and %d GB of memory", s.Threads, (s.TotalMemory+gib/2)/gib)
}
