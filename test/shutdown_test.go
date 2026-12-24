package velsonic_test

import (
	"errors"
	"sync"
	"testing"

	v "github.com/YHQY-Dev/velsonic"
)

func TestShutdownDuringControl(t *testing.T) {
	fault := errors.New("endpoint lost")
	for i := 0; i < 32; i++ {
		e, d := engine(t, stereo, 32)
		p := play(t, e, &continuous{}, v.Options{BufferFrames: 16})
		ready(t, p)
		start := make(chan struct{})
		var wg sync.WaitGroup
		launch := func(fn func()) { wg.Add(1); go func() { defer wg.Done(); <-start; fn() }() }
		launch(func() {
			for n := 0; n < 8; n++ {
				if err := p.SeekFrame(int64(n)); err == v.ErrStopped {
					return
				} else if err != nil {
					t.Error(err)
					return
				}
				p.Pause()
				p.Play()
				p.Status()
			}
		})
		launch(func() {
			var buf [32]float32
			for j := 0; j < 16; j++ {
				if d.Pull(buf[:]) != nil || d.Advance(16) != nil {
					return
				}
			}
		})
		launch(func() {
			q, err := e.NewPlayer(&continuous{}, v.Options{BufferFrames: 16})
			if err == v.ErrClosed {
				return
			}
			if err != nil {
				t.Error(err)
				return
			}
			if err = q.Play(); err != nil && err != v.ErrStopped {
				t.Error(err)
			}
			<-e.Done()
			if st := q.Status(); st.State != v.Failed && st.State != v.Stopped {
				t.Error(st)
			}
		})
		launch(func() { d.Fail(fault) })
		var result [3]error
		for j := range result {
			launch(func() { result[j] = e.Close() })
		}
		close(start)
		wg.Wait()
		st := p.Status()
		for _, err := range result {
			if err == nil {
				if st.State != v.Stopped || st.Err != nil {
					t.Fatal(st)
				}
			} else if !errors.Is(err, fault) || !errors.Is(err, v.ErrDevice) || st.State != v.Failed || !errors.Is(st.Err, fault) {
				t.Fatal(err, st)
			}
		}
		for range p.Changes() {
		} // close joins the worker and all notifications
		if p.Play() != v.ErrStopped {
			t.Fatal("cursor reused after shutdown")
		}
	}
}
