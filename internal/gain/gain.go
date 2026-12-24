// Adapted from Velora v1.4.0 metadata/playback.go (Apache-2.0); see NOTICE.
package gain

import (
	"math"
	"strconv"
	"strings"
)

// ReplayGain holds the four raw tag values, without a dependency on a tag reader.
type ReplayGain struct{ TrackGain, AlbumGain, TrackPeak, AlbumPeak string }

// Scale returns a linear playback multiplier, optionally capped by the
// corresponding peak (track peak if album peak is absent). For a constant
// album multiplier supply the same measured album peak on every track.
// Missing or invalid gain returns unity and false.
func (g ReplayGain) Scale(album, preventClipping bool) (float64, bool) {
	gain, peak := g.TrackGain, g.TrackPeak
	if album {
		gain, peak = g.AlbumGain, g.AlbumPeak
		if strings.TrimSpace(peak) == "" {
			peak = g.TrackPeak
		}
	}
	gain = strings.TrimSpace(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(gain)), "db"))
	db, e := strconv.ParseFloat(gain, 64)
	if e != nil || !(db >= -120 && db <= 120) {
		return 1, false
	}
	scale := math.Pow(10, db/20)
	if preventClipping {
		if p, e := strconv.ParseFloat(strings.TrimSpace(peak), 64); e == nil && p > 0 && !math.IsInf(p, 0) {
			scale = math.Min(scale, 1/p)
		}
	}
	return scale, true
}
