package wasapi

import "testing"

// Model a queue as a numbered sequence of interleaved samples. A failed
// release does not commit to hardware, but the engine cannot be rewound.
func FuzzQueueHandoff(f *testing.F) {
	f.Add([]byte{15, 0x86, 8, 0x4a, 3, 0xfa, 0x5f, 9, 1, 0x8f, 0xcf, 7})
	f.Add([]byte{0x40, 0x41, 0x42, 0xc0, 0xc1, 0x10, 0x8f, 0x1f, 0x9f})
	f.Fuzz(func(t *testing.T, ops []byte) {
		const capacity = 17
		for _, channels := range []int{1, 2, 6} {
			q := newQueue(capacity, channels)
			buf := make([]float32, capacity*channels)
			var heard, sent, end, base int64
			for i, b := range ops[:min(len(ops), 2048)] {
				n := int64(b&31) + 1
				switch b >> 6 {
				case 0, 1:
					n = min(n, capacity-(sent-heard))
					dst := buf[:int(n)*channels]
					err := q.fill(dst, func(fresh []float32, at int64) error {
						if at != heard || int64(len(fresh)) != max(0, sent+n-end)*int64(channels) {
							t.Fatalf("step %d: wrong engine span", i)
						}
						for j := range fresh {
							fresh[j] = float32(end*int64(channels) + int64(j) + 1)
						}
						end += int64(len(fresh) / channels)
						return nil
					})
					if err != nil {
						t.Fatal(i, err)
					}
					for j, v := range dst {
						if v != float32(sent*int64(channels)+int64(j)+1) {
							t.Fatalf("step %d: replay mismatch at %d", i, j)
						}
					}
					if b>>6 == 0 {
						sent += n
						q.sent += n
					} else {
						q.restart()
						sent, base = heard, heard
					}
				case 2:
					heard = min(sent, heard+n)
					// Clock-only notifications can occur between device pulls.
					if err := q.present(uint64(heard-base)*8, 384000, 48000, int(sent-heard)); err != nil {
						t.Fatal(i, err)
					}
				case 3:
					q.restart()
					sent, base = heard, heard
				}
				if q.heard != heard || q.sent != sent || q.end != end || end-heard > capacity {
					t.Fatalf("step %d: got %d/%d/%d want %d/%d/%d", i, q.heard, q.sent, q.end, heard, sent, end)
				}
			}
		}
	})
}
