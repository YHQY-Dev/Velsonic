//go:build windows && (amd64 || arm64)

package wasapi

import (
	"syscall"
	"time"

	v "github.com/YHQY-Dev/velsonic"
)

// Each client has its own apartment. A replacement can negotiate while the
// previous thread continues rendering. Only the owner of the grant touches q.
type session struct {
	info    Info
	grant   chan bool
	started chan error
	stop    chan struct{}
	done    chan error
}

func (d *Device) prepare(id string, q *queue, out outputFunc) (*session, error) {
	a := &session{grant: make(chan bool), started: make(chan error, 1), stop: make(chan struct{}), done: make(chan error, 1)}
	ready := make(chan error, 1)
	go func() {
		prepared := false
		err := apartment(func(enum *object) error {
			s, err := d.connect(enum, id)
			if err != nil {
				return err
			}
			defer s.close()
			a.info = Info{ID: s.id, Default: id == "", BufferFrames: int(s.frames), PeriodFrames: int(s.period), Latency: s.latency, Exclusive: d.exclusive, Encoding: d.options.Encoding}
			prepared = true
			ready <- nil
			if !<-a.grant {
				return nil
			}
			h := mmcss()
			if h != 0 {
				defer leaveTask.Call(h)
			}
			a.info.MMCSS = h != 0
			q.restart()
			// With an active player or retained PCM there is no leading
			// idle silence to remove. Keep the normal cold-start reserve.
			if s.startup.depth != 0 && (q.sent < q.end || !d.idle()) {
				s.startup.left = 0
			}
			err = s.write(q, out)
			if err == nil {
				err = s.start()
			}
			a.started <- err
			if err != nil {
				return err
			}
			return s.renderLoop(q, out, d, a.stop)
		})
		if !prepared {
			ready <- err
		}
		a.done <- err
	}()
	if err := <-ready; err != nil {
		return nil, err
	}
	return a, nil
}
func (a *session) finish() error { close(a.stop); return <-a.done }
func (a *session) discard() {
	a.grant <- false
	<-a.done
}

func (a *session) begin(stop <-chan struct{}) error {
	// Close may have arrived during negotiation or the previous client's
	// final clock read. Never prime an already cancelled replacement.
	select {
	case <-stop:
		a.discard()
		return v.ErrClosed
	default:
	}
	a.grant <- true
	err := <-a.started
	if err != nil {
		<-a.done
	}
	return err
}
func (s *stream) renderLoop(q *queue, out outputFunc, d *Device, stop <-chan struct{}) error {
	rate := d.wave.rate
	last := time.Now()
	var since time.Time
	probe := false
	for {
		select {
		case <-stop:
			// Freeze before taking the final clock sample for the handoff.
			hr, _, _ := syscall.SyscallN(s.client.fn(11), s.client.addr())
			if int32(hr) >= 0 {
				s.running = false
				_ = s.update(q, rate)
			}
			return nil
		default:
		}
		wait := uint32(50)
		if probe {
			wait = s.startup.probeMS
		}
		event, err := syscall.WaitForSingleObject(s.event, wait)
		if err != nil {
			return err
		}
		if time.Since(last) > time.Second {
			return errStalled
		}
		if event == syscall.WAIT_TIMEOUT && !probe {
			continue
		}
		before := q.heard
		if err := s.update(q, rate); err != nil {
			return err
		}
		if q.heard > before {
			last = time.Now()
		}
		if event == syscall.WAIT_TIMEOUT {
			// One extra clock observation per startup event, never a
			// predicted position or a second write to the native buffer.
			probe = false
			if q.heard > before {
				if err := out(nil, q.heard); err != nil {
					return rejected{err}
				}
			}
			continue
		}
		if s.startup.depth != 0 && (s.padding == 0 || s.startup.left > 0 || !since.IsZero()) {
			activated := false
			select {
			case <-d.wake:
				activated = true
			default:
			}
			s.startup.event(s.padding, activated, !since.IsZero() && d.idle())
		}
		probe = s.startup.left > 0
		if err := s.write(q, out); err != nil {
			return err
		}
		if d.idle == nil || !d.idle() {
			since = time.Time{}
			continue
		}
		probe = false
		if since.IsZero() {
			since = time.Now()
			continue
		}
		if time.Since(since) < 250*time.Millisecond {
			continue
		}
		if err := s.park(q, out, d, stop); err != nil {
			return err
		}
		if !s.running {
			return nil
		}
		s.startup.quiet = false
		last, since = time.Now(), time.Time{}
	}
}
