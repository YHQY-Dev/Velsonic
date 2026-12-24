package native

import (
	"testing"
	"unsafe"
)

func TestRecycleDuringDispose(t *testing.T) {
	// A late callback must neither block Close nor reach a later queue.
	id := queueIDs.Add(1)
	s := &audioQueue{id: id, free: make(chan *queueBuffer, 1), api: &queueAPI{
		dispose: func(uintptr, uint8) int32 { return 0 },
	}}
	queues.Store(id, s)
	b := new(queueBuffer)
	recycle(id, 0, b)
	recycle(id, 0, b)
	if _, _, err := s.poll(0); err != ErrClock {
		t.Fatalf("duplicate callback: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			recycle(id, 0, b)
		}
	}()
	if err := s.close(); err != nil {
		t.Fatal(err)
	}
	<-done
	<-s.free
	recycle(id, 0, b)
	if len(s.free) != 0 {
		t.Fatal("recycled after disposal")
	}
}

func TestAudioQueueClockAndLifetime(t *testing.T) {
	if unsafe.Sizeof(timestamp{}) != 64 || unsafe.Offsetof(timestamp{}.flags) != 56 || unsafe.Sizeof(description{}) != 40 || unsafe.Offsetof(queueBuffer{}.size) != 16 {
		t.Fatal("unexpected 64-bit ABI")
	}
	var id uintptr
	var queued []*queueBuffer
	started, disposed := false, false
	var sample float64
	var discontinuity uint8
	api := &queueAPI{
		create: func(d *description, cb, token, loop, mode uintptr, flags uint32, h *uintptr) int32 {
			if d.rate != 48000 || d.flags != 9 || d.frameBytes != 8 || d.channels != 2 || d.bits != 32 {
				t.Fatal(d)
			}
			id = token
			*h = 7
			return 0
		},
		timeline: func(h uintptr, tl *uintptr) int32 { *tl = 9; return 0 },
		allocate: func(h uintptr, size uint32, b **queueBuffer) int32 {
			*b = &queueBuffer{capacity: size, data: &make([]float32, size/4)[0]}
			return 0
		},
		enqueue: func(h uintptr, b *queueBuffer, n uint32, p uintptr) int32 {
			if b.size != 3840 || *b.data != 2 {
				t.Fatal(b)
			}
			queued = append(queued, b)
			return 0
		},
		start: func(h, at uintptr) int32 {
			if len(queued) != bufferCount {
				t.Fatal("early start")
			}
			started = true
			return 0
		},
		current: func(h, tl uintptr, stamp *timestamp, changed *uint8) int32 {
			if !started || tl != 9 {
				t.Fatal("timeline")
			}
			stamp.sample = sample
			stamp.flags = 1
			*changed = discontinuity
			return 0
		},
		freeTimeline: func(h, tl uintptr) int32 {
			if disposed || tl != 9 {
				t.Fatal("late dispose")
			}
			return 0
		},
		dispose: func(h uintptr, now uint8) int32 { disposed = now == 1; return 0 },
	}
	s, err := openQueue(api, 48000)
	if err != nil {
		t.Fatal(err)
	}
	var sent int64
	data := make([]float32, 960)
	data[0] = 2
	for range bufferCount {
		if at, n, err := s.poll(sent); at != 0 || n != 480 || err != nil {
			t.Fatal(at, n, err)
		}
		n, err := s.write(data)
		if err != nil {
			t.Fatal(err)
		}
		sent += int64(n)
	}
	if !started {
		t.Fatal("not started")
	}
	recycle(id, 7, queued[0])
	sample = 17.5
	if at, n, err := s.poll(sent); at != 17 || n != 480 || err != nil {
		t.Fatal(at, n, err)
	}
	sample = float64(sent + 1000)
	if at, _, _ := s.poll(sent); at != sent {
		t.Fatal(at)
	}
	if _, err := s.write(data); err != nil {
		t.Fatal(err)
	}
	if at, _, _ := s.poll(sent + 480); at != sent {
		t.Fatal("underrun credited", at)
	}
	discontinuity = 1
	if _, _, err := s.poll(sent + 480); err != ErrClock {
		t.Fatal(err)
	}
	if err := s.close(); err != nil || !disposed {
		t.Fatal(err)
	}
	recycle(id, 7, queued[0])
	if _, ok := queues.Load(id); ok {
		t.Fatal("callback retained")
	}
	api.allocate = func(uintptr, uint32, **queueBuffer) int32 { return -1 }
	disposed = false
	if _, err := openQueue(api, 48000); err == nil || !disposed {
		t.Fatal("partial queue leaked")
	}
}
