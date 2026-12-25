//go:build windows && (amd64 || arm64)

package velsonic_test

import (
	"errors"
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

// A failed asynchronous activation must release the COM session before retry.
func TestAsyncEndpointRetry(t *testing.T) {
	if os.Getenv("VELSONIC_WASAPI_TEST") != "1" {
		t.Skip("requires a Windows render device")
	}
	bad, err := wasapi.OpenStereo("velsonic-missing-endpoint", 48000)
	check(t, err)
	e, err := v.NewEngineAsync(bad)
	check(t, err)
	if !errors.Is(e.WaitStarted(), v.ErrDevice) || !errors.Is(e.Close(), v.ErrDevice) {
		t.Fatal("missing endpoint did not fail")
	}
	d, err := wasapi.OpenStereo("", 48000)
	check(t, err)
	e, err = v.NewEngineAsync(d)
	check(t, err)
	defer e.Close()
	f := e.Format()
	f.TotalFrames = 24000
	p := play(t, e, &silentSource{f, 48000}, v.Options{})
	check(t, e.WaitStarted())
	id := d.Info().ID
	if id == "" || d.Switch("velsonic-missing-endpoint") == nil || d.Info().ID != id {
		t.Fatal(d.Info())
	}
	st := wait(t, p, func(s v.Status) bool { return s.Err != nil || s.State == v.Ended })
	if st.Err != nil || st.Position != f.TotalFrames || st.Underruns != 0 {
		t.Fatal(st)
	}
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

// Reuse a running endpoint, as for a track change. Report Play separately
// from preparation; the prebuffered case is not a cold start.
func BenchmarkSharedReuse(b *testing.B) {
	if os.Getenv("VELSONIC_WASAPI_TEST") != "1" {
		b.Skip("requires a Windows render device")
	}
	for _, mode := range []string{"new-player", "prepared"} {
		b.Run(mode, func(b *testing.B) {
			d, err := wasapi.Open("")
			check(b, err)
			e, err := v.NewEngine(d)
			check(b, err)
			defer e.Close()
			f := e.Format()
			f.SampleRate = 44100
			f.TotalFrames = 44100
			var first, prepare time.Duration
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				begin := time.Now()
				p, err := e.NewPlayer(&silentSource{f, 44100 * f.Channels}, v.Options{})
				check(b, err)
				if mode == "prepared" {
					check(b, p.Prepare())
					ready(b, p)
				}
				start := time.Now()
				prepare += start.Sub(begin)
				check(b, p.Play())
				for p.Status().Position == 0 {
					if time.Since(start) > 3*time.Second {
						b.Fatal(p.Status())
					}
					time.Sleep(time.Millisecond)
				}
				first += time.Since(start)
				check(b, p.Stop())
			}
			b.ReportMetric(float64(first)/1e6/float64(b.N), "ms/first-position")
			b.ReportMetric(float64(prepare)/1e6/float64(b.N), "ms/prepare")
		})
	}
}

// Unlike rapid player replacement, these cases let the endpoint reach its
// full steady-state depth before entering idle or parking. Use a fixed Nx.
func BenchmarkSharedResume(b *testing.B) {
	if os.Getenv("VELSONIC_WASAPI_TEST") != "1" {
		b.Skip("requires a Windows render device")
	}
	for _, delay := range []time.Duration{120 * time.Millisecond, 450 * time.Millisecond} {
		b.Run(delay.String(), func(b *testing.B) {
			dev, err := wasapi.Open("")
			check(b, err)
			d := &measuredDevice{Device: dev}
			e, err := v.NewEngine(d)
			check(b, err)
			defer e.Close()
			f := e.Format()
			f.TotalFrames = -1
			p := play(b, e, &silentSource{f, int(^uint(0) >> 1)}, v.Options{})
			var total time.Duration
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				time.Sleep(180 * time.Millisecond)
				check(b, p.Pause())
				time.Sleep(delay)
				pos := p.Status().Position
				b.StartTimer()
				start := time.Now()
				check(b, p.Play())
				for p.Status().Position <= pos {
					if time.Since(start) > 3*time.Second {
						b.Fatal(p.Status())
					}
					time.Sleep(time.Millisecond)
				}
				total += time.Since(start)
			}
			b.StopTimer()
			if st := p.Status(); st.Err != nil || st.Underruns != 0 {
				b.Fatal(st)
			}
			check(b, e.Close())
			d.reportWrites(b)
			b.ReportMetric(float64(total)/1e6/float64(b.N), "ms/resume")
		})
	}
}

// Compare in separate processes with -benchtime=1x for cold-start timings.
// First observed presentation is not a measurement of acoustic latency.
func BenchmarkSharedStart(b *testing.B) {
	if os.Getenv("VELSONIC_WASAPI_TEST") != "1" {
		b.Skip("requires a Windows render device")
	}
	modes := []string{"probe", "stereo", "parallel", "native"}
	if os.Getenv("VELSONIC_WASAPI_LOW_LATENCY") == "1" {
		modes = append(modes, "low")
	}
	for _, mode := range modes {
		b.Run(mode, func(b *testing.B) {
			var open, first time.Duration
			for i := 0; i < b.N; i++ {
				start := time.Now()
				var d *wasapi.Device
				var err error
				if mode == "low" {
					d, err = wasapi.OpenLowLatency("")
				} else if mode == "probe" || mode == "native" {
					d, err = wasapi.Open("")
				} else {
					d, err = wasapi.OpenStereo("", 48000)
				}
				check(b, err)
				create := v.NewEngine
				if mode == "parallel" || mode == "native" || mode == "low" {
					create = v.NewEngineAsync
				}
				e, err := create(d)
				check(b, err)
				f := e.Format()
				f.TotalFrames = int64(f.SampleRate)
				p := play(b, e, &silentSource{f, f.SampleRate * f.Channels}, v.Options{})
				check(b, e.WaitStarted())
				open += time.Since(start)
				if i == 0 {
					b.ReportMetric(float64(d.Info().PeriodFrames), "frames/period")
				}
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
