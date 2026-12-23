package match

import (
	"math"
	"testing"
	"time"
)

// TestAim drives the encounter rules tick by tick at 64 ticks a second.
func TestAim(t *testing.T) {
	a := Player{SteamID: 1, Name: "a", Side: SideCT}
	e := Player{SteamID: 2, Name: "e", Side: SideT}
	tick := time.Second / 64
	// a at the origin, e 1,000 units along x at eye height: looking straight at e is yaw 0, pitch 0.
	view := func(spotted bool, yaw, pitch float64, weapon string, blind bool) []AimView {
		va := AimView{Player: a, Yaw: yaw, Pitch: pitch, Weapon: weapon, Blind: blind}
		if spotted {
			va.Spotted = []uint64{e.SteamID}
		}
		return []AimView{va, {Player: e, Eyes: Vector{1000, 0, 0}, Weapon: "ak47"}}
	}
	type step struct {
		ticks int
		views []AimView
	}
	run := func(steps []step, after func(b *Builder)) []AimRecord {
		b := NewBuilder()
		b.RoundStart(0, []Player{a, e}, 0, 0)
		now := time.Duration(0)
		for _, s := range steps {
			for i := 0; i < s.ticks; i++ {
				now += tick
				b.SetTime(now)
				b.AimFrame(s.views)
			}
		}
		if after != nil {
			after(b)
		}
		b.RoundEnd(SideCT, EndElimination)
		return b.Finish().Rounds[0].Aims
	}
	on := view(true, 10, -5, "ak47", false) // 10° to the side, crosshair 5° too high
	off := view(false, 10, -5, "ak47", false)

	t.Run("one encounter", func(t *testing.T) {
		got := run([]step{{20, on}, {40, off}}, nil)
		if len(got) != 1 {
			t.Fatalf("encounters %v", got)
		}
		g := got[0]
		if math.Abs(g.Placement-11.17) > 0.05 || math.Abs(g.Height-5) > 0.01 || g.TimeToDamage >= 0 || g.Weapon != "ak47" {
			t.Errorf("got %+v", g)
		}
	})
	t.Run("a short gap continues it, a long one starts another", func(t *testing.T) {
		// 10 ticks off (156 ms) keeps it open; 40 ticks (625 ms) closes it after 250 ms and the
		// flag coming back after more than 500 ms starts a second one.
		if got := run([]step{{20, on}, {10, off}, {20, on}, {40, off}, {20, on}}, nil); len(got) != 2 {
			t.Errorf("encounters %d, want 2", len(got))
		}
	})
	t.Run("back within half a second: no new encounter", func(t *testing.T) {
		// Closed after 250 ms off, but the flag returns at 375 ms: not a new sighting.
		if got := run([]step{{20, on}, {24, off}, {20, on}}, nil); len(got) != 1 {
			t.Errorf("encounters %d, want 1", len(got))
		}
	})
	t.Run("too short", func(t *testing.T) {
		if got := run([]step{{5, on}, {40, off}}, nil); len(got) != 0 { // 4 ticks seen: 62 ms
			t.Errorf("encounters %v", got)
		}
	})
	t.Run("not counted", func(t *testing.T) {
		for name, v := range map[string][]AimView{
			"awp":   view(true, 0, 0, "awp", false),
			"knife": view(true, 0, 0, "knife", false),
			"none":  view(true, 0, 0, "", false),
			"blind": view(true, 0, 0, "ak47", true),
		} {
			if got := run([]step{{20, v}, {40, off}}, nil); len(got) != 0 {
				t.Errorf("%s: %v", name, got)
			}
		}
		close := view(true, 0, 0, "ak47", false)
		close[1].Eyes = Vector{100, 0, 0}
		if got := run([]step{{20, close}}, nil); len(got) != 0 {
			t.Errorf("closer than 150 units: %v", got)
		}
		far := view(true, 0, 0, "ak47", false)
		far[1].Eyes = Vector{5000, 0, 0}
		if got := run([]step{{20, far}}, nil); len(got) != 0 {
			t.Errorf("farther than 4,000 units: %v", got)
		}
	})
	t.Run("time to damage, then the kill closes it", func(t *testing.T) {
		got := run([]step{{20, on}}, func(b *Builder) {
			b.Damage(a, e, 27, "knife") // not a gun: doesn't count
			b.SetTime(b.now + 100*time.Millisecond)
			b.Damage(a, e, 27, "ak47")
			b.Damage(a, e, 100, "ak47") // only the first
			b.Kill(Kill{Killer: a, Victim: e, Weapon: "ak47"})
			b.SetTime(b.now + tick)
			b.AimFrame(view(true, 0, 0, "ak47", false)) // e is dead: the adapter wouldn't send them
		})
		if len(got) != 1 {
			t.Fatalf("encounters %v", got)
		}
		want := 20*tick - tick + 100*time.Millisecond // from its first tick
		if got[0].TimeToDamage != want {
			t.Errorf("time to damage %v, want %v", got[0].TimeToDamage, want)
		}
	})
	t.Run("height only under 45°", func(t *testing.T) {
		got := run([]step{{20, view(true, 60, 0, "ak47", false)}, {40, off}}, nil)
		if len(got) != 1 || !math.IsNaN(got[0].Height) || math.Abs(got[0].Placement-60) > 0.01 {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("round end closes it", func(t *testing.T) {
		if got := run([]step{{20, on}}, nil); len(got) != 1 {
			t.Errorf("encounters %v", got)
		}
	})
}
