//go:build windows && (amd64 || arm64)

package wasapi

import (
	"syscall"
	"testing"
	"unsafe"
)

func TestUnreliableClockDoesNotRetireFrames(t *testing.T) {
	var clock, client [7]uintptr
	var result uintptr = 1 // S_FALSE
	clock[4] = syscall.NewCallback(func(_ uintptr, ticks *uint64, _ uintptr) uintptr { *ticks = 8; return result })
	client[6] = syscall.NewCallback(func(_ uintptr, padding *uint32) uintptr { *padding = 2; return 0 })
	for _, exclusive := range []bool{true, false} {
		result = 1
		s := stream{clock: &object{&clock[0]}, client: &object{&client[0]}, freq: 48000, frames: 8, exclusive: exclusive}
		q := newQueue(16, 2)
		q.sent, q.end = 8, 8
		if err := s.update(&q, 48000); err != nil || q.heard != 0 || (!exclusive && s.padding != 2) {
			t.Fatal(err, q.heard, s.padding)
		}
		result = 0
		want := int64(6)
		if exclusive {
			want = 8
		}
		if err := s.update(&q, 48000); err != nil || q.heard != want {
			t.Fatal(err, q.heard)
		}
	}
}

// Exercise the native ABI without acquiring an endpoint. The first client
// requires alignment, the second must get equal duration and periodicity.
func TestExclusiveAlignmentAndWrite(t *testing.T) {
	var first, second, dev, render [10]uintptr
	a, b := &object{&first[0]}, &object{&second[0]}
	released := false
	first[2] = syscall.NewCallback(func(_ uintptr) uintptr { released = true; return 0 })
	first[7] = syscall.NewCallback(func(_ uintptr, mode uintptr, w *wave, closest uintptr) uintptr {
		if mode != 1 || closest != 0 || w.bits != 16 {
			t.Error("format negotiation")
		}
		return 0
	})
	first[9] = syscall.NewCallback(func(_ uintptr, normal, minimum *int64) uintptr { *normal = 100000; *minimum = 50000; return 0 })
	first[3] = syscall.NewCallback(func(_ uintptr, mode, flags, duration, period uintptr, w *wave, _session uintptr) uintptr {
		if mode != 1 || flags != eventCallback || duration != 100000 || period != duration || w.rate != 48000 {
			t.Error("first initialize")
		}
		return 0x88890019
	})
	first[4] = syscall.NewCallback(func(_ uintptr, n *uint32) uintptr { *n = 512; return 0 })
	dev[3] = syscall.NewCallback(func(_ uintptr, _iid *guid, _ctx, _params uintptr, out **object) uintptr {
		if !released {
			t.Error("old client held")
		}
		*out = b
		return 0
	})
	second[3] = syscall.NewCallback(func(_ uintptr, mode, flags, duration, period uintptr, w *wave, _session uintptr) uintptr {
		if mode != 1 || duration != 106667 || period != duration || w.bits != 16 {
			t.Error("aligned initialize")
		}
		return 0
	})
	var native [8]byte
	render[3] = syscall.NewCallback(func(_ uintptr, n uintptr, out *unsafe.Pointer) uintptr {
		if n != 2 {
			t.Error(n)
		}
		*out = unsafe.Pointer(&native[0])
		return 0
	})
	committed := false
	render[4] = syscall.NewCallback(func(_ uintptr, n, flags uintptr) uintptr { committed = n == 2 && flags == 0; return 0 })
	w, err := (ExclusiveOptions{SampleRate: 48000, ChannelMask: 3, Encoding: PCM16}).wave()
	if err != nil {
		t.Fatal(err)
	}
	s := stream{client: a, render: &object{&render[0]}, exclusive: true, pcm: make([]float32, 4), frames: 2, width: 2, valid: 16}
	if err := s.initExclusive(&object{&dev[0]}, w, 0); err != nil || s.client != b {
		t.Fatal(err)
	}
	q := newQueue(8, 2)
	err = s.write(&q, func(dst []float32, _ int64) error { copy(dst, []float32{-1, 1, 0, 0.5}); return nil })
	if err != nil || !committed || q.sent != 2 || native != [8]byte{0, 128, 255, 127, 0, 0, 0, 64} {
		t.Fatal(native, err)
	}
	// A reduced shared write must pack only the requested prefix, not
	// the entire PCM workspace allocated for the physical endpoint.
	s.exclusive = false
	s.frames = 4
	s.pcm = make([]float32, 8)
	s.startup = startupWindow{depth: 2, left: 1}
	committed = false
	err = s.write(&q, func(dst []float32, _ int64) error {
		if len(dst) != 4 {
			t.Fatal("oversized shared write", len(dst))
		}
		clear(dst)
		return nil
	})
	if err != nil || !committed || q.sent != 4 || q.end != 4 || native != [8]byte{} {
		t.Fatal(native, q.sent, q.end, err)
	}
}
