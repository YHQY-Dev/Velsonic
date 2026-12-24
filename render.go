package velsonic

import "github.com/YHQY-Dev/velsonic/internal/render"

// RenderConfig describes a fixed output format and gain policy. The zero
// value preserves input rate, channel order and level.
type RenderConfig struct {
	SampleRate int
	// Matrix rows are output channels, columns are source channels. Nil keeps
	// the source layout; an explicit matrix produces an unspecified layout.
	Matrix     [][]float64
	ReplayGain ReplayGain
}

// Source renders one or more consecutive inputs with one filter clock.
// Rates and layouts must match across inputs. For unknown layouts the caller
// must verify the channel order. The returned source borrows the original
// cursors, reads ahead and is not seekable. Discard it before repositioning.
func (c RenderConfig) Source(inputs ...Source) (Source, error) {
	return render.New(inputs, c.SampleRate, c.Matrix, c.ReplayGain.multiplier())
}
