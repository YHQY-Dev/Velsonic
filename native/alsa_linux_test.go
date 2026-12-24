//go:build !android && (amd64 || arm64)

package native

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

func TestALSAClock(t *testing.T) {
	state := int32(2)
	delay := int64(0)
	var rc int32
	s := &pcmStream{prime: 1440, api: &alsaAPI{
		state:      func(uintptr) int32 { return state },
		availDelay: func(_ uintptr, a, d *int64) int32 { *a = 64; *d = delay; return rc },
		writei:     func(uintptr, *float32, uint64) int64 { return int64(rc) },
	}}
	if at, _, err := s.poll(512); at != 0 || err != nil {
		t.Fatal(at, err)
	}
	state = 3
	delay = 400
	if at, _, err := s.poll(512); at != 112 || err != nil {
		t.Fatal(at, err)
	}
	delay = 420
	if at, _, err := s.poll(512); at != 112 || err != nil {
		t.Fatal(at, err)
	}
	rc = -int32(syscall.EAGAIN)
	if n, err := s.write([]float32{0, 0}); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	rc = -int32(syscall.EPIPE)
	if _, _, err := s.poll(512); !errors.Is(err, syscall.EPIPE) {
		t.Fatal(err)
	}
}

// ALSA's null plugin exercises actual libasound bindings without a sound card.
func TestALSANull(t *testing.T) {
	if os.Getenv("VELSONIC_ALSA_NULL_TEST") != "1" {
		t.Skip("requires libasound with null PCM")
	}
	d, err := Open("null", 48000)
	if err != nil {
		t.Fatal(err)
	}
	seen := make(chan struct{}, 1)
	failed := make(chan error, 1)
	err = d.Start(func(p []float32, heard int64) error {
		if heard >= 480 {
			select {
			case seen <- struct{}{}:
			default:
			}
		}
		return nil
	}, func(err error) { failed <- err })
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	select {
	case <-seen:
	case err := <-failed:
		t.Fatal(err)
	case <-time.After(4 * time.Second):
		t.Fatal("null PCM did not advance")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
}
