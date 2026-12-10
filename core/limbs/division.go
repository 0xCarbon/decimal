// SPDX-License-Identifier: Apache-2.0

package limbs

import (
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
)

// reciprocal64 precomputes the Möller–Granlund 2-by-1 reciprocal for a nonzero
// divisor d: norm = d << lz (>= 2^63), inv = floor((2^128-1)/norm) - 2^64.
func reciprocal64(d uint64) (norm, inv uint64, lz uint) {
	lz = uint(bits.LeadingZeros64(d))
	norm = d << lz
	inv, _ = bits.Div64(^norm, ^uint64(0), norm)
	return norm, inv, lz
}

// divMod128ByRecip computes exact (q, r) for (hi*2^64 + lo) / d using the
// precomputed reciprocal (norm, inv, lz) of d. Requires hi < d.
func divMod128ByRecip(hi, lo, norm, inv uint64, lz uint) (q, r uint64) {
	if lz == 0 {
		return arith.DivMod2By1(hi, lo, norm, inv)
	}
	u1 := hi<<lz | lo>>(64-lz)
	u0 := lo << lz
	q, r = arith.DivMod2By1(u1, u0, norm, inv)
	return q, r >> lz
}

// DivMod divides base-10^18 dividend u[:un] by normalized divisor v (v[len(v)-1] != 0)
// using Knuth Algorithm D with Möller–Granlund 2-by-1 reciprocals.
// u must have length at least max(un, len(v)) + 1 so there is one spare high
// limb; q must have length at least max(un-len(v)+1, 1).
//
// On return, the trimmed quotient is written into q and returned, the remainder
// is left in u[:len(v)] (higher limbs of u are zeroed), v is restored to its
// original value, and remZero reports whether the remainder is zero.
func DivMod(u []uint64, un int, v []uint64, q []uint64) (quot []uint64, remZero bool) {
	vn := len(v)
	clear(q)
	if un < vn {
		zero := true
		for i := range un {
			zero = zero && u[i] == 0
		}
		for i := un; i < vn+1 && i < len(u); i++ {
			u[i] = 0
		}
		return q[:0], zero
	}
	if vn == 1 {
		d := v[0]
		normD, invD, lzD := reciprocal64(d)
		var r uint64
		for i := un - 1; i >= 0; i-- {
			hi, lo := bits.Mul64(r, Base)
			var c uint64
			lo, c = bits.Add64(lo, u[i], 0)
			hi += c
			q[i], r = divMod128ByRecip(hi, lo, normD, invD, lzD)
		}
		clear(u)
		u[0] = r
		return Trim(q[:un]), r == 0
	}
	norm := Base / (v[vn-1] + 1)
	if norm > 1 {
		var carry uint64
		for i := range un {
			hi, lo := bits.Mul64(u[i], norm)
			var c uint64
			lo, c = bits.Add64(lo, carry, 0)
			hi += c
			carry, u[i] = DivBase128(hi, lo)
		}
		u[un] = carry
		carry = 0
		for i := range vn {
			hi, lo := bits.Mul64(v[i], norm)
			var c uint64
			lo, c = bits.Add64(lo, carry, 0)
			hi += c
			carry, v[i] = DivBase128(hi, lo)
		}
	} else {
		u[un] = 0
	}
	top, second := v[vn-1], v[vn-2]
	normTop, invTop, lzTop := reciprocal64(top)
	for j := un - vn; j >= 0; j-- {
		var qhat, rhat uint64
		if u[j+vn] >= top {
			qhat = Base - 1
			rhat = u[j+vn-1] + top
		} else {
			hi, lo := bits.Mul64(u[j+vn], Base)
			var c uint64
			lo, c = bits.Add64(lo, u[j+vn-1], 0)
			hi += c
			qhat, rhat = divMod128ByRecip(hi, lo, normTop, invTop, lzTop)
		}
		if rhat < Base {
			u2 := u[j+vn-2]
			for {
				if qhat < Base {
					lhsHi, lhsLo := bits.Mul64(qhat, second)
					rhsHi, rhsLo := bits.Mul64(rhat, Base)
					var c uint64
					rhsLo, c = bits.Add64(rhsLo, u2, 0)
					rhsHi += c
					if lhsHi < rhsHi || (lhsHi == rhsHi && lhsLo <= rhsLo) {
						break
					}
				}
				qhat--
				rhat += top
				if rhat >= Base {
					break
				}
			}
		}
		var carry, borrow uint64
		for i := range vn {
			pHi, pLo := bits.Mul64(qhat, v[i])
			var c uint64
			pLo, c = bits.Add64(pLo, carry, 0)
			pHi += c
			var prodLo uint64
			carry, prodLo = DivBase128(pHi, pLo)
			sub := prodLo + borrow
			if u[i+j] < sub {
				u[i+j] = u[i+j] + Base - sub
				borrow = 1
			} else {
				u[i+j] -= sub
				borrow = 0
			}
		}
		totalSub := carry + borrow
		if u[j+vn] < totalSub {
			qhat--
			var sumCarry uint64
			for i := range vn {
				s := u[i+j] + v[i] + sumCarry
				if s >= Base {
					u[i+j] = s - Base
					sumCarry = 1
				} else {
					u[i+j] = s
					sumCarry = 0
				}
			}
			u[j+vn] = u[j+vn] + sumCarry - totalSub
		} else {
			u[j+vn] -= totalSub
		}
		q[j] = qhat
	}
	zero := true
	if norm > 1 {
		normN, invN, lzN := reciprocal64(norm)
		var r uint64
		for i := vn - 1; i >= 0; i-- {
			hi, lo := bits.Mul64(r, Base)
			var c uint64
			lo, c = bits.Add64(lo, u[i], 0)
			hi += c
			u[i], r = divMod128ByRecip(hi, lo, normN, invN, lzN)
		}
		r = 0
		for i := vn - 1; i >= 0; i-- {
			hi, lo := bits.Mul64(r, Base)
			var c uint64
			lo, c = bits.Add64(lo, v[i], 0)
			hi += c
			v[i], r = divMod128ByRecip(hi, lo, normN, invN, lzN)
		}
	}
	for i := range vn {
		zero = zero && u[i] == 0
	}
	for i := vn; i < len(u); i++ {
		u[i] = 0
	}
	return Trim(q[:un-vn+1]), zero
}

// DoubleCompare doubles remainder r[:vn] in place (r must have length >= vn+1)
// and classifies 2*r against divisor y, returning arith.HalfExact when remZero.
func DoubleCompare(r []uint64, vn int, y []uint64, remZero bool) arith.HalfClass {
	if remZero {
		return arith.HalfExact
	}
	var carry uint64
	for i := range vn {
		t := r[i]*2 + carry
		if t >= Base {
			t -= Base
			carry = 1
		} else {
			carry = 0
		}
		r[i] = t
	}
	r[vn] = carry
	switch Compare(r[:vn+1], y) {
	case -1:
		return arith.HalfBelow
	case 0:
		return arith.HalfEqual
	default:
		return arith.HalfAbove
	}
}
