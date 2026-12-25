package velsonic_test

import (
	"testing"

	v "github.com/YHQY-Dev/velsonic"
)

// Model a short idle prefill, variable native writes and inter-event clock
// probes. A probe may expose position or EOF, but never consume more PCM.
func TestClockProbesAcrossIdleAndChain(t *testing.T) {
	for _, prefill := range []int{0, 1, 5, 7, 11} {
		e, d := engine(t, stereo, 16)
		a := prepared(t, e, 1, -1, 2, -2, 3, -3, 4, -4)
		b := prepared(t, e, 5, -5, 6, -6, 7, -7)
		check(t, a.Chain(b))
		var block [32]float32
		check(t, d.Pull(block[:2*prefill]))
		check(t, a.Play())
		written, heard := 0, 0
		for _, n := range []int{2, 1, 3, 4} {
			for heard < prefill+written+n-16 {
				check(t, d.Advance(1))
				heard++
			}
			check(t, d.Pull(block[:2*n]))
			for i := 0; i < n; i++ {
				want := float32(written + i + 1)
				if want > 7 {
					want = 0
				}
				if block[2*i] != want || block[2*i+1] != -want {
					t.Fatalf("prefill %d frame %d: %v", prefill, written+i, block[:2*n])
				}
			}
			written += n
			check(t, d.Advance(0))
		}
		for ; heard <= prefill+written; heard++ {
			for k := 0; k < 3; k++ {
				check(t, d.Advance(0))
			}
			for i, p := range []*v.Player{a, b} {
				start, length := prefill+4*i, 4-i
				want := min(length, max(0, heard-start))
				st := p.Status()
				if st.Err != nil || st.Underruns != 0 || st.Position != int64(want) || (st.State == v.Ended) != (want == length) {
					t.Fatalf("prefill=%d heard=%d player=%d want=%d: %+v", prefill, heard, i, want, st)
				}
			}
			if heard < prefill+written {
				check(t, d.Advance(1))
			}
		}
	}
}
