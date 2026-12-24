// Package manual provides a deterministic device for offline playback tests.
package manual

import (
	"errors"
	"sync"

	"github.com/YHQY-Dev/velsonic"
)

// Device never runs a timer. Pull and Advance drive independent clocks.
type Device struct {
	mu        sync.Mutex
	format    velsonic.Format
	limit     int
	output    func([]float32, int64) error
	fail      func(error)
	queued    int
	presented int64
	closed    bool
}

// New creates an unopened device. queueFrames bounds the difference
// between the total frames pulled and the total frames advanced.
func New(format velsonic.Format, queueFrames int) *Device {
	return &Device{format: format, limit: queueFrames}
}

func (d *Device) Format() velsonic.Format { return d.format }
func (d *Device) QueueFrames() int        { return d.limit }
func (d *Device) Start(output func([]float32, int64) error, fail func(error)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed || d.output != nil || output == nil || fail == nil || !d.format.Valid() || d.limit <= 0 {
		return errors.New("manual: cannot start device")
	}
	d.output, d.fail = output, fail
	return nil
}

// Pull fills dst with interleaved output without presenting it.
func (d *Device) Pull(dst []float32) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.output == nil {
		return errors.New("manual: inactive device")
	}
	ch := d.format.Channels
	if len(dst)%ch != 0 || len(dst)/ch > d.limit-d.queued {
		return errors.New("manual: invalid request")
	}
	if err := d.output(dst, d.presented); err != nil {
		return err
	}
	d.queued += len(dst) / ch
	return nil
}

// Advance presents exactly frames previously pulled frames.
func (d *Device) Advance(frames int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.output == nil || frames < 0 || frames > d.queued {
		return errors.New("manual: invalid advance")
	}
	if err := d.output(nil, d.presented+int64(frames)); err != nil {
		return err
	}
	d.presented += int64(frames)
	d.queued -= frames
	return nil
}

// Fail simulates a terminal driver failure.
func (d *Device) Fail(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.fail != nil && err != nil {
		d.fail(err)
		d.output = nil
		d.fail = nil
		d.closed = true
	}
}

func (d *Device) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.output = nil
	d.fail = nil
	d.closed = true
	return nil
}
