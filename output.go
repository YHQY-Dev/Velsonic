package velsonic

import "math"

// mix runs only on the device thread. The presentation ledger outlives a
// seek: old spans contain numbers, never pointers to retired operations.
func (p *Player) mix(dst []float32, submitted, presented int64, token *pauseToken) (*handoff, int64) {
	p.mixing.Store(true)
	defer p.mixing.Store(false)
	op := p.current.Load()
	if token != nil {
		if op == nil || op.ended.Load() || op.stream.Err() != nil || p.mixedTick == p.engine.tick || !p.gate.CompareAndSwap(token, nil) {
			return nil, 0
		}
		// Empty successors also own a boundary: don't announce them as
		// ended while their predecessor's final frame is still queued.
		op.previous = max(op.previous, submitted)
		op.reset.Store(true)
		p.notify()
	}
	pos := p.timeline.Advance(presented, p.position.Load())
	if op == nil || op.ended.Load() {
		p.position.Store(pos)
		return nil, 0
	}
	s := op.stream
	if !op.activated && presented >= op.previous && s.Positioned() {
		// A large tick can already have advanced into the new operation.
		if op.offset == 0 || presented <= op.first {
			pos = op.base
		}
		op.activated = true
	}
	p.position.Store(pos)
	paused := p.gate.Load() != nil
	if !paused {
		p.mixedTick = p.engine.tick
	}
	if len(dst) > 0 && !paused && s.Ready() {
		recovering := op.starved.Load()
		volume := math.Float32frombits(p.volume.Load())
		direct := p.engine.solo && volume == 1 && (op.level.Unity() || op.reset.Load() || recovering) && !p.fade
		tmp := p.engine.scratch[:len(dst)]
		if direct {
			tmp = dst
		}
		n := s.Read(tmp, recovering)
		ch := p.cfg.Channels
		if n > 0 {
			if op.offset == 0 {
				op.first = submitted
			}
			p.timeline.Submit(submitted, op.base, op.offset, s.Fetched(), n)
			op.offset += int64(n)
			p.tail = submitted + int64(n)
			p.engine.audioEnd = max(p.engine.audioEnd, p.tail)
			if op.reset.Swap(false) || recovering {
				initial := volume
				if p.fade {
					initial = 0
				}
				op.level.Reset(initial)
			}
			if !direct {
				op.level.Add(dst, tmp[:n*ch], ch, volume, p.ramp)
			}
		}
		starving := n < len(dst)/ch && !s.Exhausting()
		if starving != recovering {
			if starving {
				p.underruns.Add(1)
			}
			op.starved.Store(starving)
			p.notify()
		}
	}
	if !s.Drained() || paused && op.offset == 0 && s.Err() == nil {
		return nil, 0
	}
	var link *handoff
	if !paused && s.Err() == nil && op.next.Load() != consumed {
		link = op.next.Swap(consumed)
	}
	if p.timeline.Empty() && presented >= op.previous {
		// A seek to EOF may finish between the position check and this tick.
		if op.offset == 0 && s.Positioned() {
			p.position.Store(op.base)
		}
		op.next.Store(consumed)
		op.ended.Store(true)
		p.notify()
	}
	return link, max(submitted, p.tail)
}
