package velsonic_test

import (
	"io"
	"math"
	"slices"
	"testing"

	v "github.com/YHQY-Dev/velsonic"
)

type track struct {
	layout  string
	samples []float32
}

func (s *track) Info() v.Format { f := stereo; f.Layout = s.layout; return f }
func (s *track) Read(p []float32) (int, error) {
	n := copy(p, s.samples)
	s.samples = s.samples[n:]
	if len(s.samples) == 0 {
		return n, io.EOF
	}
	return n, nil
}
func TestPlayerMatrixAndGain(t *testing.T) {
	e, d := engine(t, v.Format{SampleRate: 44100, Channels: 1}, 4)
	opt := v.Options{Matrix: [][]float64{{.25, .75}}, ReplayGain: v.ReplayGain{Album: true, AlbumGain: "+12 dB", TrackPeak: "0.5", PreventClipping: true}, Following: []v.Source{&track{"FL FR", []float32{0, 1}}}}
	p, err := e.NewPlayer(&track{"FL FR", []float32{1, 0}}, opt)
	check(t, err)
	opt.Matrix[0][0] = 0
	opt.Following[0] = nil
	check(t, p.Play())
	loaded(t, p)
	var buf [3]float32
	check(t, d.Pull(buf[:]))
	if buf != [3]float32{.5, 1.5, 0} {
		t.Fatal(buf)
	}
}
func TestInvalidPlayerOptions(t *testing.T) {
	f := stereo
	f.Layout = "FL FR"
	e, _ := engine(t, f, 4)
	a, b := &track{layout: "FL FR"}, &track{layout: "FR FL"}
	for _, opt := range []v.Options{{Following: []v.Source{b}}, {Matrix: [][]float64{}}, {Matrix: [][]float64{{1}}}, {Matrix: [][]float64{{1, math.NaN()}}}, {Matrix: [][]float64{{math.Inf(1), 0}}}, {BufferFrames: -1}, {BufferFrames: 5, PrebufferFrames: 6}} {
		if p, err := e.NewPlayer(a, opt); p != nil || err != v.ErrFormat {
			t.Fatal(opt, p, err)
		}
	}
	if _, err := e.NewPlayer(b, v.Options{}); err != v.ErrMatrixRequired {
		t.Fatal(err)
	}
}
func TestPlayerVolumeValidation(t *testing.T) {
	e, _ := engine(t, stereo, 2)
	p, err := e.NewPlayer(&track{}, v.Options{})
	check(t, err)
	if p.Status().State != v.Idle {
		t.Fatal(p.Status())
	}
	for _, level := range []float32{-1, float32(math.NaN()), float32(math.Inf(1))} {
		if p.SetVolume(level) != v.ErrVolume {
			t.Fatal(level)
		}
	}
	check(t, p.Stop())
	if p.SetVolume(1) != v.ErrStopped {
		t.Fatal("changed a stopped player")
	}
}

func TestGaplessResampledPresentation(t *testing.T) {
	samples := make([]float32, 202)
	for i := range samples {
		samples[i] = float32(i % 13)
	}
	for _, rate := range []int{48000, 16000} {
		render := func(split bool) []float32 {
			f := stereo
			f.SampleRate = rate
			e, d := engine(t, f, 256)
			s := &track{samples: samples}
			var opt v.Options
			if split {
				s.samples = samples[:82]
				opt.Following = []v.Source{&track{}, &track{samples: samples[82:]}}
			}
			p := play(t, e, s, opt)
			loaded(t, p)
			dst := make([]float32, 512)
			check(t, d.Pull(dst))
			n := (101*rate + 44099) / 44100
			check(t, d.Advance(n-1))
			if st := p.Status(); st.Position != int64((n-1)*44100/rate) || st.State == v.Ended {
				t.Fatal(st)
			}
			check(t, d.Advance(1))
			if st := p.Status(); st.Position != 101 || st.State != v.Ended {
				t.Fatal(st)
			}
			return dst
		}
		if !slices.Equal(render(false), render(true)) {
			t.Fatal("discontinuous filter at track boundary")
		}
	}
}
func TestNoCrossTrackHalfFrame(t *testing.T) {
	e, d := engine(t, stereo, 4)
	p := play(t, e, &track{samples: []float32{1}}, v.Options{Following: []v.Source{&track{samples: []float32{2}}}})
	loaded(t, p)
	check(t, d.Advance(0))
	if p.Status().State != v.Failed {
		t.Fatal(p.Status())
	}
}
