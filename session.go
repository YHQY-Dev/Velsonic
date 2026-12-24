package velsonic

import (
	"context"
	"io"
	"sync"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

// Sink accepts complete frames in the source format on a worker, not a device
// callback. Write consumes the buffer before returning. Drain waits for actual
// presentation. Both must unblock on cancellation. Reset discards queued PCM
// and processing history before a seek or release.
type Sink interface {
	Write(context.Context, []float32) error
	Drain(context.Context) error
	Reset() error
}

// Result belongs to one source instance and operation. Only nil Err means
// natural completion. A consumer must ignore results from superseded runs.
type Result struct {
	Session    *Session
	Generation uint64
	Err        error
}

// Session borrows a source and a matching sink until Stop returns.
type Session struct {
	src        Source
	format     Format
	sink       Sink
	interrupt  Interrupt
	mu         sync.Mutex
	generation uint64
	cancel     context.CancelFunc
	done       chan struct{}
	stopped    bool
}

// Interrupt wakes in-flight reads and seeks and keeps new ones unblocked
// until the returned release function is called after worker exit. This
// closes the race between checking cancellation and entering a blocking read.
type Interrupt func() (release func())

// Start streams at the current cursor. Only bounded nonblocking sources may
// omit interrupt. The application owns the input and its cancellation latch.
func Start(src Source, sink Sink, interrupt Interrupt) (*Session, <-chan Result, error) {
	if src == nil || sink == nil {
		return nil, nil, ErrFormat
	}
	f := src.Info()
	if !f.Valid() || f.Channels > 32 {
		return nil, nil, ErrFormat
	}
	s := &Session{src: src, format: f, sink: sink, interrupt: interrupt}
	return s, s.run(nil), nil
}

func (s *Session) run(position func() error) <-chan Result {
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.generation++
	result := Result{Session: s, Generation: s.generation}
	out := make(chan Result, 1)
	s.done = make(chan struct{})
	go func() {
		defer close(s.done)
		defer close(out)
		defer cancel()
		if position != nil {
			result.Err = position()
		}
		if result.Err == nil {
			result.Err = s.stream(ctx)
		}
		if ctx.Err() != nil {
			result.Err = ctx.Err()
		}
		out <- result
	}()
	return out
}

// Current rejects queued results from before a seek or stop.
func (s *Session) Current(r Result) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.stopped && r.Session == s && r.Generation == s.generation
}

func (s *Session) halt() error {
	s.cancel()
	select {
	case <-s.done:
	default:
		if s.interrupt != nil {
			if release := s.interrupt(); release != nil {
				defer release()
			}
		}
		<-s.done
	}
	return s.sink.Reset()
}

// SeekFrame rejects invalid requests before disturbing playback. Positioning is
// asynchronous: a decoder failure terminates the new run, never resumes at
// an uncertain cursor. A subsequent explicit seek may recover it.
func (s *Session) SeekFrame(frame int64) (<-chan Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return nil, ErrStopped
	}
	d, ok := s.src.(Seeker)
	if !ok {
		return nil, ErrNotSeekable
	}
	if frame < 0 || (s.format.TotalFrames >= 0 && frame > s.format.TotalFrames) {
		return nil, ErrFrame
	}
	if err := s.halt(); err != nil {
		s.stopped = true
		return nil, err
	}
	return s.run(func() error { return d.SeekFrame(frame) }), nil
}

// Stop waits until neither source nor sink is in use. It never closes them.
func (s *Session) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return nil
	}
	s.stopped = true
	return s.halt()
}

func (s *Session) stream(ctx context.Context) error {
	ch := s.format.Channels
	buf := make([]float32, 256*ch)
	tail := 0
	for ctx.Err() == nil {
		n, err := pcm.Read(ctx, s.src, buf[tail:])
		if ctx.Err() != nil {
			return ctx.Err()
		}
		used := tail + n
		end := used - used%ch
		if end > 0 {
			if e := s.sink.Write(ctx, buf[:end]); e != nil {
				return e
			}
		}
		tail = copy(buf, buf[end:used])
		if err == io.EOF {
			if tail != 0 {
				return io.ErrUnexpectedEOF
			}
			return s.sink.Drain(ctx)
		}
		if err != nil {
			return err
		}
	}
	return ctx.Err()
}
