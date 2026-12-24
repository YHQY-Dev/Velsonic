package velsonic

import (
	"errors"
	"math"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/YHQY-Dev/velsonic/internal/clock"
)

type roster struct{ players []*Player }

// Engine owns a single device timeline. Player registration uses immutable
// snapshots; the serial device callback never takes the control lock.
type Engine struct {
	device          Device
	format          Format
	limit           int
	active          atomic.Pointer[roster]
	mu              sync.Mutex
	links           sync.Mutex // serializes control operations involving two players
	closed          bool
	started         chan struct{}
	startErr        error
	done            chan struct{}
	shutdownRequest chan error
	err             error
	limiter         atomic.Pointer[limiterSettings]
	wake            chan struct{}
	// Output thread only.
	audioEnd             int64
	solo                 bool
	tick                 uint64
	envelope             float64
	submitted, presented int64
	scratch              []float32
}

// NewEngine takes ownership of a valid, unopened device and starts it.
// Validation failures leave it untouched. If Start fails, NewEngine closes it.
func NewEngine(d Device) (*Engine, error) {
	e, err := newEngine(d)
	if err != nil {
		return nil, err
	}
	e.start()
	if e.startErr != nil {
		return nil, e.startErr
	}
	return e, nil
}

// NewEngineAsync validates d synchronously, then starts it in the background.
// Players may prebuffer immediately so the first device callback can use PCM.
// A startup failure shuts down the engine and is reported by WaitStarted and Close.
func NewEngineAsync(d Device) (*Engine, error) {
	e, err := newEngine(d)
	if err != nil {
		return nil, err
	}
	go e.start()
	return e, nil
}

func newEngine(d Device) (*Engine, error) {
	if d == nil {
		return nil, ErrDevice
	}
	f, q := d.Format(), d.QueueFrames()
	if !f.Valid() || f.SampleRate > 768000 || f.Channels > 32 || q < 1 || q > maxFrames {
		return nil, ErrFormat
	}
	e := &Engine{
		device: d, format: f, limit: q, envelope: 1,
		scratch: make([]float32, q*f.Channels),
		wake:    make(chan struct{}, 1), started: make(chan struct{}), done: make(chan struct{}), shutdownRequest: make(chan error, 1),
	}
	e.active.Store(&roster{})
	return e, nil
}

func (e *Engine) start() {
	defer close(e.started)
	if d, ok := e.device.(interface {
		SetIdleMonitor(func() bool, <-chan struct{})
	}); ok {
		d.SetIdleMonitor(e.idle, e.wake)
	}
	if err := e.device.Start(e.output, e.fail); err != nil {
		// A concurrent Close must not hide a failed Start.
		e.finish(err)
		e.startErr = e.err
		return
	}
	go e.shutdown()
}

// WaitStarted waits for device startup, not the first presented frame.
// Later device failures are reported by Done and Close.
func (e *Engine) WaitStarted() error {
	<-e.started
	return e.startErr
}

// Driver failure and Close use the same mailbox. The first request wins,
// even when Close follows a failure before the shutdown goroutine runs.
func (e *Engine) request(err error) {
	select {
	case e.shutdownRequest <- err:
	default:
	}
}
func (e *Engine) fail(err error) {
	if err != nil {
		e.request(err)
	}
}

func (e *Engine) output(dst []float32, presented int64) error {
	ch := e.format.Channels
	frames := len(dst) / ch
	if len(dst)%ch != 0 || frames > e.limit || presented < e.presented || presented > e.submitted || e.submitted-presented > int64(e.limit-frames) {
		e.fail(ErrClock)
		return ErrClock
	}
	e.presented = presented
	clear(dst)
	e.tick++
	list := e.active.Load().players
	e.solo = len(list) == 1
	for _, p := range list {
		if p.mixedTick == e.tick {
			continue
		}
		link, at := p.mix(dst, e.submitted, presented, nil)
		// A successor may precede or follow its predecessor in the snapshot.
		// Walk iteratively, bounded even during concurrent queue edits.
		for remaining := len(list); link != nil && remaining > 0; remaining-- {
			start := int(at-e.submitted) * ch
			link, at = link.player.mix(dst[start:], at, presented, link.token)
		}
	}
	e.limitMix(dst)
	e.submitted += int64(frames)
	return nil
}

// idle runs on the output thread between callbacks. Keep the last actual
// PCM boundary even if a player was removed before its tail was heard.
func (e *Engine) idle() bool {
	if e.presented < e.audioEnd {
		return false
	}
	for _, p := range e.active.Load().players {
		op := p.current.Load()
		if op != nil && !op.ended.Load() && (p.gate.Load() == nil || !op.activated) {
			return false
		}
	}
	return true
}

func (e *Engine) resume() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

// Format returns the immutable logical output format, including the channel
// order required by NewPlayer. It does not change on endpoint replacement.
func (e *Engine) Format() Format { return e.format }

// NewPlayer borrows the current source cursor until Stop or Engine.Close.
// Position starts at zero relative to that cursor; seeks use absolute frames.
func (e *Engine) NewPlayer(src Source, opt Options) (*Player, error) {
	c, f, err := configure(src, opt, e.format)
	if err != nil {
		return nil, err
	}
	c.Notify = make(chan struct{}, 1)
	p := &Player{
		engine: e, cfg: c, format: f, ramp: opt.RampFrames, fade: opt.FadeIn,
		timeline: clock.New(e.limit, f.SampleRate, e.format.SampleRate),
	}
	if p.ramp == 0 {
		p.ramp = max(1, e.format.SampleRate/200)
	}
	p.volume.Store(math.Float32bits(1))
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return nil, ErrClosed
	}
	e.active.Store(&roster{append(slices.Clip(e.active.Load().players), p)})
	return p, nil
}
func (e *Engine) remove(p *Player) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	players := e.active.Load().players
	if i := slices.Index(players, p); i >= 0 {
		e.active.Store(&roster{slices.Delete(slices.Clone(players), i, i+1)})
	}
}

// Done closes after device shutdown and all cursor joins, including on failure.
func (e *Engine) Done() <-chan struct{} { return e.done }

// Close is idempotent and also reports terminal driver errors.
func (e *Engine) Close() error {
	e.request(nil)
	<-e.done
	return e.err
}

func (e *Engine) shutdown() {
	e.finish(<-e.shutdownRequest)
}

func (e *Engine) finish(cause error) {
	if cause != nil {
		cause = errors.Join(ErrDevice, cause)
	}
	e.mu.Lock()
	e.closed = true
	list := e.active.Swap(&roster{})
	e.mu.Unlock()
	if err := e.device.Close(); err != nil {
		cause = errors.Join(ErrDevice, cause, err)
	}
	e.err = cause
	for _, p := range list.players {
		p.stop(cause)
	}
	close(e.done)
}
