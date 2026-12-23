package worker

import (
	"bufio"
	"context"
	"os"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protodelim"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
)

// fakeRoster answers each path with one player, except "crash.dem" (it exits) and "hang.dem".
func fakeRoster(string) {
	out := bufio.NewWriter(os.Stdout)
	in := bufio.NewScanner(os.Stdin)
	for in.Scan() {
		switch in.Text() {
		case "crash.dem":
			os.Exit(2)
		case "hang.dem":
			time.Sleep(time.Hour)
		}
		protodelim.MarshalTo(out, &parsev1.Roster{Path: in.Text(), Players: []*parsev1.RosterPlayer{{SteamId: 1, Name: in.Text()}}})
		out.Flush()
	}
}

func TestRosters(t *testing.T) {
	t.Setenv("TFPARSER_FAKE_WORKER", "roster")
	o := Options{Worker: os.Args[0]}
	run := func(paths ...string) (int, []string) {
		t.Helper()
		var got []string
		n, err := o.Rosters(context.Background(), paths, func(r *parsev1.Roster) {
			got = append(got, r.GetPlayers()[0].GetName())
		})
		if err != nil {
			t.Fatal(err)
		}
		return n, got
	}
	if n, got := run("a.dem", "b.dem", "c.dem"); n != 3 || len(got) != 3 || got[2] != "c.dem" {
		t.Errorf("all answered: %d %v", n, got)
	}
	if n, got := run("a.dem", "crash.dem", "c.dem"); n != 1 || len(got) != 1 {
		t.Errorf("crash: %d %v", n, got)
	}
	if testing.Short() {
		return
	}
	start := time.Now()
	if n, _ := run("a.dem", "hang.dem"); n != 1 || time.Since(start) > rosterTimeout+5*time.Second {
		t.Errorf("hang: %d answered after %v", n, time.Since(start))
	}
}
