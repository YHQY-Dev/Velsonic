package velsonic_test

import (
	v "github.com/YHQY-Dev/velsonic"
	"github.com/YHQY-Dev/velsonic/manual"
	"slices"
	"testing"
)

type monitored struct {
	*manual.Device
	idle func() bool
	wake <-chan struct{}
}

func (d *monitored) SetIdleMonitor(idle func() bool, wake <-chan struct{}) {
	d.idle, d.wake = idle, wake
}

// A removed player still owns its queued tail, including silent PCM.
func TestIdleBoundary(t *testing.T) {
	d := &monitored{Device: manual.New(stereo, 8)}
	e, err := v.NewEngine(d)
	check(t, err)
	defer e.Close()
	if !d.idle() {
		t.Fatal("empty engine active")
	}
	p := play(t, e, &memory{[][]float32{{0, 0, 0, 0}}, 2}, v.Options{})
	loaded(t, p)
	b := make([]float32, 4)
	check(t, d.Pull(b))
	check(t, p.Stop())
	check(t, d.Advance(1))
	if d.idle() {
		t.Fatal("lost stopped player's tail")
	}
	check(t, d.Advance(1))
	if !d.idle() {
		t.Fatal("drained player kept device running")
	}
	p = play(t, e, &memory{[][]float32{{1, 2, 3, 4, 5, 6}}, 3}, v.Options{})
	loaded(t, p)
	<-d.wake
	check(t, d.Pull(b))
	check(t, p.Pause())
	if d.idle() {
		t.Fatal("early idle")
	}
	check(t, d.Advance(2))
	if !d.idle() {
		t.Fatal("paused stream active")
	}
	check(t, p.Play())
	select {
	case <-d.wake:
	default:
		t.Fatal("missing resume")
	}
	check(t, d.Pull(b))
	if !slices.Equal(b, []float32{5, 6, 0, 0}) {
		t.Fatal(b)
	}
	check(t, d.Advance(1))
	if !d.idle() || p.Status().State != v.Ended {
		t.Fatal(p.Status())
	}
}

// The single-player bypass must not skip an in-flight return to unity.
func TestDirectRampToUnity(t *testing.T) {
	e, d := engine(t, stereo, 8)
	p := play(t, e, &memory{[][]float32{{1, 1, 1, 1, 1, 1, 1, 1}}, 4}, v.Options{RampFrames: 2})
	loaded(t, p)
	check(t, p.SetVolume(0))
	b := make([]float32, 2)
	check(t, d.Pull(b))
	check(t, p.SetVolume(1))
	for _, want := range []float32{.5, 1, 1} {
		check(t, d.Pull(b))
		if b[0] != want || b[1] != want {
			t.Fatal(b, want)
		}
	}
}
