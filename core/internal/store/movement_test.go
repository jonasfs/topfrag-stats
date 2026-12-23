package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestShotsAndSpeedTraces(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	id, _, err := st.AddDemo(ctx, []byte("hash"))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveParse(ctx, id, testResult(7, "alice")); err != nil {
		t.Fatal(err)
	}
	shots, err := st.RoundShots(ctx, id, 1)
	if err != nil || len(shots) != 2 {
		t.Fatalf("shots = %+v, %v; want 2", shots, err)
	}
	if s := shots[0]; s.TimeMs != 19000 || s.SteamID != int64(alice) || s.Weapon != "glock" || !s.Speed.Valid || s.Speed.Float64 != 12 ||
		s.MaxSpeed != 240 || !s.OnGround || s.Crouched || !s.EnemyInView {
		t.Errorf("first shot = %+v", s)
	}
	if shots[1].Speed.Valid {
		t.Errorf("unknown speed read as %v", shots[1].Speed.Float64)
	}

	if err := st.SaveFile(ctx, File{Path: "/a.dem", Size: 1, ModifiedAt: time.Now(), DemoID: id}); err != nil {
		t.Fatal(err)
	}
	src, err := st.TraceSourceOf(ctx, id)
	if err != nil || src.Path != "/a.dem" || src.ParserVersion != 7 || src.ParsedAt == 0 {
		t.Fatalf("source = %+v, %v", src, err)
	}
	if _, ok, err := st.SpeedTraces(ctx, id, 1); ok || err != nil {
		t.Fatalf("traces before reading: ok %v, %v", ok, err)
	}
	trace := SpeedTrace{SteamID: int64(alice), StartMs: 500, Rate: 32, Samples: []byte{0, 100, 255}}
	rounds := []RoundTraces{{Seq: 0, Number: 1}, {Seq: 1, Number: 1, Traces: []SpeedTrace{trace}}}

	// Rounds that don't line up with the stored ones aren't saved.
	if err := st.SaveSpeedTraces(ctx, src, rounds[1:]); !errors.Is(err, ErrRoundsChanged) {
		t.Errorf("one round of two: %v, want ErrRoundsChanged", err)
	}
	wrong := []RoundTraces{rounds[0], {Seq: 1, Number: 2}}
	if err := st.SaveSpeedTraces(ctx, src, wrong); !errors.Is(err, ErrRoundsChanged) {
		t.Errorf("another round number: %v, want ErrRoundsChanged", err)
	}
	// Parsed again since: nothing is saved.
	stale := src
	stale.ParsedAt--
	if err := st.SaveSpeedTraces(ctx, stale, rounds); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, `SELECT COUNT(*) FROM speed_traces`); n != 0 {
		t.Errorf("stale save stored %d traces", n)
	}

	if err := st.SaveSpeedTraces(ctx, src, rounds); err != nil {
		t.Fatal(err)
	}
	traces, ok, err := st.SpeedTraces(ctx, id, 1)
	if err != nil || !ok || len(traces) != 1 || traces[0].StartMs != 500 || string(traces[0].Samples) != string(trace.Samples) {
		t.Fatalf("traces = %+v, %v, %v", traces, ok, err)
	}
	if traces, ok, err := st.SpeedTraces(ctx, id, 0); err != nil || !ok || len(traces) != 0 {
		t.Errorf("round without traces = %+v, %v, %v; want none, read", traces, ok, err)
	}
	// Saving again replaces them.
	if err := st.SaveSpeedTraces(ctx, src, rounds); err != nil {
		t.Fatal(err)
	}
	if n := count(t, st, `SELECT COUNT(*) FROM speed_traces`); n != 1 {
		t.Errorf("%d traces after saving twice, want 1", n)
	}

	// A reparse drops the traces with the rounds; shots are replaced.
	if err := st.SaveParse(ctx, id, testResult(7, "alice")); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.SpeedTraces(ctx, id, 1); ok || err != nil {
		t.Errorf("traces after a reparse: ok %v, %v", ok, err)
	}
	if n := count(t, st, `SELECT COUNT(*) FROM shots`); n != 2 {
		t.Errorf("%d shots after a reparse, want 2", n)
	}
}
