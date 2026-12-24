package velsonic_test

import (
	"errors"
	"testing"

	v "github.com/YHQY-Dev/velsonic"
	"github.com/YHQY-Dev/velsonic/manual"
)

type driver struct {
	output             func([]float32, int64) error
	startErr, closeErr error
	closed             int
}

func (*driver) Format() v.Format { return stereo }
func (*driver) QueueFrames() int { return 4 }
func (d *driver) Start(out func([]float32, int64) error, _ func(error)) error {
	d.output = out
	return d.startErr
}
func (d *driver) Close() error { d.closed++; return d.closeErr }

func TestInvalidDeviceTimelines(t *testing.T) {
	for _, tc := range []struct {
		samples   int
		presented int64
	}{{1, 1}, {0, 0}, {0, 3}, {8, 1}, {10, 2}} {
		d := new(driver)
		e, err := v.NewEngine(d)
		check(t, err)
		check(t, d.output(make([]float32, 4), 0))
		check(t, d.output(nil, 1))
		if err = d.output(make([]float32, tc.samples), tc.presented); err != v.ErrClock {
			t.Fatalf("%+v: %v", tc, err)
		}
		if err = e.Close(); !errors.Is(err, v.ErrClock) || !errors.Is(err, v.ErrDevice) || d.closed != 1 {
			t.Fatal(err, d.closed)
		}
	}
}
func TestStartAndShutdownErrors(t *testing.T) {
	fault := errors.New("driver error")
	for _, d := range []*driver{{startErr: fault}, {closeErr: fault}} {
		e, err := v.NewEngine(d)
		if e != nil {
			err = e.Close()
		}
		if !errors.Is(err, fault) || !errors.Is(err, v.ErrDevice) || d.closed != 1 {
			t.Fatal(err, d.closed)
		}
	}
	for _, d := range []v.Device{nil, manual.New(v.Format{}, 1), manual.New(stereo, 0)} {
		if e, err := v.NewEngine(d); e != nil || err == nil {
			t.Fatal("accepted invalid device")
		}
	}
}
func TestManualLimitsAndIsolation(t *testing.T) {
	a, da := engine(t, stereo, 2)
	b, db := engine(t, stereo, 2)
	p := play(t, a, &track{samples: []float32{1, 1}}, v.Options{})
	loaded(t, p)
	q := play(t, b, &track{samples: []float32{2, 2}}, v.Options{})
	loaded(t, q)
	var dst [4]float32
	if da.Pull(dst[:1]) == nil || da.Advance(1) == nil {
		t.Fatal("invalid device operation succeeded")
	}
	check(t, da.Pull(dst[:]))
	if dst[0] != 1 || da.Pull(dst[:]) == nil {
		t.Fatal(dst)
	}
	check(t, a.Close())
	if da.Advance(1) == nil || p.Status().State != v.Stopped {
		t.Fatal(p.Status())
	}
	check(t, db.Pull(dst[:]))
	check(t, db.Advance(1))
	if dst[0] != 2 || q.Status().State != v.Ended {
		t.Fatal(dst, q.Status())
	}
}
