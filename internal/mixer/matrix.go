// Adapted from Velora v1.4.0 playback/output.go (Apache-2.0); see NOTICE.

// Package mixer maps interleaved source frames into output channels.
package mixer

import (
	"math"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

// Matrix folds a constant gain into every coefficient at construction.
// A nil coefficient table is the original channel order, not a downmix.
type Matrix struct {
	weights  []float64
	gain     float64
	channels int
}

func New(inputs int, rows [][]float64, gain float64) (Matrix, error) {
	if inputs < 1 || inputs > 32 || len(rows) > 32 || gain < 0 || math.IsNaN(gain) || math.IsInf(gain, 0) {
		return Matrix{}, pcm.ErrFormat
	}
	if rows == nil {
		return Matrix{gain: gain, channels: inputs}, nil
	}
	if len(rows) == 0 {
		return Matrix{}, pcm.ErrFormat
	}
	m := Matrix{weights: make([]float64, inputs*len(rows)), channels: len(rows)}
	identity := inputs == len(rows)
	for i, row := range rows {
		if len(row) != inputs {
			return Matrix{}, pcm.ErrFormat
		}
		for j, v := range row {
			v *= gain
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return Matrix{}, pcm.ErrFormat
			}
			if (i == j && v != 1) || (i != j && v != 0) {
				identity = false
			}
			m.weights[i*inputs+j] = v
		}
	}
	if identity {
		return Matrix{channels: inputs, gain: 1}, nil
	}
	return m, nil
}

func (m Matrix) Channels() int  { return m.channels }
func (m Matrix) Identity() bool { return m.weights == nil && m.gain == 1 }

// Apply writes a complete frame without clipping or quantizing before filtering.
func (m Matrix) Apply(dst []float64, src []float32) {
	if m.weights == nil {
		for i, v := range src {
			dst[i] = float64(v) * m.gain
		}
		return
	}
	for ch := 0; ch < m.channels; ch++ {
		var sum float64
		for i, w := range m.weights[ch*len(src) : (ch+1)*len(src)] {
			sum += w * float64(src[i])
		}
		dst[ch] = sum
	}
}
