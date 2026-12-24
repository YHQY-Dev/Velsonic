// Adapted from Velora v1.4.0 (Apache-2.0); see NOTICE.

// Package resample converts PCM rates with a shared rational filter clock.
package resample

import (
	"context"
	"io"

	"github.com/YHQY-Dev/velsonic/internal/mixer"
	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

// Output reads interleaved float samples. Discard it and construct a new
// Output after repositioning the decoder; filtering uses input lookahead.
type Output struct {
	table
	src                   pcm.Source
	layout                string
	in, out, rate, target int
	mix                   mixer.Matrix
	input                 []float32
	ring                  []float64
	ringFrames            int64
	blend                 []float64
	filled, center, phase int64
	pending               []float32
	frame                 []float32
	terminal              error
}

// NewWithQuality adapts a decoder at its current position.
// Matrix rows correspond to output channels, columns to input channels.
// Nil preserves channel order. Use gain=1 for unity.
// The supported rate ratio is 1/8 to 8. Output is not clipped.
func NewWithQuality(src pcm.Source, rate int, matrix [][]float64, gain float64, quality Quality) (*Output, error) {
	if src == nil || quality > High {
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
		d.table = *filters.get(r, rate, quality)
		if d.interpolate {
			d.blend = make([]float64, d.width)
		}
	} else {
		d.table = table{phases: 1, width: 1, taps: []float64{1}}
	}
	d.frame = make([]float32, d.out)
	d.ringFrames = int64(d.width + 256)
	// Mirror the prefix so even a wrapping convolution has contiguous input.
	d.ring = make([]float64, (int(d.ringFrames)+d.width-1)*d.out)
	return d, nil
}

// Info describes the rendered stream. Length is unknown because the input
// cursor may already have advanced. An explicit matrix defines new channels.
func (d *Output) Info() pcm.Format {
	return pcm.Format{SampleRate: d.target, Channels: d.out, Layout: d.layout, TotalFrames: -1}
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
	if d.mix.Identity() {
		// Convert contiguous runs rather than applying an identity matrix
		// and dividing the frame index for every sample.
		for len(block) > 0 {
			pos := int(d.filled%d.ringFrames) * d.out
			end := int(d.ringFrames) * d.out
			n := min(end-pos, len(block))
			dst := d.ring[pos : pos+n]
			for i, x := range block[:n] {
				dst[i] = float64(x)
			}
			if pos < (d.width-1)*d.out {
				copy(d.ring[end+pos:], dst)
			}
			d.filled += int64(n / d.out)
			block = block[n:]
		}
		return
	}
	for off := 0; off < len(block); off += d.in {
		pos := int(d.filled % d.ringFrames)
		dst := d.ring[pos*d.out : (pos+1)*d.out]
		d.mix.Apply(dst, block[off:off+d.in])
		if pos < d.width-1 {
			copy(d.ring[(int(d.ringFrames)+pos)*d.out:], dst)
		}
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
	width := d.width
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
	d.convolve(d.center+int64(d.radius-width+1), row)
	d.phase += int64(d.rate)
	d.center += d.phase / int64(d.target)
	d.phase %= int64(d.target)
	d.pending = d.frame
	return nil
}

func (d *Output) convolve(first int64, row []float64) {
	if first < 0 || first+int64(len(row)) > d.filled {
		// Extend the first and last frames at stream boundaries.
		for ch := range d.frame {
			var v float64
			for i, w := range row {
				pos := min(max(first+int64(i), 0), d.filled-1)
				v += d.ring[int(pos%d.ringFrames)*d.out+ch] * w
			}
			d.frame[ch] = pcm.Finite(float32(v))
		}
		return
	}
	start := int(first%d.ringFrames) * d.out
	x := d.ring[start : start+len(row)*d.out]
	if d.out == 2 {
		// Process four taps per bounds check. Keep the running sums on
		// the left to preserve the scalar floating-point addition order.
		var l, r float64
		if d.phases == 1 && d.width > 1 {
			// Integer decimation has only a symmetric zero-phase kernel.
			mid := len(row) / 2
			l, r = row[mid]*x[2*mid], row[mid]*x[2*mid+1]
			row = row[:mid]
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
		} else {
			for len(row) >= 4 {
				_ = x[7]
				l = l + row[0]*x[0] + row[1]*x[2] + row[2]*x[4] + row[3]*x[6]
				r = r + row[0]*x[1] + row[1]*x[3] + row[2]*x[5] + row[3]*x[7]
				row, x = row[4:], x[8:]
			}
			for i, w := range row {
				l += w * x[2*i]
				r += w * x[2*i+1]
			}
		}
		d.frame[0], d.frame[1] = pcm.Finite(float32(l)), pcm.Finite(float32(r))
		return
	}
	for ch := range d.frame {
		var v float64
		for i, w := range row {
			v += x[i*d.out+ch] * w
		}
		d.frame[ch] = pcm.Finite(float32(v))
	}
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
			if d.width == 8 && d.out == 2 && !d.interpolate && d.center >= 3 && d.center+4 < d.filled && len(p)-n >= 2 {
				n += d.lanczosStereo(p[n:])
				continue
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
