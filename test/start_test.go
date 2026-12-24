package velsonic_test

import (
	"errors"
	"net"
	"testing"

	v "github.com/YHQY-Dev/velsonic"
)

type openingDriver struct {
	driver
	grant chan struct{}
	first [2]float32
}

func (d *openingDriver) Start(out func([]float32, int64) error, fail func(error)) error {
	<-d.grant
	if err := d.driver.Start(out, fail); err != nil {
		return err
	}
	return out(d.first[:], 0)
}

func TestPrebufferDuringStart(t *testing.T) {
	if e, err := v.NewEngineAsync(nil); err != v.ErrDevice || e != nil {
		t.Fatal(e, err)
	}
	for _, fault := range []error{nil, errors.New("no endpoint")} {
		d := &openingDriver{driver: driver{startErr: fault}, grant: make(chan struct{})}
		e, err := v.NewEngineAsync(d)
		check(t, err)
		p := play(t, e, &track{samples: []float32{1, -1}}, v.Options{})
		loaded(t, p)
		close(d.grant)
		if fault != nil {
			if err := e.WaitStarted(); !errors.Is(err, fault) || !errors.Is(err, v.ErrDevice) {
				t.Fatal(err)
			}
			if p.Status().State != v.Failed || !errors.Is(e.Close(), fault) {
				t.Fatal(p.Status())
			}
		} else {
			check(t, e.WaitStarted())
			check(t, e.WaitStarted())
			if d.first != [2]float32{1, -1} || p.Status().Position != 0 {
				t.Fatal(d.first, p.Status())
			}
			check(t, d.output(nil, 1))
			if p.Status().State != v.Ended {
				t.Fatal(p.Status())
			}
			check(t, e.Close())
		}
		if d.closed != 1 {
			t.Fatal(d.closed)
		}
	}
}

// A device failure must also release network reads started before Start returns.
func TestAsyncFailureDuringRead(t *testing.T) {
	fault := errors.New("endpoint removed during initialization")
	d := &openingDriver{driver: driver{startErr: fault}, grant: make(chan struct{})}
	e, err := v.NewEngineAsync(d)
	check(t, err)
	r, w := net.Pipe()
	defer r.Close()
	defer w.Close()
	s := &pipeSource{r, make(chan struct{}, 1)}
	p := play(t, e, s, v.Options{Interrupt: s.interrupt})
	await(t, s.reading)
	close(d.grant)
	if !errors.Is(e.WaitStarted(), fault) || !errors.Is(p.Status().Err, fault) || d.closed != 1 {
		t.Fatal(p.Status(), d.closed)
	}
	select {
	case <-e.Done():
	default:
		t.Fatal("startup failure did not join players")
	}
	if _, err = e.NewPlayer(&continuous{}, v.Options{}); err != v.ErrClosed {
		t.Fatal(err)
	}
	// The old cursor is still owned by the caller and its deadline is reset.
	go func() { defer w.Close(); w.Write([]byte{42}) }()
	var sample [1]byte
	if n, err := r.Read(sample[:]); n != 1 || err != nil || sample[0] != 42 {
		t.Fatal(n, err, sample)
	}
}

func TestCloseDuringStartup(t *testing.T) {
	fault := errors.New("start failed")
	d := &openingDriver{driver: driver{startErr: fault}, grant: make(chan struct{})}
	e, err := v.NewEngineAsync(d)
	check(t, err)
	result := make(chan error, 1)
	go func() { result <- e.Close() }()
	close(d.grant)
	if !errors.Is(<-result, fault) || !errors.Is(e.WaitStarted(), fault) || d.closed != 1 {
		t.Fatal(e.Close(), d.closed)
	}
}
