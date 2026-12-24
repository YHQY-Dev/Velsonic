// Adapted from Velora v1.4.0 (Apache-2.0); see NOTICE.
package gain

import "testing"

func TestTrackPeak(t *testing.T) {
	g := ReplayGain{TrackGain: "+6 dB", TrackPeak: "0.8"}
	if f, ok := g.Scale(false, true); !ok || f != 1.25 {
		t.Fatal(f)
	}
	if f, ok := g.Scale(true, true); ok || f != 1 {
		t.Fatal(f)
	}
}

func TestAlbumPeak(t *testing.T) {
	g := ReplayGain{AlbumGain: "+12 dB", AlbumPeak: "1.25", TrackGain: "-3", TrackPeak: "0.5"}
	if v, ok := g.Scale(true, true); !ok || v != 0.8 {
		t.Fatal(v, ok)
	}
	g.AlbumPeak = ""
	if v, ok := g.Scale(true, true); !ok || v != 2 {
		t.Fatal(v, ok)
	}
	if v, ok := g.Scale(true, false); !ok || v < 3.98 {
		t.Fatal(v, ok)
	}
}
