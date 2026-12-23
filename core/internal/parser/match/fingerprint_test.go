package match

import "testing"

func TestRoundSignatures(t *testing.T) {
	// Two recordings of the same match, the second one starting at round 2 and with a different
	// kill order in round 3 (as if it were another match).
	play := func(fromRound int, swapRound3 bool) *Result {
		s := newScript(t)
		a, b := s.teamA, s.teamB
		if fromRound > 0 {
			s.b.SetRoundsPlayed(fromRound)
			s.b.Kill(Kill{Killer: s.p(a[0]), Victim: s.p(b[0])}) // demo starts mid-round
			s.b.RoundEnd(s.sideA, EndElimination)
		}
		for n := fromRound + 1; n < 4; n++ {
			s.tick()
			s.b.RoundStart(n, s.players(), n, 0)
			first, second := Kill{Killer: s.p(a[0]), Victim: s.p(b[1])}, Kill{Killer: s.p(a[1]), Victim: s.p(b[2])}
			if n+1 == 3 && swapRound3 { // RoundStart(n) opens round n+1
				first, second = second, first
			}
			s.b.Kill(first)
			s.b.Kill(second)
			s.tick()
			s.b.RoundEnd(s.sideA, EndElimination)
		}
		return s.b.Finish()
	}
	full, late, other := play(0, false), play(1, false), play(1, true)
	sig := func(res *Result, number int) uint64 {
		for _, r := range res.Rounds {
			if r.Number == number {
				return r.Signature
			}
		}
		return 0
	}
	if sig(late, 2) != 0 {
		t.Error("partially recorded round has a signature")
	}
	if sig(full, 3) == 0 || sig(full, 3) != sig(late, 3) || sig(full, 4) != sig(late, 4) {
		t.Error("the same rounds from two recordings have different signatures")
	}
	if sig(full, 3) == sig(other, 3) || sig(full, 3) == sig(full, 4) {
		t.Error("different rounds share a signature")
	}
}

func TestSource(t *testing.T) {
	for name, want := range map[string]Source{"GOTV Demo": SourceServer, "SourceTV Demo": SourceServer, "alice": SourcePOV, "": SourceUnknown} {
		if got := source(name); got != want {
			t.Errorf("source(%q) = %v, want %v", name, got, want)
		}
	}
}
