package velsonic

import (
	"slices"

	"github.com/YHQY-Dev/velsonic/internal/dsp"
	"github.com/YHQY-Dev/velsonic/internal/mixer"
	"github.com/YHQY-Dev/velsonic/internal/resample"
	"github.com/YHQY-Dev/velsonic/internal/worker"
)

// Quality selects the resampling filter. Equal rates always bypass it.
type Quality = resample.Quality

const (
	Balanced = resample.Balanced // Lanczos-4 upsampling, low-pass sinc downsampling
	High     = resample.High     // windowed sinc in both directions
)

// Options configures one player. Frame counts below are in device frames.
type Options struct {
	// Following tracks are borrowed immediately, in order. They share one
	// filter and clock. Each track must have its own independent cursor.
	Following []Source
	Quality   Quality
	Interrupt Interrupt
	// Matrix rows are device channels; columns are input channels. Nil
	// requires identical channel counts and ordered layout descriptions.
	Matrix     [][]float64
	ReplayGain ReplayGain
	// Equalizer applies up to 32 peaking bands after resampling.
	Equalizer []EQBand
	// BufferFrames bounds decoded PCM storage. Short single sources may
	// reserve less. Zero selects 100 ms and a quarter-ring waterline.
	BufferFrames, PrebufferFrames int
	// Volume changes ramp over 5 ms by default. FadeIn also ramps on start,
	// seek, resume and recovery. Set RampFrames to 1 for immediate changes.
	RampFrames int
	FadeIn     bool
}

const maxFrames = 1 << 20

func configure(src Source, opt Options, device Format) (worker.Config, Format, error) {
	var c worker.Config
	c.Quality = opt.Quality
	if src == nil || opt.Quality > High {
		return c, Format{}, ErrFormat
	}
	f := src.Info()
	if !f.Valid() || f.SampleRate > 768000 || f.SampleRate > 8*device.SampleRate || device.SampleRate > 8*f.SampleRate {
		return c, f, ErrFormat
	}
	c.Sources = append([]Source{src}, opt.Following...)
	for _, s := range c.Sources[1:] {
		if s == nil {
			return c, f, ErrFormat
		}
		other := s.Info()
		if !other.Valid() || other.SampleRate != f.SampleRate || other.Channels != f.Channels || other.Layout != f.Layout {
			return c, f, ErrFormat
		}
	}
	c.Gain = opt.ReplayGain.multiplier()
	m, err := mixer.New(f.Channels, opt.Matrix, c.Gain)
	if err == nil && opt.Matrix == nil && (f.Channels != device.Channels || f.Layout != device.Layout) {
		return c, f, ErrMatrixRequired
	}
	if err != nil || m.Channels() != device.Channels {
		return c, f, ErrFormat
	}
	c.Matrix = slices.Clone(opt.Matrix)
	for i, row := range c.Matrix {
		c.Matrix[i] = slices.Clone(row)
	}
	c.Rate, c.Channels = device.SampleRate, device.Channels
	c.EQ, err = dsp.Compile(c.Rate, opt.Equalizer)
	if err != nil {
		return c, f, err
	}
	c.Capacity, c.Prebuffer = opt.BufferFrames, opt.PrebufferFrames
	if c.Capacity == 0 {
		c.Capacity = max(1, c.Rate/10)
	}
	if c.Prebuffer == 0 {
		c.Prebuffer = max(1, c.Capacity/4)
	}
	if c.Capacity < 1 || c.Capacity > maxFrames || c.Prebuffer < 1 || c.Prebuffer > c.Capacity || opt.RampFrames < 0 || opt.RampFrames > maxFrames {
		return c, f, ErrFormat
	}
	// A known short clip need not reserve several seconds of device PCM.
	// Keep the requested waterline, a normal streaming reserve for inaccurate
	// metadata, and a spare frame for sources that report EOF separately.
	// TotalFrames is only a sizing hint: the reader still decides EOF.
	if len(c.Sources) == 1 && f.TotalFrames >= 0 && f.TotalFrames <= 8*maxFrames {
		frames := (f.TotalFrames*int64(c.Rate) + int64(f.SampleRate-1)) / int64(f.SampleRate)
		c.Capacity = min(c.Capacity, max(c.Prebuffer, c.Rate/10, int(frames)+1))
	}
	c.Interrupt = opt.Interrupt
	return c, f, nil
}
