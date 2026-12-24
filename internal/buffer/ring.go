// Package buffer provides nonblocking PCM queues for playback workers.
package buffer

import (
	"errors"
	"math"
	"sync/atomic"
)

// Ring holds interleaved float32 frames. Exactly one producer calls Write
// and Writable; exactly one consumer calls Read and Readable. A Ring must
// be constructed with New and must not be copied.
type Ring struct {
	data               []float32
	channels, capacity int

	// Only the consumer publishes head; only the producer publishes tail.
	// Separate their writes on machines with 64-byte cache lines.
	head atomic.Int64
	_    [56]byte
	tail atomic.Int64
}

// New allocates space for exactly frames complete frames, with no spare slot.
func New(frames, channels int) (*Ring, error) {
	if frames <= 0 || channels <= 0 || frames > math.MaxInt/4/channels {
		return nil, errors.New("buffer: invalid frame capacity or channel count")
	}
	return &Ring{data: make([]float32, frames*channels), channels: channels, capacity: frames}, nil
}

// Reset discards all pending frames after the producer and consumer have
// both quiesced. No sample can be read again before it is overwritten.
func (r *Ring) Reset() {
	r.head.Store(0)
	r.tail.Store(0)
}

// Cursors cover two laps. Equal cursors mean empty; one lap apart means
// full. Explicit wrap keeps arbitrary capacities aligned indefinitely.
func (r *Ring) distance(head, tail int) int {
	n := tail - head
	if n < 0 {
		n += 2 * r.capacity
	}
	return n
}

// Readable returns the number of complete frames available to the consumer.
func (r *Ring) Readable() int {
	return r.distance(int(r.head.Load()), int(r.tail.Load()))
}

// Writable returns the number of complete frames available to the producer.
func (r *Ring) Writable() int {
	return r.capacity - r.distance(int(r.head.Load()), int(r.tail.Load()))
}

// spans splits a transfer into a contiguous prefix and an optional wrapped
// suffix. The returned cursor is published only after both copies finish.
func (r *Ring) spans(pos, n int) (first, second []float32, next int) {
	next = pos + n
	if next >= 2*r.capacity {
		next -= 2 * r.capacity
	}
	if pos >= r.capacity {
		pos -= r.capacity
	}
	start := pos * r.channels
	length := n * r.channels
	split := min(length, len(r.data)-start)
	return r.data[start : start+split], r.data[:length-split], next
}

// Write copies as many complete frames as fit and returns the frame count.
// The caller retains any unwritten suffix, including a partial final frame.
func (r *Ring) Write(src []float32) int {
	tail := int(r.tail.Load())
	room := r.capacity - r.distance(int(r.head.Load()), tail)
	n := min(room, len(src)/r.channels)
	if n == 0 {
		return 0
	}
	a, b, next := r.spans(tail, n)
	copy(a, src)
	copy(b, src[len(a):])
	r.tail.Store(int64(next))
	return n
}

// Read copies available complete frames and returns the frame count. It
// leaves the unused suffix of dst untouched; the mixer owns silence filling.
func (r *Ring) Read(dst []float32) int {
	head := int(r.head.Load())
	n := min(r.distance(head, int(r.tail.Load())), len(dst)/r.channels)
	if n == 0 {
		return 0
	}
	a, b, next := r.spans(head, n)
	copy(dst, a)
	copy(dst[len(a):], b)
	r.head.Store(int64(next))
	return n
}
