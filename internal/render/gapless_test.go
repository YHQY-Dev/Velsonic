// Adapted from Velora v1.4.0 (Apache-2.0); see NOTICE.
package render

import (
	"io"
	"testing"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
)

func TestGaplessClock(t *testing.T) {
	p := make([]float32, 4094)
	for i := range p {
		p[i] = float32(i%37) / 37
	}
	want := render(t, &samples{44100, 2, p}, 48000, nil)
	tracks := []pcm.Source{&samples{44100, 2, p[:202]}, &samples{44100, 2, nil}, &samples{44100, 2, p[202:1980]}, &samples{44100, 2, p[1980:]}}
	out, e := New(tracks, 48000, nil, 1, 0)
	if e != nil {
		t.Fatal(e)
	}
	got := make([]float32, len(want)+1)
	n, e := out.Read(got)
	if n != len(want) || e != io.EOF {
		t.Fatal(n, e)
	}
	for i, x := range want {
		if x != got[i] {
			t.Fatal("boundary mismatch", i)
		}
	}
	tracks[1] = &samples{48000, 2, nil}
	if _, e = New(tracks, 48000, nil, 1, 0); e != pcm.ErrFormat {
		t.Fatal(e)
	}
	tracks[1] = &samples{44100, 2, p[:1]}
	out, e = New(tracks, 48000, nil, 1, 0)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = out.Read(got); e != io.ErrUnexpectedEOF {
		t.Fatal(e)
	}
}
