package sofab_test

// Float arrays stored in blocks (sofab.Float32ArrayVisitor and its fp64 twin)
// must leave exactly what one callback per element leaves.

import (
	"errors"
	"math"
	"testing"

	sofab "github.com/sofa-buffers/corelib-go"
)

// floatRows keeps the arrays at ids 1 (fp32) and 2 (fp64), at most limit
// elements each. seen is the scalar that follows them, ends the ArrayEnd calls.
type floatRows struct {
	sofab.VisitorBase
	limit      int
	a          []float32
	b          []float64
	seen, ends int
}

func (v *floatRows) ArrayBegin(id sofab.ID, kind sofab.ArrayKind, count int) error {
	if id == 1 && kind == sofab.ArrayFp32 || id == 2 && kind == sofab.ArrayFp64 {
		if count > v.limit {
			return sofab.ErrInvalidMsg
		}
	}
	if id == 1 && kind == sofab.ArrayFp32 {
		v.a = sofab.ReuseSlice(v.a, count)
	}
	if id == 2 && kind == sofab.ArrayFp64 {
		v.b = sofab.ReuseSlice(v.b, count)
	}
	return nil
}

func (v *floatRows) ArrayFloat32(id sofab.ID, _ int, x float32) error {
	if id == 1 {
		v.a = append(v.a, x)
	}
	return nil
}

func (v *floatRows) ArrayFloat64(id sofab.ID, _ int, x float64) error {
	if id == 2 {
		v.b = append(v.b, x)
	}
	return nil
}

func (v *floatRows) ArrayEnd(sofab.ID) error { v.ends++; return nil }

func (v *floatRows) Unsigned(_ sofab.ID, x uint64) error { v.seen = int(x); return nil }

// floatBlocks is floatRows with the arrays named as destinations.
type floatBlocks struct{ floatRows }

func (v *floatBlocks) ArrayFloat32Dest(id sofab.ID) *[]float32 {
	if id == 1 {
		return &v.a
	}
	return nil
}

func (v *floatBlocks) ArrayFloat64Dest(id sofab.ID) *[]float64 {
	if id == 2 {
		return &v.b
	}
	return nil
}

// floatWire is a message with n elements in each array, probes among them, and
// a scalar behind. The payload is written raw, so a NaN keeps its own bits.
func floatWire(n int) (msg []byte, a []float32, b []float64) {
	p32 := []uint32{0x7F800001, 0xFFC01234, 0x7F800000, 0xFF800000, 1 << 31, 1}
	p64 := []uint64{0x7FF0000000000001, 0xFFF8000000001234, 0x7FF0000000000000, 0xFFF0000000000000, 1 << 63, 1}
	a, b = make([]float32, n), make([]float64, n)
	for i := range a {
		a[i], b[i] = float32(i)+0.5, float64(i)-0.5
		if i%5 == 0 {
			a[i], b[i] = math.Float32frombits(p32[i/5%6]), math.Float64frombits(p64[i/5%6])
		}
	}
	count := []byte{byte(n)}
	if n > 127 {
		count = []byte{byte(n) | 0x80, byte(n >> 7)}
	}
	msg = append(append(append(msg, 1<<3|5), count...), 4<<3|0)
	for _, x := range a {
		u := math.Float32bits(x)
		msg = append(msg, byte(u), byte(u>>8), byte(u>>16), byte(u>>24))
	}
	msg = append(append(append(msg, 2<<3|5), count...), 8<<3|1)
	for _, x := range b {
		u := math.Float64bits(x)
		msg = append(msg, byte(u), byte(u>>8), byte(u>>16), byte(u>>24),
			byte(u>>32), byte(u>>40), byte(u>>48), byte(u>>56))
	}
	return append(msg, 3<<3|0, 42), a, b
}

func TestFloatArrayDestAtEveryChunkSize(t *testing.T) {
	for _, n := range []int{0, 1, 2, 3, 4, 5, 7, 8, 9, 16, 17, 33, 300} {
		msg, a, b := floatWire(n)
		for _, chunk := range []int{1, 2, 3, 4, 5, 7, 8, 9, 13, 64, len(msg)} {
			v := &floatBlocks{floatRows{limit: n}}
			d := sofab.NewDecoder(v)
			out := sofab.Incomplete
			for i := 0; i < len(msg); i += chunk {
				// A copy that is overwritten afterwards: nothing may keep the chunk.
				c := append([]byte(nil), msg[i:min(i+chunk, len(msg))]...)
				var err error
				if out, err = d.Feed(c); err != nil {
					t.Fatalf("%d elements, chunks of %d: %v", n, chunk, err)
				}
				for j := range c {
					c[j] = 0xAA
				}
			}
			if out != sofab.Complete || v.seen != 42 || v.ends != 2 {
				t.Fatalf("%d elements, chunks of %d: %v, scalar %d, %d ArrayEnd", n, chunk, out, v.seen, v.ends)
			}
			if !sofab.BitsEqual(v.a, a) || !sofab.BitsEqual(v.b, b) || v.a == nil || v.b == nil {
				t.Fatalf("%d elements, chunks of %d: wrong elements\n%v\n%v", n, chunk, v.a, v.b)
			}
		}
	}
}

// Cut anywhere, a message leaves the elements that arrived and nothing else, not
// even what a larger array left in the same storage.
func TestFloatArrayDestTruncated(t *testing.T) {
	msg, _, _ := floatWire(9)
	big, _, _ := floatWire(40)
	for cut := 0; cut <= len(msg); cut++ {
		one, blocks := &floatRows{limit: 40}, &floatBlocks{floatRows{limit: 40}}
		if err := sofab.AcceptBytes(big, blocks); err != nil {
			t.Fatal(err)
		}
		blocks.a, blocks.b = blocks.a[:0], blocks.b[:0]
		blocks.seen, blocks.ends = 0, 0
		e1, e2 := sofab.AcceptBytes(msg[:cut], one), sofab.AcceptBytes(msg[:cut], blocks)
		if e1 != e2 || !sofab.BitsEqual(one.a, blocks.a) || !sofab.BitsEqual(one.b, blocks.b) ||
			one.ends != blocks.ends || one.seen != blocks.seen {
			t.Errorf("cut at %d: %v %+v, per element %v %+v", cut, e2, blocks.floatRows, e1, *one)
		}
	}
}

func TestFloatArrayDestRefusedAtTheCount(t *testing.T) {
	msg, _, _ := floatWire(9)
	v := &floatBlocks{floatRows{limit: 8}}
	if err := sofab.AcceptBytes(msg, v); !errors.Is(err, sofab.ErrInvalidMsg) {
		t.Fatalf("nine elements into room for eight: %v", err)
	}
	if v.a != nil {
		t.Errorf("the refused array was opened: %v", v.a)
	}
}

// A nil destination, here for the ids the visitor does not know, falls back to
// the element callbacks, and one array's destination does not outlive it.
func TestFloatArrayDestDeclined(t *testing.T) {
	msg, a, b := floatWire(6)
	swapped := append([]byte(nil), msg...)
	swapped[0], swapped[3+4*6] = 7<<3|5, 1<<3|5 // unknown id, then fp64 at the fp32 field
	v := &floatBlocks{floatRows{limit: 6}}
	if err := sofab.AcceptBytes(swapped, v); err != nil || v.seen != 42 {
		t.Fatalf("%v, scalar %d", err, v.seen)
	}
	if v.a != nil || v.b != nil {
		t.Errorf("a skipped array was stored: %v %v", v.a, v.b)
	}

	// Reset in the middle of an array, then a message for another visitor.
	d := sofab.NewDecoder(v)
	d.Feed(msg[:9])
	kept := len(v.a)
	w := &floatRows{limit: 6}
	d.Reset(w)
	if out, err := d.Feed(msg); out != sofab.Complete || err != nil {
		t.Fatalf("%v %v", out, err)
	}
	if len(v.a) != kept || !sofab.BitsEqual(w.a, a) || !sofab.BitsEqual(w.b, b) {
		t.Errorf("after Reset: %v, then %v %v", v.a, w.a, w.b)
	}
}

// The row collectors take part too: a matrix fed byte by byte equals one fed
// whole, and one whose row is of the other kind skips it.
func TestFloatMatrixRowsInBlocks(t *testing.T) {
	msg, a, b := floatWire(9)
	msg = append(append([]byte{0<<3 | 6}, msg[:len(msg)-2]...), 7)
	caps := sofab.Caps{ArrayCount: 10}
	for _, chunk := range []int{1, 3, len(msg)} {
		var m32 [][]float32
		var m64 [][]float64
		for _, v := range []sofab.Visitor{
			sofab.NewFloat32MatrixSeq(&m32, sofab.Bounds{}, sofab.Bounds{}, caps),
			sofab.NewFloat64MatrixSeq(&m64, sofab.Bounds{}, sofab.Bounds{}, caps),
		} {
			d := sofab.NewDecoder(rowsAt{child: v})
			var out sofab.Outcome
			var err error
			for i := 0; i < len(msg) && err == nil; i += chunk {
				out, err = d.Feed(msg[i:min(i+chunk, len(msg))])
			}
			if out != sofab.Complete || err != nil {
				t.Fatalf("chunks of %d: %v %v", chunk, out, err)
			}
		}
		if len(m32) != 2 || !sofab.BitsEqual(m32[1], a) || len(m64) != 3 || !sofab.BitsEqual(m64[2], b) {
			t.Errorf("chunks of %d: %v\n%v", chunk, m32, m64)
		}
	}
}

type rowsAt struct {
	sofab.VisitorBase
	child sofab.Visitor
}

func (r rowsAt) BeginSequence(sofab.ID) (sofab.Visitor, error) { return r.child, nil }

func TestFloatArrayDestDoesNotAllocate(t *testing.T) {
	msg, _, _ := floatWire(300)
	v := &floatBlocks{floatRows{limit: 300}}
	d := sofab.NewDecoder(v)
	mustNotAllocate(t, func() {
		d.Reset(v)
		if out, _ := d.Feed(msg); out != sofab.Complete {
			t.Fatal(out)
		}
	})
}
