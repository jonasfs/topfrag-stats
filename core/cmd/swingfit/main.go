// Command swingfit fits the round swing model on a TopFrag Stats database and prints how well it
// holds up: on rounds it didn't see, against simpler tables, and per situation. Development only.
package main

import (
	"context"
	"database/sql"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"sort"
	"strings"

	_ "modernc.org/sqlite"

	"topfrag.org/tfparser/core/internal/swing"
)

func main() {
	dbPath := flag.String("db", "", "tfparser.db to read (opened read-only)")
	lambda := flag.Float64("lambda", 1, "L2 penalty")
	emit := flag.String("emit", "", "write the starter model, fitted on every round, to this Go file")
	priorTest := flag.Bool("prior", false, "compare small libraries fitted with and without the starter model")
	flag.Parse()
	db, err := sql.Open("sqlite", "file:"+*dbPath+"?mode=ro")
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	rounds, err := swing.LoadRounds(ctx, db, swing.Load{Hits: true})
	if err != nil {
		log.Fatal(err)
	}
	if *emit != "" {
		m, err := swing.Fit(swing.Samples(rounds), nil, *lambda)
		if err != nil {
			log.Fatal(err)
		}
		writeStarter(*emit, m, len(rounds))
		return
	}
	if *priorTest {
		priorReport(rounds)
		return
	}
	// One demo in five held out, whole demos so a match's rounds don't leak into training.
	var train, test []*swing.Round
	for _, r := range rounds {
		if r.Demo%5 == 0 {
			test = append(test, r)
		} else {
			train = append(train, r)
		}
	}
	fmt.Printf("rounds: %d (train %d, test %d)\n", len(rounds), len(train), len(test))
	samples := swing.Samples(train)
	fmt.Printf("training states: %d\n", len(samples))
	m, err := swing.Fit(samples, nil, *lambda)
	if err != nil {
		log.Fatal(err)
	}

	tys, tstates := states(test)
	txs := tstates
	base := newAliveTable(train)
	var ll, llBase, brier float64
	for i, s := range tstates {
		p := m.Prob(s)
		pb := base.prob(s)
		ll += logLoss(p, tys[i])
		llBase += logLoss(pb, tys[i])
		brier += sq(p - b2f(tys[i]))
	}
	n := float64(len(txs))
	fmt.Printf("\nheld-out states: %d\n  log loss: model %.4f, alive counts only %.4f, coin flip %.4f\n  Brier: %.4f\n",
		len(txs), ll/n, llBase/n, math.Ln2, brier/n)

	fmt.Println("\ncalibration on held-out states (predicted CT win -> actual):")
	type bin struct{ n, wins, sum float64 }
	bins := make([]bin, 10)
	for i, s := range tstates {
		p := m.Prob(s)
		b := min(int(p*10), 9)
		bins[b].n++
		bins[b].sum += p
		bins[b].wins += b2f(tys[i])
	}
	for i, b := range bins {
		if b.n > 0 {
			fmt.Printf("  %3d-%3d%%: predicted %5.1f%%, actual %5.1f%%  (%d states)\n", i*10, i*10+10, 100*b.sum/b.n, 100*b.wins/b.n, int(b.n))
		}
	}

	fmt.Println("\nround start, CT win by equipment difference (held out): actual vs model")
	type acc struct{ n, wins, pred float64 }
	eq := map[int]*acc{}
	for _, r := range test {
		start, _ := swing.Replay(r)
		d := (start.Equipment[swing.CT] - start.Equipment[swing.T]) / 5000 * 5000
		d = max(-20000, min(20000, d))
		if eq[d] == nil {
			eq[d] = &acc{}
		}
		eq[d].n++
		eq[d].wins += b2f(r.CTWon)
		eq[d].pred += m.Prob(start)
	}
	var keys []int
	for k := range eq {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	for _, k := range keys {
		a := eq[k]
		fmt.Printf("  %+6d: actual %5.1f%%, model %5.1f%%  (%d rounds)\n", k, 100*a.wins/a.n, 100*a.pred/a.n, int(a.n))
	}

	fmt.Println("\nafter the plant, CT win by CTs alive v Ts alive (held out): actual / model")
	pl := map[[2]int]*acc{}
	for i, s := range tstates {
		if !s.Planted {
			continue
		}
		k := [2]int{s.Alive[swing.CT], s.Alive[swing.T]}
		if pl[k] == nil {
			pl[k] = &acc{}
		}
		pl[k].n++
		pl[k].wins += b2f(tys[i])
		pl[k].pred += m.Prob(s)
	}
	for ct := 5; ct >= 1; ct-- {
		line := fmt.Sprintf("  CT %d:", ct)
		for t := 5; t >= 0; t-- {
			if a := pl[[2]int{ct, t}]; a != nil && a.n >= 30 {
				line += fmt.Sprintf("  %dv%d %3.0f/%3.0f", ct, t, 100*a.wins/a.n, 100*a.pred/a.n)
			}
		}
		fmt.Println(line)
	}

	report(ctx, db, m, rounds)

	names := []string{"equipment diff", "CT eq/player", "T eq/player", "CT AWPs", "T AWPs",
		"since plant", "kit", "kit x since plant", "kits", "elapsed", "elapsed^2", "elapsed x (T-CT alive)", "CSGO"}
	fmt.Println("\nweights of the adjustments:")
	for i, name := range names {
		fmt.Printf("  %-24s %+.3f\n", name, m.Weights[len(m.Weights)-len(names)+i])
	}
}

// states lists the clean rounds' non-terminal states and the winners, as Samples does.
func states(rounds []*swing.Round) (ys []bool, out []swing.State) {
	for _, r := range rounds {
		if !r.Clean {
			continue
		}
		start, steps := swing.Replay(r)
		all := []swing.State{start}
		for _, st := range steps {
			all = append(all, st.After)
		}
		for _, s := range all {
			if _, decided := s.Terminal(); !decided {
				out = append(out, s)
				ys = append(ys, r.CTWon)
			}
		}
	}
	return ys, out
}

// priorReport fits small libraries (the first n demos of the training part) with and without the
// starter model as prior, the starter fitted on the remaining training demos, and compares their
// held-out log loss.
func priorReport(rounds []*swing.Round) {
	var test []*swing.Round
	byDemo := map[int64][]*swing.Round{}
	var demos []int64
	for _, r := range rounds {
		if r.Demo%5 == 0 {
			test = append(test, r)
			continue
		}
		if byDemo[r.Demo] == nil {
			demos = append(demos, r.Demo)
		}
		byDemo[r.Demo] = append(byDemo[r.Demo], r)
	}
	half := len(demos) / 2
	var big []*swing.Round
	for _, d := range demos[half:] {
		big = append(big, byDemo[d]...)
	}
	starter, err := swing.Fit(swing.Samples(big), nil, 1)
	if err != nil {
		log.Fatal(err)
	}
	ts := swing.Samples(test)
	loss := func(m *swing.Model) float64 {
		l := 0.0
		for _, s := range ts {
			l += logLoss(s.Prob(m), s.CTWon)
		}
		return l / float64(len(ts))
	}
	fmt.Printf("starter alone: %.4f\n", loss(starter))
	for _, n := range []int{5, 20, 50, 150, 400, half} {
		var small []*swing.Round
		for _, d := range demos[:min(n, half)] {
			small = append(small, byDemo[d]...)
		}
		ss := swing.Samples(small)
		line := fmt.Sprintf("%4d demos:", n)
		for _, lam := range []float64{1, 10, 30, 100, 300} {
			m, err := swing.Fit(ss, starter, lam)
			if err != nil {
				log.Fatal(err)
			}
			line += fmt.Sprintf("  prior %g %.4f", lam, loss(m))
		}
		if m, err := swing.Fit(ss, nil, 1); err == nil {
			line += fmt.Sprintf("  | none %.4f", loss(m))
		}
		fmt.Println(line)
	}
}

func writeStarter(path string, m *swing.Model, rounds int) {
	var b strings.Builder
	fmt.Fprintf(&b, "// Code generated by swingfit -emit; DO NOT EDIT.\n\npackage swing\n\n")
	fmt.Fprintf(&b, "// Starter is the model shipped with the app: fitted on %d rounds of the developer's library,\n", rounds)
	fmt.Fprintf(&b, "// weights only. Each library's own fit is pulled toward it.\nvar Starter = &Model{Weights: []float64{\n")
	for i, w := range m.Weights {
		if i%6 == 0 {
			b.WriteString("\t")
		}
		fmt.Fprintf(&b, "%.6f,", w)
		if i%6 == 5 || i == len(m.Weights)-1 {
			b.WriteString("\n")
		} else {
			b.WriteString(" ")
		}
	}
	b.WriteString("}}\n")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		log.Fatal(err)
	}
}

// aliveTable is the baseline: CT's win rate per alive pair and plant, from the training rounds.
type aliveTable map[[3]int][2]float64

func newAliveTable(rounds []*swing.Round) aliveTable {
	t := aliveTable{}
	ys, states := states(rounds)
	for i, s := range states {
		k := key(s)
		v := t[k]
		v[0]++
		v[1] += b2f(ys[i])
		t[k] = v
	}
	return t
}

func (t aliveTable) prob(s swing.State) float64 {
	v := t[key(s)]
	return (v[1] + 1) / (v[0] + 2)
}

func key(s swing.State) [3]int {
	p := 0
	if s.Planted {
		p = 1
	}
	return [3]int{s.Alive[swing.CT], s.Alive[swing.T], p}
}

func logLoss(p float64, y bool) float64 {
	p = math.Min(math.Max(p, 1e-6), 1-1e-6)
	if y {
		return -math.Log(p)
	}
	return -math.Log(1 - p)
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func sq(x float64) float64 { return x * x }

// report prints each regular player's swing per round next to their K/D and ADR, and what kills
// are worth in a few situations.
func report(ctx context.Context, db *sql.DB, m *swing.Model, rounds []*swing.Round) {
	type stat struct {
		rounds, kills, deaths, damage int
		swing, plants, defuses        float64
	}
	st := map[int64]*stat{}
	get := func(id int64) *stat {
		if st[id] == nil {
			st[id] = &stat{}
		}
		return st[id]
	}
	// Kills' swing for the killer's side by situation.
	type acc struct {
		n   int
		sum float64
	}
	ctx2 := map[string]*acc{}
	add := func(k string, v float64) {
		if ctx2[k] == nil {
			ctx2[k] = &acc{}
		}
		ctx2[k].n++
		ctx2[k].sum += v
	}
	type bacc struct {
		n         int
		sum, prob float64
	}
	brk := map[string]*bacc{}
	addB := func(k string, v, own float64) {
		if brk[k] == nil {
			brk[k] = &bacc{}
		}
		brk[k].n++
		brk[k].sum += v
		brk[k].prob += own
	}
	for _, r := range rounds {
		for _, p := range r.Players {
			get(p.SteamID).rounds++
		}
		for _, h := range r.Hits {
			get(h.Attacker).damage += h.Health
		}
		for _, c := range swing.Credits(m, r) {
			s := get(c.SteamID)
			s.swing += c.Swing
			switch c.Kind {
			case swing.PlantCredit:
				s.plants += c.Swing
			case swing.DefuseCredit:
				s.defuses += c.Swing
			}
		}
		_, steps := swing.Replay(r)
		side := map[int64]int{}
		for _, p := range r.Players {
			side[p.SteamID] = p.Side
		}
		first := true
		for _, stp := range steps {
			e := stp.Event
			if e.Kind != swing.Kill || e.Player == 0 || side[e.Player] == side[e.Victim] {
				continue
			}
			get(e.Player).kills++
			get(e.Victim).deaths++
			pb, pa := m.Prob(stp.Before), m.Prob(stp.After)
			ks := side[e.Player]
			v := pa - pb
			own := pb
			if ks == swing.T {
				v, own = -v, 1-pb
			}
			eqDiff := stp.Before.Equipment[ks] - stp.Before.Equipment[3-ks]
			if !first && own >= 0.05 && own <= 0.95 && eqDiff <= 15000 {
				sd := "CT"
				if ks == swing.T {
					sd = "T "
				}
				ph := "before"
				if stp.Before.Planted {
					ph = "after "
				}
				addB(fmt.Sprintf("%s plant, %d alive, %s kills", ph, stp.Before.Alive[1]+stp.Before.Alive[2], sd), v, own)
			}
			switch {
			case first:
				add("opening kill", v)
			case own > 0.95:
				add("kill with the round already won (>95%)", v)
			case own < 0.05:
				add("kill in a lost round (<5%), e.g. 1v4", v)
			case eqDiff > 15000:
				add("kill on an eco ($15k+ ahead)", v)
			case stp.Before.Planted:
				add("kill after the plant", v)
			default:
				add("other kill", v)
			}
			first = false
		}
	}
	fmt.Println("\naverage swing of a kill, for the killer's side, by situation:")
	for _, k := range []string{"opening kill", "kill after the plant", "other kill", "kill on an eco ($15k+ ahead)",
		"kill with the round already won (>95%)", "kill in a lost round (<5%), e.g. 1v4"} {
		if a := ctx2[k]; a != nil {
			fmt.Printf("  %-40s %+5.1f points  (%d kills)\n", k, 100*a.sum/float64(a.n), a.n)
		}
	}

	fmt.Println("\nnon-opening kills by phase, players alive before the kill, killer side: swing / killer side's chance before")
	var bk []string
	for k := range brk {
		bk = append(bk, k)
	}
	sort.Strings(bk)
	for _, k := range bk {
		a := brk[k]
		if a.n >= 200 {
			fmt.Printf("  %-40s %+5.1f points  before %4.1f%%  (%d kills)\n", k, 100*a.sum/float64(a.n), 100*a.prob/float64(a.n), a.n)
		}
	}

	names := map[int64]string{}
	rows, err := db.QueryContext(ctx, `SELECT steam_id, COALESCE(steam_name, name) FROM players`)
	if err == nil {
		for rows.Next() {
			var id int64
			var n string
			if rows.Scan(&id, &n) == nil {
				names[id] = n
			}
		}
		rows.Close()
	}
	type row struct {
		id int64
		s  *stat
	}
	var list []row
	for id, s := range st {
		if s.rounds >= 400 {
			list = append(list, row{id, s})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].s.swing/float64(list[i].s.rounds) > list[j].s.swing/float64(list[j].s.rounds)
	})
	fmt.Printf("\nplayers with 400+ rounds (%d), by swing per round:\n", len(list))
	fmt.Printf("  %-20s %6s %7s %5s %5s %9s %9s\n", "player", "rounds", "swing", "K/D", "ADR", "plants", "defuses")
	var xs, ys, zs []float64
	for i, r := range list {
		s := r.s
		kd := float64(s.kills) / math.Max(float64(s.deaths), 1)
		adr := float64(s.damage) / float64(s.rounds)
		sw := 100 * s.swing / float64(s.rounds)
		xs, ys, zs = append(xs, sw), append(ys, kd), append(zs, adr)
		if i < 12 || i >= len(list)-5 {
			fmt.Printf("  %-20.20s %6d %+6.2f%% %5.2f %5.0f %+8.2f%% %+8.2f%%\n", names[r.id], s.rounds, sw, kd, adr,
				100*s.plants/float64(s.rounds), 100*s.defuses/float64(s.rounds))
		}
	}
	fmt.Printf("correlation of swing per round with K/D %.2f, with ADR %.2f\n", corr(xs, ys), corr(xs, zs))

	// Per player and match: how far swing goes beyond kills minus deaths.
	type pm struct {
		demo int64
		id   int64
	}
	sw, kd, rds := map[pm]float64{}, map[pm]float64{}, map[pm]int{}
	for _, r := range rounds {
		for _, p := range r.Players {
			rds[pm{r.Demo, p.SteamID}]++
		}
		for _, c := range swing.Credits(m, r) {
			sw[pm{r.Demo, c.SteamID}] += c.Swing
		}
		side := map[int64]int{}
		for _, p := range r.Players {
			side[p.SteamID] = p.Side
		}
		_, steps := swing.Replay(r)
		for _, stp := range steps {
			e := stp.Event
			if e.Kind == swing.Kill && e.Player != 0 && side[e.Player] != side[e.Victim] {
				kd[pm{r.Demo, e.Player}]++
				kd[pm{r.Demo, e.Victim}]--
			}
		}
	}
	var a1, a2 []float64
	for k, n := range rds {
		if n >= 16 {
			a1 = append(a1, sw[k]/float64(n))
			a2 = append(a2, kd[k]/float64(n))
		}
	}
	fmt.Printf("per player and match (%d): correlation of swing per round with (kills - deaths) per round %.2f\n", len(a1), corr(a1, a2))
}

func corr(a, b []float64) float64 {
	n := float64(len(a))
	var ma, mb float64
	for i := range a {
		ma += a[i] / n
		mb += b[i] / n
	}
	var sab, saa, sbb float64
	for i := range a {
		sab += (a[i] - ma) * (b[i] - mb)
		saa += (a[i] - ma) * (a[i] - ma)
		sbb += (b[i] - mb) * (b[i] - mb)
	}
	return sab / math.Sqrt(saa*sbb)
}
