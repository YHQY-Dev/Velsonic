//go:build windows && (amd64 || arm64)

package wasapi

import (
	"errors"
	"os"
	"testing"
	"time"
)

func TestExclusiveWave(t *testing.T) {
	for _, tc := range []struct {
		encoding    Encoding
		bits, valid uint16
	}{{Float32, 32, 32}, {PCM16, 16, 16}, {PCM24, 24, 24}, {PCM24In32, 32, 24}, {PCM32, 32, 32}} {
		w, err := (ExclusiveOptions{SampleRate: 96000, ChannelMask: 3, Encoding: tc.encoding}).wave()
		if err != nil || w.bits != tc.bits || w.validBits != tc.valid || w.align != tc.bits/4 || w.bytes != 96000*uint32(w.align) || (w.subformat == floatFormat) != (tc.encoding == Float32) {
			t.Fatal(w, err)
		}
	}
	for _, o := range []ExclusiveOptions{{}, {48000, 0, PCM16, 0}, {48000, 3, 99, 0}, {48000, 3, PCM16, time.Second}, {48000, 1 << 30, PCM24, 0}} {
		if _, err := o.wave(); err == nil {
			t.Fatal(o)
		}
	}
	for hr, want := range map[uintptr]error{0x88890008: ErrUnsupported, 0x8889000a: ErrBusy, 0x8889000e: ErrExclusiveDisabled} {
		if !errors.Is(exclusiveResult("test", hr), want) {
			t.Fatal(hr)
		}
	}
}

func TestExclusiveProbe(t *testing.T) {
	if os.Getenv("VELSONIC_WASAPI_TEST") != "1" {
		t.Skip("requires a Windows render device")
	}
	for _, encoding := range []Encoding{Float32, PCM16, PCM24, PCM24In32, PCM32} {
		d, err := OpenExclusive("", ExclusiveOptions{SampleRate: 48000, ChannelMask: 3, Encoding: encoding})
		if err != nil {
			if !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrExclusiveDisabled) && !errors.Is(err, ErrBusy) {
				t.Fatal(err)
			}
			t.Logf("encoding %d: %v", encoding, err)
			continue
		}
		if !d.exclusive || d.Format().Layout != "FL FR" {
			t.Fatal(d.Format())
		}
		d.Close()
		t.Logf("encoding %d supported", encoding)
	}
}
