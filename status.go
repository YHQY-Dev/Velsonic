package velsonic

import "errors"

type State uint8

const (
	Idle State = iota
	Seeking
	Buffering
	Playing
	Paused
	Starved
	Ended
	Failed
	Stopped
)

// Status belongs to one generation of one player. Only Ended is natural
// completion. Position is in input frames, cumulative across gapless tracks.
type Status struct {
	State      State
	Generation uint64
	Position   int64
	Underruns  uint64
	Ready      bool
	InputDone  bool // Worker exited; buffered or submitted frames may remain.
	Err        error
}

// Changes coalesces state notifications. Read Status after each wake; slow
// observers cannot stall the output callback. Stop closes the channel.
func (p *Player) Changes() <-chan struct{} { return p.cfg.Notify }
func (p *Player) Status() Status {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := Status{Generation: p.generation, Underruns: p.underruns.Load()}
	op := p.current.Load()
	switch {
	case p.stopped:
		st.State = Stopped
		if p.failure != nil {
			st.State = Failed
			st.Err = p.failure
		}
	case op == nil:
		st.State = Idle
	default:
		s := op.stream
		// Read the final publication first: Ended implies that the worker
		// has finished and its error and readiness are both visible.
		ended := op.ended.Load()
		st.InputDone = s.Finished()
		st.Ready = s.Ready() || st.InputDone
		switch {
		case ended:
			st.State = Ended
			if err := s.Err(); err != nil {
				category := ErrSource
				if !s.Positioned() {
					category = ErrSeek
				}
				st.State = Failed
				st.Err = errors.Join(category, err)
			}
		case !s.Positioned():
			st.State = Seeking
		case p.paused.Load():
			st.State = Paused
		case !st.Ready:
			st.State = Buffering
		case op.starved.Load():
			st.State = Starved
		default:
			st.State = Playing
		}
	}
	st.Position = p.position.Load()
	return st
}
