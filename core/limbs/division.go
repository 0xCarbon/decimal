// SPDX-License-Identifier: Apache-2.0

package limbs

import (
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
)

const (
	bzThreshold     = 24
	divStackScratch = 512 // 4 KB max stack scratch
	// 10^36 = base2Hi*2^64 + base2Lo for parallel 192-bit U_j computation.
	base2Hi uint64 = 0x00c097ce7bc90715
	base2Lo uint64 = 0xb34b9f1000000000
)

// reciprocal64 precomputes the Möller–Granlund 2-by-1 reciprocal for a nonzero
// divisor d: norm = d << lz (>= 2^63), inv = floor((2^128-1)/norm) - 2^64.
func reciprocal64(d uint64) (norm, inv uint64, lz uint) {
	lz = uint(bits.LeadingZeros64(d))
	norm = d << lz
	inv, _ = bits.Div64(^norm, ^uint64(0), norm)
	return norm, inv, lz
}

// reciprocalNorm64 computes inv = floor((2^128-1)/d) - 2^64 for d >= 2^63.
func reciprocalNorm64(d uint64) uint64 {
	inv, _ := bits.Div64(^d, ^uint64(0), d)
	return inv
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

// DivModScratch returns the minimum scratch length in uint64 limbs required by
// DivModWithScratch(u, un, v[:vn], q, scratch) for zero heap allocations.
func DivModScratch(un, vn int) int {
	if un < vn || vn < bzThreshold || un-vn < bzThreshold/2 {
		return 0
	}
	n := bzBlockSize(vn)
	pad := n - vn
	aLen := pad + un + 1
	t := max(2, (aLen+n-1)/n) + 1 // +1 for possible top zero block when top >= bNorm
	return n + t*n + 2*n + n + n + div2n1nScratch(n)
}

func bzBlockSize(vn int) int {
	m := 1
	for (vn+m-1)/m >= bzThreshold {
		m <<= 1
	}
	j := (vn + m - 1) / m
	return m * j
}

func div2n1nScratch(n int) int {
	if n < bzThreshold || n&1 != 0 {
		return 2*n + 1
	}
	h := n / 2
	return 3*h + div3n2nScratch(h)
}

func div3n2nScratch(h int) int {
	s1 := div2n1nScratch(h)
	s2 := 2*h + mulSquareScratch(h)
	return max(s1, s2)
}

// DivMod divides base-10^18 dividend u[:un] by normalized divisor v (v[len(v)-1] != 0)
// using Möller–Granlund 2-by-1 reciprocal Knuth Algorithm D for small divisors
// and recursive Burnikel–Ziegler division above ~24 base-10^18 limbs.
//
// u must have length at least max(un, len(v)) + 1 so there is one spare high
// limb; q must have length at least max(un-len(v)+1, 1).
//
// On return, the trimmed quotient is written into q and returned, the remainder
// is left in u[:len(v)] (higher limbs of u are zeroed), v is unchanged, and
// remZero reports whether the remainder is zero.
func DivMod(u []uint64, un int, v []uint64, q []uint64) (quot []uint64, remZero bool) {
	return DivModWithScratch(u, un, v, q, nil)
}

// DivModWithScratch is DivMod with an optional caller-supplied scratch buffer
// (sized via DivModScratch(un, len(v))) so Burnikel–Ziegler runs with zero heap
// allocations.
func DivModWithScratch(u []uint64, un int, v, q, scratch []uint64) (quot []uint64, remZero bool) {
	vn := len(v)
	if un < vn {
		clear(q)
		zero := true
		for _, ul := range u[:un] {
			if ul != 0 {
				zero = false
				break
			}
		}
		if un < len(u) {
			clear(u[un:])
		}
		return q[:0], zero
	}
	if vn == 1 {
		return divMod1(u, un, v[0], q)
	}
	if vn >= bzThreshold && un-vn >= bzThreshold/2 {
		return divModBZ(u, un, v, q, scratch)
	}
	return divModKnuth(u, un, v, q)
}

// divMod1 divides u[:un] by a single nonzero base-10^18 limb d using
// Möller–Granlund 2-by-1 reciprocal division.
func divMod1(u []uint64, un int, d uint64, q []uint64) ([]uint64, bool) {
	normD, invD, lzD := reciprocal64(d)
	qs := q[:un]
	us := u[:un]
	var r uint64
	for i := un - 1; i >= 0; i-- {
		hi, lo := bits.Mul64(r, Base)
		var c uint64
		lo, c = bits.Add64(lo, us[i], 0)
		hi, _ = bits.Add64(hi, 0, c)
		qs[i], r = divMod128ByRecip(hi, lo, normD, invD, lzD)
	}
	if un < len(q) {
		clear(q[un:])
	}
	u[0] = r
	if len(u) > 1 {
		clear(u[1:])
	}
	return Trim(qs), r == 0
}

// divModKnuth divides u[:un] by v[:vn] (vn >= 2, v[vn-1] != 0) without
// normalizing or mutating v, using a 64-bit normalized reciprocal of the top
// two divisor limbs V = v[vn-1]*Base + v[vn-2].
//
// Because V includes both top limbs to 64 bits of precision, the trial quotient
// qhat is guaranteed in [q_true, min(Base-1, q_true+2)] with zero normalization
// or unnormalization passes over u and v.
func divModKnuth(u []uint64, un int, v, q []uint64) ([]uint64, bool) {
	vn := len(v)
	qLen := un - vn + 1
	qs := q[:qLen]
	if qLen < len(q) {
		clear(q[qLen:])
	}
	u[un] = 0

	// Compute 128-bit V = v[vn-1]*Base + v[vn-2] (>= 10^18 > 2^59, < 10^36 < 2^120).
	vTop := v[vn-1]
	vSec := v[vn-2]
	vHi, vLo := bits.Mul64(vTop, Base)
	var vc uint64
	vLo, vc = bits.Add64(vLo, vSec, 0)
	vHi += vc

	if vHi == 0 {
		return divModKnuthSmallTop(u, un, v, qs, vTop, vLo)
	}

	// V >= 2^64: top 64 bits d = V >> shift (1 <= shift <= 56).
	lz := uint(bits.LeadingZeros64(vHi)) // 8 <= lz <= 63
	shift := 64 - lz                     // 1 <= shift <= 56
	d := vHi<<lz | vLo>>shift
	inv := reciprocalNorm64(d)

	// Precompute w[i] = floor(v[i] * 2^64 / Base) once so each inner step
	// computes floor(qhat*v[i]/Base) and rem with 1 MULQ + 2 IMULQs (zero shifts).
	if qLen >= 3 && vn <= bzThreshold {
		var wBuf [bzThreshold]uint64
		ws := wBuf[:vn]
		for i, vi := range v {
			ws[i], _ = DivBase128(vi, 0)
		}
		for j := un - vn; j >= 0; j-- {
			u2 := u[j+vn]
			u1 := u[j+vn-1]
			u0 := u[j+vn-2]
			if u2 == 0 && u1 < vTop {
				qs[j] = 0
				continue
			}
			// Parallel 192-bit U_j = u2*Base^2 + u1*Base + u0.
			t1, t0 := bits.Mul64(u1, Base)
			var c uint64
			t0, c = bits.Add64(t0, u0, 0)
			t1, _ = bits.Add64(t1, 0, c)
			var t2 uint64
			if u2 != 0 {
				l1, l0 := bits.Mul64(u2, base2Lo)
				h1, h0 := bits.Mul64(u2, base2Hi)
				t0, c = bits.Add64(t0, l0, 0)
				var c1, c2 uint64
				t1, c1 = bits.Add64(t1, l1, c)
				t1, c2 = bits.Add64(t1, h0, 0)
				t2 = h1 + c1 + c2
			}
			uHi := t2<<lz | t1>>shift
			uLo := t1<<lz | t0>>shift
			var qhat uint64
			if uHi >= d {
				qhat = Base - 1
			} else {
				qhat, _ = arith.DivMod2By1(uHi, uLo, d, inv)
				if qhat >= Base {
					qhat = Base - 1
				}
			}
			if qhat == 0 {
				qs[j] = 0
				continue
			}
			carry := knuthSubStepPrecomp(u[j:j+vn], v, &wBuf, qhat)
			if u[j+vn] < carry {
				qhat = knuthAddBack(u[j:j+vn+1], v, qhat, carry)
			} else {
				u[j+vn] -= carry
			}
			qs[j] = qhat
		}
		return finishKnuth(u, vn, qs)
	}

	for j := un - vn; j >= 0; j-- {
		u2 := u[j+vn]
		u1 := u[j+vn-1]
		u0 := u[j+vn-2]
		if u2 == 0 && u1 < vTop {
			qs[j] = 0
			continue
		}
		// Parallel 192-bit U_j = u2*Base^2 + u1*Base + u0.
		t1, t0 := bits.Mul64(u1, Base)
		var c uint64
		t0, c = bits.Add64(t0, u0, 0)
		t1, _ = bits.Add64(t1, 0, c)
		var t2 uint64
		if u2 != 0 {
			l1, l0 := bits.Mul64(u2, base2Lo)
			h1, h0 := bits.Mul64(u2, base2Hi)
			t0, c = bits.Add64(t0, l0, 0)
			var c1, c2 uint64
			t1, c1 = bits.Add64(t1, l1, c)
			t1, c2 = bits.Add64(t1, h0, 0)
			t2 = h1 + c1 + c2
		}
		uHi := t2<<lz | t1>>shift
		uLo := t1<<lz | t0>>shift
		var qhat uint64
		if uHi >= d {
			qhat = Base - 1
		} else {
			qhat, _ = arith.DivMod2By1(uHi, uLo, d, inv)
			if qhat >= Base {
				qhat = Base - 1
			}
		}
		if qhat == 0 {
			qs[j] = 0
			continue
		}
		qs[j] = knuthSubStep(u[j:j+vn+1], v, qhat)
	}

	return finishKnuth(u, vn, qs)
}

//go:noinline
func divModKnuthSmallTop(u []uint64, un int, v, qs []uint64, vTop, vLo uint64) ([]uint64, bool) {
	vn := len(v)
	qLen := un - vn + 1
	// V < 2^64 (vTop <= 18): exact 64-bit normalized divisor d = vLo << lz.
	lz := uint(bits.LeadingZeros64(vLo)) // 0 <= lz <= 4
	d := vLo << lz
	inv := reciprocalNorm64(d)
	if qLen >= 3 && vn <= bzThreshold {
		var wBuf [bzThreshold]uint64
		ws := wBuf[:vn]
		for i, vi := range v {
			ws[i], _ = DivBase128(vi, 0)
		}
		for j := un - vn; j >= 0; j-- {
			u2 := u[j+vn]
			u1 := u[j+vn-1]
			u0 := u[j+vn-2]
			if u2 == 0 && u1 < vTop {
				qs[j] = 0
				continue
			}
			t1, t0 := bits.Mul64(u1, Base)
			var c uint64
			t0, c = bits.Add64(t0, u0, 0)
			t1, _ = bits.Add64(t1, 0, c)
			if u2 != 0 {
				p1, p0 := bits.Mul64(u2, base2Lo)
				t0, c = bits.Add64(t0, p0, 0)
				t1, _ = bits.Add64(t1, p1, c)
				t1 += u2 * base2Hi
			}
			var uHi, uLo uint64
			if lz == 0 {
				uHi, uLo = t1, t0
			} else {
				uHi = t1<<lz | t0>>(64-lz)
				uLo = t0 << lz
			}
			var qhat uint64
			if uHi >= d {
				qhat = Base - 1
			} else {
				qhat, _ = arith.DivMod2By1(uHi, uLo, d, inv)
				if qhat >= Base {
					qhat = Base - 1
				}
			}
			if qhat == 0 {
				qs[j] = 0
				continue
			}
			carry := knuthSubStepPrecomp(u[j:j+vn], v, &wBuf, qhat)
			if u[j+vn] < carry {
				qhat = knuthAddBack(u[j:j+vn+1], v, qhat, carry)
			} else {
				u[j+vn] -= carry
			}
			qs[j] = qhat
		}
		return finishKnuth(u, vn, qs)
	}
	for j := un - vn; j >= 0; j-- {
		u2 := u[j+vn]
		u1 := u[j+vn-1]
		u0 := u[j+vn-2]
		if u2 == 0 && u1 < vTop {
			qs[j] = 0
			continue
		}
		t1, t0 := bits.Mul64(u1, Base)
		var c uint64
		t0, c = bits.Add64(t0, u0, 0)
		t1, _ = bits.Add64(t1, 0, c)
		if u2 != 0 {
			p1, p0 := bits.Mul64(u2, base2Lo)
			t0, c = bits.Add64(t0, p0, 0)
			t1, _ = bits.Add64(t1, p1, c)
			t1 += u2 * base2Hi
		}
		var uHi, uLo uint64
		if lz == 0 {
			uHi, uLo = t1, t0
		} else {
			uHi = t1<<lz | t0>>(64-lz)
			uLo = t0 << lz
		}
		var qhat uint64
		if uHi >= d {
			qhat = Base - 1
		} else {
			qhat, _ = arith.DivMod2By1(uHi, uLo, d, inv)
			if qhat >= Base {
				qhat = Base - 1
			}
		}
		if qhat == 0 {
			qs[j] = 0
			continue
		}
		qs[j] = knuthSubStep(u[j:j+vn+1], v, qhat)
	}
	return finishKnuth(u, vn, qs)
}

func finishKnuth(u []uint64, vn int, qs []uint64) ([]uint64, bool) {
	zero := true
	for _, ul := range u[:vn] {
		if ul != 0 {
			zero = false
			break
		}
	}
	if vn < len(u) {
		clear(u[vn:])
	}
	return Trim(qs), zero
}

//go:noinline
func knuthAddBack(u, v []uint64, qhat, carry uint64) uint64 {
	vn := len(v)
	us := u[:vn]
	remBorrow := carry - u[vn]
	for remBorrow > 0 {
		qhat--
		remBorrow -= addInPlace(us, v)
	}
	u[vn] = 0
	return qhat
}

// knuthSubStepPrecomp is a leaf function (zero stack frame, all args in registers)
// that subtracts qhat * v from us[:len(v)] using precomputed w[i] = floor(v[i]*2^64/Base)
// and returns the borrow/carry out into u[j+vn].
func knuthSubStepPrecomp(us, v []uint64, w *[bzThreshold]uint64, qhat uint64) uint64 {
	vn := len(v)
	us = us[:vn]
	ws := w[:vn]
	const base = int64(Base)
	var carry uint64
	for i, vi := range v {
		nextCarry, _ := bits.Mul64(qhat, ws[i])
		prodLo := qhat*vi - nextCarry*Base
		if prodLo >= Base {
			prodLo -= Base
			nextCarry++
		}
		// Break carry critical path: reduce us[i]-prodLo independently of carry,
		// so carry latency across iterations is only SUBQ + SARQ + SUBQ (3 cycles).
		d := int64(us[i]) - int64(prodLo)
		m1 := d >> 63
		d += m1 & base
		nextCarry -= uint64(m1)
		d -= int64(carry)
		m2 := d >> 63
		us[i] = uint64(d + (m2 & base))
		carry = nextCarry - uint64(m2)
	}
	return carry
}

// knuthSubStep subtracts qhat * v from u[:len(v)+1] in place and adds v back
// (at most twice) if qhat overshot, returning the exact quotient limb.
func knuthSubStep(u, v []uint64, qhat uint64) uint64 {
	vn := len(v)
	us := u[:vn]
	const base = int64(Base)
	var carry uint64
	for i, vi := range v {
		pHi, pLo := bits.Mul64(qhat, vi)
		nextCarry, prodLo := divBase128Fast(pHi, pLo)
		d := int64(us[i]) - int64(prodLo)
		m1 := d >> 63
		d += m1 & base
		nextCarry -= uint64(m1)
		d -= int64(carry)
		m2 := d >> 63
		us[i] = uint64(d + (m2 & base))
		carry = nextCarry - uint64(m2)
	}
	if u[vn] < carry {
		return knuthAddBack(u, v, qhat, carry)
	}
	u[vn] -= carry
	return qhat
}

// divModBZ executes Burnikel–Ziegler recursive division for vn >= bzThreshold.
func divModBZ(u []uint64, un int, v, q, scratch []uint64) ([]uint64, bool) {
	vn := len(v)
	qLen := un - vn + 1
	clear(q)

	n := bzBlockSize(vn)
	pad := n - vn

	// Compute power-of-2 normalization shift s so v*2^s has top limb in [Base/2, Base).
	vTop := v[vn-1]
	lz := uint(bits.LeadingZeros64(vTop))
	s := lz - 4
	if vTop<<s >= Base {
		s--
	}

	need := DivModScratch(un, vn)
	var work []uint64
	if len(scratch) >= need {
		work = scratch[:need]
	} else if need <= divStackScratch {
		var stack [divStackScratch]uint64
		work = stack[:need]
	} else {
		work = make([]uint64, need)
	}

	// Carve buffers from work: bNorm(n), z(2n), r(n), qi(n), aNorm(tMax*n), sub.
	off := 0
	bNorm := work[off : off+n]
	off += n
	z := work[off : off+2*n]
	off += 2 * n
	r := work[off : off+n]
	off += n
	qi := work[off : off+n]
	off += n

	aLen := pad + un + 1
	tMax := max(2, (aLen+n-1)/n) + 1
	aNorm := work[off : off+tMax*n]
	off += tMax * n
	subScratch := work[off:]

	// Normalize and pad v into bNorm.
	clear(bNorm[:pad])
	if s == 0 {
		copy(bNorm[pad:], v)
	} else {
		c := mulPow2(bNorm[pad:], v, s)
		if c != 0 {
			// v * 2^s landed in [Base^vn, 2*Base^vn); halve to [Base^vn/2, Base^vn).
			s--
			div2InPlaceWithTop(bNorm[pad:], c)
		}
	}

	// Normalize and pad u into aNorm.
	clear(aNorm[:pad])
	var topLen int
	if s == 0 {
		copy(aNorm[pad:pad+un], u[:un])
		topLen = pad + un
	} else {
		c := mulPow2(aNorm[pad:pad+un], u[:un], s)
		if c != 0 {
			aNorm[pad+un] = c
			topLen = pad + un + 1
		} else {
			topLen = pad + un
		}
	}
	for topLen > 0 && aNorm[topLen-1] == 0 {
		topLen--
	}
	if topLen < n {
		// Unreachable since un >= vn and v[vn-1] != 0, unless u[:un] was all zero.
		clear(u)
		return q[:0], true
	}

	t := max(2, (topLen+n-1)/n)
	clear(aNorm[topLen : t*n])
	if Compare(aNorm[(t-1)*n:t*n], bNorm) >= 0 {
		clear(aNorm[t*n : (t+1)*n])
		t++
	}

	// Block loop from most significant block down to block 0.
	copy(z[:2*n], aNorm[(t-2)*n:t*n])
	for i := t - 2; i >= 0; i-- {
		if i < t-2 {
			copy(z[:n], aNorm[i*n:(i+1)*n])
			copy(z[n:2*n], r)
		}
		div2n1n(qi, r, z, bNorm, subScratch)
		dstOff := i * n
		if dstOff < qLen {
			copyLen := min(n, qLen-dstOff)
			copy(q[dstOff:dstOff+copyLen], qi[:copyLen])
		}
	}

	// Unpad remainder r[pad:n] and unnormalize by right-shifting s bits into u[:vn].
	if s == 0 {
		copy(u[:vn], r[pad:n])
	} else {
		divPow2(u[:vn], r[pad:n], s)
	}
	zero := true
	for _, ul := range u[:vn] {
		if ul != 0 {
			zero = false
			break
		}
	}
	if vn < len(u) {
		clear(u[vn:])
	}
	return Trim(q[:qLen]), zero
}

// div2n1n divides 2n-limb a by n-limb normalized b (b[n-1] >= Base/2, a < b*B^n),
// writing the n-limb quotient into q and n-limb remainder into r.
func div2n1n(q, r, a, b, scratch []uint64) {
	n := len(b)
	if n < bzThreshold || n&1 != 0 {
		uBuf := scratch[:2*n+1]
		copy(uBuf[:2*n], a)
		uBuf[2*n] = 0
		un := 2 * n
		for un > 0 && uBuf[un-1] == 0 {
			un--
		}
		if un < n {
			clear(q[:n])
			copy(r[:n], uBuf[:n])
			return
		}
		// Knuth D expects q of len >= un-n+1 <= n+1; since a < b*B^n, q < B^n,
		// so q[n] (if un == 2*n) is guaranteed 0. Handle un == 2*n cleanly.
		if un == 2*n {
			// Run Knuth into scratch? Wait: q has length n, un-n+1 == n+1!
			// Avoid out-of-bounds on q[n] by checking u[2*n-1:n] < b (guaranteed).
			// Actually knuth for un=2*n writes q[n] = 0 on the very first step
			// because a[n:2*n] < b! So pass uBuf with un=2*n into a dedicated
			// helper or a q-buffer of n+1 limbs? Wait: a[n:2*n] < b means the
			// top quotient limb at j = n is ALWAYS 0, so we only need j = n-1..0!
			divModKnuth2n1n(uBuf, b, q[:n])
			copy(r[:n], uBuf[:n])
			return
		}
		divModKnuth(uBuf, un, b, q[:n])
		copy(r[:n], uBuf[:n])
		return
	}
	h := n / 2
	z2 := scratch[:3*h]
	sub := scratch[3*h:]
	// First half: [a_1, a_2, a_3] = a[h : 2*n] -> q[h:n], r1 in z2[h:3*h].
	div3n2n(q[h:n], z2[h:3*h], a[h:2*n], b, sub)
	// Second half: [r1, a_4] = z2 -> q[:h], r.
	copy(z2[:h], a[:h])
	div3n2n(q[:h], r, z2, b, sub)
}

// divModKnuth2n1n divides 2n-limb uBuf (with uBuf[n:2*n] < v and uBuf[2*n] == 0)
// by n-limb v, writing the n-limb quotient into q[:n] and leaving the remainder
// in uBuf[:n].
func divModKnuth2n1n(u, v, q []uint64) {
	vn := len(v)
	vTop := v[vn-1]
	vSec := v[vn-2]
	vHi, vLo := bits.Mul64(vTop, Base)
	var vc uint64
	vLo, vc = bits.Add64(vLo, vSec, 0)
	vHi += vc
	// Since b is normalized (vTop >= Base/2 > 18), vHi is always > 0.
	lz := uint(bits.LeadingZeros64(vHi))
	shift := 64 - lz
	d := vHi<<lz | vLo>>shift
	inv := reciprocalNorm64(d)

	var wBuf [bzThreshold]uint64
	ws := wBuf[:vn]
	for i, vi := range v {
		ws[i], _ = DivBase128(vi, 0)
	}
	for j := vn - 1; j >= 0; j-- {
		u2 := u[j+vn]
		u1 := u[j+vn-1]
		u0 := u[j+vn-2]
		if u2 == 0 && u1 < vTop {
			q[j] = 0
			continue
		}
		t1, t0 := bits.Mul64(u1, Base)
		var c uint64
		t0, c = bits.Add64(t0, u0, 0)
		t1, _ = bits.Add64(t1, 0, c)
		var t2 uint64
		if u2 != 0 {
			l1, l0 := bits.Mul64(u2, base2Lo)
			h1, h0 := bits.Mul64(u2, base2Hi)
			t0, c = bits.Add64(t0, l0, 0)
			var c1, c2 uint64
			t1, c1 = bits.Add64(t1, l1, c)
			t1, c2 = bits.Add64(t1, h0, 0)
			t2 = h1 + c1 + c2
		}
		uHi := t2<<lz | t1>>shift
		uLo := t1<<lz | t0>>shift
		var qhat uint64
		if uHi >= d {
			qhat = Base - 1
		} else {
			qhat, _ = arith.DivMod2By1(uHi, uLo, d, inv)
			if qhat >= Base {
				qhat = Base - 1
			}
		}
		if qhat == 0 {
			q[j] = 0
			continue
		}
		carry := knuthSubStepPrecomp(u[j:j+vn], v, &wBuf, qhat)
		if u[j+vn] < carry {
			qhat = knuthAddBack(u[j:j+vn+1], v, qhat, carry)
		} else {
			u[j+vn] -= carry
		}
		q[j] = qhat
	}
}

// div3n2n divides 3h-limb a by 2h-limb normalized b (b[2h-1] >= Base/2,
// a[h:3h] < b), writing the h-limb quotient into q and 2h-limb remainder into r.
func div3n2n(q, r, a, b, scratch []uint64) {
	h := len(q)
	b1 := b[h : 2*h]
	b2 := b[:h]
	a1 := a[2*h : 3*h]
	a2 := a[h : 2*h]
	a3 := a[:h]

	var r1Hi uint64
	if Compare(a1, b1) < 0 {
		div2n1n(q, r[h:2*h], a[h:3*h], b1, scratch)
	} else {
		for i := range q {
			q[i] = Base - 1
		}
		r1Hi = addLimbsEq(r[h:2*h], a2, b1)
	}
	copy(r[:h], a3)

	// D = q * b2 (2h limbs).
	d := scratch[:2*h]
	mulSquare(d, q, b2, scratch[2*h:])

	// Subtract D from (r1Hi, r[:2*h]); add b back at most twice if negative.
	borrow := subInPlace(r[:2*h], d)
	if r1Hi < borrow {
		remBorrow := borrow - r1Hi
		for remBorrow > 0 {
			decLimbs(q)
			remBorrow -= addInPlace(r[:2*h], b)
		}
	}
}

func decLimbs(s []uint64) {
	for i := range s {
		if s[i] > 0 {
			s[i]--
			return
		}
		s[i] = Base - 1
	}
}

// mulPow2 computes dst[:len(src)] = (src * 2^s) mod Base^len(src) and returns
// the high carry limb, for 1 <= s <= 59.
func mulPow2(dst, src []uint64, s uint) uint64 {
	n := len(src)
	dst = dst[:n]
	shiftR := 64 - s
	var carry uint64
	for i, v := range src {
		hi := v >> shiftR
		lo := v << s
		nextCarry, prodLo := divBase128Fast(hi, lo)
		sum := prodLo + carry
		if sum >= Base {
			sum -= Base
			nextCarry++
		}
		dst[i] = sum
		carry = nextCarry
	}
	return carry
}

// divPow2 computes dst[:len(src)] = floor(src / 2^s) for 1 <= s <= 59 (exact
// when src is a multiple of 2^s).
func divPow2(dst, src []uint64, s uint) {
	n := len(src)
	dst = dst[:n]
	shiftL := 64 - s
	mask := (uint64(1) << s) - 1
	var rem uint64
	for i := n - 1; i >= 0; i-- {
		hi, lo := bits.Mul64(rem, Base)
		var c uint64
		lo, c = bits.Add64(lo, src[i], 0)
		hi, _ = bits.Add64(hi, 0, c)
		dst[i] = hi<<shiftL | lo>>s
		rem = lo & mask
	}
}

// div2InPlaceWithTop computes s = (top*Base^len(s) + s) / 2 in place (for top <= 1).
func div2InPlaceWithTop(s []uint64, top uint64) {
	rem := top
	for i := len(s) - 1; i >= 0; i-- {
		cur := rem*Base + s[i]
		s[i] = cur >> 1
		rem = cur & 1
	}
}

// DoubleCompare doubles remainder r[:vn] in place (r must have length >= vn+1)
// and classifies 2*r against divisor y, returning arith.HalfExact when remZero.
func DoubleCompare(r []uint64, vn int, y []uint64, remZero bool) arith.HalfClass {
	if remZero {
		return arith.HalfExact
	}
	rs := r[:vn]
	var carry uint64
	for i, v := range rs {
		t := v<<1 + carry
		if t >= Base {
			t -= Base
			carry = 1
		} else {
			carry = 0
		}
		rs[i] = t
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
