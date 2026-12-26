package store

import (
	"context"
	"testing"
)

// The latest downloads: parsed ones only, newest first, scored from the player's side.
func TestLatestDownloads(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	for i, name := range []string{"one", "two", "not parsed"} {
		id, _, err := st.AddDemo(ctx, []byte(name))
		if err != nil {
			t.Fatal(err)
		}
		if i < 2 {
			if err := st.SaveParse(ctx, id, testResult(1, "alice")); err != nil {
				t.Fatal(err)
			}
			if _, err := st.write.Exec(`INSERT INTO matches (id, primary_demo) VALUES (?, ?)`, 10+i, id); err != nil {
				t.Fatal(err)
			}
			if _, err := st.write.Exec(`UPDATE demos SET match_id = ? WHERE id = ?`, 10+i, id); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := st.write.Exec(`INSERT INTO downloads (share_code, match_id, state, at, demo_id) VALUES (?, 1, 1, ?, ?)`, name, 1000+i, id); err != nil {
			t.Fatal(err)
		}
	}
	got, err := st.LatestDownloads(ctx, int64(alice), 3)
	if err != nil || len(got) != 2 || got[0].MatchID != 11 || got[1].MatchID != 10 || got[0].Map != "de_nuke" || got[0].OwnScore != 1 || got[0].EnemyScore != 0 {
		t.Fatalf("alice: %+v, %v", got, err)
	}
	got, err = st.LatestDownloads(ctx, int64(carol), 1)
	if err != nil || len(got) != 1 || got[0].OwnScore != 0 || got[0].EnemyScore != 1 {
		t.Fatalf("carol: %+v, %v", got, err)
	}
}
