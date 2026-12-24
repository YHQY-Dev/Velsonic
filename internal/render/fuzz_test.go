package render

import (
	"io"
	"slices"
	"testing"

	"github.com/YHQY-Dev/velsonic/internal/pcm"
	"github.com/YHQY-Dev/velsonic/internal/resample"
)

type fragmented struct {
	data        []float32
	step        int
	separateEOF bool
}

func (*fragmented) Info() pcm.Format {
	return pcm.Format{SampleRate: 48000, Channels: 2, TotalFrames: -1}
}
func (s *fragmented) Read(dst []float32) (int, error) {
	n := copy(dst[:min(len(dst), s.step)], s.data)
	s.data = s.data[n:]
	if len(s.data) == 0 && (!s.separateEOF || n == 0) {
		return n, io.EOF
	}
	return n, nil
}

func FuzzGaplessChunks(f *testing.F) {
	f.Add([]byte{}, uint8(0), uint8(0), uint8(0), false)
	f.Add([]byte{1, 2, 3, 4, 5, 6, 7}, uint8(1), uint8(0), uint8(1), true)
	f.Add(make([]byte, 1030), uint8(200), uint8(254), uint8(2), false)
	f.Add(make([]byte, 1030), uint8(20), uint8(7), uint8(6), true)
	f.Fuzz(func(t *testing.T, data []byte, cut, chunk, mode uint8, separate bool) {
		data = data[:min(len(data), 2048)]
		samples := make([]float32, len(data))
		for i, x := range data {
			samples[i] = float32(int8(x)) / 32
		}
		split := 2 * (int(cut) % (len(samples)/2 + 1))
		rate := [...]int{48000, 32000, 64000, 96000}[mode%4]
		frames := (len(samples)/2*rate + 47999) / 48000
		drain := func(block int, tracks ...pcm.Source) []float32 {
			out, err := New(tracks, rate, nil, 1, resample.Quality(mode>>2&1))
			if err != nil {
				t.Fatal(err)
			}
			var result []float32
			buf := make([]float32, block)
			for {
				n, err := out.ReadBlock(buf)
				result = append(result, buf[:n]...)
				if len(result) > 2*frames || n == 0 && err == nil {
					t.Fatal("invalid progress", len(result), n)
				}
				if err != nil {
					want := io.EOF
					if len(samples)%2 != 0 {
						want = io.ErrUnexpectedEOF
					}
					if err != want || len(result) != 2*frames {
						t.Fatal(err, len(result), frames)
					}
					return result
				}
			}
		}
		want := drain(512, &fragmented{samples, 512, false})
		got := drain(1+int(mode), &fragmented{samples[:split], 1 + int(chunk), separate}, &fragmented{nil, 1, true}, &fragmented{samples[split:], 1 + int(chunk), !separate})
		if !slices.Equal(got, want) {
			t.Fatal("chunk boundaries changed PCM")
		}
	})
}
