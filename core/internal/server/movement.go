package server

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/durationpb"

	parsev1 "topfrag.org/tfparser/core/gen/tfparser/parse/v1"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/debuglog"
	"topfrag.org/tfparser/core/internal/parser/version"
	"topfrag.org/tfparser/core/internal/store"
)

// The round movement chart (parser 7): first shots come from the database; speed traces are read
// from the demo the first time one of its rounds is opened, by a worker in movement mode, then
// stored until the demo is reparsed.

// tracer reads demos' speed traces, one read per demo at a time.
type tracer struct {
	st *store.Store
	// read runs a worker in movement mode; nil without a worker.
	read func(ctx context.Context, path string) (*parsev1.Movement, error)

	mu      sync.Mutex
	reading map[int64]*traceRead
}

type traceRead struct {
	done chan struct{}
	err  error
}

// ensure reads the demo's speed traces unless they're stored. Callers asking for the same demo
// meanwhile wait for the same read.
func (t *tracer) ensure(ctx context.Context, src store.TraceSource) error {
	t.mu.Lock()
	if r := t.reading[src.DemoID]; r != nil {
		t.mu.Unlock()
		select {
		case <-r.done:
			return r.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if t.reading == nil {
		t.reading = map[int64]*traceRead{}
	}
	r := &traceRead{done: make(chan struct{})}
	t.reading[src.DemoID] = r
	t.mu.Unlock()

	// Not tied to the request: a UI that gives up waiting still gets the traces next time.
	r.err = t.readDemo(context.WithoutCancel(ctx), src)
	t.mu.Lock()
	delete(t.reading, src.DemoID)
	t.mu.Unlock()
	close(r.done)
	return r.err
}

func (t *tracer) readDemo(ctx context.Context, src store.TraceSource) error {
	if t.read == nil {
		return errors.New("no worker to read the demo")
	}
	start := time.Now()
	m, err := t.read(ctx, src.Path)
	if err != nil {
		return err
	}
	if f := m.GetFailure(); f != nil {
		return fmt.Errorf("%s: %s", f.GetKind(), f.GetMessage())
	}
	rounds := make([]store.RoundTraces, len(m.GetRounds()))
	for seq, r := range m.GetRounds() {
		rounds[seq] = store.RoundTraces{Seq: seq, Number: int(r.GetNumber())}
		for _, p := range r.GetPlayers() {
			rounds[seq].Traces = append(rounds[seq].Traces, store.SpeedTrace{SteamID: int64(p.GetSteamId()),
				StartMs: p.GetStart().AsDuration().Milliseconds(), Rate: int(p.GetRate()), Samples: p.GetSamples()})
		}
	}
	if err := t.st.SaveSpeedTraces(ctx, src, rounds); err != nil {
		return err
	}
	debuglog.Info.Printf("movement: demo %d read in %v", src.DemoID, time.Since(start).Round(time.Millisecond))
	return nil
}

func (s *matchService) GetRoundMovement(ctx context.Context, req *connect.Request[tfparserv1.GetRoundMovementRequest]) (*connect.Response[tfparserv1.GetRoundMovementResponse], error) {
	m, err := s.match(ctx, req.Msg.GetMatchId(), 0)
	if err != nil {
		return nil, err
	}
	r, err := s.store.Round(ctx, m.DemoID, req.Msg.GetNumber())
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	if r == nil {
		return nil, connect.NewError(connect.CodeNotFound, fmt.Errorf("round %d isn't in this match's demo", req.Msg.GetNumber()))
	}
	seq := int(r.Seq)
	res := &tfparserv1.GetRoundMovementResponse{}
	freeze, duration, err := s.store.RoundTiming(ctx, m.DemoID, seq)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res.Duration = durationpb.New(time.Duration(duration) * time.Millisecond)
	if freeze.Valid {
		res.FreezeTime = durationpb.New(time.Duration(freeze.Int64) * time.Millisecond)
	}
	src, err := s.store.TraceSourceOf(ctx, m.DemoID)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	res.ShotsRecorded = src.ParserVersion >= 7

	players := map[int64]*tfparserv1.PlayerMovement{}
	player := func(id int64) *tfparserv1.PlayerMovement {
		if players[id] == nil {
			players[id] = &tfparserv1.PlayerMovement{SteamId: uint64(id)}
			res.Players = append(res.Players, players[id])
		}
		return players[id]
	}
	for _, p := range r.Players {
		if p.SteamID != 0 {
			player(p.SteamID)
		}
	}

	// Speed traces are read with the parser that made the stored rounds, so they line up.
	traces, ok, err := s.store.SpeedTraces(ctx, m.DemoID, seq)
	switch {
	case err != nil:
		return nil, connect.NewError(connect.CodeInternal, err)
	case ok:
		res.Speeds = tfparserv1.GetRoundMovementResponse_SPEEDS_READY
	case src.ParserVersion != version.Parser:
		res.Speeds = tfparserv1.GetRoundMovementResponse_SPEEDS_NEEDS_REPARSE
	case src.Path == "":
		res.Speeds = tfparserv1.GetRoundMovementResponse_SPEEDS_NO_FILE
	default:
		if err := s.tracer.ensure(ctx, src); err != nil {
			if ctx.Err() != nil {
				return nil, connect.NewError(connect.CodeCanceled, ctx.Err())
			}
			res.Speeds, res.SpeedsError = tfparserv1.GetRoundMovementResponse_SPEEDS_FAILED, err.Error()
			if errors.Is(err, store.ErrRoundsChanged) {
				res.Speeds = tfparserv1.GetRoundMovementResponse_SPEEDS_NEEDS_REPARSE
			}
			break
		}
		if traces, _, err = s.store.SpeedTraces(ctx, m.DemoID, seq); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err)
		}
		res.Speeds = tfparserv1.GetRoundMovementResponse_SPEEDS_READY
	}
	for _, t := range traces {
		p := player(t.SteamID)
		p.Start, p.Rate, p.Speeds = durationpb.New(time.Duration(t.StartMs)*time.Millisecond), int32(t.Rate), t.Samples
	}

	shots, err := s.store.RoundShots(ctx, m.DemoID, seq)
	if err != nil {
		return nil, connect.NewError(connect.CodeInternal, err)
	}
	for _, sh := range shots {
		p := player(sh.SteamID)
		p.Shots = append(p.Shots, firstShot(sh))
	}
	return connect.NewResponse(res), nil
}

func firstShot(sh store.Shot) *tfparserv1.FirstShot {
	fs := &tfparserv1.FirstShot{TimeInRound: durationpb.New(time.Duration(sh.TimeMs) * time.Millisecond), Weapon: sh.Weapon,
		MaxSpeed: float32(sh.MaxSpeed), OnGround: sh.OnGround, Crouched: sh.Crouched, Scoped: sh.Scoped, EnemyInView: sh.EnemyInView}
	if sh.Speed.Valid {
		v := float32(sh.Speed.Float64)
		fs.Speed = &v
	}
	return fs
}
