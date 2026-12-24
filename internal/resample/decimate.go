package resample

import "github.com/YHQY-Dev/velsonic/internal/pcm"

// decimateStereo handles whole interior windows at integer ratios. The lone
// phase is symmetric. The mirrored ring keeps both sides contiguous even
// across a wrap; edge extension and partial frames stay on the scalar path.
func (d *Output) decimateStereo(dst []float32) int {
	mid := d.radius
	step := int64(d.rate / d.target)
	pos := int((d.center-int64(mid))%d.ringFrames) * 2
	end := int(d.ringFrames) * 2
	center, limit := d.center, d.filled-int64(mid)
	coeff := d.taps[:mid]
	gain := d.taps[mid]
	n := 0
	for center < limit && n+1 < len(dst) {
		x := d.ring[pos : pos+4*mid+2]
		l, r := symmetric(x, coeff, gain)
		dst[n], dst[n+1] = pcm.Finite(float32(l)), pcm.Finite(float32(r))
		n += 2
		center += step
		pos += 2 * int(step)
		if pos >= end {
			pos -= end
		}
	}
	d.center = center
	return n
}

func symmetric(x, row []float64, gain float64) (float64, float64) {
	mid := len(row)
	l, r := gain*x[2*mid], gain*x[2*mid+1]
	for len(row) >= 4 {
		y := x[len(x)-8:]
		l = l + row[0]*(x[0]+y[6]) + row[1]*(x[2]+y[4]) + row[2]*(x[4]+y[2]) + row[3]*(x[6]+y[0])
		r = r + row[0]*(x[1]+y[7]) + row[1]*(x[3]+y[5]) + row[2]*(x[5]+y[3]) + row[3]*(x[7]+y[1])
		row, x = row[4:], x[8:len(x)-8]
	}
	for i, w := range row {
		j := len(x) - 2 - 2*i
		l += w * (x[2*i] + x[j])
		r += w * (x[2*i+1] + x[j+1])
	}
	return l, r
}
