// SPDX-License-Identifier: Apache-2.0

package limbs

import "github.com/0xCarbon/decimal/core/arith"

// DivMod divides base-10^9 dividend u[:un] by normalized divisor v (v[len(v)-1] != 0)
// using Knuth Algorithm D. u must have length at least max(un, len(v)) + 1 so
// there is one spare high limb; q must have length at least max(un-len(v)+1, 1).
//
// On return, the trimmed quotient is written into q and returned, the remainder
// is left in u[:len(v)] (higher limbs of u are zeroed), v is restored to its
// original value, and remZero reports whether the remainder is zero.
func DivMod(u []uint32, un int, v []uint32, q []uint32) (quot []uint32, remZero bool) {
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
		d := uint64(v[0])
		var r uint64
		for i := un - 1; i >= 0; i-- {
			cur := r*Base + uint64(u[i])
			q[i] = uint32(cur / d)
			r = cur % d
		}
		clear(u)
		u[0] = uint32(r)
		return Trim(q[:un]), r == 0
	}
	norm := Base / (uint64(v[vn-1]) + 1)
	if norm > 1 {
		var carry uint64
		for i := range un {
			t := uint64(u[i])*norm + carry
			u[i] = uint32(t % Base)
			carry = t / Base
		}
		u[un] = uint32(carry)
		carry = 0
		for i := range vn {
			t := uint64(v[i])*norm + carry
			v[i] = uint32(t % Base)
			carry = t / Base
		}
	} else {
		u[un] = 0
	}
	top, second := uint64(v[vn-1]), uint64(v[vn-2])
	for j := un - vn; j >= 0; j-- {
		num := uint64(u[j+vn])*Base + uint64(u[j+vn-1])
		qhat, rhat := num/top, num%top
		for qhat >= Base || qhat*second > rhat*Base+uint64(u[j+vn-2]) {
			qhat--
			rhat += top
			if rhat >= Base {
				break
			}
		}
		var carry uint64
		var borrow int64
		for i := range vn {
			prod := qhat*uint64(v[i]) + carry
			carry = prod / Base
			t := int64(u[i+j]) - int64(prod%Base) - borrow
			borrow = 0
			if t < 0 {
				t += int64(Base)
				borrow = 1
			}
			u[i+j] = uint32(t)
		}
		t := int64(u[j+vn]) - int64(carry) - borrow
		if t < 0 {
			qhat--
			var sum uint64
			for i := range vn {
				s := uint64(u[i+j]) + uint64(v[i]) + sum
				u[i+j] = uint32(s % Base)
				sum = s / Base
			}
			t += int64(sum)
		}
		u[j+vn] = uint32(t)
		q[j] = uint32(qhat)
	}
	zero := true
	if norm > 1 {
		var r uint64
		for i := vn - 1; i >= 0; i-- {
			cur := r*Base + uint64(u[i])
			u[i] = uint32(cur / norm)
			r = cur % norm
		}
		r = 0
		for i := vn - 1; i >= 0; i-- {
			cur := r*Base + uint64(v[i])
			v[i] = uint32(cur / norm)
			r = cur % norm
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
func DoubleCompare(r []uint32, vn int, y []uint32, remZero bool) arith.HalfClass {
	if remZero {
		return arith.HalfExact
	}
	var carry uint64
	for i := range vn {
		t := uint64(r[i])*2 + carry
		if t >= Base {
			t -= Base
			carry = 1
		} else {
			carry = 0
		}
		r[i] = uint32(t)
	}
	r[vn] = uint32(carry)
	switch Compare(r[:vn+1], y) {
	case -1:
		return arith.HalfBelow
	case 0:
		return arith.HalfEqual
	default:
		return arith.HalfAbove
	}
}
