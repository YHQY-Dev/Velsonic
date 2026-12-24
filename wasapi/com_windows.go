//go:build windows && (amd64 || arm64)

package wasapi

import (
	"fmt"
	"runtime"
	"syscall"
	"unsafe"
)

// Only system DLLs, never DLLs relative to the working directory.
var kernel = syscall.NewLazyDLL("kernel32.dll")

func systemDLL(name string) *syscall.LazyDLL {
	var path [32768]uint16
	n, _, err := kernel.NewProc("GetSystemDirectoryW").Call(uintptr(unsafe.Pointer(&path[0])), uintptr(len(path)))
	if n == 0 || n >= uintptr(len(path)) {
		panic(err)
	}
	return syscall.NewLazyDLL(syscall.UTF16ToString(path[:n]) + `\` + name)
}

var (
	ole          = systemDLL("ole32.dll")
	coInit       = ole.NewProc("CoInitializeEx")
	coUninit     = ole.NewProc("CoUninitialize")
	coCreate     = ole.NewProc("CoCreateInstance")
	free         = ole.NewProc("CoTaskMemFree")
	clearVariant = ole.NewProc("PropVariantClear")
)

type guid syscall.GUID

var (
	clsEnumerator = guid{0xbcde0395, 0xe52f, 0x467c, [8]byte{0x8e, 0x3d, 0xc4, 0x57, 0x92, 0x91, 0x69, 0x2e}}
	iidEnumerator = guid{0xa95664d2, 0x9614, 0x4f35, [8]byte{0xa7, 0x46, 0xde, 0x8d, 0xb6, 0x36, 0x17, 0xe6}}
	iidClient     = guid{0x1cb9ad4c, 0xdbfa, 0x4c32, [8]byte{0xb1, 0x78, 0xc2, 0xf5, 0x68, 0xa7, 0x03, 0xb2}}
	iidRender     = guid{0xf294acfc, 0x3146, 0x4483, [8]byte{0xa7, 0xbf, 0xad, 0xdc, 0xa7, 0xc2, 0x60, 0xe2}}
	iidClock      = guid{0xcd63314f, 0x3fba, 0x4a1b, [8]byte{0x81, 0x2c, 0xef, 0x96, 0x35, 0x87, 0x28, 0xe7}}
)

type object struct{ table *uintptr }

func (o *object) addr() uintptr { return uintptr(unsafe.Pointer(o)) }
func (o *object) fn(slot int) uintptr {
	return *(*uintptr)(unsafe.Add(unsafe.Pointer(o.table), slot*8))
}
func (o *object) release() {
	if o != nil {
		syscall.SyscallN(o.fn(2), o.addr())
	}
}
func result(op string, hr uintptr) error {
	if int32(hr) < 0 {
		return fmt.Errorf("wasapi: %s: HRESULT 0x%08X", op, uint32(hr))
	}
	return nil
}

// Every interface, including services, is created, used and released on one
// locked OS thread. Balance both S_OK and S_FALSE with CoUninitialize.
func apartment(run func(*object) error) error {
	enum, err := openEnumerator()
	if err != nil {
		return err
	}
	defer closeEnumerator(enum)
	return run(enum)
}

// The owning goroutine must call closeEnumerator before it exits.
func openEnumerator() (*object, error) {
	runtime.LockOSThread()
	hr, _, _ := coInit.Call(0, 0)
	if err := result("CoInitializeEx", hr); err != nil {
		runtime.UnlockOSThread()
		return nil, err
	}
	var enum *object
	hr, _, _ = coCreate.Call(uintptr(unsafe.Pointer(&clsEnumerator)), 0, 1, uintptr(unsafe.Pointer(&iidEnumerator)), uintptr(unsafe.Pointer(&enum)))
	if err := result("CoCreateInstance", hr); err != nil {
		coUninit.Call()
		runtime.UnlockOSThread()
		return nil, err
	}
	return enum, nil
}
func closeEnumerator(enum *object) {
	enum.release()
	coUninit.Call()
	runtime.UnlockOSThread()
}

// A UI caller may already own an STA. Run public probes off its thread so
// CoInitializeEx never tries to change the caller's apartment model.
func probeApartment(run func(*object) error) error {
	done := make(chan error, 1)
	go func() { done <- apartment(run) }()
	return <-done
}

func wide(p *uint16) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*uint16)(unsafe.Add(unsafe.Pointer(p), 2*n)) != 0 {
		n++
	}
	return syscall.UTF16ToString(unsafe.Slice(p, n))
}
