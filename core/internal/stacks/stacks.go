// Package stacks reads Go stack traces, from a panic caught by the parser worker or a crashed
// worker's error output. It doesn't import the parser, so the daemon can use it without
// linking demoinfocs.
package stacks

import (
	"strings"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// Origin finds which code panicked: the first function below the innermost panic that isn't the
// Go runtime or a dependency of demoinfocs. The innermost panic is the last in the stack text: a
// panic re-raised by a deferred function sits above the original one.
func Origin(stack string) parsev1.FailureOrigin {
	lines := strings.Split(stack, "\n")
	start := 0
	for i, l := range lines {
		if strings.HasPrefix(l, "panic(") {
			start = i + 1
		}
	}
	for _, l := range lines[start:] {
		if strings.HasPrefix(l, "\t") || l == "" {
			continue // file and line of the function above
		}
		switch {
		case strings.HasPrefix(l, "topfrag.org/tfparser/"):
			return parsev1.FailureOrigin_FAILURE_ORIGIN_TFPARSER
		case strings.HasPrefix(l, "github.com/markus-wa/"):
			return parsev1.FailureOrigin_FAILURE_ORIGIN_DEMOINFOCS
		}
	}
	return parsev1.FailureOrigin_FAILURE_ORIGIN_UNSPECIFIED
}
