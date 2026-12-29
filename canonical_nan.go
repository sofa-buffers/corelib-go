package sofab

import (
	"encoding/binary"
	"math"
	"unsafe"
)

// Writing floats with one encoding for NaN (CORELIB_PLAN §4.6, §6.5).
//
// Every fp32 and fp64 payload the encoder writes passes through this file. A
// float keeps its exact bits, except that every NaN, whatever its sign, kind or
// payload, becomes the canonical NaN. A single float is tested by its bits, a long
// array block by block by adding its elements up.

const (
	canonNaN32 = 0x7FC00000
	canonNaN64 = 0x7FF8000000000000
)

// canonBits32 returns the wire bits of f: its own bits, or the canonical NaN.
// Go's own NaNs differ from it: math.NaN() is 0x7FF8000000000001, and 0/0
// computed on x86 has the sign bit set.
func canonBits32(f float32) uint32 {
	b := math.Float32bits(f)
	if b&0x7FFFFFFF > 0x7F800000 {
		return canonNaN32
	}
	return b
}

// canonBits64 is canonBits32 for a float64.
func canonBits64(f float64) uint64 {
	b := math.Float64bits(f)
	if b&0x7FFFFFFFFFFFFFFF > 0x7FF0000000000000 {
		return canonNaN64
	}
	return b
}

const (
	// scanMin is the shortest run, in elements, that is tested and copied as a
	// block: below it the test and the copy call cost more than they save.
	scanMin = 16
	// scanBlock is the longest such run, in elements. A longer array is written
	// block by block, so one NaN sends only its own block to the slower path.
	scanBlock = 128
)

// hostLittleEndian reports whether a float slice in memory already has the
// little-endian byte order of the wire and may be copied as a block.
var hostLittleEndian = binary.NativeEndian.Uint16([]byte{1, 0}) == 1

// putFloats32 writes the front of a to w and returns its length in elements: as
// much as both hold, in whole steps of eight. A block without a NaN is copied
// whole; one that may hold a NaN is written element by element. Both arguments
// must have room for eight elements, so at least one step is written.
//
//go:noinline
func putFloats32(w []byte, a []float32) int {
	n := min(len(a), len(w)/4) &^ 7
	for a = a[:n]; len(a) > 0; {
		b := a[:min(len(a), scanBlock)]
		if hostLittleEndian && !mayHoldNaN(b) {
			copy(w, unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(b))), 4*len(b)))
		} else {
			o := w
			for q := b; len(q) >= 4 && len(o) >= 16; q, o = q[4:], o[16:] {
				binary.LittleEndian.PutUint32(o, canonBits32(q[0]))
				binary.LittleEndian.PutUint32(o[4:], canonBits32(q[1]))
				binary.LittleEndian.PutUint32(o[8:], canonBits32(q[2]))
				binary.LittleEndian.PutUint32(o[12:], canonBits32(q[3]))
			}
		}
		w = w[4*len(b):]
		a = a[len(b):]
	}
	return n
}

// putFloats64 is putFloats32 for float64 elements.
//
//go:noinline
func putFloats64(w []byte, a []float64) int {
	n := min(len(a), len(w)/8) &^ 7
	for a = a[:n]; len(a) > 0; {
		b := a[:min(len(a), scanBlock)]
		if hostLittleEndian && !mayHoldNaN(b) {
			copy(w, unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(b))), 8*len(b)))
		} else {
			o := w
			for q := b; len(q) >= 4 && len(o) >= 32; q, o = q[4:], o[32:] {
				binary.LittleEndian.PutUint64(o, canonBits64(q[0]))
				binary.LittleEndian.PutUint64(o[8:], canonBits64(q[1]))
				binary.LittleEndian.PutUint64(o[16:], canonBits64(q[2]))
				binary.LittleEndian.PutUint64(o[24:], canonBits64(q[3]))
			}
		}
		w = w[8*len(b):]
		a = a[len(b):]
	}
	return n
}

// mayHoldNaN reports false only when a, whose length is a multiple of eight,
// holds no NaN. It adds the elements up, one addition each: a sum that meets a
// NaN stays one. +Inf and -Inf in one block also add up to a NaN, so true is not
// a proof; the caller then looks at each element. The four sums run in parallel.
func mayHoldNaN[E float32 | float64](a []E) bool {
	var s0, s1, s2, s3 E
	for len(a) >= 8 {
		s0 += a[0]
		s1 += a[1]
		s2 += a[2]
		s3 += a[3]
		s0 += a[4]
		s1 += a[5]
		s2 += a[6]
		s3 += a[7]
		a = a[8:]
	}
	s0 += s1 + s2 + s3
	return s0 != s0
}
