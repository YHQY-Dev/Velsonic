// Adapted from Velora v1.4.0 (Apache-2.0); see NOTICE.

// Package analysis measures PCM loudness and waveform envelopes without a device.
package analysis

import (
	"errors"
	"math"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

var ErrFormat = errors.New("analysis: invalid sample rate, channel weights or waveform configuration")

// Peak is a signed waveform envelope across all channels in one time bin.
type Peak struct{ Min, Max float32 }

// Meter computes BS.1770 gated integrated loudness and optional waveform bins
// in a single pass. It retains one energy per 100 ms after the first 400 ms.
// It does not measure true peak or loudness range.
type Meter struct {
	weights                            []float64
	filters                            [][2]biquad
	blocks                             []float64
	history                            [4]float64
	energy, frameEnergy                float64
	channel, frames, step, slot, steps int
	binWidth, binFrames                int
	bin                                Peak
	emit                               func(Peak)
}

type biquad struct{ b0, b1, b2, a1, a2, z1, z2 float64 }

func (q *biquad) run(x float64) float64 {
	y := q.b0*x + q.z1
	q.z1 = q.b1*x - q.a1*y + q.z2
	q.z2 = q.b2*x - q.a2*y
	return y
}

func kWeight(rate float64) [2]biquad {
	k := math.Tan(math.Pi * 1681.974450955533 / rate)
	q := 0.7071752369554196
	h := math.Pow(10, 3.999843853973347/20)
	b := math.Pow(h, 0.4996667741545416)
	a := 1 + k/q + k*k
	shelf := biquad{b0: (h + b*k/q + k*k) / a, b1: 2 * (k*k - h) / a, b2: (h - b*k/q + k*k) / a, a1: 2 * (k*k - 1) / a, a2: (1 - k/q + k*k) / a}
	k = math.Tan(math.Pi * 38.13547087602444 / rate)
	q = 0.5003270373238773
	a = 1 + k/q + k*k
	return [2]biquad{shelf, {b0: 1, b1: -2, b2: 1, a1: 2 * (k*k - 1) / a, a2: (1 - k/q + k*k) / a}}
}

// NewMeter takes channel energy weights in decoded order (1 for front,
// 1.41 for surrounds, 0 for LFE). Pass zero and nil to disable waveform bins.
func NewMeter(rate int, weights []float64, binFrames int, emit func(Peak)) (*Meter, error) {
	if rate < 8000 || rate > 384000 || rate%10 != 0 || len(weights) == 0 || len(weights) > 32 || binFrames < 0 || (binFrames == 0) != (emit == nil) {
		return nil, ErrFormat
	}
	m := &Meter{step: rate / 10, weights: append([]float64(nil), weights...), filters: make([][2]biquad, len(weights)), binWidth: binFrames, emit: emit}
	f := kWeight(float64(rate))
	for i, w := range weights {
		if !(w >= 0 && w <= 2) {
			return nil, ErrFormat
		}
		m.filters[i] = f
	}
	return m, nil
}

// Add accepts interleaved samples, including partial frames across calls.
func (m *Meter) Add(samples []float32) {
	for _, v := range samples {
		v = pcm.Finite(v)
		if m.emit != nil {
			if m.binFrames == 0 && m.channel == 0 {
				m.bin = Peak{v, v}
			}
			if v < m.bin.Min {
				m.bin.Min = v
			}
			if v > m.bin.Max {
				m.bin.Max = v
			}
		}
		f := &m.filters[m.channel]
		x := f[1].run(f[0].run(float64(v)))
		m.frameEnergy += x * x * m.weights[m.channel]
		m.channel++
		if m.channel != len(m.weights) {
			continue
		}
		m.channel = 0
		m.energy += m.frameEnergy
		m.frameEnergy = 0
		if m.emit != nil {
			m.binFrames++
			if m.binFrames == m.binWidth {
				m.Flush()
			}
		}
		m.frames++
		if m.frames == m.step {
			m.finishStep()
		}
	}
}
func (m *Meter) finishStep() {
	m.history[m.slot] = m.energy
	m.slot = (m.slot + 1) % 4
	m.steps++
	m.energy = 0
	m.frames = 0
	if m.steps >= 4 {
		sum := 0.0
		for _, e := range m.history {
			sum += e
		}
		e := sum / float64(4*m.step)
		if loudness(e) > -70 {
			m.blocks = append(m.blocks, e)
		}
	}
}

// Flush emits the last partial waveform bin at a frame boundary.
func (m *Meter) Flush() {
	if m.channel == 0 && m.binFrames > 0 {
		m.emit(m.bin)
		m.binFrames = 0
	}
}
func loudness(e float64) float64 { return -0.691 + 10*math.Log10(e) }

// Integrated returns LUFS and false when no complete block passes the gate.
func (m *Meter) Integrated() (float64, bool) {
	if len(m.blocks) == 0 {
		return math.Inf(-1), false
	}
	sum := 0.0
	for _, v := range m.blocks {
		sum += v
	}
	threshold := sum / float64(len(m.blocks)) / 10
	sum = 0
	count := 0
	for _, v := range m.blocks {
		if v > threshold {
			sum += v
			count++
		}
	}
	if count == 0 {
		return math.Inf(-1), false
	}
	return loudness(sum / float64(count)), true
}
