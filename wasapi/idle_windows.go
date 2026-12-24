//go:build windows && (amd64 || arm64)

package wasapi

import (
	"syscall"
	"time"
)

// Stop freezes the clock and leaves the queued silence intact. Reset would
// discard the queue and invalidate the logical clock origin. Drain stale
// notifications before rechecking the predicate to avoid a lost resume.
func (s *stream) park(q *queue, out outputFunc, d *Device, stop <-chan struct{}) error {
	select {
	case <-d.wake:
	default:
	}
	if !d.idle() {
		return nil
	}
	hr, _, _ := syscall.SyscallN(s.client.fn(11), s.client.addr())
	if err := result("Stop", hr); err != nil {
		return err
	}
	s.running = false
	probe := time.NewTicker(time.Second)
	defer probe.Stop()
	for {
		select {
		case <-stop:
			return nil
		case <-d.wake:
			return s.start()
		case <-probe.C:
			// Detect invalidated pinned endpoints and late worker errors even
			// when Windows no longer signals the audio event.
			if err := s.update(q, d.wave.rate); err != nil {
				return err
			}
			if err := out(nil, q.heard); err != nil {
				return rejected{err}
			}
			if !d.idle() {
				return s.start()
			}
		}
	}
}
