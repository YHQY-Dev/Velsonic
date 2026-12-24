package velsonic_test

import (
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
