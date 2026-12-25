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
	calls            int64
	first            time.Time
	initial, largest int
	clockOnly        int64
	renderID         atomic.Uint32
}

func (d *measuredDevice) Start(out func([]float32, int64) error, fail func(error)) error {
	channels := d.Format().Channels
	return d.Device.Start(func(dst []float32, at int64) error {
		frames := len(dst) / channels
		if d.calls == 0 {
			d.first = time.Now()
			d.initial = frames
			id, _, _ := getThreadID.Call()
			d.renderID.Store(uint32(id))
		} else if frames == 0 {
			d.clockOnly++
		} else {
			d.largest = max(d.largest, frames)
		}
		d.calls++
		return out(dst, at)
	}, fail)
}

// A full-buffer refill after priming can indicate empty endpoint padding,
// which is distinct from starvation of a player's decoded PCM ring.
func (d *measuredDevice) reportWrites(t testing.TB) {
	t.Logf("initialFrames=%d largestRefill=%d capacity=%d clockOnly=%d", d.initial, d.largest, d.Info().BufferFrames, d.clockOnly)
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

var kernel32 = syscall.NewLazyDLL("kernel32.dll")
var getHandles = kernel32.NewProc("GetProcessHandleCount")
var getCycles = kernel32.NewProc("QueryProcessCycleTime")
var getThreadID = kernel32.NewProc("GetCurrentThreadId")
var openThread = kernel32.NewProc("OpenThread")
var queryThreadCycles = kernel32.NewProc("QueryThreadCycleTime")

// Read the initial render apartment from the observer thread, not from
// the event loop. Run on a stable endpoint; replacement creates a new thread.
func renderCounter(t testing.TB, id uint32) func() uint64 {
	t.Helper()
	const queryLimitedInformation = 0x0800
	h, _, err := openThread.Call(queryLimitedInformation, 0, uintptr(id))
	if h == 0 {
		t.Fatal(err)
	}
	t.Cleanup(func() { check(t, syscall.CloseHandle(syscall.Handle(h))) })
	return func() uint64 {
		var cycles uint64
		if ok, _, err := queryThreadCycles.Call(h, uintptr(unsafe.Pointer(&cycles))); ok == 0 {
			t.Fatal(err)
		}
		return cycles
	}
}

type resources struct {
	cpu                  time.Duration
	cycles               uint64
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
	if ok, _, err := getCycles.Call(uintptr(h), uintptr(unsafe.Pointer(&r.cycles))); ok == 0 {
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
	id := ""
	if os.Getenv("VELSONIC_PROFILE_PIN") == "1" {
		list, err := wasapi.Devices()
		check(t, err)
		for _, ep := range list {
			if ep.Default {
				id = ep.ID
				break
			}
		}
		if id == "" {
			t.Fatal("no default endpoint to pin")
		}
		start = time.Now()
	}
	dev, err := wasapi.Open(id)
	check(t, err)
	probed := time.Now()
	d := &measuredDevice{Device: dev}
	e, err := v.NewEngineAsync(d)
	check(t, err)
	defer e.Close()
	f := e.Format()
	if os.Getenv("VELSONIC_PROFILE_NATIVE") != "1" {
		f.SampleRate = 44100
	}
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
	cycles := renderCounter(t, d.renderID.Load())
	threadBefore := cycles()
	before := snapshot(t)
	reads, bursts := src.reads.Load(), src.bursts.Load()
	pos := p.Status().Position
	at := time.Now()
	time.Sleep(window)
	elapsed := time.Since(at)
	after := snapshot(t)
	threadAfter := cycles()
	st := p.Status()
	reads = src.reads.Load() - reads
	bursts = src.bursts.Load() - bursts
	check(t, e.Close())
	t.Logf("probe=%s open=%s callback=%s progress=%s callbacks=%d reads=%d bursts=%d cpu=%.3f%% heap=%d->%d bytes=%d allocs=%d handles=%d->%d goroutines=%d->%d threadProfiles=%d->%d underruns=%d", probed.Sub(start), opened.Sub(start), d.first.Sub(start), progress.Sub(start), d.calls, reads, bursts, 100*float64(after.cpu-before.cpu)/float64(elapsed), before.heap, after.heap, after.alloc-before.alloc, after.objects-before.objects, before.handles, after.handles, before.goroutines, after.goroutines, before.threads, after.threads, st.Underruns)
	// Cycle counts supplement the quantized process times. Do not convert
	// cycles to CPU time: the effective frequency can change during a run.
	t.Logf("sourceHz=%d pinned=%t process cycles/s=%.0f render cycles/s=%.0f", f.SampleRate, id != "", float64(after.cycles-before.cycles)/elapsed.Seconds(), float64(threadAfter-threadBefore)/elapsed.Seconds())
	d.reportWrites(t)
	if paused && (reads != 0 || st.Position != pos) {
		t.Fatal("paused stream advanced", reads, pos, st)
	}
	if st.Err != nil || st.Underruns != 0 || !paused && st.Position-pos < int64(0.95*elapsed.Seconds()*float64(f.SampleRate)) {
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
