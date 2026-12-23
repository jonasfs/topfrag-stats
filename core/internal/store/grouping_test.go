package store

import (
	"context"
	"testing"
	"time"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
)

// recording is a parse result for rounds first..last of a 24-round match; seed changes what
// happened in each round (its signature).
func recording(source parsev1.Source, first, last int32, seed uint64) *parsev1.ParseResult {
	res := &parsev1.ParseResult{
		ParserVersion: 1, Game: tfparserv1.Game_GAME_CS2, Map: "de_mirage", Source: source,
		FirstRecordedRound: first, LastRecordedRound: last,
	}
	for i := range 10 {
		res.Players = append(res.Players, &parsev1.Player{SteamId: uint64(76561198000000000 + i), Name: "p", Team: int32(i % 2), Totals: &parsev1.Totals{}})
	}
	for n := first; n <= last; n++ {
		res.Rounds = append(res.Rounds, &parsev1.Round{Number: n, ScoresAfter: []int32{0, 0}, Signature: seed*1000 + uint64(n)})
	}
	return res
}

type groupFixture struct {
	t  *testing.T
	st *Store
}

// demo saves a parsed demo and groups it, returning its ID and match.
func (f groupFixture) demo(name string, res *parsev1.ParseResult, playedAt time.Time, dateSource int) (int64, int64) {
	f.t.Helper()
	ctx := context.Background()
	id, _, err := f.st.AddDemo(ctx, []byte(name))
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.SetDemoDate(ctx, id, playedAt, dateSource); err != nil {
		f.t.Fatal(err)
	}
	return id, f.save(id, res)
}

func (f groupFixture) save(id int64, res *parsev1.ParseResult) int64 {
	f.t.Helper()
	ctx := context.Background()
	if err := f.st.SaveParse(ctx, id, res); err != nil {
		f.t.Fatal(err)
	}
	match, err := f.st.Group(ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return match
}

func (f groupFixture) primary(match int64) (id int64, manual bool) {
	f.t.Helper()
	if err := f.st.read.QueryRow(`SELECT primary_demo, primary_manual FROM matches WHERE id = ?`, match).Scan(&id, &manual); err != nil {
		f.t.Fatal(err)
	}
	return id, manual
}

func TestGroup(t *testing.T) {
	f := groupFixture{t, openTest(t)}
	day := time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)
	const server, pov = parsev1.Source_SOURCE_SERVER, parsev1.Source_SOURCE_POV

	// A player's recording first, then the server's: one match, the server's file primary.
	b, mb := f.demo("pov", recording(pov, 1, 24, 1), day, DateFromModified)
	a, ma := f.demo("server", recording(server, 1, 24, 1), day.Add(30*24*time.Hour), DateFromModified)
	if ma != mb {
		t.Fatalf("server and POV of one match: matches %d and %d", ma, mb)
	}
	if p, _ := f.primary(ma); p != a {
		t.Errorf("primary = %d, want the server's demo %d", p, a)
	}
	// Recorded from round 10: joins.
	if _, m := f.demo("partial", recording(server, 10, 24, 1), day, DateFromInfo); m != ma {
		t.Errorf("partial recording: match %d, want %d", m, ma)
	}
	if p, _ := f.primary(ma); p != a {
		t.Errorf("primary after the partial file = %d, want %d (more rounds)", p, a)
	}

	// Same players and map, a different game: separate.
	if _, m := f.demo("rematch", recording(server, 1, 24, 2), day, DateFromInfo); m == ma {
		t.Error("a different game was merged")
	}
	// Identical rounds but reliable dates days apart: separate.
	if _, m := f.demo("dated", recording(server, 1, 24, 1), day.Add(72*time.Hour), DateFromInfo); m == ma {
		t.Error("reliable dates 3 days apart were merged")
	}
	// The match's date is the best source among its files.
	var source int
	f.st.read.QueryRow(`SELECT date_source FROM matches WHERE id = ?`, ma).Scan(&source)
	if source != DateFromInfo {
		t.Errorf("match date source = %d, want .info", source)
	}

	// A pair the user split stays apart.
	ctx := context.Background()
	c, _, _ := f.st.AddDemo(ctx, []byte("split"))
	if _, err := f.st.write.Exec(`INSERT INTO never_merge VALUES (?, ?)`, min(a, c), max(a, c)); err != nil {
		t.Fatal(err)
	}
	if m := f.save(c, recording(server, 1, 24, 1)); m == ma {
		t.Error("never_merge pair was merged")
	}

	// The user picks the POV file; a new file doesn't change that.
	if _, err := f.st.write.Exec(`UPDATE matches SET primary_demo = ?, primary_manual = 1 WHERE id = ?`, b, ma); err != nil {
		t.Fatal(err)
	}
	f.demo("another copy", recording(server, 1, 24, 1), day, DateFromModified)
	if p, manual := f.primary(ma); p != b || !manual {
		t.Errorf("manual primary: %d (manual %v), want %d", p, manual, b)
	}

	// Reparsed, the POV file's rounds come out different: it leaves, and the manual pick with it.
	if m := f.save(b, recording(pov, 1, 24, 9)); m == ma {
		t.Error("reparsed file that no longer matches stayed")
	}
	if p, manual := f.primary(ma); p != a || manual {
		t.Errorf("after the manual primary left: %d (manual %v), want %d", p, manual, a)
	}
	// Reparsing a file that still matches keeps it where it is.
	if m := f.save(a, recording(server, 1, 24, 1)); m != ma {
		t.Errorf("reparse of a matching file moved it to %d", m)
	}
}

func TestGroupBridgesPartialRecordings(t *testing.T) {
	f := groupFixture{t, openTest(t)}
	day := time.Date(2026, 3, 1, 20, 0, 0, 0, time.UTC)
	const server = parsev1.Source_SOURCE_SERVER

	// Two halves recorded separately share no round: two matches, until the full file arrives.
	_, first := f.demo("first half", recording(server, 1, 12, 1), day, DateFromModified)
	_, second := f.demo("second half", recording(server, 13, 24, 1), day, DateFromModified)
	if first == second {
		t.Fatal("halves without shared rounds were merged")
	}
	full, m := f.demo("full", recording(server, 1, 24, 1), day, DateFromModified)
	var matches, members int
	f.st.read.QueryRow(`SELECT COUNT(*) FROM matches`).Scan(&matches)
	f.st.read.QueryRow(`SELECT COUNT(*) FROM demos WHERE match_id = ?`, m).Scan(&members)
	if matches != 1 || members != 3 {
		t.Errorf("after the full file: %d matches, %d files in its match; want 1 and 3", matches, members)
	}
	if p, _ := f.primary(m); p != full {
		t.Errorf("primary = %d, want the full file %d", p, full)
	}

	// Ungrouped lists parsed demos without a match.
	ctx := context.Background()
	if _, err := f.st.write.Exec(`UPDATE demos SET match_id = NULL WHERE id = ?`, full); err != nil {
		t.Fatal(err)
	}
	if ids, err := f.st.Ungrouped(ctx); err != nil || len(ids) != 1 || ids[0] != full {
		t.Errorf("ungrouped = %v, %v", ids, err)
	}
}
