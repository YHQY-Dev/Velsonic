//go:build ((linux && !android) || (darwin && !ios)) && (amd64 || arm64)

package native_test

import (
	"io"
	"os"
	"runtime"
	"testing"
	"time"

	v "github.com/YHQY-Dev/velsonic"
	"github.com/YHQY-Dev/velsonic/native"
)

type silence struct{ left int }

func (*silence) Info() v.Format {
	return v.Format{SampleRate: 48000, Channels: 2, Layout: "FL FR", TotalFrames: 24000}
}
func (s *silence) Read(p []float32) (int, error) {
	n := min(len(p), s.left)
	clear(p[:n])
	s.left -= n
	if s.left == 0 {
		return n, io.EOF
	}
	return n, nil
}

func TestOutput(t *testing.T) {
	real := os.Getenv("VELSONIC_NATIVE_TEST") == "1"
	name := ""
	if !real {
		if runtime.GOOS != "linux" || os.Getenv("VELSONIC_ALSA_NULL_TEST") != "1" {
			t.Skip("requires an explicitly enabled endpoint")
		}
		name = "null"
	}
	d, err := native.Open(name, 48000)
	if err != nil {
		t.Fatal(err)
	}
	e, err := v.NewEngine(d)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	p, err := e.NewPlayer(&silence{left: 48000}, v.Options{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := p.Play(); err != nil {
		t.Fatal(err)
	}
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		st := p.Status()
		if st.Err != nil {
			t.Fatal(st.Err)
		}
		if st.State == v.Ended {
			if st.Position != 24000 || real && time.Since(start) < 400*time.Millisecond {
				t.Fatal(st, time.Since(start))
			}
			break
		}
		select {
		case <-p.Changes():
		case <-timeout.C:
			t.Fatal(p.Status())
		}
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
}
