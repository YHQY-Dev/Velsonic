package wasapi

import (
	"slices"
	"testing"
)

func TestHandoffRetainsOnlyUnconfirmedFrames(t *testing.T) {
	q := newQueue(5, 2)
	var generated int
	out := func(dst []float32, heard int64) error {
		for i := range dst {
			generated++
			dst[i] = float32(generated)
		}
		return nil
	}
	write := func(n int, commit bool, want ...float32) {
		t.Helper()
		dst := make([]float32, 2*n)
		if err := q.fill(dst, out); err != nil || !slices.Equal(dst, want) {
			t.Fatal(dst, want, err)
		}
		if commit {
			q.sent += int64(n)
		}
	}
	write(4, true, 1, 2, 3, 4, 5, 6, 7, 8)
	if err := q.present(3000, 48000000, 48000, 1); err != nil {
		t.Fatal(err)
	}
	// Failed ReleaseBuffer after the engine committed a wrapped block.
	write(3, false, 9, 10, 11, 12, 13, 14)
	q.restart()
	write(2, true, 7, 8, 9, 10)
	if err := q.present(1, 48000, 48000, 1); err != nil {
		t.Fatal(err)
	}
	q.restart()
	write(4, true, 9, 10, 11, 12, 13, 14, 15, 16)
	if generated != 16 || q.heard != 4 {
		t.Fatal(generated, q)
	}
	if q.fill(make([]float32, 4), out) != errTimeline {
		t.Fatal("exceeded queue bound")
	}
}
func TestClockBounds(t *testing.T) {
	q := queue{sent: 1000}
	for _, step := range []struct {
		ticks   uint64
		padding int
		want    int64
	}{
		{1920, 0, 480}, {1440, 0, 480}, {3200, 400, 600}, {48000, 0, 1000},
	} {
		if err := q.present(step.ticks, 192000, 48000, step.padding); err != nil || q.heard != step.want {
			t.Fatal(step, q, err)
		}
	}
	q.sent += 500
	if err := q.present(48004, 192000, 48000, 0); err != nil || q.heard != 1001 {
		t.Fatal(q, err)
	}
	if q.present(0, 0, 48000, 0) == nil || q.present(0, 1, 48000, 500) == nil {
		t.Fatal("invalid sample accepted")
	}
}
func TestSteadyQueueAllocations(t *testing.T) {
	q := newQueue(1024, 2)
	dst := make([]float32, 960)
	out := func(dst []float32, _ int64) error { clear(dst); return nil }
	if n := testing.AllocsPerRun(1000, func() {
		if err := q.fill(dst, out); err != nil {
			panic(err)
		}
		q.sent += 480
		if err := q.present(uint64(q.sent), 48000, 48000, 0); err != nil {
			panic(err)
		}
	}); n != 0 {
		t.Fatal(n)
	}
}
