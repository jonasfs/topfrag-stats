package worker

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func readSystem() (System, error) {
	s := System{Threads: runtime.NumCPU()}
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return s, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		name, rest, _ := strings.Cut(sc.Text(), ":")
		kb, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(rest), " kB"), 10, 64)
		if err != nil {
			continue
		}
		switch name {
		case "MemTotal":
			s.TotalMemory = kb << 10
		case "MemAvailable":
			s.FreeMemory = kb << 10
		}
	}
	return s, sc.Err()
}

// clockTicks is the unit of /proc/<pid>/stat CPU times: USER_HZ, 100 on every Linux build that
// matters.
const clockTicks = 100

func readProc(pid int) (procState, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return procState{}, err
	}
	// The command name is in parentheses and may contain spaces: fields start after the last ')'.
	i := strings.LastIndexByte(string(data), ')')
	if i < 0 {
		return procState{}, fmt.Errorf("unexpected /proc stat: %q", data)
	}
	f := strings.Fields(string(data[i+1:]))
	if len(f) < 13 {
		return procState{}, fmt.Errorf("unexpected /proc stat: %q", data)
	}
	utime, _ := strconv.ParseInt(f[11], 10, 64) // field 14 overall
	stime, _ := strconv.ParseInt(f[12], 10, 64)
	return procState{
		cpu:      time.Duration(utime+stime) * time.Second / clockTicks,
		runnable: f[0] == "R",
	}, nil
}

func prepare(cmd *exec.Cmd) {}

// lowerPriority gives the worker the lowest priority (nice 19), so it never competes with the game
// or the desktop.
func lowerPriority(cmd *exec.Cmd) error {
	return unix.Setpriority(unix.PRIO_PROCESS, cmd.Process.Pid, 19)
}
