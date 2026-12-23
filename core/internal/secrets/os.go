package secrets

import "runtime"

// On Windows the data folder is already private to the user; Chmod there only sets read-only.
func isWindows() bool { return runtime.GOOS == "windows" }
