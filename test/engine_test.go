package velsonic_test

import (
	"errors"
	"io"
	"slices"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
	"github.com/YHQY-Dev/velsonic/manual"
)

var stereo = v.Format{SampleRate: 44100, Channels: 2, TotalFrames: -1}

func check(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func engine(t testing.TB, f v.Format, limit int) (*v.Engine, *manual.Device) {
	t.Helper()
	d := manual.New(f, limit)
	e, err := v.NewEngine(d)
	check(t, err)
	t.Cleanup(func() { e.Close() })
	return e, d
}
func play(t testing.TB, e *v.Engine, src v.Source, opt v.Options) *v.Player {
	t.Helper()
	p, err := e.NewPlayer(src, opt)
	check(t, err)
	check(t, p.Play())
	return p
}
func wait(t testing.TB, p *v.Player, done func(v.Status) bool) v.Status {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		st := p.Status()
		if done(st) {
			return st
		}
		select {
		case <-timer.C:
			t.Fatal("timeout", p.Status())
		case _, ok := <-p.Changes():
			if !ok {
				t.Fatal("stopped", p.Status())
			}
		}
	}
}
func loaded(t testing.TB, p *v.Player) v.Status {
	t.Helper()
	return wait(t, p, func(s v.Status) bool { return s.InputDone })
}
func ready(t testing.TB, p *v.Player) {
	t.Helper()
	wait(t, p, func(s v.Status) bool { return s.Ready })
}

type memory struct {
	chunks [][]float32
	frames int64
}

func (m *memory) Info() v.Format { f := stereo; f.TotalFrames = m.frames; return f }
func (m *memory) Read(p []float32) (int, error) {
	if len(m.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, m.chunks[0])
	m.chunks[0] = m.chunks[0][n:]
	if len(m.chunks[0]) == 0 {
		m.chunks = m.chunks[1:]
	}
	if len(m.chunks) == 0 {
		return n, io.EOF
	}
	return n, nil
}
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
		{nil, nil, nil},
	} {
		e, d := engine(t, stereo, 8)
		p := play(t, e, &memory{tc.chunks, -1}, v.Options{})
		loaded(t, p)
		if p.SeekFrame(0) != v.ErrNotSeekable {
			t.Fatal("unexpected seek")
		}
		dst := make([]float32, 16)
		check(t, d.Pull(dst))
		if !slices.Equal(dst[:len(tc.want)], tc.want) {
			t.Fatal(dst)
		}
		check(t, d.Advance(len(tc.want)/2))
		st := p.Status()
		if !errors.Is(st.Err, tc.err) || (st.State == v.Ended) != (tc.err == nil) || st.Position != int64(len(tc.want)/2) {
			t.Fatal(st)
		}
		if tc.err != nil && (!errors.Is(st.Err, v.ErrSource) || st.State != v.Failed) {
			t.Fatal(st)
		}
		check(t, p.Stop())
		if p.Status().Generation == st.Generation {
			t.Fatal("stale result")
		}
	}
}

func TestIndependentPresentation(t *testing.T) {
	e, d := engine(t, stereo, 480)
	a := play(t, e, &track{samples: make([]float32, 240)}, v.Options{})
	b := play(t, e, &track{samples: make([]float32, 960)}, v.Options{})
	loaded(t, a)
	loaded(t, b)
	check(t, d.Pull(make([]float32, 960)))
	if a.Status().Position != 0 || a.Status().State == v.Ended {
		t.Fatal(a.Status())
	}
	check(t, d.Advance(119))
	if a.Status().State == v.Ended {
		t.Fatal("early EOF")
	}
	check(t, d.Advance(1))
	if a.Status().State != v.Ended || b.Status().Position != 120 || b.Status().State == v.Ended {
		t.Fatal(a.Status(), b.Status())
	}
	check(t, a.Stop())
	check(t, d.Advance(360))
	if b.Status().State != v.Ended || b.Status().Position != 480 {
		t.Fatal(b.Status())
	}
}

func TestPauseAndLevel(t *testing.T) {
	e, d := engine(t, stereo, 8)
	src := func() *track { return &track{samples: []float32{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}} }
	a := play(t, e, src(), v.Options{RampFrames: 2, FadeIn: true})
	b := play(t, e, src(), v.Options{})
	loaded(t, a)
	loaded(t, b)
	var buf [4]float32
	check(t, d.Pull(buf[:]))
	if buf != [4]float32{1.5, 1.5, 2, 2} {
		t.Fatal(buf)
	}
	check(t, a.Pause())
	check(t, d.Pull(buf[:]))
	if buf != [4]float32{1, 1, 1, 1} {
		t.Fatal(buf)
	}
	check(t, d.Advance(4))
	if a.Status().Position != 2 || a.Status().State != v.Paused {
		t.Fatal(a.Status())
	}
	check(t, a.Play())
	check(t, b.Stop())
	check(t, d.Pull(buf[:]))
	if buf != [4]float32{.5, .5, 1, 1} {
		t.Fatal(buf)
	}
	check(t, a.SetVolume(0))
	check(t, d.Pull(buf[:]))
	if buf != [4]float32{.5, .5, 0, 0} {
		t.Fatal(buf)
	}
	check(t, d.Advance(4))
	if a.Status().State != v.Ended || a.Status().Position != 6 {
		t.Fatal(a.Status())
	}
}
func TestDeviceFailure(t *testing.T) {
	e, d := engine(t, stereo, 4)
	p := play(t, e, &track{}, v.Options{})
	fault := errors.New("unplugged")
	d.Fail(fault)
	select {
	case <-e.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("close hung")
	}
	if !errors.Is(e.Close(), fault) || !errors.Is(p.Status().Err, v.ErrDevice) || p.Status().State != v.Failed {
		t.Fatal(p.Status())
	}
	if _, err := e.NewPlayer(&track{}, v.Options{}); err != v.ErrClosed {
		t.Fatal(err)
	}
	if p.Play() != v.ErrStopped || p.Pause() != v.ErrStopped || p.SeekFrame(0) != v.ErrStopped {
		t.Fatal("accepted command after shutdown")
	}
}
