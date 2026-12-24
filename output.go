package velsonic

import "math"

// mix runs only on the device thread. The presentation ledger outlives a
// seek: old spans contain numbers, never pointers to retired operations.
func (p *Player) mix(dst, tmp []float32, submitted, presented int64) {
	p.mixing.Store(true)
	defer p.mixing.Store(false)
	op := p.current.Load()
	pos := p.timeline.Advance(presented, p.position.Load())
	if op == nil || op.ended.Load() {
		p.position.Store(pos)
		return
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
	if len(dst) > 0 && !p.paused.Load() && s.Ready() {
		recovering := op.starved.Load()
		n := s.Read(tmp, recovering)
		ch := p.cfg.Channels
		if n > 0 {
			if op.offset == 0 {
				op.first = submitted
			}
			p.timeline.Submit(submitted, op.base, op.offset, op.base+s.Fetched(), n)
			op.offset += int64(n)
			p.tail = submitted + int64(n)
			volume := math.Float32frombits(p.volume.Load())
			if op.reset.Swap(false) || recovering {
				initial := volume
				if p.fade {
					initial = 0
				}
				op.level.Reset(initial)
			}
			op.level.Add(dst, tmp[:n*ch], ch, volume, p.ramp)
		}
		starving := n < len(dst)/ch && !s.Drained()
		if starving != recovering {
			if starving {
				p.underruns.Add(1)
			}
			op.starved.Store(starving)
			p.notify()
		}
	}
	if s.Drained() && p.timeline.Empty() {
		// A seek to EOF may finish between the position check and this tick.
		if op.offset == 0 && s.Positioned() {
			p.position.Store(op.base)
		}
		op.ended.Store(true)
		p.notify()
	}
}
