//go:build !android && (amd64 || arm64)

package native

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"syscall"
)

// Open selects an ALSA playback PCM (empty selects "default"). The sample
// rate is the application rate; ALSA plugins may convert to the hardware rate.
func Open(name string, rate int) (*Device, error) {
	if strings.IndexByte(name, 0) >= 0 {
		return nil, errors.New("native: invalid ALSA PCM name")
	}
	if name == "" {
		name = "default"
	}
	return newDevice(rate, func() (stream, error) { return openPCM(name, rate) })
}

type alsaAPI struct {
	open       func(*uintptr, string, int32, int32) int32
	params     func(uintptr, int32, int32, uint32, uint32, int32, uint32) int32
	state      func(uintptr) int32
	start      func(uintptr) int32
	availDelay func(uintptr, *int64, *int64) int32
	writei     func(uintptr, *float32, uint64) int64
	close      func(uintptr) int32
}

var loadALSA = sync.OnceValues(func() (*alsaAPI, error) {
	a := new(alsaAPI)
	err := bind("libasound.so.2", map[string]any{
		"snd_pcm_open": &a.open, "snd_pcm_set_params": &a.params,
		"snd_pcm_start": &a.start, "snd_pcm_state": &a.state, "snd_pcm_avail_delay": &a.availDelay,
		"snd_pcm_writei": &a.writei, "snd_pcm_close": &a.close,
	})
	return a, err
})

func alsaError(op string, rc int64) error {
	if rc >= 0 {
		return nil
	}
	return fmt.Errorf("native: ALSA %s: %w", op, syscall.Errno(-rc))
}

type pcmStream struct {
	api                 *alsaAPI
	handle              uintptr
	avail, delay, heard int64
	prime               int64
	started             bool
}

func openPCM(name string, rate int) (stream, error) {
	a, err := loadALSA()
	if err != nil {
		return nil, err
	}
	s := &pcmStream{api: a, prime: int64(rate) * 30 / 1000}
	const playback, nonblock, floatLE, interleaved = 0, 1, 14, 3
	if rc := a.open(&s.handle, name, playback, nonblock); rc < 0 {
		return nil, alsaError("open", int64(rc))
	}
	if rc := a.params(s.handle, floatLE, interleaved, 2, uint32(rate), 1, 40000); rc < 0 {
		return nil, errors.Join(alsaError("set_params", int64(rc)), s.close())
	}
	return s, nil
}
func (s *pcmStream) poll(sent int64) (int64, int, error) {
	const prepared, running = 2, 3
	state := s.api.state(s.handle)
	rc := s.api.availDelay(s.handle, &s.avail, &s.delay)
	if rc == -int32(syscall.EAGAIN) || rc == -int32(syscall.EINTR) {
		return s.heard, 0, nil
	}
	if rc < 0 {
		return 0, 0, alsaError("avail_delay", int64(rc))
	}
	// PREPARED can report zero delay before the start threshold is crossed.
	// Never turn an xrun or a reset into a fictitious natural end.
	switch state {
	case running:
		s.started = true
		if s.delay < 0 {
			return 0, 0, ErrClock
		}
		s.heard = max(s.heard, sent-s.delay)
	case prepared:
		// Some plugins (notably null) consume each short write without
		// accumulating enough padding for ALSA's automatic start threshold.
		if s.started {
			return 0, 0, ErrClock
		}
		if sent > 0 && (sent >= s.prime || s.avail == 0) {
			if rc := s.api.start(s.handle); rc < 0 {
				return 0, 0, alsaError("start", int64(rc))
			}
			s.started = true
			return s.heard, 0, nil
		}
	default:
		return 0, 0, fmt.Errorf("native: ALSA playback state %d", state)
	}
	return s.heard, int(s.avail), nil
}
func (s *pcmStream) write(p []float32) (int, error) {
	n := s.api.writei(s.handle, &p[0], uint64(len(p)/2))
	if n == -int64(syscall.EAGAIN) || n == -int64(syscall.EINTR) {
		return 0, nil
	}
	if n < 0 {
		return 0, alsaError("writei", n)
	}
	return int(n), nil
}
func (s *pcmStream) close() error { return alsaError("close", int64(s.api.close(s.handle))) }
