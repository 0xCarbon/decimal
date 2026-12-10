// SPDX-License-Identifier: Apache-2.0

package limbs

import (
	"math/bits"
	"runtime"
)

// pairedMultiplyKernel selects the paired base-10^18 kernel on 64-bit targets
// with native 64x64->128 multiply.
const pairedMultiplyKernel = runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64"

const (
	pairedMultiplyOuterLimbs = 8
	pairedMultiplyMinLimbs   = 4
	pairedMultiplyMaxLimbs   = 6
	karatsubaThreshold       = 18

	pairShift      = 4
	pairNorm       = PairBase << pairShift
	pairReciprocal = 0x2725dd1d243aba0e
)

func pairedMultiplyShape(outer, inner int) bool {
	return outer >= pairedMultiplyOuterLimbs ||
		min(outer, inner) >= pairedMultiplyMinLimbs && max(outer, inner) >= pairedMultiplyMaxLimbs
}

// Mul writes the base-10^9 product of a and b into out, which must be zeroed
// and hold at least len(a)+len(b)-1 limbs (len(a)+len(b) guarantees no carry
// overflow). It returns false if the product exceeds len(out).
func Mul(out, a, b []uint32) bool {
	if pairedMultiplyKernel && pairedMultiplyShape(len(a), len(b)) {
		if MulPaired(out, a, b) {
			return true
		}
		clear(out)
		return MulScalar(out, a, b)
	}
	return MulScalar(out, a, b)
}

// MulScalar is single-buffer base-10^9 schoolbook multiplication into zeroed out.
func MulScalar(out, a, b []uint32) bool {
	nb := len(b)
	if len(a) == 0 || nb == 0 {
		return true
	}
	for i, al := range a {
		ai := uint64(al)
		if ai == 0 {
			continue
		}
		var carry uint64
		row := out[i : i+nb]
		for j, bl := range b {
			sum := ai*uint64(bl) + uint64(row[j]) + carry
			q := sum / Base
			row[j] = uint32(sum - q*Base)
			carry = q
		}
		for index := i + nb; carry != 0 && index < len(out); index++ {
			sum := uint64(out[index]) + carry
			q := sum / Base
			out[index] = uint32(sum - q*Base)
			carry = q
		}
		if carry != 0 {
			return false
		}
	}
	return true
}

// PackPairs packs little-endian base-10^9 limbs s into base-10^18 pairs in dst
// (len(dst) >= (len(s)+1)/2).
func PackPairs(dst []uint64, s []uint32) {
	full := len(s) / 2
	for i := range full {
		dst[i] = uint64(s[2*i]) + uint64(s[2*i+1])*Base
	}
	if len(s)&1 != 0 {
		dst[full] = uint64(s[len(s)-1])
	}
}

// CombaPairs writes the normalized base-10^18 product of a and b into
// dst[:len(a)+len(b)].
func CombaPairs(dst, a, b []uint64) {
	na, nb := len(a), len(b)
	if na == 0 || nb == 0 {
		return
	}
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

// KaratsubaPairs computes dst[:2*n] = a * b in base 10^18 for len(a)==len(b)==n
// using caller-provided scratch work (len(work) >= 4*n + 4*bits.Len(uint(n))).
func KaratsubaPairs(dst, a, b, work []uint64) {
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
	KaratsubaPairs(z0, a0, b0, work)
	KaratsubaPairs(z2, a1, b1, work)

	sa := work[:hiLen]
	sb := work[hiLen : 2*hiLen]
	p := work[2*hiLen : 4*hiLen+1]
	subWork := work[4*hiLen+1:]

	var ca uint64
	for i := range m {
		s := a0[i] + a1[i] + ca
		if s >= PairBase {
			s -= PairBase
			ca = 1
		} else {
			ca = 0
		}
		sa[i] = s
	}
	if hiLen > m {
		s := a1[m] + ca
		if s >= PairBase {
			s -= PairBase
			ca = 1
		} else {
			ca = 0
		}
		sa[m] = s
	}

	var cb uint64
	for i := range m {
		s := b0[i] + b1[i] + cb
		if s >= PairBase {
			s -= PairBase
			cb = 1
		} else {
			cb = 0
		}
		sb[i] = s
	}
	if hiLen > m {
		s := b1[m] + cb
		if s >= PairBase {
			s -= PairBase
			cb = 1
		} else {
			cb = 0
		}
		sb[m] = s
	}

	KaratsubaPairs(p[:2*hiLen], sa, sb, subWork)
	p[2*hiLen] = 0
	if ca != 0 {
		var c uint64
		for i := range hiLen {
			s := p[hiLen+i] + sb[i] + c
			if s >= PairBase {
				s -= PairBase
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
			if s >= PairBase {
				s -= PairBase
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
	var borrow uint64
	for i := range 2 * m {
		if p[i] < z0[i]+borrow {
			p[i] = p[i] + PairBase - z0[i] - borrow
			borrow = 1
		} else {
			p[i] = p[i] - z0[i] - borrow
			borrow = 0
		}
	}
	for i := 2 * m; borrow != 0; i++ {
		if p[i] == 0 {
			p[i] = PairBase - 1
		} else {
			p[i]--
			borrow = 0
		}
	}
	borrow = 0
	for i := range 2 * hiLen {
		if p[i] < z2[i]+borrow {
			p[i] = p[i] + PairBase - z2[i] - borrow
			borrow = 1
		} else {
			p[i] = p[i] - z2[i] - borrow
			borrow = 0
		}
	}
	p[2*hiLen] -= borrow
	var c uint64
	for i := range 2*hiLen + 1 {
		s := dst[m+i] + p[i] + c
		if s >= PairBase {
			s -= PairBase
			c = 1
		} else {
			c = 0
		}
		dst[m+i] = s
	}
	for i := m + 2*hiLen + 1; c != 0; i++ {
		s := dst[i] + c
		if s >= PairBase {
			dst[i] = s - PairBase
		} else {
			dst[i] = s
			c = 0
		}
	}
}

// MulPaired computes the base-10^9 product of a and b into out using paired
// base-10^18 Comba and stack-allocated Karatsuba kernels with zero heap allocations.
func MulPaired(out, a, b []uint32) bool {
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	na, nb := (len(a)+1)/2, (len(b)+1)/2
	if na <= 8 && nb <= 8 {
		var aBuf, bBuf [8]uint64
		ap, bp := aBuf[:na], bBuf[:nb]
		PackPairs(ap, a)
		PackPairs(bp, b)
		return combaPairs18(out, ap, bp)
	}
	if na <= 18 && nb <= 18 {
		return fillMultiplyPairs18(out, a, b, na, nb)
	}
	if na <= 64 && nb <= 64 {
		return fillMultiplyMediumPairs(out, a, b, na, nb)
	}
	if na <= 512 && nb <= 512 {
		return fillMultiplyWidePairs(out, a, b, na, nb)
	}
	var t0, t1, t2 uint64
	k := 0
	for ; k < na+nb-1; k++ {
		i, end := max(0, k-nb+1), min(k, na-1)
		for ; i <= end; i++ {
			hi, lo := bits.Mul64(limbPair(a, i), limbPair(b, k-i))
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

func multiplyPairsRect(res, ap, bp, tmp, work []uint64) {
	na, nb := len(ap), len(bp)
	if na == nb {
		KaratsubaPairs(res[:2*na], ap, bp, work)
		return
	}
	clear(res[:na+nb])
	off := 0
	for ; off+na <= nb; off += na {
		KaratsubaPairs(tmp[:2*na], ap, bp[off:off+na], work)
		var c uint64
		for i := range 2 * na {
			s := res[off+i] + tmp[i] + c
			if s >= PairBase {
				s -= PairBase
				c = 1
			} else {
				c = 0
			}
			res[off+i] = s
		}
		for i := off + 2*na; c != 0; i++ {
			s := res[i] + c
			if s >= PairBase {
				res[i] = s - PairBase
			} else {
				res[i] = s
				c = 0
			}
		}
	}
	if rem := nb - off; rem > 0 {
		CombaPairs(tmp[:na+rem], ap, bp[off:])
		var c uint64
		for i := range na + rem {
			s := res[off+i] + tmp[i] + c
			if s >= PairBase {
				s -= PairBase
				c = 1
			} else {
				c = 0
			}
			res[off+i] = s
		}
	}
}

//go:noinline
func fillMultiplyPairs18(out, as, bs []uint32, na, nb int) bool {
	var aBuf, bBuf [18]uint64
	ap, bp := aBuf[:na], bBuf[:nb]
	PackPairs(ap, as)
	PackPairs(bp, bs)
	return combaPairs18(out, ap, bp)
}

//go:noinline
func fillMultiplyKaratsuba64Square(out []uint32, ap, bp []uint64) bool {
	var res [128]uint64
	var work [256]uint64
	n := len(ap)
	KaratsubaPairs(res[:2*n], ap, bp, work[:])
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
func fillMultiplyMediumPairs(out, as, bs []uint32, na, nb int) bool {
	var aBuf, bBuf [64]uint64
	ap, bp := aBuf[:na], bBuf[:nb]
	PackPairs(ap, as)
	PackPairs(bp, bs)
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
	KaratsubaPairs(res[:2*n], ap, bp, work[:])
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
func fillMultiplyWidePairs(out, as, bs []uint32, na, nb int) bool {
	var aBuf, bBuf [512]uint64
	ap, bp := aBuf[:na], bBuf[:nb]
	PackPairs(ap, as)
	PackPairs(bp, bs)
	if min(na, nb) < karatsubaThreshold {
		return combaPairs18(out, ap, bp)
	}
	if na == nb {
		return fillMultiplyWideSquare(out, ap, bp)
	}
	return fillMultiplyWideRect(out, ap, bp)
}

func storePairSlice(out []uint32, pairs []uint64) bool {
	for k, r := range pairs {
		if !storePair(out, k, r) {
			return false
		}
	}
	return true
}

func limbPair(s []uint32, i int) uint64 {
	lo := uint64(s[2*i])
	if 2*i+1 < len(s) {
		return lo + uint64(s[2*i+1])*Base
	}
	return lo
}

func storePair(out []uint32, k int, r uint64) bool {
	hi, lo := uint32(r/Base), uint32(r%Base)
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

func pairDivide(t2, t1, t0 uint64) (q2, q1, q0, r uint64) {
	u2 := t2<<pairShift | t1>>(64-pairShift)
	u1 := t1<<pairShift | t0>>(64-pairShift)
	u0 := t0 << pairShift
	r = u2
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
