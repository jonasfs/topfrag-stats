package parser

import (
	"errors"
	"fmt"
	"io"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	"topfrag.org/tfparser/core/internal/parser/match"
	"topfrag.org/tfparser/core/internal/stacks"
)

// Progress is updated while a demo is parsed and can be read from another goroutine.
type Progress struct {
	Tick      atomic.Int32
	BytesRead atomic.Int64
	readErr   atomic.Pointer[error]
}

// countingReader counts the file's bytes and keeps the first read error other than EOF.
type countingReader struct {
	r io.Reader
	p *Progress
}

func (c *countingReader) Read(b []byte) (int, error) {
	n, err := c.r.Read(b)
	c.p.BytesRead.Add(int64(n))
	if err != nil && err != io.EOF {
		c.p.readErr.CompareAndSwap(nil, &err)
	}
	return n, err
}

// fileError means the file couldn't be opened or read.
type fileError struct{ err error }

func (e *fileError) Error() string { return e.err.Error() }
func (e *fileError) Unwrap() error { return e.err }

// Run parses the demo like Parse, but never panics: every way it can go wrong becomes a Failure,
// classified so the daemon can tell bad files from our bugs.
func Run(path string, progress *Progress) (res *parsev1.ParseResult, failure *parsev1.Failure) {
	defer func() {
		if r := recover(); r != nil {
			res, failure = nil, panicked(fmt.Sprint(r), string(debug.Stack()))
		}
		// A failed read wins over whatever the parser made of it: a panic, an error or a
		// "truncated" result.
		if readErr := progress.readErr.Load(); readErr != nil {
			res, failure = nil, classify(&fileError{*readErr})
		}
		if failure != nil {
			failure.Tick = progress.Tick.Load()
		}
	}()
	res, err := parse(path, progress)
	if err != nil {
		return nil, classify(err)
	}
	return res, nil
}

// stackMarker is how demoinfocs reports a panic in a message or event handler, which includes our
// adapters and match builder: as an error with the stack appended.
const stackMarker = "\nstacktrace:\n"

func classify(err error) *parsev1.Failure {
	var fe *fileError
	switch msg := err.Error(); {
	case errors.As(err, &fe):
		return &parsev1.Failure{Kind: parsev1.FailureKind_FAILURE_KIND_UNREADABLE, Message: msg}
	case errors.Is(err, ErrUnknownFormat):
		return &parsev1.Failure{Kind: parsev1.FailureKind_FAILURE_KIND_NOT_A_DEMO, Message: msg}
	case strings.Contains(msg, stackMarker):
		msg, stack, _ := strings.Cut(msg, stackMarker)
		return panicked(msg, stack)
	default:
		return &parsev1.Failure{Kind: parsev1.FailureKind_FAILURE_KIND_CORRUPT, Message: msg}
	}
}

// panicked classifies a panic by where it happened. Only one in our code is a parser bug:
// demoinfocs panics on most corrupt data (index out of range, unknown commands), and a damaged file
// can't be told from a demoinfocs bug, since both repeat at the same tick. The stack is kept either
// way, for the exported report.
func panicked(msg, stack string) *parsev1.Failure {
	f := &parsev1.Failure{Kind: parsev1.FailureKind_FAILURE_KIND_CORRUPT, Message: msg, Stack: stack, Origin: stacks.Origin(stack)}
	if f.Origin != parsev1.FailureOrigin_FAILURE_ORIGIN_DEMOINFOCS {
		f.Kind = parsev1.FailureKind_FAILURE_KIND_PARSER_BUG
	}
	return f
}

// Movement parses the demo like Run, keeping everyone's speed through each round for the round
// movement chart; it never panics either.
func Movement(path string) (out *parsev1.Movement) {
	progress := &Progress{}
	defer func() {
		if r := recover(); r != nil {
			out = &parsev1.Movement{Failure: panicked(fmt.Sprint(r), string(debug.Stack()))}
		}
		if readErr := progress.readErr.Load(); readErr != nil {
			out = &parsev1.Movement{Failure: classify(&fileError{*readErr})}
		}
	}()
	b := match.NewBuilder()
	b.TrackSpeeds = true
	if _, _, _, err := read(path, progress, b); err != nil {
		return &parsev1.Movement{Failure: classify(err)}
	}
	out = &parsev1.Movement{}
	for _, r := range b.Finish().Rounds {
		rm := &parsev1.RoundMovement{Number: int32(r.Number)}
		for id, t := range r.Speeds {
			rm.Players = append(rm.Players, &parsev1.SpeedTrace{SteamId: id, Rate: match.SpeedRate, Samples: t.Samples,
				Start: durationpb.New(time.Duration(t.First) * time.Second / match.SpeedRate)})
		}
		out.Rounds = append(out.Rounds, rm)
	}
	return out
}
