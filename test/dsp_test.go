package velsonic_test

import (
	"math"
	"slices"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
)

func TestMixLimiter(t *testing.T) {
	e, d := engine(t, stereo, 8)
	for _, l := range []v.Limiter{{Ceiling: 1}, {Ceiling: 1.1, Release: time.Second}, {Ceiling: float32(math.NaN()), Release: time.Second}} {
		if e.SetLimiter(l) != v.ErrDSP {
			t.Fatal(l)
		}
	}
	for i := 0; i < 2; i++ {
		loaded(t, play(t, e, &track{samples: []float32{1, -0.5, 1, -0.5, 0.1, 0.2, 1, -0.5}}, v.Options{}))
	}
	var frame [2]float32
	check(t, d.Pull(frame[:]))
	if frame != [2]float32{2, -1} {
		t.Fatal(frame)
	}
	check(t, e.SetLimiter(v.Limiter{Ceiling: 0.8, Release: time.Millisecond}))
	check(t, d.Pull(frame[:]))
	if frame != [2]float32{0.8, -0.4} {
		t.Fatal(frame)
	}
	check(t, d.Pull(frame[:]))
	if !(frame[0] > 0.08 && frame[0] < 0.09 && frame[1] == frame[0]*2) {
		t.Fatal(frame)
	}
	check(t, e.SetLimiter(v.Limiter{}))
	check(t, d.Pull(frame[:]))
	if frame != [2]float32{2, -1} {
		t.Fatal(frame)
	}
	check(t, e.Close())
	if e.SetLimiter(v.Limiter{}) != v.ErrClosed {
		t.Fatal("closed engine")
	}
}

func TestEQSeekResetsHistory(t *testing.T) {
	e, d := engine(t, stereo, 4)
	src := &seekable{memory{[][]float32{{1, 0, 1, 0}}, 100}}
	p := play(t, e, src, v.Options{Equalizer: []v.EQBand{{Frequency: 2000, Q: 2, GainDB: 12}}})
	loaded(t, p)
	check(t, p.SeekFrame(0))
	loaded(t, p)
	var frame [2]float32
	check(t, d.Pull(frame[:]))
	if frame[0] != 0 || frame[1] <= 9 {
		t.Fatal(frame)
	}
}

func TestLimiterPublication(t *testing.T) {
	e, d := engine(t, stereo, 128)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 500; i++ {
			setting := v.Limiter{}
			if i%2 == 0 {
				setting = v.Limiter{Ceiling: 0.9, Release: time.Second}
			}
			if err := e.SetLimiter(setting); err != nil {
				t.Error(err)
				return
			}
		}
	}()
	var buf [256]float32
	for i := 0; i < 500; i++ {
		check(t, d.Pull(buf[:]))
		check(t, d.Advance(128))
	}
	<-done
	check(t, e.SetLimiter(v.Limiter{Ceiling: 0.9, Release: time.Second}))
	if n := testing.AllocsPerRun(500, func() {
		if d.Pull(buf[:]) != nil || d.Advance(128) != nil {
			panic("output failed")
		}
	}); n != 0 {
		t.Fatal(n)
	}
}

func TestPlayerEQGapless(t *testing.T) {
	e, d := engine(t, stereo, 32)
	bands := []v.EQBand{{Frequency: 4000, Q: 1, GainDB: 6}}
	render := func(split bool) []float32 {
		samples := make([]float32, 32)
		samples[0] = 1
		opt := v.Options{Equalizer: slices.Clone(bands)}
		if split {
			opt.Following = []v.Source{&track{samples: samples[4:]}}
			samples = samples[:4]
		}
		p, err := e.NewPlayer(&track{samples: samples}, opt)
		check(t, err)
		opt.Equalizer[0].GainDB = 0
		check(t, p.Play())
		loaded(t, p)
		dst := make([]float32, 32)
		check(t, d.Pull(dst))
		check(t, d.Advance(16))
		if p.Status().State != v.Ended || p.Status().Position != 16 {
			t.Fatal(p.Status())
		}
		check(t, p.Stop())
		return dst
	}
	a, b := render(false), render(true)
	if !slices.Equal(a, b) || a[0] <= 1 || a[4] == 0 {
		t.Fatal(a, b)
	}
	for i := 1; i < len(a); i += 2 {
		if a[i] != 0 {
			t.Fatal("channel leakage")
		}
	}
	for _, band := range []v.EQBand{{Frequency: 22050, Q: 1}, {Frequency: 500, Q: 0}, {Frequency: 500, Q: 1, GainDB: math.NaN()}} {
		if _, err := e.NewPlayer(&track{}, v.Options{Equalizer: []v.EQBand{band}}); err != v.ErrDSP {
			t.Fatal(err)
		}
	}
}
