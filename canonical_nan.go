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
// payload, becomes the canonical NaN. The bits are tested as an integer.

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
	// scanMin is the shortest run, in elements, that is scanned and copied:
	// below it the scan and the copy call cost more than they save.
	scanMin = 16
	// scanMax is the longest run, in bytes, scanned before it is copied. It
	// keeps the run in the first-level cache between the two passes, and it is
	// all that one NaN sends to the slower path.
	scanMax = 4096
)

// hostLittleEndian reports whether a float slice in memory already has the
// little-endian byte order of the wire and may be copied as a block.
var hostLittleEndian = binary.NativeEndian.Uint16([]byte{1, 0}) == 1

// putFloats32 writes one run of a to w and returns its length in elements: as
// much as both hold, up to scanMax, in whole steps of eight. A run without a NaN
// is copied as a block; one with a NaN is written element by element. Both
// arguments must have room for scanMin elements, so the run is never empty.
//
//go:noinline
func putFloats32(w []byte, a []float32) int {
	k := min(len(a), len(w)/4, scanMax/4) &^ 7
	a = a[:k]
	src := unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(a))), 4*k)
	if hostLittleEndian && !holdsNaN32(src) {
		copy(w, src)
		return k
	}
	for len(a) >= 4 && len(w) >= 16 {
		binary.LittleEndian.PutUint32(w, canonBits32(a[0]))
		binary.LittleEndian.PutUint32(w[4:], canonBits32(a[1]))
		binary.LittleEndian.PutUint32(w[8:], canonBits32(a[2]))
		binary.LittleEndian.PutUint32(w[12:], canonBits32(a[3]))
		w = w[16:]
		a = a[4:]
	}
	return k
}

// putFloats64 is putFloats32 for float64 elements, in whole steps of four.
//
//go:noinline
func putFloats64(w []byte, a []float64) int {
	k := min(len(a), len(w)/8, scanMax/8) &^ 3
	a = a[:k]
	src := unsafe.Slice((*byte)(unsafe.Pointer(unsafe.SliceData(a))), 8*k)
	if hostLittleEndian && !holdsNaN64(src) {
		copy(w, src)
		return k
	}
	for len(a) >= 4 && len(w) >= 32 {
		binary.LittleEndian.PutUint64(w, canonBits64(a[0]))
		binary.LittleEndian.PutUint64(w[8:], canonBits64(a[1]))
		binary.LittleEndian.PutUint64(w[16:], canonBits64(a[2]))
		binary.LittleEndian.PutUint64(w[24:], canonBits64(a[3]))
		w = w[32:]
		a = a[4:]
	}
	return k
}

// holdsNaN32 reports whether b, the memory of a []float32 whose length is a
// multiple of eight, holds a NaN.
//
// It tests two elements per word: with the sign cleared, adding 0x007FFFFF
// carries into the sign bit exactly when the element is above infinity, and
// never beyond it into the next element. There is no early exit, because a NaN
// is the rare case.
func holdsNaN32(b []byte) bool {
	const (
		abs  = 0x7FFFFFFF7FFFFFFF
		bias = 0x007FFFFF007FFFFF
		sign = 0x8000000080000000
	)
	var acc uint64
	for len(b) >= 32 {
		acc |= (binary.NativeEndian.Uint64(b)&abs + bias) |
			(binary.NativeEndian.Uint64(b[8:])&abs + bias) |
			(binary.NativeEndian.Uint64(b[16:])&abs + bias) |
			(binary.NativeEndian.Uint64(b[24:])&abs + bias)
		b = b[32:]
	}
	return acc&sign != 0
}

// holdsNaN64 is holdsNaN32 for a []float64 whose length is a multiple of four,
// one element per word.
func holdsNaN64(b []byte) bool {
	const (
		abs  = 0x7FFFFFFFFFFFFFFF
		bias = 0x000FFFFFFFFFFFFF
		sign = 0x8000000000000000
	)
	var acc uint64
	for len(b) >= 32 {
		acc |= (binary.NativeEndian.Uint64(b)&abs + bias) |
			(binary.NativeEndian.Uint64(b[8:])&abs + bias) |
			(binary.NativeEndian.Uint64(b[16:])&abs + bias) |
			(binary.NativeEndian.Uint64(b[24:])&abs + bias)
		b = b[32:]
	}
	return acc&sign != 0
}
