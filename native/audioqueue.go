package native

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"unsafe"
)

// AudioToolbox 64-bit ABI. Only the first three AudioQueueBuffer fields
// are accessed. The storage itself is owned and freed by the queue.
type queueBuffer struct {
	capacity uint32
	data     *float32
	size     uint32
}
type description struct {
	rate                                                                           float64
	format, flags, packetBytes, packetFrames, frameBytes, channels, bits, reserved uint32
}
type timestamp struct {
	sample          float64
	host            uint64
	scalar          float64
	word            uint64
	smpte           [24]byte
	flags, reserved uint32
}
type queueAPI struct {
	callback     uintptr
	create       func(*description, uintptr, uintptr, uintptr, uintptr, uint32, *uintptr) int32
	allocate     func(uintptr, uint32, **queueBuffer) int32
	enqueue      func(uintptr, *queueBuffer, uint32, uintptr) int32
	start        func(uintptr, uintptr) int32
	timeline     func(uintptr, *uintptr) int32
	current      func(uintptr, uintptr, *timestamp, *uint8) int32
	freeTimeline func(uintptr, uintptr) int32
	dispose      func(uintptr, uint8) int32
}

const bufferCount = 4

var queueIDs atomic.Uintptr
var queues sync.Map // opaque integer tokens, never Go pointers stored by Core Audio

type audioQueue struct {
	api                  *queueAPI
	id, handle, timeline uintptr
	frames, primed       int
	free                 chan *queueBuffer
	next                 *queueBuffer
	overflow             atomic.Bool
	stamp                timestamp
	discontinuity        uint8
	heard, skipped       int64
	clockReady           bool
}

// The native callback only returns ownership of a buffer. Submission and
// clock reads stay on the pump, even if the OS calls back during disposal.
func recycle(id, _ uintptr, b *queueBuffer) {
	if q, ok := queues.Load(id); ok {
		s := q.(*audioQueue)
		select {
		case s.free <- b:
		default:
			s.overflow.Store(true)
		}
	}
}
func status(op string, code int32) error {
	if code == 0 {
		return nil
	}
	return fmt.Errorf("native: AudioQueue%s: OSStatus %d", op, code)
}
func openQueue(api *queueAPI, rate int) (stream, error) {
	s := &audioQueue{api: api, id: queueIDs.Add(1), frames: rate / 100, free: make(chan *queueBuffer, bufferCount)}
	desc := description{rate: float64(rate), format: 0x6c70636d, flags: 1 | 8, packetBytes: 8, packetFrames: 1, frameBytes: 8, channels: 2, bits: 32}
	queues.Store(s.id, s)
	if err := status("NewOutput", api.create(&desc, api.callback, s.id, 0, 0, 0, &s.handle)); err != nil {
		queues.Delete(s.id)
		return nil, err
	}
	if err := status("CreateTimeline", api.timeline(s.handle, &s.timeline)); err != nil {
		return nil, errors.Join(err, s.close())
	}
	for range bufferCount {
		var b *queueBuffer
		size := uint32(s.frames * 8)
		if err := status("AllocateBuffer", api.allocate(s.handle, size, &b)); err != nil {
			return nil, errors.Join(err, s.close())
		}
		if b == nil || b.data == nil || b.capacity < size {
			return nil, errors.Join(errors.New("native: short AudioQueue buffer"), s.close())
		}
		s.free <- b
	}
	return s, nil
}
func (s *audioQueue) poll(sent int64) (int64, int, error) {
	if s.overflow.Load() {
		return 0, 0, ErrClock
	}
	if s.next == nil {
		select {
		case s.next = <-s.free:
		default:
		}
	}
	space := 0
	if s.next != nil {
		space = s.frames
	}
	if s.primed < bufferCount {
		return 0, space, nil
	}
	// Start is asynchronous. Wait for the first returned buffer before
	// querying the run timeline; a returned buffer is NOT a presentation tick.
	if !s.clockReady && space == 0 {
		return 0, 0, nil
	}
	s.stamp = timestamp{}
	s.discontinuity = 0
	rc := s.api.current(s.handle, s.timeline, &s.stamp, &s.discontinuity)
	if rc != 0 {
		return 0, 0, status("GetCurrentTime", rc)
	}
	if s.discontinuity != 0 {
		return 0, 0, ErrClock
	}
	if s.stamp.flags&1 == 0 {
		return s.heard, space, nil
	}
	s.clockReady = true
	sample := s.stamp.sample
	if math.IsNaN(sample) || math.IsInf(sample, 0) || sample >= 1<<63 {
		return 0, 0, ErrClock
	}
	if sample >= 0 {
		at := int64(sample) - s.skipped
		if at > sent {
			s.skipped += at - sent
			at = sent
		}
		s.heard = max(s.heard, at)
	}
	return s.heard, space, nil
}
func (s *audioQueue) write(p []float32) (int, error) {
	b := s.next
	if b == nil || len(p) != s.frames*2 {
		return 0, ErrClock
	}
	copy(unsafe.Slice(b.data, len(p)), p)
	b.size = uint32(len(p) * 4)
	s.next = nil
	if err := status("EnqueueBuffer", s.api.enqueue(s.handle, b, 0, 0)); err != nil {
		return 0, err
	}
	if s.primed < bufferCount {
		s.primed++
		if s.primed == bufferCount {
			if err := status("Start", s.api.start(s.handle, 0)); err != nil {
				return 0, err
			}
		}
	}
	return s.frames, nil
}
func (s *audioQueue) close() error {
	queues.Delete(s.id)
	var err error
	if s.timeline != 0 {
		err = status("DisposeTimeline", s.api.freeTimeline(s.handle, s.timeline))
	}
	return errors.Join(err, status("Dispose", s.api.dispose(s.handle, 1)))
}
