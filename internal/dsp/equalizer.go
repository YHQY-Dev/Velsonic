// Package dsp implements stateful PCM processing independent of device I/O.
package dsp

import (
	"errors"
	"math"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

var ErrConfig = errors.New("velsonic: invalid DSP configuration")

// Band is a peaking equalizer section. Frequency is in Hz, Q controls
// bandwidth (0.1 to 30), and GainDB ranges from -24 to +24 dB.
type Band struct{ Frequency, Q, GainDB float64 }

type section struct{ b0, b1, b2, a2 float64 }
type Plan []section

// Compile builds normalized peaking biquads at the post-resampling rate.
// b1 equals a1. Store coefficients separately from per-generation history.
func Compile(rate int, bands []Band) (Plan, error) {
	if len(bands) > 32 {
		return nil, ErrConfig
	}
	var plan Plan
	for _, b := range bands {
		if !(b.Frequency >= 1 && b.Frequency < float64(rate)/2 && b.Q >= 0.1 && b.Q <= 30 && math.Abs(b.GainDB) <= 24) {
			return nil, ErrConfig
		}
		if b.GainDB == 0 {
			continue
		}
		sin, cos := math.Sincos(2 * math.Pi * b.Frequency / float64(rate))
		a := math.Pow(10, b.GainDB/40)
		alpha := sin / (2 * b.Q)
		scale := 1 / (1 + alpha/a)
		s := section{(1 + alpha*a) * scale, -2 * cos * scale, (1 - alpha*a) * scale, (1 - alpha/a) * scale}
		if math.Abs(s.a2) >= 1 || math.Abs(s.b1) >= 1+s.a2 {
			return nil, ErrConfig
		}
		plan = append(plan, s)
	}
	return plan, nil
}

type state struct{ z1, z2 float64 }
type Equalizer struct {
	plan     Plan
	history  []state
	channels int
}

func (p Plan) New(channels int) Equalizer {
	return Equalizer{p, make([]state, len(p)*channels), channels}
}
func (e *Equalizer) Process(samples []float32) {
	if len(e.plan) == 0 {
		return
	}
	for i, sample := range samples {
		x := float64(sample)
		if math.IsNaN(x) || math.IsInf(x, 0) {
			x = 0
		}
		base := (i % e.channels) * len(e.plan)
		for j, b := range e.plan {
			h := &e.history[base+j]
			y := b.b0*x + h.z1
			h.z1 = b.b1*(x-y) + h.z2
			h.z2 = b.b2*x - b.a2*y
			x = y
		}
		samples[i] = pcm.Finite(float32(x))
	}
}
