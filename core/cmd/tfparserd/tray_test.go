package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeTray writes a script that appends a line to count on each start and exits with the codes
// given, one per start (the last one repeats).
func fakeTray(t *testing.T, codes ...string) (path, count string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := t.TempDir()
	count = filepath.Join(dir, "count")
	script := `#!/bin/sh
echo x >> "` + count + `"
n=$(wc -l < "` + count + `")
set -- ` + strings.Join(codes, " ") + `
i=1; code=$1
for c in "$@"; do if [ "$i" -le "$n" ]; then code=$c; fi; i=$((i+1)); done
exit $code
`
	path = filepath.Join(dir, "tray")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path, count
}

func starts(t *testing.T, count string) int {
	data, _ := os.ReadFile(count)
	return strings.Count(string(data), "x")
}

func TestSuperviseTray(t *testing.T) {
	trayRetryDelay = time.Millisecond
	ctx := context.Background()

	// A tray that quits by itself isn't started again.
	path, count := fakeTray(t, "0")
	superviseTray(ctx, path)
	if n := starts(t, count); n != 1 {
		t.Errorf("quit by itself: started %d times, want 1", n)
	}

	// A crash is followed by a new start; a clean exit then ends it.
	path, count = fakeTray(t, "2", "2", "0")
	superviseTray(ctx, path)
	if n := starts(t, count); n != 3 {
		t.Errorf("two crashes then quit: started %d times, want 3", n)
	}

	// A tray that keeps crashing is given up on.
	path, count = fakeTray(t, "2")
	superviseTray(ctx, path)
	if n := starts(t, count); n != trayRestarts {
		t.Errorf("always crashing: started %d times, want %d", n, trayRestarts)
	}
}
