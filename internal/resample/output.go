// Adapted from Velora v1.4.0 (Apache-2.0); see NOTICE.

// Package resample converts PCM rates with a shared rational filter clock.
package resample

import (
	"context"
	"io"
	"math"

	"github.com/YHQY-Dev/velsonic/internal/mixer"
	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

// Output reads interleaved float samples. Discard it and construct a new
// Output after repositioning the decoder; filtering uses input lookahead.
type Output struct {
	src                   pcm.Source
	layout                string
	in, out, rate, target int
	mix                   mixer.Matrix
	input                 []float32
	ring                  []float64
	taps, blend           []float64
	radius, phases        int
	filled, center, phase int64
	pending               []float32
	frame                 []float32
	terminal              error
}

// New adapts a decoder at its current position. Matrix rows correspond to
// output channels, columns to input channels. Nil preserves channel order.
// Use gain=1 for unity.
// The supported rate ratio is 1/8 to 8. Output is not clipped.
func New(src pcm.Source, rate int, matrix [][]float64, gain float64) (*Output, error) {
	if src == nil {
		return nil, pcm.ErrFormat
	}
	info := src.Info()
	n, r := info.Channels, info.SampleRate
	if !info.Valid() || r > 768000 || rate < 1 || rate > 768000 || rate > 8*r || r > 8*rate {
		return nil, pcm.ErrFormat
	}
	mix, err := mixer.New(n, matrix, gain)
	if err != nil {
		return nil, err
	}
	d := &Output{src: src, in: n, out: mix.Channels(), rate: r, target: rate, mix: mix}
	if matrix == nil {
		d.layout = info.Layout
	}
	d.input = make([]float32, 256*n)
	if r == rate && mix.Identity() {
		// Identity: the sanitized input block itself is the pending output.
		return d, nil
	}
	if r != rate {
		d.filter()
	} else {
		d.phases = 1
		d.taps = []float64{1}
	}
	d.frame = make([]float32, d.out)
	d.ring = make([]float64, (2*d.radius+257)*d.out)
	return d, nil
}

// Info describes the rendered stream. Length is unknown because the input
// cursor may already have advanced. An explicit matrix defines new channels.
func (d *Output) Info() pcm.Format {
	return pcm.Format{SampleRate: d.target, Channels: d.out, Layout: d.layout, TotalFrames: -1}
}

// A symmetric Blackman-windowed sinc, widened for decimation. Exact rational
// stepping avoids duration drift; common ratios have one row per phase.
func (d *Output) filter() {
	a, b := d.rate, d.target
	for b != 0 {
		a, b = b, a%b
	}
	d.phases = d.target / a
	if d.phases > 1024 {
		d.phases = 1024
	}
	scale := math.Min(1, float64(d.target)/float64(d.rate))
	d.radius = int(math.Ceil(64 / scale))
	cut := 0.95 * scale
	width := 2*d.radius + 1
	if d.target/a > d.phases {
		d.blend = make([]float64, width)
	}
	d.taps = make([]float64, width*(d.phases+1))
	for i := 0; i <= d.phases; i++ {
		row := d.taps[i*width : (i+1)*width]
		sum := 0.0
		for j := range row {
			x := float64(j-d.radius) - float64(i)/float64(d.phases)
			if math.Abs(x) >= float64(d.radius) {
				continue
			}
			v := cut
			if x != 0 {
				v = math.Sin(math.Pi*cut*x) / (math.Pi * x)
			}
			w := math.Pi * x / float64(d.radius)
			row[j] = v * (0.42 + 0.5*math.Cos(w) + 0.08*math.Cos(2*w))
			sum += row[j]
		}
		for j := range row {
			row[j] /= sum
		}
	}
}

func (d *Output) readInput() []float32 {
	used := 0
	for {
		n, e := pcm.Read(context.Background(), d.src, d.input[used:])
		used += n
		if e != nil {
			d.terminal = e
			if used%d.in != 0 && e == io.EOF {
				d.terminal = io.ErrUnexpectedEOF
			}
			break
		}
		if used > 0 && used%d.in == 0 {
			break
		}
	}
	// Sanitize before matrix multiplication and filter history, not after:
	// even a zero matrix weight propagates NaN to unrelated channels.
	block := d.input[:used-used%d.in]
	pcm.Sanitize(block)
	return block
}

func (d *Output) fill() {
	block := d.readInput()
	for off := 0; off < len(block); off += d.in {
		dst := int(d.filled%int64(len(d.ring)/d.out)) * d.out
		d.mix.Apply(d.ring[dst:dst+d.out], block[off:off+d.in])
		d.filled++
	}
}
func (d *Output) next() error {
	if d.ring == nil {
		if d.terminal != nil {
			return d.terminal
		}
		d.pending = d.readInput()
		if len(d.pending) == 0 {
			return d.terminal
		}
		d.filled += int64(len(d.pending) / d.in)
		d.center = d.filled
		return nil
	}
	for d.terminal == nil && d.filled <= d.center+int64(d.radius) {
		d.fill()
	}
	if d.center >= d.filled {
		return d.terminal
	}
	width := 2*d.radius + 1
	phase := d.phase * int64(d.phases)
	index := int(phase / int64(d.target))
	row := d.taps[index*width : (index+1)*width]
	// Interpolate capped phase tables instead of quantizing uncommon ratios.
	if rem := phase % int64(d.target); rem != 0 {
		frac := float64(rem) / float64(d.target)
		next := d.taps[(index+1)*width : (index+2)*width]
		for i, v := range row {
			d.blend[i] = v + frac*(next[i]-v)
		}
		row = d.blend
	}
	first := d.center - int64(d.radius)
	size := int64(len(d.ring) / d.out)
	if d.out == 2 && first >= 0 && first+int64(width) <= d.filled {
		pos := int(first%size) * 2
		var l, r float64
		for _, w := range row {
			l += w * d.ring[pos]
			r += w * d.ring[pos+1]
			pos += 2
			if pos == len(d.ring) {
				pos = 0
			}
		}
		d.frame[0], d.frame[1] = pcm.Finite(float32(l)), pcm.Finite(float32(r))
	} else {
		for ch := range d.frame {
			v := 0.0
			if first >= 0 && first+int64(width) <= d.filled {
				// Interior windows wrap at most once. Avoid a division per tap.
				pos := int(first%size)*d.out + ch
				for _, w := range row {
					v += d.ring[pos] * w
					pos += d.out
					if pos >= len(d.ring) {
						pos = ch
					}
				}
			} else {
				for i, w := range row {
					pos := first + int64(i)
					if pos < 0 {
						pos = 0
					} else if pos >= d.filled {
						pos = d.filled - 1
					}
					v += d.ring[int(pos%size)*d.out+ch] * w
				}
			}
			d.frame[ch] = pcm.Finite(float32(v))
		}
	}
	d.phase += int64(d.rate)
	d.center += d.phase / int64(d.target)
	d.phase %= int64(d.target)
	d.pending = d.frame
	return nil
}

// InputFrames counts complete frames fetched, including filter lookahead.
func (d *Output) InputFrames() int64 { return d.filled }

func (d *Output) Read(p []float32) (int, error) { return d.read(p, false) }

// ReadBlock publishes available audio before a potentially blocking refill.
func (d *Output) ReadBlock(p []float32) (int, error) { return d.read(p, true) }

func (d *Output) read(p []float32, short bool) (int, error) {
	n := 0
	for n < len(p) {
		if len(d.pending) == 0 {
			if short && n > 0 && d.terminal == nil && d.filled <= d.center+int64(d.radius) {
				break
			}
			if e := d.next(); e != nil {
				return n, e
			}
		}
		m := copy(p[n:], d.pending)
		n += m
		d.pending = d.pending[m:]
	}
	// Do not wait for ring space for an extra read just to publish an
	// already known terminal result when the last block fit exactly.
	if short && len(d.pending) == 0 && d.center >= d.filled {
		return n, d.terminal
	}
	return n, nil
}
