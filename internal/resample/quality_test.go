package resample

import (
	"io"
	"math"
	"testing"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

type sampleSource struct {
	rate, channels int
	data           []float32
}

func (s *sampleSource) Info() pcm.Format {
	return pcm.Format{SampleRate: s.rate, Channels: s.channels, TotalFrames: -1}
}

func (s *sampleSource) Read(p []float32) (int, error) {
	n := copy(p, s.data)
	s.data = s.data[n:]
	if len(s.data) == 0 {
		return n, io.EOF
	}
	return n, nil
}

func TestBalancedLanczos(t *testing.T) {
	src := &sampleSource{4, 1, []float32{0, 1, 0, 0}}
	d, err := NewWithQuality(src, 8, nil, 1, Balanced)
	if err != nil {
		t.Fatal(err)
	}
	want := []float32{0, 0.6188774, 1, 0.6188774, 0, -0.16601136, 0, 0.05976409}
	got := make([]float32, len(want)+1)
	if n, err := d.Read(got); n != len(want) || err != io.EOF {
		t.Fatal(n, err)
	}
	for i, v := range want {
		if math.Abs(float64(got[i]-v)) > 1e-7 {
			t.Fatalf("sample %d: got %g, want %g", i, got[i], v)
		}
	}
	if _, err := NewWithQuality(src, 8, nil, 1, High+1); err != pcm.ErrFormat {
		t.Fatalf("invalid quality: %v", err)
	}
}

func TestFrequencyResponse(t *testing.T) {
	for _, tc := range []struct {
		name           string
		quality        Quality
		in, out, hz    int
		maxGainErrorDB float64
		maxResidualDB  float64
	}{
		{"balanced/up", Balanced, 44100, 48000, 5000, 0.03, -48},
		{"balanced/treble", Balanced, 44100, 48000, 18000, 1.2, -14},
		{"high/mid", High, 44100, 48000, 5000, 0.01, -80},
		{"high/up", High, 44100, 48000, 18000, 0.01, -80},
		{"balanced/down", Balanced, 48000, 32000, 14000, 0.01, -75},
		{"high/down", High, 48000, 32000, 14000, 0.01, -75},
		{"balanced/bass", Balanced, 96000, 48000, 20, 0.01, -80},
		{"balanced/upper", Balanced, 96000, 48000, 20000, 0.01, -75},
		{"balanced/fold", Balanced, 96000, 48000, 27000, 0, -80},
		{"high/fold", High, 96000, 48000, 36000, 0, -80},
		{"balanced/alias", Balanced, 48000, 32000, 17000, 0, -80},
		{"high/alias", High, 48000, 32000, 17000, 0, -80},
		{"balanced/8x-alias", Balanced, 96000, 12000, 7000, 0, -80},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Measure a coherent 100 ms interval, excluding both edge transients.
			omega := 2 * math.Pi * float64(tc.hz)
			x := make([]float32, tc.in/5)
			for i := range x {
				x[i] = float32(math.Sin(omega * float64(i) / float64(tc.in)))
			}
			d, err := NewWithQuality(&sampleSource{tc.in, 1, x}, tc.out, nil, 1, tc.quality)
			if err != nil {
				t.Fatal(err)
			}
			y := make([]float32, tc.out/5+1)
			if n, err := d.Read(y); n != len(y)-1 || err != io.EOF {
				t.Fatal(n, err)
			}
			var sine, cosine, residual float64
			count := tc.out / 10
			pass := tc.hz < tc.out/2
			for i := count / 2; i < count+count/2; i++ {
				v := float64(y[i])
				if pass {
					s, c := math.Sincos(omega * float64(i) / float64(tc.out))
					sine += v * s
					cosine += v * c
					v -= s
				}
				residual += v * v
			}
			// Relative to the unit sine's mean square of 1/2. In the stopband
			// all output energy counts as leakage, including folded aliases.
			gain := 20 * math.Log10(2*math.Hypot(sine, cosine)/float64(count))
			noise := 10 * math.Log10(2*residual/float64(count))
			if pass {
				t.Logf("%d Hz: fundamental %.5f dB, residual %.2f dB", tc.hz, gain, noise)
			} else {
				t.Logf("%d Hz: alias %.2f dB", tc.hz, noise)
			}
			if pass && math.Abs(gain) > tc.maxGainErrorDB || noise > tc.maxResidualDB {
				t.Fatalf("limits: gain error %.3f dB, residual %.1f dB", tc.maxGainErrorDB, tc.maxResidualDB)
			}
		})
	}
}

func TestStereoConvolution(t *testing.T) {
	// Compare the stereo fast path with independent mono streams across wraps.
	left, right := make([]float32, 2048), make([]float32, 2048)
	stereo := make([]float32, 2*len(left))
	for i := range left {
		left[i], right[i] = float32(i%31)/31, -float32(i%19)/19
		stereo[2*i], stereo[2*i+1] = left[i], right[i]
	}
	for _, q := range []Quality{Balanced, High} {
		// Integer decimation uses symmetric pairs; fractional rates exercise
		// the full kernel, including odd tails and interpolated phases.
		for _, rate := range []int{14700, 22050, 32000, 44101, 48000} {
			render := func(data []float32, channels int) []float32 {
				d, err := NewWithQuality(&sampleSource{44100, channels, data}, rate, nil, 1, q)
				if err != nil {
					t.Fatal(err)
				}
				frames := (len(left)*rate + 44099) / 44100
				buf := make([]float32, frames*channels+1)
				n, err := d.Read(buf)
				if n != len(buf)-1 || err != io.EOF {
					t.Fatal(n, err)
				}
				return buf[:n]
			}
			l, r, both := render(left, 1), render(right, 1), render(stereo, 2)
			for i := range l {
				if both[2*i] != l[i] || both[2*i+1] != r[i] {
					t.Fatalf("quality %d, rate %d: mismatch at frame %d", q, rate, i)
				}
			}
		}
	}
}

// Odd-sized reads force scalar/paired transitions at arbitrary ring positions.
func TestDecimationPartitions(t *testing.T) {
	data := make([]float32, 2*8197)
	for i := range data {
		data[i] = float32(i%73-36) / 8
	}
	data[202], data[1001] = float32(math.NaN()), float32(math.Inf(-1))
	for ratio := 2; ratio <= 8; ratio++ {
		for _, q := range []Quality{Balanced, High} {
			render := func(size int) []float32 {
				d, err := NewWithQuality(&sampleSource{48000 * ratio, 2, data}, 48000, nil, 1, q)
				if err != nil {
					t.Fatal(err)
				}
				var result []float32
				buf := make([]float32, size)
				for {
					n, err := d.Read(buf)
					result = append(result, buf[:n]...)
					if err == io.EOF {
						return result
					}
					if err != nil || n == 0 {
						t.Fatal(n, err)
					}
				}
			}
			a, b := render(1), render(97)
			if len(a) != 2*((8197+ratio-1)/ratio) || len(b) != len(a) {
				t.Fatal(ratio, len(a), len(b))
			}
			for i, x := range a {
				if x != b[i] || math.IsInf(float64(x), 0) {
					t.Fatal(ratio, q, i, x, b[i])
				}
			}
		}
	}
}

func TestSeekReuse(t *testing.T) {
	for _, q := range []Quality{Balanced, High} {
		// An uncommon ratio exercises interpolation between cached phase rows.
		newOutput := func() *Output {
			d, err := NewWithQuality(continuous{}, 48001, nil, 1, q)
			if err != nil {
				t.Fatal(err)
			}
			return d
		}
		a, b := newOutput(), newOutput()
		if &a.taps[0] != &b.taps[0] || &a.blend[0] == &b.blend[0] {
			t.Fatal("expected shared taps and private interpolation scratch")
		}
		var x, y [4097]float32
		if n, err := a.Read(x[:]); n != len(x) || err != nil {
			t.Fatal(n, err)
		}
		for i := range y {
			if n, err := b.Read(y[i : i+1]); n != 1 || err != nil {
				t.Fatal(n, err)
			}
		}
		if x != y {
			t.Fatal("seek changed output across partial stereo reads")
		}
	}
}

func TestFilterCache(t *testing.T) {
	var c filterCache
	for _, q := range []Quality{Balanced, High} {
		results := make(chan *table, 16)
		for range cap(results) {
			go func() { results <- c.get(44100, 48000, q) }()
		}
		first := <-results
		for i := 1; i < cap(results); i++ {
			if <-results != first {
				t.Fatal("concurrent cache miss built duplicate tables")
			}
		}
		if first != c.get(88200, 96000, q) {
			t.Fatal("equivalent ratios did not share coefficients")
		}
	}
	if c.get(44100, 48000, Balanced) == c.get(44100, 48000, High) {
		t.Fatal("Lanczos and Blackman tables collided")
	}
	old := c.get(48000, 32000, High)
	if old.width <= c.get(48000, 32000, Balanced).width {
		t.Fatal("expected a longer decimation filter for High")
	}
	for i := 1; i <= cacheSize; i++ {
		c.get(i, i+1, Balanced)
	}
	if old == c.get(48000, 32000, High) {
		t.Fatal("cache did not evict old table")
	}
}
