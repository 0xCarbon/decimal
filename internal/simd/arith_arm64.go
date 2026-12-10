// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && arm64

package simd

import (
	"math/bits"
	"simd/archsimd"
)

// ActiveTier reports the SIMD tier available to kernels on arm64 ("neon").
func ActiveTier() string { return "neon" }

func isZeroU64x2(v archsimd.Uint64x2) bool {
	return (v.GetElem(0) | v.GetElem(1)) == 0
}

func mask2Bits(m archsimd.Mask64x2) uint32 {
	u := m.ToInt64x2().ToBits()
	return uint32(u.GetElem(0)&1) | uint32((u.GetElem(1)&1)<<1)
}

// SumDec64Pairs sums interleaved [mag, meta] Dec64 pairs using baseline 128-bit
// ARM64 NEON (2 Dec64s/step, 8-step blocks = 16 Dec64s/reduction).
func SumDec64Pairs(pairs []uint64) (magLo, magHi uint64, neg bool, sameScale bool) {
	n := len(pairs) &^ 1
	if n < 4 {
		return SumDec64PairsScalar(pairs[:n])
	}
	exp0 := uint32(pairs[1])
	exp0Vec := archsimd.BroadcastUint64x2(uint64(exp0))
	expMask := archsimd.BroadcastUint64x2(decExpMask)
	safeMask := archsimd.BroadcastUint64x2(decSafeMag)
	var zeroI archsimd.Int64x2

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+4 <= n {
		blockStart := i
		steps := min((n-i)/4, 8)
		var acc archsimd.Int64x2
		var anyDiff archsimd.Uint64x2
		var orMag archsimd.Uint64x2
		for range steps {
			c := pairs[i : i+4 : i+4]
			v0 := archsimd.LoadUint64x2(c)
			v1 := archsimd.LoadUint64x2(c[2:])
			mags := v0.InterleaveLo(v1)
			metas := v0.InterleaveHi(v1)
			anyDiff = anyDiff.Or(metas.Xor(exp0Vec))
			orMag = orMag.Or(mags)
			negMask := zeroI.Greater(metas.BitsToInt64()).ToInt64x2()
			signed := mags.BitsToInt64().Xor(negMask).Sub(negMask)
			acc = acc.Add(signed)
			i += 4
		}
		if !isZeroU64x2(anyDiff.And(expMask)) {
			return 0, 0, false, false
		}
		if !isZeroU64x2(orMag.And(safeMask)) {
			var ok bool
			totalLo, totalHi, ok = sumDec64PairsBlockScalar(pairs[blockStart:i], exp0, totalLo, totalHi)
			if !ok {
				return 0, 0, false, false
			}
			continue
		}
		totalLo, totalHi = addSigned128(totalLo, totalHi, acc.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, acc.GetElem(1))
	}
	if i < n {
		var ok bool
		totalLo, totalHi, ok = sumDec64PairsBlockScalar(pairs[i:n], exp0, totalLo, totalHi)
		if !ok {
			return 0, 0, false, false
		}
	}
	magLo, magHi, neg = finishSigned128(totalLo, totalHi)
	return magLo, magHi, neg, true
}

// SumDecimalQuads sums interleaved 4-word Decimal quads [slow, lo, hi, meta]
// using baseline 128-bit ARM64 NEON (2 Decimals/step).
func SumDecimalQuads(quads []uint64) (magLo, magHi uint64, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n < 8 {
		return SumDecimalQuadsScalar(quads[:n])
	}
	exp0 := uint32(quads[3])
	exp0Vec := archsimd.BroadcastUint64x2(uint64(exp0))
	expMask := archsimd.BroadcastUint64x2(decExpMask)
	safeMask := archsimd.BroadcastUint64x2(decSafeMag)
	var zeroI archsimd.Int64x2

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+8 <= n {
		blockStart := i
		steps := min((n-i)/8, 8)
		var acc archsimd.Int64x2
		var anyNonInline archsimd.Uint64x2
		var anyDiff archsimd.Uint64x2
		var orMag archsimd.Uint64x2
		for range steps {
			c := quads[i : i+8 : i+8]
			p0 := archsimd.LoadUint64x2(c)
			q0 := archsimd.LoadUint64x2(c[2:])
			p1 := archsimd.LoadUint64x2(c[4:])
			q1 := archsimd.LoadUint64x2(c[6:])
			anyNonInline = anyNonInline.Or(p0.InterleaveLo(q0)).Or(p1.InterleaveLo(q1))
			mags := p0.InterleaveHi(p1)
			metas := q0.InterleaveHi(q1)
			anyDiff = anyDiff.Or(metas.Xor(exp0Vec))
			orMag = orMag.Or(mags)
			negMask := zeroI.Greater(metas.BitsToInt64()).ToInt64x2()
			signed := mags.BitsToInt64().Xor(negMask).Sub(negMask)
			acc = acc.Add(signed)
			i += 8
		}
		if !isZeroU64x2(anyNonInline.Or(anyDiff.And(expMask))) {
			return 0, 0, false, false
		}
		if !isZeroU64x2(orMag.And(safeMask)) {
			var valid bool
			totalLo, totalHi, valid = sumDecimalQuadsBlockScalar(quads[blockStart:i], exp0, totalLo, totalHi)
			if !valid {
				return 0, 0, false, false
			}
			continue
		}
		totalLo, totalHi = addSigned128(totalLo, totalHi, acc.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, acc.GetElem(1))
	}
	if i < n {
		var valid bool
		totalLo, totalHi, valid = sumDecimalQuadsBlockScalar(quads[i:n], exp0, totalLo, totalHi)
		if !valid {
			return 0, 0, false, false
		}
	}
	magLo, magHi, neg = finishSigned128(totalLo, totalHi)
	return magLo, magHi, neg, true
}

// AddDec64Pairs adds a prefix of pairwise same-scale overflow-free Dec64 pairs using NEON.
func AddDec64Pairs(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	if n < 2 {
		return AddDec64PairsScalar(dst, a, b)
	}
	expMask := archsimd.BroadcastUint64x2(decExpMask)
	hi2Mask := archsimd.BroadcastUint64x2(decAddHi2)
	signMask := archsimd.BroadcastUint64x2(decSignBit)
	var zeroI archsimd.Int64x2

	i := 0
	for i+2 <= n {
		j := 2 * i
		ac := a[j : j+4 : j+4]
		bc := b[j : j+4 : j+4]
		av0, av1 := archsimd.LoadUint64x2(ac), archsimd.LoadUint64x2(ac[2:])
		bv0, bv1 := archsimd.LoadUint64x2(bc), archsimd.LoadUint64x2(bc[2:])
		aMag := av0.InterleaveLo(av1)
		aMeta := av0.InterleaveHi(av1)
		bMag := bv0.InterleaveLo(bv1)
		bMeta := bv0.InterleaveHi(bv1)

		check := aMeta.Xor(bMeta).And(expMask).Or(aMag.Or(bMag).And(hi2Mask))
		if !isZeroU64x2(check) {
			return i + AddDec64PairsScalar(dst[j:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x2()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x2()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		sum := aSigned.Add(bSigned)
		resNeg := zeroI.Greater(sum).ToInt64x2()
		resMag := sum.Xor(resNeg).Sub(resNeg).ToBits()
		resMeta := aMeta.And(expMask).Or(resNeg.ToBits().And(signMask))

		dc := dst[j : j+4 : j+4]
		resMag.InterleaveLo(resMeta).Store(dc)
		resMag.InterleaveHi(resMeta).Store(dc[2:])
		i += 2
	}
	if i < n {
		j := 2 * i
		return i + AddDec64PairsScalar(dst[j:], a[j:], b[j:])
	}
	return n
}

// SubDec64Pairs subtracts a prefix of pairwise same-scale overflow-free Dec64 pairs using NEON.
func SubDec64Pairs(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	if n < 2 {
		return SubDec64PairsScalar(dst, a, b)
	}
	expMask := archsimd.BroadcastUint64x2(decExpMask)
	hi2Mask := archsimd.BroadcastUint64x2(decAddHi2)
	signMask := archsimd.BroadcastUint64x2(decSignBit)
	var zeroI archsimd.Int64x2

	i := 0
	for i+2 <= n {
		j := 2 * i
		ac := a[j : j+4 : j+4]
		bc := b[j : j+4 : j+4]
		av0, av1 := archsimd.LoadUint64x2(ac), archsimd.LoadUint64x2(ac[2:])
		bv0, bv1 := archsimd.LoadUint64x2(bc), archsimd.LoadUint64x2(bc[2:])
		aMag := av0.InterleaveLo(av1)
		aMeta := av0.InterleaveHi(av1)
		bMag := bv0.InterleaveLo(bv1)
		bMeta := bv0.InterleaveHi(bv1)

		check := aMeta.Xor(bMeta).And(expMask).Or(aMag.Or(bMag).And(hi2Mask))
		if !isZeroU64x2(check) {
			return i + SubDec64PairsScalar(dst[j:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x2()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x2()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		diff := aSigned.Sub(bSigned)
		resNeg := zeroI.Greater(diff).ToInt64x2()
		resMag := diff.Xor(resNeg).Sub(resNeg).ToBits()
		resMeta := aMeta.And(expMask).Or(resNeg.ToBits().And(signMask))

		dc := dst[j : j+4 : j+4]
		resMag.InterleaveLo(resMeta).Store(dc)
		resMag.InterleaveHi(resMeta).Store(dc[2:])
		i += 2
	}
	if i < n {
		j := 2 * i
		return i + SubDec64PairsScalar(dst[j:], a[j:], b[j:])
	}
	return n
}

// CmpDec64Pairs compares a prefix of pairwise same-scale Dec64 pairs using NEON.
func CmpDec64Pairs(dst []int8, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))/2)
	if n < 2 {
		return CmpDec64PairsScalar(dst, a, b)
	}
	expMask := archsimd.BroadcastUint64x2(decExpMask)
	signMask := archsimd.BroadcastUint64x2(decSignBit)
	var zeroI archsimd.Int64x2

	i := 0
	for i+2 <= n {
		j := 2 * i
		ac := a[j : j+4 : j+4]
		bc := b[j : j+4 : j+4]
		av0, av1 := archsimd.LoadUint64x2(ac), archsimd.LoadUint64x2(ac[2:])
		bv0, bv1 := archsimd.LoadUint64x2(bc), archsimd.LoadUint64x2(bc[2:])
		aMag := av0.InterleaveLo(av1)
		aMeta := av0.InterleaveHi(av1)
		bMag := bv0.InterleaveLo(bv1)
		bMeta := bv0.InterleaveHi(bv1)

		check := aMeta.Xor(bMeta).And(expMask).Or(aMag.Or(bMag).And(signMask))
		if !isZeroU64x2(check) {
			return i + CmpDec64PairsScalar(dst[i:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x2()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x2()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		gt := mask2Bits(aSigned.Greater(bSigned))
		lt := mask2Bits(bSigned.Greater(aSigned))
		dst[i] = int8((gt>>0)&1) - int8((lt>>0)&1)
		dst[i+1] = int8((gt>>1)&1) - int8((lt>>1)&1)
		i += 2
	}
	if i < n {
		j := 2 * i
		return i + CmpDec64PairsScalar(dst[i:], a[j:], b[j:])
	}
	return n
}

// SumInt64 returns the exact sum of xs if it fits in int64, using NEON Int64x2.
func SumInt64(xs []int64) (sum int64, ok bool) {
	n := len(xs)
	if n < 4 {
		return SumInt64Scalar(xs)
	}
	safeMask := archsimd.BroadcastUint64x2(decSafeMag)
	var zeroI archsimd.Int64x2

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+2 <= n {
		blockStart := i
		steps := min((n-i)/2, 8)
		var acc archsimd.Int64x2
		var orAbs archsimd.Uint64x2
		for range steps {
			v := archsimd.LoadInt64x2(xs[i:])
			sign := zeroI.Greater(v).ToInt64x2()
			orAbs = orAbs.Or(v.Xor(sign).ToBits())
			acc = acc.Add(v)
			i += 2
		}
		if !isZeroU64x2(orAbs.And(safeMask)) {
			for k := blockStart; k < i; k++ {
				totalLo, totalHi = addSigned128(totalLo, totalHi, xs[k])
			}
			continue
		}
		totalLo, totalHi = addSigned128(totalLo, totalHi, acc.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, acc.GetElem(1))
	}
	for ; i < n; i++ {
		totalLo, totalHi = addSigned128(totalLo, totalHi, xs[i])
	}
	res := int64(totalLo)
	if totalHi != res>>63 {
		return 0, false
	}
	return res, true
}

// AddSliceInt64 computes overflow-checked dst[i] = a[i] + b[i] using NEON Int64x2.
func AddSliceInt64(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	signMask := archsimd.BroadcastUint64x2(decSignBit)
	i := 0
	for i+2 <= n {
		av := archsimd.LoadInt64x2(a[i:])
		bv := archsimd.LoadInt64x2(b[i:])
		sv := av.Add(bv)
		ovf := av.Xor(sv).And(bv.Xor(sv)).ToBits()
		if !isZeroU64x2(ovf.And(signMask)) {
			return AddSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
		}
		sv.Store(dst[i:])
		i += 2
	}
	return AddSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// SubSliceInt64 computes overflow-checked dst[i] = a[i] - b[i] using NEON Int64x2.
func SubSliceInt64(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	signMask := archsimd.BroadcastUint64x2(decSignBit)
	i := 0
	for i+2 <= n {
		av := archsimd.LoadInt64x2(a[i:])
		bv := archsimd.LoadInt64x2(b[i:])
		dv := av.Sub(bv)
		ovf := av.Xor(bv).And(av.Xor(dv)).ToBits()
		if !isZeroU64x2(ovf.And(signMask)) {
			return SubSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
		}
		dv.Store(dst[i:])
		i += 2
	}
	return SubSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// CmpSliceInt64 writes elementwise cmp(a[i], b[i]) (-1/0/+1) using NEON Int64x2.
func CmpSliceInt64(dst []int8, a, b []int64) {
	n := min(len(dst), min(len(a), len(b)))
	i := 0
	for i+2 <= n {
		av := archsimd.LoadInt64x2(a[i:])
		bv := archsimd.LoadInt64x2(b[i:])
		gt := mask2Bits(av.Greater(bv))
		lt := mask2Bits(bv.Greater(av))
		dst[i] = int8((gt>>0)&1) - int8((lt>>0)&1)
		dst[i+1] = int8((gt>>1)&1) - int8((lt>>1)&1)
		i += 2
	}
	CmpSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

func addShift32AccumNEON(hi, lo, sumLo, sumHi uint64) (uint64, uint64) {
	var c uint64
	lo, c = bits.Add64(lo, sumLo, 0)
	hi += c
	lo, c = bits.Add64(lo, sumHi<<32, 0)
	hi += (sumHi >> 32) + c
	return hi, lo
}

// ScaleAccumUint32 returns the exact 128-bit unsigned dot product of coeffs and
// scales using NEON Uint32x4.MulWidenLo (VUMULL, 4 products/iter).
func ScaleAccumUint32(coeffs, scales []uint32) (hi, lo uint64) {
	n := min(len(coeffs), len(scales))
	if n < 4 {
		return ScaleAccumUint32Scalar(coeffs, scales)
	}
	mask32 := archsimd.BroadcastUint64x2(0xFFFF_FFFF)
	i := 0
	for i+4 <= n {
		steps := min((n-i)/4, 1<<24)
		var accLo, accHi archsimd.Uint64x2
		for range steps {
			cv := archsimd.LoadUint32x4(coeffs[i:])
			sv := archsimd.LoadUint32x4(scales[i:])
			p0 := cv.MulWidenLo(sv)
			accLo = accLo.Add(p0.And(mask32))
			accHi = accHi.Add(p0.ShiftAllRight(32))
			p1 := cv.HiToLo().MulWidenLo(sv.HiToLo())
			accLo = accLo.Add(p1.And(mask32))
			accHi = accHi.Add(p1.ShiftAllRight(32))
			i += 4
		}
		hi, lo = addShift32AccumNEON(hi, lo, accLo.GetElem(0), accHi.GetElem(0))
		hi, lo = addShift32AccumNEON(hi, lo, accLo.GetElem(1), accHi.GetElem(1))
	}
	for ; i < n; i++ {
		p := uint64(coeffs[i]) * uint64(scales[i])
		var c uint64
		lo, c = bits.Add64(lo, p, 0)
		hi += c
	}
	return hi, lo
}

// ScaleUint32ToUint64 computes dst[i] = uint64(coeffs[i]) * uint64(scales[i]) using NEON VUMULL.
func ScaleUint32ToUint64(dst []uint64, coeffs, scales []uint32) {
	n := min(len(dst), min(len(coeffs), len(scales)))
	i := 0
	for i+4 <= n {
		cv := archsimd.LoadUint32x4(coeffs[i:])
		sv := archsimd.LoadUint32x4(scales[i:])
		cv.MulWidenLo(sv).Store(dst[i:])
		cv.HiToLo().MulWidenLo(sv.HiToLo()).Store(dst[i+2:])
		i += 4
	}
	ScaleUint32ToUint64Scalar(dst[i:n], coeffs[i:n], scales[i:n])
}

// LimbAddBase18 adds base-10^18 limb slices using NEON Uint64x2 (2 limbs/iter).
func LimbAddBase18(dst, a, b []uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	if n < 2 {
		return LimbAddBase18Scalar(dst, a, b)
	}
	baseVec := archsimd.BroadcastUint64x2(LimbBase18)
	baseM1Vec := archsimd.BroadcastUint64x2(LimbBase18 - 1)
	var carry uint32
	i := 0
	for i+2 <= n {
		s := archsimd.LoadUint64x2(a[i:]).Add(archsimd.LoadUint64x2(b[i:]))
		g := mask2Bits(s.GreaterEqual(baseVec))
		p := mask2Bits(s.Equal(baseM1Vec))
		carryIn := (((g << 1) | carry) + p) ^ p
		if carryIn != 0 {
			var adj [2]uint64
			adj[0] = uint64(carryIn&1) - LimbBase18*uint64((carryIn>>1)&1)
			adj[1] = uint64((carryIn>>1)&1) - LimbBase18*uint64((carryIn>>2)&1)
			s = s.Add(archsimd.LoadUint64x2Array(&adj))
		}
		s.Store(dst[i:])
		carry = (carryIn >> 2) & 1
		i += 2
	}
	return limbAddBase18CarryScalar(dst[i:n], a[i:n], b[i:n], uint64(carry))
}

// LimbSubBase18 subtracts base-10^18 limb slices using NEON Uint64x2 (2 limbs/iter).
func LimbSubBase18(dst, a, b []uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	if n < 2 {
		return LimbSubBase18Scalar(dst, a, b)
	}
	var zeroU archsimd.Uint64x2
	var borrow uint32
	i := 0
	for i+2 <= n {
		av := archsimd.LoadUint64x2(a[i:])
		bv := archsimd.LoadUint64x2(b[i:])
		d := av.Sub(bv)
		g := mask2Bits(av.Less(bv))
		p := mask2Bits(d.Equal(zeroU))
		borrowIn := (((g << 1) | borrow) + p) ^ p
		if borrowIn != 0 {
			var adj [2]uint64
			adj[0] = LimbBase18*uint64((borrowIn>>1)&1) - uint64(borrowIn&1)
			adj[1] = LimbBase18*uint64((borrowIn>>2)&1) - uint64((borrowIn>>1)&1)
			d = d.Add(archsimd.LoadUint64x2Array(&adj))
		}
		d.Store(dst[i:])
		borrow = (borrowIn >> 2) & 1
		i += 2
	}
	return limbSubBase18BorrowScalar(dst[i:n], a[i:n], b[i:n], uint64(borrow))
}

// LimbCmpBase18 compares unsigned little-endian base-10^18 limb slices top-down using NEON.
func LimbCmpBase18(a, b []uint64) int {
	for len(a) > 0 && a[len(a)-1] == 0 {
		a = a[:len(a)-1]
	}
	for len(b) > 0 && b[len(b)-1] == 0 {
		b = b[:len(b)-1]
	}
	if len(a) != len(b) {
		if len(a) < len(b) {
			return -1
		}
		return 1
	}
	i := len(a)
	for i >= 2 {
		i -= 2
		av := archsimd.LoadUint64x2(a[i:])
		bv := archsimd.LoadUint64x2(b[i:])
		if neq := mask2Bits(av.NotEqual(bv)); neq != 0 {
			idx := i
			if neq&2 != 0 {
				idx = i + 1
			}
			if a[idx] < b[idx] {
				return -1
			}
			return 1
		}
	}
	if i == 1 && a[0] != b[0] {
		if a[0] < b[0] {
			return -1
		}
		return 1
	}
	return 0
}

// LimbMulSmallBase18 multiplies base-10^18 limbs by m < 10^18 using NEON
// Uint32x4.MulWidenLo (VUMULL) split 30-bit partial products.
func LimbMulSmallBase18(dst, a []uint64, m uint64) uint64 {
	n := min(len(dst), len(a))
	if n < 2 || m == 0 {
		return LimbMulSmallBase18Scalar(dst, a, m)
	}
	const mask30 = (uint64(1) << 30) - 1
	const mask60 = (uint64(1) << 60) - 1
	mask30Vec := archsimd.BroadcastUint64x2(mask30)
	mask60Vec := archsimd.BroadcastUint64x2(mask60)
	mLoVec := archsimd.BroadcastUint32x4(uint32(m & mask30))
	mHi := m >> 30
	mHiVec := archsimd.BroadcastUint32x4(uint32(mHi))

	var carry uint64
	i := 0
	for i+2 <= n {
		av := archsimd.LoadUint64x2(a[i:])
		aLo := av.And(mask30Vec).TruncToUint32()
		aHi := av.ShiftAllRight(30).TruncToUint32()
		p0 := aLo.MulWidenLo(mLoVec)
		var mid, p3 archsimd.Uint64x2
		if mHi == 0 {
			mid = aHi.MulWidenLo(mLoVec)
		} else {
			mid = aLo.MulWidenLo(mHiVec).Add(aHi.MulWidenLo(mLoVec))
			p3 = aHi.MulWidenLo(mHiVec)
		}
		lo0 := p0.Add(mid.And(mask30Vec).ShiftAllLeft(30))
		lo60 := lo0.And(mask60Vec)
		hi60 := p3.Add(mid.ShiftAllRight(30)).Add(lo0.ShiftAllRight(60))
		prodLo := lo60.Or(hi60.ShiftAllLeft(60))
		prodHi := hi60.ShiftAllRight(4)

		lo0Val, hi0Val := prodLo.GetElem(0), prodHi.GetElem(0)
		lo1Val, hi1Val := prodLo.GetElem(1), prodHi.GetElem(1)
		var c uint64
		lo0Val, c = bits.Add64(lo0Val, carry, 0)
		carry, dst[i] = divBase18Scalar(hi0Val+c, lo0Val)
		lo1Val, c = bits.Add64(lo1Val, carry, 0)
		carry, dst[i+1] = divBase18Scalar(hi1Val+c, lo1Val)
		i += 2
	}
	return limbMulSmallBase18CarryScalar(dst[i:n], a[i:n], m, carry)
}

// LimbMulAddBase9 computes acc[i] += uint64(a[i]) * uint64(m) using NEON VUMULL (4 MACs/iter).
func LimbMulAddBase9(acc []uint64, a []uint32, m uint32) {
	n := min(len(acc), len(a))
	if m == 0 || n == 0 {
		return
	}
	mVec := archsimd.BroadcastUint32x4(m)
	i := 0
	for i+4 <= n {
		av := archsimd.LoadUint32x4(a[i:])
		p0 := av.MulWidenLo(mVec)
		p1 := av.HiToLo().MulWidenLo(mVec)
		archsimd.LoadUint64x2(acc[i:]).Add(p0).Store(acc[i:])
		archsimd.LoadUint64x2(acc[i+2:]).Add(p1).Store(acc[i+2:])
		i += 4
	}
	LimbMulAddBase9Scalar(acc[i:n], a[i:n], m)
}
