package velsonic_test

import (
	"errors"
	"math"
	"testing"

	v "github.com/YHQY-Dev/velsonic"
)

// A decoder can expose only the channel count. The application, not the
// engine, must explicitly confirm stereo order before using FL FR output.
func TestDecoderLayoutAndTail(t *testing.T) {
	f := stereo
	f.Layout = "FL FR"
	e, d := engine(t, f, 4)
	if e.Format() != f {
		t.Fatal(e.Format())
	}
	src := &memory{frames: 3, chunks: [][]float32{{2}, {-2, 3, -3}, {4, -4}}}
	if _, err := e.NewPlayer(src, v.Options{}); !errors.Is(err, v.ErrMatrixRequired) || !errors.Is(err, v.ErrFormat) {
		t.Fatal(err)
	}
	p := play(t, e, src, v.Options{Matrix: [][]float64{{1, 0}, {0, 1}}})
	loaded(t, p)
	var got [8]float32
	check(t, d.Pull(got[:]))
	if got != [8]float32{2, -2, 3, -3, 4, -4, 0, 0} {
		t.Fatal(got)
	}
	check(t, d.Advance(2))
	if st := p.Status(); st.Position != 2 || st.State == v.Ended {
		t.Fatal(st)
	}
	check(t, d.Advance(1))
	if st := p.Status(); st.Position != 3 || st.State != v.Ended || st.Underruns != 0 {
		t.Fatal(st)
	}
}

func TestOverflowDoesNotEraseOtherPlayer(t *testing.T) {
	for _, opt := range []v.Options{
		{Matrix: [][]float64{{2, 0}, {0, 1}}},
		{Equalizer: []v.EQBand{{Frequency: 11025, Q: 1, GainDB: 24}}},
	} {
		e, d := engine(t, stereo, 1)
		loaded(t, play(t, e, &track{samples: []float32{math.MaxFloat32, 0}}, opt))
		loaded(t, play(t, e, &track{samples: []float32{.5, -.5}}, v.Options{}))
		var dst [2]float32
		check(t, d.Pull(dst[:]))
		if dst != [2]float32{.5, -.5} {
			t.Fatal(opt, dst)
		}
	}
}
