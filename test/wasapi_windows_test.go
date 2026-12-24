//go:build windows && (amd64 || arm64)

package velsonic_test

import (
	"io"
	"os"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
	"github.com/YHQY-Dev/velsonic/wasapi"
)

type silentSource struct {
	f    v.Format
	left int
}

func (s *silentSource) Info() v.Format { return s.f }
func (s *silentSource) Read(p []float32) (int, error) {
	n := min(len(p), s.left)
	clear(p[:n])
	s.left -= n
	if s.left == 0 {
		return n, io.EOF
	}
	return n, nil
}

// Exclusive acquisition can interrupt other applications. Never opt into it
// via the shared-mode test switch.
func TestWASAPIExclusiveSilent(t *testing.T) {
	if os.Getenv("VELSONIC_WASAPI_EXCLUSIVE_TEST") != "1" {
		t.Skip("requires permission to take exclusive control of a render endpoint")
	}
	d, err := wasapi.OpenExclusive(os.Getenv("VELSONIC_WASAPI_ENDPOINT"), wasapi.ExclusiveOptions{SampleRate: 48000, ChannelMask: 3, Encoding: wasapi.PCM16})
	check(t, err)
	e, err := v.NewEngine(d)
	check(t, err)
	defer e.Close()
	info := d.Info()
	if !info.Exclusive || info.Encoding != wasapi.PCM16 || info.BufferFrames <= 0 {
		t.Fatal(info)
	}
	f := d.Format()
	f.TotalFrames = 24000
	p := play(t, e, &silentSource{f, 48000}, v.Options{})
	start := time.Now()
	st := wait(t, p, func(s v.Status) bool { return s.State == v.Ended || s.Err != nil })
	check(t, st.Err)
	if st.Position != f.TotalFrames || time.Since(start) < 400*time.Millisecond {
		t.Fatal(st)
	}
	check(t, e.Close())
}

func TestWASAPISilent(t *testing.T) {
	if os.Getenv("VELSONIC_WASAPI_TEST") != "1" {
		t.Skip("requires a Windows render device")
	}
	devices, err := wasapi.Devices()
	check(t, err)
	if len(devices) == 0 {
		t.Fatal("no render endpoint")
	}
	d, err := wasapi.Open("")
	check(t, err)
	e, err := v.NewEngine(d)
	check(t, err)
	defer e.Close()
	f := d.Format()
	info := d.Info()
	t.Logf("endpoints=%d format=%+v frames=%d latency=%v MMCSS=%t", len(devices), f, info.BufferFrames, info.Latency, info.MMCSS)
	if !info.Default || info.ID == "" || info.BufferFrames < 1 {
		t.Fatal("invalid stream")
	}
	f.TotalFrames = int64(f.SampleRate) * 2
	p, err := e.NewPlayer(&silentSource{f, int(f.TotalFrames) * f.Channels}, v.Options{})
	check(t, err)
	check(t, p.Play())
	start := time.Now()
	var last int64
	switched := false
	for time.Since(start) < 10*time.Second {
		st := p.Status()
		check(t, st.Err)
		if st.Position < last || st.Position > f.TotalFrames {
			t.Fatal(st)
		}
		last = st.Position
		if !switched && last > 0 {
			if d.Switch("not-a-render-device") == nil || d.Info() != info {
				t.Fatal("invalid switch changed stream")
			}
			target := info.ID
			for _, dev := range devices {
				if dev.ID != target {
					target = dev.ID
					break
				}
			}
			check(t, d.Switch(target))
			if d.Info().Default || d.Info().ID != target {
				t.Fatal("pin failed")
			}
			time.Sleep(150 * time.Millisecond)
			check(t, d.Switch(""))
			switched = true
		}
		if st.State == v.Ended {
			if !switched || !d.Info().Default || last != f.TotalFrames || time.Since(start) < 1800*time.Millisecond {
				t.Fatal(st)
			}
			t.Logf("presented=%d underruns=%d elapsed=%v", last, st.Underruns, time.Since(start))
			check(t, e.Close())
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out: %+v", p.Status())
}
