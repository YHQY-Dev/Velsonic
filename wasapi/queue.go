// Package wasapi provides event-driven Windows shared and exclusive audio output.
package wasapi

import "errors"

var errTimeline = errors.New("wasapi: inconsistent device clock or queue")

type outputFunc = func([]float32, int64) error

// queue retains unpresented frames across endpoint replacements. All counters
// are absolute logical frames, never device bytes or wall-clock estimates.
// heard <= sent (this client) <= end (already obtained from the engine).
type queue struct {
	data             []float32
	channels         int
	heard, sent, end int64
	origin           int64
}

func newQueue(frames, channels int) queue {
	return queue{data: make([]float32, frames*channels), channels: channels}
}
func (q *queue) restart() { q.sent = q.heard; q.origin = q.heard }

// IAudioClock uses arbitrary ticks. Padding may drop before sound reaches
// the endpoint; require both clocks to agree and never subtract latency twice.
func (q *queue) present(ticks, freq uint64, rate uint32, padding int) error {
	if freq == 0 || freq > 1<<40 || padding < 0 || int64(padding) > q.sent-q.heard {
		return errTimeline
	}
	seconds := ticks / freq
	if seconds > 1<<40 {
		return errTimeline
	}
	elapsed := int64(seconds*uint64(rate) + (ticks%freq)*uint64(rate)/freq)
	at := q.origin + elapsed
	if at > q.sent {
		// Device time may keep advancing during a system underrun. Such silence
		// must not become credit for frames committed after the underrun.
		q.origin = q.sent - elapsed
		at = q.sent
	}
	q.heard = max(q.heard, min(at, q.sent-int64(padding)))
	return nil
}

func (q *queue) spans(start int64, samples int) ([]float32, []float32) {
	i := int(start%int64(len(q.data)/q.channels)) * q.channels
	n := min(samples, len(q.data)-i)
	return q.data[i : i+n], q.data[:samples-n]
}

// fill is transactional with respect to the native ReleaseBuffer: new PCM
// is saved before the release, and sent advances only after it succeeds.
func (q *queue) fill(dst []float32, out outputFunc) error {
	frames := int64(len(dst) / q.channels)
	if q.sent+frames-q.heard > int64(len(q.data)/q.channels) {
		return errTimeline
	}
	replay := int(min(q.end-q.sent, frames)) * q.channels
	if replay > 0 {
		a, b := q.spans(q.sent, replay)
		copy(dst, a)
		copy(dst[len(a):], b)
	}
	fresh := dst[replay:]
	if err := out(fresh, q.heard); err != nil {
		return err
	}
	if len(fresh) > 0 {
		a, b := q.spans(q.end, len(fresh))
		copy(a, fresh)
		copy(b, fresh[len(a):])
		q.end += int64(len(fresh) / q.channels)
	}
	return nil
}
