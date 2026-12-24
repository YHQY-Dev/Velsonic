package buffer

import (
	"math"
	"math/rand"
	"runtime"
	"slices"
	"testing"
)

func newRing(t testing.TB, frames, channels int) *Ring {
	t.Helper()
	r, err := New(frames, channels)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestInvalidDimensions(t *testing.T) {
	for _, d := range [][2]int{{0, 1}, {1, 0}, {-1, 2}, {2, -1}, {math.MaxInt, 2}, {2, math.MaxInt}, {math.MaxInt/4 + 1, 1}} {
		if r, err := New(d[0], d[1]); err == nil || r != nil {
			t.Fatalf("accepted %v", d)
		}
	}
}

func TestCompleteFramesOnly(t *testing.T) {
	r := newRing(t, 3, 2)
	if r.Write([]float32{1}) != 0 || r.Readable() != 0 {
		t.Fatal("accepted a partial frame")
	}
	src := []float32{1, 2, 3, 4, 5, 6, 7}
	if r.Write(src) != 3 || r.Writable() != 0 || r.Write(src) != 0 {
		t.Fatal("full ring accepted more data")
	}
	src[0] = 99
	dst := []float32{-1, -1, -1, -1, -1}
	if r.Read(dst[:1]) != 0 || r.Read(dst) != 2 || !slices.Equal(dst, []float32{1, 2, 3, 4, -1}) {
		t.Fatal(dst)
	}
	if r.Write([]float32{7, 8, 9}) != 1 || r.Readable() != 2 {
		t.Fatal("partial suffix changed occupancy")
	}
	if r.Read(dst) != 2 || r.Read(dst) != 0 || !slices.Equal(dst, []float32{5, 6, 7, 8, -1}) {
		t.Fatal(dst)
	}
}

// Compare both sides of every wrap against a simple sample FIFO.
func TestRingAgainstFIFO(t *testing.T) {
	for _, capacity := range []int{1, 2, 3, 7, 16, 127} {
		for _, ch := range []int{1, 2, 6} {
			r := newRing(t, capacity, ch)
			rng := rand.New(rand.NewSource(42))
			var fifo []float32
			buf := make([]float32, (capacity+2)*ch)
			for step := 0; step < 2000; step++ {
				p := buf[:rng.Intn(len(buf)+1)]
				if rng.Intn(2) == 0 {
					for i := range p {
						p[i] = float32(step*1024 + i)
					}
					want := min(len(p)/ch, capacity-len(fifo)/ch)
					if n := r.Write(p); n != want {
						t.Fatalf("write: got %d want %d", n, want)
					}
					fifo = append(fifo, p[:want*ch]...)
				} else {
					for i := range p {
						p[i] = -1
					}
					want := min(len(p)/ch, len(fifo)/ch)
					if n := r.Read(p); n != want || !slices.Equal(p[:want*ch], fifo[:want*ch]) {
						t.Fatalf("capacity=%d channels=%d step=%d: read %d, want %d", capacity, ch, step, n, want)
					}
					for _, v := range p[want*ch:] {
						if v != -1 {
							t.Fatal("read changed unused suffix")
						}
					}
					fifo = fifo[want*ch:]
				}
				if r.Readable() != len(fifo)/ch || r.Writable() != capacity-len(fifo)/ch {
					t.Fatal("occupancy mismatch", capacity, ch, step)
				}
			}
		}
	}
}

// A producer and consumer use different chunk sizes and wrap independently.
func TestConcurrentTransfer(t *testing.T) {
	const frames, channels = 250003, 6
	r := newRing(t, 113, channels)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		var buf [71 * channels]float32
		for pos := 0; pos < frames; {
			select {
			case <-stop:
				return
			default:
			}
			n := min(71, frames-pos, r.Writable())
			if n == 0 {
				runtime.Gosched()
				continue
			}
			for i := range buf[:n*channels] {
				buf[i] = float32(pos*channels + i)
			}
			if written := r.Write(buf[:n*channels]); written != n {
				t.Errorf("writable space shrank: %d < %d", written, n)
				return
			}
			pos += n
		}
	}()
	defer func() { close(stop); <-done }()
	var dst [43 * channels]float32
	for pos := 0; pos < frames; {
		available := r.Readable()
		n := r.Read(dst[:])
		if n < min(available, 43) || n > frames-pos {
			t.Fatal("invalid read", n, available, pos)
		}
		if n == 0 {
			select {
			case <-done:
				if r.Readable() == 0 {
					t.Fatal("producer ended early", pos)
				}
			default:
				runtime.Gosched()
			}
			continue
		}
		for i, v := range dst[:n*channels] {
			if v != float32(pos*channels+i) {
				t.Fatalf("sample %d: got %v", pos*channels+i, v)
			}
		}
		pos += n
	}
	<-done
	if r.Readable() != 0 || r.Writable() != 113 {
		t.Fatal("not drained")
	}
}

func TestNoTransferAllocations(t *testing.T) {
	r := newRing(t, 513, 2)
	var buf [512 * 2]float32
	if allocs := testing.AllocsPerRun(1000, func() { r.Write(buf[:]); r.Read(buf[:]) }); allocs != 0 {
		t.Fatalf("%v allocations per transfer", allocs)
	}
}
