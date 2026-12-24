// Adapted from Velora v1.4.0 (Apache-2.0); see NOTICE.
package analysis

import (
	"math"
	"testing"
)

func TestMeter(t *testing.T) {
	var peaks []Peak
	m, e := NewMeter(48000, []float64{1, 0}, 4801, func(p Peak) { peaks = append(peaks, p) })
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := m.Integrated(); ok {
		t.Fatal("empty")
	}
	p := make([]float32, 96000)
	for i := 0; i < 48000; i++ {
		p[2*i] = float32(0.1 * math.Sin(2*math.Pi*1000*float64(i)/48000))
		p[2*i+1] = 0.5
	}
	m.Add(p[:13])
	m.Add(p[13:])
	m.Flush()
	if len(peaks) != 10 || peaks[9] != (Peak{-0.1, 0.5}) {
		t.Fatal(peaks)
	}
	if v, ok := m.Integrated(); !ok || math.Abs(v+23.0) > 0.05 {
		t.Fatal(v, ok)
	}
}
