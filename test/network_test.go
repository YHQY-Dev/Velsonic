package velsonic_test

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
)

// One byte per sample makes transport fragmentation independent of PCM frames.
type pipeSource struct {
	net.Conn
	reading chan struct{}
}

func (*pipeSource) Info() v.Format { return stereo }
func (s *pipeSource) Read(dst []float32) (int, error) {
	var buf [32]byte
	select {
	case s.reading <- struct{}{}:
	default:
	}
	n, err := s.Conn.Read(buf[:min(len(dst), len(buf))])
	for i, x := range buf[:n] {
		dst[i] = float32(x)
	}
	return n, err
}
func (s *pipeSource) interrupt() func() {
	s.SetReadDeadline(time.Now().Add(-time.Second))
	return func() { s.SetReadDeadline(time.Time{}) }
}

// A new range starts at the next byte supplied by the test writer.
type rangeSource struct{ *pipeSource }

func (*rangeSource) SeekFrame(int64) error { return nil }

func TestSeekBlockedRangesAndChain(t *testing.T) {
	e, d := engine(t, stereo, 4)
	reader, writer := net.Pipe()
	defer reader.Close()
	defer writer.Close()
	s := &rangeSource{&pipeSource{reader, make(chan struct{}, 1)}}
	p := play(t, e, s, v.Options{Interrupt: s.interrupt, PrebufferFrames: 1})
	defer p.Stop()
	next := prepared(t, e, 3, 4)
	check(t, writer.SetWriteDeadline(time.Now().Add(5*time.Second)))
	for i := 1; i <= 64; i++ {
		await(t, s.reading)
		_, err := writer.Write([]byte{99})
		check(t, err)
		await(t, s.reading)
		check(t, p.Chain(next))
		check(t, p.SeekFrame(int64(i)))
	}
	await(t, s.reading)
	check(t, p.Chain(next))
	_, err := writer.Write([]byte{1, 2})
	check(t, err)
	check(t, writer.Close())
	loaded(t, p)
	var block [4]float32
	check(t, d.Pull(block[:]))
	check(t, d.Advance(2))
	if block != [4]float32{1, 2, 3, 4} || p.Status().Position != 65 || next.Status().State != v.Ended {
		t.Fatal(block, p.Status(), next.Status())
	}
}

// A timed-out half frame must not trigger a handoff or contaminate a retry.
func TestRangeTimeoutAndRetry(t *testing.T) {
	e, d := engine(t, stereo, 4)
	reader, writer := net.Pipe()
	defer reader.Close()
	defer writer.Close()
	s := &rangeSource{&pipeSource{reader, make(chan struct{}, 1)}}
	p := play(t, e, s, v.Options{Interrupt: s.interrupt, PrebufferFrames: 1})
	defer p.Stop()
	next := prepared(t, e, 3, 4)
	check(t, p.Chain(next))
	check(t, writer.SetWriteDeadline(time.Now().Add(5*time.Second)))
	await(t, s.reading)
	_, err := writer.Write([]byte{99})
	check(t, err)
	await(t, s.reading)
	check(t, reader.SetReadDeadline(time.Now().Add(-time.Second)))
	loaded(t, p)
	var block [4]float32
	check(t, d.Pull(block[:]))
	check(t, d.Advance(2))
	st := p.Status()
	var timeout net.Error
	if st.State != v.Failed || !errors.Is(st.Err, v.ErrSource) || !errors.As(st.Err, &timeout) || !timeout.Timeout() {
		t.Fatal(st)
	}
	if block != [4]float32{} || next.Status().Position != 0 {
		t.Fatal(block, next.Status())
	}
	check(t, reader.SetReadDeadline(time.Time{}))
	check(t, p.SeekFrame(42))
	await(t, s.reading)
	_, err = writer.Write([]byte{7, 8})
	check(t, err)
	check(t, writer.Close())
	loaded(t, p)
	check(t, d.Pull(block[:]))
	check(t, d.Advance(2))
	if block != [4]float32{7, 8} || p.Status().State != v.Ended || p.Status().Position != 43 {
		t.Fatal(block, p.Status())
	}
}

func TestBlockedTransportDoesNotStallPeer(t *testing.T) {
	e, d := engine(t, stereo, 4)
	reader, writer := net.Pipe()
	defer reader.Close()
	defer writer.Close()
	s := &pipeSource{reader, make(chan struct{}, 1)}
	p := play(t, e, s, v.Options{Interrupt: s.interrupt, PrebufferFrames: 1})
	await(t, s.reading)
	check(t, writer.SetWriteDeadline(time.Now().Add(3*time.Second)))
	_, err := writer.Write([]byte{7})
	check(t, err)
	await(t, s.reading) // incomplete frame; waiting for the other channel
	other := play(t, e, &track{samples: []float32{2, -2, 3, -3}}, v.Options{})
	loaded(t, other)
	var dst [4]float32
	check(t, d.Pull(dst[:]))
	check(t, d.Advance(2))
	if dst != [4]float32{2, -2, 3, -3} || other.Status().State != v.Ended || p.Status().Position != 0 {
		t.Fatal(dst, p.Status(), other.Status())
	}
	check(t, p.Stop())
	// Stop must join the read and release its deadline without closing the pipe.
	done := make(chan error, 1)
	go func() { defer writer.Close(); _, err := writer.Write([]byte{9}); done <- err }()
	var b [1]byte
	_, err = io.ReadFull(reader, b[:])
	check(t, err)
	check(t, <-done)
	if b[0] != 9 || p.Status().State != v.Stopped {
		t.Fatal(b, p.Status())
	}
}
