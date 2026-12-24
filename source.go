// Package velsonic renders borrowed interleaved float32 PCM sources.
package velsonic

import (
	"errors"
	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

var (
	ErrFormat      = pcm.ErrFormat
	ErrNotSeekable = errors.New("velsonic: seeking unavailable")
	ErrFrame       = errors.New("velsonic: frame out of bounds")
	ErrStopped     = errors.New("velsonic: stopped")
)

// Format is fixed for a source. Layout is an ordered channel description
// (e.g. "FL FR"); empty means unknown. TotalFrames is -1 if unknown.
type Format = pcm.Format

// Source has one cursor. Read counts samples, not frames, and may return
// partial frames or data with an error. It must not retain the buffer.
// Full scale is 1; values outside [-1,1] are valid.
type Source = pcm.Source

// Seeker optionally positions the next read at a source frame.
type Seeker interface{ SeekFrame(int64) error }
