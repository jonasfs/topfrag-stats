// Package importer finds demos in the watched folders and has them parsed: it scans
// and hashes files, keeps the parse queue in its order, runs attempts through the worker
// supervisor and stores what they amount to.
package importer

import (
	"context"
	"log"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/debuglog"
	"topfrag.org/tfparser/core/internal/parser/version"
	"topfrag.org/tfparser/core/internal/store"
	"topfrag.org/tfparser/core/internal/worker"
)

// retriedKinds are failures a newer parser version may fix. File problems aren't retried.
// libraries is the worker's parser libraries, once asked, for the debug file's header.
var libraries atomic.Value

// Libraries is the parser libraries' versions the worker reported, "unknown" before it did.
func Libraries() string {
	if v, ok := libraries.Load().(string); ok && v != "" {
		return v
	}
	return "unknown"
}

// libraryKinds are failures a newer parser library may fix: demoinfocs
// reports demos a game update changed as corrupt, until it supports them.
var libraryKinds = []int32{int32(parsev1.FailureKind_FAILURE_KIND_CORRUPT)}

var retriedKinds = []int32{
	int32(parsev1.FailureKind_FAILURE_KIND_PARSER_BUG),
	int32(parsev1.FailureKind_FAILURE_KIND_UNSUPPORTED),
	int32(parsev1.FailureKind_FAILURE_KIND_INTERRUPTED),
}

const (
	// rescanEvery is the safety net for missed file events.
	rescanEvery = 3 * time.Hour
	// dispatchers is the most demos in hand at once: the supervisor's highest worker count.
	dispatchers = 4
	jobID       = "import"
)

type item struct {
	store.QueueItem
	retry bool // a second attempt after a crash or stall: last in line
}

// before is the queue's order: new demos before reparses, retries last, newest file first.
func (a item) before(b item) bool {
	if a.retry != b.retry {
		return !a.retry
	}
	if a.Outdated != b.Outdated {
		return !a.Outdated
	}
	if !a.ModifiedAt.Equal(b.ModifiedAt) {
		return a.ModifiedAt.After(b.ModifiedAt)
	}
	return a.DemoID > b.DemoID
}

type Importer struct {
	st      *store.Store
	sup     *worker.Supervisor
	publish func(*tfparserv1.WatchEventsResponse)

	scanMu sync.Mutex // one scan at a time

	mu      sync.Mutex
	queue   []item
	held    map[int64]bool // queued or being parsed
	waiting map[int64]bool // the file couldn't be read: retried after the next scan
	prev    map[int64]*worker.Attempt
	done    int // finished since the queue was last empty, for progress
	wake    chan struct{}
	// What may start while CS runs; both true otherwise.
	allowNew, allowReparse bool
	// A quick scan is running, and one more pass is wanted after it.
	scanning, rescan bool
	// The worker's parser libraries, asked at start; "" if it couldn't be.
	libraries string
}

// New makes an importer; publish (may be nil) receives progress events for WatchEvents.
func New(st *store.Store, sup *worker.Supervisor, publish func(*tfparserv1.WatchEventsResponse)) *Importer {
	return &Importer{
		st: st, sup: sup, publish: publish,
		held: map[int64]bool{}, waiting: map[int64]bool{}, prev: map[int64]*worker.Attempt{},
		wake: make(chan struct{}, 1), allowNew: true, allowReparse: true,
	}
}

// SetGate says what may start: new demos, reparses (outdated demos), both or neither. Demos
// already parsing finish.
func (im *Importer) SetGate(allowNew, allowReparse bool) {
	im.mu.Lock()
	im.allowNew, im.allowReparse = allowNew, allowReparse
	im.mu.Unlock()
	im.signal()
}

// Run scans the watched folders, then parses the queue until ctx ends, rescanning every few hours.
func (im *Importer) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	for range dispatchers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			im.dispatch(ctx)
		}()
	}
	defer wg.Wait()

	libs := im.sup.Libraries(ctx)
	libraries.Store(libs)
	debuglog.Default.Flush() // the header names the parser libraries now that they're known
	im.mu.Lock()
	im.libraries = libs
	im.mu.Unlock()
	im.groupUngrouped(ctx)
	im.ScanAll(ctx)
	t := time.NewTicker(rescanEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			im.ScanAll(ctx)
		}
	}
}

// groupUngrouped puts parsed demos without a match into one, e.g. demos parsed before grouping
// existed or when the daemon stopped between saving and grouping.
func (im *Importer) groupUngrouped(ctx context.Context) {
	ids, err := im.st.Ungrouped(ctx)
	if err != nil {
		log.Printf("import: grouping: %v", err)
		return
	}
	for _, id := range ids {
		if _, err := im.st.Group(ctx, id); err != nil && ctx.Err() == nil {
			log.Printf("import: grouping demo %d: %v", id, err)
		}
	}
}

// ScanAll scans every watched folder and refills the queue.
func (im *Importer) ScanAll(ctx context.Context) {
	folders, err := im.st.Folders(ctx)
	if err != nil {
		log.Printf("import: listing folders: %v", err)
		return
	}
	for _, f := range folders {
		im.ScanFolder(ctx, f.Path)
	}
}

// ScanFolder scans one folder, e.g. one just added, and queues what it found. Files still being
// written are picked up by a scan a few seconds later.
func (im *Importer) ScanFolder(ctx context.Context, folder string) {
	im.scanMu.Lock()
	// Each new demo is queued and quick-scanned as soon as it's hashed, newest first:
	// a large folder's latest matches are ready long before the whole folder is hashed.
	res, err := ScanWith(ctx, im.st, folder, func(int64) {
		im.startQuickScan(ctx)
		if err := im.refill(ctx); err != nil && ctx.Err() == nil {
			log.Printf("import: queue: %v", err)
		}
	})
	im.scanMu.Unlock()
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("import: scanning %s: %v", folder, err)
		}
		return
	}
	if res.Unsettled > 0 {
		time.AfterFunc(2*settle, func() {
			if ctx.Err() == nil {
				im.ScanFolder(ctx, folder)
			}
		})
	}
	im.mu.Lock()
	clear(im.waiting) // the folder is reachable again: retry files that couldn't be read
	im.mu.Unlock()
	im.startQuickScan(ctx)
	if err := im.refill(ctx); err != nil && ctx.Err() == nil {
		log.Printf("import: queue: %v", err)
	}
}

// Requeue picks up demos the database newly says need parsing, e.g. after a reparse was asked for.
func (im *Importer) Requeue(ctx context.Context) error {
	return im.refill(ctx)
}

// refill adds to the queue the demos the database says need parsing and aren't held yet. The
// queue isn't stored: after a restart it's rebuilt this way.
func (im *Importer) refill(ctx context.Context) error {
	im.mu.Lock()
	libraries := im.libraries
	im.mu.Unlock()
	items, err := im.st.Queue(ctx, version.Parser, retriedKinds, libraryKinds, libraries)
	if err != nil {
		return err
	}
	im.mu.Lock()
	defer im.mu.Unlock()
	added := false
	for _, it := range items {
		if !im.held[it.DemoID] && !im.waiting[it.DemoID] {
			im.held[it.DemoID] = true
			im.queue = append(im.queue, item{QueueItem: it})
			added = true
		}
	}
	if added {
		im.sortQueue()
		im.signal()
		im.progress(false)
	}
	return nil
}

func (im *Importer) sortQueue() {
	sort.Slice(im.queue, func(i, j int) bool { return im.queue[i].before(im.queue[j]) })
}

func (im *Importer) signal() {
	select {
	case im.wake <- struct{}{}:
	default:
	}
}

// next takes the first demo in line, waiting for one.
func (im *Importer) next(ctx context.Context) (item, bool) {
	for {
		im.mu.Lock()
		for i, it := range im.queue {
			if it.Outdated && !im.allowReparse || !it.Outdated && !im.allowNew {
				continue // waits for CS to close or the match to end
			}
			im.queue = append(im.queue[:i:i], im.queue[i+1:]...)
			if len(im.queue) > 0 {
				im.signal() // more for the other dispatchers
			}
			im.mu.Unlock()
			return it, true
		}
		im.mu.Unlock()
		select {
		case <-ctx.Done():
			return item{}, false
		case <-im.wake:
		}
	}
}

// dispatch runs demos one after another: it waits for a worker slot first and only then takes
// the first demo in line, so the queue's order holds however many dispatchers wait.
func (im *Importer) dispatch(ctx context.Context) {
	for {
		slot, err := im.sup.Acquire(ctx)
		if err != nil {
			return
		}
		it, ok := im.next(ctx)
		if !ok {
			slot.Release()
			return
		}
		a, err := slot.Run(ctx, it.Path, nil)
		slot.Release()
		if err != nil { // the worker couldn't even start: a broken install, not the demo
			log.Printf("import: %v", err)
			a = worker.Attempt{Crash: &worker.Crash{Reason: worker.CrashCancelled}}
			if ctx.Err() == nil {
				time.Sleep(time.Minute)
			}
		}
		im.finish(ctx, it, a)
	}
}

// finish stores what an attempt amounts to (worker.Judge) and moves the demo on.
func (im *Importer) finish(ctx context.Context, it item, a worker.Attempt) {
	im.mu.Lock()
	prev := im.prev[it.DemoID]
	im.mu.Unlock()
	v := worker.Judge(prev, a)

	var err error
	switch v.Action {
	case worker.Save:
		if err = im.st.SaveParse(ctx, it.DemoID, a.Result); err == nil {
			var matchID int64
			if matchID, err = im.st.Group(ctx, it.DemoID); err == nil && im.publish != nil {
				// UIs refetch what they show.
				im.publish(&tfparserv1.WatchEventsResponse{
					Time: timestamppb.Now(),
					Event: &tfparserv1.WatchEventsResponse_MatchChanged{MatchChanged: &tfparserv1.MatchChanged{
						MatchId: strconv.FormatInt(matchID, 10), Added: !it.Outdated,
					}},
				})
			}
		}
	case worker.Fail:
		stack := a.Failure.GetStack()
		if a.Crash != nil {
			stack = a.Crash.Stderr
		}
		im.mu.Lock()
		libraries := im.libraries
		im.mu.Unlock()
		err = im.st.SaveFailure(ctx, it.DemoID, version.Parser, int32(v.Kind), v.Reason, stack, libraries)
		// Every parse failure goes to the debug file too, with its stack ('s report).
		debuglog.Default.Report("parser", "parsing "+it.Path, v.Reason, stack, libraries)
	}
	if err != nil && ctx.Err() == nil {
		log.Printf("import: saving demo %d: %v", it.DemoID, err)
	}

	im.mu.Lock()
	defer im.mu.Unlock()
	switch v.Action {
	case worker.Retry:
		im.prev[it.DemoID] = &a
		it.retry = true
		im.queue = append(im.queue, it)
		im.sortQueue()
		im.signal()
		return
	case worker.Requeue:
		if ctx.Err() == nil {
			im.queue = append(im.queue, it)
			im.sortQueue()
			im.signal()
		}
		return
	case worker.WaitForFile:
		im.waiting[it.DemoID] = true
	}
	delete(im.prev, it.DemoID)
	delete(im.held, it.DemoID)
	im.done++
	im.progress(true)
}

// progress publishes the import's progress; im.mu must be held.
func (im *Importer) progress(finishedOne bool) {
	total := im.done + len(im.held)
	finished := len(im.held) == 0
	if im.publish != nil {
		im.publish(&tfparserv1.WatchEventsResponse{
			Time: timestamppb.Now(),
			Event: &tfparserv1.WatchEventsResponse_JobProgress{JobProgress: &tfparserv1.JobProgress{
				JobId: jobID, Kind: tfparserv1.JobProgress_KIND_IMPORT,
				Done: int32(im.done), Total: int32(total), Finished: finished,
			}},
		})
	}
	if finished && finishedOne {
		im.done = 0
	}
}

// Status is the queue's state for the library status.
type Status struct {
	Queued  int // waiting or being parsed
	Waiting int // the file couldn't be read
	// The queue's demos done since it was last empty.
	Done int
	// Held back by the pause for CS: new demos and reparses in the queue that may not start.
	HeldNew, HeldReparses int
}

func (im *Importer) Status() Status {
	im.mu.Lock()
	defer im.mu.Unlock()
	st := Status{Queued: len(im.held), Waiting: len(im.waiting), Done: im.done}
	for _, it := range im.queue {
		switch {
		case it.Outdated && !im.allowReparse:
			st.HeldReparses++
		case !it.Outdated && !im.allowNew:
			st.HeldNew++
		}
	}
	return st
}
