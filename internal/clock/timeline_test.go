package clock

import (
	"math"
	"math/big"
	"testing"
)

// Compare against arbitrary precision, including times where n*in overflows.
func FuzzPosition(f *testing.F) {
	f.Add(uint64(44100), uint64(48000), uint64(48000*60*60*24*365), uint64(12))
	f.Add(uint64(768000), uint64(96000), uint64(math.MaxInt64-1), uint64(math.MaxInt64))
	f.Add(uint64(48000), uint64(44100), uint64(1), uint64(math.MaxInt64-1))
	f.Fuzz(func(t *testing.T, a, b, offset, start uint64) {
		rate := func(n uint64) int { return max(1, int(n%768001)) }
		in, out := rate(a), rate(b)
		n := int64(offset%math.MaxInt64) + 1
		base := int64(start & math.MaxInt64)
		tl := New(1, in, out)
		tl.Submit(0, base, n-1, math.MaxInt64, 1)
		want := big.NewInt(n)
		want.Mul(want, big.NewInt(int64(in))).Quo(want, big.NewInt(int64(out))).Add(want, big.NewInt(base))
		if !want.IsInt64() {
			want.SetInt64(math.MaxInt64)
		}
		if got := tl.Advance(1, 0); got != want.Int64() || !tl.Empty() {
			t.Fatal(in, out, n, base, got, want)
		}
	})
}

func TestLongPresentationWithGaps(t *testing.T) {
	// Simulate a week of 44.1 -> 48 kHz playback with repeated queue wrap,
	// partial presentation, underrun silence and a nonzero seek origin.
	tl := New(2, 44100, 48000)
	const seconds = 7 * 24 * 3600
	var tick, position int64
	for i := int64(0); i < seconds; i++ {
		off := i * 48000
		tl.Submit(tick, 17, off, math.MaxInt64, 1)
		tl.Submit(tick+1, 17, off+1, math.MaxInt64, 47999)
		position = tl.Advance(tick+24000, position)
		if position != 17+i*44100+22050 {
			t.Fatal(i, position)
		}
		tick += 48000 + i%37
		position = tl.Advance(tick, position)
		if position != 17+(i+1)*44100 || !tl.Empty() {
			t.Fatal(i, position)
		}
	}
}
