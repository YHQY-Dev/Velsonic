package resample

import (
	"testing"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

type continuous struct{}

func (continuous) Info() pcm.Format {
	return pcm.Format{SampleRate: 44100, Channels: 2, TotalFrames: -1}
}
func (continuous) Read(p []float32) (int, error) {
	for i := range p {
		p[i] = float32(i%17) / 16
	}
	return len(p), nil
}

func BenchmarkResampleStereo(b *testing.B) {
	benchmarkStereo(b, 48000)
}

func BenchmarkPassthroughStereo(b *testing.B) {
	benchmarkStereo(b, 44100)
}

func benchmarkStereo(b *testing.B, rate int) {
	out, err := New(continuous{}, rate, nil, 1)
	if err != nil {
		b.Fatal(err)
	}
	var buf [1024]float32
	b.SetBytes(4 * int64(len(buf)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if n, e := out.Read(buf[:]); n != len(buf) || e != nil {
			b.Fatal(n, e)
		}
	}
}
