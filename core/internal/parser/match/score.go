package match

// Scores reports every player's in-game score, the scoreboard's "Score" column. Adapters call it at
// each round start, before RoundStart, and once when the demo ends, before Finish. The rise since
// the previous report goes to the round that was played in between, so totals cover counted rounds
// only: not rounds before the recording started, nor restored rounds, whose scores the game
// resets on a restore.
func (b *Builder) Scores(scores map[uint64]int) {
	if b.gameScore == nil {
		b.gameScore = map[uint64]int{}
	}
	r := b.cur
	if r == nil && len(b.rounds) > 0 {
		r = b.rounds[len(b.rounds)-1]
	}
	for id, v := range scores {
		if id == 0 {
			continue
		}
		prev, seen := b.gameScore[id]
		b.gameScore[id] = v
		if !seen || r == nil {
			continue // first report: where the count starts
		}
		for _, rp := range r.Players {
			if rp.SteamID == id {
				rp.Score += v - prev
			}
		}
	}
}
