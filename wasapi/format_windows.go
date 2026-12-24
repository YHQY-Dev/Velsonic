//go:build windows && (amd64 || arm64)

package wasapi

import (
	"math/bits"
	"strings"
	"syscall"
	"unsafe"

	v "github.com/YHQY-Dev/velsonic"
)

// WAVEFORMATEXTENSIBLE. WAVEFORMATEX is the first 18 bytes, not a nested
// Go struct (which would add padding before validBits).
type wave struct {
	tag, channels                 uint16
	rate, bytes                   uint32
	align, bits, extra, validBits uint16
	mask                          uint32
	subformat                     guid
}

var floatFormat = guid{3, 0, 0x10, [8]byte{0x80, 0, 0, 0xaa, 0, 0x38, 0x9b, 0x71}}
var speakers = []string{"FL", "FR", "FC", "LFE", "BL", "BR", "FLC", "FRC", "BC", "SL", "SR", "TC", "TFL", "TFC", "TFR", "TBL", "TBC", "TBR"}

func (w wave) format() v.Format {
	var layout []string
	for i, name := range speakers {
		if w.mask&(1<<i) != 0 {
			layout = append(layout, name)
		}
	}
	return v.Format{Channels: int(w.channels), SampleRate: int(w.rate), Layout: strings.Join(layout, " "), TotalFrames: -1}
}
func floatWave(rate uint32, ch uint16, mask uint32) (wave, error) {
	if rate < 1 || rate > 768000 || ch < 1 || ch > 32 || (mask != 0 && (bits.OnesCount32(mask) != int(ch) || mask>>len(speakers) != 0)) {
		return wave{}, v.ErrFormat
	}
	w := wave{tag: 0xfffe, channels: ch, rate: rate, bytes: rate * uint32(ch) * 4, align: ch * 4, bits: 32, extra: 22, validBits: 32, mask: mask, subformat: floatFormat}
	return w, nil
}
func activate(dev *object) (*object, error) {
	var client *object
	hr, _, _ := syscall.SyscallN(dev.fn(3), dev.addr(), uintptr(unsafe.Pointer(&iidClient)), 23, 0, uintptr(unsafe.Pointer(&client)))
	return client, result("IMMDevice.Activate", hr)
}
func probe(enum *object, id string) (wave, error) {
	dev, err := endpoint(enum, id)
	if err != nil {
		return wave{}, err
	}
	defer dev.release()
	client, err := activate(dev)
	if err != nil {
		return wave{}, err
	}
	defer client.release()
	var w *wave
	hr, _, _ := syscall.SyscallN(client.fn(8), client.addr(), uintptr(unsafe.Pointer(&w)))
	if err := result("GetMixFormat", hr); err != nil {
		return wave{}, err
	}
	defer free.Call(uintptr(unsafe.Pointer(w)))
	var mask uint32
	if w.tag == 0xfffe && w.extra >= 22 {
		mask = w.mask
	}
	return floatWave(w.rate, w.channels, mask)
}
