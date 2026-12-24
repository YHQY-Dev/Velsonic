// Package pcm contains the shared worker-side read policy.
package pcm

import (
	"context"
	"errors"
	"io"
	"time"
)

type Reader interface{ Read([]float32) (int, error) }

// Read tolerates transient empty reads without spinning or treating them as EOF.
// Call only on workers, never in an audio callback. Blocking inputs still need
// an external interrupt: ctx only cancels the retry wait.
func Read(ctx context.Context, src Reader, dst []float32) (int, error) {
	for attempt := 0; ; attempt++ {
		n, err := src.Read(dst)
		if n < 0 || n > len(dst) {
			return 0, errors.New("velsonic: invalid sample count")
		}
		if n != 0 || err != nil {
			return n, err
		}
		if attempt == 99 {
			return 0, io.ErrNoProgress
		}
		select {
		case <-ctx.Done():
			return 0, ctx.Err()
		case <-time.After(time.Millisecond):
		}
	}
}
