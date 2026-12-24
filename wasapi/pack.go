package wasapi

import "math"

// packPCM quantizes once, after mixing and replay retention. Integer PCM is
// signed little-endian, left aligned when the container is wider than valid.
func packPCM(dst []byte, src []float32, width, valid int) {
	scale := float64(uint64(1) << (valid - 1))
	shift := width*8 - valid
	for _, sample := range src {
		x := float64(sample)
		if math.IsNaN(x) {
			x = 0
		}
		y := int32(max(-scale, min(scale-1, math.Round(x*scale)))) << shift
		dst[0], dst[1] = byte(y), byte(y>>8)
		if width >= 3 {
			dst[2] = byte(y >> 16)
		}
		if width == 4 {
			dst[3] = byte(y >> 24)
		}
		dst = dst[width:]
	}
}
