package swing

import (
	"errors"
	"math"
)

// Model is a logistic regression of "CT wins the round" on a state's features.
type Model struct {
	Weights []float64
}

// Features turns a non-terminal state into the model's inputs. The alive counts get a term per
// pair, before and after a plant, so the model needn't assume any shape for them; equipment, time,
// kits and AWPs adjust that.
func Features(s State) []float64 {
	x := make([]float64, NumFeatures)
	x[0] = 1
	ct, t := s.Alive[CT], s.Alive[T]
	if s.Planted {
		x[pairPlanted+(ct-1)*6+t] = 1 // ct 1..5, t 0..5
	} else {
		x[pairOpen+(ct-1)*5+(t-1)] = 1 // both 1..5
	}
	f := cont
	// Equipment: the difference, and each side's average per player alive, in thousands.
	x[f] = float64(s.Equipment[CT]-s.Equipment[T]) / 10000
	x[f+1] = float64(s.Equipment[CT]) / float64(max(ct, 1)) / 5000
	x[f+2] = float64(s.Equipment[T]) / float64(max(t, 1)) / 5000
	x[f+3] = float64(s.AWPs[CT])
	x[f+4] = float64(s.AWPs[T])
	if s.Planted {
		since := float64(s.SincePlantMs) / 40000
		kit := 0.0
		if s.Kits > 0 {
			kit = 1
		}
		x[f+5] = since
		x[f+6] = kit
		x[f+7] = kit * since
		x[f+8] = float64(s.Kits)
	} else {
		// Time running out favors CT: T must plant. Its effect grows as the clock goes.
		el := float64(s.ElapsedMs) / 115000
		x[f+9] = el
		x[f+10] = el * el
		x[f+11] = el * float64(t-ct)
	}
	if !s.CS2 {
		x[f+12] = 1
	}
	return x
}

const (
	pairOpen    = 1
	pairPlanted = pairOpen + 25
	cont        = pairPlanted + 30
	// NumFeatures is the length of Features' result.
	NumFeatures = cont + 13
)

// Prob is CT's chance to win the round from s.
func (m *Model) Prob(s State) float64 {
	if ctWins, decided := s.Terminal(); decided {
		if ctWins {
			return 1
		}
		return 0
	}
	x := Features(s)
	z := 0.0
	for i, w := range m.Weights {
		z += w * x[i]
	}
	return sigmoid(z)
}

func sigmoid(z float64) float64 { return 1 / (1 + math.Exp(-z)) }

// Sample is one training state, kept small (a library has hundreds of thousands): the alive pair's
// feature and the continuous features.
type Sample struct {
	Pair  int16
	Cont  [NumFeatures - cont]float32
	CTWon bool
}

func sampleOf(s State, ctWon bool) Sample {
	x := Features(s)
	out := Sample{CTWon: ctWon}
	for i := pairOpen; i < cont; i++ {
		if x[i] != 0 {
			out.Pair = int16(i)
		}
	}
	for i := range out.Cont {
		out.Cont[i] = float32(x[cont+i])
	}
	return out
}

// Fit fits a model by Newton's method (iteratively reweighted least squares) with an L2 penalty of
// lambda pulling every weight but the intercept toward prior's (toward 0 without one). With few
// samples the result stays near the prior; as they grow the data takes over.
func Fit(samples []Sample, prior *Model, lambda float64) (*Model, error) {
	n := NumFeatures
	w0 := make([]float64, n)
	if prior != nil {
		copy(w0, prior.Weights)
	}
	w := append([]float64(nil), w0...)
	idx := make([]int, 0, 2+len(Sample{}.Cont))
	val := make([]float64, 0, cap(idx))
	for iter := 0; iter < 50; iter++ {
		grad := make([]float64, n)
		hess := make([][]float64, n)
		for i := range hess {
			hess[i] = make([]float64, n)
		}
		for _, smp := range samples {
			idx, val = idx[:0], val[:0]
			idx, val = append(idx, 0, int(smp.Pair)), append(val, 1, 1)
			for i, c := range smp.Cont {
				if c != 0 {
					idx, val = append(idx, cont+i), append(val, float64(c))
				}
			}
			z := 0.0
			for k, i := range idx {
				z += w[i] * val[k]
			}
			p := sigmoid(z)
			y := 0.0
			if smp.CTWon {
				y = 1
			}
			r := p * (1 - p)
			for a, i := range idx {
				grad[i] += (p - y) * val[a]
				for b, j := range idx {
					hess[i][j] += r * val[a] * val[b]
				}
			}
		}
		for i := 1; i < n; i++ {
			grad[i] += lambda * (w[i] - w0[i])
			hess[i][i] += lambda
		}
		hess[0][0] += 1e-9
		step, err := solve(hess, grad)
		if err != nil {
			return nil, err
		}
		change := 0.0
		for i := range w {
			w[i] -= step[i]
			change = math.Max(change, math.Abs(step[i]))
		}
		if change < 1e-7 {
			break
		}
	}
	return &Model{Weights: w}, nil
}

// solve solves a·x = b for a symmetric positive definite a, by Cholesky decomposition.
func solve(a [][]float64, b []float64) ([]float64, error) {
	n := len(b)
	l := make([][]float64, n)
	for i := range l {
		l[i] = make([]float64, n)
	}
	for i := 0; i < n; i++ {
		for j := 0; j <= i; j++ {
			sum := a[i][j]
			for k := 0; k < j; k++ {
				sum -= l[i][k] * l[j][k]
			}
			if i == j {
				if sum <= 0 {
					return nil, errors.New("swing: matrix not positive definite")
				}
				l[i][i] = math.Sqrt(sum)
			} else {
				l[i][j] = sum / l[j][j]
			}
		}
	}
	y := make([]float64, n)
	for i := 0; i < n; i++ {
		sum := b[i]
		for k := 0; k < i; k++ {
			sum -= l[i][k] * y[k]
		}
		y[i] = sum / l[i][i]
	}
	x := make([]float64, n)
	for i := n - 1; i >= 0; i-- {
		sum := y[i]
		for k := i + 1; k < n; k++ {
			sum -= l[k][i] * x[k]
		}
		x[i] = sum / l[i][i]
	}
	return x, nil
}

// Samples turns clean rounds into training data: every non-terminal state of each round (when
// freeze time ends, and after each event), labelled with the round's winner.
func Samples(rounds []*Round) []Sample {
	var out []Sample
	for _, r := range rounds {
		if !r.Clean {
			continue
		}
		start, steps := Replay(r)
		add := func(s State) {
			if _, decided := s.Terminal(); !decided {
				out = append(out, sampleOf(s, r.CTWon))
			}
		}
		add(start)
		for _, st := range steps {
			add(st.After)
		}
	}
	return out
}

// Prob is the model's chance for CT in the sample's state.
func (smp Sample) Prob(m *Model) float64 {
	z := m.Weights[0] + m.Weights[smp.Pair]
	for i, c := range smp.Cont {
		z += m.Weights[cont+i] * float64(c)
	}
	return sigmoid(z)
}

// ModelVersion changes when Features or Starter do: a library's model fitted under another version
// is fitted again.
const ModelVersion = 1

// PriorStrength is how strongly a library's fit is pulled toward Starter (Fit's lambda). Measured on
// the developer's library (held-out log loss): with it, 5 demos predict almost as well as the
// starter (0.459 against 0.457; 0.503 without it), and from about 150 demos the data takes over.
const PriorStrength = 100
