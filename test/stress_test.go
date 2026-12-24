package velsonic_test

import (
	"runtime"
	"sync"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
	"github.com/YHQY-Dev/velsonic/manual"
)

// The cursor deliberately has no lock: racing Read and SeekFrame is a bug.
type continuous struct{ pos int64 }

func (*continuous) Info() v.Format            { return stereo }
func (s *continuous) SeekFrame(n int64) error { s.pos = n; return nil }
func (s *continuous) Read(b []float32) (int, error) {
	for i := range b {
		b[i] = float32(s.pos % 17)
		s.pos++
	}
	return len(b), nil
}

func TestControlDuringOutput(t *testing.T) {
	d := &monitored{Device: manual.New(stereo, 64)}
	e, err := v.NewEngine(d)
	check(t, err)
	defer e.Close()
	p := play(t, e, &continuous{}, v.Options{BufferFrames: 47, PrebufferFrames: 8})
	ready(t, p)
	done := make(chan struct{})
	exit := make(chan struct{})
	go func() {
		defer close(exit)
		var buf [64]float32
		for {
			select {
			case <-done:
				return
			default:
			}
			if err := d.Pull(buf[:]); err != nil {
				t.Error(err)
				return
			}
			if err := d.Advance(32); err != nil {
				t.Error(err)
				return
			}
			d.idle()
			runtime.Gosched()
		}
	}()
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for n := 0; n < 100; n++ {
				switch id {
				case 0:
					if err := p.SeekFrame(int64(n)); err != nil {
						t.Error(err)
					}
				case 1:
					p.Pause()
					p.SetVolume(float32(n % 3))
					p.Play()
					p.Status()
				case 2:
					q, err := e.NewPlayer(&continuous{}, v.Options{BufferFrames: 31})
					if err != nil {
						t.Error(err)
						return
					}
					q.Play()
					runtime.Gosched()
					q.Stop()
				}
			}
		}(i)
	}
	wg.Wait()
	check(t, p.Stop())
	close(done)
	await(t, exit)
	if p.Status().State != v.Stopped {
		t.Fatal(p.Status())
	}
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := e.Close(); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
}

func TestSmallRingLongStream(t *testing.T) {
	const frames = 50003
	samples := make([]float32, frames*2)
	for i := range samples {
		samples[i] = float32(i + 1)
	}
	e, d := engine(t, stereo, 37)
	p := play(t, e, &track{samples: samples}, v.Options{BufferFrames: 31, PrebufferFrames: 13})
	ready(t, p)
	deadline := time.Now().Add(5 * time.Second)
	var buf [34]float32
	index := 0
	for p.Status().State != v.Ended {
		if time.Now().After(deadline) {
			t.Fatal("stalled", index, p.Status())
		}
		check(t, d.Pull(buf[:]))
		check(t, d.Advance(17))
		for _, x := range buf {
			if x != 0 {
				if index >= len(samples) || x != samples[index] {
					t.Fatal("out of order", index, x)
				}
				index++
			}
		}
		if p.Status().Position != int64(index/2) {
			t.Fatal(index, p.Status())
		}
		runtime.Gosched()
	}
	if index != len(samples) {
		t.Fatal("short stream", index)
	}
}

func TestMixAllocations(t *testing.T) {
	e, d := engine(t, stereo, 128)
	// Preload the entire run so no decoder work or starvation is measured.
	const blocks = 1001
	for i := 0; i < 4; i++ {
		loaded(t, play(t, e, &track{samples: make([]float32, blocks*256)}, v.Options{BufferFrames: blocks*128 + 1}))
	}
	var dst [256]float32
	allocs := testing.AllocsPerRun(blocks-1, func() {
		if d.Pull(dst[:]) != nil || d.Advance(128) != nil {
			panic("bad timeline")
		}
	})
	if allocs != 0 {
		t.Fatalf("%v allocations per mix", allocs)
	}
}

func BenchmarkMixFourStereo128(b *testing.B) { benchmarkMix(b, 4) }
func BenchmarkMixSoloStereo128(b *testing.B) { benchmarkMix(b, 1) }

func benchmarkMix(b *testing.B, voices int) {
	e, d := engine(b, stereo, 128)
	const blocks = 1024
	data := make([]float32, blocks*256)
	for i := range data {
		data[i] = .2
	}
	players := make([]*v.Player, voices)
	var dst [256]float32
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		if n%blocks == 0 {
			b.StopTimer()
			for i, p := range players {
				if p != nil {
					p.Stop()
				}
				players[i] = play(b, e, &track{samples: data}, v.Options{BufferFrames: blocks*128 + 1})
				loaded(b, players[i])
			}
			b.StartTimer()
		}
		if d.Pull(dst[:]) != nil || d.Advance(128) != nil || dst[0] != .2*float32(voices) {
			b.Fatal("missing mix")
		}
	}
}
