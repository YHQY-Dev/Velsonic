package dsp

import (
	"math"
	"testing"
)

func TestCenterResponse(t *testing.T) {
	plan, err := Compile(48000, []Band{{12000, 1, 6}})
	if err != nil {
		t.Fatal(err)
	}
	eq := plan.New(1)
	var impulse [1024]float32
	impulse[0] = 1
	eq.Process(impulse[:])
	var dc, real, imag float64
	for i, v := range impulse {
		dc += float64(v)
		switch i % 4 {
		case 0:
			real += float64(v)
		case 1:
			imag -= float64(v)
		case 2:
			real -= float64(v)
		case 3:
			imag += float64(v)
		}
	}
	if math.Abs(dc-1) > 1e-6 || math.Abs(20*math.Log10(math.Hypot(real, imag))-6) > 1e-5 {
		t.Fatal(dc, real, imag)
	}
	fresh := plan.New(1)
	var zero [4]float32
	fresh.Process(zero[:])
	if zero != [4]float32{} {
		t.Fatal(zero)
	}
	if _, err := Compile(48000, make([]Band, 33)); err == nil {
		t.Fatal("unbounded bands")
	}
}
func BenchmarkEQ10Stereo256(b *testing.B) {
	var bands [10]Band
	for i := range bands {
		bands[i] = Band{float64(int(32) << uint(i)), 1, -3}
	}
	plan, err := Compile(48000, bands[:])
	if err != nil {
		b.Fatal(err)
	}
	eq := plan.New(2)
	var data [512]float32
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		data[0] = 1
		eq.Process(data[:])
	}
}
