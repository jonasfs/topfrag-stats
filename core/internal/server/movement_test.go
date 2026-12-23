package server

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/durationpb"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/parser/version"
	"topfrag.org/tfparser/core/internal/store"
)

// movementStore is a database with a one-round match parsed by the current parser, with my first
// shots, and its file when withFile.
func movementStore(t *testing.T, withFile bool) (*store.Store, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	res := &parsev1.ParseResult{
		ParserVersion: version.Parser, Game: tfparserv1.Game_GAME_CS2, Map: "de_nuke", Source: parsev1.Source_SOURCE_SERVER,
		FirstRecordedRound: 1, LastRecordedRound: 1, Teams: []*parsev1.Team{{Score: 1}, {}},
		Players: []*parsev1.Player{
			{SteamId: me, Name: "me", Team: 0, Totals: &parsev1.Totals{RoundsPlayed: 1}},
			{SteamId: enemy, Name: "enemy", Team: 1, Totals: &parsev1.Totals{RoundsPlayed: 1}},
		},
		Rounds: []*parsev1.Round{{Number: 1, WinnerTeam: 0, ScoresAfter: []int32{1, 0}, Duration: durationpb.New(90 * time.Second),
			FreezeTime: durationpb.New(15 * time.Second),
			Players:    []*parsev1.RoundPlayer{{SteamId: me, Team: 0}, {SteamId: enemy, Team: 1}},
			Shots: []*parsev1.Shot{{TimeInRound: durationpb.New(30 * time.Second), SteamId: me, Weapon: "ak47", Speed: proto.Float32(12),
				MaxSpeed: 215, OnGround: true, EnemyInView: true}},
		}},
	}
	id, _, _ := st.AddDemo(ctx, []byte("demo"))
	if err := st.SaveParse(ctx, id, res); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Group(ctx, id); err != nil {
		t.Fatal(err)
	}
	if withFile {
		if err := st.SaveFile(ctx, store.File{Path: "/demo.dem", Size: 1, ModifiedAt: time.Now(), DemoID: id}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := (&matchService{store: st}).ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{}))
	if err != nil || len(list.Msg.GetMatches()) != 1 {
		t.Fatalf("list: %v, %v", list, err)
	}
	return st, list.Msg.GetMatches()[0].GetId()
}

func TestRoundMovement(t *testing.T) {
	ctx := context.Background()
	st, id := movementStore(t, true)
	var reads atomic.Int32
	release := make(chan struct{})
	svc := &matchService{store: st, tracer: &tracer{st: st, read: func(_ context.Context, path string) (*parsev1.Movement, error) {
		reads.Add(1)
		<-release
		if path != "/demo.dem" {
			t.Errorf("read %q", path)
		}
		return &parsev1.Movement{Rounds: []*parsev1.RoundMovement{{Number: 1, Players: []*parsev1.SpeedTrace{
			{SteamId: me, Start: durationpb.New(time.Second / 2), Rate: 32, Samples: []byte{0, 50, 255}},
		}}}}, nil
	}}}
	req := func() (*tfparserv1.GetRoundMovementResponse, error) {
		res, err := svc.GetRoundMovement(ctx, connect.NewRequest(&tfparserv1.GetRoundMovementRequest{MatchId: id, Number: 1}))
		if err != nil {
			return nil, err
		}
		return res.Msg, nil
	}

	// Two requests at once read the demo once.
	var wg sync.WaitGroup
	results := make([]*tfparserv1.GetRoundMovementResponse, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var err error
			if results[i], err = req(); err != nil {
				t.Error(err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := reads.Load(); n != 1 {
		t.Errorf("the demo was read %d times, want once", n)
	}
	for _, r := range results {
		if r == nil {
			t.FailNow()
		}
		if r.GetSpeeds() != tfparserv1.GetRoundMovementResponse_SPEEDS_READY || !r.GetShotsRecorded() ||
			r.GetFreezeTime().AsDuration() != 15*time.Second || r.GetDuration().AsDuration() != 90*time.Second {
			t.Errorf("response: %v", r)
		}
	}
	var mine *tfparserv1.PlayerMovement
	for _, p := range results[0].GetPlayers() {
		if p.GetSteamId() == me {
			mine = p
		}
	}
	if mine == nil || string(mine.GetSpeeds()) != "\x00\x32\xff" || mine.GetRate() != 32 || mine.GetStart().AsDuration() != time.Second/2 ||
		len(mine.GetShots()) != 1 || mine.GetShots()[0].GetSpeed() != 12 || mine.GetShots()[0].GetWeapon() != "ak47" {
		t.Errorf("my movement: %v", mine)
	}
	// Stored: no read the next time.
	if _, err := req(); err != nil || reads.Load() != 1 {
		t.Errorf("again: %v, %d reads", err, reads.Load())
	}
}

func TestRoundMovementWithoutSpeeds(t *testing.T) {
	ctx := context.Background()
	get := func(svc *matchService, id string) *tfparserv1.GetRoundMovementResponse {
		t.Helper()
		res, err := svc.GetRoundMovement(ctx, connect.NewRequest(&tfparserv1.GetRoundMovementRequest{MatchId: id, Number: 1}))
		if err != nil {
			t.Fatal(err)
		}
		return res.Msg
	}
	failing := func(context.Context, string) (*parsev1.Movement, error) { return nil, errors.New("worker crashed") }

	// No file: first shots only.
	st, id := movementStore(t, false)
	if r := get(&matchService{store: st, tracer: &tracer{st: st, read: failing}}, id); r.GetSpeeds() != tfparserv1.GetRoundMovementResponse_SPEEDS_NO_FILE ||
		len(r.GetPlayers()) == 0 {
		t.Errorf("without a file: %v", r)
	}
	// A failed read says why.
	st, id = movementStore(t, true)
	if r := get(&matchService{store: st, tracer: &tracer{st: st, read: failing}}, id); r.GetSpeeds() != tfparserv1.GetRoundMovementResponse_SPEEDS_FAILED ||
		r.GetSpeedsError() != "worker crashed" {
		t.Errorf("failed read: %v", r)
	}
	// Rounds that don't line up: the demo needs its reparse.
	other := func(context.Context, string) (*parsev1.Movement, error) {
		return &parsev1.Movement{Rounds: []*parsev1.RoundMovement{{Number: 1}, {Number: 2}}}, nil
	}
	if r := get(&matchService{store: st, tracer: &tracer{st: st, read: other}}, id); r.GetSpeeds() != tfparserv1.GetRoundMovementResponse_SPEEDS_NEEDS_REPARSE {
		t.Errorf("other rounds: %v", r)
	}
	// An older parse: no shots, and nothing read until the reparse.
	st = storeWithMatch(t)
	list, _ := (&matchService{store: st}).ListMatches(ctx, connect.NewRequest(&tfparserv1.ListMatchesRequest{}))
	if r := get(&matchService{store: st, tracer: &tracer{st: st, read: failing}}, list.Msg.GetMatches()[0].GetId()); r.GetShotsRecorded() ||
		r.GetSpeeds() != tfparserv1.GetRoundMovementResponse_SPEEDS_NEEDS_REPARSE {
		t.Errorf("old parse: %v", r)
	}
}
