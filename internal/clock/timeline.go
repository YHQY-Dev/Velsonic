// Package clock maps presented device intervals to source frames.
package clock

import "math"

// A span has one source origin and one rational output offset. Gaps between
// spans are device silence and must not move the source position.
type span struct {
	start, end, base, offset, limit int64
}

type Timeline struct {
	spans        []span
	first, count int
	in, out      int64
}

// New reserves the worst case: one nonempty interval per queued frame.
func New(queue, inputRate, outputRate int) Timeline {
	return Timeline{spans: make([]span, queue), in: int64(inputRate), out: int64(outputRate)}
}
func (t *Timeline) Empty() bool { return t.count == 0 }

// Submit records only the valid prefix. limit counts source frames fetched
// relative to base; the final filter step may be shorter than a full step.
func (t *Timeline) Submit(start, base, offset, limit int64, frames int) {
	if frames == 0 {
		return
	}
	i := (t.first + t.count) % len(t.spans)
	t.spans[i] = span{start, start + int64(frames), base, offset, limit}
	t.count++
}

// Advance never extrapolates beyond submitted PCM. Divide before multiplying
// so long streams do not overflow an intermediate rate product.
func (t *Timeline) Advance(presented, position int64) int64 {
	for t.count > 0 {
		s := t.spans[t.first]
		if presented <= s.start {
			break
		}
		n := s.offset + (min(presented, s.end) - s.start)
		// Clamp the relative displacement before adding a possibly large
		// seek target. Neither a filter tail nor an unknown length can wrap it.
		limit := min(s.limit, math.MaxInt64-s.base)
		whole, rest := n/t.out, n%t.out*t.in/t.out
		delta := limit
		if whole <= limit/t.in {
			delta = whole * t.in
			delta += min(rest, limit-delta)
		}
		position = s.base + delta
		if presented < s.end {
			break
		}
		t.first = (t.first + 1) % len(t.spans)
		t.count--
	}
	return position
}
