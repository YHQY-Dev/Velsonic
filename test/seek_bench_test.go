package velsonic_test

import (
	v "github.com/YHQY-Dev/velsonic"
	"testing"
)

// Measure control, cursor join, filter setup and the first 25 ms of new
// device PCM. There is no hardware clock or network wait in this benchmark.
func BenchmarkSeekReady(b *testing.B) {
	f := stereo
	f.SampleRate = 48000
	e, _ := engine(b, f, 480)
	p := play(b, e, &continuous{}, v.Options{BufferFrames: 12000, PrebufferFrames: 1200})
	awaitReady := func() {
		for !p.Status().Ready {
			if _, ok := <-p.Changes(); !ok {
				b.Fatal(p.Status())
			}
		}
	}
	awaitReady()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := p.SeekFrame(int64(i)); err != nil {
			b.Fatal(err)
		}
		awaitReady()
	}
}
