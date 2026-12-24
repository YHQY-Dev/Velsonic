//go:build windows && (amd64 || arm64)

package velsonic_test

import (
	v "github.com/YHQY-Dev/velsonic"
	"github.com/YHQY-Dev/velsonic/wasapi"
	"os"
	"testing"
	"time"
)

// Resume after the idle probe and after a paused endpoint replacement.
func TestSharedResume(t *testing.T) {
	if os.Getenv("VELSONIC_WASAPI_TEST") != "1" {
		t.Skip("requires Windows audio")
	}
	devices, err := wasapi.Devices()
	check(t, err)
	d, err := wasapi.Open("")
	check(t, err)
	e, err := v.NewEngine(d)
	check(t, err)
	defer e.Close()
	f := e.Format()
	f.TotalFrames = int64(f.SampleRate)
	p := play(t, e, &silentSource{f, int(f.TotalFrames) * f.Channels}, v.Options{})
	var last int64
	for i := 0; i < 2; i++ {
		start := time.Now()
		for p.Status().Position <= last {
			if time.Since(start) > 3*time.Second {
				t.Fatal(p.Status())
			}
			time.Sleep(time.Millisecond)
		}
		check(t, p.Pause())
		time.Sleep(500 * time.Millisecond)
		last = p.Status().Position
		if i == 0 {
			time.Sleep(time.Second)
		} else {
			for _, other := range devices {
				if other.ID != d.Info().ID {
					check(t, d.Switch(other.ID))
					break
				}
			}
			time.Sleep(500 * time.Millisecond)
		}
		if st := p.Status(); st.Position != last || st.State != v.Paused {
			t.Fatal(last, st)
		}
		check(t, p.Play())
	}
	st := wait(t, p, func(st v.Status) bool { return st.State == v.Ended || st.Err != nil })
	if st.Position != f.TotalFrames || st.Underruns != 0 || st.Err != nil {
		t.Fatal(st)
	}
}
