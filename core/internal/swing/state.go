package swing

// State is the situation at one moment of a round, from CT's point of view where it matters.
type State struct {
	Alive [3]int // by side (index CT, T)
	// Equipment still alive (start-of-round values), by side.
	Equipment [3]int
	AWPs      [3]int
	// Planted: the bomb is down; SincePlantMs how long ago. Kits: CTs alive with a kit.
	Planted      bool
	SincePlantMs int
	Kits         int
	// ElapsedMs since freeze time ended, before a plant.
	ElapsedMs int
	CS2       bool
	// Defused ends the round for CT.
	Defused bool
}

// Step is the state before an event and after it.
type Step struct {
	Event         Event
	Before, After State
	// Side of the event's player: the killer's (for a kill), the planter's (T) or defuser's (CT).
	Side int
}

// Terminal reports whether the round is already decided in s: a side wiped out (with the bomb
// down, only the CTs being dead ends it).
func (s State) Terminal() (ctWins, decided bool) {
	switch {
	case s.Defused:
		return true, true
	case s.Alive[CT] == 0:
		return false, true
	case s.Alive[T] == 0 && !s.Planted:
		return true, true
	}
	return false, false
}

// Replay walks a round: the state when freeze time ends, then each event's before and after, up to
// the round's end or the moment it's decided.
func Replay(r *Round) (start State, steps []Step) {
	side := map[int64]int{}
	equip := map[int64]Player{}
	start.CS2 = r.CS2
	for _, p := range r.Players {
		side[p.SteamID] = p.Side
		equip[p.SteamID] = p
		start.Alive[p.Side]++
		start.Equipment[p.Side] += p.Equipment
		if p.AWP {
			start.AWPs[p.Side]++
		}
	}
	dead := map[int64]bool{}
	plantedAt := 0
	cur := start
	at := func(ms int) State {
		s := cur
		if s.Planted {
			s.SincePlantMs = ms - plantedAt
		} else {
			s.ElapsedMs = max(ms-r.FreezeMs, 0)
		}
		return s
	}
	for _, e := range r.Events {
		if e.TimeMs > r.EndMs {
			break // after the round's end: exit frags
		}
		if _, decided := cur.Terminal(); decided {
			break
		}
		before := at(e.TimeMs)
		after := before
		step := Step{Event: e}
		switch e.Kind {
		case Kill:
			vs, ok := side[e.Victim]
			if !ok || dead[e.Victim] {
				continue
			}
			dead[e.Victim] = true
			p := equip[e.Victim]
			after.Alive[vs]--
			after.Equipment[vs] -= p.Equipment
			if p.AWP {
				after.AWPs[vs]--
			}
			if p.Kit && vs == CT && after.Planted {
				after.Kits--
			}
			step.Side = side[e.Player] // 0 for the world
		case Plant:
			if cur.Planted {
				continue
			}
			after.Planted, after.SincePlantMs, after.ElapsedMs = true, 0, before.ElapsedMs
			for id, p := range equip {
				if p.Side == CT && p.Kit && !dead[id] {
					after.Kits++
				}
			}
			plantedAt = e.TimeMs
			step.Side = T
		case Defuse:
			if !cur.Planted {
				continue
			}
			after.Defused = true // the defuser's swing: from the post-plant chance to the win
			step.Side = CT
		}
		step.Before, step.After = before, after
		steps = append(steps, step)
		cur = after
	}
	return start, steps
}
