// Package worker owns cursor I/O, lookahead, filtering and bounded buffering.
package worker

import (
	"context"
	"io"
	"sync"
	"sync/atomic"

	"github.com/YHQY-Dev/velsonic/internal/buffer"
	"github.com/YHQY-Dev/velsonic/internal/dsp"
	"github.com/YHQY-Dev/velsonic/internal/pcm"
	"github.com/YHQY-Dev/velsonic/internal/render"
	"github.com/YHQY-Dev/velsonic/internal/resample"
)

type Config struct {
	Quality                             resample.Quality
	ring                                *buffer.Ring
	EQ                                  dsp.Plan
	Sources                             []pcm.Source
	Rate, Channels, Capacity, Prebuffer int
	Matrix                              [][]float64
	Gain                                float64
	Interrupt                           func() func()
	Notify                              chan struct{}
}

// Release drops the player's retained storage after its final join.
func (cfg *Config) Release() {
	cfg.Sources, cfg.Interrupt, cfg.ring = nil, nil, nil
}

type Stream struct {
	ring                        *buffer.Ring
	cfg                         Config
	wake, done                  chan struct{}
	refill                      int // free frames required to wake a parked producer
	cancel                      context.CancelFunc
	once                        sync.Once
	release                     func()
	positioned, ready, finished atomic.Bool
	terminal                    atomic.Bool // terminal read known, before final samples become visible
	fetched                     atomic.Int64
	err                         error // published by finished
}

// Start reuses only the sample storage. The previous stream must already
// be detached from the device and joined; DSP state is always per operation.
func (cfg *Config) Start(seek func() error) *Stream {
	ctx, cancel := context.WithCancel(context.Background())
	if cfg.ring == nil {
		ring, err := buffer.New(cfg.Capacity, cfg.Channels)
		if err != nil {
			panic(err)
		} // dimensions validated at construction
		cfg.ring = ring
	} else {
		cfg.ring.Reset()
	}
	s := &Stream{ring: cfg.ring, cfg: *cfg, cancel: cancel, wake: make(chan struct{}, 1), done: make(chan struct{})}
	// Amortize scheduling across device periods, but never withhold a
	// refill below the recovery waterline. Tiny rings wake on every read.
	s.refill = max(1, min(cfg.Capacity/4, cfg.Rate/20, cfg.Capacity-cfg.Prebuffer))
	s.positioned.Store(seek == nil)
	go s.run(ctx, seek)
	return s
}
func signal(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}
func (s *Stream) interrupt() {
	s.once.Do(func() {
		if s.cfg.Interrupt != nil {
			s.release = s.cfg.Interrupt()
		}
	})
}

// Join is called once by the control thread, never by the audio callback.
func (s *Stream) Join() {
	s.cancel()
	select {
	case <-s.done:
	default:
		s.interrupt()
		<-s.done
	}
	if s.release != nil {
		s.release()
	}
}
func (s *Stream) run(ctx context.Context, seek func() error) {
	defer close(s.done)
	defer s.cancel()
	var group sync.WaitGroup
	if seek != nil && ctx.Err() == nil {
		s.err = seek()
	}
	if s.err == nil && ctx.Err() == nil {
		if seek != nil {
			s.positioned.Store(true)
			signal(s.cfg.Notify)
		}
		s.err = s.pump(ctx, &group)
	}
	if s.err != nil && len(s.cfg.Sources) > 1 {
		s.interrupt()
	}
	group.Wait()
	s.finished.Store(true)
	signal(s.cfg.Notify)
}
func (s *Stream) pump(ctx context.Context, group *sync.WaitGroup) error {
	c := s.cfg
	out, err := render.New(inputs(ctx, c.Sources, group), c.Rate, c.Matrix, c.Gain, c.Quality)
	if err != nil {
		return err
	}
	eq := c.EQ.New(c.Channels)
	buf := make([]float32, min(256, c.Capacity)*c.Channels)
	for ctx.Err() == nil {
		room := s.ring.Writable()
		if room == 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-s.wake:
			}
			continue
		}
		n, err := out.ReadBlock(buf[:min(len(buf), room*c.Channels)])
		if err != nil {
			s.terminal.Store(true)
		}
		if n > 0 {
			s.fetched.Store(out.InputFrames())
			eq.Process(buf[:n])
			s.ring.Write(buf[:n])
			if !s.ready.Load() && c.Capacity-s.ring.Writable() >= c.Prebuffer {
				s.ready.Store(true)
				signal(c.Notify)
			}
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}
func (s *Stream) Positioned() bool { return s.positioned.Load() }
func (s *Stream) Ready() bool      { return s.ready.Load() || s.Finished() }
func (s *Stream) Finished() bool   { return s.finished.Load() }
func (s *Stream) Err() error {
	if s.Finished() {
		return s.err
	}
	return nil
}
func (s *Stream) Fetched() int64 { return s.fetched.Load() }

// Exhausting suppresses false underruns during publication of a short tail.
// Only Drained may be used to publish completion.
func (s *Stream) Exhausting() bool { return s.terminal.Load() || s.Finished() }

// Drained and Read are consumer-only. Observe completion before inspecting
// occupancy, so the last publication cannot race an empty observation.
func (s *Stream) Drained() bool { return s.Finished() && s.ring.Readable() == 0 }
func (s *Stream) Read(dst []float32, rebuffer bool) int {
	if rebuffer && !s.Finished() && s.ring.Readable() < s.cfg.Prebuffer {
		return 0
	}
	n := s.ring.Read(dst)
	if n > 0 && !s.Exhausting() && (s.refill <= 1 || s.cfg.Capacity-s.ring.Readable() >= s.refill) {
		signal(s.wake)
	}
	return n
}
