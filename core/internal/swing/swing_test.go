package swing

import (
	"math"
	"testing"
)

// testRound is a 5v5 full buy: CT 1..5, T 6..10.
func testRound(events ...Event) *Round {
	r := &Round{Demo: 1, Seq: 1, CS2: true, Clean: true, FreezeMs: 15000, EndMs: 120000, Events: events}
	for id := int64(1); id <= 10; id++ {
		p := Player{SteamID: id, Side: CT, Equipment: 5000, Kit: true}
		if id > 5 {
			p.Side, p.Kit = T, false
		}
		r.Players = append(r.Players, p)
	}
	return r
}

func TestComputeKill(t *testing.T) {
	r := testRound(
		Event{Kind: Kill, N: 1, TimeMs: 30000, Player: 6, Victim: 1},
		Event{Kind: Kill, N: 2, TimeMs: 31000, Player: 2, Victim: 6},
	)
	res := Compute(Starter, r)
	if res.Kills[1] <= 0.05 || res.Kills[2] <= 0.05 {
		t.Errorf("kill swings = %v, want both clearly positive", res.Kills)
	}
	// No damage recorded: the killer gets the whole kill, the victim is charged it.
	if math.Abs(res.Players[6]-(res.Kills[1]-res.Kills[2])) > 1e-9 {
		t.Errorf("player 6 = %v, want kill %v minus death %v", res.Players[6], res.Kills[1], res.Kills[2])
	}
	if res.Players[3] != 0 {
		t.Errorf("bystander = %v, want 0", res.Players[3])
	}
}

func TestComputeDamageShareAndExitFrag(t *testing.T) {
	r := testRound(
		Event{Kind: Kill, N: 1, TimeMs: 30000, Player: 6, Victim: 1},
		Event{Kind: Kill, N: 2, TimeMs: 200000, Player: 7, Victim: 2}, // after the round's end
	)
	r.Hits = []Hit{{TimeMs: 29000, Attacker: 7, Victim: 1, Health: 75}, {TimeMs: 30000, Attacker: 6, Victim: 1, Health: 25}}
	res := Compute(Starter, r)
	if got, want := res.Players[7], 0.75*res.Kills[1]; math.Abs(got-want) > 1e-9 {
		t.Errorf("player 7 = %v, want 75%% of the kill %v", got, want)
	}
	if res.Kills[2] != 0 || res.Players[2] != 0 {
		t.Errorf("exit frag: kill %v, victim %v, want 0", res.Kills[2], res.Players[2])
	}
}

func TestComputePlantDefuse(t *testing.T) {
	r := testRound(
		Event{Kind: Plant, TimeMs: 60000, Player: 6},
		Event{Kind: Defuse, TimeMs: 90000, Player: 1},
	)
	res := Compute(Starter, r)
	if res.Players[6] <= 0 || res.Players[1] <= 0 {
		t.Errorf("planter %v, defuser %v, want both positive", res.Players[6], res.Players[1])
	}
}

func TestFitWithoutSamplesKeepsPrior(t *testing.T) {
	m, err := Fit(nil, Starter, PriorStrength)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < NumFeatures; i++ {
		if math.Abs(m.Weights[i]-Starter.Weights[i]) > 1e-6 {
			t.Fatalf("weight %d = %v, want the prior's %v", i, m.Weights[i], Starter.Weights[i])
		}
	}
}

func TestFitLearnsAliveAdvantage(t *testing.T) {
	var rounds []*Round
	for i := 0; i < 400; i++ {
		// CT gets the opening kill; CT wins 3 rounds in 4 after it.
		r := testRound(Event{Kind: Kill, N: 1, TimeMs: 30000, Player: 1, Victim: 6})
		r.CTWon = i%4 != 0
		rounds = append(rounds, r)
	}
	m, err := Fit(Samples(rounds), nil, 1)
	if err != nil {
		t.Fatal(err)
	}
	_, steps := Replay(rounds[0])
	if p := m.Prob(steps[0].After); math.Abs(p-0.75) > 0.03 {
		t.Errorf("5v4 = %.3f, want about 0.75", p)
	}
}
