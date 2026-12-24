package resample

import "github.com/YHQY-Dev/velsonic/internal/pcm"

// cubicStereo consumes only complete interior windows already in the ring.
// Edge extension, short reads and fractional table indices use next instead.
func (d *Output) cubicStereo(dst []float32) int {
	unit := int64(d.target / d.phases)
	step, phase, period := int64(d.rate)/unit, d.phase/unit, int64(d.phases)
	pos := int((d.center-1)%d.ringFrames) * 2
	end := int(d.ringFrames) * 2
	center, limit := d.center, d.filled-2
	n := 0
	for center < limit && n+1 < len(dst) {
		x := d.ring[pos : pos+8]
		w := d.taps[phase*4 : phase*4+4]
		dst[n] = pcm.Finite(float32(w[0]*x[0] + w[1]*x[2] + w[2]*x[4] + w[3]*x[6]))
		dst[n+1] = pcm.Finite(float32(w[0]*x[1] + w[1]*x[3] + w[2]*x[5] + w[3]*x[7]))
		n += 2
		phase += step
		if phase >= period {
			phase -= period
			center++
			pos += 2
			if pos == end {
				pos = 0
			}
		}
	}
	d.phase, d.center = phase*unit, center
	return n
}
