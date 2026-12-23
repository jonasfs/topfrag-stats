package importer

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protowire"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	"topfrag.org/tfparser/core/internal/parser/version"
	"topfrag.org/tfparser/core/internal/store"
	"topfrag.org/tfparser/core/internal/worker"
)

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

// write creates a file with an old modification time, as a scan expects of settled files.
func write(t *testing.T, path, content string, age time.Duration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(path, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestDates(t *testing.T) {
	dir := t.TempDir()
	// matchid (1), matchtime (2), then a nested message (3), as Valve writes them.
	var info []byte
	info = protowire.AppendTag(info, 1, protowire.VarintType)
	info = protowire.AppendVarint(info, 3600000000000000001)
	info = protowire.AppendTag(info, 2, protowire.VarintType)
	info = protowire.AppendVarint(info, 1679656372)
	info = protowire.AppendTag(info, 3, protowire.BytesType)
	info = protowire.AppendBytes(info, []byte{8, 1})
	demo := filepath.Join(dir, "match730_003600000000000000001_1234567890_137.dem")
	if err := os.WriteFile(demo+".info", info, 0o644); err != nil {
		t.Fatal(err)
	}
	modified := time.Unix(1700000000, 0)
	if got, src := matchDate(demo, modified); src != store.DateFromInfo || !got.Equal(time.Unix(1679656372, 0)) {
		t.Errorf(".info: %v from %d", got, src)
	}
	// A compressed copy finds the same .info.
	if got, src := matchDate(demo+".zst", modified); src != store.DateFromInfo || got.Unix() != 1679656372 {
		t.Errorf(".info of a compressed demo: %v from %d", got, src)
	}

	gc := filepath.Join(dir, "2018-01-08__2307__1__2177539__de_mirage__timealvz__vs__timekinn.dem")
	if got, src := matchDate(gc, modified); src != store.DateFromFileName || got.UTC().Format(time.RFC3339) != "2018-01-09T02:07:00Z" {
		t.Errorf("GamersClub name: %v from %d", got.UTC(), src)
	}
	if got, src := matchDate(filepath.Join(dir, "dms-vs-alliance-m1-dust2.dem"), modified); src != store.DateFromModified || !got.Equal(modified) {
		t.Errorf("plain name: %v from %d", got, src)
	}

	// Real .info files from both games, when TFPARSER_TEST_INFOS has patterns for them.
	for _, pattern := range filepath.SplitList(os.Getenv("TFPARSER_TEST_INFOS")) {
		infos, _ := filepath.Glob(pattern)
		if len(infos) == 0 {
			continue
		}
		for _, p := range []string{infos[0], infos[len(infos)-1]} {
			got, ok := infoDate(p)
			if !ok || got.Year() < 2012 || got.After(time.Now()) {
				t.Errorf("%s: %v, %v", filepath.Base(p), got, ok)
			}
		}
	}
}

func TestScan(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	dir := t.TempDir()
	hour := time.Hour
	write(t, filepath.Join(dir, "a.dem"), "demo one", hour)
	write(t, filepath.Join(dir, "copies", "a-copy.dem"), "demo one", hour) // same content
	write(t, filepath.Join(dir, "b.dem.zst"), "demo two", 2*hour)
	write(t, filepath.Join(dir, "notes.txt"), "not a demo", hour)
	write(t, filepath.Join(dir, "recording.dem"), "still being written", 0)

	res, err := Scan(ctx, st, dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Seen != 4 || res.Hashed != 3 || res.Unsettled != 1 || len(res.NewDemos) != 2 || res.Missing != 0 {
		t.Errorf("first scan: %+v", res)
	}

	// Nothing changed: nothing is read again.
	if res, _ := Scan(ctx, st, dir); res.Hashed != 0 || len(res.NewDemos) != 0 {
		t.Errorf("second scan: %+v", res)
	}

	// The copy goes away, b changes, the recording is done.
	os.Remove(filepath.Join(dir, "copies", "a-copy.dem"))
	write(t, filepath.Join(dir, "b.dem.zst"), "demo two, longer", hour)
	write(t, filepath.Join(dir, "recording.dem"), "finished recording", time.Minute)
	if res, _ := Scan(ctx, st, dir); res.Hashed != 2 || len(res.NewDemos) != 2 || res.Missing != 1 {
		t.Errorf("after changes: %+v", res)
	}
	files, _ := st.FilesIn(ctx, dir)
	if f := files[filepath.Join(dir, "copies", "a-copy.dem")]; f.Present {
		t.Error("removed copy still present")
	}
	if f := files[filepath.Join(dir, "a.dem")]; !f.Present {
		t.Error("a.dem should stay present")
	}
	// Restored: present again, without hashing.
	write(t, filepath.Join(dir, "copies", "a-copy.dem"), "demo one", hour)
	files, _ = st.FilesIn(ctx, dir)
	old := files[filepath.Join(dir, "copies", "a-copy.dem")]
	os.Chtimes(filepath.Join(dir, "copies", "a-copy.dem"), old.ModifiedAt, old.ModifiedAt)
	if res, _ := Scan(ctx, st, dir); res.Hashed != 0 {
		t.Errorf("restored copy was hashed again: %+v", res)
	}
	if files, _ = st.FilesIn(ctx, dir); !files[filepath.Join(dir, "copies", "a-copy.dem")].Present {
		t.Error("restored copy not present")
	}

	// A folder that's gone (a disconnected drive) is an error, and nothing is marked missing.
	if _, err := Scan(ctx, st, filepath.Join(dir, "gone")); err == nil {
		t.Error("scanning a missing folder: no error")
	}
}

func TestQueueOrder(t *testing.T) {
	at := func(h int) time.Time { return time.Unix(0, 0).Add(time.Duration(h) * time.Hour) }
	items := []item{
		{QueueItem: store.QueueItem{DemoID: 1, ModifiedAt: at(1)}},
		{QueueItem: store.QueueItem{DemoID: 2, ModifiedAt: at(5), Outdated: true}},
		{QueueItem: store.QueueItem{DemoID: 3, ModifiedAt: at(9)}, retry: true},
		{QueueItem: store.QueueItem{DemoID: 4, ModifiedAt: at(3)}},
		{QueueItem: store.QueueItem{DemoID: 5, ModifiedAt: at(2), Outdated: true}},
	}
	sort.Slice(items, func(i, j int) bool { return items[i].before(items[j]) })
	var got []int64
	for _, it := range items {
		got = append(got, it.DemoID)
	}
	// New demos newest first, then reparses newest first, then retries.
	if want := []int64{4, 1, 2, 5, 3}; !equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

func equal(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestImport runs the whole pipeline with the real worker (TFPARSER_WORKER) on real demos.
func TestImport(t *testing.T) {
	workerPath, demos := os.Getenv("TFPARSER_WORKER"), os.Getenv("TFPARSER_TEST_DEMOS")
	paths, _ := filepath.Glob(filepath.Join(demos, "*.dem"))
	if workerPath == "" || len(paths) < 3 {
		t.Skip("TFPARSER_WORKER or TFPARSER_TEST_DEMOS not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	st := openStore(t)
	dir := t.TempDir()
	for _, p := range []string{paths[0], paths[len(paths)/2], paths[len(paths)-1]} {
		if err := os.Symlink(p, filepath.Join(dir, filepath.Base(p))); err != nil {
			t.Fatal(err)
		}
	}
	write(t, filepath.Join(dir, "broken.dem"), "not really a demo", time.Hour)
	if err := st.AddFolder(ctx, dir); err != nil {
		t.Fatal(err)
	}

	sup := worker.NewSupervisor(worker.Options{Worker: workerPath})
	sup.SetWorkers(1) // one at a time, to check the order
	im := New(st, sup, nil)
	go im.Run(ctx)
	for {
		c, err := st.LibraryCounts(ctx, version.Parser)
		if err != nil {
			t.Fatal(err)
		}
		if c.Demos == 4 && c.Pending == 0 && im.Status().Queued == 0 {
			if c.Parsed != 3 || c.Failed != 1 {
				t.Errorf("counts: %+v", c)
			}
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("import didn't finish: %+v, %+v", c, im.Status())
		case <-time.After(200 * time.Millisecond):
		}
	}
	// Newest file first.
	order, err := st.ParseOrder(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(order); i++ {
		if order[i].After(order[i-1]) {
			t.Errorf("parsed out of order: file times %v", order)
			break
		}
	}
	folders, err := st.Folders(ctx)
	if err != nil || len(folders) != 1 || folders[0].Demos != 4 || folders[0].TotalBytes < 1<<20 {
		t.Errorf("folders: %+v, %v", folders, err)
	}
	q, err := st.Queue(ctx, version.Parser, retriedKinds, libraryKinds, "")
	if err != nil || len(q) != 0 {
		t.Errorf("queue after import: %+v, %v", q, err)
	}
	// A newer parser version queues the parsed demos again, but not a file that isn't a demo.
	if q, _ := st.Queue(ctx, version.Parser+1, retriedKinds, libraryKinds, ""); len(q) != 3 || !q[0].Outdated {
		t.Errorf("queue for version 2: %+v", q)
	}
	_ = parsev1.FailureKind_FAILURE_KIND_NOT_A_DEMO
}

func TestGate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	im := New(nil, nil, nil)
	im.queue = []item{
		{QueueItem: store.QueueItem{DemoID: 1, Outdated: true}},
		{QueueItem: store.QueueItem{DemoID: 2}},
		{QueueItem: store.QueueItem{DemoID: 3, Outdated: true}},
	}
	im.SetGate(true, false) // CS in the menu
	if st := im.Status(); st.HeldReparses != 2 || st.HeldNew != 0 {
		t.Errorf("status: %+v", st)
	}
	if it, _ := im.next(ctx); it.DemoID != 2 {
		t.Errorf("menu: took %d, want the new demo 2", it.DemoID)
	}
	im.SetGate(false, false) // a match
	got := make(chan int64, 1)
	go func() {
		it, ok := im.next(ctx)
		if ok {
			got <- it.DemoID
		}
	}()
	select {
	case id := <-got:
		t.Fatalf("took %d during a match", id)
	case <-time.After(50 * time.Millisecond):
	}
	im.SetGate(true, true) // CS closed
	select {
	case id := <-got:
		if id != 1 {
			t.Errorf("after CS closed: took %d, want 1 (queue order)", id)
		}
	case <-time.After(time.Second):
		t.Fatal("nothing started after CS closed")
	}
}

// TestScanNewestFirst checks new demos are reported as they're hashed, newest file first.
func TestScanNewestFirst(t *testing.T) {
	ctx := context.Background()
	st := openStore(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "a_old.dem"), "old", 3*time.Hour)
	write(t, filepath.Join(dir, "b_new.dem"), "new", time.Hour)
	write(t, filepath.Join(dir, "c_mid.dem"), "mid", 2*time.Hour)
	var got []int64
	res, err := ScanWith(ctx, st, dir, func(id int64) { got = append(got, id) })
	if err != nil || len(got) != 3 {
		t.Fatalf("%v, %v", got, err)
	}
	order, err := st.FilesIn(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{order[filepath.Join(dir, "b_new.dem")].DemoID, order[filepath.Join(dir, "c_mid.dem")].DemoID, order[filepath.Join(dir, "a_old.dem")].DemoID}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("order %v, want %v (%+v)", got, want, res)
			break
		}
	}
}
