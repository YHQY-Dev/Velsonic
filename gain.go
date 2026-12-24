package velsonic

import "github.com/YHQY-Dev/velsonic/internal/gain"

// ReplayGain configures a single gain for the whole rendered source.
// Missing or invalid gain tags leave samples unchanged. PreventClipping
// limits gain using the tagged peak; it is not a post-mix limiter.
type ReplayGain struct {
	TrackGain, AlbumGain, TrackPeak, AlbumPeak string
	Album, PreventClipping                     bool
}

func (g ReplayGain) multiplier() float64 {
	tags := gain.ReplayGain{TrackGain: g.TrackGain, AlbumGain: g.AlbumGain, TrackPeak: g.TrackPeak, AlbumPeak: g.AlbumPeak}
	scale, _ := tags.Scale(g.Album, g.PreventClipping)
	return scale
}
