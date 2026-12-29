package sofab_test

// Floats on the wire (CORELIB_PLAN §4.6, §6.5).
//
// Every float keeps its exact bits, except NaN: a NaN is one value with one
// encoding, 0x7FC00000 (fp32) or 0x7FF8000000000000 (fp64). An encoder writes
// every NaN that way, whatever its sign, kind or payload; a decoder accepts
// every NaN pattern and delivers a NaN.
//
// §6.5 makes the test normative and spells out its axes, all covered below:
// encode and decode, fp32 and fp64, a scalar AND an array position. It lives
// here rather than in the shared vectors because JSON cannot represent NaN.
//
// Everything on the wire is compared as BIT PATTERNS, never ==: NaN != NaN, and
// == cannot tell -0 from +0.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math"
	"testing"

	sofab "github.com/sofa-buffers/corelib-go"
)

// bits is the value handed to the encoder, wire what must come out.
var bitProbes32 = []struct {
	name       string
	bits, wire uint32
}{
	{"canonical NaN", 0x7FC00000, 0x7FC00000},
	{"quiet NaN with payload", 0x7FC00001, 0x7FC00000},
	{"signaling NaN", 0x7F800001, 0x7FC00000},
	{"signaling NaN, all payload bits", 0x7FBFFFFF, 0x7FC00000},
	{"negative quiet NaN", 0xFFC00000, 0x7FC00000},
	{"negative signaling NaN", 0xFF800001, 0x7FC00000},
	{"all bits set", 0xFFFFFFFF, 0x7FC00000},
	{"+0", 0x00000000, 0x00000000},
	{"-0", 0x80000000, 0x80000000},
	{"+inf", 0x7F800000, 0x7F800000},
	{"-inf", 0xFF800000, 0xFF800000},
	{"smallest subnormal", 0x00000001, 0x00000001},
	{"largest finite", 0x7F7FFFFF, 0x7F7FFFFF},
	{"largest negative finite", 0xFF7FFFFF, 0xFF7FFFFF},
}

var bitProbes64 = []struct {
	name       string
	bits, wire uint64
}{
	{"canonical NaN", 0x7FF8000000000000, 0x7FF8000000000000},
	{"quiet NaN with payload (math.NaN)", 0x7FF8000000000001, 0x7FF8000000000000},
	{"signaling NaN, low word only", 0x7FF0000000000001, 0x7FF8000000000000},
	{"signaling NaN, high word only", 0x7FF0000100000000, 0x7FF8000000000000},
	{"negative quiet NaN", 0xFFF8000000000000, 0x7FF8000000000000},
	{"negative signaling NaN", 0xFFF0000000000001, 0x7FF8000000000000},
	{"all bits set", 0xFFFFFFFFFFFFFFFF, 0x7FF8000000000000},
	{"+0", 0x0000000000000000, 0x0000000000000000},
	{"-0", 0x8000000000000000, 0x8000000000000000},
	{"+inf", 0x7FF0000000000000, 0x7FF0000000000000},
	{"-inf", 0xFFF0000000000000, 0xFFF0000000000000},
	{"smallest subnormal", 0x0000000000000001, 0x0000000000000001},
	{"largest finite", 0x7FEFFFFFFFFFFFFF, 0x7FEFFFFFFFFFFFFF},
	{"largest negative finite", 0xFFEFFFFFFFFFFFFF, 0xFFEFFFFFFFFFFFFF},
}

// wire32 is the probe message with the payload bits put there by hand, so a
// pattern the encoder never writes still reaches the decoder.
func wire32(bits uint32) []byte {
	b := []byte{1<<3 | 2, 4 << 3}
	b = binary.LittleEndian.AppendUint32(b, bits)
	b = append(b, 2<<3|5, 1, 4<<3)
	return binary.LittleEndian.AppendUint32(b, bits)
}

func wire64(bits uint64) []byte {
	b := []byte{1<<3 | 2, 8<<3 | 1}
	b = binary.LittleEndian.AppendUint64(b, bits)
	b = append(b, 2<<3|5, 1, 8<<3|1)
	return binary.LittleEndian.AppendUint64(b, bits)
}

// The message every probe is carried in: the same value at a scalar position
// (id 1) and as an array element (id 2), which are the two positions §6.5 names.
func encodeF32Probe(t *testing.T, f float32) []byte {
	t.Helper()
	var buf bytes.Buffer
	e := sofab.NewEncoder(&buf)
	e.WriteFloat32(1, f)
	e.WriteFloat32Array(2, []float32{f})
	if err := e.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	return buf.Bytes()
}

func encodeF64Probe(t *testing.T, f float64) []byte {
	t.Helper()
	var buf bytes.Buffer
	e := sofab.NewEncoder(&buf)
	e.WriteFloat64(1, f)
	e.WriteFloat64Array(2, []float64{f})
	if err := e.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	return buf.Bytes()
}

// f32Capture takes the scalar and the array element back out of a visitor walk.
type f32Capture struct {
	baseV
	scalar, elem float32
	sawS, sawA   bool
}

func (c *f32Capture) Float32(_ sofab.ID, v float32) error {
	c.scalar, c.sawS = v, true
	return nil
}

func (c *f32Capture) Float32Array(_ sofab.ID, a []float32) error {
	if len(a) != 1 {
		return errors.New("expected a one-element array")
	}
	c.elem, c.sawA = a[0], true
	return nil
}

type f64Capture struct {
	baseV
	scalar, elem float64
	sawS, sawA   bool
}

func (c *f64Capture) Float64(_ sofab.ID, v float64) error {
	c.scalar, c.sawS = v, true
	return nil
}

func (c *f64Capture) Float64Array(_ sofab.ID, a []float64) error {
	if len(a) != 1 {
		return errors.New("expected a one-element array")
	}
	c.elem, c.sawA = a[0], true
	return nil
}

// The decode surfaces this package exposes. §6.5 requires the guarantee on every
// one of them — a guard added to a single surface is the defect class the clause
// exists to prevent, so each is driven separately rather than trusting that they
// share a path.
var f32Surfaces = []struct {
	name   string
	decode func(t *testing.T, raw []byte) (scalar, elem float32)
}{
	{"AcceptBytes", func(t *testing.T, raw []byte) (float32, float32) {
		t.Helper()
		c := &f32Capture{}
		if err := acceptBytes(raw, c); err != nil {
			t.Fatalf("AcceptBytes: %v", err)
		}
		if !c.sawS || !c.sawA {
			t.Fatal("AcceptBytes: scalar or array not delivered")
		}
		return c.scalar, c.elem
	}},
	{"Feed", func(t *testing.T, raw []byte) (float32, float32) {
		t.Helper()
		c := &f32Capture{}
		if err := feedIn(raw, 0, c); err != nil {
			t.Fatalf("Accept: %v", err)
		}
		if !c.sawS || !c.sawA {
			t.Fatal("Accept: scalar or array not delivered")
		}
		return c.scalar, c.elem
	}},
	{"Feed/1-byte", func(t *testing.T, raw []byte) (float32, float32) {
		t.Helper()
		c := &f32Capture{}
		if err := feedIn(raw, 1, c); err != nil {
			t.Fatalf("Feed: %v", err)
		}
		if !c.sawS || !c.sawA {
			t.Fatal("Feed: scalar or array not delivered")
		}
		return c.scalar, c.elem
	}},
}

// same32 reports whether got is what a decoder may deliver for the wire bits:
// exactly those bits, or any NaN for a NaN.
func same32(got float32, bits uint32) bool {
	if bits&0x7FFFFFFF > 0x7F800000 {
		return got != got
	}
	return math.Float32bits(got) == bits
}

func same64(got float64, bits uint64) bool {
	if bits&0x7FFFFFFFFFFFFFFF > 0x7FF0000000000000 {
		return got != got
	}
	return math.Float64bits(got) == bits
}

// Every value is encoded to its one pattern at both positions.
func TestFloat32WireBits(t *testing.T) {
	for _, p := range bitProbes32 {
		t.Run(p.name, func(t *testing.T) {
			if raw := encodeF32Probe(t, math.Float32frombits(p.bits)); !bytes.Equal(raw, wire32(p.wire)) {
				t.Errorf("encoded % x, want % x", raw, wire32(p.wire))
			}
		})
	}
}

func TestFloat64WireBits(t *testing.T) {
	for _, p := range bitProbes64 {
		t.Run(p.name, func(t *testing.T) {
			if raw := encodeF64Probe(t, math.Float64frombits(p.bits)); !bytes.Equal(raw, wire64(p.wire)) {
				t.Errorf("encoded % x, want % x", raw, wire64(p.wire))
			}
		})
	}
}

// Every pattern is accepted on every decode surface, and decode → re-encode
// writes the canonical bytes.
func TestFloat32DecodeAcceptsEveryPattern(t *testing.T) {
	for _, p := range bitProbes32 {
		t.Run(p.name, func(t *testing.T) {
			for _, s := range f32Surfaces {
				t.Run(s.name, func(t *testing.T) {
					scalar, elem := s.decode(t, wire32(p.bits))
					for _, got := range []float32{scalar, elem} {
						if !same32(got, p.bits) {
							t.Errorf("decoded %#08x from wire bits %#08x", math.Float32bits(got), p.bits)
						}
						if again := encodeF32Probe(t, got); !bytes.Equal(again, wire32(p.wire)) {
							t.Errorf("re-encoded % x, want % x", again, wire32(p.wire))
						}
					}
				})
			}
		})
	}
}

func TestFloat64DecodeAcceptsEveryPattern(t *testing.T) {
	for _, p := range bitProbes64 {
		t.Run(p.name, func(t *testing.T) {
			for _, s := range []struct {
				name   string
				decode func(raw []byte, c *f64Capture) error
			}{
				{"AcceptBytes", func(raw []byte, c *f64Capture) error { return acceptBytes(raw, c) }},
				{"Feed", func(raw []byte, c *f64Capture) error { return feedIn(raw, 0, c) }},
				{"Feed/1-byte", func(raw []byte, c *f64Capture) error { return feedIn(raw, 1, c) }},
			} {
				t.Run(s.name, func(t *testing.T) {
					c := &f64Capture{}
					if err := s.decode(wire64(p.bits), c); err != nil {
						t.Fatal(err)
					}
					if !c.sawS || !c.sawA {
						t.Fatal("scalar or array not delivered")
					}
					for _, got := range []float64{c.scalar, c.elem} {
						if !same64(got, p.bits) {
							t.Errorf("decoded %#016x from wire bits %#016x", math.Float64bits(got), p.bits)
						}
						if again := encodeF64Probe(t, got); !bytes.Equal(again, wire64(p.wire)) {
							t.Errorf("re-encoded % x, want % x", again, wire64(p.wire))
						}
					}
				})
			}
		})
	}
}

// All probes in one array: a NaN never disturbs its neighbours, and a buffer too
// small for the payload produces the same bytes.
func TestFloatArraysMixNaNAndOrdinaryValues(t *testing.T) {
	var in32 []float32
	var in64 []float64
	want32 := []byte{1<<3 | 5, byte(len(bitProbes32)), 4 << 3}
	want64 := []byte{1<<3 | 5, byte(len(bitProbes64)), 8<<3 | 1}
	for _, p := range bitProbes32 {
		in32 = append(in32, math.Float32frombits(p.bits))
		want32 = binary.LittleEndian.AppendUint32(want32, p.wire)
	}
	for _, p := range bitProbes64 {
		in64 = append(in64, math.Float64frombits(p.bits))
		want64 = binary.LittleEndian.AppendUint64(want64, p.wire)
	}
	for _, size := range []int{sofab.MinOutputBuffer, 21, 33, 4096} {
		got32 := encodeThrough(t, size, func(e *sofab.Encoder) error { return e.WriteFloat32Array(1, in32) })
		got64 := encodeThrough(t, size, func(e *sofab.Encoder) error { return e.WriteFloat64Array(1, in64) })
		if !bytes.Equal(got32, want32) {
			t.Errorf("buffer %d: fp32 % x, want % x", size, got32, want32)
		}
		if !bytes.Equal(got64, want64) {
			t.Errorf("buffer %d: fp64 % x, want % x", size, got64, want64)
		}
	}
}

// encodeThrough writes one field through a caller-supplied buffer of size bytes
// that is drained whenever it fills.
func encodeThrough(t *testing.T, size int, write func(e *sofab.Encoder) error) []byte {
	t.Helper()
	var out bytes.Buffer
	e, err := sofab.NewEncoderSink(make([]byte, size), 0, func(_ *sofab.Encoder, b []byte) error {
		out.Write(b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := write(e); err != nil {
		t.Fatal(err)
	}
	if err := e.Flush(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// The scalar writers through the smallest buffer an encoder accepts.
func TestFloatScalarsThroughTheSmallestBuffer(t *testing.T) {
	for _, p := range bitProbes32 {
		got := encodeThrough(t, sofab.MinOutputBuffer, func(e *sofab.Encoder) error {
			return e.WriteFloat32(1, math.Float32frombits(p.bits))
		})
		if want := wire32(p.wire)[:6]; !bytes.Equal(got, want) {
			t.Errorf("fp32 %s: % x, want % x", p.name, got, want)
		}
	}
	for _, p := range bitProbes64 {
		got := encodeThrough(t, sofab.MinOutputBuffer, func(e *sofab.Encoder) error {
			return e.WriteFloat64(1, math.Float64frombits(p.bits))
		})
		if want := wire64(p.wire)[:10]; !bytes.Equal(got, want) {
			t.Errorf("fp64 %s: % x, want % x", p.name, got, want)
		}
	}
}

// The array writers take a different path for a short run, for a long one without
// a NaN and for a long one that holds a NaN. Every probe therefore visits every
// position of arrays on both sides of those limits, among neighbours the NaN test
// is most likely to mistake for one.
func TestFloatArrayProbeAtEveryPosition(t *testing.T) {
	near32 := []uint32{0x7F800000, 0xFF800000, 0x7F7FFFFF, 0xFF7FFFFF, 0x80000000, 1, 0x12345678}
	near64 := []uint64{0x7FF0000000000000, 0xFFF0000000000000, 0x7FEFFFFFFFFFFFFF,
		0xFFEFFFFFFFFFFFFF, 0x8000000000000000, 1, 0x123456789ABCDEF0}
	for _, n := range []int{1, 2, 3, 4, 5, 7, 8, 15, 16, 17, 23, 41} {
		for _, size := range []int{sofab.MinOutputBuffer, 27, 75, 133, 4096} {
			for at := 0; at < n; at++ {
				for _, p := range bitProbes32 {
					a := make([]float32, n)
					want := []byte{1<<3 | 5, byte(n), 4 << 3}
					for i := range a {
						in, out := near32[i%len(near32)], near32[i%len(near32)]
						if i == at {
							in, out = p.bits, p.wire
						}
						a[i] = math.Float32frombits(in)
						want = binary.LittleEndian.AppendUint32(want, out)
					}
					got := encodeThrough(t, size, func(e *sofab.Encoder) error { return e.WriteFloat32Array(1, a) })
					if !bytes.Equal(got, want) {
						t.Fatalf("fp32 n=%d buffer=%d %s at %d:\n got % x\nwant % x", n, size, p.name, at, got, want)
					}
				}
				for _, p := range bitProbes64 {
					a := make([]float64, n)
					want := []byte{1<<3 | 5, byte(n), 8<<3 | 1}
					for i := range a {
						in, out := near64[i%len(near64)], near64[i%len(near64)]
						if i == at {
							in, out = p.bits, p.wire
						}
						a[i] = math.Float64frombits(in)
						want = binary.LittleEndian.AppendUint64(want, out)
					}
					got := encodeThrough(t, size, func(e *sofab.Encoder) error { return e.WriteFloat64Array(1, a) })
					if !bytes.Equal(got, want) {
						t.Fatalf("fp64 n=%d buffer=%d %s at %d:\n got % x\nwant % x", n, size, p.name, at, got, want)
					}
				}
			}
		}
	}
}

// A long array is written in several blocks. Every bit pattern of the payload is
// spread over the whole range, so ordinary values and NaNs of every kind mix.
func TestLongFloatArrayWireBits(t *testing.T) {
	const n = 3001
	a32, a64 := fp32Payload(n), fp64Payload(n)
	clean32, clean64 := make([]float32, n), make([]float64, n)
	for i := range clean32 {
		clean32[i], clean64[i] = float32(i)+0.5, -float64(i)-0.5
	}
	for _, tc := range []struct {
		name string
		a32  []float32
		a64  []float64
	}{{"with NaNs", a32, a64}, {"without a NaN", clean32, clean64}} {
		want32 := append(binary.AppendUvarint([]byte{1<<3 | 5}, n), 4<<3)
		want64 := append(binary.AppendUvarint([]byte{1<<3 | 5}, n), 8<<3|1)
		nans := 0
		for i := range tc.a32 {
			b32, b64 := math.Float32bits(tc.a32[i]), math.Float64bits(tc.a64[i])
			if tc.a32[i] != tc.a32[i] {
				b32, nans = 0x7FC00000, nans+1
			}
			if tc.a64[i] != tc.a64[i] {
				b64, nans = 0x7FF8000000000000, nans+1
			}
			want32 = binary.LittleEndian.AppendUint32(want32, b32)
			want64 = binary.LittleEndian.AppendUint64(want64, b64)
		}
		if (nans != 0) != (tc.name == "with NaNs") {
			t.Fatalf("precondition, %s: the arrays hold %d NaNs", tc.name, nans)
		}
		for _, size := range []int{sofab.MinOutputBuffer, 512, 4096, 5001, 65536} {
			if got := encodeThrough(t, size, func(e *sofab.Encoder) error { return e.WriteFloat32Array(1, tc.a32) }); !bytes.Equal(got, want32) {
				t.Errorf("%s, buffer %d: fp32 bytes differ", tc.name, size)
			}
			if got := encodeThrough(t, size, func(e *sofab.Encoder) error { return e.WriteFloat64Array(1, tc.a64) }); !bytes.Equal(got, want64) {
				t.Errorf("%s, buffer %d: fp64 bytes differ", tc.name, size)
			}
		}
	}
}

// Writing floats allocates nothing, whichever path an array takes.
func TestFloatWritesDoNotAllocate(t *testing.T) {
	a32, a64 := fp32Payload(1000), fp64Payload(1000)
	e, err := sofab.NewEncoderSink(make([]byte, 512), 0, func(*sofab.Encoder, []byte) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if n := testing.AllocsPerRun(100, func() {
		e.WriteFloat32(1, a32[0])
		e.WriteFloat64(2, a64[0])
		for _, n := range []int{5, 1000} {
			e.WriteFloat32Array(3, a32[:n])
			e.WriteFloat64Array(4, a64[:n])
		}
	}); n != 0 {
		t.Errorf("%v allocations per message, want 0", n)
	}
	if err := e.Err(); err != nil {
		t.Fatal(err)
	}
}
