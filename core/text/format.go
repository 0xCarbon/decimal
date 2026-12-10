// SPDX-License-Identifier: Apache-2.0

package text

import (
	"encoding/binary"

	"github.com/0xCarbon/decimal/core/arith"
)

const twoDigits = "0001020304050607080910111213141516171819" +
	"2021222324252627282930313233343536373839" +
	"4041424344454647484950515253545556575859" +
	"6061626364656667686970717273747576777879" +
	"8081828384858687888990919293949596979899"

// PackEightDigits converts v < 10^8 into eight packed decimal digit values
// (0..9) in little-endian byte order, most-significant digit in byte 0.
func PackEightDigits(v uint32) uint64 {
	hi := v / 10000
	x := uint64(hi) | uint64(v-hi*10000)<<32
	q := x * 10486 >> 20 & 0x0000007f_0000007f
	y := q | (x-q*100)<<16
	t := y * 103 >> 10 & 0x000f_000f_000f_000f
	return t | (y-t*10)<<8
}

// PackEightDigitsASCII converts v < 10^8 into eight ASCII digit bytes packed
// in little-endian order (most-significant digit in byte 0).
func PackEightDigitsASCII(v uint32) uint64 {
	return PackEightDigits(v) | 0x3030_3030_3030_3030
}

// PutEightDigits writes v < 10^8 as exactly eight zero-padded ASCII digits
// into dst (len >= 8) with a single 64-bit store.
func PutEightDigits(dst []byte, v uint32) {
	binary.LittleEndian.PutUint64(dst, PackEightDigits(v)|0x3030_3030_3030_3030)
}

func emitWord(dst []byte, end int, w uint64) int {
	i := end
	for w >= 1e8 {
		q := w / 1e8
		PutEightDigits(dst[i-8:i], uint32(w-q*1e8))
		i -= 8
		w = q
	}
	v := uint32(w)
	for v >= 100 {
		q := v / 100
		r := (v - q*100) * 2
		i -= 2
		dst[i], dst[i+1] = twoDigits[r], twoDigits[r+1]
		v = q
	}
	if v >= 10 {
		r := v * 2
		i -= 2
		dst[i], dst[i+1] = twoDigits[r], twoDigits[r+1]
		return i
	}
	i--
	dst[i] = byte('0' + v)
	return i
}

func emitPadded19(dst []byte, end int, v uint64) {
	hi := v / 1e8
	PutEightDigits(dst[end-8:end], uint32(v-hi*1e8))
	top := hi / 1e8
	PutEightDigits(dst[end-16:end-8], uint32(hi-top*1e8))
	t := uint32(top)
	q, r := t/100, t%100
	dst[end-19] = byte('0' + q)
	dst[end-18], dst[end-17] = twoDigits[2*r], twoDigits[2*r+1]
}

// AppendWord appends the unsigned base-10 text of w to dst.
func AppendWord(dst []byte, w uint64) []byte {
	var buf [20]byte
	i := emitWord(buf[:], len(buf), w)
	return append(dst, buf[i:]...)
}

// AppendUint128 appends the unsigned base-10 text of w to dst.
func AppendUint128(dst []byte, w arith.Uint128) []byte {
	if w.Hi == 0 {
		return AppendWord(dst, w.Lo)
	}
	var buf [39]byte
	q, low := arith.DivPow10Uint128(w, 19)
	emitPadded19(buf[:], len(buf), low)
	if q.Hi == 0 {
		i := emitWord(buf[:], len(buf)-19, q.Lo)
		return append(dst, buf[i:]...)
	}
	top, mid := arith.DivPow10Uint128(q, 19)
	emitPadded19(buf[:], len(buf)-19, mid)
	i := emitWord(buf[:], len(buf)-38, top.Lo)
	return append(dst, buf[i:]...)
}
