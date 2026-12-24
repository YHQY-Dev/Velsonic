package velsonic_test

import (
	"io"
	"runtime"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
)

// Separate declared PCM duration from the cursor's real EOF. The final
// non-empty block deliberately arrives without an error.
type sizedClip struct {
	format    v.Format
	remaining int
}

func (s *sizedClip) Info() v.Format { return s.format }
func (s *sizedClip) Read(p []float32) (int, error) {
	if s.remaining == 0 {
		return 0, io.EOF
	}
	n := min(len(p), s.remaining)
	for i := range p[:n] {
		p[i] = 1
	}
	s.remaining -= n
	return n, nil
}

func TestShortClipCapacityHint(t *testing.T) {
	// A partial final output step and a separate EOF fit before first pull.
	out := v.Format{SampleRate: 48000, Channels: 2, TotalFrames: -1}
	e, d := engine(t, out, 512)
	f := stereo
	f.TotalFrames = 44101
	opt := v.Options{BufferFrames: 144000, PrebufferFrames: 1200}
	p := play(t, e, &sizedClip{f, 88202}, opt)
	loaded(t, p)
	check(t, p.Stop())
	// An understated length must never become an artificial end marker.
	f = out
	f.TotalFrames = 1
	const frames = 33001
	p = play(t, e, &sizedClip{f, 2 * frames}, opt)
	ready(t, p)
	var block [1024]float32
	n := 0
	limit := time.Now().Add(3 * time.Second)
	for p.Status().State != v.Ended {
		if time.Now().After(limit) {
			t.Fatal(n, p.Status())
		}
		check(t, d.Pull(block[:]))
		check(t, d.Advance(512))
		for _, x := range block {
			if x == 1 {
				n++
			} else if x != 0 {
				t.Fatal(x)
			}
		}
		runtime.Gosched()
	}
	if n != frames*2 || p.Status().Position != frames {
		t.Fatal(n, p.Status())
	}
}

// Keep the real input identical to isolate storage reserved from metadata.
func BenchmarkClipReservation(b *testing.B) {
	for _, tc := range []struct {
		name   string
		length int64
	}{{"1s", 44100}, {"long", 44100 * 300}, {"unknown", -1}} {
		b.Run(tc.name, func(b *testing.B) {
			out := stereo
			out.SampleRate = 48000
			e, _ := engine(b, out, 512)
			f := stereo
			f.TotalFrames = tc.length
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				p := play(b, e, &sizedClip{f, 88200}, v.Options{BufferFrames: 144000})
				loaded(b, p)
				check(b, p.Stop())
			}
		})
	}
}
