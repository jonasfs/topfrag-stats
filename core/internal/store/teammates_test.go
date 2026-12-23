package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// TestTeammates: bob is on alice's team in 5 matches (a regular by history), carol in 1, and alice
// plays 1 match with neither.
func TestTeammates(t *testing.T) {
	ctx := context.Background()
	st := openTest(t)
	add := func(i int, aliceTeam, bobTeam, carolTeam int32) {
		t.Helper()
		res := testResult(1, "alice")
		res.Players[0].Team, res.Players[1].Team, res.Players[2].Team = aliceTeam, bobTeam, carolTeam
		for _, r := range res.Rounds {
			r.Signature = uint64(i+1) << 40 // a different match each time
			for _, p := range r.Players {
				switch p.SteamId {
				case alice:
					p.Team = aliceTeam
				case bob:
					p.Team = bobTeam
				case carol:
					p.Team = carolTeam
				}
			}
		}
		id, _, _ := st.AddDemo(ctx, []byte(fmt.Sprint("demo", i)))
		if err := st.SaveParse(ctx, id, res); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Group(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 5 {
		add(i, 0, 0, 1)
	}
	add(5, 0, 1, 0) // carol with alice, bob against
	add(6, 0, 1, 1) // alice alone

	check := func(name string, members []int64, solo int) {
		t.Helper()
		tm, err := st.Teammates(ctx, MatchFilter{Perspective: alice})
		if err != nil {
			t.Fatal(err)
		}
		var got []int64
		for _, m := range tm.Members {
			got = append(got, m.SteamID)
		}
		if fmt.Sprint(got) != fmt.Sprint(members) || tm.Solo.Matches != solo {
			t.Errorf("%s: members %v, solo %d; want %v, %d", name, got, tm.Solo.Matches, members, solo)
		}
		rows, _, err := st.ListMatches(ctx, MatchFilter{Perspective: alice, Solo: true}, SortDate, false, 0, 50)
		if err != nil || len(rows) != solo {
			t.Errorf("%s: solo filter lists %d, %v", name, len(rows), err)
		}
	}
	check("from history", []int64{bob}, 2)

	tm, _ := st.Teammates(ctx, MatchFilter{Perspective: alice})
	if b := tm.Members[0]; b.Matches != 5 || b.Wins != 5 || b.RoundsWon != 5 || b.Kills != 5 || tm.FromFriends {
		t.Errorf("bob's row: %+v", tm)
	}

	// With a readable friends list, friends who've been on her team: carol only.
	now := time.Now()
	if err := st.SaveFriends(ctx, alice, FriendsRead, []Friend{{SteamID: carol, Since: now}, {SteamID: 76561198000000099, Since: now}}, now); err != nil {
		t.Fatal(err)
	}
	check("from friends", []int64{carol}, 6)
	if tm, _ := st.Teammates(ctx, MatchFilter{Perspective: alice}); !tm.FromFriends {
		t.Error("not marked as from friends")
	}

	// A private list falls back to the history; hiding bob leaves nobody.
	if err := st.SaveFriends(ctx, alice, FriendsPrivate, nil, now); err != nil {
		t.Fatal(err)
	}
	check("private list", []int64{bob}, 2)
	if err := st.SetTeammateHidden(ctx, alice, bob, true); err != nil {
		t.Fatal(err)
	}
	check("bob hidden", nil, 7)
	if tm, _ := st.Teammates(ctx, MatchFilter{Perspective: alice}); len(tm.Hidden) != 1 || !tm.FriendsPrivate {
		t.Errorf("hidden: %+v", tm)
	}
	if err := st.SetTeammateHidden(ctx, alice, bob, false); err != nil {
		t.Fatal(err)
	}
	check("bob shown again", []int64{bob}, 2)

	// With recent form, the solo row counts the solo ones among the last n matches.
	recent, err := st.Teammates(ctx, MatchFilter{Perspective: alice, Recent: 3})
	if err != nil || recent.Solo.Matches > 3 {
		t.Errorf("solo among the 3 most recent: %+v, %v", recent.Solo, err)
	}
}
