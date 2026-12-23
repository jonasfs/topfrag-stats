package server

import (
	"context"
	"encoding/json"
	"log"
	"time"
	"topfrag.org/tfparser/core/internal/debuglog"

	"google.golang.org/protobuf/types/known/timestamppb"
	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/store"
	"topfrag.org/tfparser/core/internal/swing"
)

// Round swing: the daemon keeps a win-probability model fitted on the library, refits it as
// the library grows, and stores every round's swing.
const (
	swingModelKey = "swing_model"
	// A pass runs this long after the last match change, or at most this long after the first one.
	swingQuiet   = 20 * time.Second
	swingMaxWait = 5 * time.Minute
	// The model is fitted again when the rounds it can learn from grew by a quarter, and by 100 at least.
	swingRefitGrowth = 1.25
	swingRefitMin    = 100
	// Demos computed per read of the library.
	swingChunk = 25
)

// swingModel is the library's fitted model, as stored.
type swingModel struct {
	Version    int       `json:"version"`
	Generation int       `json:"generation"`
	Rounds     int       `json:"rounds"`
	Weights    []float64 `json:"weights"`
}

type swingJob struct {
	st        *store.Store
	subscribe func() (<-chan *tfparserv1.WatchEventsResponse, func())
	// importing reports demos waiting to be parsed: the model isn't refitted meanwhile (a reparse of
	// the whole library would refit it again and again), new demos get the current one.
	importing func() bool
	// publish tells UIs to refetch once swing was computed (may be nil).
	publish func(*tfparserv1.WatchEventsResponse)
}

func (j *swingJob) run(ctx context.Context) {
	events, stop := j.subscribe()
	defer stop()
	timer := time.NewTimer(swingQuiet)
	defer timer.Stop()
	var first time.Time // the first change not computed yet
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			if ev.GetMatchChanged() == nil {
				continue
			}
			if first.IsZero() {
				first = time.Now()
			}
			timer.Reset(min(swingQuiet, max(0, swingMaxWait-time.Since(first))))
		case <-timer.C:
			first = time.Time{}
			if err := j.update(ctx); err != nil && ctx.Err() == nil {
				log.Printf("swing: %v", err)
			}
		}
	}
}

// update refits the model if it's due, then computes the rounds not computed with it.
func (j *swingJob) update(ctx context.Context) error {
	m, err := j.model(ctx)
	if err != nil {
		return err
	}
	rounds, err := j.st.SwingRounds(ctx)
	if err != nil {
		return err
	}
	due := m == nil || m.Version != swing.ModelVersion ||
		float64(rounds) >= swingRefitGrowth*float64(m.Rounds) && rounds-m.Rounds >= swingRefitMin
	if due && (m == nil || !j.importing()) {
		if m, err = j.refit(ctx, m, rounds); err != nil {
			return err
		}
	}
	swung, err := j.compute(ctx, m)
	if err != nil {
		return err
	}
	counted, err := j.computeStats(ctx)
	if err != nil {
		return err
	}
	if (swung || counted) && j.publish != nil {
		j.publish(&tfparserv1.WatchEventsResponse{Time: timestamppb.Now(),
			Event: &tfparserv1.WatchEventsResponse_StatsChanged{StatsChanged: &tfparserv1.StatsChanged{}}})
	}
	return nil
}

func (j *swingJob) model(ctx context.Context) (*swingModel, error) {
	data, err := j.st.Value(ctx, swingModelKey)
	if err != nil || data == "" {
		return nil, err
	}
	var m swingModel
	if err := json.Unmarshal([]byte(data), &m); err != nil || len(m.Weights) != swing.NumFeatures {
		log.Printf("swing: stored model unreadable, fitting again")
		return nil, nil
	}
	return &m, nil
}

// refit fits the model on the library, pulled toward the starter model; with fewer than
// swingRefitMin rounds the starter model is used as it is.
func (j *swingJob) refit(ctx context.Context, old *swingModel, count int) (*swingModel, error) {
	m := &swingModel{Version: swing.ModelVersion, Generation: 1, Weights: swing.Starter.Weights}
	if old != nil {
		m.Generation = old.Generation + 1
	}
	if count >= swingRefitMin {
		start := time.Now()
		rounds, err := swing.LoadRounds(ctx, j.st.Reader(), swing.Load{})
		if err != nil {
			return nil, err
		}
		samples := swing.Samples(rounds)
		fit, err := swing.Fit(samples, swing.Starter, swing.PriorStrength)
		if err != nil {
			return nil, err
		}
		m.Rounds, m.Weights = count, fit.Weights
		debuglog.Info.Printf("swing: model fitted on %d rounds (%d states) in %v", len(rounds), len(samples), time.Since(start).Round(time.Millisecond))
	}
	data, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return m, j.st.SetValue(ctx, swingModelKey, string(data))
}

// compute stores the swing of every demo not computed with m's generation; it reports whether it
// computed any.
func (j *swingJob) compute(ctx context.Context, m *swingModel) (bool, error) {
	pending, err := j.st.SwingPending(ctx, m.Generation)
	if err != nil || len(pending) == 0 {
		return false, err
	}
	start := time.Now()
	model := &swing.Model{Weights: m.Weights}
	for len(pending) > 0 {
		chunk := pending[:min(swingChunk, len(pending))]
		pending = pending[len(chunk):]
		ids := make([]int64, len(chunk))
		for i, d := range chunk {
			ids[i] = d.ID
		}
		rounds, err := swing.LoadRounds(ctx, j.st.Reader(), swing.Load{Demos: ids, Hits: true})
		if err != nil {
			return false, err
		}
		byDemo := map[int64][]store.RoundSwing{}
		for _, r := range rounds {
			res := swing.Compute(model, r)
			byDemo[r.Demo] = append(byDemo[r.Demo], store.RoundSwing{Seq: r.Seq, Players: res.Players, Kills: res.Kills})
		}
		for _, d := range chunk {
			if err := j.st.SaveSwing(ctx, m.Generation, d, byDemo[d.ID]); err != nil {
				return false, err
			}
		}
	}
	debuglog.Info.Printf("swing: computed in %v", time.Since(start).Round(time.Millisecond))
	return true, nil
}
