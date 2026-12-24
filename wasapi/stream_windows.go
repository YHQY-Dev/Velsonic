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
	client, render, clock *object
	event                 syscall.Handle
	id                    string
	frames, padding       uint32
	freq, ticks           uint64
	latency               time.Duration
	data                  *float32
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
func connect(enum *object, id string, w wave, limit int) (*stream, error) {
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
	if err = s.init(w, limit); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func (s *stream) init(w wave, limit int) error {
	c := s.client
	const eventCallback = 0x40000
	const convertPCM = 0x80000000 | 0x08000000
	// Shared mode, default period. Keep the original engine rate and layout
	// during reroutes, even if the new endpoint's mix format differs.
	hr, _, _ := syscall.SyscallN(c.fn(3), c.addr(), 0, eventCallback|convertPCM, 0, 0, uintptr(unsafe.Pointer(&w)), 0)
	if err := result("Initialize", hr); err != nil {
		return err
	}
	h, _, e := createEvent.Call(0, 0, 0, 0)
	if h == 0 {
		return e
	}
	s.event = syscall.Handle(h)
	hr, _, _ = syscall.SyscallN(c.fn(13), c.addr(), h)
	if err := result("SetEventHandle", hr); err != nil {
		return err
	}
	hr, _, _ = syscall.SyscallN(c.fn(4), c.addr(), uintptr(unsafe.Pointer(&s.frames)))
	if err := result("GetBufferSize", hr); err != nil {
		return err
	}
	if s.frames == 0 || int(s.frames) > limit {
		return errTimeline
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
	hr, _, _ = syscall.SyscallN(s.client.fn(6), s.client.addr(), uintptr(unsafe.Pointer(&s.padding)))
	if err := result("GetCurrentPadding", hr); err != nil {
		return err
	}
	if s.padding > s.frames {
		return errTimeline
	}
	return q.present(s.ticks, s.freq, rate, int(s.padding))
}

// Distinguish a terminal engine rejection from a replaceable device error.
type rejected struct{ error }

func (s *stream) write(q *queue, out outputFunc) error {
	n := s.frames - s.padding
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
	dst := unsafe.Slice(s.data, int(n)*q.channels)
	err := q.fill(dst, out)
	s.data = nil
	if err != nil {
		syscall.SyscallN(r.fn(4), r.addr(), 0, 0)
		return rejected{err}
	}
	hr, _, _ = syscall.SyscallN(r.fn(4), r.addr(), uintptr(n), 0)
	if err := result("ReleaseBuffer", hr); err != nil {
		return err
	}
	q.sent += int64(n)
	return nil
}
