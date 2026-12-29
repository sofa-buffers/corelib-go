package sofab

// The two parts of the float array writers that no wire test can reach on its
// own: holdsNaN32 / holdsNaN64, whose false positive only costs speed, and the
// path of a big-endian host. They live in package sofab because both are
// unexported.

import (
	"bytes"
	"math"
	"testing"
	"unsafe"
)

func TestHoldsNaNIsExact(t *testing.T) {
	// Every neighbour the word-wise addition could mistake for a NaN, or carry
	// out of, beside every probe.
	bits32 := []uint32{0, 1, 0x7F7FFFFF, 0x7F800000, 0x7F800001, 0x7FC00000, 0x7FFFFFFF}
	bits64 := []uint64{0, 1, 0x7FEFFFFFFFFFFFFF, 0x7FF0000000000000, 0x7FF0000000000001,
		0x7FF0000100000000, 0x7FF8000000000000, 0x7FFFFFFFFFFFFFFF}
	for _, neg := range []uint32{0, 1} {
		for at := 0; at < 16; at++ {
			for _, p := range bits32 {
				for _, near := range []uint32{0, 0x80000000, 0x7F800000, 0xFF800000} {
					a := make([]float32, 16)
					for i := range a {
						a[i] = math.Float32frombits(near)
					}
					a[at] = math.Float32frombits(p | neg<<31)
					if got, want := holdsNaN32(unsafe.Slice((*byte)(unsafe.Pointer(&a[0])), 64)), p > 0x7F800000; got != want {
						t.Fatalf("holdsNaN32 = %v with %#x at %d among %#x", got, p|neg<<31, at, near)
					}
				}
			}
		}
		for at := 0; at < 8; at++ {
			for _, p := range bits64 {
				for _, near := range []uint64{0, 1 << 63, 0x7FF0000000000000, 0xFFF0000000000000} {
					a := make([]float64, 8)
					for i := range a {
						a[i] = math.Float64frombits(near)
					}
					a[at] = math.Float64frombits(p | uint64(neg)<<63)
					if got, want := holdsNaN64(unsafe.Slice((*byte)(unsafe.Pointer(&a[0])), 64)), p > 0x7FF0000000000000; got != want {
						t.Fatalf("holdsNaN64 = %v with %#x at %d among %#x", got, p|uint64(neg)<<63, at, near)
					}
				}
			}
		}
	}
}

// A big-endian host may not copy the slice, so it always writes element by
// element. The bytes are the same.
func TestFloatArraysOnABigEndianHost(t *testing.T) {
	a32, a64 := make([]float32, 100), make([]float64, 100)
	for i := range a32 {
		a32[i], a64[i] = float32(i)+0.25, float64(i)+0.25
	}
	encode := func() []byte {
		var out bytes.Buffer
		e := NewEncoder(&out)
		e.WriteFloat32Array(1, a32)
		e.WriteFloat64Array(2, a64)
		if err := e.Flush(); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	want := encode()
	defer func(host bool) { hostLittleEndian = host }(hostLittleEndian)
	hostLittleEndian = false
	if got := encode(); !bytes.Equal(got, want) {
		t.Errorf("got % x\nwant % x", got, want)
	}
}
