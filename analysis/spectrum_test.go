package analysis

import (
	"math"
	"math/cmplx"
	"testing"
)

func TestSpectrumAgainstDFT(t *testing.T) {
	const n = 128
	s, err := NewSpectrum(n)
	if err != nil {
		t.Fatal(err)
	}
	var pcm [2 * n]float32
	var bins [n/2 + 1]float64
	for i := 0; i < n; i++ {
		pcm[i*2] = 1
		pcm[2*i+1] = float32(i%13-6) / 8
	}
	for ch := 0; ch < 2; ch++ {
		if err := s.Amplitudes(bins[:], pcm[:], 2, ch); err != nil {
			t.Fatal(err)
		}
		for k, got := range bins {
			var z complex128
			for i := 0; i < n; i++ {
				a := 2 * math.Pi * float64(i) / n
				z += cmplx.Rect(float64(pcm[i*2+ch])*(1-math.Cos(a))/2, -float64(k)*a)
			}
			want := cmplx.Abs(z) * 4 / n
			if k == 0 || k == n/2 {
				want /= 2
			}
			if math.Abs(got-want) > 1e-12 {
				t.Fatal(k, got, want)
			}
		}
	}
	if a := testing.AllocsPerRun(100, func() { s.Amplitudes(bins[:], pcm[:], 2, 1) }); a != 0 {
		t.Fatal(a)
	}
	if s.Amplitudes(bins[:], pcm[:], 2, 2) == nil || s.Amplitudes(bins[:1], pcm[:], 2, 0) == nil {
		t.Fatal("invalid dimensions")
	}
	for _, size := range []int{-1, 4, 17, 131072} {
		if _, err := NewSpectrum(size); err == nil {
			t.Fatal(size)
		}
	}
}
func BenchmarkSpectrum2048(b *testing.B) {
	s, _ := NewSpectrum(2048)
	var dst [1025]float64
	var pcm [4096]float32
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.Amplitudes(dst[:], pcm[:], 2, 0)
	}
}
