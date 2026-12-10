// SPDX-License-Identifier: Apache-2.0

package limbs

import (
	"math"
	"math/bits"
)

const sqrtStackScratch = 512 // 4 KB max stack scratch

// SqrtRemScratch returns the minimum scratch length in uint64 limbs required by
// SqrtRem(dstRoot, dstRem, n[:nLen], scratch) for zero heap allocations.
func SqrtRemScratch(nLen int) int {
	if nLen <= 2 {
		return 0
	}
	k := (nLen + 1) / 2
	// Outer buffers: nNorm(2k) + rNorm(k) + remBuf(k+2) + mulBuf(k+1) + rec.
	return 2*k + k + (k + 2) + (k + 1) + sqrtRemNormScratch(k)
}

func sqrtRemNormScratch(k int) int {
	if k <= 1 {
		return 0
	}
	l := k / 2
	h := k - l
	sRec := (h + 1) + sqrtRemNormScratch(h)
	// Fixed step buffers: rPrime(h+1) + twoS(h+1) + uBuf(k+2) + qBuf(l+1)
	fixed := 2*(h+1) + (k + 2) + (l + 1)
	sDiv := DivModScratch(k+1, h+1)
	sSqr := (2*l + 1) + SqrScratch(l)
	return max(sRec, fixed+max(sDiv, sSqr))
}

// SqrtRem computes the integer square root and remainder of little-endian
// base-10^18 integer n using Zimmermann's Karatsuba square root algorithm.
//
// It writes the trimmed root into dstRoot (len >= (len(Trim(n))+1)/2) and,
// when dstRem != nil, the trimmed remainder into dstRem (len >= (len(Trim(n))+1)/2 + 1),
// returning (root, rem) satisfying root^2 + rem == n and 0 <= rem <= 2*root.
// Passing scratch of length SqrtRemScratch(len(n)) avoids heap allocations.
func SqrtRem(dstRoot, dstRem, n, scratch []uint64) (root, rem []uint64) {
	n = Trim(n)
	L := len(n)
	if L == 0 {
		if dstRem != nil {
			return dstRoot[:0], dstRem[:0]
		}
		return dstRoot[:0], nil
	}
	if L == 1 {
		r, rv := sqrtRem1(n[0])
		dstRoot[0] = r
		if dstRem == nil {
			return dstRoot[:1], nil
		}
		if rv == 0 {
			return dstRoot[:1], dstRem[:0]
		}
		dstRem[0] = rv
		return dstRoot[:1], dstRem[:1]
	}
	if L == 2 {
		r, r1, r0 := sqrtRem2(n[1], n[0])
		dstRoot[0] = r
		if dstRem == nil {
			return dstRoot[:1], nil
		}
		dstRem[0], dstRem[1] = r0, r1
		return dstRoot[:1], Trim(dstRem[:2])
	}

	k := (L + 1) / 2
	odd := L&1 != 0

	// Determine power-of-4 normalization shift s so nNorm[2k-1] >= Base/4.
	top := n[L-1]
	lz := uint(bits.LeadingZeros64(top))
	s := (lz - 4) / 2
	if top<<(2*s) >= Base {
		s--
	}

	need := SqrtRemScratch(L)
	var work []uint64
	if len(scratch) >= need {
		work = scratch[:need]
	} else if need <= sqrtStackScratch {
		var stack [sqrtStackScratch]uint64
		work = stack[:need]
	} else {
		work = make([]uint64, need)
	}

	off := 0
	nNorm := work[off : off+2*k]
	off += 2 * k
	rNorm := work[off : off+k]
	off += k
	remBuf := work[off : off+k+2]
	off += k + 2
	mulBuf := work[off : off+k+1]
	off += k + 1
	recScratch := work[off:]

	// Fast path: already even length and normalized (top >= Base/4).
	if !odd && s == 0 {
		sqrtRemNorm(dstRoot[:k], remBuf[:k+1], n, recScratch)
		if dstRem == nil {
			return Trim(dstRoot[:k]), nil
		}
		copy(dstRem[:k+1], remBuf[:k+1])
		return Trim(dstRoot[:k]), Trim(dstRem[:k+1])
	}

	// Build normalized even-length nNorm = n * Base^odd * 4^s.
	var srcStart int
	if odd {
		nNorm[0] = 0
		srcStart = 1
	}
	if s == 0 {
		copy(nNorm[srcStart:], n)
	} else {
		c := mulPow2(nNorm[srcStart:], n, 2*s)
		if c != 0 {
			// n * 4^s landed in [Base^(2k), 2*Base^(2k)); divide by 4 to [Base^(2k)/4, Base^(2k)/2).
			s--
			div4InPlaceWithTop(nNorm[srcStart:], c)
		}
	}

	sqrtRemNorm(rNorm, remBuf[:k+1], nNorm, recScratch)

	// Unscale root = floor(rNorm / M) where M = 2^s * (10^9 if odd else 1) < Base.
	m := uint64(1) << s
	if odd {
		m *= 1_000_000_000
	}
	var c uint64
	if !odd {
		c = divPow2Rem(dstRoot[:k], rNorm, s)
	} else {
		c = divSmallRem(dstRoot[:k], rNorm, m)
	}
	root = Trim(dstRoot[:k])
	if dstRem == nil {
		return root, nil
	}

	// Unscale remainder using the exact identity:
	//   rem = ((remNorm + c^2) / M + 2 * root * c) / M
	// Both divisions by M are exact.
	remBuf[k+1] = 0
	if c != 0 {
		cHi, cLo := bits.Mul64(c, c)
		c1, c0 := divBase128Fast(cHi, cLo)
		addTwoLimbsInPlace(remBuf[:k+2], c0, c1)
	}
	if !odd {
		divPow2Rem(remBuf[:k+2], remBuf[:k+2], s)
	} else {
		divSmallRem(remBuf[:k+2], remBuf[:k+2], m)
	}
	if c != 0 && len(root) > 0 {
		mc := MulSmall(mulBuf[:len(root)+1], root, c)
		addInPlaceShort(remBuf[:k+2], mc)
		addInPlaceShort(remBuf[:k+2], mc)
	}
	if !odd {
		divPow2Rem(dstRem[:k+1], remBuf[:k+1], s)
	} else {
		divSmallRem(dstRem[:k+1], remBuf[:k+1], m)
	}
	return root, Trim(dstRem[:k+1])
}

// Sqrt computes the integer square root of little-endian base-10^18 integer n,
// returning the trimmed root in dstRoot and reporting whether n is a perfect
// square. Passing scratch of length SqrtRemScratch(len(n)) avoids heap
// allocations and skips remainder unscaling.
func Sqrt(dstRoot, n, scratch []uint64) (root []uint64, exact bool) {
	n = Trim(n)
	L := len(n)
	if L == 0 {
		return dstRoot[:0], true
	}
	if L == 1 {
		r, rv := sqrtRem1(n[0])
		dstRoot[0] = r
		return dstRoot[:1], rv == 0
	}
	if L == 2 {
		r, r1, r0 := sqrtRem2(n[1], n[0])
		dstRoot[0] = r
		return dstRoot[:1], r1|r0 == 0
	}

	k := (L + 1) / 2
	odd := L&1 != 0

	top := n[L-1]
	lz := uint(bits.LeadingZeros64(top))
	s := (lz - 4) / 2
	if top<<(2*s) >= Base {
		s--
	}

	need := SqrtRemScratch(L)
	var work []uint64
	if len(scratch) >= need {
		work = scratch[:need]
	} else if need <= sqrtStackScratch {
		var stack [sqrtStackScratch]uint64
		work = stack[:need]
	} else {
		work = make([]uint64, need)
	}

	off := 0
	nNorm := work[off : off+2*k]
	off += 2 * k
	rNorm := work[off : off+k]
	off += k
	remBuf := work[off : off+k+2]
	off += k + 2
	off += k + 1 // skip mulBuf
	recScratch := work[off:]

	if !odd && s == 0 {
		sqrtRemNorm(dstRoot[:k], remBuf[:k+1], n, recScratch)
		return Trim(dstRoot[:k]), isAllZero(remBuf[:k+1])
	}

	var srcStart int
	if odd {
		nNorm[0] = 0
		srcStart = 1
	}
	if s == 0 {
		copy(nNorm[srcStart:], n)
	} else {
		c := mulPow2(nNorm[srcStart:], n, 2*s)
		if c != 0 {
			s--
			div4InPlaceWithTop(nNorm[srcStart:], c)
		}
	}

	sqrtRemNorm(rNorm, remBuf[:k+1], nNorm, recScratch)

	// n*M^2 is a perfect square iff n is a perfect square; no remainder unscaling needed.
	exact = isAllZero(remBuf[:k+1])
	if !odd {
		divPow2Rem(dstRoot[:k], rNorm, s)
	} else {
		m := (uint64(1) << s) * 1_000_000_000
		divSmallRem(dstRoot[:k], rNorm, m)
	}
	return Trim(dstRoot[:k]), exact
}

// sqrtRemNorm implements Zimmermann's Karatsuba SqrtRem on a normalized
// 2k-limb integer a (a[2k-1] >= Base/4), writing k-limb root and (k+1)-limb rem.
func sqrtRemNorm(root, rem, a, scratch []uint64) {
	k := len(root)
	if k == 1 {
		s, r1, r0 := sqrtRem2(a[1], a[0])
		root[0] = s
		rem[0], rem[1] = r0, r1
		return
	}
	l := k / 2
	h := k - l

	aHi := a[2*l : 2*k]
	a1 := a[l : 2*l]
	a0 := a[:l]

	// 1. Recursively compute (s', r') = sqrtRemNorm(aHi).
	// s' is written directly into root[l:k]; r' into rPrime[:h+1].
	rPrime := scratch[:h+1]
	sqrtRemNorm(root[l:k], rPrime, aHi, scratch[h+1:])

	// Carve buffers for division and squaring after rPrime.
	off := h + 1
	twoS := scratch[off : off+h+1]
	off += h + 1
	uBuf := scratch[off : off+k+2]
	off += k + 2
	qBuf := scratch[off : off+l+1]
	off += l + 1
	work := scratch[off:]

	// 2. Compute 2*s' into twoS[:h+1] (twoS[h] == 1 because s' >= Base^h / 2).
	copy(twoS[:h], root[l:k])
	twoS[h] = doubleInPlace(twoS[:h])

	// 3. Form u = r'*Base^l + a1 in uBuf[:k+1] and divide by 2*s'.
	copy(uBuf[:l], a1)
	copy(uBuf[l:k+1], rPrime)
	uBuf[k+1] = 0
	un := k + 1
	for un > 0 && uBuf[un-1] == 0 {
		un--
	}
	clear(qBuf)
	DivModWithScratch(uBuf, un, twoS, qBuf, work)

	// 4. Form s = s'*Base^l + q in (sCarry, root[:k]).
	copy(root[:l], qBuf[:l])
	var sCarry uint64
	if qBuf[l] != 0 {
		c := uint64(1)
		for i := l; i < k && c != 0; i++ {
			v := root[i] + c
			if v >= Base {
				root[i] = v - Base
			} else {
				root[i] = v
				c = 0
			}
		}
		sCarry = c
	}

	// 5. Compute q^2 into q2[:2*l+1] (reusing work).
	q2 := work[:2*l+1]
	if qBuf[l] == 0 {
		Sqr(q2[:2*l], qBuf[:l], work[2*l+1:])
		q2[2*l] = 0
	} else {
		clear(q2[:2*l])
		q2[2*l] = 1
	}

	// 6. Form r = u*Base^l + a0 - q^2 in rem[:k+1].
	copy(rem[:l], a0)
	copy(rem[l:k+1], uBuf[:h+1])
	borrow := subInPlaceShort(rem[:k+1], q2)

	// 7. At most one decrement if r < 0 (guaranteed since h >= l).
	for borrow != 0 {
		if sCarry != 0 && isAllZero(root[:k]) {
			sCarry = 0
			for i := range root[:k] {
				root[i] = Base - 1
			}
		} else {
			decLimbs(root[:k])
		}
		borrow -= addDoublePlusOne(rem[:k+1], root[:k])
	}
}

// sqrtRem1 computes exact (floor(sqrt(v)), v - r^2) for 1 <= v < Base.
func sqrtRem1(v uint64) (r, rem uint64) {
	r = uint64(math.Sqrt(float64(v)))
	for (r+1)*(r+1) <= v {
		r++
	}
	for r*r > v {
		r--
	}
	return r, v - r*r
}

// sqrtRem2 computes exact floor(sqrt(a1*Base + a0)) and its base-10^18
// remainder (rem1, rem0) for a1 >= 1 and a1, a0 < Base.
func sqrtRem2(a1, a0 uint64) (s, rem1, rem0 uint64) {
	hi, lo := bits.Mul64(a1, Base)
	var c uint64
	lo, c = bits.Add64(lo, a0, 0)
	hi += c

	s = uint64(math.Sqrt(float64(a1)*float64(Base) + float64(a0)))
	if s == 0 {
		s = 1
	}
	if hi >= s {
		s = Base - 1
	}
	// One Newton iteration brings 53-bit float64 seed to >100 bits (>60 needed).
	q, _ := bits.Div64(hi, lo, s)
	s = (s + q) >> 1

	for {
		pHi, pLo := bits.Mul64(s, s)
		if pHi > hi || (pHi == hi && pLo > lo) {
			s--
			continue
		}
		rLo, b := bits.Sub64(lo, pLo, 0)
		rHi := hi - pHi - b
		if rHi > 0 || rLo > 2*s {
			s++
			continue
		}
		if rLo >= Base {
			return s, 1, rLo - Base
		}
		return s, 0, rLo
	}
}

// subInPlaceShort computes dst -= src where len(src) <= len(dst), returning
// borrow out of dst (0 or 1).
func subInPlaceShort(dst, src []uint64) uint64 {
	borrow := subInPlace(dst[:len(src)], src)
	for i := len(src); borrow != 0 && i < len(dst); i++ {
		if dst[i] == 0 {
			dst[i] = Base - 1
		} else {
			dst[i]--
			borrow = 0
		}
	}
	return borrow
}

// addDoublePlusOne adds 2*s + 1 into rem (len(rem) == len(s) + 1) and returns
// the carry out of rem (0 or 1).
func addDoublePlusOne(rem, s []uint64) uint64 {
	k := len(s)
	rs := rem[:k]
	carry := uint64(1)
	for i, sv := range s {
		sum := rs[i] + sv<<1 + carry
		if sum >= Base {
			sum -= Base
			if sum >= Base {
				sum -= Base
				carry = 2
			} else {
				carry = 1
			}
		} else {
			carry = 0
		}
		rs[i] = sum
	}
	sum := rem[k] + carry
	if sum >= Base {
		rem[k] = sum - Base
		return 1
	}
	rem[k] = sum
	return 0
}

func isAllZero(s []uint64) bool {
	for _, v := range s {
		if v != 0 {
			return false
		}
	}
	return true
}

func addTwoLimbsInPlace(dst []uint64, lo, hi uint64) {
	s := dst[0] + lo
	var c uint64
	if s >= Base {
		s -= Base
		c = 1
	}
	dst[0] = s
	s = dst[1] + hi + c
	if s >= Base {
		s -= Base
		c = 1
	} else {
		c = 0
	}
	dst[1] = s
	for i := 2; c != 0 && i < len(dst); i++ {
		v := dst[i] + c
		if v >= Base {
			dst[i] = v - Base
		} else {
			dst[i] = v
			c = 0
		}
	}
}

// div4InPlaceWithTop divides (top*Base^len(s) + s) by 4 in place (top <= 1).
func div4InPlaceWithTop(s []uint64, top uint64) {
	rem := top
	for i := len(s) - 1; i >= 0; i-- {
		cur := rem*Base + s[i]
		s[i] = cur >> 2
		rem = cur & 3
	}
}

// divPow2Rem divides src by 2^s (0 <= s <= 59) into dst (which may alias src)
// and returns the remainder in [0, 2^s).
func divPow2Rem(dst, src []uint64, s uint) uint64 {
	if s == 0 {
		copy(dst, src)
		return 0
	}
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
	return rem
}

// divSmallRem divides src by nonzero d < Base into dst (which may alias src)
// using Möller–Granlund 2-by-1 reciprocal division and returns the remainder.
func divSmallRem(dst, src []uint64, d uint64) uint64 {
	normD, invD, lzD := reciprocal64(d)
	n := len(src)
	dst = dst[:n]
	var rem uint64
	for i := n - 1; i >= 0; i-- {
		hi, lo := bits.Mul64(rem, Base)
		var c uint64
		lo, c = bits.Add64(lo, src[i], 0)
		hi, _ = bits.Add64(hi, 0, c)
		dst[i], rem = divMod128ByRecip(hi, lo, normD, invD, lzD)
	}
	return rem
}
