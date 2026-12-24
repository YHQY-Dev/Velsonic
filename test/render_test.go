package velsonic_test

import (
	"io"
	"math"
	"testing"

	"github.com/YHQY-Dev/velsonic"
)

type track struct {
	layout  string
	samples []float32
}

func (s *track) Info() velsonic.Format {
	return velsonic.Format{SampleRate: 44100, Channels: 2, Layout: s.layout, TotalFrames: -1}
}
func (s *track) Read(p []float32) (int, error) {
	n := copy(p, s.samples)
	s.samples = s.samples[n:]
	if len(s.samples) == 0 {
		return n, io.EOF
	}
	return n, nil
}

func TestRenderConfig(t *testing.T) {
	cfg := velsonic.RenderConfig{
		Matrix:     [][]float64{{.25, .75}},
		ReplayGain: velsonic.ReplayGain{Album: true, AlbumGain: "+12 dB", TrackPeak: "0.5", PreventClipping: true},
	}
	src, err := cfg.Source(&track{"FL FR", []float32{1, 0}}, &track{"FL FR", []float32{0, 1}})
	if err != nil {
		t.Fatal(err)
	}
	cfg.Matrix[0][0] = 0 // The running render must not borrow caller configuration.
	if f := src.Info(); f.SampleRate != 44100 || f.Layout != "" || f.Channels != 1 {
		t.Fatal(f)
	}
	var buf [3]float32
	if n, e := src.Read(buf[:]); n != 2 || e != io.EOF || buf != [3]float32{.5, 1.5, 0} {
		t.Fatal(n, e, buf)
	}
}

func TestInvalidRenderConfig(t *testing.T) {
	a, b := &track{layout: "FL FR"}, &track{layout: "FR FL"}
	var cfg velsonic.RenderConfig
	if src, err := cfg.Source(a, b); src != nil || err != velsonic.ErrFormat {
		t.Fatal(src, err)
	}
	for _, matrix := range [][][]float64{{}, {{1}}, {{1, math.NaN()}}, {{math.Inf(1), 0}}} {
		cfg.Matrix = matrix
		if src, err := cfg.Source(a); src != nil || err != velsonic.ErrFormat {
			t.Fatal(matrix, src, err)
		}
	}
}
