package worker

import (
	"testing"

	"github.com/YHQY-Dev/velsonic/internal/buffer"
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

func TestBatchedRefill(t *testing.T) {
	ring, err := buffer.New(12000, 2)
	if err != nil {
		t.Fatal(err)
	}
	s := Stream{ring: ring, wake: make(chan struct{}, 1), cfg: Config{Capacity: 12000}, refill: 2400}
	ring.Write(make([]float32, 24000))
	var block [960]float32
	for i := 1; i <= 5; i++ {
		if s.Read(block[:], false) != 480 || (len(s.wake) == 1) != (i == 5) {
			t.Fatal(i, len(s.wake))
		}
	}
	<-s.wake
	// If a refill races the consumer, a larger pull must wake it again.
	ring.Write(block[:])
	if s.Read(block[:], false) != 480 || len(s.wake) != 1 {
		t.Fatal("lost refill")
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
