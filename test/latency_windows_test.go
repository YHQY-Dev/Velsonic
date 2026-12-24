//go:build windows && (amd64 || arm64)

package velsonic_test

import (
	"os"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
	"github.com/YHQY-Dev/velsonic/wasapi"
)

// The fixed bus does not resolve an endpoint until Start.
func TestFixedStereoBus(t *testing.T) {
	for _, r := range []int{-1, 0, 768001} {
		if _, err := wasapi.OpenStereo("", r); err != v.ErrFormat {
			t.Fatal(r, err)
		}
	}
	d, err := wasapi.OpenStereo("not-a-device", 48000)
	check(t, err)
	if d.Format() != (v.Format{SampleRate: 48000, Channels: 2, Layout: "FL FR", TotalFrames: -1}) {
		t.Fatal(d.Format())
	}
	check(t, d.Close())
}

// Exercise the two independent clocks and prebuffer gates on a real endpoint.
func TestFixedStereoHandoff(t *testing.T) {
	if os.Getenv("VELSONIC_WASAPI_TEST") != "1" {
		t.Skip("requires a Windows render device")
	}
	d, err := wasapi.OpenStereo("", 48000)
	check(t, err)
	e, err := v.NewEngine(d)
	check(t, err)
	defer e.Close()
	prepare := func(rate int) *v.Player {
		f := e.Format()
		f.SampleRate = rate
		f.TotalFrames = int64(rate / 2)
		p, err := e.NewPlayer(&silentSource{f, rate}, v.Options{})
		check(t, err)
		check(t, p.Prepare())
		ready(t, p)
		return p
	}
	a, b := prepare(44100), prepare(96000)
	check(t, a.Chain(b))
	check(t, a.Play())
	for _, p := range []*v.Player{a, b} {
		st := wait(t, p, func(s v.Status) bool { return s.State == v.Ended || s.Err != nil })
		check(t, st.Err)
		t.Logf("presented=%d underruns=%d", st.Position, st.Underruns)
		if (p == a && st.Position != 22050) || (p == b && st.Position != 48000) {
			t.Fatal(st)
		}
	}
}

// Compare in separate processes with -benchtime=1x for cold-start timings.
// First observed presentation is not a measurement of acoustic latency.
func BenchmarkSharedStart(b *testing.B) {
	if os.Getenv("VELSONIC_WASAPI_TEST") != "1" {
		b.Skip("requires a Windows render device")
	}
	for _, mode := range []string{"probe", "stereo"} {
		b.Run(mode, func(b *testing.B) {
			var open, first time.Duration
			for i := 0; i < b.N; i++ {
				start := time.Now()
				var d *wasapi.Device
				var err error
				if mode == "probe" {
					d, err = wasapi.Open("")
				} else {
					d, err = wasapi.OpenStereo("", 48000)
				}
				check(b, err)
				e, err := v.NewEngine(d)
				check(b, err)
				open += time.Since(start)
				f := e.Format()
				f.TotalFrames = int64(f.SampleRate)
				p := play(b, e, &silentSource{f, f.SampleRate * f.Channels}, v.Options{})
				for p.Status().Position == 0 {
					if time.Since(start) > 3*time.Second {
						e.Close()
						b.Fatal("no progress", p.Status())
					}
					time.Sleep(time.Millisecond)
				}
				first += time.Since(start)
				check(b, e.Close())
			}
			b.ReportMetric(float64(open)/1e6/float64(b.N), "ms/open")
			b.ReportMetric(float64(first)/1e6/float64(b.N), "ms/first-position")
		})
	}
}
