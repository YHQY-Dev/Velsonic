package buffer

import "testing"

// Report one write/read pair per operation. Count payload bytes only once.
func BenchmarkStereoRoundTrip(b *testing.B) {
	for _, tc := range []struct {
		name             string
		frames, capacity int
	}{
		{"1Frame", 1, 1024},
		{"128Frames", 128, 1024},
		{"512Frames", 512, 1024},
		{"512FramesWrapped", 512, 513},
	} {
		b.Run(tc.name, func(b *testing.B) {
			r := newRing(b, tc.capacity, 2)
			src, dst := make([]float32, tc.frames*2), make([]float32, tc.frames*2)
			b.SetBytes(int64(len(src) * 4))
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if r.Write(src) != tc.frames || r.Read(dst) != tc.frames {
					b.Fatal("short transfer")
				}
			}
		})
	}
}

func BenchmarkEmptyRead(b *testing.B) {
	r := newRing(b, 512, 2)
	var dst [1024]float32
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if r.Read(dst[:]) != 0 {
			b.Fatal("unexpected frame")
		}
	}
}
