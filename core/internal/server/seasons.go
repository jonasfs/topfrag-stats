package server

import "time"

// premierSeasons holds when each Premier season began, from the time of Valve's Steam
// announcement saying so. A season lasts until the next one begins: Premier matchmaking is
// off in between, so no Premier match falls in the gap. Add a line when Valve starts a new season.
var premierSeasons = []time.Time{
	time.Date(2023, 9, 27, 21, 29, 0, 0, time.UTC), // 1: "Season One of Premier has begun"
	time.Date(2025, 1, 28, 23, 42, 0, 0, time.UTC), // 2: "Welcome to Premier Season Two"
	time.Date(2025, 7, 16, 0, 0, 0, 0, time.UTC),   // 3: "Premier Season Three begins today!"
	time.Date(2026, 1, 21, 22, 58, 0, 0, time.UTC), // 4: "Premier Season Four has begun"
	time.Date(2026, 7, 8, 22, 51, 0, 0, time.UTC),  // 5: "Premier Season Five has begun"
}

// premierSeason is season n's start and the next one's (zero for the current one); ok is false
// for a season not begun at now, or no such season.
func premierSeason(n int, now time.Time) (start, end time.Time, ok bool) {
	if n < 1 || n > len(premierSeasons) || premierSeasons[n-1].After(now) {
		return start, end, false
	}
	if n < len(premierSeasons) && !premierSeasons[n].After(now) {
		end = premierSeasons[n]
	}
	return premierSeasons[n-1], end, true
}

// premierSeasonStart is when the season running at now began, or the zero time before season one.
func premierSeasonStart(now time.Time) time.Time {
	var start time.Time
	for _, s := range premierSeasons {
		if !s.After(now) {
			start = s
		}
	}
	return start
}

// premierSeasonNumber is the number of the season running at t; 0 before season one.
func premierSeasonNumber(t time.Time) int {
	n := 0
	for n < len(premierSeasons) && !premierSeasons[n].After(t) {
		n++
	}
	return n
}
