package worker

import (
	"context"
	"sync"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

// Each cursor has exactly one reader. The first read of track i starts one
// speculative block for i+1, never an unbounded chain of album reads.
type input struct {
	ctx    context.Context
	src    pcm.Source
	next   *input
	group  *sync.WaitGroup
	ready  chan struct{}
	prefix []float32
	err    error
}

func inputs(ctx context.Context, sources []pcm.Source, group *sync.WaitGroup) []pcm.Source {
	tracks := make([]pcm.Source, len(sources))
	var next *input
	for i := len(sources) - 1; i >= 0; i-- {
		next = &input{ctx: ctx, src: sources[i], next: next, group: group}
		tracks[i] = next
	}
	return tracks
}
func (s *input) Info() pcm.Format { return s.src.Info() }
func (s *input) warm() {
	s.ready = make(chan struct{})
	s.group.Add(1)
	go func() {
		defer s.group.Done()
		defer close(s.ready)
		buf := make([]float32, 256*s.Info().Channels)
		n, err := s.read(buf)
		s.prefix, s.err = buf[:n], err
	}()
}
func (s *input) read(p []float32) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return pcm.Read(s.ctx, s.src, p)
}
func (s *input) Read(p []float32) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	if s.ready != nil {
		<-s.ready
		s.ready = nil
	}
	if s.next != nil {
		s.next.warm()
		s.next = nil
	}
	if len(s.prefix) > 0 || s.err != nil {
		n := copy(p, s.prefix)
		s.prefix = s.prefix[n:]
		if len(s.prefix) > 0 {
			return n, nil
		}
		err := s.err
		s.err = nil
		s.prefix = nil
		return n, err
	}
	return s.read(p)
}
