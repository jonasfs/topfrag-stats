package server

import (
	"context"
	"time"
	"topfrag.org/tfparser/core/internal/debuglog"

	"topfrag.org/tfparser/core/internal/roundstats"
)

// computeStats stores the trade, flash and utility stats (roundstats) of every demo not computed
// with the current rules. It runs in the swing job's passes; it reports whether it computed any.
func (j *swingJob) computeStats(ctx context.Context) (bool, error) {
	pending, err := j.st.StatsPending(ctx, roundstats.Version)
	if err != nil || len(pending) == 0 {
		return false, err
	}
	start := time.Now()
	for len(pending) > 0 {
		chunk := pending[:min(swingChunk, len(pending))]
		pending = pending[len(chunk):]
		ids := make([]int64, len(chunk))
		for i, d := range chunk {
			ids[i] = d.ID
		}
		rounds, err := roundstats.Load(ctx, j.st.Reader(), ids)
		if err != nil {
			return false, err
		}
		byDemo := map[int64]map[int]map[int64]*roundstats.Stats{}
		for _, r := range rounds {
			if byDemo[r.Demo] == nil {
				byDemo[r.Demo] = map[int]map[int64]*roundstats.Stats{}
			}
			byDemo[r.Demo][r.Seq] = roundstats.Compute(r, roundstats.Default)
		}
		for _, d := range chunk {
			if err := j.st.SaveRoundStats(ctx, roundstats.Version, d, byDemo[d.ID]); err != nil {
				return false, err
			}
		}
	}
	debuglog.Info.Printf("round stats: computed in %v", time.Since(start).Round(time.Millisecond))
	return true, nil
}
