//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"syscall"
	"time"
	"unsafe"
)

var (
	createEvent = kernel.NewProc("CreateEventW")
	avrt        = systemDLL("avrt.dll")
	joinTask    = avrt.NewProc("AvSetMmThreadCharacteristicsW")
	leaveTask   = avrt.NewProc("AvRevertMmThreadCharacteristics")
	errStalled  = errors.New("wasapi: endpoint stopped progressing")
)

func mmcss() uintptr {
	if joinTask.Find() != nil || leaveTask.Find() != nil {
		return 0
	}
	var index uint32
	h, _, _ := joinTask.Call(uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr("Audio"))), uintptr(unsafe.Pointer(&index)))
	return h
}

type stream struct {
	startup               startupWindow
	period                uint32
	client, render, clock *object
	event                 syscall.Handle
	id                    string
	frames, padding       uint32
	freq, ticks           uint64
	latency               time.Duration
	data                  unsafe.Pointer
	exclusive             bool
	pcm                   []float32
	width, valid          int
	running               bool
}

func (s *stream) close() {
	if s.running {
		syscall.SyscallN(s.client.fn(11), s.client.addr())
	}
	s.clock.release()
	s.render.release()
	s.client.release()
	if s.event != 0 {
		syscall.CloseHandle(s.event)
	}
}
func (s *stream) service(iid *guid, dst **object) error {
	hr, _, _ := syscall.SyscallN(s.client.fn(14), s.client.addr(), uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(dst)))
	return result("GetService", hr)
}
func (d *Device) connect(enum *object, id string) (*stream, error) {
	dev, err := endpoint(enum, id)
	if err != nil {
		return nil, err
	}
	defer dev.release()
	s := new(stream)
	if s.id, err = deviceID(dev); err != nil {
		return nil, err
	}
	if s.client, err = activate(dev); err != nil {
		return nil, err
	}
	s.exclusive = d.exclusive
	if err = s.init(dev, d); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

const eventCallback = 0x40000

func (s *stream) init(dev *object, d *Device) error {
	w := d.wave
	if s.exclusive {
		if err := s.initExclusive(dev, w, d.options.Period); err != nil {
			return err
		}
	} else if d.lowLatency {
		if err := s.initLowLatency(&w); err != nil {
			return err
		}
	} else {
		const convertPCM = 0x80000000 | 0x08000000
		c := s.client
		hr, _, _ := syscall.SyscallN(c.fn(3), c.addr(), 0, eventCallback|convertPCM, 0, 0, uintptr(unsafe.Pointer(&w)), 0)
		if err := result("Initialize", hr); err != nil {
			return err
		}
	}
	c := s.client
	h, _, e := createEvent.Call(0, 0, 0, 0)
	if h == 0 {
		return e
	}
	s.event = syscall.Handle(h)
	hr, _, _ := syscall.SyscallN(c.fn(13), c.addr(), h)
	if err := result("SetEventHandle", hr); err != nil {
		return err
	}
	hr, _, _ = syscall.SyscallN(c.fn(4), c.addr(), uintptr(unsafe.Pointer(&s.frames)))
	if err := result("GetBufferSize", hr); err != nil {
		return err
	}
	if s.frames == 0 || int(s.frames) > d.QueueFrames() || (s.exclusive && int(s.frames)*2 > d.QueueFrames()) {
		return errTimeline
	}
	if !s.exclusive && !d.lowLatency && d.idle != nil {
		var normal int64
		hr, _, _ = syscall.SyscallN(c.fn(9), c.addr(), uintptr(unsafe.Pointer(&normal)), 0)
		if int32(hr) >= 0 {
			s.startup = startupPeriod(normal, w.rate, s.frames)
		}
	}
	if w.subformat != floatFormat {
		s.width, s.valid = int(w.bits/8), int(w.validBits)
		s.pcm = make([]float32, int(s.frames)*int(w.channels))
	}
	var delay int64
	hr, _, _ = syscall.SyscallN(c.fn(5), c.addr(), uintptr(unsafe.Pointer(&delay)))
	if err := result("GetStreamLatency", hr); err != nil {
		return err
	}
	s.latency = time.Duration(delay) * 100
	if err := s.service(&iidRender, &s.render); err != nil {
		return err
	}
	if err := s.service(&iidClock, &s.clock); err != nil {
		return err
	}
	hr, _, _ = syscall.SyscallN(s.clock.fn(3), s.clock.addr(), uintptr(unsafe.Pointer(&s.freq)))
	if err := result("GetFrequency", hr); err != nil {
		return err
	}
	if s.freq == 0 {
		return errTimeline
	}
	return nil
}
func (s *stream) start() error {
	hr, _, _ := syscall.SyscallN(s.client.fn(10), s.client.addr())
	if err := result("Start", hr); err != nil {
		return err
	}
	s.running = true
	return nil
}
func (s *stream) update(q *queue, rate uint32) error {
	hr, _, _ := syscall.SyscallN(s.clock.fn(4), s.clock.addr(), uintptr(unsafe.Pointer(&s.ticks)), 0)
	if err := result("GetPosition", hr); err != nil {
		return err
	}
	// S_FALSE indicates an unreliable sample. Refresh padding for shared
	// writes, but never use these ticks to retire queued PCM.
	reliable := uint32(hr) == 0
	// Exclusive event mode alternates full buffers, never partial padding.
	if s.exclusive {
		if !reliable {
			return nil
		}
		return q.present(s.ticks, s.freq, rate, 0)
	}
	hr, _, _ = syscall.SyscallN(s.client.fn(6), s.client.addr(), uintptr(unsafe.Pointer(&s.padding)))
	if err := result("GetCurrentPadding", hr); err != nil {
		return err
	}
	if s.padding > s.frames {
		return errTimeline
	}
	if !reliable {
		return nil
	}
	return q.present(s.ticks, s.freq, rate, int(s.padding))
}

// Distinguish a terminal engine rejection from a replaceable device error.
type rejected struct{ error }

func (s *stream) write(q *queue, out outputFunc) error {
	n := s.startup.available(s.frames, s.padding)
	if n == 0 {
		return nil
	}
	// Padding can drain despite a stalled hardware clock. Recover the
	// endpoint rather than overwriting retained PCM or blaming the engine.
	if q.sent+int64(n)-q.heard > int64(len(q.data)/q.channels) {
		return errStalled
	}
	r := s.render
	hr, _, _ := syscall.SyscallN(r.fn(3), r.addr(), uintptr(n), uintptr(unsafe.Pointer(&s.data)))
	if err := result("GetBuffer", hr); err != nil {
		return err
	}
	dst := s.pcm
	if dst == nil {
		dst = unsafe.Slice((*float32)(s.data), int(n)*q.channels)
	} else {
		dst = dst[:int(n)*q.channels]
	}
	err := q.fill(dst, out)
	if err == nil && s.pcm != nil {
		packPCM(unsafe.Slice((*byte)(s.data), len(dst)*s.width), dst, s.width, s.valid)
	}
	s.data = nil
	if err != nil {
		syscall.SyscallN(r.fn(4), r.addr(), uintptr(n), 2) // AUDCLNT_BUFFERFLAGS_SILENT
		return rejected{err}
	}
	hr, _, _ = syscall.SyscallN(r.fn(4), r.addr(), uintptr(n), 0)
	if err := result("ReleaseBuffer", hr); err != nil {
		return err
	}
	q.sent += int64(n)
	return nil
}
