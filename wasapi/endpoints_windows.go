//go:build windows && (amd64 || arm64)

package wasapi

import (
	"syscall"
	"unsafe"
)

// Endpoint describes one active render device. IDs, unlike names, can be
// passed back to Open or Switch without ambiguity.
type Endpoint struct {
	ID, Name string
	Default  bool
}

func endpoint(enum *object, id string) (*object, error) {
	var dev *object
	var hr uintptr
	if id == "" {
		// IMMDeviceEnumerator.GetDefaultAudioEndpoint(eRender, eMultimedia).
		hr, _, _ = syscall.SyscallN(enum.fn(4), enum.addr(), 0, 1, uintptr(unsafe.Pointer(&dev)))
	} else {
		ptr, err := syscall.UTF16PtrFromString(id)
		if err != nil {
			return nil, err
		}
		hr, _, _ = syscall.SyscallN(enum.fn(5), enum.addr(), uintptr(unsafe.Pointer(ptr)), uintptr(unsafe.Pointer(&dev)))
	}
	return dev, result("select endpoint", hr)
}
func deviceID(dev *object) (string, error) {
	var ptr *uint16
	hr, _, _ := syscall.SyscallN(dev.fn(5), dev.addr(), uintptr(unsafe.Pointer(&ptr)))
	if err := result("IMMDevice.GetId", hr); err != nil {
		return "", err
	}
	defer free.Call(uintptr(unsafe.Pointer(ptr)))
	return wide(ptr), nil
}
func defaultID(enum *object) (string, error) {
	dev, err := endpoint(enum, "")
	if err != nil {
		return "", err
	}
	defer dev.release()
	return deviceID(dev)
}

var friendlyName = struct {
	key guid
	id  uint32
}{guid{0xa45c254e, 0xdf1c, 0x4efd, [8]byte{0x80, 0x20, 0x67, 0xd1, 0x46, 0xa8, 0x50, 0xe0}}, 14}

func deviceName(dev *object) string {
	var store *object
	hr, _, _ := syscall.SyscallN(dev.fn(4), dev.addr(), 0, uintptr(unsafe.Pointer(&store)))
	if int32(hr) < 0 {
		return ""
	}
	defer store.release()
	var value struct {
		vt   uint16
		_    [6]byte
		text *uint16
		_    uintptr
	}
	hr, _, _ = syscall.SyscallN(store.fn(5), store.addr(), uintptr(unsafe.Pointer(&friendlyName)), uintptr(unsafe.Pointer(&value)))
	if int32(hr) < 0 {
		return ""
	}
	defer clearVariant.Call(uintptr(unsafe.Pointer(&value)))
	if value.vt != 31 {
		return ""
	} // VT_LPWSTR
	return wide(value.text)
}

// Devices returns a snapshot of active render endpoints.
func Devices() ([]Endpoint, error) {
	var list []Endpoint
	err := probeApartment(func(enum *object) error {
		def, _ := defaultID(enum)
		var collection *object
		hr, _, _ := syscall.SyscallN(enum.fn(3), enum.addr(), 0, 1, uintptr(unsafe.Pointer(&collection)))
		if err := result("EnumAudioEndpoints", hr); err != nil {
			return err
		}
		defer collection.release()
		var count uint32
		hr, _, _ = syscall.SyscallN(collection.fn(3), collection.addr(), uintptr(unsafe.Pointer(&count)))
		if err := result("GetCount", hr); err != nil {
			return err
		}
		for i := uint32(0); i < count; i++ {
			var dev *object
			hr, _, _ = syscall.SyscallN(collection.fn(4), collection.addr(), uintptr(i), uintptr(unsafe.Pointer(&dev)))
			if err := result("Item", hr); err != nil {
				return err
			}
			id, err := deviceID(dev)
			name := deviceName(dev)
			dev.release()
			if err != nil {
				return err
			}
			if name == "" {
				name = id
			}
			list = append(list, Endpoint{id, name, id == def})
		}
		return nil
	})
	return list, err
}
