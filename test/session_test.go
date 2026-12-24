package velsonic_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"github.com/YHQY-Dev/velsonic"
)

type memory struct {
	chunks [][]float32
	frames int64
}

func (m *memory) Info() velsonic.Format {
	return velsonic.Format{SampleRate: 44100, Channels: 2, TotalFrames: m.frames}
}
func (m *memory) Read(p []float32) (int, error) {
	if len(m.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, m.chunks[0])
	m.chunks = m.chunks[1:]
	if len(m.chunks) == 0 {
		return n, io.EOF
	}
	return n, nil
}

type device struct {
	queued []float32
	drain  chan struct{}
	ready  chan struct{}
}

func (d *device) Write(ctx context.Context, p []float32) error {
	if len(p)%2 != 0 {
		panic("incomplete frame")
	}
	d.queued = append(d.queued, p...)
	return nil
}
func (d *device) Drain(ctx context.Context) error {
	if d.drain == nil {
		return nil
	}
	close(d.ready)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-d.drain:
		return nil
	}
}
func (d *device) Reset() error { d.queued = nil; return nil }

func TestFrameContract(t *testing.T) {
	for _, tc := range []struct {
		chunks [][]float32
		want   []float32
		err    error
	}{
		{[][]float32{{1, 2, 3, 4, 5}, {6}}, []float32{1, 2, 3, 4, 5, 6}, nil},
		{[][]float32{{1, 2, 3, 4, 5}}, []float32{1, 2, 3, 4}, io.ErrUnexpectedEOF},
		{[][]float32{nil, {1, 2}}, []float32{1, 2}, nil},
		{make([][]float32, 101), nil, io.ErrNoProgress},
	} {
		d := &device{}
		s, out, e := velsonic.Start(&memory{tc.chunks, -1}, d, nil)
		if e != nil {
			t.Fatal(e)
		}
		r := <-out
		if !s.Current(r) || r.Err != tc.err || !slices.Equal(d.queued, tc.want) {
			t.Fatal(r, d.queued)
		}
		if _, e = s.SeekFrame(0); e != velsonic.ErrNotSeekable {
			t.Fatal(e)
		}
		s.Stop()
		if s.Current(r) {
			t.Fatal("stale result")
		}
	}
}

type seekable struct {
	memory
	fail error
}

func (m *seekable) SeekFrame(frame int64) error {
	m.chunks = [][]float32{{float32(frame), 9}}
	return m.fail
}
func TestDrainAndSeek(t *testing.T) {
	d := &device{ready: make(chan struct{}), drain: make(chan struct{})}
	src := &seekable{memory: memory{[][]float32{{1, 2}}, -1}}
	s, out, e := velsonic.Start(src, d, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Stop()
	<-d.ready
	select {
	case <-out:
		t.Fatal("ended before presentation")
	default:
	}
	close(d.drain)
	old := <-out
	if old.Err != nil {
		t.Fatal(old)
	}
	d.drain = nil
	src.fail = errors.New("cursor changed")
	next, e := s.SeekFrame(42)
	if e != nil {
		t.Fatal(e)
	}
	r := <-next
	if s.Current(old) || !s.Current(r) || r.Err != src.fail || len(d.queued) != 0 {
		t.Fatal(old, r, d.queued)
	}
	src.fail = nil
	next, e = s.SeekFrame(7)
	if e != nil {
		t.Fatal(e)
	}
	if r = <-next; r.Err != nil || !slices.Equal(d.queued, []float32{7, 9}) {
		t.Fatal(r, d.queued)
	}
}

type blocked struct {
	memory
	entered, wake chan struct{}
	exited        bool
}

func (b *blocked) Read([]float32) (int, error) {
	close(b.entered)
	<-b.wake
	b.exited = true
	return 0, io.EOF
}
func TestStopJoinsRead(t *testing.T) {
	b := &blocked{entered: make(chan struct{}), wake: make(chan struct{})}
	s, out, e := velsonic.Start(b, &device{}, func() func() { close(b.wake); return nil })
	if e != nil {
		t.Fatal(e)
	}
	<-b.entered
	if e = s.Stop(); e != nil || !b.exited {
		t.Fatal(e)
	}
	if r := <-out; r.Err != context.Canceled || s.Current(r) {
		t.Fatal(r)
	}
}
