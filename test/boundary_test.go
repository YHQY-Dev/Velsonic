package velsonic_test

import (
	"math"
	"testing"

	v "github.com/YHQY-Dev/velsonic"
)

func TestSeekPositionSaturates(t *testing.T) {
	f := stereo
	f.SampleRate = 11025
	e, d := engine(t, f, 4)
	src := &seekable{memory{frames: -1}}
	p, err := e.NewPlayer(src, v.Options{})
	check(t, err)
	// A single output step represents four source frames but only one remains.
	for _, base := range []int64{math.MaxInt64 - 1, math.MaxInt64} {
		check(t, p.SeekFrame(base))
		loaded(t, p)
		check(t, p.Play())
		var frame [2]float32
		check(t, d.Pull(frame[:]))
		check(t, d.Advance(1))
		if st := p.Status(); st.Position != math.MaxInt64 || st.State != v.Ended {
			t.Fatal(base, st)
		}
	}
}

func TestInvalidSamplesIsolatedBeforeFiltering(t *testing.T) {
	f := stereo
	f.SampleRate = 48000
	render := func(bad float32) [64]float32 {
		e, d := engine(t, f, 32)
		loaded(t, play(t, e, &track{samples: []float32{2, 1, bad, -2, 3, 2}}, v.Options{Matrix: [][]float64{{1, 0}, {0, 1}}}))
		var buf [64]float32
		check(t, d.Pull(buf[:]))
		return buf
	}
	want := render(0)
	if want[0] <= 1 {
		t.Fatal("finite headroom lost")
	}
	for _, x := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if got := render(float32(x)); got != want {
			t.Fatal(x, got[:8], want[:8])
		}
	}
}

func TestMixOverflow(t *testing.T) {
	e, d := engine(t, stereo, 1)
	for i := 0; i < 2; i++ {
		loaded(t, play(t, e, &track{samples: []float32{math.MaxFloat32, 2}}, v.Options{}))
	}
	var frame [2]float32
	check(t, d.Pull(frame[:]))
	if frame != [2]float32{0, 4} {
		t.Fatal(frame)
	}
}
