package sofab

// The parts of the float array paths that no wire test can reach on its own: the
// NaN test over a block, whose false positive only costs speed, the block size,
// the path of a big-endian host and what a pooled decoder keeps. They live in
// package sofab because all of them are unexported.

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"
)

// A NaN anywhere must be seen, and ordinary data must not be taken for one: that
// would only cost speed, so nothing else would notice it.
func TestMayHoldNaN(t *testing.T) {
	inf := math.Inf(1)
	near := []float64{0, math.Copysign(0, -1), 1.5, 5e-324, -1e30, inf, -inf}
	for _, n := range []int{8, 16, 24, scanBlock} {
		for _, v := range near {
			a32, a64 := make([]float32, n), make([]float64, n)
			for i := range a32 {
				a32[i], a64[i] = float32(v), v
			}
			if mayHoldNaN(a32) || mayHoldNaN(a64) {
				t.Errorf("%d times %v is taken for a NaN", n, v)
			}
			for at := range a32 {
				for _, neg := range []uint64{0, 1} {
					for _, p := range []uint32{0x7F800001, 0x7FC00000, 0x7FFFFFFF} {
						a32[at] = math.Float32frombits(p | uint32(neg)<<31)
						if !mayHoldNaN(a32) {
							t.Fatalf("fp32 %#x at %d of %d among %v is missed", p, at, n, v)
						}
					}
					for _, p := range []uint64{0x7FF0000000000001, 0x7FF8000000000000, 1<<63 - 1} {
						a64[at] = math.Float64frombits(p | neg<<63)
						if !mayHoldNaN(a64) {
							t.Fatalf("fp64 %#x at %d of %d among %v is missed", p, at, n, v)
						}
					}
				}
				a32[at], a64[at] = float32(v), v
			}
		}
	}
	// Sums that overflow in both directions, or meet both infinities, may answer
	// either way; the bytes are what counts (TestFloatBlockBorders).
}

// Every length across the thresholds, with a NaN, both infinities, -0.0 and the
// largest values at the borders of a block, against one element at a time.
func TestFloatBlockBorders(t *testing.T) {
	probes := []uint64{0x7FF0000000000001, 0xFFFFFFFFFFFFFFFF, 0x7FF0000000000000, 0xFFF0000000000000,
		1 << 63, 0x7FEFFFFFFFFFFFFF, 0xFFEFFFFFFFFFFFFF, 1}
	probes32 := []uint32{0x7F800001, 0xFFFFFFFF, 0x7F800000, 0xFF800000,
		1 << 31, 0x7F7FFFFF, 0xFF7FFFFF, 1}
	for n := 0; n <= 2*scanBlock+17; n++ {
		at := map[int]bool{0: true, 7: true, 8: true, n / 2: true, n - 1: true,
			scanBlock - 1: true, scanBlock: true, 2*scanBlock - 1: true, 2 * scanBlock: true}
		for k := range probes {
			a32, a64 := make([]float32, n), make([]float64, n)
			var w32, w64 []byte
			for i := range a32 {
				a32[i], a64[i] = float32(i)+0.25, float64(i)-0.25
				if at[i] { // neighbouring probes differ, so both infinities meet
					a32[i] = math.Float32frombits(probes32[(k+i)%len(probes)])
					a64[i] = math.Float64frombits(probes[(k+i)%len(probes)])
				}
				w32 = binary.LittleEndian.AppendUint32(w32, canonBits32(a32[i]))
				w64 = binary.LittleEndian.AppendUint64(w64, canonBits64(a64[i]))
			}
			for _, size := range []int{MinOutputBuffer, 150, 5000} {
				var out bytes.Buffer
				e, err := NewEncoderSink(make([]byte, size), 0, func(_ *Encoder, b []byte) error {
					out.Write(b)
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				e.WriteFloat32Array(1, a32)
				e.Flush()
				if !bytes.HasSuffix(out.Bytes(), w32) {
					t.Fatalf("fp32, %d elements, set %d, buffer %d: wrong payload", n, k, size)
				}
				out.Reset()
				e.WriteFloat64Array(1, a64)
				if err := e.Flush(); err != nil {
					t.Fatal(err)
				}
				if !bytes.HasSuffix(out.Bytes(), w64) {
					t.Fatalf("fp64, %d elements, set %d, buffer %d: wrong payload", n, k, size)
				}
			}
		}
	}
}

// A decoder goes back to the pool without a reference to the caller's objects,
// however the message ended.
func TestReleasedDecoderHoldsNothing(t *testing.T) {
	for _, msg := range [][]byte{
		{},                             // complete
		{0x06, 0x0E, 0x06},             // ends three sequences deep
		{0x06, 0x0E, 0x07, 0x06, 0xFF}, // ends inside a header
		{0x06, 0x02, 0x07},             // fails inside a sequence
		{0x06, 0x0D, 0x02, 0x20, 1, 2}, // ends inside a stored float array
	} {
		d := &Decoder{}
		d.init(storeAll{}, newLimits(nil))
		d.Feed(msg)
		d.release()
		if d.top != nil || d.err != nil || d.dst32 != nil || d.dst64 != nil {
			t.Errorf("% x: a reference is left behind", msg)
		}
		for i, v := range d.stack {
			if v != nil {
				t.Errorf("% x: the visitor at depth %d is left behind", msg, i)
			}
		}
	}
}

type storeAll struct{ VisitorBase }

func (storeAll) BeginSequence(ID) (Visitor, error) { return storeAll{}, nil }
func (storeAll) ArrayFloat32Dest(ID) *[]float32    { return new([]float32) }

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
	var b32, b64 bytes.Buffer
	for i := range a32 {
		binary.Write(&b32, binary.LittleEndian, a32[i])
		binary.Write(&b64, binary.LittleEndian, a64[i])
	}
	if got := appendFloats32(nil, b32.Bytes()); !BitsEqual(got, a32) {
		t.Errorf("fp32 read as %v", got)
	}
	if got := appendFloats64(nil, b64.Bytes()); !BitsEqual(got, a64) {
		t.Errorf("fp64 read as %v", got)
	}
}
