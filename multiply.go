// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math/bits"
	"runtime"
)

// pairedMultiplyKernel selects the paired-limb kernel at compile
// time. It is on only where bits.Mul64 is one instruction and the kernel
// is faster (amd64). 386 and wasm emulate Mul64, so they keep the
// base-10^9 scalar kernel, which is also the kernel's differential twin.
const pairedMultiplyKernel = runtime.GOARCH == "amd64"

// The scalar kernel's outer loop runs over a, so a long a with a short b
// is its slow orientation, while the paired kernel is symmetric.
// The thresholds are the amd64 crossovers BenchmarkMultiplyKernels shows:
// the paired kernel runs when a has at least pairedMultiplyOuterLimbs
// limbs, or when both operands have at least pairedMultiplyMinLimbs and one
// has pairedMultiplyMaxLimbs. A short a with a long b, 4×4 and 5×5 stay
// scalar: the kernels are within noise of each other there.
const (
	pairedMultiplyOuterLimbs = 8
	pairedMultiplyMinLimbs   = 4
	pairedMultiplyMaxLimbs   = 6
)

// pairedMultiplyShape reports whether the paired kernel runs for an a of
// outer limbs and a b of inner limbs.
func pairedMultiplyShape(outer, inner int) bool {
	return outer >= pairedMultiplyOuterLimbs ||
		min(outer, inner) >= pairedMultiplyMinLimbs && max(outer, inner) >= pairedMultiplyMaxLimbs
}

const (
	pairBase = decimalLimbBase * decimalLimbBase // 10^18
	// pairShift normalizes 10^18 (60 bits) so its top bit is set, as the
	// reciprocal division step requires.
	pairShift = 4
	pairNorm  = pairBase << pairShift
	// pairReciprocal is ⌊(2^128−1)/pairNorm⌋ − 2^64 (Möller–Granlund).
	pairReciprocal = 0x2725dd1d243aba0e
)

// fillMultiply writes the product of a and b into out, which must be zero
// and hold at least a.count+b.count−1 limbs, as the scalar kernel indexes;
// false reports a product longer than out, which the callers' n+m limbs
// rule out. The paired kernel is a fast path: on false the scalar kernel
// decides from a cleared out. Where the paired kernel is off, fillMultiply
// inlines to the scalar call.
func fillMultiply(out []uint32, a, b *coefficientView) bool {
	if multiplyPaired(a, b) {
		return fillMultiplyPaired(out, a, b) || fillMultiplyScalar(clearLimbs(out), a, b)
	}
	return fillMultiplyScalar(out, a, b)
}

// multiplyPaired reports whether fillMultiply runs the paired kernel for a
// times b; a is the scalar kernel's outer operand.
func multiplyPaired(a, b *coefficientView) bool {
	return pairedMultiplyKernel && pairedMultiplyShape(a.count, b.count)
}

// clearLimbs zeroes and returns s.
func clearLimbs(s []uint32) []uint32 {
	clear(s)
	return s
}

// fillMultiplyScalar is single-buffer base-10^9 schoolbook multiplication.
// Each inner sum stays below 10^18+2*10^9, within uint64.
func fillMultiplyScalar(out []uint32, a, b *coefficientView) bool {
	as, bs := a.limbSlice(), b.limbSlice()
	nb := len(bs)
	for i, al := range as {
		ai := uint64(al)
		if ai == 0 {
			continue
		}
		var carry uint64
		row := out[i : i+nb]
		for j, bl := range bs {
			sum := ai*uint64(bl) + uint64(row[j]) + carry
			q := sum / decimalLimbBase
			row[j] = uint32(sum - q*decimalLimbBase)
			carry = q
		}
		for index := i + nb; carry != 0 && index < len(out); index++ {
			sum := uint64(out[index]) + carry
			q := sum / decimalLimbBase
			out[index] = uint32(sum - q*decimalLimbBase)
			carry = q
		}
		if carry != 0 {
			return false
		}
	}
	return true
}

const karatsubaThreshold = 18

// packPairs packs base-10^9 limbs into base-10^18 pairs in O(len(s)).
func packPairs(dst []uint64, s []uint32) {
	full := len(s) / 2
	for i := range full {
		dst[i] = uint64(s[2*i]) + uint64(s[2*i+1])*decimalLimbBase
	}
	if len(s)&1 != 0 {
		dst[full] = uint64(s[len(s)-1])
	}
}

// combaPairs18 writes the Comba product of pre-packed base-10^18 slices into
// base-10^9 limbs out when min(len(ap), len(bp)) <= 18. With at most 18 terms
// per column, each column sum stays below 18·10^36 + 2^64 < 10^18·2^64, so
// the accumulator fits 128 bits and one pairDivStep divides each column.
func combaPairs18(out []uint32, ap, bp []uint64) bool {
	na, nb := len(ap), len(bp)
	var carry uint64
	for k := range na + nb - 1 {
		i, end := max(0, k-nb+1), min(k, na-1)
		_ = ap[end]
		_ = bp[k-i]
		t0, t1 := carry, uint64(0)
		for ; i <= end; i++ {
			hi, lo := bits.Mul64(ap[i], bp[k-i])
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1 += hi + c
		}
		var r uint64
		carry, r = pairDivStep(t1<<pairShift|t0>>(64-pairShift), t0<<pairShift)
		if !storePair(out, k, r>>pairShift) {
			return false
		}
	}
	if carry != 0 && !storePair(out, na+nb-1, carry) {
		return false
	}
	return true
}

// combaPairsToPairs18 writes the normalized base-10^18 product of a and b into
// dst[:len(a)+len(b)] for min(len(a), len(b)) <= 18.
func combaPairsToPairs18(dst, a, b []uint64) {
	na, nb := len(a), len(b)
	var carry uint64
	for k := range na + nb - 1 {
		i, end := max(0, k-nb+1), min(k, na-1)
		_ = a[end]
		_ = b[k-i]
		t0, t1 := carry, uint64(0)
		for ; i <= end; i++ {
			hi, lo := bits.Mul64(a[i], b[k-i])
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1 += hi + c
		}
		var r uint64
		carry, r = pairDivStep(t1<<pairShift|t0>>(64-pairShift), t0<<pairShift)
		dst[k] = r >> pairShift
	}
	dst[na+nb-1] = carry
}

// combaPairsToPairs writes the normalized base-10^18 product of a and b into
// dst[:len(a)+len(b)].
func combaPairsToPairs(dst, a, b []uint64) {
	na, nb := len(a), len(b)
	if min(na, nb) <= 18 {
		combaPairsToPairs18(dst, a, b)
		return
	}
	var t0, t1, t2 uint64
	for k := range na + nb - 1 {
		i, end := max(0, k-nb+1), min(k, na-1)
		_ = a[end]
		_ = b[k-i]
		for ; i <= end; i++ {
			hi, lo := bits.Mul64(a[i], b[k-i])
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1, c = bits.Add64(t1, hi, c)
			t2 += c
		}
		var r uint64
		t2, t1, t0, r = pairDivide(t2, t1, t0)
		dst[k] = r
	}
	dst[na+nb-1] = t0
}

// karatsubaPairs computes dst[:2*n] = a * b in base 10^18 for len(a)==len(b)==n
// using only caller-provided stack scratch work (no heap allocations).
func karatsubaPairs(dst, a, b, work []uint64) {
	n := len(a)
	if n < karatsubaThreshold {
		combaPairsToPairs18(dst[:2*n], a, b)
		return
	}
	m := n / 2
	hiLen := n - m
	a0, a1 := a[:m], a[m:]
	b0, b1 := b[:m], b[m:]
	z0 := dst[:2*m]
	z2 := dst[2*m : 2*n]
	karatsubaPairs(z0, a0, b0, work)
	karatsubaPairs(z2, a1, b1, work)

	sa := work[:hiLen]
	sb := work[hiLen : 2*hiLen]
	p := work[2*hiLen : 4*hiLen+1]
	subWork := work[4*hiLen+1:]

	var ca uint64
	for i := range m {
		s := a0[i] + a1[i] + ca
		if s >= pairBase {
			s -= pairBase
			ca = 1
		} else {
			ca = 0
		}
		sa[i] = s
	}
	if hiLen > m {
		s := a1[m] + ca
		if s >= pairBase {
			s -= pairBase
			ca = 1
		} else {
			ca = 0
		}
		sa[m] = s
	}

	var cb uint64
	for i := range m {
		s := b0[i] + b1[i] + cb
		if s >= pairBase {
			s -= pairBase
			cb = 1
		} else {
			cb = 0
		}
		sb[i] = s
	}
	if hiLen > m {
		s := b1[m] + cb
		if s >= pairBase {
			s -= pairBase
			cb = 1
		} else {
			cb = 0
		}
		sb[m] = s
	}

	karatsubaPairs(p[:2*hiLen], sa, sb, subWork)
	p[2*hiLen] = 0
	if ca != 0 {
		var c uint64
		for i := range hiLen {
			s := p[hiLen+i] + sb[i] + c
			if s >= pairBase {
				s -= pairBase
				c = 1
			} else {
				c = 0
			}
			p[hiLen+i] = s
		}
		p[2*hiLen] += c
	}
	if cb != 0 {
		var c uint64
		for i := range hiLen {
			s := p[hiLen+i] + sa[i] + c
			if s >= pairBase {
				s -= pairBase
				c = 1
			} else {
				c = 0
			}
			p[hiLen+i] = s
		}
		p[2*hiLen] += c
	}
	if ca != 0 && cb != 0 {
		p[2*hiLen]++
	}
	// Subtract z0 and z2 from p; z1 = a0*b1 + a1*b0 >= 0 so neither borrows out.
	var borrow uint64
	for i := range 2 * m {
		if p[i] < z0[i]+borrow {
			p[i] = p[i] + pairBase - z0[i] - borrow
			borrow = 1
		} else {
			p[i] = p[i] - z0[i] - borrow
			borrow = 0
		}
	}
	for i := 2 * m; borrow != 0; i++ {
		if p[i] == 0 {
			p[i] = pairBase - 1
		} else {
			p[i]--
			borrow = 0
		}
	}
	borrow = 0
	for i := range 2 * hiLen {
		if p[i] < z2[i]+borrow {
			p[i] = p[i] + pairBase - z2[i] - borrow
			borrow = 1
		} else {
			p[i] = p[i] - z2[i] - borrow
			borrow = 0
		}
	}
	p[2*hiLen] -= borrow
	// Add z1 = p[:2*hiLen+1] into dst[m:2*n].
	var c uint64
	for i := range 2*hiLen + 1 {
		s := dst[m+i] + p[i] + c
		if s >= pairBase {
			s -= pairBase
			c = 1
		} else {
			c = 0
		}
		dst[m+i] = s
	}
	for i := m + 2*hiLen + 1; c != 0; i++ {
		s := dst[i] + c
		if s >= pairBase {
			dst[i] = s - pairBase
		} else {
			dst[i] = s
			c = 0
		}
	}
}

// storePairSlice unpacks base-10^18 pairs into out.
func storePairSlice(out []uint32, pairs []uint64) bool {
	for k, r := range pairs {
		if !storePair(out, k, r) {
			return false
		}
	}
	return true
}

// multiplyPairsRect multiplies ap (len na) and bp (len nb) using Karatsuba
// on balanced na×na blocks with stack scratch res (len >= na+nb), tmp (len >= 2*na),
// and work. Requires na <= nb and na >= karatsubaThreshold.
func multiplyPairsRect(res, ap, bp, tmp, work []uint64) {
	na, nb := len(ap), len(bp)
	if na == nb {
		karatsubaPairs(res[:2*na], ap, bp, work)
		return
	}
	clear(res[:na+nb])
	off := 0
	for ; off+na <= nb; off += na {
		karatsubaPairs(tmp[:2*na], ap, bp[off:off+na], work)
		var c uint64
		for i := range 2 * na {
			s := res[off+i] + tmp[i] + c
			if s >= pairBase {
				s -= pairBase
				c = 1
			} else {
				c = 0
			}
			res[off+i] = s
		}
		for i := off + 2*na; c != 0; i++ {
			s := res[i] + c
			if s >= pairBase {
				res[i] = s - pairBase
			} else {
				res[i] = s
				c = 0
			}
		}
	}
	if rem := nb - off; rem > 0 {
		combaPairsToPairs(tmp[:na+rem], ap, bp[off:])
		var c uint64
		for i := range na + rem {
			s := res[off+i] + tmp[i] + c
			if s >= pairBase {
				s -= pairBase
				c = 1
			} else {
				c = 0
			}
			res[off+i] = s
		}
	}
}

//go:noinline
func fillMultiplyPairs18(out []uint32, as, bs []uint32, na, nb int) bool {
	var aBuf, bBuf [18]uint64
	ap, bp := aBuf[:na], bBuf[:nb]
	packPairs(ap, as)
	packPairs(bp, bs)
	return combaPairs18(out, ap, bp)
}

//go:noinline
func fillMultiplyKaratsuba64Square(out []uint32, ap, bp []uint64) bool {
	var res [128]uint64
	var work [256]uint64
	n := len(ap)
	karatsubaPairs(res[:2*n], ap, bp, work[:])
	return storePairSlice(out, res[:2*n])
}

//go:noinline
func fillMultiplyKaratsuba64Rect(out []uint32, ap, bp []uint64) bool {
	if len(ap) > len(bp) {
		ap, bp = bp, ap
	}
	var res [128]uint64
	var tmp [128]uint64
	var work [256]uint64
	multiplyPairsRect(res[:len(ap)+len(bp)], ap, bp, tmp[:], work[:])
	return storePairSlice(out, res[:len(ap)+len(bp)])
}

//go:noinline
func fillMultiplyMediumPairs(out []uint32, as, bs []uint32, na, nb int) bool {
	var aBuf, bBuf [64]uint64
	ap, bp := aBuf[:na], bBuf[:nb]
	packPairs(ap, as)
	packPairs(bp, bs)
	if min(na, nb) < karatsubaThreshold {
		return combaPairs18(out, ap, bp)
	}
	if na == nb {
		return fillMultiplyKaratsuba64Square(out, ap, bp)
	}
	return fillMultiplyKaratsuba64Rect(out, ap, bp)
}

//go:noinline
func fillMultiplyWideSquare(out []uint32, ap, bp []uint64) bool {
	var res [1024]uint64
	var work [2100]uint64
	n := len(ap)
	karatsubaPairs(res[:2*n], ap, bp, work[:])
	return storePairSlice(out, res[:2*n])
}

//go:noinline
func fillMultiplyWideRect(out []uint32, ap, bp []uint64) bool {
	if len(ap) > len(bp) {
		ap, bp = bp, ap
	}
	var res [1024]uint64
	var tmp [1024]uint64
	var work [2100]uint64
	multiplyPairsRect(res[:len(ap)+len(bp)], ap, bp, tmp[:], work[:])
	return storePairSlice(out, res[:len(ap)+len(bp)])
}

//go:noinline
func fillMultiplyWidePairs(out []uint32, as, bs []uint32, na, nb int) bool {
	var aBuf, bBuf [512]uint64
	ap, bp := aBuf[:na], bBuf[:nb]
	packPairs(ap, as)
	packPairs(bp, bs)
	if min(na, nb) < karatsubaThreshold {
		return combaPairs18(out, ap, bp)
	}
	if na == nb {
		return fillMultiplyWideSquare(out, ap, bp)
	}
	return fillMultiplyWideRect(out, ap, bp)
}

// fillMultiplyPaired is column-wise (Comba) or Karatsuba multiplication in
// base 10^18: limbs 2i and 2i+1 pair into one value below 10^18, pre-packed
// once on the stack when operands fit to keep pair packing O(n+m) and zero
// heap allocations.
func fillMultiplyPaired(out []uint32, a, b *coefficientView) bool {
	as, bs := a.limbSlice(), b.limbSlice()
	na, nb := (len(as)+1)/2, (len(bs)+1)/2
	if na <= 8 && nb <= 8 {
		var aBuf, bBuf [8]uint64
		ap, bp := aBuf[:na], bBuf[:nb]
		packPairs(ap, as)
		packPairs(bp, bs)
		return combaPairs18(out, ap, bp)
	}
	if na <= 18 && nb <= 18 {
		return fillMultiplyPairs18(out, as, bs, na, nb)
	}
	if na <= 64 && nb <= 64 {
		return fillMultiplyMediumPairs(out, as, bs, na, nb)
	}
	if na <= 512 && nb <= 512 {
		return fillMultiplyWidePairs(out, as, bs, na, nb)
	}
	var t0, t1, t2 uint64
	k := 0
	for ; k < na+nb-1; k++ {
		i, end := max(0, k-nb+1), min(k, na-1)
		for ; i <= end; i++ {
			hi, lo := bits.Mul64(limbPair(as, i), limbPair(bs, k-i))
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1, c = bits.Add64(t1, hi, c)
			t2 += c
		}
		var r uint64
		t2, t1, t0, r = pairDivide(t2, t1, t0)
		if !storePair(out, k, r) {
			return false
		}
	}
	for ; t0|t1|t2 != 0; k++ {
		var r uint64
		t2, t1, t0, r = pairDivide(t2, t1, t0)
		if !storePair(out, k, r) {
			return false
		}
	}
	return true
}

// limbSlice returns the view's limbs, least significant first.
func (v *coefficientView) limbSlice() []uint32 {
	if v.slow != nil {
		return v.slow
	}
	return v.inline[:v.count]
}

// limbPair returns limbs 2i and 2i+1 as one base-10^18 digit.
func limbPair(s []uint32, i int) uint64 {
	lo := uint64(s[2*i])
	if 2*i+1 < len(s) {
		return lo + uint64(s[2*i+1])*decimalLimbBase
	}
	return lo
}

// storePair writes a base-10^18 digit below 10^18 as limbs 2k and 2k+1.
func storePair(out []uint32, k int, r uint64) bool {
	hi, lo := uint32(r/decimalLimbBase), uint32(r%decimalLimbBase)
	p := 2 * k
	if p+1 < len(out) {
		out[p], out[p+1] = lo, hi
		return true
	}
	if p < len(out) {
		out[p] = lo
	} else if lo != 0 {
		return false
	}
	return hi == 0
}

// pairDivide divides t2:t1:t0 by 10^18, returning the quotient and the
// remainder. The dividend is shifted by pairShift so each step divides by
// the normalized pairNorm with a high word below it.
func pairDivide(t2, t1, t0 uint64) (q2, q1, q0, r uint64) {
	u2 := t2<<pairShift | t1>>(64-pairShift)
	u1 := t1<<pairShift | t0>>(64-pairShift)
	u0 := t0 << pairShift
	r = u2 // below 2^pairShift when t2 is zero
	if t2 != 0 {
		q2, r = pairDivStep(t2>>(64-pairShift), u2)
	}
	if r == 0 && u1 < pairNorm {
		r = u1
	} else {
		q1, r = pairDivStep(r, u1)
	}
	q0, r = pairDivStep(r, u0)
	return q2, q1, q0, r >> pairShift
}

// pairDivStep divides x1:x0 by pairNorm for x1 < pairNorm with the
// precomputed reciprocal (the math/big divWW step). For this divisor the
// estimate is the quotient or one below it: the shortfall is below
// 1 + (e/d)·(d/2^64) + (2^64/d − 1) < 1 + 0.400 + 0.153, where
// e = (2^128−1) mod d and e/d = 0.461. So the remainder is below
// 1.553·pairNorm and exactly one of the two corrections below can fire:
// the first when the remainder reaches 2^64, the second when it lies in
// [pairNorm, 2^64).
func pairDivStep(x1, x0 uint64) (q, r uint64) {
	t1, t0 := bits.Mul64(pairReciprocal, x1)
	_, c := bits.Add64(t0, x0, 0)
	q, _ = bits.Add64(t1, x1, c)
	dq1, dq0 := bits.Mul64(pairNorm, q)
	r, borrow := bits.Sub64(x0, dq0, 0)
	if x1 != dq1+borrow {
		q++
		r -= pairNorm
	}
	if r >= pairNorm {
		q++
		r -= pairNorm
	}
	return q, r
}
