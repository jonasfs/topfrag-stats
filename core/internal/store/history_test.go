package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openHistory(t *testing.T) (context.Context, *Store) {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return ctx, s
}

func (s *Store) mustExec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := s.write.Exec(sql, args...); err != nil {
		t.Fatal(sql, err)
	}
}

func (s *Store) one(t *testing.T, sql string, args ...any) (v int64) {
	t.Helper()
	if err := s.write.QueryRow(sql, args...).Scan(&v); err != nil {
		t.Fatal(sql, err)
	}
	return v
}

func historyMatch(at time.Time, kills int32) HistoryMatch {
	m := HistoryMatch{PlayedAt: at, MissedMatch: MissedMatch{Scores: [2]int32{13, 5}, Mode: 1, Map: "de_nuke", Game: 2}}
	for i := range int64(10) {
		hs := int32(4)
		m.Players = append(m.Players, MissedPlayer{SteamID: 100 + i, Team: int32(i / 5), Kills: kills + int32(i), Name: "p", Headshots: &hs})
	}
	return m
}

// TestHistoryAndCoordinator: a match both the history and the Game Coordinator tell about is one
// row, whichever came first, with the Game Coordinator's numbers and the history's map and names.
func TestHistoryAndCoordinator(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	info := &MissedMatch{Scores: [2]int32{12, 5}}
	for i := range int64(10) {
		info.Players = append(info.Players, MissedPlayer{SteamID: 100 + i, Team: int32(i / 5), Kills: 30, MVPs: 2})
	}
	for _, first := range []string{"history", "coordinator"} {
		ctx, s := openHistory(t)
		history := func() {
			// The second match has the same players 40 minutes later: another match.
			if _, err := s.ImportHistory(ctx, []HistoryMatch{historyMatch(at, 5), historyMatch(at.Add(40*time.Minute), 9)}); err != nil {
				t.Fatal(err)
			}
		}
		if first == "history" {
			history()
		}
		if err := s.RecordDownload(ctx, Download{ShareCode: "CSGO-a", MatchID: 7, PlayedAt: at, State: DownloadExpired, Summary: info}); err != nil {
			t.Fatal(err)
		}
		if first == "coordinator" {
			history()
		}
		history() // again: nothing new
		if n := s.one(t, `SELECT COUNT(*) FROM downloads`); n != 2 {
			t.Errorf("%s first: %d rows, want 2", first, n)
		}
		if n := s.one(t, `SELECT COUNT(*) FROM downloads x JOIN download_players p USING (share_code) WHERE share_code = 'CSGO-a' AND state = ?
			AND map = 'de_nuke' AND mode = 1 AND score0 = 12 AND p.kills = 30 AND p.mvps = 2 AND p.name = 'p' AND p.headshots = 4`, DownloadExpired); n != 10 {
			t.Errorf("%s first: %d players of the merged match, want 10", first, n)
		}
	}
}

// TestHistoryDemo: a match with its demo in the library isn't listed again, and a demo with a
// guessed date gets Steam's; other matches of the same players stay.
func TestHistoryDemo(t *testing.T) {
	// Every column a demo_players row needs, zero but for the ones here.
	playerCols, playerZeros := "demo_id, steam_id, team, kills, name", "?, ?, ?, ?, 'p'"
	{
		_, s := openHistory(t)
		rows, err := s.read.Query(`SELECT name FROM pragma_table_info('demo_players') WHERE "notnull" = 1 AND dflt_value IS NULL
			AND name NOT IN ('demo_id', 'steam_id', 'team', 'kills', 'name')`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var c string
			if err := rows.Scan(&c); err != nil {
				t.Fatal(err)
			}
			playerCols, playerZeros = playerCols+", "+c, playerZeros+", 0"
		}
		rows.Close()
	}
	at := time.Date(2021, 3, 1, 20, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		demoAt  time.Time
		source  int
		mapName string
		kills   int32
		linked  bool
		dated   bool
	}{
		{"Valve's date", at.Add(time.Second), DateFromInfo, "de_nuke", 5, true, false},
		{"Valve's date, the match before", at.Add(-45 * time.Minute), DateFromInfo, "de_nuke", 9, false, false},
		{"file date a month off", at.AddDate(0, 1, 0), DateFromModified, "de_nuke", 6, true, true},
		{"file date close, other kills", at.Add(time.Hour), DateFromModified, "de_nuke", 30, true, true},
		{"a wrong Valve date, all else the same", at.AddDate(0, 0, 4), DateFromInfo, "de_nuke", 5, true, true},
		{"file date a week off, same map, other kills", at.AddDate(0, 0, 7), DateFromModified, "de_nuke", 30, true, true},
		{"file date a month off, other kills", at.AddDate(0, 1, 0), DateFromModified, "de_nuke", 30, false, false},
		{"another map", at, DateFromModified, "de_mirage", 5, false, false},
	} {
		for _, demoFirst := range []bool{true, false} {
			ctx, s := openHistory(t)
			demo, _, err := s.AddDemo(ctx, []byte("demo"))
			if err != nil {
				t.Fatal(err)
			}
			parse := func() {
				s.mustExec(t, `UPDATE demos SET status = ?, map = ?, game = 1, played_at = ?, date_source = ? WHERE id = ?`, DemoParsed, tc.mapName, tc.demoAt.UnixMilli(), tc.source, demo)
				for i := range int64(10) {
					s.mustExec(t, `INSERT INTO players (steam_id, name) VALUES (?, 'p')`, 100+i)
					s.mustExec(t, `INSERT INTO demo_players (`+playerCols+`) VALUES (`+playerZeros+`)`, demo, 100+i, i/5, int64(tc.kills)+i)
				}
				if _, err := s.Group(ctx, demo); err != nil {
					t.Fatal(err)
				}
			}
			if demoFirst {
				parse()
			}
			res, err := s.ImportHistory(ctx, []HistoryMatch{historyMatch(at, 5)})
			if err != nil {
				t.Fatal(err)
			}
			if !demoFirst {
				parse()
			} else if (res.Added == 0) != tc.linked || (res.Dated == 1) != tc.dated {
				t.Errorf("%s: result %+v", tc.name, res)
			}
			if linked := s.one(t, `SELECT COUNT(*) FROM downloads WHERE demo_id = ?`, demo) == 1; linked != tc.linked {
				t.Errorf("%s, demo first %v: linked %v", tc.name, demoFirst, linked)
			}
			want := tc.demoAt
			if tc.dated {
				want = at
			}
			if got := s.one(t, `SELECT m.played_at FROM matches m JOIN demos d ON d.match_id = m.id WHERE d.id = ?`, demo); got != want.UnixMilli() {
				t.Errorf("%s, demo first %v: the match is dated %v, want %v", tc.name, demoFirst, time.UnixMilli(got).UTC(), want)
			}
		}
	}
}
