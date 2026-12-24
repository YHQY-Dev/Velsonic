//go:build windows && (amd64 || arm64)

package wasapi

import (
	"syscall"
	"testing"
)

// Validate the COM slots, quantum negotiation and cleanup on rejected periods.
func TestSharedPeriod(t *testing.T) {
	var table [21]uintptr
	c := &object{&table[0]}
	low := uint32(144)
	var released, initialized int
	table[0] = syscall.NewCallback(func(_ uintptr, id *guid, out **object) uintptr {
		if *id != iidClient3 {
			t.Error("wrong interface")
		}
		*out = c
		return 0
	})
	table[2] = syscall.NewCallback(func(_ uintptr) uintptr { released++; return 0 })
	table[18] = syscall.NewCallback(func(_ uintptr, w *wave, n, u, l, h *uint32) uintptr { *n, *u, *l, *h = 480, 48, low, 480; return 0 })
	table[20] = syscall.NewCallback(func(_, flags, period uintptr, w *wave, session uintptr) uintptr {
		if flags != eventCallback || period != 144 || w.rate != 48000 || session != 0 {
			t.Error("bad initialization")
		}
		initialized++
		return 0
	})
	w := wave{rate: 48000}
	s := stream{client: c}
	if err := s.initLowLatency(&w); err != nil || s.period != 144 {
		t.Fatal(err, s.period)
	}
	for _, low = range []uint32{0, 145, 528} {
		if s.initLowLatency(&w) != errTimeline {
			t.Fatal(low)
		}
	}
	if initialized != 1 || released != 4 {
		t.Fatal(initialized, released)
	}
}
