package game

import (
	"os"
	"strings"
)

// csRunning reports whether CS2 runs: a process named cs2 (the native Linux build).
func csRunning() bool {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return false
	}
	for _, e := range entries {
		if name := e.Name(); name[0] < '0' || name[0] > '9' {
			continue
		}
		comm, err := os.ReadFile("/proc/" + e.Name() + "/comm")
		if err == nil && strings.TrimSpace(string(comm)) == processName {
			return true
		}
	}
	return false
}

const processName = "cs2"
