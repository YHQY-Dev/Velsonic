package analysis

import "testing"

func BenchmarkMeterStereo(b *testing.B) {
	m, err := NewMeter(44100, []float64{1, 1}, 0, nil)
	if err != nil {
		b.Fatal(err)
	}
	var buf [1024]float32
	for i := range buf {
		buf[i] = float32(i%17) / 16
	}
	b.SetBytes(4 * int64(len(buf)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.Add(buf[:])
	}
}
