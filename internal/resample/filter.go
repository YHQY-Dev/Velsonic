// Adapted from Velora v1.4.0 (Apache-2.0); see NOTICE.

package resample

import (
	"math"
	"sync"
)

// Quality selects the interpolation filter for rate conversion.
type Quality uint8

const (
	// Balanced uses Lanczos-4 for upsampling and Kaiser sinc for decimation.
	Balanced Quality = iota
	// High uses the original Blackman-windowed sinc in both directions.
	High
)

const (
	maxPhases = 1024
	cacheSize = 8
)

// Tables are immutable. Each Output owns its phase and interpolation scratch.
type table struct {
	taps                  []float64
	phases, width, radius int // radius is the required lookahead
	interpolate           bool
}

type filterKey struct {
	in, out int // reduced ratio
	quality Quality
}

type cacheEntry struct {
	key   filterKey
	once  sync.Once
	table *table
}

type filterCache struct {
	mu      sync.Mutex
	entries [cacheSize]*cacheEntry
	next    int
}

var filters filterCache

func (c *filterCache) get(in, out int, quality Quality) *table {
	a, b := in, out
	for b != 0 {
		a, b = b, a%b
	}
	key := filterKey{in / a, out / a, quality}
	entry := c.lookup(key)
	// Build outside the cache lock. Concurrent seeks share one construction.
	entry.once.Do(func() { entry.table = key.build() })
	return entry.table
}

func (c *filterCache) lookup(key filterKey) *cacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, entry := range c.entries {
		if entry != nil && entry.key == key {
			return entry
		}
	}
	entry := &cacheEntry{key: key}
	c.entries[c.next] = entry
	c.next = (c.next + 1) % cacheSize
	return entry
}

func (k filterKey) build() *table {
	t := &table{phases: min(k.out, maxPhases), interpolate: k.out > maxPhases}
	if k.quality == Balanced && k.in < k.out {
		t.width, t.radius = 8, 4
		t.taps = make([]float64, 8*(t.phases+1))
		// Preserve input samples exactly at integral phase, including the
		// extra row used for interpolation at uncommon rate ratios.
		t.taps[3], t.taps[8*t.phases+4] = 1, 1
		for i := 1; i < t.phases; i++ {
			row := t.taps[8*i : 8*i+8]
			var sum float64
			for j := range row {
				x := math.Pi * (float64(j-3) - float64(i)/float64(t.phases))
				row[j] = 4 * math.Sin(x) * math.Sin(x/4) / (x * x)
				sum += row[j]
			}
			for j := range row {
				row[j] /= sum
			}
		}
		return t
	}

	// Widen the sinc for decimation. Balanced uses a shorter Kaiser
	// window; High retains the original Blackman response.
	scale := math.Min(1, float64(k.out)/float64(k.in))
	t.radius = int(math.Ceil(64 / scale))
	cut := 0.95 * scale
	if k.quality == Balanced {
		t.radius = int(math.Ceil(32 / scale))
		cut = 0.965 * scale
	}
	t.width = 2*t.radius + 1
	t.taps = make([]float64, t.width*(t.phases+1))
	for i := 0; i <= t.phases; i++ {
		row := t.taps[i*t.width : (i+1)*t.width]
		sum := 0.0
		for j := range row {
			x := float64(j-t.radius) - float64(i)/float64(t.phases)
			if math.Abs(x) >= float64(t.radius) {
				continue
			}
			v := cut
			if x != 0 {
				v = math.Sin(math.Pi*cut*x) / (math.Pi * x)
			}
			u := x / float64(t.radius)
			if k.quality == Balanced {
				// I0(beta * sqrt(1-u²)); the common denominator cancels
				// when each phase is normalized to unit DC gain.
				const beta = 8.8
				z := beta * beta / 4 * (1 - u*u)
				window := 1.0
				for m := 18; m > 0; m-- {
					window = 1 + window*z/float64(m*m)
				}
				row[j] = v * window
			} else {
				w := math.Pi * x / float64(t.radius)
				row[j] = v * (0.42 + 0.5*math.Cos(w) + 0.08*math.Cos(2*w))
			}
			sum += row[j]
		}
		for j := range row {
			row[j] /= sum
		}
	}
	return t
}
