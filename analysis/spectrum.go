package analysis

import (
	"errors"
	"math"
	"math/bits"
	"math/cmplx"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

// Spectrum computes a one-sided linear amplitude spectrum of one channel.
// A Spectrum reuses its workspace; calls on one instance must be serialized.
type Spectrum struct {
	window      []float64
	reverse     []int
	roots, work []complex128
}

var errSpectrum = errors.New("analysis: invalid spectrum dimensions")

// NewSpectrum uses a periodic Hann window and a radix-2 FFT. Size must be
// a power of two between 8 and 65536 frames inclusive.
func NewSpectrum(size int) (*Spectrum, error) {
	if size < 8 || size > 65536 || size&(size-1) != 0 {
		return nil, errSpectrum
	}
	s := &Spectrum{make([]float64, size), make([]int, size), make([]complex128, size/2), make([]complex128, size)}
	shift := bits.UintSize - bits.TrailingZeros(uint(size))
	for i := range s.window {
		phase := 2 * math.Pi * float64(i) / float64(size)
		s.window[i] = 0.5 - 0.5*math.Cos(phase)
		s.reverse[i] = int(bits.Reverse(uint(i)) >> shift)
		if i < size/2 {
			s.roots[i] = cmplx.Rect(1, -phase)
		}
	}
	return s, nil
}

// Amplitudes reads exactly size interleaved frames. Bin k corresponds to
// k*sampleRate/size Hz. dst must hold size/2+1 values, including DC and
// Nyquist. A full-scale bin-centered sinusoid has unit amplitude.
func (s *Spectrum) Amplitudes(dst []float64, samples []float32, channels, channel int) error {
	n := len(s.window)
	if channels < 1 || channel < 0 || channel >= channels || len(samples)%channels != 0 || len(samples)/channels != n || len(dst) < n/2+1 {
		return errSpectrum
	}
	x := s.work
	for i, w := range s.window {
		x[s.reverse[i]] = complex(w*float64(pcm.Finite(samples[i*channels+channel])), 0)
	}
	for width := 2; width <= n; width *= 2 {
		half, step := width/2, n/width
		for base := 0; base < n; base += width {
			for j := 0; j < half; j++ {
				a, b := x[base+j], x[base+j+half]*s.roots[j*step]
				x[base+j], x[base+j+half] = a+b, a-b
			}
		}
	}
	for i, z := range x[:n/2+1] {
		dst[i] = cmplx.Abs(z) * 4 / float64(n)
	}
	dst[0] *= 0.5
	dst[n/2] *= 0.5
	return nil
}
