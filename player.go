package velsonic

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/YHQY-Dev/velsonic/internal/clock"
	"github.com/YHQY-Dev/velsonic/internal/mixer"
	"github.com/YHQY-Dev/velsonic/internal/worker"
)

// Player controls one borrowed cursor or one fixed gapless sequence.
// Methods are safe for concurrent use. Do not copy a Player or invoke its
// controls from a source method, interrupt, or release callback.
type Player struct {
	engine     *Engine
	cfg        worker.Config
	format     Format
	ramp       int
	fade       bool
	mu         sync.Mutex
	generation uint64
	stopped    bool
	failure    error
	current    atomic.Pointer[operation]
	mixing     atomic.Bool
	gate       atomic.Pointer[pauseToken]
	volume     atomic.Uint32
	position   atomic.Int64
	underruns  atomic.Uint64
	// Output thread only; survives operation changes until old audio is heard.
	timeline  clock.Timeline
	tail      int64
	mixedTick uint64
}

type operation struct {
	stream                *worker.Stream
	base, previous, first int64
	ended, starved        atomic.Bool
	reset                 atomic.Bool
	next                  atomic.Pointer[handoff]
	// Output thread only.
	activated bool
	offset    int64
	level     mixer.Level
}

func (p *Player) notify() {
	select {
	case p.cfg.Notify <- struct{}{}:
	default:
	}
}
func (p *Player) start(base int64, seek func() error) {
	p.generation++
	op := &operation{stream: p.cfg.Start(seek), base: base, previous: p.tail}
	op.reset.Store(true)
	p.current.Store(op)
	p.engine.resume()
	p.notify()
}

// Play starts asynchronous prebuffering or resumes a paused player. It does
// not rewind an ended or failed cursor; use an explicit seek for that.
func (p *Player) Play() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return ErrStopped
	}
	op := p.current.Load()
	if op == nil {
		p.start(0, nil)
	} else if p.gate.Load() != nil {
		op.reset.Store(true)
		p.gate.Store(nil)
		p.engine.resume()
		p.notify()
	}
	return nil
}

// Only control operations wait for a mix already in progress. The callback
// marks itself busy before loading current and never waits for a controller.
func (p *Player) quiesce() {
	for p.mixing.Load() {
		runtime.Gosched()
	}
}

// Pause prevents further submission. Already submitted audio still plays.
func (p *Player) Pause() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return ErrStopped
	}
	if p.current.Load() != nil && p.gate.Swap(new(pauseToken)) == nil {
		p.quiesce()
		p.notify()
	}
	return nil
}

// SeekFrame replaces the operation, preserving pause. The seek itself runs
// asynchronously after the previous worker is interrupted and joined.
// A nil return means accepted, not positioned. Failure never resumes reading
// at an uncertain position. A seek from Idle also starts playback.
func (p *Player) SeekFrame(frame int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return ErrStopped
	}
	s, ok := p.cfg.Sources[0].(Seeker)
	if !ok || len(p.cfg.Sources) != 1 {
		return ErrNotSeekable
	}
	if frame < 0 || (p.format.TotalFrames >= 0 && frame > p.format.TotalFrames) {
		return ErrFrame
	}
	p.detach()
	if p.gate.Load() != nil {
		p.gate.Store(new(pauseToken))
	}
	p.start(frame, func() error { return s.SeekFrame(frame) })
	return nil
}
func (p *Player) detach() {
	if old := p.current.Swap(nil); old != nil {
		p.quiesce()
		old.stream.Join()
	}
}

// SetVolume sets a nonnegative linear multiplier. Zero mutes without pausing.
func (p *Player) SetVolume(v float32) error {
	if v < 0 || math.IsInf(float64(v), 0) || math.IsNaN(float64(v)) {
		return ErrVolume
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return ErrStopped
	}
	p.volume.Store(math.Float32bits(v))
	return nil
}

// Stop permanently unregisters the player and joins all borrowed cursor I/O.
// It never resets the shared device or closes the application's sources.
func (p *Player) Stop() error { p.stop(nil); return nil }
func (p *Player) stop(cause error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return
	}
	p.stopped = true
	p.failure = cause
	p.generation++
	p.detach()
	p.cfg.Release()
	p.engine.remove(p)
	close(p.cfg.Notify)
}
