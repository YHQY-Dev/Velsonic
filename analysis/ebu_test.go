// Adapted from Velora v1.4.0 (Apache-2.0); see NOTICE.
package analysis

import (
	"math"
	"math/cmplx"
	"testing"
)

// EBU Tech 3341 (Nov 2023), §2.9 Table 1, integrated column, tests 1–6.
// Evaluate steady-state power at 1 kHz analytically, not from the official
// files. This isolates K-weighting gain, channel weights and both gates.
func TestTech3341IntegratedPower(t *testing.T) {
	type part struct {
		steps  int
		levels []float64
	}
	stereo := func(n int, db float64) part { return part{n, []float64{db, db}} }
	for i, parts := range [][]part{{stereo(200, -23)}, {stereo(200, -33)}, {stereo(100, -36), stereo(600, -23), stereo(100, -36)}, {stereo(100, -72), stereo(100, -36), stereo(600, -23), stereo(100, -36), stereo(100, -72)}, {stereo(200, -26), stereo(201, -20), stereo(200, -26)}, {{200, []float64{-28, -28, -24, -30, -30}}}} {
		weights := []float64{1, 1, 1, 1.41, 1.41}
		m, e := NewMeter(48000, weights[:len(parts[0].levels)], 0, nil)
		if e != nil {
			t.Fatal(e)
		}
		z := cmplx.Exp(complex(0, -2*math.Pi*1000/48000))
		power := 0.5
		for _, f := range m.filters[0] {
			num := complex(f.b0, 0) + complex(f.b1, 0)*z + complex(f.b2, 0)*z*z
			den := 1 + complex(f.a1, 0)*z + complex(f.a2, 0)*z*z
			g := cmplx.Abs(num / den)
			power *= g * g
		}
		for _, p := range parts {
			energy := 0.
			for c, level := range p.levels {
				energy += power * math.Pow(10, level/10) * m.weights[c]
			}
			for j := 0; j < p.steps; j++ {
				m.energy = energy * float64(m.step)
				m.finishStep()
			}
		}
		want := -23.
		if i == 1 {
			want = -33
		}
		v, ok := m.Integrated()
		if !ok || math.Abs(v-want) > .1 {
			t.Errorf("case %d: %.4f, expected %.1f", i+1, v, want)
		}
	}
}
