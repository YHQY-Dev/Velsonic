//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"fmt"
	"math/bits"
	"syscall"
	"time"
	"unsafe"

	v "github.com/YHQY-Dev/velsonic"
)

// Encoding specifies the exact native sample representation.
type Encoding uint8

const (
	Float32 Encoding = iota
	PCM16
	PCM24
	PCM24In32
	PCM32
)

// ExclusiveOptions requests an exact device format. ChannelMask is a
// Windows speaker mask, e.g. 3 for FL FR. A zero Period uses the driver's
// default period. The driver may require rounding to a frame boundary.
type ExclusiveOptions struct {
	SampleRate  int
	ChannelMask uint32
	Encoding    Encoding
	Period      time.Duration
}

var (
	ErrUnsupported       = errors.New("wasapi: unsupported exclusive format")
	ErrBusy              = errors.New("wasapi: endpoint in use")
	ErrExclusiveDisabled = errors.New("wasapi: exclusive mode disabled")
)

func (o ExclusiveOptions) wave() (wave, error) {
	if o.SampleRate < 1 || o.SampleRate > 768000 || o.ChannelMask == 0 || o.Period < 0 || o.Period > 100*time.Millisecond || (o.Period > 0 && o.Period < 100*time.Nanosecond) {
		return wave{}, v.ErrFormat
	}
	w, err := floatWave(uint32(o.SampleRate), uint16(bits.OnesCount32(o.ChannelMask)), o.ChannelMask)
	if err != nil {
		return wave{}, err
	}
	switch o.Encoding {
	case Float32:
		return w, nil
	case PCM16:
		w.bits, w.validBits = 16, 16
	case PCM24:
		w.bits, w.validBits = 24, 24
	case PCM24In32:
		w.validBits = 24
	case PCM32:
	default:
		return wave{}, v.ErrFormat
	}
	w.subformat.Data1 = 1
	w.align = w.channels * (w.bits / 8)
	w.bytes = w.rate * uint32(w.align)
	return w, nil
}

// OpenExclusive probes support without starting a stream. NewEngine acquires
// the endpoint; no implicit fallback to shared mode or another encoding.
func OpenExclusive(id string, opt ExclusiveOptions) (*Device, error) {
	w, err := opt.wave()
	if err != nil {
		return nil, err
	}
	err = probeApartment(func(enum *object) error {
		dev, err := endpoint(enum, id)
		if err != nil {
			return err
		}
		defer dev.release()
		c, err := activate(dev)
		if err != nil {
			return err
		}
		defer c.release()
		_, err = exactFormat(c, w)
		return err
	})
	if err != nil {
		return nil, err
	}
	d := newDevice(id, w)
	d.exclusive = true
	d.options = opt
	return d, nil
}

func exclusiveResult(op string, hr uintptr) error {
	err := result(op, hr)
	switch uint32(hr) {
	case 0x88890008:
		return errors.Join(ErrUnsupported, err)
	case 0x8889000a:
		return errors.Join(ErrBusy, err)
	case 0x8889000e:
		return errors.Join(ErrExclusiveDisabled, err)
	}
	return err
}
func exactFormat(c *object, w wave) (wave, error) {
	check := func() uintptr {
		hr, _, _ := syscall.SyscallN(c.fn(7), c.addr(), 1, uintptr(unsafe.Pointer(&w)), 0)
		return hr
	}
	hr := check()
	// Some drivers accept the same mono/stereo representation only as
	// WAVEFORMATEX. Never remove an explicit nonstandard layout or valid width.
	if uint32(hr) == 0x88890008 && (w.mask == 3 || w.mask == 4) && w.bits == w.validBits {
		w.tag = uint16(w.subformat.Data1)
		w.extra = 0
		hr = check()
	}
	if int32(hr) != 0 {
		err := exclusiveResult("IsFormatSupported", hr)
		if err == nil {
			err = ErrUnsupported
		}
		return wave{}, fmt.Errorf("%d Hz mask %#x %d/%d bits: %w", w.rate, w.mask, w.validBits, w.bits, err)
	}
	return w, nil
}

func (s *stream) initExclusive(dev *object, w wave, period time.Duration) error {
	w, err := exactFormat(s.client, w)
	if err != nil {
		return err
	}
	var normal, minimum int64
	hr, _, _ := syscall.SyscallN(s.client.fn(9), s.client.addr(), uintptr(unsafe.Pointer(&normal)), uintptr(unsafe.Pointer(&minimum)))
	if err := result("GetDevicePeriod", hr); err != nil {
		return err
	}
	duration := int64(period / (100 * time.Nanosecond))
	if period == 0 {
		duration = normal
	}
	if duration < minimum || duration <= 0 {
		return fmt.Errorf("wasapi: period %d below minimum %d (100ns units)", duration, minimum)
	}
	init := func() uintptr {
		hr, _, _ := syscall.SyscallN(s.client.fn(3), s.client.addr(), 1, eventCallback, uintptr(duration), uintptr(duration), uintptr(unsafe.Pointer(&w)), 0)
		return hr
	}
	hr = init()
	if uint32(hr) == 0x88890019 { // AUDCLNT_E_BUFFER_SIZE_NOT_ALIGNED
		var aligned uint32
		hr, _, _ = syscall.SyscallN(s.client.fn(4), s.client.addr(), uintptr(unsafe.Pointer(&aligned)))
		if err := result("GetBufferSize(alignment)", hr); err != nil {
			return err
		}
		if aligned == 0 {
			return errTimeline
		}
		duration = (int64(aligned)*10000000 + int64(w.rate)/2) / int64(w.rate)
		s.client.release()
		s.client = nil
		s.client, err = activate(dev)
		if err != nil {
			return err
		}
		hr = init()
	}
	return exclusiveResult("Initialize(exclusive)", hr)
}
