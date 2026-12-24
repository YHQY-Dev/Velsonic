package analysis

import (
	"math"
	"slices"
	"testing"
)

func TestNonFiniteIsSilence(t *testing.T) {
	run := func(bad float32) (float64, []Peak, [5]float64) {
		var peaks []Peak
		m, err := NewMeter(8000, []float64{1}, 8, func(p Peak) { peaks = append(peaks, p) })
		if err != nil {
			t.Fatal(err)
		}
		block := []float32{bad, 2, 0, -2, 1, 0, -1, 0}
		for i := 0; i < 400; i++ {
			m.Add(block)
		}
		loud, ok := m.Integrated()
		if !ok {
			t.Fatal("invalid filter history")
		}
		s, err := NewSpectrum(8)
		if err != nil {
			t.Fatal(err)
		}
		var bins [5]float64
		block[0], block[1] = block[1], block[0]
		if err := s.Amplitudes(bins[:], block, 1, 0); err != nil {
			t.Fatal(err)
		}
		return loud, peaks, bins
	}
	l, p, b := run(0)
	for _, x := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		loud, peaks, bins := run(float32(x))
		if l != loud || !slices.Equal(p, peaks) || b != bins {
			t.Fatal(x, loud, bins)
		}
	}
}
