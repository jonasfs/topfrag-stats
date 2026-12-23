package parser

import (
	"encoding/csv"
	"math"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestAimMatchesProbe parses $TFPARSER_TEST_AIM (a CS2 demo) and compares each player's aim
// encounters with the research probe's output for it ($TFPARSER_TEST_AIM_PROBE, from
// the spotted research probe, filtered as its rank analysis does): the counts and medians the
// research found going with rank. The probe also counts encounters between a round's end and the
// next start, so counts may differ slightly.
func TestAimMatchesProbe(t *testing.T) {
	demo, probe := os.Getenv("TFPARSER_TEST_AIM"), os.Getenv("TFPARSER_TEST_AIM_PROBE")
	if demo == "" || probe == "" {
		t.Skip("set TFPARSER_TEST_AIM to a CS2 demo and TFPARSER_TEST_AIM_PROBE to the spotted probe's output for it")
	}
	res, err := Parse(demo)
	if err != nil {
		t.Fatal(err)
	}
	type vals struct{ placement, height, ttd []float64 }
	ours, theirs := map[uint64]*vals{}, map[uint64]*vals{}
	get := func(m map[uint64]*vals, id uint64) *vals {
		if m[id] == nil {
			m[id] = &vals{}
		}
		return m[id]
	}
	for _, r := range res.GetRounds() {
		if r.GetRestored() {
			continue
		}
		for _, a := range r.GetAimEncounters() {
			v := get(ours, a.GetSteamId())
			v.placement = append(v.placement, float64(a.GetPlacement()))
			if a.Height != nil {
				v.height = append(v.height, float64(a.GetHeight()))
			}
			if a.TimeToDamage != nil {
				v.ttd = append(v.ttd, float64(a.GetTimeToDamage().AsDuration().Milliseconds()))
			}
		}
	}
	f, err := os.Open(probe)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	cr := csv.NewReader(f)
	cr.Comma, cr.LazyQuotes = '\t', true
	rows, err := cr.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	col := map[string]int{}
	for i, c := range rows[0] {
		col[c] = i
	}
	out := []string{"knife", "Knife", "Grenade", "grenade", "Molotov", "Incendiary", "Flashbang", "Decoy", "C4", "Zeus", "Bayonet",
		"Karambit", "Daggers", "Smoke"}
	scoped := []string{"AWP", "SSG 08", "SCAR-20", "G3SG1"}
	num := func(r []string, c string) float64 { v, _ := strconv.ParseFloat(r[col[c]], 64); return v }
	for _, r := range rows[1:] {
		w := r[col["weapon"]]
		if w == "" || slices.Contains(scoped, w) || slices.ContainsFunc(out, func(g string) bool { return strings.Contains(w, g) }) ||
			r[col["player_blind"]] == "1" || num(r, "distance") <= 150 || num(r, "seen_ticks")*1000/num(r, "tickrate") < 100 {
			continue
		}
		id, _ := strconv.ParseUint(r[col["player"]], 10, 64)
		v := get(theirs, id)
		a := num(r, "angle")
		v.placement = append(v.placement, math.Min(a, 90))
		if a < 45 {
			v.height = append(v.height, math.Abs(num(r, "pitch_err")))
		}
		if d := num(r, "damage_ticks"); d >= 0 {
			v.ttd = append(v.ttd, math.Min(math.Round(d*1000/num(r, "tickrate")), 2000))
		}
	}
	med := func(x []float64) float64 {
		if len(x) == 0 {
			return math.NaN()
		}
		x = slices.Clone(x)
		slices.Sort(x)
		if len(x)%2 == 1 {
			return x[len(x)/2]
		}
		return (x[len(x)/2-1] + x[len(x)/2]) / 2
	}
	var nOurs, nTheirs int
	for id, th := range theirs {
		o := ours[id]
		if o == nil {
			t.Errorf("%d: no encounters; the probe has %d", id, len(th.placement))
			continue
		}
		nOurs += len(o.placement)
		nTheirs += len(th.placement)
		t.Logf("%d: encounters %d / %d, placement %.2f / %.2f, height %.2f / %.2f, ttd %.0f / %.0f", id, len(o.placement), len(th.placement),
			med(o.placement), med(th.placement), med(o.height), med(th.height), med(o.ttd), med(th.ttd))
		if d := math.Abs(float64(len(o.placement)-len(th.placement))) / float64(len(th.placement)); d > 0.1 {
			t.Errorf("%d: %d encounters, the probe %d", id, len(o.placement), len(th.placement))
		}
		if d := math.Abs(med(o.placement) - med(th.placement)); d > 0.3 {
			t.Errorf("%d: placement %.2f, the probe %.2f", id, med(o.placement), med(th.placement))
		}
	}
	t.Logf("all: %d encounters, the probe %d", nOurs, nTheirs)
}
