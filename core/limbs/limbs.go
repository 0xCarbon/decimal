// SPDX-License-Identifier: Apache-2.0

package limbs

import (
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/0xCarbon/decimal/core/arith"
)

const (
	// Base is the decimal radix of a uint64 limb (10^18).
	Base uint64 = 1_000_000_000_000_000_000
	// DigitsPerLimb is the number of decimal digits stored in each base-10^18 limb.
	DigitsPerLimb = 18

	// baseShift normalizes 10^18 (60 bits) so its top bit is set for
	// Möller–Granlund 2-by-1 reciprocal division.
	baseShift = 4
	baseNorm  = Base << baseShift
	// baseReciprocal is floor((2^128-1)/baseNorm) - 2^64.
	baseReciprocal = 0x2725dd1d243aba0e
)

// DivBase128 divides the 128-bit integer hi*2^64 + lo by Base (10^18),
// returning exact quotient q and remainder r < Base. Requires hi < Base
// (true for every product of two limbs plus carry, or any limb * 10^k for k <= 18).
func DivBase128(hi, lo uint64) (q, r uint64) {
	q, r = divBaseStep(hi<<baseShift|lo>>(64-baseShift), lo<<baseShift)
	return q, r >> baseShift
}

// divBaseStep divides x1*2^64 + x0 by baseNorm for x1 < baseNorm using the
// precomputed reciprocal (Möller–Granlund).
func divBaseStep(x1, x0 uint64) (q, r uint64) {
	t1, t0 := bits.Mul64(baseReciprocal, x1)
	_, c := bits.Add64(t0, x0, 0)
	q, _ = bits.Add64(t1, x1, c)
	dq1, dq0 := bits.Mul64(baseNorm, q)
	r, borrow := bits.Sub64(x0, dq0, 0)
	if x1 != dq1+borrow {
		q++
		r -= baseNorm
	}
	if r >= baseNorm {
		q++
		r -= baseNorm
	}
	return q, r
}

// DivBase192 divides t2:t1:t0 by Base (10^18), returning quotient q2:q1:q0
// and remainder r < Base.
func DivBase192(t2, t1, t0 uint64) (q2, q1, q0, r uint64) {
	u2 := t2<<baseShift | t1>>(64-baseShift)
	u1 := t1<<baseShift | t0>>(64-baseShift)
	u0 := t0 << baseShift
	r = u2
	if t2 != 0 {
		q2, r = divBaseStep(t2>>(64-baseShift), u2)
	}
	if r == 0 && u1 < baseNorm {
		r = u1
	} else {
		q1, r = divBaseStep(r, u1)
	}
	q0, r = divBaseStep(r, u0)
	return q2, q1, q0, r >> baseShift
}

// Trim strips leading (most-significant) zero limbs from s.
func Trim(s []uint64) []uint64 {
	for len(s) > 0 && s[len(s)-1] == 0 {
		s = s[:len(s)-1]
	}
	return s
}

// LimbDigits returns the decimal digit count of a single base-10^18 limb
// (1 for 0, up to 18 for 10^18-1).
func LimbDigits(v uint64) int {
	return arith.Digits10Word(v)
}

// Digits returns the decimal digit count of little-endian base-10^18 limbs s.
// It returns 0 for an empty (or all-zero) slice.
func Digits(s []uint64) uint64 {
	s = Trim(s)
	if len(s) == 0 {
		return 0
	}
	return uint64(len(s)-1)*DigitsPerLimb + uint64(LimbDigits(s[len(s)-1]))
}

// Compare returns -1 if a < b, 0 if a == b, and +1 if a > b for unsigned
// little-endian base-10^18 limb slices. Leading zero limbs are ignored.
func Compare(a, b []uint64) int {
	a, b = Trim(a), Trim(b)
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	for i := len(a) - 1; i >= 0; i-- {
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// TrailingZeros counts trailing decimal zeros of nonzero little-endian limbs r.
// It returns 0 for an empty or all-zero slice.
func TrailingZeros(r []uint64) uint64 {
	r = Trim(r)
	if len(r) == 0 {
		return 0
	}
	var z uint64
	for _, limb := range r {
		if limb == 0 {
			z += DigitsPerLimb
			continue
		}
		z += uint64(arith.TrailingZeros10Word(limb))
		break
	}
	return z
}

// Add computes dst = a + b in base 10^18 and returns the trimmed result slice.
// dst must have length at least max(len(a), len(b)) + 1.
func Add(dst, a, b []uint64) []uint64 {
	n := max(len(a), len(b))
	var carry uint64
	for i := range n {
		var av, bv uint64
		if i < len(a) {
			av = a[i]
		}
		if i < len(b) {
			bv = b[i]
		}
		sum := av + bv + carry
		if sum >= Base {
			sum -= Base
			carry = 1
		} else {
			carry = 0
		}
		dst[i] = sum
	}
	dst[n] = carry
	return Trim(dst[:n+1])
}

// Sub computes dst = a - b in base 10^18 for a >= b and returns the trimmed
// result slice. dst must have length at least len(a).
func Sub(dst, a, b []uint64) []uint64 {
	var borrow uint64
	for i := range len(a) {
		av := a[i]
		var bv uint64
		if i < len(b) {
			bv = b[i]
		}
		if av < bv+borrow {
			dst[i] = av + Base - bv - borrow
			borrow = 1
		} else {
			dst[i] = av - bv - borrow
			borrow = 0
		}
	}
	return Trim(dst[:len(a)])
}

// Increment adds 1 to r in place. r must have at least one spare zero limb in
// cap(r) beyond len(r) if a carry out of the top limb is possible.
func Increment(r []uint64) []uint64 {
	full := r[:cap(r)]
	carry := uint64(1)
	for i := 0; carry != 0; i++ {
		t := full[i] + carry
		if t >= Base {
			full[i] = t - Base
			carry = 1
		} else {
			full[i] = t
			carry = 0
		}
		if i >= len(r) {
			r = full[:i+1]
		}
	}
	return r
}

// MulSmall computes dst = a * m in base 10^18 for m < Base and returns the
// trimmed result slice. dst must have length at least len(a) + 1.
func MulSmall(dst, a []uint64, m uint64) []uint64 {
	if m == 0 || len(a) == 0 {
		return dst[:0]
	}
	var carry uint64
	for i, al := range a {
		hi, lo := bits.Mul64(al, m)
		var c uint64
		lo, c = bits.Add64(lo, carry, 0)
		hi += c
		carry, dst[i] = DivBase128(hi, lo)
	}
	dst[len(a)] = carry
	return Trim(dst[:len(a)+1])
}

// ShiftRightDigits divides little-endian limbs r by 10^n in place, zeroing
// vacated high limbs.
func ShiftRightDigits(r []uint64, n uint64) {
	if n == 0 || len(r) == 0 {
		return
	}
	whole, part := int(n/DigitsPerLimb), int(n%DigitsPerLimb)
	if whole >= len(r) {
		clear(r)
		return
	}
	kept := len(r) - whole
	if part == 0 {
		copy(r[:kept], r[whole:])
		clear(r[kept:])
		return
	}
	scale := arith.Pow10Word(DigitsPerLimb - part)
	prevHi, _ := arith.DivPow10Word(r[whole], part)
	for i := range kept - 1 {
		hi, lo := bits.Mul64(r[whole+i+1], scale)
		nextHi, nextLo := DivBase128(hi, lo)
		r[i] = prevHi + nextLo
		prevHi = nextHi
	}
	r[kept-1] = prevHi
	clear(r[kept:])
}

// ShiftLeftDigits writes src * 10^n into dst and returns the trimmed result.
// dst must have length at least len(src) + int(n/18) + 1 and must not overlap src.
func ShiftLeftDigits(dst, src []uint64, n uint64) []uint64 {
	src = Trim(src)
	if len(src) == 0 {
		return dst[:0]
	}
	whole, part := int(n/DigitsPerLimb), int(n%DigitsPerLimb)
	clear(dst[:whole])
	if part == 0 {
		copy(dst[whole:], src)
		return dst[:whole+len(src)]
	}
	mul := arith.Pow10Word(part)
	var carry uint64
	for i, v := range src {
		hi, lo := bits.Mul64(v, mul)
		var c uint64
		lo, c = bits.Add64(lo, carry, 0)
		hi += c
		carry, dst[whole+i] = DivBase128(hi, lo)
	}
	outLen := whole + len(src)
	if carry != 0 {
		dst[outLen] = carry
		outLen++
	}
	return Trim(dst[:outLen])
}

// FromUint128 writes w into dst (len >= 3) as little-endian base-10^18 limbs
// and returns the trimmed slice (empty for zero).
func FromUint128(dst []uint64, w arith.Uint128) []uint64 {
	if w.Hi == 0 {
		if w.Lo == 0 {
			return dst[:0]
		}
		if w.Lo < Base {
			dst[0] = w.Lo
			return dst[:1]
		}
		q, r := arith.DivPow10Word(w.Lo, DigitsPerLimb)
		dst[0], dst[1] = r, q
		return dst[:2]
	}
	q, low := arith.DivPow10Uint128(w, DigitsPerLimb)
	top, mid := arith.DivPow10Uint128(q, DigitsPerLimb)
	dst[0], dst[1], dst[2] = low, mid, top.Lo
	if top.Lo != 0 {
		return dst[:3]
	}
	return dst[:2]
}

// ToUint128 converts trimmed or untrimmed little-endian base-10^18 limbs to
// arith.Uint128, reporting ok=false if the value is >= 2^128.
func ToUint128(s []uint64) (arith.Uint128, bool) {
	s = Trim(s)
	if len(s) == 0 {
		return arith.Uint128{}, true
	}
	if len(s) > 3 {
		return arith.Uint128{}, false
	}
	var w arith.Uint128
	for _, limb := range slices.Backward(s) {
		prod, carry := w.Mul64(Base)
		if carry != 0 {
			return arith.Uint128{}, false
		}
		var c uint64
		w, c = prod.Add64(limb)
		if c != 0 {
			return arith.Uint128{}, false
		}
	}
	return w, true
}

// FromBigEndianBytes converts an unsigned big-endian byte magnitude src into
// little-endian base-10^18 limbs in dst (which must be zeroed and large enough
// to hold the result) and returns the trimmed slice.
func FromBigEndianBytes(dst []uint64, src []byte) []uint64 {
	used := 0
	i := 0
	var leadVal uint64
	for lead := len(src) % 8; lead > 0; lead-- {
		leadVal = leadVal<<8 | uint64(src[i])
		i++
	}
	if leadVal != 0 {
		dst[0] = leadVal
		used = 1
	}
	for ; i < len(src); i += 8 {
		carry := binary.BigEndian.Uint64(src[i:])
		for j := range used {
			p := dst[j]
			q, rem := divBaseStep(p<<baseShift|carry>>(64-baseShift), carry<<baseShift)
			dst[j] = rem >> baseShift
			carry = q
		}
		for carry != 0 {
			if carry < Base {
				dst[used] = carry
				used++
				break
			}
			q, r := arith.DivPow10Word(carry, DigitsPerLimb)
			dst[used] = r
			carry = q
			used++
		}
	}
	return Trim(dst[:used])
}

// AppendLittleEndianBytes appends the minimal little-endian binary magnitude
// of little-endian base-10^18 limbs s to dst.
func AppendLittleEndianBytes(dst []byte, s []uint64) []byte {
	s = Trim(s)
	if len(s) == 0 {
		return dst
	}
	var stack [32]uint64
	words := stack[:]
	if n := limbWords(len(s)); n > len(stack) {
		words = make([]uint64, n)
	}
	used := 0
	for i := len(s) - 1; i >= 0; i-- {
		carry := s[i]
		for j := range used {
			hi, lo := bits.Mul64(words[j], Base)
			var c uint64
			words[j], c = bits.Add64(lo, carry, 0)
			carry = hi + c
		}
		if carry != 0 {
			words[used] = carry
			used++
		}
	}
	start := len(dst)
	for _, w := range words[:used] {
		dst = binary.LittleEndian.AppendUint64(dst, w)
	}
	for len(dst) > start && dst[len(dst)-1] == 0 {
		dst = dst[:len(dst)-1]
	}
	return dst
}

// limbWords is ceil(60*count/64) = ceil(15*count/16), the 64-bit word count
// covering count base-10^18 limbs (each < 10^18 < 2^60).
func limbWords(count int) int {
	return count/16*15 + (count%16*15+15)/16
}

// Base10000LimbCount returns the maximum number of base-10^18 limbs required
// to represent n big-endian base-10^4 digits.
func Base10000LimbCount(n int) int {
	if n <= 0 {
		return 0
	}
	return (2*n + 8) / 9
}

// FromBase10000 converts big-endian base-10^4 digits (each in [0, 9999], the
// PostgreSQL NUMERIC wire format) into little-endian base-10^18 limbs in dst
// (len(dst) >= Base10000LimbCount(len(digits))). It returns ok=false if any
// digit is >= 10000.
//
// Because lcm(4, 18) = 36 = 9*4 = 2*18, every 9 base-10^4 groups map directly
// into 2 base-10^18 limbs in O(n) time with zero carries.
func FromBase10000(dst []uint64, digits []uint16) ([]uint64, bool) {
	for _, d := range digits {
		if d >= 10_000 {
			return nil, false
		}
	}
	for len(digits) > 0 && digits[0] == 0 {
		digits = digits[1:]
	}
	if len(digits) == 0 {
		return dst[:0], true
	}
	out := 0
	end := len(digits)
	for end >= 9 {
		blk := digits[end-9 : end]
		end -= 9
		d4 := uint64(blk[4])
		q4, r4 := d4/100, d4%100
		dst[out] = uint64(blk[8]) +
			10_000*uint64(blk[7]) +
			100_000_000*uint64(blk[6]) +
			1_000_000_000_000*uint64(blk[5]) +
			10_000_000_000_000_000*r4
		dst[out+1] = q4 +
			100*uint64(blk[3]) +
			1_000_000*uint64(blk[2]) +
			10_000_000_000*uint64(blk[1]) +
			100_000_000_000_000*uint64(blk[0])
		out += 2
	}
	if end > 0 {
		var blk [9]uint16
		copy(blk[9-end:], digits[:end])
		d4 := uint64(blk[4])
		q4, r4 := d4/100, d4%100
		lo := uint64(blk[8]) +
			10_000*uint64(blk[7]) +
			100_000_000*uint64(blk[6]) +
			1_000_000_000_000*uint64(blk[5]) +
			10_000_000_000_000_000*r4
		hi := q4 +
			100*uint64(blk[3]) +
			1_000_000*uint64(blk[2]) +
			10_000_000_000*uint64(blk[1]) +
			100_000_000_000_000*uint64(blk[0])
		dst[out] = lo
		out++
		if hi != 0 {
			dst[out] = hi
			out++
		}
	}
	return Trim(dst[:out]), true
}

// AppendBase10000 appends the minimal big-endian base-10^4 digits (each in
// [0, 9999], matching PostgreSQL NUMERIC wire format, empty for zero) of
// little-endian base-10^18 limbs s to dst in O(n) linear time.
func AppendBase10000(dst []uint16, s []uint64) []uint16 {
	s = Trim(s)
	if len(s) == 0 {
		return dst
	}
	pairs := (len(s) + 1) / 2
	for p := pairs - 1; p >= 0; p-- {
		lo := s[2*p]
		var hi uint64
		if 2*p+1 < len(s) {
			hi = s[2*p+1]
		}
		var g [9]uint16
		q, hiBot2 := hi/100, hi%100
		g[3] = uint16(q % 10_000)
		q /= 10_000
		g[2] = uint16(q % 10_000)
		q /= 10_000
		g[1] = uint16(q % 10_000)
		g[0] = uint16(q / 10_000)

		g[8] = uint16(lo % 10_000)
		lo /= 10_000
		g[7] = uint16(lo % 10_000)
		lo /= 10_000
		g[6] = uint16(lo % 10_000)
		lo /= 10_000
		g[5] = uint16(lo % 10_000)
		g[4] = uint16(hiBot2*100 + lo/10_000)

		if p == pairs-1 {
			start := 0
			for start < 9 && g[start] == 0 {
				start++
			}
			dst = append(dst, g[start:]...)
		} else {
			dst = append(dst, g[:]...)
		}
	}
	return dst
}
