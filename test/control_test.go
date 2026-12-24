package velsonic_test

import (
	"errors"
	"io"
	"sync/atomic"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
)

type seekable struct{ memory }

var seekFault = errors.New("cursor changed")

func (s *seekable) SeekFrame(frame int64) error {
	s.chunks = [][]float32{{float32(frame), 9}}
	if frame == 42 {
		return seekFault
	}
	return nil
}
func TestSeekPendingTailAndFailure(t *testing.T) {
	e, d := engine(t, stereo, 8)
	s := &seekable{memory{[][]float32{{1, 2, 3, 4, 5, 6}}, 100}}
	p := play(t, e, s, v.Options{})
	old := loaded(t, p)
	var pair [2]float32
	check(t, d.Pull(pair[:]))
	if p.SeekFrame(-1) != v.ErrFrame || p.SeekFrame(101) != v.ErrFrame || p.Status().Generation != old.Generation {
		t.Fatal("invalid seek disturbed player")
	}
	check(t, p.SeekFrame(8))
	st := loaded(t, p)
	if st.Generation == old.Generation || st.Position != 0 {
		t.Fatal(st)
	}
	check(t, d.Pull(pair[:]))
	if pair != [2]float32{8, 9} || p.Status().Position != 0 {
		t.Fatal(pair, p.Status())
	}
	check(t, d.Advance(1))
	if p.Status().Position != 8 || p.Status().State == v.Ended {
		t.Fatal(p.Status())
	}
	check(t, d.Advance(1))
	if p.Status().Position != 9 || p.Status().State != v.Ended {
		t.Fatal(p.Status())
	}
	check(t, p.SeekFrame(42))
	loaded(t, p)
	check(t, d.Pull(pair[:]))
	st = p.Status()
	if st.State != v.Failed || !errors.Is(st.Err, v.ErrSeek) || !errors.Is(st.Err, seekFault) || st.Position != 9 || pair != [2]float32{} {
		t.Fatal(st, pair)
	}
	check(t, p.SeekFrame(7))
	loaded(t, p)
	check(t, p.Pause())
	check(t, p.SeekFrame(6))
	loaded(t, p)
	check(t, d.Pull(pair[:]))
	if pair != [2]float32{} || p.Status().State != v.Paused {
		t.Fatal(pair, p.Status())
	}
	check(t, p.Play())
	check(t, d.Pull(pair[:]))
	if pair != [2]float32{6, 9} {
		t.Fatal(pair)
	}
	check(t, d.Advance(3))
	if p.Status().Position != 7 || p.Status().State != v.Ended {
		t.Fatal(p.Status())
	}
}

type blocked struct {
	memory
	entered, wake chan struct{}
	exited        atomic.Bool
}

func block() *blocked { return &blocked{entered: make(chan struct{}), wake: make(chan struct{})} }
func (b *blocked) Read([]float32) (int, error) {
	close(b.entered)
	<-b.wake
	b.exited.Store(true)
	return 0, io.EOF
}
func await(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(3 * time.Second):
		t.Fatal("worker timeout")
	}
}
func TestPrefetchAndStopJoin(t *testing.T) {
	e, d := engine(t, stereo, 8)
	a, b := block(), block()
	var released bool
	p := play(t, e, a, v.Options{Following: []v.Source{b}, Interrupt: func() func() {
		close(a.wake)
		close(b.wake)
		return func() { released = a.exited.Load() && b.exited.Load() }
	}})
	await(t, a.entered)
	await(t, b.entered)
	q := play(t, e, &track{samples: []float32{7, 8}}, v.Options{})
	loaded(t, q)
	var dst [2]float32
	check(t, d.Pull(dst[:]))
	if dst != [2]float32{7, 8} {
		t.Fatal(dst)
	}
	check(t, p.Stop())
	check(t, p.Stop())
	if !released || p.Status().State != v.Stopped {
		t.Fatal("returned before join")
	}
	check(t, d.Advance(1))
	if q.Status().State != v.Ended {
		t.Fatal(q.Status())
	}
}

type stuckSeek struct {
	seekable
	entered, wake chan struct{}
	released      atomic.Bool
}

func (s *stuckSeek) SeekFrame(frame int64) error {
	if frame == 5 {
		close(s.entered)
		<-s.wake
		return seekFault
	}
	if !s.released.Load() {
		return errors.New("interrupt still latched")
	}
	return s.seekable.SeekFrame(frame)
}
func TestSupersedeBlockedSeek(t *testing.T) {
	e, d := engine(t, stereo, 4)
	s := &stuckSeek{entered: make(chan struct{}), wake: make(chan struct{})}
	s.frames = -1
	p, err := e.NewPlayer(s, v.Options{Interrupt: func() func() {
		select {
		case <-s.wake:
		default:
			close(s.wake)
		}
		return func() { s.released.Store(true) }
	}})
	check(t, err)
	check(t, p.SeekFrame(5))
	await(t, s.entered)
	old := p.Status()
	if old.State != v.Seeking {
		t.Fatal(old)
	}
	check(t, p.SeekFrame(10))
	loaded(t, p)
	var dst [2]float32
	check(t, d.Pull(dst[:]))
	check(t, d.Advance(1))
	st := p.Status()
	if st.Generation == old.Generation || st.State != v.Ended || st.Position != 11 || dst != [2]float32{10, 9} {
		t.Fatal(st, dst)
	}
}

type starving struct {
	memory
	gate  chan struct{}
	first bool
}

func (s *starving) Read(p []float32) (int, error) {
	if !s.first {
		s.first = true
		return copy(p, []float32{1, 2}), nil
	}
	<-s.gate
	return copy(p, []float32{3, 4}), io.EOF
}
func TestExactCapacityEOF(t *testing.T) {
	e, d := engine(t, stereo, 2)
	p := play(t, e, &track{samples: []float32{1, 2}}, v.Options{
		BufferFrames: 2, PrebufferFrames: 2,
		Following: []v.Source{&track{samples: []float32{3, 4}}},
	})
	loaded(t, p)
	var dst [4]float32
	check(t, d.Pull(dst[:]))
	check(t, d.Advance(2))
	if dst != [4]float32{1, 2, 3, 4} || p.Status().State != v.Ended {
		t.Fatal(dst, p.Status())
	}
}

func TestStarvationRecovery(t *testing.T) {
	e, d := engine(t, stereo, 8)
	s := &starving{gate: make(chan struct{})}
	unblock := func() func() {
		select {
		case <-s.gate:
		default:
			close(s.gate)
		}
		return nil
	}
	p := play(t, e, s, v.Options{PrebufferFrames: 1, BufferFrames: 4, Interrupt: unblock})
	ready(t, p)
	var dst [4]float32
	check(t, d.Pull(dst[:]))
	if dst != [4]float32{1, 2, 0, 0} {
		t.Fatal(dst)
	}
	check(t, d.Pull(dst[:]))
	if dst != [4]float32{} || p.Status().State != v.Starved || p.Status().Underruns != 1 {
		t.Fatal(dst, p.Status())
	}
	check(t, d.Advance(4))
	if p.Status().Position != 1 {
		t.Fatal(p.Status())
	}
	unblock()
	loaded(t, p)
	check(t, d.Pull(dst[:]))
	check(t, d.Advance(1))
	if dst != [4]float32{3, 4, 0, 0} || p.Status().Position != 2 || p.Status().State != v.Ended {
		t.Fatal(dst, p.Status())
	}
}
