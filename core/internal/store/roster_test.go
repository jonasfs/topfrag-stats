package store

import (
	"context"
	"testing"
	"time"
)

func TestRoster(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	old, _, _ := st.AddDemo(ctx, []byte("old"))
	recent, _, _ := st.AddDemo(ctx, []byte("recent"))
	now := time.Now().Truncate(time.Millisecond)
	for _, f := range []File{
		{Path: "/old.dem", Size: 1, ModifiedAt: now.Add(-time.Hour), DemoID: old},
		{Path: "/recent.dem", Size: 1, ModifiedAt: now, DemoID: recent},
	} {
		if err := st.SaveFile(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetDemoDate(ctx, recent, now, DateFromModified); err != nil {
		t.Fatal(err)
	}

	q, err := st.RosterQueue(ctx)
	if err != nil || len(q) != 2 || q[0].DemoID != recent || q[0].Path != "/recent.dem" {
		t.Fatalf("queue: %+v, %v", q, err)
	}
	if err := st.SaveRoster(ctx, recent, []RosterPlayer{{alice, "alice-new"}, {bob, "bob"}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveRoster(ctx, old, nil); err != nil { // nothing found: still not read again
		t.Fatal(err)
	}
	if q, _ := st.RosterQueue(ctx); len(q) != 0 {
		t.Errorf("queue after the scan: %+v", q)
	}

	// Quick-scanned demos count for "Who are you?" until they're parsed, then the parse counts.
	hits := func(query string) map[int64]PlayerHit {
		t.Helper()
		hs, _, err := st.SearchPlayers(ctx, query, 0, true, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		out := map[int64]PlayerHit{}
		for _, h := range hs {
			out[h.SteamID] = h
		}
		return out
	}
	if h := hits(""); len(h) != 2 || h[alice].Matches != 1 || h[alice].Name != "alice-new" {
		t.Errorf("before parsing: %+v", h)
	}
	if err := st.SaveParse(ctx, recent, testResult(1, "alice")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, recent); err != nil {
		t.Fatal(err)
	}
	if h := hits(""); h[alice].Matches != 1 || h[bob].Matches != 1 || h[carol].Matches != 1 {
		t.Errorf("after parsing: %+v", h)
	}
	// A name only the quick scan saw is still found.
	if h := hits("ALICE-N"); len(h) != 1 || h[alice].SteamID != alice {
		t.Errorf("search by quick-scanned name: %+v", h)
	}
}
