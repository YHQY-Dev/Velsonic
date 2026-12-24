//go:build windows && (amd64 || arm64)

package velsonic_test

import (
	"os"
	"runtime"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	v "github.com/YHQY-Dev/velsonic"
	"github.com/YHQY-Dev/velsonic/wasapi"
)

// Count callbacks separately from audible progress. Only the serial device
// thread writes these counters; the test reads them after Close joins it.
type measuredDevice struct {
	*wasapi.Device
	calls int64
	first time.Time
}

func (d *measuredDevice) Start(out func([]float32, int64) error, fail func(error)) error {
	return d.Device.Start(func(dst []float32, at int64) error {
		if d.calls == 0 {
			d.first = time.Now()
		}
		d.calls++
		return out(dst, at)
	}, fail)
}

type measuredSource struct {
	silentSource
	reads, bursts atomic.Int64
	last          time.Time
}

func (s *measuredSource) Read(p []float32) (int, error) {
	now := time.Now()
	if now.Sub(s.last) > time.Millisecond {
		s.bursts.Add(1)
	}
	s.last = now
	s.reads.Add(1)
	return s.silentSource.Read(p)
}

var getHandles = syscall.NewLazyDLL("kernel32.dll").NewProc("GetProcessHandleCount")

type resources struct {
	cpu                  time.Duration
	handles              uint32
	goroutines, threads  int
	heap, alloc, objects uint64
}

func snapshot(t testing.TB) resources {
	t.Helper()
	var r resources
	h, err := syscall.GetCurrentProcess()
	check(t, err)
	var a, b, k, u syscall.Filetime
	if ok, _, err := getHandles.Call(uintptr(h), uintptr(unsafe.Pointer(&r.handles))); ok == 0 {
		t.Fatal(err)
	}
	r.goroutines = runtime.NumGoroutine()
	r.threads, _ = runtime.ThreadCreateProfile(nil)
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	r.heap, r.alloc, r.objects = m.HeapAlloc, m.TotalAlloc, m.Mallocs
	check(t, syscall.GetProcessTimes(h, &a, &b, &k, &u))
	ticks := func(f syscall.Filetime) uint64 { return uint64(f.HighDateTime)<<32 | uint64(f.LowDateTime) }
	r.cpu = time.Duration(ticks(k)+ticks(u)) * 100 * time.Nanosecond
	return r
}

// Run each version in a fresh process. Read bursts approximate refills, not
// kernel context switches. The first callback can contain only silence.
func TestPlaybackProfile(t *testing.T) {
	raw := os.Getenv("VELSONIC_WASAPI_PROFILE")
	if raw == "" {
		t.Skip("set VELSONIC_WASAPI_PROFILE to a duration, e.g. 60s")
	}
	window, err := time.ParseDuration(raw)
	check(t, err)
	if window < time.Second || window > time.Hour {
		t.Fatal(raw)
	}
	start := time.Now()
	dev, err := wasapi.Open("")
	check(t, err)
	probed := time.Now()
	d := &measuredDevice{Device: dev}
	e, err := v.NewEngineAsync(d)
	check(t, err)
	defer e.Close()
	f := e.Format()
	f.SampleRate = 44100
	f.TotalFrames = -1
	src := &measuredSource{silentSource: silentSource{f, int(^uint(0) >> 1)}}
	p := play(t, e, src, v.Options{BufferFrames: e.Format().SampleRate / 4, PrebufferFrames: e.Format().SampleRate / 40})
	check(t, e.WaitStarted())
	opened := time.Now()
	for p.Status().Position == 0 {
		if time.Since(start) > 5*time.Second {
			t.Fatal(p.Status())
		}
		time.Sleep(time.Millisecond)
	}
	progress := time.Now()
	paused := os.Getenv("VELSONIC_WASAPI_PAUSED") == "1"
	if paused {
		check(t, p.Pause())
	}
	// Let the default endpoint observer start and queued PCM drain.
	time.Sleep(1200 * time.Millisecond)
	runtime.GC()
	before := snapshot(t)
	reads, bursts := src.reads.Load(), src.bursts.Load()
	pos := p.Status().Position
	at := time.Now()
	time.Sleep(window)
	elapsed := time.Since(at)
	after := snapshot(t)
	st := p.Status()
	reads = src.reads.Load() - reads
	bursts = src.bursts.Load() - bursts
	check(t, e.Close())
	t.Logf("probe=%s open=%s callback=%s progress=%s callbacks=%d reads=%d bursts=%d cpu=%.3f%% heap=%d->%d bytes=%d allocs=%d handles=%d->%d goroutines=%d->%d threadProfiles=%d->%d underruns=%d", probed.Sub(start), opened.Sub(start), d.first.Sub(start), progress.Sub(start), d.calls, reads, bursts, 100*float64(after.cpu-before.cpu)/float64(elapsed), before.heap, after.heap, after.alloc-before.alloc, after.objects-before.objects, before.handles, after.handles, before.goroutines, after.goroutines, before.threads, after.threads, st.Underruns)
	if paused && (reads != 0 || st.Position != pos) {
		t.Fatal("paused stream advanced", reads, pos, st)
	}
	if st.Err != nil || st.Underruns != 0 || !paused && st.Position-pos < int64(0.95*elapsed.Seconds()*44100) {
		t.Fatal(st)
	}
}

// Exercise the default endpoint observer as well as the client apartment.
// Compare settled samples after warm-up, excluding the DLL loader's first use.
func TestSharedLifetime(t *testing.T) {
	if os.Getenv("VELSONIC_WASAPI_LIFETIME") != "1" {
		t.Skip("requires repeated shared endpoint opens")
	}
	var first resources
	for i := 0; i < 24; i++ {
		d, err := wasapi.Open("")
		check(t, err)
		e, err := v.NewEngine(d)
		check(t, err)
		time.Sleep(650 * time.Millisecond)
		check(t, e.Close())
		if i%6 != 5 {
			continue
		}
		runtime.GC()
		now := snapshot(t)
		t.Logf("cycles=%d handles=%d goroutines=%d heap=%d", i+1, now.handles, now.goroutines, now.heap)
		if i == 5 {
			first = now
		}
		if now.handles > first.handles+12 || now.goroutines > first.goroutines+2 {
			t.Fatal("unbounded resources after Close", first, now)
		}
	}
}
