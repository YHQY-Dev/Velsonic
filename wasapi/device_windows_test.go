//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"
)

func TestWave(t *testing.T) {
	w, err := floatWave(48000, 6, 0x60f)
	if err != nil || unsafe.Sizeof(w) != 40 || unsafe.Offsetof(w.validBits) != 18 || w.format().Layout != "FL FR FC LFE SL SR" || w.align != 24 || w.bytes != 1152000 {
		t.Fatal(w, err)
	}
	if _, err = floatWave(48000, 2, 1); err == nil {
		t.Fatal("inconsistent mask")
	}
	if w, err = floatWave(44100, 2, 0); err != nil || w.format().Layout != "" {
		t.Fatal("invented speaker positions")
	}
}

func TestSupervisor(t *testing.T) {
	lost := errors.New("unplugged")
	var users, opens atomic.Int32
	var unplugged atomic.Bool
	var def atomic.Value
	def.Store("A")
	disconnect := make(chan error, 1)
	retried := make(chan struct{}, 1)
	prepare := func(id string) (*session, error) {
		opens.Add(1)
		follow := id == ""
		if follow {
			id = def.Load().(string)
		}
		if id == "A" && unplugged.Load() {
			select {
			case retried <- struct{}{}:
			default:
			}
			return nil, lost
		}
		a := &session{info: Info{ID: id, Default: follow}, grant: make(chan bool), started: make(chan error, 1), stop: make(chan struct{}), done: make(chan error, 1)}
		go func() {
			if !<-a.grant {
				a.done <- nil
				return
			}
			if users.Add(1) != 1 {
				t.Error("two concurrent renderers")
			}
			var err error
			if id == "bad" {
				err = lost
			}
			a.started <- err
			if err == nil {
				select {
				case <-a.stop:
				case err = <-disconnect:
				}
			}
			users.Add(-1)
			a.done <- err
		}()
		return a, nil
	}
	d := &Device{stop: make(chan struct{}), done: make(chan struct{}), switches: make(chan request), started: true}
	ready := make(chan error, 1)
	terminal := make(chan error, 1)
	go func() {
		defer close(d.done)
		terminal <- d.supervise(ready, prepare, func() (string, error) { return def.Load().(string), nil })
	}()
	defer d.Close()
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"A", "A", "", ""} {
		if err := d.Switch(id); err != nil || d.Info().Default != (id == "") || opens.Load() != 1 {
			t.Fatal(id, err, d.Info(), opens.Load())
		}
	}
	unplugged.Store(true)
	disconnect <- lost
	select {
	case <-retried:
	case <-time.After(2 * time.Second):
		t.Fatal("no retry")
	}
	if err := d.Switch("B"); err != nil || d.Info().ID != "B" {
		t.Fatal(err)
	}
	if err := d.Switch("bad"); err != lost {
		t.Fatal(err)
	}
	def.Store("C")
	if err := d.Switch(""); err != nil || !d.Info().Default || d.Info().ID != "C" {
		t.Fatal(err)
	}
	def.Store("D")
	until := time.Now().Add(2 * time.Second)
	for d.Info().ID != "D" {
		if time.Now().After(until) {
			t.Fatal("default not followed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	disconnect <- rejected{lost}
	select {
	case err := <-terminal:
		if err != lost {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("retried terminal engine error")
	}
	if d.Switch("B") == nil || users.Load() != 0 {
		t.Fatal("renderer outlived supervisor")
	}
}
