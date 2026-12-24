package mixer

// Level applies the same linear envelope to all channels of a frame.
// Only the output thread mutates it. Changes start at the current gain,
// including when the preceding ramp has not finished.
type Level struct {
	current, target, step float32
	left                  int
}

// Unity permits a direct ring read only when no ramp remains.
func (l *Level) Unity() bool     { return l.left == 0 && l.current == 1 }
func (l *Level) Reset(v float32) { *l = Level{current: v, target: v} }
func (l *Level) Add(dst, src []float32, channels int, target float32, ramp int) {
	if target != l.target {
		if ramp == 0 {
			l.Reset(target)
		} else {
			l.target = target
			l.left = ramp
			l.step = (target - l.current) / float32(ramp)
		}
	}
	for l.left > 0 && len(src) > 0 {
		l.current += l.step
		l.left--
		if l.left == 0 {
			l.current = l.target
		}
		for j, v := range src[:channels] {
			dst[j] += v * l.current
		}
		src = src[channels:]
		dst = dst[channels:]
	}
	for i, v := range src {
		dst[i] += v * l.current
	}
}
