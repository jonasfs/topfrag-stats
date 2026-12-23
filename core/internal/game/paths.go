package game

import (
	"path/filepath"
	"runtime"
	"strings"
)

// SamePath reports whether two paths name the same folder: Windows paths aren't case-sensitive,
// and Steam's registry gives its path in lower case while its library list doesn't.
func SamePath(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
