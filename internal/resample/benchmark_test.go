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
	b.Run("Balanced/up", func(b *testing.B) { benchmarkStereo(b, 48000, Balanced) })
	b.Run("High/up", func(b *testing.B) { benchmarkStereo(b, 48000, High) })
	b.Run("Balanced/down", func(b *testing.B) { benchmarkStereo(b, 32000, Balanced) })
	b.Run("High/down", func(b *testing.B) { benchmarkStereo(b, 32000, High) })
}

func BenchmarkPassthroughStereo(b *testing.B) {
	benchmarkStereo(b, 44100, Balanced)
}

func BenchmarkSeekStereo(b *testing.B) {
	for name, q := range map[string]Quality{"Balanced": Balanced, "High": High} {
		b.Run(name, func(b *testing.B) {
			// Warm the coefficient cache before timing reconstruction after seek.
			if _, err := NewWithQuality(continuous{}, 48000, nil, 1, q); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := NewWithQuality(continuous{}, 48000, nil, 1, q); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func benchmarkStereo(b *testing.B, rate int, quality Quality) {
	out, err := NewWithQuality(continuous{}, rate, nil, 1, quality)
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
