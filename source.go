// Package velsonic renders borrowed interleaved float32 PCM sources.
package velsonic

import "github.com/YHQY-Dev/velsonic/internal/pcm"

// Interrupt must wake all reads and seeks (including prefetch) and keep
// subsequent calls unblocked until release, called after the workers exit.
// It must not re-enter player controls. Only bounded sources may omit it.
type Interrupt func() (release func())

// Format is fixed for a source. Layout is an ordered channel description
// (e.g. "FL FR"); empty means unknown. TotalFrames is -1 if unknown.
type Format = pcm.Format

// Source has one cursor. Read counts samples, not frames, and may return
// partial frames or data with an error. It must not retain the buffer.
// Full scale is 1; values outside [-1,1] are valid.
type Source = pcm.Source

// Seeker optionally positions the next read at a source frame.
type Seeker interface{ SeekFrame(int64) error }
