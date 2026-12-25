package wasapi

import "testing"

// Startup must account for existing padding, then relinquish the full
// buffer to steady playback even if another player is prepared later.
func TestStartupReserve(t *testing.T) {
	w := startupPeriod(100000, 48000, 1056)
	if w.available(1056, 0) != 720 || w.available(1056, 240) != 480 || w.available(1056, 721) != 0 || w.probeMS != 3 {
		t.Fatal(w)
	}
	for i := 0; i < startupEvents; i++ {
		w.event(240, false, false)
	}
	w.event(576, true, false)
	if w.available(1056, 576) != 480 || w.left != 0 {
		t.Fatal("short reserve during steady playback", w)
	}
	w.event(576, false, true)
	if w.available(1056, 576) != 24 {
		t.Fatal("long queue of silence", w)
	}
	w.event(240, true, false)
	if w.left != startupEvents || w.available(1056, 120) != 600 {
		t.Fatal("no startup window after idle", w)
	}
	w.event(0, false, false)
	w.event(576, true, true)
	if w.available(1056, 576) != 480 || w.probeMS != 0 {
		t.Fatal("empty padding did not disable short writes", w)
	}
}

// Unsupported, already short and unusually deep endpoints keep the native size.
func TestStartupPeriodBounds(t *testing.T) {
	for _, tc := range []struct {
		ns100          int64
		rate, capacity uint32
	}{{0, 48000, 1056}, {-1, 48000, 1056}, {50000, 48000, 528}, {100000, 48000, 720}, {100000, 48000, 4096}, {200001, 48000, 2200}, {100000, 0, 1056}} {
		w := startupPeriod(tc.ns100, tc.rate, tc.capacity)
		if w != (startupWindow{}) || w.available(tc.capacity, 1) != tc.capacity-1 {
			t.Fatal(tc, w)
		}
	}
	if w := startupPeriod(100000, 44100, 970); w.depth != 662 {
		t.Fatal("fractional frame rounded down", w)
	}
}
