package velsonic

import (
	"math"
	"time"

	"github.com/YHQY-Dev/velsonic/internal/dsp"
	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

// EQBand configures one peaking filter at the device sample rate.
type EQBand = dsp.Band

var ErrDSP = dsp.ErrConfig

// Limiter is a channel-linked sample peak limiter. Set Ceiling in linear
// units (0,1] and Release to a positive recovery time constant (up to 10s).
// The zero value bypasses processing. No lookahead or true-peak estimation.
type Limiter struct {
	Ceiling float32
	Release time.Duration
}
type limiterSettings struct{ ceiling, recovery float64 }

// SetLimiter publishes a complete setting for the next mix block.
func (e *Engine) SetLimiter(l Limiter) error {
	var next *limiterSettings
	if l != (Limiter{}) {
		if !(l.Ceiling > 0 && l.Ceiling <= 1 && l.Release > 0 && l.Release <= 10*time.Second) {
			return ErrDSP
		}
		next = &limiterSettings{float64(l.Ceiling), -math.Expm1(-1 / (l.Release.Seconds() * float64(e.format.SampleRate)))}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	e.limiter.Store(next)
	return nil
}

func (e *Engine) limitMix(dst []float32) {
	l := e.limiter.Load()
	if l == nil {
		// Finite inputs can still overflow during mixing.
		pcm.Sanitize(dst)
		e.envelope = 1
		return
	}
	gain := e.envelope
	ch := e.format.Channels
	for len(dst) > 0 {
		frame := dst[:ch]
		dst = dst[ch:]
		peak := 0.0
		for i, s := range frame {
			x := math.Abs(float64(s))
			if math.IsNaN(x) || math.IsInf(x, 0) {
				frame[i] = 0
				continue
			}
			peak = max(peak, x)
		}
		gain += (1 - gain) * l.recovery
		if peak*gain > l.ceiling {
			gain = l.ceiling / peak
		}
		for i, s := range frame {
			frame[i] = float32(float64(s) * gain)
		}
	}
	e.envelope = gain
}
