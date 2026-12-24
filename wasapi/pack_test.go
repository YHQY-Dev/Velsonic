package wasapi

import (
	"encoding/binary"
	"math"
	"testing"
)

func TestPCMEncoding(t *testing.T) {
	for _, p := range [][2]int{{2, 16}, {3, 24}, {4, 24}, {4, 32}} {
		width, valid := p[0], p[1]
		samples := []float32{-2, -1, -0.5, 0, 0.5, 1, 2, float32(math.NaN())}
		dst := make([]byte, width*len(samples))
		packPCM(dst, samples, width, valid)
		scale := int64(1) << (valid - 1)
		for i, want := range []int64{-scale, -scale, -scale / 2, 0, scale / 2, scale - 1, scale - 1, 0} {
			var b [4]byte
			copy(b[4-width:], dst[i*width:])
			got := int32(binary.LittleEndian.Uint32(b[:]))
			if got != int32(want<<(32-valid)) {
				t.Fatal(p, i, got, want)
			}
		}
		if a := testing.AllocsPerRun(100, func() { packPCM(dst, samples, width, valid) }); a != 0 {
			t.Fatal(a)
		}
	}
}
