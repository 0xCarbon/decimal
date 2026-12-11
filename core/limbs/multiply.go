// SPDX-License-Identifier: Apache-2.0

package limbs

import "math/bits"

const (
	karatsubaThreshold    = 28
	sqrKaratsubaThreshold = 34
	toom3Threshold        = 300
	sqrToom3Threshold     = 300
	mulStackScratch       = 512 // 4 KB max stack scratch
)

// MulScratch returns the minimum scratch length in uint64 limbs required by
// MulWithScratch for operands of lengths na and nb without heap allocation.
func MulScratch(na, nb int) int {
	if na <= 0 || nb <= 0 {
		return 0
	}
	if na > nb {
		na, nb = nb, na
	}
	if na < karatsubaThreshold {
		return 0
	}
	if na == nb {
		return mulSquareScratch(na)
	}
	rem := nb % na
	// Rectangular decomposition uses a 2*na product buffer plus max of square
	// scratch and recursive tail scratch for (rem, na).
	return 2*na + max(mulSquareScratch(na), MulScratch(rem, na))
}

func mulSquareScratch(n int) int {
	if n < karatsubaThreshold {
		return 0
	}
	if n >= toom3Threshold {
		k := (n + 2) / 3
		return 8*k + 3 + mulSquareScratch(k)
	}
	hiLen := (n + 1) / 2
	return 4*hiLen + 1 + mulSquareScratch(hiLen)
}

// SqrScratch returns the minimum scratch length in uint64 limbs required by
// Sqr for an operand of length n without heap allocation.
func SqrScratch(n int) int {
	if n < sqrKaratsubaThreshold {
		return 0
	}
	if n >= sqrToom3Threshold {
		k := (n + 2) / 3
		return 7*k + 3 + SqrScratch(k)
	}
	hiLen := (n + 1) / 2
	return 3*hiLen + 1 + SqrScratch(hiLen)
}

// Mul writes the base-10^18 product of a and b into out, which must be zeroed
// and hold at least len(a)+len(b)-1 limbs (len(a)+len(b) guarantees no carry
// overflow). It returns false if the product exceeds len(out).
func Mul(out, a, b []uint64) bool {
	return MulWithScratch(out, a, b, nil)
}

// MulWithScratch writes the base-10^18 product of a and b into out using
// caller-supplied scratch (sized via MulScratch(len(a), len(b)) for zero heap
// allocations). It returns false if the product exceeds len(out).
func MulWithScratch(out, a, b, scratch []uint64) bool {
	na, nb := len(a), len(b)
	if na == 0 || nb == 0 {
		return true
	}
	if min(na, nb) < karatsubaThreshold {
		return combaLimbs36(out, a, b)
	}
	if len(out) >= na+nb {
		need := MulScratch(na, nb)
		if len(scratch) >= need {
			mulDispatch(out[:na+nb], a, b, scratch[:need])
		} else if need <= mulStackScratch {
			mulDispatchStack(out[:na+nb], a, b)
		} else {
			work := make([]uint64, need)
			mulDispatch(out[:na+nb], a, b, work)
		}
		if len(out) > na+nb {
			clear(out[na+nb:])
		}
		return true
	}
	// len(out) < na+nb: compute full product into workspace and verify fit.
	need := na + nb + MulScratch(na, nb)
	var buf []uint64
	if len(scratch) >= need {
		buf = scratch[:need]
	} else if need <= mulStackScratch {
		var stack [mulStackScratch]uint64
		buf = stack[:need]
	} else {
		buf = make([]uint64, need)
	}
	full := buf[:na+nb]
	mulDispatch(full, a, b, buf[na+nb:])
	for _, v := range full[len(out):] {
		if v != 0 {
			return false
		}
	}
	copy(out, full[:len(out)])
	return true
}

//go:noinline
func mulDispatchStack(dst, a, b []uint64) {
	var stack [mulStackScratch]uint64
	mulDispatch(dst, a, b, stack[:])
}

func mulDispatch(dst, a, b, work []uint64) {
	if len(a) == len(b) {
		mulSquare(dst, a, b, work)
		return
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	na := len(a)
	multiplyRect(dst, a, b, work[:2*na], work[2*na:])
}

// FillSquare writes the base-10^18 square a * a into dst. It is a convenience
// wrapper around Sqr(dst, a, nil).
func FillSquare(dst, a []uint64) bool {
	return Sqr(dst, a, nil)
}

// Sqr computes the base-10^18 square a * a into dst using symmetric Comba,
// Karatsuba, and Toom-3 squaring with optional caller-supplied scratch (sized
// via SqrScratch(len(a)) for zero heap allocations). dst need not be pre-zeroed
// and must hold at least 2*len(a)-1 limbs (2*len(a) guarantees no overflow).
// It returns false if the square exceeds len(dst).
func Sqr(dst, a, scratch []uint64) bool {
	n := len(a)
	if n == 0 {
		clear(dst)
		return true
	}
	if n < sqrKaratsubaThreshold {
		return sqrComba36Checked(dst, a)
	}
	if len(dst) >= 2*n {
		need := SqrScratch(n)
		if len(scratch) >= need {
			sqrSquare(dst[:2*n], a, scratch[:need])
		} else if need <= mulStackScratch {
			sqrDispatchStack(dst[:2*n], a)
		} else {
			work := make([]uint64, need)
			sqrSquare(dst[:2*n], a, work)
		}
		if len(dst) > 2*n {
			clear(dst[2*n:])
		}
		return true
	}
	need := 2*n + SqrScratch(n)
	var buf []uint64
	if len(scratch) >= need {
		buf = scratch[:need]
	} else if need <= mulStackScratch {
		var stack [mulStackScratch]uint64
		buf = stack[:need]
	} else {
		buf = make([]uint64, need)
	}
	full := buf[:2*n]
	sqrSquare(full, a, buf[2*n:])
	for _, v := range full[len(dst):] {
		if v != 0 {
			return false
		}
	}
	copy(dst, full[:len(dst)])
	return true
}

//go:noinline
func sqrDispatchStack(dst, a []uint64) {
	var stack [mulStackScratch]uint64
	sqrSquare(dst, a, stack[:])
}

// MulScalar is single-buffer base-10^18 schoolbook multiplication into zeroed out.
func MulScalar(out, a, b []uint64) bool {
	nb := len(b)
	if len(a) == 0 || nb == 0 {
		return true
	}
	for i, ai := range a {
		if ai == 0 {
			continue
		}
		var carry uint64
		row := out[i : i+nb]
		for j, bj := range b {
			hi, lo := bits.Mul64(ai, bj)
			var c1, c2 uint64
			lo, c1 = bits.Add64(lo, row[j], 0)
			lo, c2 = bits.Add64(lo, carry, 0)
			hi += c1 + c2
			carry, row[j] = divBase128Fast(hi, lo)
		}
		for index := i + nb; carry != 0 && index < len(out); index++ {
			sum := out[index] + carry
			if sum >= Base {
				out[index] = sum - Base
				carry = 1
			} else {
				out[index] = sum
				carry = 0
			}
		}
		if carry != 0 {
			return false
		}
	}
	return true
}

// Comba writes the normalized base-10^18 product of a and b into out.
// It returns false if a nonzero limb falls past len(out).
func Comba(out, a, b []uint64) bool {
	na, nb := len(a), len(b)
	if na == 0 || nb == 0 {
		return true
	}
	if min(na, nb) <= 36 {
		return combaLimbs36(out, a, b)
	}
	var t0, t1, t2 uint64
	k := 0
	for ; k < na+nb-1; k++ {
		start := max(0, k-nb+1)
		end := min(k, na-1)
		cnt := end - start + 1
		as := a[start : start+cnt]
		bs := b[k-end : k-end+cnt]
		bs = bs[:len(as)]
		for j, av := range as {
			hi, lo := bits.Mul64(av, bs[len(bs)-1-j])
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1, c = bits.Add64(t1, hi, c)
			t2, _ = bits.Add64(t2, 0, c)
		}
		var r uint64
		t2, t1, t0, r = DivBase192(t2, t1, t0)
		if k < len(out) {
			out[k] = r
		} else if r != 0 {
			return false
		}
	}
	for ; t0|t1|t2 != 0; k++ {
		var r uint64
		t2, t1, t0, r = DivBase192(t2, t1, t0)
		if k < len(out) {
			out[k] = r
		} else if r != 0 {
			return false
		}
	}
	if k < len(out) {
		clear(out[k:])
	}
	return true
}

// combaLimbs36 writes the Comba product of a and b into out when
// min(len(a), len(b)) <= 36. Each column sum stays below 36*10^36 + 2*2^64 < 2*10^18*2^64,
// so a 128-bit accumulator (ADDQ+ADCQ), one optional subtract of Base from t1,
// and one DivBase128 suffice per column.
func combaLimbs36(out, a, b []uint64) bool {
	na, nb := len(a), len(b)
	if len(out) >= na+nb {
		combaFull36(out[:na+nb], a, b)
		if len(out) > na+nb {
			clear(out[na+nb:])
		}
		return true
	}
	var c0, c1 uint64
	for k := range na + nb - 1 {
		start := max(0, k-nb+1)
		end := min(k, na-1)
		cnt := end - start + 1
		as := a[start : start+cnt]
		bs := b[k-end : k-end+cnt]
		bs = bs[:len(as)]
		t0, t1 := c0, c1
		for j, av := range as {
			hi, lo := bits.Mul64(av, bs[len(bs)-1-j])
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1, _ = bits.Add64(t1, hi, c)
		}
		c1 = 0
		if t1 >= Base {
			t1 -= Base
			c1 = 1
		}
		var r uint64
		c0, r = DivBase128(t1, t0)
		if k < len(out) {
			out[k] = r
		} else if r != 0 {
			return false
		}
	}
	// c1 is guaranteed 0 on the final column since a*b < Base^(na+nb).
	if c0 != 0 {
		if na+nb-1 < len(out) {
			out[na+nb-1] = c0
		} else {
			return false
		}
	} else if na+nb-1 < len(out) {
		out[na+nb-1] = 0
	}
	if na+nb < len(out) {
		clear(out[na+nb:])
	}
	return true
}

func combaFull36(dst, a, b []uint64) {
	na, nb := len(a), len(b)
	dst = dst[:na+nb]
	var c0, c1 uint64
	for k := range na + nb - 1 {
		start := max(0, k-nb+1)
		end := min(k, na-1)
		cnt := end - start + 1
		as := a[start : start+cnt]
		bs := b[k-end : k-end+cnt]
		bs = bs[:len(as)]
		t0, t1 := c0, c1
		for j, av := range as {
			hi, lo := bits.Mul64(av, bs[len(bs)-1-j])
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1, _ = bits.Add64(t1, hi, c)
		}
		c1 = 0
		if t1 >= Base {
			t1 -= Base
			c1 = 1
		}
		c0, dst[k] = DivBase128(t1, t0)
	}
	dst[na+nb-1] = c0
}

// sqrComba36 computes dst[:2*len(a)] = a * a for 1 <= len(a) <= 36 using
// off-diagonal symmetry and a 128-bit accumulator (ADDQ+ADCQ).
func sqrComba36(dst, a []uint64) {
	n := len(a)
	dst = dst[:2*n]
	hi0, lo0 := bits.Mul64(a[0], a[0])
	c0, d0 := divBase128Fast(hi0, lo0)
	dst[0] = d0
	var c1 uint64
	for k := 1; k < 2*n-1; k++ {
		start := max(0, k-n+1)
		cnt := (k+1)/2 - start
		var s0, s1 uint64
		if cnt > 0 {
			as := a[start : start+cnt]
			hiStart := k/2 + 1
			bs := a[hiStart : hiStart+cnt]
			bs = bs[:len(as)]
			for j, av := range as {
				hi, lo := bits.Mul64(av, bs[len(bs)-1-j])
				var c uint64
				s0, c = bits.Add64(s0, lo, 0)
				s1, _ = bits.Add64(s1, hi, c)
			}
			// Double off-diagonal sum (< 18*10^36 -> < 36*10^36 < 2^125).
			s1 = s1<<1 | s0>>63
			s0 <<= 1
		}
		if k&1 == 0 {
			av := a[k>>1]
			hi, lo := bits.Mul64(av, av)
			var c uint64
			s0, c = bits.Add64(s0, lo, 0)
			s1, _ = bits.Add64(s1, hi, c)
		}
		var c uint64
		s0, c = bits.Add64(s0, c0, 0)
		s1, _ = bits.Add64(s1, c1, c)
		c1 = 0
		if s1 >= Base {
			s1 -= Base
			c1 = 1
		}
		c0, dst[k] = DivBase128(s1, s0)
	}
	dst[2*n-1] = c0
}

func sqrComba36Checked(dst, a []uint64) bool {
	n := len(a)
	if len(dst) >= 2*n {
		sqrComba36(dst[:2*n], a)
		if len(dst) > 2*n {
			clear(dst[2*n:])
		}
		return true
	}
	var full [72]uint64
	sqrComba36(full[:2*n], a)
	for _, v := range full[len(dst) : 2*n] {
		if v != 0 {
			return false
		}
	}
	copy(dst, full[:len(dst)])
	return true
}

func mulSquare(dst, a, b, work []uint64) {
	n := len(a)
	if n < karatsubaThreshold {
		combaFull36(dst[:2*n], a, b)
		return
	}
	if n >= toom3Threshold {
		toom3Mul(dst[:2*n], a, b, work)
		return
	}
	Karatsuba(dst[:2*n], a, b, work)
}

func sqrSquare(dst, a, work []uint64) {
	n := len(a)
	if n < sqrKaratsubaThreshold {
		sqrComba36(dst[:2*n], a)
		return
	}
	if n >= sqrToom3Threshold {
		toom3Sqr(dst[:2*n], a, work)
		return
	}
	karatsubaSqr(dst[:2*n], a, work)
}

// Karatsuba computes dst[:2*n] = a * b in base 10^18 for len(a)==len(b)==n
// using caller-provided scratch work (len(work) >= 4*n + 4*bits.Len(uint(n))).
func Karatsuba(dst, a, b, work []uint64) {
	n := len(a)
	if n < karatsubaThreshold {
		combaFull36(dst[:2*n], a, b)
		return
	}
	m := n / 2
	hiLen := n - m
	a0, a1 := a[:m], a[m:]
	b0, b1 := b[:m], b[m:]
	dst = dst[:2*n]
	z0 := dst[:2*m]
	z2 := dst[2*m : 2*n]
	mulSquare(z0, a0, b0, work)
	mulSquare(z2, a1, b1, work)

	sa := work[:hiLen]
	sb := work[hiLen : 2*hiLen]
	p := work[2*hiLen : 4*hiLen+1]
	subWork := work[4*hiLen+1:]

	ca := addLimbsSplit(sa, a0, a1)
	cb := addLimbsSplit(sb, b0, b1)

	mulSquare(p[:2*hiLen], sa, sb, subWork)
	p[2*hiLen] = 0
	if ca != 0 {
		p[2*hiLen] += addInPlace(p[hiLen:2*hiLen], sb)
	}
	if cb != 0 {
		p[2*hiLen] += addInPlace(p[hiLen:2*hiLen], sa)
	}
	if ca != 0 && cb != 0 {
		p[2*hiLen]++
	}
	subInPlacePropagate(p, z0)
	p[2*hiLen] -= subInPlace(p[:2*hiLen], z2)
	addAtOffset(dst, m, p)
}

func karatsubaSqr(dst, a, work []uint64) {
	n := len(a)
	if n < sqrKaratsubaThreshold {
		sqrComba36(dst[:2*n], a)
		return
	}
	m := n / 2
	hiLen := n - m
	a0, a1 := a[:m], a[m:]
	dst = dst[:2*n]
	z0 := dst[:2*m]
	z2 := dst[2*m : 2*n]
	sqrSquare(z0, a0, work)
	sqrSquare(z2, a1, work)

	sa := work[:hiLen]
	p := work[hiLen : 3*hiLen+1]
	subWork := work[3*hiLen+1:]

	ca := addLimbsSplit(sa, a0, a1)

	sqrSquare(p[:2*hiLen], sa, subWork)
	p[2*hiLen] = 0
	if ca != 0 {
		// (sa + B^hiLen)^2 = sa^2 + 2*sa*B^hiLen + B^(2*hiLen)
		p[2*hiLen] += addMulTiny(p[hiLen:2*hiLen], sa, 2) + 1
	}
	subInPlacePropagate(p, z0)
	p[2*hiLen] -= subInPlace(p[:2*hiLen], z2)
	addAtOffset(dst, m, p)
}

func multiplyRect(res, a, b, tmp, work []uint64) {
	if len(a) > len(b) {
		a, b = b, a
	}
	na, nb := len(a), len(b)
	if na == nb {
		mulSquare(res[:2*na], a, b, work)
		return
	}
	res = res[:na+nb]
	clear(res)
	off := 0
	for ; off+na <= nb; off += na {
		mulSquare(tmp[:2*na], a, b[off:off+na], work)
		addAtOffset(res, off, tmp[:2*na])
	}
	if rem := nb - off; rem > 0 {
		if rem >= karatsubaThreshold {
			// Recurse with swapped operands (rem < na).
			// Reuse tmp[:na+rem] as output buffer; allocate or reuse scratch.
			if rem == na {
				mulSquare(tmp[:2*na], a, b[off:], work)
			} else {
				MulWithScratch(tmp[:na+rem], b[off:], a, work)
			}
		} else {
			combaFull36(tmp[:na+rem], a, b[off:])
		}
		addAtOffset(res, off, tmp[:na+rem])
	}
}

// toom3Mul computes dst[:2*n] = a * b using Bodrato's 5-point Toom-3
// evaluation/interpolation at {0, 1, -1, -2, inf}.
func toom3Mul(dst, a, b, work []uint64) {
	n := len(a)
	k := (n + 2) / 3
	dst = dst[:2*n]
	a0, a1, a2 := a[:k], a[k:2*k], a[2*k:]
	b0, b1, b2 := b[:k], b[k:2*k], b[2*k:]

	r1 := work[:2*k+1]
	rm1 := work[2*k+1 : 4*k+2]
	rm2 := work[4*k+2 : 6*k+3]
	pa := work[6*k+3 : 7*k+3]
	pb := work[7*k+3 : 8*k+3]
	subWork := work[8*k+3:]

	// r0 = a0 * b0, r_inf = a2 * b2.
	mulSquare(dst[:2*k], a0, b0, subWork)
	mulSquare(dst[4*k:2*n], a2, b2, subWork)

	// Evaluate at +1: p0 = a0 + a2 (in rm1[:k]), p(1) = p0 + a1 (in pa[:k]).
	p0 := rm1[:k]
	q0 := rm2[:k]
	p0c := addLimbsShort(p0, a0, a2)
	q0c := addLimbsShort(q0, b0, b2)

	p1c := p0c + addLimbsEq(pa, p0, a1)
	q1c := q0c + addLimbsEq(pb, q0, b1)
	mulWithTop(r1, pa, pb, p1c, q1c, subWork)

	// Evaluate at -1: p(-1) = p0 - a1 (in pa[:k]), q(-1) = q0 - b1 (in pb[:k]).
	pm1c, pm1Neg := signedSubEq(pa, p0, p0c, a1, 0)
	qm1c, qm1Neg := signedSubEq(pb, q0, q0c, b1, 0)
	mulWithTop(rm1, pa, pb, pm1c, qm1c, subWork)
	rm1Neg := pm1Neg != qm1Neg

	// Evaluate at -2: p(-2) = 2*(p(-1) + a2) - a0 in place in pa[:k].
	pm2c, pm2Neg := evalNeg2InPlace(pa, pm1c, pm1Neg, a2, a0)
	qm2c, qm2Neg := evalNeg2InPlace(pb, qm1c, qm1Neg, b2, b0)
	mulWithTop(rm2, pa, pb, pm2c, qm2c, subWork)
	rm2Neg := pm2Neg != qm2Neg

	toom3Interpolate(dst, k, r1, rm1, rm1Neg, rm2, rm2Neg)
}

// toom3Sqr computes dst[:2*n] = a * a using 5-point Toom-3 squaring.
func toom3Sqr(dst, a, work []uint64) {
	n := len(a)
	k := (n + 2) / 3
	dst = dst[:2*n]
	a0, a1, a2 := a[:k], a[k:2*k], a[2*k:]

	r1 := work[:2*k+1]
	rm1 := work[2*k+1 : 4*k+2]
	rm2 := work[4*k+2 : 6*k+3]
	pa := work[6*k+3 : 7*k+3]
	subWork := work[7*k+3:]

	// r0 = a0^2, r_inf = a2^2.
	sqrSquare(dst[:2*k], a0, subWork)
	sqrSquare(dst[4*k:2*n], a2, subWork)

	// p0 = a0 + a2 (stored temporarily in rm1[:k]), p(1) = p0 + a1 (in pa[:k]).
	p0 := rm1[:k]
	p0c := addLimbsShort(p0, a0, a2)
	p1c := p0c + addLimbsEq(pa, p0, a1)
	sqrWithTop(r1, pa, p1c, subWork)

	// p(-1) = p0 - a1 (in pa[:k]); square is always non-negative.
	pm1c, pm1Neg := signedSubEq(pa, p0, p0c, a1, 0)
	sqrWithTop(rm1, pa, pm1c, subWork)

	// p(-2) = 2*(p(-1) + a2) - a0; square is always non-negative.
	pm2c, _ := evalNeg2InPlace(pa, pm1c, pm1Neg, a2, a0)
	sqrWithTop(rm2, pa, pm2c, subWork)

	toom3Interpolate(dst, k, r1, rm1, false, rm2, false)
}

// toom3Interpolate runs Bodrato's exact in-place interpolation and recombines
// c0 + c1*B^k + c2*B^(2k) + c3*B^(3k) + c4*B^(4k) into dst.
// On entry, dst[:2*k] holds c0 and dst[4*k:] holds c4.
func toom3Interpolate(dst []uint64, k int, r1, rm1 []uint64, rm1Neg bool, rm2 []uint64, rm2Neg bool) {
	r0 := dst[:2*k]
	rInf := dst[4*k:]

	// 1. t3 = (R(-2) - R(1)) / 3 in rm2.
	rm2Neg = signedSubInPlace(rm2, rm2Neg, r1, false)
	div3InPlace(rm2)

	// 2. t1 = (R(1) - R(-1)) / 2 in r1 (always >= 0).
	signedSubInPlace(r1, false, rm1, rm1Neg)
	div2InPlace(r1)

	// 3. t2 = R(-1) - R(0) in rm1.
	rm1Neg = signedSubInPlace(rm1, rm1Neg, r0, false)

	// 4. c3 = (t2 - t3)/2 + 2*c4 in rm2 (always >= 0).
	rm2Neg = signedSubInPlace(rm2, rm2Neg, rm1, rm1Neg) // t3 - t2
	rm2Neg = !rm2Neg                                    // t2 - t3
	div2InPlace(rm2)                                    // c3 - 2*c4
	rm2Neg = signedAddInPlace(rm2, rm2Neg, rInf, false)
	signedAddInPlace(rm2, rm2Neg, rInf, false)

	// 5. c2 = t2 + t1 - c4 in rm1 (always >= 0).
	rm1Neg = signedAddInPlace(rm1, rm1Neg, r1, false)
	signedSubInPlace(rm1, rm1Neg, rInf, false)

	// 6. c1 = t1 - c3 in r1 (always >= 0).
	subInPlace(r1, rm2)

	// 7. Recombine into dst (c0 is in dst[:2*k], c4 is in dst[4*k:]).
	clear(dst[2*k : 4*k])
	addAtOffset(dst, k, Trim(r1))
	addAtOffset(dst, 2*k, Trim(rm1))
	addAtOffset(dst, 3*k, Trim(rm2))
}

func mulWithTop(dst, a, b []uint64, aHi, bHi uint64, work []uint64) {
	k := len(a)
	mulSquare(dst[:2*k], a, b, work)
	top := aHi * bHi
	if aHi != 0 {
		top += addMulTiny(dst[k:2*k], b, aHi)
	}
	if bHi != 0 {
		top += addMulTiny(dst[k:2*k], a, bHi)
	}
	dst[2*k] = top
}

func sqrWithTop(dst, a []uint64, aHi uint64, work []uint64) {
	k := len(a)
	sqrSquare(dst[:2*k], a, work)
	top := aHi * aHi
	if aHi != 0 {
		top += addMulTiny(dst[k:2*k], a, 2*aHi)
	}
	dst[2*k] = top
}

// evalNeg2InPlace transforms (p, pHi, pNeg) representing p(-1) into
// 2*(p(-1) + a2) - a0 in place.
func evalNeg2InPlace(p []uint64, pHi uint64, pNeg bool, a2, a0 []uint64) (uint64, bool) {
	// Add a2 (>= 0).
	if !pNeg {
		pHi += addInPlaceShort(p, a2)
	} else {
		pHi, pNeg = signedSubShortInPlace(p, pHi, true, a2)
	}
	// Multiply by 2.
	pHi = pHi*2 + doubleInPlace(p)
	// Subtract a0 (>= 0).
	if pNeg {
		pHi += addInPlace(p, a0)
	} else {
		pHi, pNeg = signedSubShortInPlace(p, pHi, false, a0)
	}
	return pHi, pNeg
}

// --- Internal BCE-clean limb helpers ---

// addLimbsSplit computes dst[:len(a1)] = a0 + a1 where len(a0) <= len(a1) <= len(a0)+1,
// returning carry (0 or 1).
func addLimbsSplit(dst, a0, a1 []uint64) uint64 {
	m := len(a0)
	hiLen := len(a1)
	dst = dst[:hiLen]
	a1 = a1[:hiLen]
	var c uint64
	for i, v0 := range a0 {
		s := v0 + a1[i] + c
		if s >= Base {
			s -= Base
			c = 1
		} else {
			c = 0
		}
		dst[i] = s
	}
	if hiLen > m {
		s := a1[m] + c
		if s >= Base {
			s -= Base
			c = 1
		} else {
			c = 0
		}
		dst[m] = s
	}
	return c
}

// addLimbsEq computes dst = a + b for len(a) == len(b) == len(dst), returning carry.
func addLimbsEq(dst, a, b []uint64) uint64 {
	n := len(a)
	dst = dst[:n]
	b = b[:n]
	var c uint64
	for i, av := range a {
		s := av + b[i] + c
		if s >= Base {
			s -= Base
			c = 1
		} else {
			c = 0
		}
		dst[i] = s
	}
	return c
}

// addLimbsShort computes dst = a + b where len(b) <= len(a) == len(dst), returning carry.
func addLimbsShort(dst, a, b []uint64) uint64 {
	n := len(a)
	m := len(b)
	dst = dst[:n]
	var c uint64
	for i, bv := range b {
		s := a[i] + bv + c
		if s >= Base {
			s -= Base
			c = 1
		} else {
			c = 0
		}
		dst[i] = s
	}
	for i := m; i < n; i++ {
		s := a[i] + c
		if s >= Base {
			s -= Base
			c = 1
		} else {
			c = 0
		}
		dst[i] = s
	}
	return c
}

// addInPlace computes dst += src where len(dst) == len(src), returning carry.
func addInPlace(dst, src []uint64) uint64 {
	n := len(src)
	dst = dst[:n]
	var c uint64
	for i, sv := range src {
		s := dst[i] + sv + c
		if s >= Base {
			s -= Base
			c = 1
		} else {
			c = 0
		}
		dst[i] = s
	}
	return c
}

// addInPlaceShort computes dst += src where len(src) <= len(dst), returning carry.
func addInPlaceShort(dst, src []uint64) uint64 {
	var c uint64
	d := dst[:len(src)]
	for i, sv := range src {
		s := d[i] + sv + c
		if s >= Base {
			s -= Base
			c = 1
		} else {
			c = 0
		}
		d[i] = s
	}
	for i := len(src); c != 0 && i < len(dst); i++ {
		s := dst[i] + c
		if s >= Base {
			dst[i] = s - Base
		} else {
			dst[i] = s
			c = 0
		}
	}
	return c
}

// addAtOffset adds src into dst[off:] and propagates any carry within dst.
func addAtOffset(dst []uint64, off int, src []uint64) {
	if len(src) == 0 {
		return
	}
	d := dst[off : off+len(src)]
	var c uint64
	for i, sv := range src {
		s := d[i] + sv + c
		if s >= Base {
			s -= Base
			c = 1
		} else {
			c = 0
		}
		d[i] = s
	}
	for i := off + len(src); c != 0 && i < len(dst); i++ {
		s := dst[i] + c
		if s >= Base {
			dst[i] = s - Base
		} else {
			dst[i] = s
			c = 0
		}
	}
}

// subInPlace computes dst -= src where len(dst) == len(src), returning borrow (0 or 1).
func subInPlace(dst, src []uint64) uint64 {
	n := len(src)
	dst = dst[:n]
	var borrow uint64
	for i, sv := range src {
		dv := dst[i]
		sub := sv + borrow
		if dv < sub {
			dst[i] = dv + Base - sub
			borrow = 1
		} else {
			dst[i] = dv - sub
			borrow = 0
		}
	}
	return borrow
}

// subInPlacePropagate computes dst -= src where len(src) <= len(dst) and dst >= src.
func subInPlacePropagate(dst, src []uint64) {
	borrow := subInPlace(dst[:len(src)], src)
	for i := len(src); borrow != 0 && i < len(dst); i++ {
		if dst[i] == 0 {
			dst[i] = Base - 1
		} else {
			dst[i]--
			borrow = 0
		}
	}
}

// addMulTiny computes dst += m * src where len(dst) == len(src) and 1 <= m <= 16,
// returning carry < 17. Uses 64-bit arithmetic only (17*Base < 2^64).
func addMulTiny(dst, src []uint64, m uint64) uint64 {
	n := len(src)
	dst = dst[:n]
	var carry uint64
	for i, sv := range src {
		s := dst[i] + sv*m + carry
		if s >= Base {
			// s < 18 * Base < 2^64; fast quotient by Base without 128-bit math.
			q, _ := bits.Mul64(s>>18, 0x9392ee8e921d5d08)
			q >>= 41
			dst[i] = s - q*Base
			carry = q
		} else {
			dst[i] = s
			carry = 0
		}
	}
	return carry
}

// doubleInPlace multiplies s by 2 in place, returning carry (0 or 1).
func doubleInPlace(s []uint64) uint64 {
	var c uint64
	for i, v := range s {
		t := v<<1 + c
		if t >= Base {
			t -= Base
			c = 1
		} else {
			c = 0
		}
		s[i] = t
	}
	return c
}

// div2InPlace divides s by 2 in place (exact when s is even).
func div2InPlace(s []uint64) {
	var rem uint64
	for i := len(s) - 1; i >= 0; i-- {
		cur := rem*Base + s[i]
		s[i] = cur >> 1
		rem = cur & 1
	}
}

// div3InPlace divides s by 3 in place (exact when s is a multiple of 3).
// Because 3*Base < 2^62 < 2^64, rem*Base + s[i] never overflows uint64.
func div3InPlace(s []uint64) {
	var rem uint64
	for i := len(s) - 1; i >= 0; i-- {
		cur := rem*Base + s[i]
		q := cur / 3
		rem = cur - q*3
		s[i] = q
	}
}

// signedSubEq computes (a + aHi*B^k) - (b + bHi*B^k) for len(a) == len(b) == len(dst) == k,
// storing the magnitude in (dst, hi) and returning its sign.
func signedSubEq(dst, a []uint64, aHi uint64, b []uint64, bHi uint64) (hi uint64, neg bool) {
	cmp := cmpWithTop(a, aHi, b, bHi)
	if cmp >= 0 {
		borrow := subEq(dst, a, b)
		return aHi - bHi - borrow, false
	}
	borrow := subEq(dst, b, a)
	return bHi - aHi - borrow, true
}

func cmpWithTop(a []uint64, aHi uint64, b []uint64, bHi uint64) int {
	if aHi != bHi {
		if aHi < bHi {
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

func subEq(dst, a, b []uint64) uint64 {
	n := len(a)
	dst = dst[:n]
	b = b[:n]
	var borrow uint64
	for i, av := range a {
		sub := b[i] + borrow
		if av < sub {
			dst[i] = av + Base - sub
			borrow = 1
		} else {
			dst[i] = av - sub
			borrow = 0
		}
	}
	return borrow
}

// signedSubShortInPlace computes (p, pHi, pNeg) - (b, 0, false) for len(b) <= len(p),
// when pNeg == false, OR (p, pHi, true) + (b, 0, false) when pNeg == true (subtracting
// magnitudes of opposite signs). Specifically it computes:
//
//	(-1)^pNeg * (p + pHi*B^k) - (-1)^pNeg * b  --> wait: only called with opposite signs!
//
// Here it computes magnitude | (p + pHi*B^k) - b | and flips pNeg if b > (p + pHi*B^k).
func signedSubShortInPlace(p []uint64, pHi uint64, pNeg bool, b []uint64) (uint64, bool) {
	// Compare (p + pHi*B^k) vs b (where len(b) <= len(p)).
	cmp := 0
	if pHi != 0 {
		cmp = 1
	} else {
		for i := len(p) - 1; i >= len(b); i-- {
			if p[i] != 0 {
				cmp = 1
				break
			}
		}
		if cmp == 0 {
			for i := len(b) - 1; i >= 0; i-- {
				if p[i] != b[i] {
					if p[i] < b[i] {
						cmp = -1
					} else {
						cmp = 1
					}
					break
				}
			}
		}
	}
	if cmp >= 0 {
		borrow := subInPlace(p[:len(b)], b)
		for i := len(b); borrow != 0 && i < len(p); i++ {
			if p[i] == 0 {
				p[i] = Base - 1
			} else {
				p[i]--
				borrow = 0
			}
		}
		return pHi - borrow, pNeg
	}
	// b > p (so pHi == 0 and p[len(b):] == 0).
	var borrow uint64
	pb := p[:len(b)]
	for i, bv := range b {
		sub := pb[i] + borrow
		if bv < sub {
			pb[i] = bv + Base - sub
			borrow = 1
		} else {
			pb[i] = bv - sub
			borrow = 0
		}
	}
	return 0, !pNeg
}

// signedAddInPlace computes (a, aNeg) += (b, bNeg) in place (len(b) <= len(a))
// and returns the new sign of a. Requires the resulting magnitude to fit in a.
func signedAddInPlace(a []uint64, aNeg bool, b []uint64, bNeg bool) bool {
	if aNeg == bNeg {
		addInPlaceShort(a, b)
		return aNeg
	}
	return signedDiffInPlace(a, aNeg, b)
}

// signedSubInPlace computes (a, aNeg) -= (b, bNeg) in place (len(b) <= len(a))
// and returns the new sign of a.
func signedSubInPlace(a []uint64, aNeg bool, b []uint64, bNeg bool) bool {
	return signedAddInPlace(a, aNeg, b, !bNeg)
}

// signedDiffInPlace computes (-1)^aNeg * (|a| - |b|) in place for len(b) <= len(a).
func signedDiffInPlace(a []uint64, aNeg bool, b []uint64) bool {
	cmp := Compare(a, b)
	if cmp >= 0 {
		subInPlacePropagate(a, b)
		if cmp == 0 {
			return false
		}
		return aNeg
	}
	// |b| > |a|, so a[len(b):] are all zero.
	var borrow uint64
	ab := a[:len(b)]
	for i, bv := range b {
		sub := ab[i] + borrow
		if bv < sub {
			ab[i] = bv + Base - sub
			borrow = 1
		} else {
			ab[i] = bv - sub
			borrow = 0
		}
	}
	clear(a[len(b):])
	return !aNeg
}
