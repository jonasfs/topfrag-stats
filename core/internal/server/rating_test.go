package server

import (
	"database/sql"
	"testing"
	"time"

	tfparserv1 "topfrag.org/tfparser/core/gen/tfparser/v1"
	"topfrag.org/tfparser/core/internal/store"
)

// TestRatingChange: from the rating before the first match to the last one's when the selection has
// every rated match in between, else the selected matches' own changes added up.
func TestRatingChange(t *testing.T) {
	const (
		beforeIt  = tfparserv1.RatingChange_BASIS_BEFORE
		seasonEnd = tfparserv1.RatingChange_BASIS_SEASON_END
		firstOne  = tfparserv1.RatingChange_BASIS_FIRST_MATCH
		addedUp   = tfparserv1.RatingChange_BASIS_ADDED_UP
		none      = tfparserv1.RatingChange_BASIS_UNSPECIFIED
	)
	at := func(m time.Month, d int) time.Time { return time.Date(2026, m, d, 12, 0, 0, 0, time.UTC) }
	// Season 5 began on July 8, 2026.
	rated := func(m time.Month, d int, rating int32) store.RatedMatch {
		return store.RatedMatch{PlayedAt: at(m, d), Rating: rating}
	}
	changed := func(m time.Month, d int, rating, change int32) store.RatedMatch {
		return store.RatedMatch{PlayedAt: at(m, d), Rating: rating, Change: sql.NullInt32{Int32: change, Valid: true}}
	}
	lastSeason, august := rated(6, 1, 12400), rated(7, 20, 14600)
	for _, c := range []struct {
		name                string
		rated               []store.RatedMatch
		before              *store.RatedMatch
		skips               bool
		basis               tfparserv1.RatingChange_Basis
		from, to, change, n int32
	}{
		{name: "none", basis: none},
		{name: "one, nothing before", rated: []store.RatedMatch{rated(8, 1, 15000)}, basis: none},
		{name: "one with its change", rated: []store.RatedMatch{changed(8, 1, 15000, 300)}, basis: beforeIt, from: 14700, to: 15000, change: 300, n: 1},
		{name: "nothing before the first", rated: []store.RatedMatch{rated(8, 1, 15000), changed(8, 2, 15300, 300), changed(8, 3, 15100, -200)},
			basis: firstOne, from: 15000, to: 15100, change: 100, n: 2},
		{name: "from a season's end", rated: []store.RatedMatch{rated(7, 10, 12000), changed(7, 11, 12500, 500)}, before: &lastSeason,
			basis: seasonEnd, from: 12400, to: 12500, change: 100, n: 2},
		{name: "mid-season", rated: []store.RatedMatch{changed(8, 1, 15000, 300)}, before: &august, basis: beforeIt, from: 14700, to: 15000, change: 300, n: 1},
		{name: "mid-season without the first change", rated: []store.RatedMatch{rated(8, 1, 15000)}, before: &august,
			basis: beforeIt, from: 14600, to: 15000, change: 400, n: 1},
		{name: "across a season start", rated: []store.RatedMatch{changed(6, 1, 12400, 100), rated(7, 10, 12000), changed(7, 11, 12500, 500)},
			basis: beforeIt, from: 12300, to: 12500, change: 200, n: 3},
		{name: "matches left out", rated: []store.RatedMatch{changed(8, 1, 15000, 300), rated(8, 5, 16000), changed(8, 9, 17000, -200)}, before: &august, skips: true,
			basis: addedUp, change: 100, n: 2},
		{name: "matches left out from the season's first", rated: []store.RatedMatch{changed(7, 10, 12000, 50), changed(8, 9, 17000, -200)}, before: &lastSeason, skips: true,
			basis: addedUp, change: -150, n: 2},
		{name: "matches left out, no changes", rated: []store.RatedMatch{rated(8, 1, 15000), rated(8, 5, 16000)}, skips: true, basis: none},
	} {
		got := ratingChange(c.rated, c.before, !c.skips)
		if c.basis == none {
			if got != nil {
				t.Errorf("%s: %v, want none", c.name, got)
			}
			continue
		}
		if got == nil || got.Basis != c.basis || got.From != c.from || got.To != c.to || got.Change != c.change || got.Matches != c.n ||
			!got.Since.AsTime().Equal(c.rated[0].PlayedAt) || !got.Until.AsTime().Equal(c.rated[len(c.rated)-1].PlayedAt) {
			t.Errorf("%s: %v, want %v %d to %d, %d over %d", c.name, got, c.basis, c.from, c.to, c.change, c.n)
			continue
		}
		if c.basis == seasonEnd && (got.FromSeason != 4 || !got.FromAt.AsTime().Equal(at(6, 1))) {
			t.Errorf("%s: from season %d on %v, want 4 on June 1", c.name, got.FromSeason, got.FromAt)
		}
	}
}
