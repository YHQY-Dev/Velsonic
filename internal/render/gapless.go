// Adapted from Velora v1.4.0 (Apache-2.0); see NOTICE.

// Package render assembles consecutive inputs ahead of a single filter clock.
package render

import (
	"io"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
	"github.com/YHQY-Dev/velsonic/internal/resample"
)

// New uses the original rate when rate is zero. For unknown layouts the
// caller must verify that channel order is consistent across the inputs.
func New(tracks []pcm.Source, rate int, matrix [][]float64, gain float64, quality resample.Quality) (*resample.Output, error) {
	if len(tracks) == 0 || tracks[0] == nil {
		return nil, pcm.ErrFormat
	}
	src := tracks[0]
	f := src.Info()
	if !f.Valid() {
		return nil, pcm.ErrFormat
	}
	for _, track := range tracks[1:] {
		if track == nil {
			return nil, pcm.ErrFormat
		}
		i := track.Info()
		if !i.Valid() || i.SampleRate != f.SampleRate || i.Channels != f.Channels || i.Layout != f.Layout {
			return nil, pcm.ErrFormat
		}
	}
	if len(tracks) > 1 {
		f.TotalFrames = -1
		src = &album{tracks: append([]pcm.Source(nil), tracks...), format: f}
	}
	if rate == 0 {
		rate = f.SampleRate
	}
	out, err := resample.NewWithQuality(src, rate, matrix, gain, quality)
	if err != nil {
		return nil, err
	}
	return out, nil
}

type album struct {
	tracks  []pcm.Source
	format  pcm.Format
	partial int
}

func (a *album) Info() pcm.Format { return a.format }
func (a *album) Read(p []float32) (int, error) {
	for len(a.tracks) > 0 {
		n, e := a.tracks[0].Read(p)
		if n < 0 || n > len(p) {
			return 0, io.ErrShortBuffer
		}
		a.partial = (a.partial + n) % a.format.Channels
		if e != io.EOF {
			return n, e
		}
		if a.partial != 0 {
			return n, io.ErrUnexpectedEOF
		}
		a.tracks[0] = nil
		a.tracks = a.tracks[1:]
		if len(a.tracks) == 0 {
			return n, io.EOF
		}
		if n > 0 {
			return n, nil
		}
	}
	return 0, io.EOF
}
