// Command tfparser-worker parses one demo for the daemon. It writes a stream of
// length-delimited WorkerMessages (protobuf) to standard output: progress every second, then
// exactly one result or failure, and exits with code 0. The process exits afterwards, returning all
// parsing memory to the OS. If it dies without a final message, it crashed: the daemon classifies
// that from the exit status and standard error, where Go writes its stack trace.
//
//	tfparser-worker DEMO
//	tfparser-worker -json DEMO   the result or failure as JSON, no progress, for debugging and
//	                             test scripts; exits with code 1 on a failure
//	tfparser-worker -roster      the quick scan: reads demo paths from standard input, one
//	                             per line, and writes a length-delimited Roster for each
//	tfparser-worker -movement DEMO  everyone's speed through each round, for the round movement
//	                             chart: one length-delimited Movement
//	tfparser-worker -libraries   prints the parser libraries' versions
//
// Build with -ldflags "-X google.golang.org/protobuf/reflect/protoregistry.conflictPolicy=ignore"
// (demoinfocs v3 and v5 register the same protobuf names). The Makefile does this.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/metrics"
	"sync"
	"time"

	"google.golang.org/protobuf/encoding/protodelim"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	"topfrag.org/tfparser/core/internal/parser"
)

func main() {
	asJSON := flag.Bool("json", false, "write the result or failure as JSON")
	rosters := flag.Bool("roster", false, "read demo paths from standard input and write their players")
	libraries := flag.Bool("libraries", false, "print the parser libraries' versions")
	movement := flag.Bool("movement", false, "write everyone's speed through each round")
	flag.Parse()
	if *libraries {
		fmt.Println(parser.Libraries())
		return
	}
	if *rosters {
		out := bufio.NewWriter(os.Stdout)
		exitOn(rosterAll(os.Stdin, out))
		return
	}
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: tfparser-worker [-json | -movement] DEMO")
		os.Exit(2)
	}
	if *movement {
		out := bufio.NewWriter(os.Stdout)
		_, err := protodelim.MarshalTo(out, parser.Movement(flag.Arg(0)))
		exitOn(err)
		exitOn(out.Flush())
		return
	}

	if *asJSON {
		var msg proto.Message
		res, failure := parser.Run(flag.Arg(0), &parser.Progress{})
		if msg = res; failure != nil {
			msg = failure
		}
		out, err := protojson.MarshalOptions{Multiline: true}.Marshal(msg)
		if err == nil {
			_, err = os.Stdout.Write(out)
		}
		exitOn(err)
		if failure != nil {
			exitOn(fmt.Errorf("%s: %s", failure.GetKind(), failure.GetMessage()))
		}
		return
	}

	out := bufio.NewWriter(os.Stdout)
	exitOn(run(flag.Arg(0), out, time.Second))
	exitOn(out.Flush())
}

// run parses path, writing progress every interval and then the final message to w.
func run(path string, w io.Writer, interval time.Duration) error {
	var mu sync.Mutex // one message at a time
	var writeErr error
	send := func(m *parsev1.WorkerMessage) {
		mu.Lock()
		defer mu.Unlock()
		if writeErr == nil {
			if _, writeErr = protodelim.MarshalTo(w, m); writeErr == nil {
				if f, ok := w.(interface{ Flush() error }); ok {
					writeErr = f.Flush()
				}
			}
		}
	}

	progress := &parser.Progress{}
	done := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				send(&parsev1.WorkerMessage{Message: &parsev1.WorkerMessage_Progress{Progress: &parsev1.Progress{
					Tick: progress.Tick.Load(), BytesRead: progress.BytesRead.Load(), Memory: memory(),
				}}})
			}
		}
	}()

	res, failure := parser.Run(path, progress)
	close(done)
	<-stopped

	if failure != nil {
		send(&parsev1.WorkerMessage{Message: &parsev1.WorkerMessage_Failure{Failure: failure}})
	} else {
		send(&parsev1.WorkerMessage{Message: &parsev1.WorkerMessage_Result{Result: res}})
	}
	return writeErr
}

// rosterAll writes a Roster for each path read from in, flushing after each so the daemon can
// store it right away and, if a demo crashes the worker, knows which one did.
func rosterAll(in io.Reader, out *bufio.Writer) error {
	lines := bufio.NewScanner(in)
	lines.Buffer(make([]byte, 64<<10), 1<<20)
	for lines.Scan() {
		path := lines.Text()
		if path == "" {
			continue
		}
		players, err := parser.Roster(path)
		r := &parsev1.Roster{Path: path}
		for _, p := range players {
			r.Players = append(r.Players, &parsev1.RosterPlayer{SteamId: p.SteamID, Name: p.Name})
		}
		if err != nil {
			r.Error = err.Error()
		}
		if _, err := protodelim.MarshalTo(out, r); err != nil {
			return err
		}
		if err := out.Flush(); err != nil {
			return err
		}
	}
	return lines.Err()
}

// memory is what the Go runtime holds from the OS, minus what it has returned: close to the
// process's resident memory, on every OS.
func memory() int64 {
	s := []metrics.Sample{{Name: "/memory/classes/total:bytes"}, {Name: "/memory/classes/heap/released:bytes"}}
	metrics.Read(s)
	return int64(s[0].Value.Uint64() - s[1].Value.Uint64())
}

func exitOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
