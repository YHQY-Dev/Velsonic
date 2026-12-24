package pcm

import (
	"errors"
	"math"
)

// Finite replaces NaNs and infinities with silence, preserving finite headroom.
func Finite(x float32) float32 {
	if math.Float32bits(x)&0x7f800000 == 0x7f800000 {
		return 0
	}
	return x
}

func Sanitize(samples []float32) {
	for i, x := range samples {
		samples[i] = Finite(x)
	}
}

var ErrFormat = errors.New("velsonic: invalid PCM format")

// Format is fixed for a source. Layout is an ordered channel description
// (e.g. "FL FR"); empty means unknown. TotalFrames is -1 if unknown.
type Format struct {
	SampleRate, Channels int
	Layout               string
	TotalFrames          int64
}

func (f Format) Valid() bool { return f.SampleRate > 0 && f.Channels > 0 && f.TotalFrames >= -1 }

// Source has one cursor. Read counts samples, not frames, and may return
// partial frames or data with an error. It must not retain the buffer.
// Full scale is 1; values outside [-1,1] are valid.
type Source interface {
	Info() Format
	Read([]float32) (int, error)
}
