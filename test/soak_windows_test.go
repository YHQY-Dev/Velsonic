//go:build windows && (amd64 || arm64)

package velsonic_test

import (
	"os"
	"runtime"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
	"github.com/YHQY-Dev/velsonic/wasapi"
)

// Opt in separately: this can keep the shared endpoint active for hours.
func TestSharedSoak(t *testing.T) {
	raw := os.Getenv("VELSONIC_WASAPI_SOAK")
	if raw == "" {
		t.Skip("set VELSONIC_WASAPI_SOAK to a duration, e.g. 1h")
	}
	duration, err := time.ParseDuration(raw)
	check(t, err)
	if duration < 10*time.Second || duration > 24*time.Hour {
		t.Fatal("duration must be 10s to 24h")
	}
	d, err := wasapi.OpenStereo("", 48000)
	check(t, err)
	e, err := v.NewEngineAsync(d)
	check(t, err)
	defer e.Close()
	f := d.Format()
	f.SampleRate = 44100
	f.TotalFrames = int64(duration) * 44100 / int64(time.Second)
	start := time.Now()
	p := play(t, e, &silentSource{f, int(f.TotalFrames) * 2}, v.Options{Quality: v.High})
	check(t, e.WaitStarted())
	var last int64
	var before, after runtime.MemStats
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	progress := start
	for range tick.C {
		st := p.Status()
		check(t, st.Err)
		if st.Position < last || st.Position > f.TotalFrames {
			t.Fatal(st)
		}
		if st.Position > last {
			progress = time.Now()
		}
		if last == 0 && st.Position > 0 {
			runtime.GC()
			runtime.ReadMemStats(&before)
		}
		last = st.Position
		if st.State == v.Ended {
			break
		}
		if time.Since(progress) > 8*time.Second || time.Since(start) > duration+15*time.Second {
			t.Fatal("stalled", st)
		}
	}
	elapsed := time.Since(start)
	runtime.GC()
	runtime.ReadMemStats(&after)
	st := p.Status()
	t.Logf("frames=%d elapsed=%s underruns=%d heap=%d->%d allocated=%d goroutines=%d", last, elapsed, st.Underruns, before.HeapAlloc, after.HeapAlloc, after.TotalAlloc-before.TotalAlloc, runtime.NumGoroutine())
	if last != f.TotalFrames || st.Underruns != 0 || elapsed < duration-duration/100 {
		t.Fatal(st)
	}
	check(t, e.Close())
}
