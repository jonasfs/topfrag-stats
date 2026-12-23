package store

import (
	"context"
	"testing"
)

func TestSaveSwing(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	id, _, err := st.AddDemo(ctx, []byte("hash"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveParse(ctx, id, testResult(6, "alice")); err != nil {
		t.Fatal(err)
	}
	pending, err := st.SwingPending(ctx, 1)
	if err != nil || len(pending) != 1 || pending[0].ID != id {
		t.Fatalf("pending = %v, %v; want the demo", pending, err)
	}
	if _, err := st.SwingRounds(ctx); err != nil {
		t.Error(err)
	}

	// Parsed again since it was listed: nothing is saved, it stays pending.
	stale := pending[0]
	stale.ParsedAt--
	if err := st.SaveSwing(ctx, 1, stale, []RoundSwing{{Seq: 2, Players: map[int64]float64{alice: 0.3}}}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, `SELECT COUNT(*) FROM round_players WHERE swing IS NOT NULL`); n != 0 {
		t.Errorf("stale save stored %d swings", n)
	}

	var seq, n int
	if err := st.read.QueryRow(`SELECT seq, n FROM kills WHERE demo_id = ? AND killer = ?`, id, int64(alice)).Scan(&seq, &n); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveSwing(ctx, 1, pending[0], []RoundSwing{{Seq: seq,
		Players: map[int64]float64{alice: 0.3, bob: 0, carol: -0.3}, Kills: map[int]float64{n: 0.3}}}); err != nil {
		t.Fatal(err)
	}
	if got := count(t, st, `SELECT COUNT(*) FROM round_players WHERE swing IS NOT NULL`); got != 3 {
		t.Errorf("%d player swings stored, want 3", got)
	}
	var v float64
	if err := st.read.QueryRow(`SELECT swing FROM kills WHERE demo_id = ? AND n = ?`, id, n).Scan(&v); err != nil || v != 0.3 {
		t.Errorf("kill swing = %v, %v; want 0.3", v, err)
	}
	if pending, err := st.SwingPending(ctx, 1); err != nil || len(pending) != 0 {
		t.Errorf("pending after saving = %v, %v; want none", pending, err)
	}
	if pending, err := st.SwingPending(ctx, 2); err != nil || len(pending) != 1 {
		t.Errorf("pending for a new model = %v, %v; want the demo", pending, err)
	}
	// A reparse replaces the rows: swing is gone until computed again.
	if err := st.SaveParse(ctx, id, testResult(6, "alice")); err != nil {
		t.Fatal(err)
	}
	if got := count(t, st, `SELECT COUNT(*) FROM round_players WHERE swing IS NOT NULL`); got != 0 {
		t.Errorf("%d swings kept after a reparse, want 0", got)
	}
}
