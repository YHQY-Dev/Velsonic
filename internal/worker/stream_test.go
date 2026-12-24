package worker

import (
	"github.com/YHQY-Dev/velsonic/internal/buffer"
	"testing"
)

func TestVariablePullWakesProducerBeforeHalfEmpty(t *testing.T) {
	ring, err := buffer.New(8, 1)
	if err != nil {
		t.Fatal(err)
	}
	s := Stream{ring: ring, wake: make(chan struct{}, 1), cfg: Config{Capacity: 8}}
	ring.Write(make([]float32, 8))
	if n := s.Read(make([]float32, 3), false); n != 3 {
		t.Fatal(n)
	}
	select {
	case <-s.wake:
	default:
		t.Fatal("producer still waiting after space became available")
	}
	ring.Write(make([]float32, 3))
	if n := s.Read(make([]float32, 6), false); n != 6 {
		t.Fatal(n)
	}
}

func TestTerminalPublicationIsNotCompletion(t *testing.T) {
	ring, err := buffer.New(8, 1)
	if err != nil {
		t.Fatal(err)
	}
	s := Stream{ring: ring}
	s.terminal.Store(true)
	ring.Write([]float32{1})
	if n := s.Read(make([]float32, 8), false); n != 1 || !s.Exhausting() || s.Drained() {
		t.Fatal(n)
	}
	s.finished.Store(true)
	if !s.Drained() {
		t.Fatal("missing completion")
	}
}
