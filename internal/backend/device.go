// Package backend defines the pull protocol shared by device drivers.
package backend

import "github.com/YHQY-Dev/velsonic/internal/pcm"

// Device owns one monotonically increasing output timeline. Format and
// QueueFrames are fixed. QueueFrames bounds all unpresented frames, including
// the next request. Start installs a serial callback: presented is the total
// number of frames actually heard since Start, not a padding estimate from
// the size of dst. Empty dst is a clock tick. A successful call commits all
// of dst. Stop requesting data on error and report driver failures via fail.
// Close must quiesce callbacks even after a partially successful Start.
type Device interface {
	Format() pcm.Format
	QueueFrames() int
	Start(output func(dst []float32, presented int64) error, fail func(error)) error
	Close() error
}
