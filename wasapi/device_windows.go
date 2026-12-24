//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"

	v "github.com/YHQY-Dev/velsonic"
)

// Info describes the current native stream. Latency is the driver's reported
// maximum stream latency, not a correction to subtract from the audio clock.
type Info struct {
	ID           string
	Default      bool // following the multimedia default
	BufferFrames int
	PeriodFrames int // negotiated low-latency period, zero for other modes
	Latency      time.Duration
	MMCSS        bool
	Exclusive    bool
	Encoding     Encoding
}

type request struct {
	id    string
	reply chan error
}

// Device implements velsonic.Device. Use Open, then velsonic.NewEngine.
type Device struct {
	wave            wave
	exclusive       bool
	lowLatency      bool
	idle            func() bool
	wake            <-chan struct{}
	options         ExclusiveOptions
	format          v.Format
	id              string
	current         atomic.Pointer[Info]
	mu              sync.Mutex
	started, closed bool
	stop, done      chan struct{}
	switches        chan request
}

var _ v.Device = (*Device)(nil)

// Open probes a render endpoint without retaining COM resources. An empty
// ID follows the Windows multimedia default; an explicit ID stays pinned.
func Open(id string) (*Device, error) {
	var w wave
	err := probeApartment(func(enum *object) error {
		var err error
		w, err = probe(enum, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return newDevice(id, w), nil
}

// OpenStereo selects a fixed FL FR shared-mode mix bus without probing the
// endpoint first. Start opens the endpoint once; Windows converts to the
// endpoint format if necessary. Use Open to follow the native mix format.
func OpenStereo(id string, rate int) (*Device, error) {
	if rate < 1 || rate > 768000 {
		return nil, v.ErrFormat
	}
	w, err := floatWave(uint32(rate), 2, 3)
	if err != nil {
		return nil, err
	}
	return newDevice(id, w), nil
}

func newDevice(id string, w wave) *Device {
	return &Device{
		wave: w, format: w.format(), id: id,
		stop: make(chan struct{}), done: make(chan struct{}),
		switches: make(chan request),
	}
}
func (d *Device) Format() v.Format { return d.format }

// QueueFrames reserves 125 ms for shared streams. Exclusive endpoints
// need room for two complete buffers at the selected device period.
func (d *Device) QueueFrames() int {
	if d.exclusive {
		return max(4096, d.format.SampleRate/4)
	}
	return max(4096, d.format.SampleRate/8)
}

// SetIdleMonitor is an optional Engine hook installed before Start. Only
// the serial rendering thread checks idle; control operations signal wake.
func (d *Device) SetIdleMonitor(idle func() bool, wake <-chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.started && !d.closed && !d.exclusive && wake != nil {
		d.idle, d.wake = idle, wake
	}
}

// Info returns the last successfully started endpoint, or zero before Start.
func (d *Device) Info() Info {
	if info := d.current.Load(); info != nil {
		return *info
	}
	return Info{}
}
func (d *Device) Start(out outputFunc, fail func(error)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.started || out == nil || fail == nil {
		return v.ErrDevice
	}
	d.started = true
	ready := make(chan error, 1)
	go func() {
		defer close(d.done)
		if err := d.run(out, ready); err != nil {
			fail(err)
		}
	}()
	return <-ready
}
func (d *Device) Close() error {
	d.mu.Lock()
	if !d.closed {
		close(d.stop)
		d.closed = true
	}
	started := d.started
	d.mu.Unlock()
	if started {
		<-d.done
	}
	return nil
}

// Switch selects a render endpoint without changing the engine format or
// restarting players. Failed negotiation leaves the previous stream running.
func (d *Device) Switch(id string) error {
	if d.current.Load() == nil {
		return v.ErrDevice
	}
	r := request{id, make(chan error, 1)}
	select {
	case d.switches <- r:
		return <-r.reply
	case <-d.stop:
		return v.ErrClosed
	case <-d.done:
		return v.ErrClosed
	}
}

func (d *Device) run(out outputFunc, ready chan<- error) error {
	q := newQueue(d.QueueFrames(), d.format.Channels)
	// Open lazily, off the render thread and outside the startup path.
	// Reuse the supervisor's apartment rather than initializing COM on
	// every default-device poll. Drop stale interfaces on service loss.
	var enum *object
	release := func() {
		if enum != nil {
			closeEnumerator(enum)
			enum = nil
		}
	}
	defer release()
	currentDefault := func() (string, error) {
		if enum == nil {
			var err error
			enum, err = openEnumerator()
			if err != nil {
				return "", err
			}
		}
		id, err := defaultID(enum)
		if err != nil {
			release()
		}
		return id, err
	}
	return d.supervise(ready, func(id string) (*session, error) {
		return d.prepare(id, &q, out)
	}, currentDefault)
}

func (d *Device) supervise(ready chan<- error, prepare func(string) (*session, error), currentDefault func() (string, error)) error {
	id := d.id
	start := func(target string) (*session, error) {
		a, err := prepare(target)
		if err != nil {
			return nil, err
		}
		if err = a.begin(); err != nil {
			return nil, err
		}
		d.current.Store(&a.info)
		return a, nil
	}
	active, err := start(id)
	ready <- err
	if err != nil {
		return nil
	}
	var poll *time.Ticker
	defer func() {
		if poll != nil {
			poll.Stop()
		}
	}()
	var failed, resumed time.Time
	for {
		if active == nil {
			// Only a recovery restarts the stability window. A successful
			// user switch must not extend an earlier failure's retry budget.
			if !resumed.IsZero() && time.Since(resumed) >= 2*time.Second {
				failed = time.Time{}
			}
			resumed = time.Time{}
			if fatal, ok := err.(rejected); ok {
				return fatal.error
			}
			if failed.IsZero() {
				failed = time.Now()
			}
			if time.Since(failed) >= 5*time.Second {
				return errors.Join(errStalled, err)
			}
			r := request{id: id}
			select {
			case <-d.stop:
				return nil
			case r = <-d.switches:
			case <-time.After(250 * time.Millisecond):
			}
			active, err = start(r.id)
			if err == nil {
				id, resumed = r.id, time.Now()
			}
			if r.reply != nil {
				r.reply <- err
			}
			continue
		}
		var ticks <-chan time.Time
		if id == "" {
			if poll == nil {
				poll = time.NewTicker(500 * time.Millisecond)
			}
			ticks = poll.C
		} else if poll != nil {
			poll.Stop()
			poll = nil
		}
		var r request
		select {
		case <-d.stop:
			return active.finish()
		case err = <-active.done:
			active = nil
			continue
		case r = <-d.switches:
		case <-ticks:
			def, probeErr := currentDefault()
			if probeErr != nil || def == active.info.ID {
				continue
			}
		}
		// A policy change on the same endpoint needs no stream restart.
		// Reopening adds a gap in shared mode and fails in exclusive mode.
		if r.reply != nil {
			target := r.id
			if target == "" {
				target, _ = currentDefault()
			}
			if target == active.info.ID {
				id = r.id
				info := active.info
				info.Default = id == ""
				d.current.Store(&info)
				r.reply <- nil
				continue
			}
		}
		next, changeErr := prepare(r.id)
		if changeErr == nil {
			previous := active.finish()
			active = nil
			if fatal, ok := previous.(rejected); ok {
				next.grant <- false
				<-next.done
				if r.reply != nil {
					r.reply <- fatal.error
				}
				return fatal.error
			}
			changeErr = next.begin()
			if changeErr == nil {
				active = next
				id = r.id
				d.current.Store(&next.info)
			} else {
				err = changeErr
			}
		}
		if r.reply != nil {
			r.reply <- changeErr
		}
	}
}
