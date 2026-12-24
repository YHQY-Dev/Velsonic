//go:build windows && (amd64 || arm64)

package wasapi

import (
	"syscall"
	"unsafe"
)

var iidClient3 = guid{0x7ed4ee07, 0x8e67, 0x4cd4, [8]byte{0x8c, 0x1a, 0x2b, 0x7a, 0x59, 0x87, 0xad, 0x42}}

// OpenLowLatency requests the shortest supported shared engine period at
// the native mix format. This can increase CPU usage for all clients on the
// endpoint. Start returns an error if Windows cannot honor the request.
func OpenLowLatency(id string) (*Device, error) {
	d, err := Open(id)
	if err != nil {
		return nil, err
	}
	d.lowLatency = true
	return d, nil
}

func (s *stream) initLowLatency(w *wave) error {
	var client *object
	c := s.client
	hr, _, _ := syscall.SyscallN(c.fn(0), c.addr(), uintptr(unsafe.Pointer(&iidClient3)), uintptr(unsafe.Pointer(&client)))
	if err := result("QueryInterface(IAudioClient3)", hr); err != nil {
		return err
	}
	defer client.release()
	var normal, unit, low, high uint32
	hr, _, _ = syscall.SyscallN(client.fn(18), client.addr(), uintptr(unsafe.Pointer(w)), uintptr(unsafe.Pointer(&normal)), uintptr(unsafe.Pointer(&unit)), uintptr(unsafe.Pointer(&low)), uintptr(unsafe.Pointer(&high)))
	if err := result("GetSharedModeEnginePeriod", hr); err != nil {
		return err
	}
	if low == 0 || unit == 0 || low%unit != 0 || low > normal || normal > high {
		return errTimeline
	}
	hr, _, _ = syscall.SyscallN(client.fn(20), client.addr(), eventCallback, uintptr(low), uintptr(unsafe.Pointer(w)), 0)
	if err := result("InitializeSharedAudioStream", hr); err != nil {
		return err
	}
	s.period = low
	return nil
}
