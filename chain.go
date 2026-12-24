package velsonic

import "errors"

// ErrChain means a transition cannot be armed for these player states.
var ErrChain = errors.New("velsonic: invalid or expired handoff")

// A distinct, non-zero-sized identity for each pause prevents a late
// transition from unpausing a new seek or a manually paused player.
type pauseToken struct{ _ byte }
type handoff struct {
	player *Player
	token  *pauseToken
}

var consumed = &handoff{}

// Prepare starts an idle player paused, without a race to pause its first
// buffer. Wait for Status().Ready before relying on a seamless transition.
func (p *Player) Prepare() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return ErrStopped
	}
	if p.current.Load() != nil {
		return ErrChain
	}
	p.gate.Store(new(pauseToken))
	p.start(0, nil)
	return nil
}

// Chain replaces the one-shot successor for the current operation. A nil
// successor disarms it. The target must be paused on the same engine.
// On successful input drain (not presentation), resume the successor in
// the unused portion of this output block. Errors never trigger a handoff.
// Seeking either player, or controlling the target, invalidates the link.
func (p *Player) Chain(next *Player) error {
	if next == p || next != nil && next.engine != p.engine {
		return ErrChain
	}
	p.engine.links.Lock()
	defer p.engine.links.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.stopped {
		return ErrStopped
	}
	op := p.current.Load()
	if op == nil {
		return ErrChain
	}
	var link *handoff
	if next != nil {
		next.mu.Lock()
		defer next.mu.Unlock()
		target := next.current.Load()
		token := next.gate.Load()
		if target == nil || target.ended.Load() || token == nil || target.stream.Err() != nil {
			return ErrChain
		}
		link = &handoff{next, token}
	}
	old := op.next.Load()
	if old == consumed || !op.next.CompareAndSwap(old, link) {
		return ErrChain
	}
	return nil
}
