// SPDX-License-Identifier: Apache-2.0

package limbs

import (
	"encoding/binary"
	"math/bits"
	"slices"

	"github.com/0xCarbon/decimal/core/arith"
)

const (
	// Base is the decimal radix of a uint32 limb (10^9).
	Base uint64 = 1_000_000_000
	// DigitsPerLimb is the number of decimal digits stored in each base-10^9 limb.
	DigitsPerLimb = 9
	// PairBase is the paired radix of two base-10^9 limbs (10^18).
	PairBase uint64 = Base * Base
)

var decimalPowers = [10]uint32{
	1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000, 100_000_000, 1_000_000_000,
}

// Trim strips leading (most-significant) zero limbs from s.
func Trim(s []uint32) []uint32 {
	for len(s) > 0 && s[len(s)-1] == 0 {
		s = s[:len(s)-1]
	}
	return s
}

// LimbDigits returns the decimal digit count of a single base-10^9 limb
// (1 for 0, up to 9 for 999_999_999).
func LimbDigits(v uint32) int {
	switch {
	case v >= 100_000_000:
		return 9
	case v >= 10_000_000:
		return 8
	case v >= 1_000_000:
		return 7
	case v >= 100_000:
		return 6
	case v >= 10_000:
		return 5
	case v >= 1_000:
		return 4
	case v >= 100:
		return 3
	case v >= 10:
		return 2
	default:
		return 1
	}
}

// Digits returns the decimal digit count of little-endian base-10^9 limbs s.
// It returns 0 for an empty (or all-zero) slice.
func Digits(s []uint32) uint64 {
	s = Trim(s)
	if len(s) == 0 {
		return 0
	}
	return uint64(len(s)-1)*DigitsPerLimb + uint64(LimbDigits(s[len(s)-1]))
}

// Compare returns -1 if a < b, 0 if a == b, and +1 if a > b for unsigned
// little-endian base-10^9 limb slices. Leading zero limbs are ignored.
func Compare(a, b []uint32) int {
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
func TrailingZeros(r []uint32) uint64 {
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
		if limb&1 == 0 {
			if limb%10000 == 0 {
				limb, z = limb/10000, z+4
				if limb%10000 == 0 {
					return z + 4
				}
			}
			if limb%100 == 0 {
				limb, z = limb/100, z+2
			}
			if limb%10 == 0 {
				z++
			}
		}
		break
	}
	return z
}

// Add computes dst = a + b in base 10^9 and returns the trimmed result slice.
// dst must have length at least max(len(a), len(b)) + 1.
func Add(dst, a, b []uint32) []uint32 {
	n := max(len(a), len(b))
	var carry uint64
	for i := range n {
		var av, bv uint64
		if i < len(a) {
			av = uint64(a[i])
		}
		if i < len(b) {
			bv = uint64(b[i])
		}
		sum := av + bv + carry
		if sum >= Base {
			sum -= Base
			carry = 1
		} else {
			carry = 0
		}
		dst[i] = uint32(sum)
	}
	dst[n] = uint32(carry)
	return Trim(dst[:n+1])
}

// Sub computes dst = a - b in base 10^9 for a >= b and returns the trimmed
// result slice. dst must have length at least len(a).
func Sub(dst, a, b []uint32) []uint32 {
	var borrow uint64
	for i := range len(a) {
		av := uint64(a[i])
		var bv uint64
		if i < len(b) {
			bv = uint64(b[i])
		}
		if av < bv+borrow {
			dst[i] = uint32(av + Base - bv - borrow)
			borrow = 1
		} else {
			dst[i] = uint32(av - bv - borrow)
			borrow = 0
		}
	}
	return Trim(dst[:len(a)])
}

// Increment adds 1 to r in place. r must have at least one spare zero limb in
// cap(r) beyond len(r) if a carry out of the top limb is possible.
func Increment(r []uint32) []uint32 {
	full := r[:cap(r)]
	carry := uint64(1)
	for i := 0; carry != 0; i++ {
		t := uint64(full[i]) + carry
		if t >= Base {
			full[i] = uint32(t - Base)
			carry = 1
		} else {
			full[i] = uint32(t)
			carry = 0
		}
		if i >= len(r) {
			r = full[:i+1]
		}
	}
	return r
}

// MulSmall computes dst = a * m in base 10^9 for m < Base and returns the
// trimmed result slice. dst must have length at least len(a) + 1.
func MulSmall(dst, a []uint32, m uint32) []uint32 {
	if m == 0 || len(a) == 0 {
		return dst[:0]
	}
	mv := uint64(m)
	var carry uint64
	for i, al := range a {
		p := uint64(al)*mv + carry
		q := p / Base
		dst[i] = uint32(p - q*Base)
		carry = q
	}
	dst[len(a)] = uint32(carry)
	return Trim(dst[:len(a)+1])
}

// ShiftRightDigits divides little-endian limbs r by 10^n in place, zeroing
// vacated high limbs.
func ShiftRightDigits(r []uint32, n uint64) {
	if n == 0 || len(r) == 0 {
		return
	}
	whole, part := int(n/DigitsPerLimb), n%DigitsPerLimb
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
	scale := uint64(decimalPowers[DigitsPerLimb-part])
	prevHi := uint32((uint64(r[whole]) * scale) / Base)
	for i := range kept - 1 {
		p := uint64(r[whole+i+1]) * scale
		hi := uint32(p / Base)
		lo := uint32(p - uint64(hi)*Base)
		r[i] = prevHi + lo
		prevHi = hi
	}
	r[kept-1] = prevHi
	clear(r[kept:])
}

// ShiftLeftDigits writes src * 10^n into dst and returns the trimmed result.
// dst must have length at least len(src) + int(n/9) + 1 and must not overlap src.
func ShiftLeftDigits(dst, src []uint32, n uint64) []uint32 {
	src = Trim(src)
	if len(src) == 0 {
		return dst[:0]
	}
	whole, part := int(n/DigitsPerLimb), n%DigitsPerLimb
	clear(dst[:whole])
	if part == 0 {
		copy(dst[whole:], src)
		return dst[:whole+len(src)]
	}
	mul := uint64(decimalPowers[part])
	var carry uint64
	for i, v := range src {
		p := uint64(v)*mul + carry
		hi := p / Base
		dst[whole+i] = uint32(p - hi*Base)
		carry = hi
	}
	outLen := whole + len(src)
	if carry != 0 {
		dst[outLen] = uint32(carry)
		outLen++
	}
	return Trim(dst[:outLen])
}

// FromUint128 writes w into dst (len >= 5) as little-endian base-10^9 limbs
// and returns the trimmed slice (empty for zero).
func FromUint128(dst []uint32, w arith.Uint128) []uint32 {
	n := 0
	for !w.IsZero() {
		var r uint64
		w, r = arith.DivPow10Uint128(w, DigitsPerLimb)
		dst[n] = uint32(r)
		n++
	}
	return dst[:n]
}

// ToUint128 converts trimmed or untrimmed little-endian base-10^9 limbs to
// arith.Uint128, reporting ok=false if the value is >= 2^128.
func ToUint128(s []uint32) (arith.Uint128, bool) {
	s = Trim(s)
	if len(s) == 0 {
		return arith.Uint128{}, true
	}
	if len(s) > 5 {
		return arith.Uint128{}, false
	}
	var w arith.Uint128
	for _, limb := range slices.Backward(s) {
		prod, carry := w.Mul64(Base)
		if carry != 0 {
			return arith.Uint128{}, false
		}
		var c uint64
		w, c = prod.Add64(uint64(limb))
		if c != 0 {
			return arith.Uint128{}, false
		}
	}
	return w, true
}

// FromBigEndianBytes converts an unsigned big-endian byte magnitude src into
// little-endian base-10^9 limbs in dst (which must be zeroed and large enough
// to hold the result) and returns the trimmed slice.
func FromBigEndianBytes(dst []uint32, src []byte) []uint32 {
	used := 0
	feed := func(v, factor uint64) {
		carry := v
		for i := range used {
			t := uint64(dst[i])*factor + carry
			carry = t / Base
			dst[i] = uint32(t - carry*Base)
		}
		for carry != 0 {
			q := carry / Base
			dst[used] = uint32(carry - q*Base)
			carry = q
			used++
		}
	}
	i := 0
	for lead := len(src) % 4; lead > 0; lead-- {
		feed(uint64(src[i]), 1<<8)
		i++
	}
	for ; i < len(src); i += 4 {
		v := uint32(src[i])<<24 | uint32(src[i+1])<<16 | uint32(src[i+2])<<8 | uint32(src[i+3])
		feed(uint64(v), 1<<32)
	}
	return Trim(dst[:used])
}

// AppendLittleEndianBytes appends the minimal little-endian binary magnitude
// of little-endian base-10^9 limbs s to dst.
func AppendLittleEndianBytes(dst []byte, s []uint32) []byte {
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
	i := len(s) - 1
	if len(s)%2 == 1 {
		words[0], used = uint64(s[i]), 1
		i--
	}
	for ; i >= 1; i -= 2 {
		carry := uint64(s[i])*Base + uint64(s[i-1])
		for j := range used {
			hi, lo := bits.Mul64(words[j], PairBase)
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

// limbWords is ceil(30*count/64), the 64-bit word count covering count base-10^9 limbs.
func limbWords(count int) int {
	return count/32*15 + (count%32*30+63)/64
}
