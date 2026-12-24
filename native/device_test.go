package native

import (
	"errors"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
)

type fakeStream struct {
	readClock func(int64) (int64, int, error)
	accept    func([]float32) (int, error)
	closed    int
}

func (s *fakeStream) poll(sent int64) (int64, int, error) { return s.readClock(sent) }
func (s *fakeStream) write(p []float32) (int, error)      { return s.accept(p) }
func (s *fakeStream) close() error                        { s.closed++; return nil }
func device(t *testing.T, s stream) *Device {
	t.Helper()
	d, err := newDevice(8000, func() (stream, error) { return s, nil })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}
func TestShortWrites(t *testing.T) {
	var got []float32
	s := &fakeStream{readClock: func(sent int64) (int64, int, error) { return sent, 13, nil }}
	stalled := false
	s.accept = func(p []float32) (int, error) {
		if !stalled {
			stalled = true
			return 0, nil
		}
		n := min(len(p)/2, 7)
		got = append(got, p[:n*2]...)
		return n, nil
	}
	d := device(t, s)
	var want []float32
	var at int64
	err := d.run(s, func(p []float32, pos int64) error {
		if pos != int64(len(got)/2) || pos < at {
			t.Fatal(pos, at)
		}
		at = pos
		if pos == 240 {
			return io.EOF
		}
		if len(p) != 0 && len(got) != len(want) {
			t.Fatal("lost short write")
		}
		for i := range p {
			p[i] = float32(len(want) + i)
		}
		want = append(want, p...)
		return nil
	})
	if err != io.EOF || !slices.Equal(got, want) || at != 240 {
		t.Fatal(err, len(got), len(want), at)
	}
}
func TestDriverFailureAndClose(t *testing.T) {
	s := &fakeStream{readClock: func(sent int64) (int64, int, error) { return sent + 1, 0, nil }}
	d := device(t, s)
	e, err := v.NewEngine(d)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-e.Done():
	case <-time.After(time.Second):
		t.Fatal("engine did not shut down")
	}
	if err := e.Close(); !errors.Is(err, ErrClock) || !errors.Is(err, v.ErrDevice) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() { defer wg.Done(); d.Close() }()
	}
	wg.Wait()
	if s.closed != 1 {
		t.Fatal(s.closed)
	}
	if d.Start(func([]float32, int64) error { return nil }, func(error) {}) != v.ErrDevice {
		t.Fatal("reopened")
	}
}
func TestCloseQuiesces(t *testing.T) {
	s := &fakeStream{readClock: func(sent int64) (int64, int, error) { return sent, 80, nil }, accept: func(p []float32) (int, error) { return len(p) / 2, nil }}
	d := device(t, s)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	err := d.Start(func([]float32, int64) error { once.Do(func() { close(entered); <-release }); return nil }, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	done := make(chan struct{})
	go func() { d.Close(); close(done) }()
	<-d.stop
	select {
	case <-done:
		t.Fatal("callback not joined")
	default:
	}
	close(release)
	<-done
	if s.closed != 1 {
		t.Fatal(s.closed)
	}
}

func TestQueueBound(t *testing.T) {
	s := &fakeStream{accept: func(p []float32) (int, error) { return len(p) / 2, nil }}
	d := device(t, s)
	polls := 0
	s.readClock = func(sent int64) (int64, int, error) {
		polls++
		if polls > 30 {
			return 0, 0, io.EOF
		}
		return 0, 80, nil
	}
	total := 0
	err := d.run(s, func(p []float32, _ int64) error { total += len(p) / 2; return nil })
	if err != io.EOF || total != d.QueueFrames() {
		t.Fatal(err, total, d.QueueFrames())
	}
}

func TestFailedOpen(t *testing.T) {
	if _, err := newDevice(0, nil); err != v.ErrFormat {
		t.Fatal(err)
	}
	d, _ := newDevice(48000, func() (stream, error) { return nil, io.ErrClosedPipe })
	if _, err := v.NewEngine(d); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}
