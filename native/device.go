// Package native provides stereo float32 output via ALSA on Linux and
// Audio Queue Services on macOS. It is independent of the Windows backend.
package native

import (
	"errors"
	"sync"
	"time"

	v "github.com/YHQY-Dev/velsonic"
)

var (
	ErrClock   = errors.New("native: inconsistent presentation clock")
	ErrStalled = errors.New("native: no device progress for three seconds")
)

type output = func([]float32, int64) error

// stream is owned by a single pump. poll reports the absolute presentation
// position and writable frames. write may accept just a prefix on Linux.
type stream interface {
	poll(sent int64) (heard int64, space int, err error)
	write([]float32) (int, error)
	close() error
}

// Device has a single lifetime. NewEngine acquires the endpoint in Start.
type Device struct {
	rate            int
	acquire         func() (stream, error)
	mu              sync.Mutex
	started, closed bool
	stop, done      chan struct{}
	closeErr        error
}

var _ v.Device = (*Device)(nil)

func newDevice(rate int, open func() (stream, error)) (*Device, error) {
	if rate < 8000 || rate > 192000 {
		return nil, v.ErrFormat
	}
	return &Device{rate: rate, acquire: open, stop: make(chan struct{}), done: make(chan struct{})}, nil
}
func (d *Device) Format() v.Format {
	return v.Format{SampleRate: d.rate, Channels: 2, Layout: "FL FR", TotalFrames: -1}
}
func (d *Device) QueueFrames() int { return d.rate / 4 }
func (d *Device) Start(out output, fail func(error)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.started || out == nil || fail == nil || d.acquire == nil {
		return v.ErrDevice
	}
	s, err := d.acquire()
	if err != nil {
		return err
	}
	d.started = true
	go func() {
		defer close(d.done)
		err := d.run(s, out)
		if err != nil {
			fail(err)
		}
		d.closeErr = s.close()
	}()
	return nil
}
func (d *Device) Close() error {
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		if d.started {
			close(d.stop)
		} else if d.done != nil {
			close(d.done)
		}
	}
	done := d.done
	d.mu.Unlock()
	if done != nil {
		<-done
	}
	return d.closeErr
}

func (d *Device) run(s stream, out output) error {
	buf := make([]float32, 2*(d.rate/100))
	var pending []float32
	var sent, heard int64
	tick := time.NewTicker(time.Millisecond)
	defer tick.Stop()
	progress := time.Now()
	for {
		select {
		case <-d.stop:
			return nil
		default:
		}
		at, space, err := s.poll(sent)
		if err != nil {
			return err
		}
		if at < heard || at > sent || space < 0 {
			return ErrClock
		}
		advanced := at != heard
		heard = at
		// Never pull again until every sample from the previous block was
		// accepted. The engine counts that block even across short native writes.
		if len(pending) == 0 && space > 0 && sent-heard+int64(len(buf)/2) <= int64(d.QueueFrames()) {
			if err := out(buf, heard); err != nil {
				return err
			}
			pending = buf
		} else if advanced {
			if err := out(nil, heard); err != nil {
				return err
			}
		}
		if len(pending) > 0 && space > 0 {
			n := min(space, len(pending)/2)
			wrote, err := s.write(pending[:2*n])
			if err != nil {
				return err
			}
			if wrote < 0 || wrote > n {
				return ErrClock
			}
			if wrote > 0 {
				sent += int64(wrote)
				pending = pending[2*wrote:]
				progress = time.Now()
				continue
			}
		}
		if advanced {
			progress = time.Now()
		} else if time.Since(progress) > 3*time.Second {
			return ErrStalled
		}
		select {
		case <-d.stop:
			return nil
		case <-tick.C:
		}
	}
}
