// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && amd64

package simd

import (
	"math/bits"
	"simd/archsimd"
)

// ActiveTier reports the highest runtime x86-64 SIMD tier available to kernels
// in this package ("avx512", "avx2", "avx", or "scalar").
func ActiveTier() string {
	if HasAVX512() {
		return "avx512"
	}
	if HasAVX2() {
		return "avx2"
	}
	if HasAVX() {
		return "avx"
	}
	return "scalar"
}

// --- Top-level runtime dispatchers (AVX-512 -> AVX2 -> AVX-128 -> scalar) ---

// SumDec64Pairs sums interleaved [mag, meta] Dec64 pairs when all share the
// same low-32-bit exponent, returning exact 128-bit magnitude, sign, and sameScale.
func SumDec64Pairs(pairs []uint64) (magLo, magHi uint64, neg bool, sameScale bool) {
	n := len(pairs) &^ 1
	if n < 8 {
		return SumDec64PairsScalar(pairs[:n])
	}
	if n >= 16 && HasAVX512() {
		return SumDec64PairsAVX512(pairs[:n])
	}
	if HasAVX2() {
		return SumDec64PairsAVX2(pairs[:n])
	}
	if HasAVX() {
		return SumDec64PairsAVX(pairs[:n])
	}
	return SumDec64PairsScalar(pairs[:n])
}

// SumDec64PairsMixed sums interleaved [mag, meta] Dec64 pairs whose exponents
// lie within a small window (maxExp - minExp <= 7), returning exact 128-bit
// magnitude, minimum exponent, sign, and ok.
func SumDec64PairsMixed(pairs []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	n := len(pairs) &^ 1
	if n < 8 {
		return SumDec64PairsMixedScalar(pairs[:n])
	}
	if n >= 32 && HasAVX512() {
		return SumDec64PairsMixedAVX512(pairs[:n])
	}
	if n >= 16 && HasAVX2() {
		return SumDec64PairsMixedAVX2(pairs[:n])
	}
	if HasAVX() {
		return SumDec64PairsMixedAVX(pairs[:n])
	}
	return SumDec64PairsMixedScalar(pairs[:n])
}

// SumDecimalQuads sums interleaved 4-word Decimal quads [slow, lo, hi, meta]
// when all are inline 1-word and share the same low-32-bit exponent.
func SumDecimalQuads(quads []uint64) (magLo, magHi uint64, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n < 16 {
		return SumDecimalQuadsScalar(quads[:n])
	}
	if n >= 32 && HasAVX512() {
		return SumDecimalQuadsAVX512(quads[:n])
	}
	if HasAVX2() {
		return SumDecimalQuadsAVX2(quads[:n])
	}
	if HasAVX() {
		return SumDecimalQuadsAVX(quads[:n])
	}
	return SumDecimalQuadsScalar(quads[:n])
}

// SumDecimalQuadsMixed sums interleaved 4-word Decimal quads [slow, lo, hi, meta]
// when all are inline 1-word and exponents lie within a small window (maxExp - minExp <= 7).
func SumDecimalQuadsMixed(quads []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n < 16 {
		return SumDecimalQuadsMixedScalar(quads[:n])
	}
	if n >= 32 && HasAVX512() {
		return SumDecimalQuadsMixedAVX512(quads[:n])
	}
	if HasAVX2() {
		return SumDecimalQuadsMixedAVX2(quads[:n])
	}
	if HasAVX() {
		return SumDecimalQuadsMixedAVX(quads[:n])
	}
	return SumDecimalQuadsMixedScalar(quads[:n])
}

// AddDec64Pairs computes a prefix of pairwise same-scale overflow-free Dec64 sums.
func AddDec64Pairs(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	if n < 4 {
		return AddDec64PairsScalar(dst, a, b)
	}
	if n >= 8 && HasAVX512() {
		return AddDec64PairsAVX512(dst, a, b)
	}
	if HasAVX2() {
		return AddDec64PairsAVX2(dst, a, b)
	}
	if HasAVX() {
		return AddDec64PairsAVX(dst, a, b)
	}
	return AddDec64PairsScalar(dst, a, b)
}

// SubDec64Pairs computes a prefix of pairwise same-scale overflow-free Dec64 differences.
func SubDec64Pairs(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	if n < 4 {
		return SubDec64PairsScalar(dst, a, b)
	}
	if n >= 8 && HasAVX512() {
		return SubDec64PairsAVX512(dst, a, b)
	}
	if HasAVX2() {
		return SubDec64PairsAVX2(dst, a, b)
	}
	if HasAVX() {
		return SubDec64PairsAVX(dst, a, b)
	}
	return SubDec64PairsScalar(dst, a, b)
}

// CmpDec64Pairs compares a prefix of pairwise same-scale Dec64 pairs into dst (-1/0/+1).
func CmpDec64Pairs(dst []int8, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))/2)
	if n < 4 {
		return CmpDec64PairsScalar(dst, a, b)
	}
	if n >= 8 && HasAVX512() {
		return CmpDec64PairsAVX512(dst, a, b)
	}
	if HasAVX2() {
		return CmpDec64PairsAVX2(dst, a, b)
	}
	if HasAVX() {
		return CmpDec64PairsAVX(dst, a, b)
	}
	return CmpDec64PairsScalar(dst, a, b)
}

// SumInt64 returns the exact sum of xs if it fits in int64, or (0, false) on overflow.
func SumInt64(xs []int64) (sum int64, ok bool) {
	if len(xs) < 8 {
		return SumInt64Scalar(xs)
	}
	if len(xs) >= 16 && HasAVX512() {
		return SumInt64AVX512(xs)
	}
	if HasAVX2() {
		return SumInt64AVX2(xs)
	}
	if HasAVX() {
		return SumInt64AVX(xs)
	}
	return SumInt64Scalar(xs)
}

// AddSliceInt64 computes elementwise dst[i] = a[i] + b[i], returning false on overflow.
func AddSliceInt64(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	if n < 4 {
		return AddSliceInt64Scalar(dst, a, b)
	}
	if n >= 8 && HasAVX512() {
		return AddSliceInt64AVX512(dst, a, b)
	}
	if HasAVX2() {
		return AddSliceInt64AVX2(dst, a, b)
	}
	if HasAVX() {
		return AddSliceInt64AVX(dst, a, b)
	}
	return AddSliceInt64Scalar(dst, a, b)
}

// SubSliceInt64 computes elementwise dst[i] = a[i] - b[i], returning false on overflow.
func SubSliceInt64(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	if n < 4 {
		return SubSliceInt64Scalar(dst, a, b)
	}
	if n >= 8 && HasAVX512() {
		return SubSliceInt64AVX512(dst, a, b)
	}
	if HasAVX2() {
		return SubSliceInt64AVX2(dst, a, b)
	}
	if HasAVX() {
		return SubSliceInt64AVX(dst, a, b)
	}
	return SubSliceInt64Scalar(dst, a, b)
}

// CmpSliceInt64 writes elementwise cmp(a[i], b[i]) (-1, 0, +1) into dst.
func CmpSliceInt64(dst []int8, a, b []int64) {
	n := min(len(dst), min(len(a), len(b)))
	if n < 4 {
		CmpSliceInt64Scalar(dst, a, b)
		return
	}
	if n >= 8 && HasAVX512() {
		CmpSliceInt64AVX512(dst, a, b)
		return
	}
	if HasAVX2() {
		CmpSliceInt64AVX2(dst, a, b)
		return
	}
	if HasAVX() {
		CmpSliceInt64AVX(dst, a, b)
		return
	}
	CmpSliceInt64Scalar(dst, a, b)
}

// ScaleAccumUint32 returns the exact 128-bit unsigned dot product of coeffs and scales.
func ScaleAccumUint32(coeffs, scales []uint32) (hi, lo uint64) {
	n := min(len(coeffs), len(scales))
	if n < 8 {
		return ScaleAccumUint32Scalar(coeffs, scales)
	}
	if n >= 16 && HasAVX512() {
		return ScaleAccumUint32AVX512(coeffs, scales)
	}
	if HasAVX2() {
		return ScaleAccumUint32AVX2(coeffs, scales)
	}
	if HasAVX() {
		return ScaleAccumUint32AVX(coeffs, scales)
	}
	return ScaleAccumUint32Scalar(coeffs, scales)
}

// ScaleUint32ToUint64 computes elementwise dst[i] = uint64(coeffs[i]) * uint64(scales[i]).
func ScaleUint32ToUint64(dst []uint64, coeffs, scales []uint32) {
	n := min(len(dst), min(len(coeffs), len(scales)))
	if n < 4 {
		ScaleUint32ToUint64Scalar(dst, coeffs, scales)
		return
	}
	if n >= 8 && HasAVX512() {
		ScaleUint32ToUint64AVX512(dst, coeffs, scales)
		return
	}
	if HasAVX2() {
		ScaleUint32ToUint64AVX2(dst, coeffs, scales)
		return
	}
	if HasAVX() {
		ScaleUint32ToUint64AVX(dst, coeffs, scales)
		return
	}
	ScaleUint32ToUint64Scalar(dst, coeffs, scales)
}

// LimbAddBase18 computes dst[i] = (a[i] + b[i] + carry) mod 10^18, returning carry out.
func LimbAddBase18(dst, a, b []uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	if n < 4 {
		return LimbAddBase18Scalar(dst, a, b)
	}
	if n >= 8 && HasAVX512() {
		return LimbAddBase18AVX512(dst, a, b)
	}
	if HasAVX2() {
		return LimbAddBase18AVX2(dst, a, b)
	}
	if HasAVX() {
		return LimbAddBase18AVX(dst, a, b)
	}
	return LimbAddBase18Scalar(dst, a, b)
}

// LimbSubBase18 computes dst[i] = (a[i] - b[i] - borrow) mod 10^18, returning borrow out.
func LimbSubBase18(dst, a, b []uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	if n < 4 {
		return LimbSubBase18Scalar(dst, a, b)
	}
	if n >= 8 && HasAVX512() {
		return LimbSubBase18AVX512(dst, a, b)
	}
	if HasAVX2() {
		return LimbSubBase18AVX2(dst, a, b)
	}
	if HasAVX() {
		return LimbSubBase18AVX(dst, a, b)
	}
	return LimbSubBase18Scalar(dst, a, b)
}

// LimbCmpBase18 compares unsigned little-endian base-10^18 limb slices (-1, 0, +1).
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
	if len(a) < 4 {
		return LimbCmpBase18Scalar(a, b)
	}
	if len(a) >= 8 && HasAVX512() {
		return LimbCmpBase18AVX512(a, b)
	}
	if HasAVX2() {
		return LimbCmpBase18AVX2(a, b)
	}
	if HasAVX() {
		return LimbCmpBase18AVX(a, b)
	}
	return LimbCmpBase18Scalar(a, b)
}

// LimbMulSmallBase18 computes dst[i] = (a[i]*m + carry) mod 10^18, returning carry out.
func LimbMulSmallBase18(dst, a []uint64, m uint64) uint64 {
	n := min(len(dst), len(a))
	if n < 4 || m == 0 {
		return LimbMulSmallBase18Scalar(dst, a, m)
	}
	if n >= 8 && HasAVX512() {
		return LimbMulSmallBase18AVX512(dst, a, m)
	}
	if HasAVX2() {
		return LimbMulSmallBase18AVX2(dst, a, m)
	}
	if HasAVX() {
		return LimbMulSmallBase18AVX(dst, a, m)
	}
	return LimbMulSmallBase18Scalar(dst, a, m)
}

// LimbMulAddBase9 computes acc[i] += uint64(a[i]) * uint64(m) with deferred carry.
func LimbMulAddBase9(acc []uint64, a []uint32, m uint32) {
	n := min(len(acc), len(a))
	if n < 4 || m == 0 {
		LimbMulAddBase9Scalar(acc, a, m)
		return
	}
	if n >= 8 && HasAVX512() {
		LimbMulAddBase9AVX512(acc, a, m)
		return
	}
	if HasAVX2() {
		LimbMulAddBase9AVX2(acc, a, m)
		return
	}
	if HasAVX() {
		LimbMulAddBase9AVX(acc, a, m)
		return
	}
	LimbMulAddBase9Scalar(acc, a, m)
}

// ============================================================================
// 1. SumDec64Pairs (AVX-512 / AVX2 / AVX)
// ============================================================================

// SumDec64PairsAVX512 sums interleaved [mag, meta] pairs using 512-bit AVX-512
// vectors (2x sequential unroll = 16 Dec64s/step, 32 steps = 512 Dec64s per reduction).
// Caller must ensure HasAVX512() is true.
func SumDec64PairsAVX512(pairs []uint64) (magLo, magHi uint64, neg bool, sameScale bool) {
	n := len(pairs) &^ 1
	if n < 16 {
		return SumDec64PairsScalar(pairs[:n])
	}
	exp0 := uint32(pairs[1])
	exp0Vec := archsimd.BroadcastUint64x8(uint64(exp0))
	var zeroU archsimd.Uint64x8
	var zeroI archsimd.Int64x8

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+32 <= n {
		blockStart := i
		steps := min((n-i)/32, 32)
		end := i + steps*32
		var acc0, acc1 archsimd.Int64x8
		var anyDiff, orMag archsimd.Uint64x8
		for ; i < end; i += 32 {
			c := pairs[i : i+32 : i+32]
			v0 := archsimd.LoadUint64x8(c)
			v1 := archsimd.LoadUint64x8(c[8:])
			mags0 := v0.InterleaveLoGrouped(v1)
			metas0 := v0.InterleaveHiGrouped(v1)
			anyDiff = anyDiff.Or(metas0.Xor(exp0Vec))
			orMag = orMag.Or(mags0)
			neg0 := zeroI.Greater(metas0.BitsToInt64()).ToInt64x8()
			acc0 = acc0.Add(mags0.BitsToInt64().Xor(neg0).Sub(neg0))

			v2 := archsimd.LoadUint64x8(c[16:])
			v3 := archsimd.LoadUint64x8(c[24:])
			mags1 := v2.InterleaveLoGrouped(v3)
			metas1 := v2.InterleaveHiGrouped(v3)
			anyDiff = anyDiff.Or(metas1.Xor(exp0Vec))
			orMag = orMag.Or(mags1)
			neg1 := zeroI.Greater(metas1.BitsToInt64()).ToInt64x8()
			acc1 = acc1.Add(mags1.BitsToInt64().Xor(neg1).Sub(neg1))
		}
		if anyDiff.And(archsimd.BroadcastUint64x8(decExpMask)).NotEqual(zeroU).ToBits() != 0 {
			archsimd.ClearAVXUpperBits()
			return 0, 0, false, false
		}
		if orMag.And(archsimd.BroadcastUint64x8(decSafeMag57)).NotEqual(zeroU).ToBits() != 0 {
			var ok bool
			totalLo, totalHi, ok = sumDec64PairsBlockScalar(pairs[blockStart:i], exp0, totalLo, totalHi)
			if !ok {
				archsimd.ClearAVXUpperBits()
				return 0, 0, false, false
			}
			continue
		}
		// Each of acc0, acc1 summed <= 32 values with |v| < 2^57, so |acc0+acc1| < 64*2^57 = 2^63.
		acc := acc0.Add(acc1)
		var lanes [8]int64
		acc.StoreArray(&lanes)
		for _, v := range lanes {
			totalLo, totalHi = addSigned128(totalLo, totalHi, v)
		}
	}
	archsimd.ClearAVXUpperBits()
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

// SumDec64PairsAVX2 sums interleaved [mag, meta] pairs using 256-bit AVX2
// vectors (2x sequential unroll = 8 Dec64s/step, 32 steps = 256 Dec64s per reduction).
// Caller must ensure HasAVX2() is true.
func SumDec64PairsAVX2(pairs []uint64) (magLo, magHi uint64, neg bool, sameScale bool) {
	n := len(pairs) &^ 1
	if n < 16 {
		return SumDec64PairsScalar(pairs[:n])
	}
	exp0 := uint32(pairs[1])
	exp0Vec := archsimd.BroadcastUint64x4(uint64(exp0))
	var zeroI archsimd.Int64x4

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+16 <= n {
		blockStart := i
		steps := min((n-i)/16, 32)
		end := i + steps*16
		var acc0, acc1 archsimd.Int64x4
		var anyDiff, orMag archsimd.Uint64x4
		for ; i < end; i += 16 {
			c := pairs[i : i+16 : i+16]
			v0 := archsimd.LoadUint64x4(c)
			v1 := archsimd.LoadUint64x4(c[4:])
			mags0 := v0.InterleaveLoGrouped(v1)
			metas0 := v0.InterleaveHiGrouped(v1)
			anyDiff = anyDiff.Or(metas0.Xor(exp0Vec))
			orMag = orMag.Or(mags0)
			neg0 := zeroI.Greater(metas0.BitsToInt64()).ToInt64x4()
			acc0 = acc0.Add(mags0.BitsToInt64().Xor(neg0).Sub(neg0))

			v2 := archsimd.LoadUint64x4(c[8:])
			v3 := archsimd.LoadUint64x4(c[12:])
			mags1 := v2.InterleaveLoGrouped(v3)
			metas1 := v2.InterleaveHiGrouped(v3)
			anyDiff = anyDiff.Or(metas1.Xor(exp0Vec))
			orMag = orMag.Or(mags1)
			neg1 := zeroI.Greater(metas1.BitsToInt64()).ToInt64x4()
			acc1 = acc1.Add(mags1.BitsToInt64().Xor(neg1).Sub(neg1))
		}
		if !anyDiff.And(archsimd.BroadcastUint64x4(decExpMask)).IsZero() {
			archsimd.ClearAVXUpperBits()
			return 0, 0, false, false
		}
		if !orMag.And(archsimd.BroadcastUint64x4(decSafeMag57)).IsZero() {
			var ok bool
			totalLo, totalHi, ok = sumDec64PairsBlockScalar(pairs[blockStart:i], exp0, totalLo, totalHi)
			if !ok {
				archsimd.ClearAVXUpperBits()
				return 0, 0, false, false
			}
			continue
		}
		// Each of acc0, acc1 summed <= 32 values with |v| < 2^57, so |acc0+acc1| < 64*2^57 = 2^63.
		acc := acc0.Add(acc1)
		lo := acc.GetLo()
		hi := acc.GetHi()
		totalLo, totalHi = addSigned128(totalLo, totalHi, lo.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, lo.GetElem(1))
		totalLo, totalHi = addSigned128(totalLo, totalHi, hi.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, hi.GetElem(1))
	}
	archsimd.ClearAVXUpperBits()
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

// SumDec64PairsAVX sums interleaved [mag, meta] pairs using strictly 128-bit
// AVX instructions (2 Dec64s per step, 8-step blocks = 16 Dec64s per reduction).
// Caller must ensure HasAVX() is true.
func SumDec64PairsAVX(pairs []uint64) (magLo, magHi uint64, neg bool, sameScale bool) {
	n := len(pairs) &^ 1
	if n < 4 {
		return SumDec64PairsScalar(pairs[:n])
	}
	exp0 := uint32(pairs[1])
	exp0Arr := [2]uint64{uint64(exp0), uint64(exp0)}
	expMaskArr := [2]uint64{decExpMask, decExpMask}
	safeMaskArr := [2]uint64{decSafeMag, decSafeMag}
	exp0Vec := archsimd.LoadUint64x2Array(&exp0Arr)
	expMask := archsimd.LoadUint64x2Array(&expMaskArr)
	safeMask := archsimd.LoadUint64x2Array(&safeMaskArr)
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
		if !anyDiff.And(expMask).IsZero() {
			return 0, 0, false, false
		}
		if !orMag.And(safeMask).IsZero() {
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

// ============================================================================
// 2. SumDecimalQuads (AVX-512 / AVX2 / AVX)
// ============================================================================

// SumDecimalQuadsAVX512 sums interleaved 4-word Decimal quads using AVX-512
// (8 Decimals/step, up to 64 steps = 512 Decimals per reduction).
// Caller must ensure HasAVX512() is true.
func SumDecimalQuadsAVX512(quads []uint64) (magLo, magHi uint64, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n < 32 {
		return SumDecimalQuadsScalar(quads[:n])
	}
	exp0 := uint32(quads[3])
	exp0Vec := archsimd.BroadcastUint64x8(uint64(exp0))
	idxLoArr := [8]uint64{0, 1, 4, 5, 8, 9, 12, 13}
	idxMetaArr := [8]uint64{2, 3, 6, 7, 10, 11, 14, 15}
	idxLo := archsimd.LoadUint64x8Array(&idxLoArr)
	idxMeta := archsimd.LoadUint64x8Array(&idxMetaArr)
	var zeroU archsimd.Uint64x8
	var zeroI archsimd.Int64x8

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+32 <= n {
		blockStart := i
		steps := min((n-i)/32, 64)
		end := i + steps*32
		var acc archsimd.Int64x8
		var anyNonInline, anyDiff, orMag archsimd.Uint64x8
		for ; i < end; i += 32 {
			c := quads[i : i+32 : i+32]
			v0 := archsimd.LoadUint64x8(c)
			v1 := archsimd.LoadUint64x8(c[8:])
			v2 := archsimd.LoadUint64x8(c[16:])
			v3 := archsimd.LoadUint64x8(c[24:])
			a0 := v0.InterleaveLoGrouped(v1)
			b0 := v0.InterleaveHiGrouped(v1)
			a1 := v2.InterleaveLoGrouped(v3)
			b1 := v2.InterleaveHiGrouped(v3)
			anyNonInline = anyNonInline.Or(a0).Or(a1)
			mags := b0.ConcatPermute(b1, idxLo)
			metas := b0.ConcatPermute(b1, idxMeta)
			anyDiff = anyDiff.Or(metas.Xor(exp0Vec))
			orMag = orMag.Or(mags)
			negMask := zeroI.Greater(metas.BitsToInt64()).ToInt64x8()
			acc = acc.Add(mags.BitsToInt64().Xor(negMask).Sub(negMask))
		}
		if anyNonInline.Or(anyDiff.And(archsimd.BroadcastUint64x8(decExpMask))).NotEqual(zeroU).ToBits() != 0 {
			archsimd.ClearAVXUpperBits()
			return 0, 0, false, false
		}
		if orMag.And(archsimd.BroadcastUint64x8(decSafeMag57)).NotEqual(zeroU).ToBits() != 0 {
			var valid bool
			totalLo, totalHi, valid = sumDecimalQuadsBlockScalar(quads[blockStart:i], exp0, totalLo, totalHi)
			if !valid {
				archsimd.ClearAVXUpperBits()
				return 0, 0, false, false
			}
			continue
		}
		var lanes [8]int64
		acc.StoreArray(&lanes)
		for _, v := range lanes {
			totalLo, totalHi = addSigned128(totalLo, totalHi, v)
		}
	}
	archsimd.ClearAVXUpperBits()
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

// SumDecimalQuadsAVX2 sums interleaved 4-word Decimal quads using AVX2
// (4 Decimals/step, up to 64 steps = 256 Decimals per reduction).
// Caller must ensure HasAVX2() is true.
func SumDecimalQuadsAVX2(quads []uint64) (magLo, magHi uint64, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n < 16 {
		return SumDecimalQuadsScalar(quads[:n])
	}
	exp0 := uint32(quads[3])
	exp0Vec := archsimd.BroadcastUint64x4(uint64(exp0))
	var zeroI archsimd.Int64x4

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+16 <= n {
		blockStart := i
		steps := min((n-i)/16, 64)
		end := i + steps*16
		var acc archsimd.Int64x4
		var anyNonInline, anyDiff, orMag archsimd.Uint64x4
		for ; i < end; i += 16 {
			c := quads[i : i+16 : i+16]
			v0 := archsimd.LoadUint64x4(c)
			v1 := archsimd.LoadUint64x4(c[4:])
			v2 := archsimd.LoadUint64x4(c[8:])
			v3 := archsimd.LoadUint64x4(c[12:])
			a0 := v0.InterleaveLoGrouped(v1)
			b0 := v0.InterleaveHiGrouped(v1)
			a1 := v2.InterleaveLoGrouped(v3)
			b1 := v2.InterleaveHiGrouped(v3)
			anyNonInline = anyNonInline.Or(a0).Or(a1)
			mags := b0.ConcatPermute128Scalars(0, 2, b1)
			metas := b0.ConcatPermute128Scalars(1, 3, b1)
			anyDiff = anyDiff.Or(metas.Xor(exp0Vec))
			orMag = orMag.Or(mags)
			negMask := zeroI.Greater(metas.BitsToInt64()).ToInt64x4()
			acc = acc.Add(mags.BitsToInt64().Xor(negMask).Sub(negMask))
		}
		if !anyNonInline.Or(anyDiff.And(archsimd.BroadcastUint64x4(decExpMask))).IsZero() {
			archsimd.ClearAVXUpperBits()
			return 0, 0, false, false
		}
		if !orMag.And(archsimd.BroadcastUint64x4(decSafeMag57)).IsZero() {
			var valid bool
			totalLo, totalHi, valid = sumDecimalQuadsBlockScalar(quads[blockStart:i], exp0, totalLo, totalHi)
			if !valid {
				archsimd.ClearAVXUpperBits()
				return 0, 0, false, false
			}
			continue
		}
		lo := acc.GetLo()
		hi := acc.GetHi()
		totalLo, totalHi = addSigned128(totalLo, totalHi, lo.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, lo.GetElem(1))
		totalLo, totalHi = addSigned128(totalLo, totalHi, hi.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, hi.GetElem(1))
	}
	archsimd.ClearAVXUpperBits()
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

// SumDecimalQuadsAVX sums interleaved 4-word Decimal quads using strictly
// 128-bit AVX instructions (2 Decimals per step).
// Caller must ensure HasAVX() is true.
func SumDecimalQuadsAVX(quads []uint64) (magLo, magHi uint64, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n < 8 {
		return SumDecimalQuadsScalar(quads[:n])
	}
	exp0 := uint32(quads[3])
	exp0Arr := [2]uint64{uint64(exp0), uint64(exp0)}
	expMaskArr := [2]uint64{decExpMask, decExpMask}
	safeMaskArr := [2]uint64{decSafeMag, decSafeMag}
	exp0Vec := archsimd.LoadUint64x2Array(&exp0Arr)
	expMask := archsimd.LoadUint64x2Array(&expMaskArr)
	safeMask := archsimd.LoadUint64x2Array(&safeMaskArr)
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
			// d0 = [s0, lo0], [hi0, m0]; d1 = [s1, lo1], [hi1, m1]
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
		if !anyNonInline.Or(anyDiff.And(expMask)).IsZero() {
			return 0, 0, false, false
		}
		if !orMag.And(safeMask).IsZero() {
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

// ============================================================================
// 2b. Mixed-Scale Small-Delta SumDec64PairsMixed & SumDecimalQuadsMixed
//     (AVX-512 / AVX2 / AVX)
// ============================================================================

// SumDec64PairsMixedAVX512 sums interleaved [mag, meta] pairs whose exponents
// lie within maxExp - minExp <= 7 using AVX-512 (VPERMQ + VPMULLQ, 16 pairs/step).
// Caller must ensure HasAVX512() is true.
func SumDec64PairsMixedAVX512(pairs []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	n := len(pairs) &^ 1
	if n < 32 {
		return SumDec64PairsMixedScalar(pairs[:n])
	}
	baseExp := int32(pairs[1])
	maxExp := baseExp
	for k := 2; k < 32; k += 2 {
		e := int32(pairs[k+1])
		if e < baseExp {
			baseExp = e
		} else if e > maxExp {
			maxExp = e
		}
	}
	if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
		return 0, 0, 0, false, false
	}
	pow10Arr := [8]uint64{1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000}
	pow10Lut := archsimd.LoadUint64x8Array(&pow10Arr)
	safeMask := archsimd.BroadcastUint64x8(decMixedSafeMag33)
	baseExpVec := archsimd.BroadcastInt32x16(baseExp)
	var zeroU archsimd.Uint64x8
	var zeroI archsimd.Int64x8

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+32 <= n {
		blockStart := i
		steps := min((n-i)/32, 32)
		end := i + steps*32
		var acc0, acc1 archsimd.Int64x8
		var orMag archsimd.Uint64x8
		minExpVec := baseExpVec
		maxExpVec := baseExpVec
		for ; i < end; i += 32 {
			c := pairs[i : i+32 : i+32]
			v0 := archsimd.LoadUint64x8(c)
			v1 := archsimd.LoadUint64x8(c[8:])
			mags0 := v0.InterleaveLoGrouped(v1)
			metas0 := v0.InterleaveHiGrouped(v1)
			orMag = orMag.Or(mags0)
			exps0 := metas0.AsInt32x16()
			minExpVec = minExpVec.Min(exps0)
			maxExpVec = maxExpVec.Max(exps0)
			scales0 := pow10Lut.Permute(exps0.Sub(baseExpVec).AsUint64x8())
			scaled0 := mags0.Mul(scales0)
			neg0 := zeroI.Greater(metas0.BitsToInt64()).ToInt64x8()
			acc0 = acc0.Add(scaled0.BitsToInt64().Xor(neg0).Sub(neg0))

			v2 := archsimd.LoadUint64x8(c[16:])
			v3 := archsimd.LoadUint64x8(c[24:])
			mags1 := v2.InterleaveLoGrouped(v3)
			metas1 := v2.InterleaveHiGrouped(v3)
			orMag = orMag.Or(mags1)
			exps1 := metas1.AsInt32x16()
			minExpVec = minExpVec.Min(exps1)
			maxExpVec = maxExpVec.Max(exps1)
			scales1 := pow10Lut.Permute(exps1.Sub(baseExpVec).AsUint64x8())
			scaled1 := mags1.Mul(scales1)
			neg1 := zeroI.Greater(metas1.BitsToInt64()).ToInt64x8()
			acc1 = acc1.Add(scaled1.BitsToInt64().Xor(neg1).Sub(neg1))
		}
		var minArr, maxArr [16]int32
		minExpVec.StoreArray(&minArr)
		maxExpVec.StoreArray(&maxArr)
		blockMin := min(min(min(minArr[0], minArr[2]), min(minArr[4], minArr[6])),
			min(min(minArr[8], minArr[10]), min(minArr[12], minArr[14])))
		blockMax := max(max(max(maxArr[0], maxArr[2]), max(maxArr[4], maxArr[6])),
			max(max(maxArr[8], maxArr[10]), max(maxArr[12], maxArr[14])))
		if blockMax > maxExp {
			maxExp = blockMax
		}
		if blockMin < baseExp {
			if int64(maxExp)-int64(blockMin) > mixedMaxSpan {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			var valid bool
			totalLo, totalHi, valid = mulSigned128(totalLo, totalHi, pow10Mixed(uint32(baseExp-blockMin)))
			if !valid {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			baseExp = blockMin
			baseExpVec = archsimd.BroadcastInt32x16(baseExp)
			if orMag.And(safeMask).NotEqual(zeroU).ToBits() != 0 {
				totalLo, totalHi, baseExp, maxExp, valid = sumDec64PairsMixedBlockScalar(pairs[blockStart:i], baseExp, maxExp, totalLo, totalHi)
				if !valid {
					archsimd.ClearAVXUpperBits()
					return 0, 0, 0, false, false
				}
				continue
			}
			i = blockStart
			continue
		}
		if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
			archsimd.ClearAVXUpperBits()
			return 0, 0, 0, false, false
		}
		if orMag.And(safeMask).NotEqual(zeroU).ToBits() != 0 {
			var valid bool
			totalLo, totalHi, baseExp, maxExp, valid = sumDec64PairsMixedBlockScalar(pairs[blockStart:i], baseExp, maxExp, totalLo, totalHi)
			if !valid {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			continue
		}
		acc := acc0.Add(acc1)
		var lanes [8]int64
		acc.StoreArray(&lanes)
		for _, v := range lanes {
			totalLo, totalHi = addSigned128(totalLo, totalHi, v)
		}
	}
	archsimd.ClearAVXUpperBits()
	if i < n {
		var valid bool
		totalLo, totalHi, baseExp, maxExp, valid = sumDec64PairsMixedBlockScalar(pairs[i:n], baseExp, maxExp, totalLo, totalHi)
		if !valid {
			return 0, 0, 0, false, false
		}
	}
	magLo, magHi, neg = finishSigned128(totalLo, totalHi)
	return magLo, magHi, baseExp, neg, true
}

// SumDec64PairsMixedAVX2 sums interleaved [mag, meta] pairs whose exponents
// lie within maxExp - minExp <= 7 using AVX2 (VPERMD + VPMULUDQ, 8 pairs/step).
// Caller must ensure HasAVX2() is true.
func SumDec64PairsMixedAVX2(pairs []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	n := len(pairs) &^ 1
	if n < 16 {
		return SumDec64PairsMixedScalar(pairs[:n])
	}
	baseExp := int32(pairs[1])
	maxExp := baseExp
	for k := 2; k < 16; k += 2 {
		e := int32(pairs[k+1])
		if e < baseExp {
			baseExp = e
		} else if e > maxExp {
			maxExp = e
		}
	}
	if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
		return 0, 0, 0, false, false
	}
	pow10Arr := [8]uint32{1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000}
	pow10Lut := archsimd.LoadUint32x8Array(&pow10Arr)
	safeMask := archsimd.BroadcastUint64x4(decMixedSafeMag32)
	baseExpVec := archsimd.BroadcastInt32x8(baseExp)
	var zeroI archsimd.Int64x4

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+16 <= n {
		blockStart := i
		steps := min((n-i)/16, 32)
		end := i + steps*16
		var acc0, acc1 archsimd.Int64x4
		var orMag archsimd.Uint64x4
		minExpVec := baseExpVec
		maxExpVec := baseExpVec
		for ; i < end; i += 16 {
			c := pairs[i : i+16 : i+16]
			v0 := archsimd.LoadUint64x4(c)
			v1 := archsimd.LoadUint64x4(c[4:])
			mags0 := v0.InterleaveLoGrouped(v1)
			metas0 := v0.InterleaveHiGrouped(v1)
			orMag = orMag.Or(mags0)
			exps0 := metas0.AsInt32x8()
			minExpVec = minExpVec.Min(exps0)
			maxExpVec = maxExpVec.Max(exps0)
			scales0 := pow10Lut.Permute(exps0.Sub(baseExpVec).AsUint32x8())
			scaled0 := mags0.AsUint32x8().MulWidenEven(scales0)
			neg0 := zeroI.Greater(metas0.BitsToInt64()).ToInt64x4()
			acc0 = acc0.Add(scaled0.BitsToInt64().Xor(neg0).Sub(neg0))

			v2 := archsimd.LoadUint64x4(c[8:])
			v3 := archsimd.LoadUint64x4(c[12:])
			mags1 := v2.InterleaveLoGrouped(v3)
			metas1 := v2.InterleaveHiGrouped(v3)
			orMag = orMag.Or(mags1)
			exps1 := metas1.AsInt32x8()
			minExpVec = minExpVec.Min(exps1)
			maxExpVec = maxExpVec.Max(exps1)
			scales1 := pow10Lut.Permute(exps1.Sub(baseExpVec).AsUint32x8())
			scaled1 := mags1.AsUint32x8().MulWidenEven(scales1)
			neg1 := zeroI.Greater(metas1.BitsToInt64()).ToInt64x4()
			acc1 = acc1.Add(scaled1.BitsToInt64().Xor(neg1).Sub(neg1))
		}
		var minArr, maxArr [8]int32
		minExpVec.StoreArray(&minArr)
		maxExpVec.StoreArray(&maxArr)
		blockMin := min(min(minArr[0], minArr[2]), min(minArr[4], minArr[6]))
		blockMax := max(max(maxArr[0], maxArr[2]), max(maxArr[4], maxArr[6]))
		if blockMax > maxExp {
			maxExp = blockMax
		}
		if blockMin < baseExp {
			if int64(maxExp)-int64(blockMin) > mixedMaxSpan {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			var valid bool
			totalLo, totalHi, valid = mulSigned128(totalLo, totalHi, pow10Mixed(uint32(baseExp-blockMin)))
			if !valid {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			baseExp = blockMin
			baseExpVec = archsimd.BroadcastInt32x8(baseExp)
			if !orMag.And(safeMask).IsZero() {
				totalLo, totalHi, baseExp, maxExp, valid = sumDec64PairsMixedBlockScalar(pairs[blockStart:i], baseExp, maxExp, totalLo, totalHi)
				if !valid {
					archsimd.ClearAVXUpperBits()
					return 0, 0, 0, false, false
				}
				continue
			}
			i = blockStart
			continue
		}
		if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
			archsimd.ClearAVXUpperBits()
			return 0, 0, 0, false, false
		}
		if !orMag.And(safeMask).IsZero() {
			var valid bool
			totalLo, totalHi, baseExp, maxExp, valid = sumDec64PairsMixedBlockScalar(pairs[blockStart:i], baseExp, maxExp, totalLo, totalHi)
			if !valid {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			continue
		}
		acc := acc0.Add(acc1)
		lo := acc.GetLo()
		hi := acc.GetHi()
		totalLo, totalHi = addSigned128(totalLo, totalHi, lo.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, lo.GetElem(1))
		totalLo, totalHi = addSigned128(totalLo, totalHi, hi.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, hi.GetElem(1))
	}
	archsimd.ClearAVXUpperBits()
	if i < n {
		var valid bool
		totalLo, totalHi, baseExp, maxExp, valid = sumDec64PairsMixedBlockScalar(pairs[i:n], baseExp, maxExp, totalLo, totalHi)
		if !valid {
			return 0, 0, 0, false, false
		}
	}
	magLo, magHi, neg = finishSigned128(totalLo, totalHi)
	return magLo, magHi, baseExp, neg, true
}

// SumDec64PairsMixedAVX sums interleaved [mag, meta] pairs whose exponents
// lie within maxExp - minExp <= 7 using strictly 128-bit AVX (VPSHUFB + VPMULUDQ).
// Caller must ensure HasAVX() is true.
func SumDec64PairsMixedAVX(pairs []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	n := len(pairs) &^ 1
	if n < 4 {
		return SumDec64PairsMixedScalar(pairs[:n])
	}
	baseExp := int32(pairs[1])
	maxExp := baseExp
	for k := 2; k < 8 && k < n; k += 2 {
		e := int32(pairs[k+1])
		if e < baseExp {
			baseExp = e
		} else if e > maxExp {
			maxExp = e
		}
	}
	if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
		return 0, 0, 0, false, false
	}
	lutB0Arr := [16]uint8{0x01, 0x0A, 0x64, 0xE8, 0x10, 0xA0, 0x40, 0x80}
	lutB1Arr := [16]uint8{0x00, 0x00, 0x00, 0x03, 0x27, 0x86, 0x42, 0x96}
	lutB2Arr := [16]uint8{0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x0F, 0x98}
	maskIdxArr := [16]uint8{0x07, 0, 0, 0, 0, 0, 0, 0, 0x07, 0, 0, 0, 0, 0, 0, 0}
	zeroOtherArr := [16]uint8{0x00, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x00, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80}
	safeMaskArr := [2]uint64{decMixedSafeMag32, decMixedSafeMag32}
	baseExpArr := [4]int32{baseExp, baseExp, baseExp, baseExp}
	lutB0 := archsimd.LoadUint8x16Array(&lutB0Arr)
	lutB1 := archsimd.LoadUint8x16Array(&lutB1Arr)
	lutB2 := archsimd.LoadUint8x16Array(&lutB2Arr)
	maskIdx := archsimd.LoadUint8x16Array(&maskIdxArr)
	zeroOther := archsimd.LoadUint8x16Array(&zeroOtherArr)
	safeMask := archsimd.LoadUint64x2Array(&safeMaskArr)
	baseExpVec := archsimd.LoadInt32x4Array(&baseExpArr)
	var zeroI archsimd.Int64x2

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+4 <= n {
		blockStart := i
		steps := min((n-i)/4, 64)
		end := i + steps*4
		var acc archsimd.Int64x2
		var orMag archsimd.Uint64x2
		minExpVec := baseExpVec
		maxExpVec := baseExpVec
		for ; i < end; i += 4 {
			c := pairs[i : i+4 : i+4]
			v0 := archsimd.LoadUint64x2(c)
			v1 := archsimd.LoadUint64x2(c[2:])
			mags := v0.InterleaveLo(v1)
			metas := v0.InterleaveHi(v1)
			orMag = orMag.Or(mags)
			exps := metas.AsInt32x4()
			minExpVec = minExpVec.Min(exps)
			maxExpVec = maxExpVec.Max(exps)
			idx := exps.Sub(baseExpVec).AsUint8x16().And(maskIdx).Or(zeroOther).AsInt8x16()
			b0 := lutB0.PermuteOrZero(idx).AsUint64x2()
			b1 := lutB1.PermuteOrZero(idx).AsUint64x2().ShiftAllLeft(8)
			b2 := lutB2.PermuteOrZero(idx).AsUint64x2().ShiftAllLeft(16)
			scales := b0.Or(b1).Or(b2).AsUint32x4()
			scaled := mags.AsUint32x4().MulWidenEven(scales)
			negMask := zeroI.Greater(metas.BitsToInt64()).ToInt64x2()
			acc = acc.Add(scaled.BitsToInt64().Xor(negMask).Sub(negMask))
		}
		blockMin := min(minExpVec.GetElem(0), minExpVec.GetElem(2))
		blockMax := max(maxExpVec.GetElem(0), maxExpVec.GetElem(2))
		if blockMax > maxExp {
			maxExp = blockMax
		}
		if blockMin < baseExp {
			if int64(maxExp)-int64(blockMin) > mixedMaxSpan {
				return 0, 0, 0, false, false
			}
			var valid bool
			totalLo, totalHi, valid = mulSigned128(totalLo, totalHi, pow10Mixed(uint32(baseExp-blockMin)))
			if !valid {
				return 0, 0, 0, false, false
			}
			baseExp = blockMin
			baseExpArr = [4]int32{baseExp, baseExp, baseExp, baseExp}
			baseExpVec = archsimd.LoadInt32x4Array(&baseExpArr)
			if !orMag.And(safeMask).IsZero() {
				totalLo, totalHi, baseExp, maxExp, valid = sumDec64PairsMixedBlockScalar(pairs[blockStart:i], baseExp, maxExp, totalLo, totalHi)
				if !valid {
					return 0, 0, 0, false, false
				}
				continue
			}
			i = blockStart
			continue
		}
		if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
			return 0, 0, 0, false, false
		}
		if !orMag.And(safeMask).IsZero() {
			var valid bool
			totalLo, totalHi, baseExp, maxExp, valid = sumDec64PairsMixedBlockScalar(pairs[blockStart:i], baseExp, maxExp, totalLo, totalHi)
			if !valid {
				return 0, 0, 0, false, false
			}
			continue
		}
		totalLo, totalHi = addSigned128(totalLo, totalHi, acc.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, acc.GetElem(1))
	}
	if i < n {
		var valid bool
		totalLo, totalHi, baseExp, maxExp, valid = sumDec64PairsMixedBlockScalar(pairs[i:n], baseExp, maxExp, totalLo, totalHi)
		if !valid {
			return 0, 0, 0, false, false
		}
	}
	magLo, magHi, neg = finishSigned128(totalLo, totalHi)
	return magLo, magHi, baseExp, neg, true
}

// SumDecimalQuadsMixedAVX512 sums interleaved 4-word Decimal quads whose
// exponents lie within maxExp - minExp <= 7 using AVX-512 (8 Decimals/step).
// Caller must ensure HasAVX512() is true.
func SumDecimalQuadsMixedAVX512(quads []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n < 32 {
		return SumDecimalQuadsMixedScalar(quads[:n])
	}
	baseExp := int32(quads[3])
	maxExp := baseExp
	for k := 4; k < 32; k += 4 {
		e := int32(quads[k+3])
		if e < baseExp {
			baseExp = e
		} else if e > maxExp {
			maxExp = e
		}
	}
	if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
		return 0, 0, 0, false, false
	}
	idxLoArr := [8]uint64{0, 1, 4, 5, 8, 9, 12, 13}
	idxMetaArr := [8]uint64{2, 3, 6, 7, 10, 11, 14, 15}
	pow10Arr := [8]uint64{1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000}
	idxLo := archsimd.LoadUint64x8Array(&idxLoArr)
	idxMeta := archsimd.LoadUint64x8Array(&idxMetaArr)
	pow10Lut := archsimd.LoadUint64x8Array(&pow10Arr)
	safeMask := archsimd.BroadcastUint64x8(decMixedSafeMag33)
	baseExpVec := archsimd.BroadcastInt32x16(baseExp)
	var zeroU archsimd.Uint64x8
	var zeroI archsimd.Int64x8

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+32 <= n {
		blockStart := i
		steps := min((n-i)/32, 64)
		end := i + steps*32
		var acc archsimd.Int64x8
		var anyNonInline, orMag archsimd.Uint64x8
		minExpVec := baseExpVec
		maxExpVec := baseExpVec
		for ; i < end; i += 32 {
			c := quads[i : i+32 : i+32]
			v0 := archsimd.LoadUint64x8(c)
			v1 := archsimd.LoadUint64x8(c[8:])
			a0 := v0.InterleaveLoGrouped(v1)
			b0 := v0.InterleaveHiGrouped(v1)
			anyNonInline = anyNonInline.Or(a0)
			v2 := archsimd.LoadUint64x8(c[16:])
			v3 := archsimd.LoadUint64x8(c[24:])
			a1 := v2.InterleaveLoGrouped(v3)
			b1 := v2.InterleaveHiGrouped(v3)
			anyNonInline = anyNonInline.Or(a1)
			mags := b0.ConcatPermute(b1, idxLo)
			metas := b0.ConcatPermute(b1, idxMeta)
			orMag = orMag.Or(mags)
			exps := metas.AsInt32x16()
			minExpVec = minExpVec.Min(exps)
			maxExpVec = maxExpVec.Max(exps)
			scales := pow10Lut.Permute(exps.Sub(baseExpVec).AsUint64x8())
			scaled := mags.Mul(scales)
			negMask := zeroI.Greater(metas.BitsToInt64()).ToInt64x8()
			acc = acc.Add(scaled.BitsToInt64().Xor(negMask).Sub(negMask))
		}
		if anyNonInline.NotEqual(zeroU).ToBits() != 0 {
			archsimd.ClearAVXUpperBits()
			return 0, 0, 0, false, false
		}
		var minArr, maxArr [16]int32
		minExpVec.StoreArray(&minArr)
		maxExpVec.StoreArray(&maxArr)
		blockMin := min(min(min(minArr[0], minArr[2]), min(minArr[4], minArr[6])),
			min(min(minArr[8], minArr[10]), min(minArr[12], minArr[14])))
		blockMax := max(max(max(maxArr[0], maxArr[2]), max(maxArr[4], maxArr[6])),
			max(max(maxArr[8], maxArr[10]), max(maxArr[12], maxArr[14])))
		if blockMax > maxExp {
			maxExp = blockMax
		}
		if blockMin < baseExp {
			if int64(maxExp)-int64(blockMin) > mixedMaxSpan {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			var valid bool
			totalLo, totalHi, valid = mulSigned128(totalLo, totalHi, pow10Mixed(uint32(baseExp-blockMin)))
			if !valid {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			baseExp = blockMin
			baseExpVec = archsimd.BroadcastInt32x16(baseExp)
			if orMag.And(safeMask).NotEqual(zeroU).ToBits() != 0 {
				totalLo, totalHi, baseExp, maxExp, valid = sumDecimalQuadsMixedBlockScalar(quads[blockStart:i], baseExp, maxExp, totalLo, totalHi)
				if !valid {
					archsimd.ClearAVXUpperBits()
					return 0, 0, 0, false, false
				}
				continue
			}
			i = blockStart
			continue
		}
		if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
			archsimd.ClearAVXUpperBits()
			return 0, 0, 0, false, false
		}
		if orMag.And(safeMask).NotEqual(zeroU).ToBits() != 0 {
			var valid bool
			totalLo, totalHi, baseExp, maxExp, valid = sumDecimalQuadsMixedBlockScalar(quads[blockStart:i], baseExp, maxExp, totalLo, totalHi)
			if !valid {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			continue
		}
		var lanes [8]int64
		acc.StoreArray(&lanes)
		for _, v := range lanes {
			totalLo, totalHi = addSigned128(totalLo, totalHi, v)
		}
	}
	archsimd.ClearAVXUpperBits()
	if i < n {
		var valid bool
		totalLo, totalHi, baseExp, maxExp, valid = sumDecimalQuadsMixedBlockScalar(quads[i:n], baseExp, maxExp, totalLo, totalHi)
		if !valid {
			return 0, 0, 0, false, false
		}
	}
	magLo, magHi, neg = finishSigned128(totalLo, totalHi)
	return magLo, magHi, baseExp, neg, true
}

// SumDecimalQuadsMixedAVX2 sums interleaved 4-word Decimal quads whose
// exponents lie within maxExp - minExp <= 7 using AVX2 (VPERMD + VPMULUDQ, 4 Decimals/step).
// Caller must ensure HasAVX2() is true.
func SumDecimalQuadsMixedAVX2(quads []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n < 16 {
		return SumDecimalQuadsMixedScalar(quads[:n])
	}
	baseExp := int32(quads[3])
	maxExp := baseExp
	for k := 4; k < 32 && k < n; k += 4 {
		e := int32(quads[k+3])
		if e < baseExp {
			baseExp = e
		} else if e > maxExp {
			maxExp = e
		}
	}
	if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
		return 0, 0, 0, false, false
	}
	pow10Arr := [8]uint32{1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000}
	pow10Lut := archsimd.LoadUint32x8Array(&pow10Arr)
	safeMask := archsimd.BroadcastUint64x4(decMixedSafeMag32)
	baseExpVec := archsimd.BroadcastInt32x8(baseExp)
	var zeroI archsimd.Int64x4

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+16 <= n {
		blockStart := i
		steps := min((n-i)/16, 64)
		end := i + steps*16
		var acc archsimd.Int64x4
		var anyNonInline, orMag archsimd.Uint64x4
		minExpVec := baseExpVec
		maxExpVec := baseExpVec
		for ; i < end; i += 16 {
			c := quads[i : i+16 : i+16]
			v0 := archsimd.LoadUint64x4(c)
			v1 := archsimd.LoadUint64x4(c[4:])
			a0 := v0.InterleaveLoGrouped(v1)
			b0 := v0.InterleaveHiGrouped(v1)
			anyNonInline = anyNonInline.Or(a0)
			v2 := archsimd.LoadUint64x4(c[8:])
			v3 := archsimd.LoadUint64x4(c[12:])
			a1 := v2.InterleaveLoGrouped(v3)
			b1 := v2.InterleaveHiGrouped(v3)
			anyNonInline = anyNonInline.Or(a1)
			mags := b0.ConcatPermute128Scalars(0, 2, b1)
			metas := b0.ConcatPermute128Scalars(1, 3, b1)
			orMag = orMag.Or(mags)
			exps := metas.AsInt32x8()
			minExpVec = minExpVec.Min(exps)
			maxExpVec = maxExpVec.Max(exps)
			scales := pow10Lut.Permute(exps.Sub(baseExpVec).AsUint32x8())
			scaled := mags.AsUint32x8().MulWidenEven(scales)
			negMask := zeroI.Greater(metas.BitsToInt64()).ToInt64x4()
			acc = acc.Add(scaled.BitsToInt64().Xor(negMask).Sub(negMask))
		}
		if !anyNonInline.IsZero() {
			archsimd.ClearAVXUpperBits()
			return 0, 0, 0, false, false
		}
		var minArr, maxArr [8]int32
		minExpVec.StoreArray(&minArr)
		maxExpVec.StoreArray(&maxArr)
		blockMin := min(min(minArr[0], minArr[2]), min(minArr[4], minArr[6]))
		blockMax := max(max(maxArr[0], maxArr[2]), max(maxArr[4], maxArr[6]))
		if blockMax > maxExp {
			maxExp = blockMax
		}
		if blockMin < baseExp {
			if int64(maxExp)-int64(blockMin) > mixedMaxSpan {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			var valid bool
			totalLo, totalHi, valid = mulSigned128(totalLo, totalHi, pow10Mixed(uint32(baseExp-blockMin)))
			if !valid {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			baseExp = blockMin
			baseExpVec = archsimd.BroadcastInt32x8(baseExp)
			if !orMag.And(safeMask).IsZero() {
				totalLo, totalHi, baseExp, maxExp, valid = sumDecimalQuadsMixedBlockScalar(quads[blockStart:i], baseExp, maxExp, totalLo, totalHi)
				if !valid {
					archsimd.ClearAVXUpperBits()
					return 0, 0, 0, false, false
				}
				continue
			}
			i = blockStart
			continue
		}
		if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
			archsimd.ClearAVXUpperBits()
			return 0, 0, 0, false, false
		}
		if !orMag.And(safeMask).IsZero() {
			var valid bool
			totalLo, totalHi, baseExp, maxExp, valid = sumDecimalQuadsMixedBlockScalar(quads[blockStart:i], baseExp, maxExp, totalLo, totalHi)
			if !valid {
				archsimd.ClearAVXUpperBits()
				return 0, 0, 0, false, false
			}
			continue
		}
		lo := acc.GetLo()
		hi := acc.GetHi()
		totalLo, totalHi = addSigned128(totalLo, totalHi, lo.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, lo.GetElem(1))
		totalLo, totalHi = addSigned128(totalLo, totalHi, hi.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, hi.GetElem(1))
	}
	archsimd.ClearAVXUpperBits()
	if i < n {
		var valid bool
		totalLo, totalHi, baseExp, maxExp, valid = sumDecimalQuadsMixedBlockScalar(quads[i:n], baseExp, maxExp, totalLo, totalHi)
		if !valid {
			return 0, 0, 0, false, false
		}
	}
	magLo, magHi, neg = finishSigned128(totalLo, totalHi)
	return magLo, magHi, baseExp, neg, true
}

// SumDecimalQuadsMixedAVX sums interleaved 4-word Decimal quads whose
// exponents lie within maxExp - minExp <= 7 using strictly 128-bit AVX (2 Decimals/step).
// Caller must ensure HasAVX() is true.
func SumDecimalQuadsMixedAVX(quads []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n < 8 {
		return SumDecimalQuadsMixedScalar(quads[:n])
	}
	baseExp := int32(quads[3])
	maxExp := baseExp
	for k := 4; k < 16 && k < n; k += 4 {
		e := int32(quads[k+3])
		if e < baseExp {
			baseExp = e
		} else if e > maxExp {
			maxExp = e
		}
	}
	if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
		return 0, 0, 0, false, false
	}
	lutB0Arr := [16]uint8{0x01, 0x0A, 0x64, 0xE8, 0x10, 0xA0, 0x40, 0x80}
	lutB1Arr := [16]uint8{0x00, 0x00, 0x00, 0x03, 0x27, 0x86, 0x42, 0x96}
	lutB2Arr := [16]uint8{0x00, 0x00, 0x00, 0x00, 0x00, 0x01, 0x0F, 0x98}
	maskIdxArr := [16]uint8{0x07, 0, 0, 0, 0, 0, 0, 0, 0x07, 0, 0, 0, 0, 0, 0, 0}
	zeroOtherArr := [16]uint8{0x00, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x00, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80}
	safeMaskArr := [2]uint64{decMixedSafeMag32, decMixedSafeMag32}
	baseExpArr := [4]int32{baseExp, baseExp, baseExp, baseExp}
	lutB0 := archsimd.LoadUint8x16Array(&lutB0Arr)
	lutB1 := archsimd.LoadUint8x16Array(&lutB1Arr)
	lutB2 := archsimd.LoadUint8x16Array(&lutB2Arr)
	maskIdx := archsimd.LoadUint8x16Array(&maskIdxArr)
	zeroOther := archsimd.LoadUint8x16Array(&zeroOtherArr)
	safeMask := archsimd.LoadUint64x2Array(&safeMaskArr)
	baseExpVec := archsimd.LoadInt32x4Array(&baseExpArr)
	var zeroI archsimd.Int64x2

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+8 <= n {
		blockStart := i
		steps := min((n-i)/8, 64)
		end := i + steps*8
		var acc archsimd.Int64x2
		var anyNonInline, orMag archsimd.Uint64x2
		minExpVec := baseExpVec
		maxExpVec := baseExpVec
		for ; i < end; i += 8 {
			c := quads[i : i+8 : i+8]
			p0 := archsimd.LoadUint64x2(c)
			q0 := archsimd.LoadUint64x2(c[2:])
			p1 := archsimd.LoadUint64x2(c[4:])
			q1 := archsimd.LoadUint64x2(c[6:])
			anyNonInline = anyNonInline.Or(p0.InterleaveLo(q0)).Or(p1.InterleaveLo(q1))
			mags := p0.InterleaveHi(p1)
			metas := q0.InterleaveHi(q1)
			orMag = orMag.Or(mags)
			exps := metas.AsInt32x4()
			minExpVec = minExpVec.Min(exps)
			maxExpVec = maxExpVec.Max(exps)
			idx := exps.Sub(baseExpVec).AsUint8x16().And(maskIdx).Or(zeroOther).AsInt8x16()
			b0 := lutB0.PermuteOrZero(idx).AsUint64x2()
			b1 := lutB1.PermuteOrZero(idx).AsUint64x2().ShiftAllLeft(8)
			b2 := lutB2.PermuteOrZero(idx).AsUint64x2().ShiftAllLeft(16)
			scales := b0.Or(b1).Or(b2).AsUint32x4()
			scaled := mags.AsUint32x4().MulWidenEven(scales)
			negMask := zeroI.Greater(metas.BitsToInt64()).ToInt64x2()
			acc = acc.Add(scaled.BitsToInt64().Xor(negMask).Sub(negMask))
		}
		if !anyNonInline.IsZero() {
			return 0, 0, 0, false, false
		}
		blockMin := min(minExpVec.GetElem(0), minExpVec.GetElem(2))
		blockMax := max(maxExpVec.GetElem(0), maxExpVec.GetElem(2))
		if blockMax > maxExp {
			maxExp = blockMax
		}
		if blockMin < baseExp {
			if int64(maxExp)-int64(blockMin) > mixedMaxSpan {
				return 0, 0, 0, false, false
			}
			var valid bool
			totalLo, totalHi, valid = mulSigned128(totalLo, totalHi, pow10Mixed(uint32(baseExp-blockMin)))
			if !valid {
				return 0, 0, 0, false, false
			}
			baseExp = blockMin
			baseExpArr = [4]int32{baseExp, baseExp, baseExp, baseExp}
			baseExpVec = archsimd.LoadInt32x4Array(&baseExpArr)
			if !orMag.And(safeMask).IsZero() {
				totalLo, totalHi, baseExp, maxExp, valid = sumDecimalQuadsMixedBlockScalar(quads[blockStart:i], baseExp, maxExp, totalLo, totalHi)
				if !valid {
					return 0, 0, 0, false, false
				}
				continue
			}
			i = blockStart
			continue
		}
		if int64(maxExp)-int64(baseExp) > mixedMaxSpan {
			return 0, 0, 0, false, false
		}
		if !orMag.And(safeMask).IsZero() {
			var valid bool
			totalLo, totalHi, baseExp, maxExp, valid = sumDecimalQuadsMixedBlockScalar(quads[blockStart:i], baseExp, maxExp, totalLo, totalHi)
			if !valid {
				return 0, 0, 0, false, false
			}
			continue
		}
		totalLo, totalHi = addSigned128(totalLo, totalHi, acc.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, acc.GetElem(1))
	}
	if i < n {
		var valid bool
		totalLo, totalHi, baseExp, maxExp, valid = sumDecimalQuadsMixedBlockScalar(quads[i:n], baseExp, maxExp, totalLo, totalHi)
		if !valid {
			return 0, 0, 0, false, false
		}
	}
	magLo, magHi, neg = finishSigned128(totalLo, totalHi)
	return magLo, magHi, baseExp, neg, true
}

// ============================================================================
// 3. Batch Dec64 Pair Add / Sub / Cmp (AVX-512 / AVX2 / AVX)
// ============================================================================

// AddDec64PairsAVX512 adds same-scale Dec64 pairs using AVX-512 (8 pairs/iter).
// Caller must ensure HasAVX512() is true.
func AddDec64PairsAVX512(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	if n < 8 {
		return AddDec64PairsScalar(dst, a, b)
	}
	expMask := archsimd.BroadcastUint64x8(decExpMask)
	hi2Mask := archsimd.BroadcastUint64x8(decAddHi2)
	signMask := archsimd.BroadcastUint64x8(decSignBit)
	var zeroU archsimd.Uint64x8
	var zeroI archsimd.Int64x8

	i := 0
	for i+8 <= n {
		j := 2 * i
		ac := a[j : j+16 : j+16]
		bc := b[j : j+16 : j+16]
		av0, av1 := archsimd.LoadUint64x8(ac), archsimd.LoadUint64x8(ac[8:])
		bv0, bv1 := archsimd.LoadUint64x8(bc), archsimd.LoadUint64x8(bc[8:])
		aMag := av0.InterleaveLoGrouped(av1)
		aMeta := av0.InterleaveHiGrouped(av1)
		bMag := bv0.InterleaveLoGrouped(bv1)
		bMeta := bv0.InterleaveHiGrouped(bv1)

		check := aMeta.Xor(bMeta).And(expMask).Or(aMag.Or(bMag).And(hi2Mask))
		if check.NotEqual(zeroU).ToBits() != 0 {
			archsimd.ClearAVXUpperBits()
			return i + AddDec64PairsScalar(dst[j:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x8()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x8()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		sum := aSigned.Add(bSigned)
		resNeg := zeroI.Greater(sum).ToInt64x8()
		resMag := sum.Xor(resNeg).Sub(resNeg).AsUint64x8()
		resMeta := aMeta.And(expMask).Or(resNeg.AsUint64x8().And(signMask))

		dc := dst[j : j+16 : j+16]
		resMag.InterleaveLoGrouped(resMeta).Store(dc)
		resMag.InterleaveHiGrouped(resMeta).Store(dc[8:])
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	if i < n {
		j := 2 * i
		return i + AddDec64PairsScalar(dst[j:], a[j:], b[j:])
	}
	return n
}

// AddDec64PairsAVX2 adds same-scale Dec64 pairs using AVX2 (4 pairs/iter).
// Caller must ensure HasAVX2() is true.
func AddDec64PairsAVX2(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	if n < 4 {
		return AddDec64PairsScalar(dst, a, b)
	}
	expMask := archsimd.BroadcastUint64x4(decExpMask)
	hi2Mask := archsimd.BroadcastUint64x4(decAddHi2)
	signMask := archsimd.BroadcastUint64x4(decSignBit)
	var zeroI archsimd.Int64x4

	i := 0
	for i+4 <= n {
		j := 2 * i
		ac := a[j : j+8 : j+8]
		bc := b[j : j+8 : j+8]
		av0, av1 := archsimd.LoadUint64x4(ac), archsimd.LoadUint64x4(ac[4:])
		bv0, bv1 := archsimd.LoadUint64x4(bc), archsimd.LoadUint64x4(bc[4:])
		aMag := av0.InterleaveLoGrouped(av1)
		aMeta := av0.InterleaveHiGrouped(av1)
		bMag := bv0.InterleaveLoGrouped(bv1)
		bMeta := bv0.InterleaveHiGrouped(bv1)

		check := aMeta.Xor(bMeta).And(expMask).Or(aMag.Or(bMag).And(hi2Mask))
		if !check.IsZero() {
			archsimd.ClearAVXUpperBits()
			return i + AddDec64PairsScalar(dst[j:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x4()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x4()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		sum := aSigned.Add(bSigned)
		resNeg := zeroI.Greater(sum).ToInt64x4()
		resMag := sum.Xor(resNeg).Sub(resNeg).AsUint64x4()
		resMeta := aMeta.And(expMask).Or(resNeg.AsUint64x4().And(signMask))

		dc := dst[j : j+8 : j+8]
		resMag.InterleaveLoGrouped(resMeta).Store(dc)
		resMag.InterleaveHiGrouped(resMeta).Store(dc[4:])
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	if i < n {
		j := 2 * i
		return i + AddDec64PairsScalar(dst[j:], a[j:], b[j:])
	}
	return n
}

// AddDec64PairsAVX adds same-scale Dec64 pairs using strictly 128-bit AVX (2 pairs/iter).
// Caller must ensure HasAVX() is true.
func AddDec64PairsAVX(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	if n < 2 {
		return AddDec64PairsScalar(dst, a, b)
	}
	expMaskArr := [2]uint64{decExpMask, decExpMask}
	hi2MaskArr := [2]uint64{decAddHi2, decAddHi2}
	signMaskArr := [2]uint64{decSignBit, decSignBit}
	expMask := archsimd.LoadUint64x2Array(&expMaskArr)
	hi2Mask := archsimd.LoadUint64x2Array(&hi2MaskArr)
	signMask := archsimd.LoadUint64x2Array(&signMaskArr)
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
		if !check.IsZero() {
			return i + AddDec64PairsScalar(dst[j:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x2()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x2()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		sum := aSigned.Add(bSigned)
		resNeg := zeroI.Greater(sum).ToInt64x2()
		resMag := sum.Xor(resNeg).Sub(resNeg).AsUint64x2()
		resMeta := aMeta.And(expMask).Or(resNeg.AsUint64x2().And(signMask))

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

// SubDec64PairsAVX512 subtracts same-scale Dec64 pairs using AVX-512 (8 pairs/iter).
// Caller must ensure HasAVX512() is true.
func SubDec64PairsAVX512(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	if n < 8 {
		return SubDec64PairsScalar(dst, a, b)
	}
	expMask := archsimd.BroadcastUint64x8(decExpMask)
	hi2Mask := archsimd.BroadcastUint64x8(decAddHi2)
	signMask := archsimd.BroadcastUint64x8(decSignBit)
	var zeroU archsimd.Uint64x8
	var zeroI archsimd.Int64x8

	i := 0
	for i+8 <= n {
		j := 2 * i
		ac := a[j : j+16 : j+16]
		bc := b[j : j+16 : j+16]
		av0, av1 := archsimd.LoadUint64x8(ac), archsimd.LoadUint64x8(ac[8:])
		bv0, bv1 := archsimd.LoadUint64x8(bc), archsimd.LoadUint64x8(bc[8:])
		aMag := av0.InterleaveLoGrouped(av1)
		aMeta := av0.InterleaveHiGrouped(av1)
		bMag := bv0.InterleaveLoGrouped(bv1)
		bMeta := bv0.InterleaveHiGrouped(bv1)

		check := aMeta.Xor(bMeta).And(expMask).Or(aMag.Or(bMag).And(hi2Mask))
		if check.NotEqual(zeroU).ToBits() != 0 {
			archsimd.ClearAVXUpperBits()
			return i + SubDec64PairsScalar(dst[j:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x8()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x8()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		diff := aSigned.Sub(bSigned)
		resNeg := zeroI.Greater(diff).ToInt64x8()
		resMag := diff.Xor(resNeg).Sub(resNeg).AsUint64x8()
		resMeta := aMeta.And(expMask).Or(resNeg.AsUint64x8().And(signMask))

		dc := dst[j : j+16 : j+16]
		resMag.InterleaveLoGrouped(resMeta).Store(dc)
		resMag.InterleaveHiGrouped(resMeta).Store(dc[8:])
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	if i < n {
		j := 2 * i
		return i + SubDec64PairsScalar(dst[j:], a[j:], b[j:])
	}
	return n
}

// SubDec64PairsAVX2 subtracts same-scale Dec64 pairs using AVX2 (4 pairs/iter).
// Caller must ensure HasAVX2() is true.
func SubDec64PairsAVX2(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	if n < 4 {
		return SubDec64PairsScalar(dst, a, b)
	}
	expMask := archsimd.BroadcastUint64x4(decExpMask)
	hi2Mask := archsimd.BroadcastUint64x4(decAddHi2)
	signMask := archsimd.BroadcastUint64x4(decSignBit)
	var zeroI archsimd.Int64x4

	i := 0
	for i+4 <= n {
		j := 2 * i
		ac := a[j : j+8 : j+8]
		bc := b[j : j+8 : j+8]
		av0, av1 := archsimd.LoadUint64x4(ac), archsimd.LoadUint64x4(ac[4:])
		bv0, bv1 := archsimd.LoadUint64x4(bc), archsimd.LoadUint64x4(bc[4:])
		aMag := av0.InterleaveLoGrouped(av1)
		aMeta := av0.InterleaveHiGrouped(av1)
		bMag := bv0.InterleaveLoGrouped(bv1)
		bMeta := bv0.InterleaveHiGrouped(bv1)

		check := aMeta.Xor(bMeta).And(expMask).Or(aMag.Or(bMag).And(hi2Mask))
		if !check.IsZero() {
			archsimd.ClearAVXUpperBits()
			return i + SubDec64PairsScalar(dst[j:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x4()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x4()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		diff := aSigned.Sub(bSigned)
		resNeg := zeroI.Greater(diff).ToInt64x4()
		resMag := diff.Xor(resNeg).Sub(resNeg).AsUint64x4()
		resMeta := aMeta.And(expMask).Or(resNeg.AsUint64x4().And(signMask))

		dc := dst[j : j+8 : j+8]
		resMag.InterleaveLoGrouped(resMeta).Store(dc)
		resMag.InterleaveHiGrouped(resMeta).Store(dc[4:])
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	if i < n {
		j := 2 * i
		return i + SubDec64PairsScalar(dst[j:], a[j:], b[j:])
	}
	return n
}

// SubDec64PairsAVX subtracts same-scale Dec64 pairs using strictly 128-bit AVX (2 pairs/iter).
// Caller must ensure HasAVX() is true.
func SubDec64PairsAVX(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	if n < 2 {
		return SubDec64PairsScalar(dst, a, b)
	}
	expMaskArr := [2]uint64{decExpMask, decExpMask}
	hi2MaskArr := [2]uint64{decAddHi2, decAddHi2}
	signMaskArr := [2]uint64{decSignBit, decSignBit}
	expMask := archsimd.LoadUint64x2Array(&expMaskArr)
	hi2Mask := archsimd.LoadUint64x2Array(&hi2MaskArr)
	signMask := archsimd.LoadUint64x2Array(&signMaskArr)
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
		if !check.IsZero() {
			return i + SubDec64PairsScalar(dst[j:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x2()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x2()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		diff := aSigned.Sub(bSigned)
		resNeg := zeroI.Greater(diff).ToInt64x2()
		resMag := diff.Xor(resNeg).Sub(resNeg).AsUint64x2()
		resMeta := aMeta.And(expMask).Or(resNeg.AsUint64x2().And(signMask))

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

// CmpDec64PairsAVX512 compares same-scale Dec64 pairs using AVX-512 (8 pairs/iter).
// Caller must ensure HasAVX512() is true.
func CmpDec64PairsAVX512(dst []int8, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))/2)
	if n < 8 {
		return CmpDec64PairsScalar(dst, a, b)
	}
	expMask := archsimd.BroadcastUint64x8(decExpMask)
	signMask := archsimd.BroadcastUint64x8(decSignBit)
	var zeroU archsimd.Uint64x8
	var zeroI archsimd.Int64x8

	i := 0
	for i+8 <= n {
		j := 2 * i
		ac := a[j : j+16 : j+16]
		bc := b[j : j+16 : j+16]
		av0, av1 := archsimd.LoadUint64x8(ac), archsimd.LoadUint64x8(ac[8:])
		bv0, bv1 := archsimd.LoadUint64x8(bc), archsimd.LoadUint64x8(bc[8:])
		// InterleaveLoGrouped maps [e0,e4, e1,e5, e2,e6, e3,e7].
		aMag := av0.InterleaveLoGrouped(av1)
		aMeta := av0.InterleaveHiGrouped(av1)
		bMag := bv0.InterleaveLoGrouped(bv1)
		bMeta := bv0.InterleaveHiGrouped(bv1)

		check := aMeta.Xor(bMeta).And(expMask).Or(aMag.Or(bMag).And(signMask))
		if check.NotEqual(zeroU).ToBits() != 0 {
			archsimd.ClearAVXUpperBits()
			return i + CmpDec64PairsScalar(dst[i:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x8()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x8()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		gt := aSigned.Greater(bSigned).ToBits()
		lt := bSigned.Greater(aSigned).ToBits()
		dc := dst[i : i+8 : i+8]
		dc[0] = int8((gt>>0)&1) - int8((lt>>0)&1)
		dc[1] = int8((gt>>2)&1) - int8((lt>>2)&1)
		dc[2] = int8((gt>>4)&1) - int8((lt>>4)&1)
		dc[3] = int8((gt>>6)&1) - int8((lt>>6)&1)
		dc[4] = int8((gt>>1)&1) - int8((lt>>1)&1)
		dc[5] = int8((gt>>3)&1) - int8((lt>>3)&1)
		dc[6] = int8((gt>>5)&1) - int8((lt>>5)&1)
		dc[7] = int8((gt>>7)&1) - int8((lt>>7)&1)
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	if i < n {
		j := 2 * i
		return i + CmpDec64PairsScalar(dst[i:], a[j:], b[j:])
	}
	return n
}

// CmpDec64PairsAVX2 compares same-scale Dec64 pairs using AVX2 (4 pairs/iter).
// Caller must ensure HasAVX2() is true.
func CmpDec64PairsAVX2(dst []int8, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))/2)
	if n < 4 {
		return CmpDec64PairsScalar(dst, a, b)
	}
	expMask := archsimd.BroadcastUint64x4(decExpMask)
	signMask := archsimd.BroadcastUint64x4(decSignBit)
	var zeroI archsimd.Int64x4

	i := 0
	for i+4 <= n {
		j := 2 * i
		ac := a[j : j+8 : j+8]
		bc := b[j : j+8 : j+8]
		av0, av1 := archsimd.LoadUint64x4(ac), archsimd.LoadUint64x4(ac[4:])
		bv0, bv1 := archsimd.LoadUint64x4(bc), archsimd.LoadUint64x4(bc[4:])
		// InterleaveLoGrouped maps [e0, e2, e1, e3].
		aMag := av0.InterleaveLoGrouped(av1)
		aMeta := av0.InterleaveHiGrouped(av1)
		bMag := bv0.InterleaveLoGrouped(bv1)
		bMeta := bv0.InterleaveHiGrouped(bv1)

		check := aMeta.Xor(bMeta).And(expMask).Or(aMag.Or(bMag).And(signMask))
		if !check.IsZero() {
			archsimd.ClearAVXUpperBits()
			return i + CmpDec64PairsScalar(dst[i:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x4()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x4()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		gt := aSigned.Greater(bSigned).ToBits()
		lt := bSigned.Greater(aSigned).ToBits()
		dc := dst[i : i+4 : i+4]
		dc[0] = int8((gt>>0)&1) - int8((lt>>0)&1)
		dc[1] = int8((gt>>2)&1) - int8((lt>>2)&1)
		dc[2] = int8((gt>>1)&1) - int8((lt>>1)&1)
		dc[3] = int8((gt>>3)&1) - int8((lt>>3)&1)
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	if i < n {
		j := 2 * i
		return i + CmpDec64PairsScalar(dst[i:], a[j:], b[j:])
	}
	return n
}

// CmpDec64PairsAVX compares same-scale Dec64 pairs using strictly 128-bit AVX (2 pairs/iter).
// Caller must ensure HasAVX() is true.
func CmpDec64PairsAVX(dst []int8, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))/2)
	if n < 2 {
		return CmpDec64PairsScalar(dst, a, b)
	}
	expMaskArr := [2]uint64{decExpMask, decExpMask}
	signMaskArr := [2]uint64{decSignBit, decSignBit}
	expMask := archsimd.LoadUint64x2Array(&expMaskArr)
	signMask := archsimd.LoadUint64x2Array(&signMaskArr)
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
		if !check.IsZero() {
			return i + CmpDec64PairsScalar(dst[i:], a[j:], b[j:])
		}
		aNeg := zeroI.Greater(aMeta.BitsToInt64()).ToInt64x2()
		bNeg := zeroI.Greater(bMeta.BitsToInt64()).ToInt64x2()
		aSigned := aMag.BitsToInt64().Xor(aNeg).Sub(aNeg)
		bSigned := bMag.BitsToInt64().Xor(bNeg).Sub(bNeg)
		gt := aSigned.Greater(bSigned).ToBits()
		lt := bSigned.Greater(aSigned).ToBits()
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

// ============================================================================
// 4. SumInt64 / AddSliceInt64 / SubSliceInt64 / CmpSliceInt64 (AVX-512/AVX2/AVX)
// ============================================================================

// SumInt64AVX512 sums xs using AVX-512 (2x sequential unroll = 16 int64s/step,
// 32 steps = 512 int64s per reduction) with exact 128-bit overflow verification.
// Caller must ensure HasAVX512() is true.
func SumInt64AVX512(xs []int64) (sum int64, ok bool) {
	n := len(xs)
	if n < 16 {
		return SumInt64Scalar(xs)
	}
	var zeroU archsimd.Uint64x8
	var zeroI archsimd.Int64x8

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+16 <= n {
		blockStart := i
		steps := min((n-i)/16, 32)
		end := i + steps*16
		var acc0, acc1 archsimd.Int64x8
		var orAbs archsimd.Uint64x8
		for ; i < end; i += 16 {
			c := xs[i : i+16 : i+16]
			v0 := archsimd.LoadInt64x8(c)
			s0 := zeroI.Greater(v0).ToInt64x8()
			orAbs = orAbs.Or(v0.Xor(s0).AsUint64x8())
			acc0 = acc0.Add(v0)

			v1 := archsimd.LoadInt64x8(c[8:])
			s1 := zeroI.Greater(v1).ToInt64x8()
			orAbs = orAbs.Or(v1.Xor(s1).AsUint64x8())
			acc1 = acc1.Add(v1)
		}
		if orAbs.And(archsimd.BroadcastUint64x8(decSafeMag57)).NotEqual(zeroU).ToBits() != 0 {
			for k := blockStart; k < i; k++ {
				totalLo, totalHi = addSigned128(totalLo, totalHi, xs[k])
			}
			continue
		}
		acc := acc0.Add(acc1)
		var lanes [8]int64
		acc.StoreArray(&lanes)
		for _, v := range lanes {
			totalLo, totalHi = addSigned128(totalLo, totalHi, v)
		}
	}
	archsimd.ClearAVXUpperBits()
	for ; i < n; i++ {
		totalLo, totalHi = addSigned128(totalLo, totalHi, xs[i])
	}
	res := int64(totalLo)
	if totalHi != res>>63 {
		return 0, false
	}
	return res, true
}

// SumInt64AVX2 sums xs using AVX2 (2x sequential unroll = 8 int64s/step,
// 32 steps = 256 int64s per reduction) with exact 128-bit overflow verification.
// Caller must ensure HasAVX2() is true.
func SumInt64AVX2(xs []int64) (sum int64, ok bool) {
	n := len(xs)
	if n < 8 {
		return SumInt64Scalar(xs)
	}
	var zeroI archsimd.Int64x4

	var totalLo uint64
	var totalHi int64
	i := 0
	for i+8 <= n {
		blockStart := i
		steps := min((n-i)/8, 32)
		end := i + steps*8
		var acc0, acc1 archsimd.Int64x4
		var orAbs archsimd.Uint64x4
		for ; i < end; i += 8 {
			c := xs[i : i+8 : i+8]
			v0 := archsimd.LoadInt64x4(c)
			s0 := zeroI.Greater(v0).ToInt64x4()
			orAbs = orAbs.Or(v0.Xor(s0).AsUint64x4())
			acc0 = acc0.Add(v0)

			v1 := archsimd.LoadInt64x4(c[4:])
			s1 := zeroI.Greater(v1).ToInt64x4()
			orAbs = orAbs.Or(v1.Xor(s1).AsUint64x4())
			acc1 = acc1.Add(v1)
		}
		if !orAbs.And(archsimd.BroadcastUint64x4(decSafeMag57)).IsZero() {
			for k := blockStart; k < i; k++ {
				totalLo, totalHi = addSigned128(totalLo, totalHi, xs[k])
			}
			continue
		}
		acc := acc0.Add(acc1)
		lo := acc.GetLo()
		hi := acc.GetHi()
		totalLo, totalHi = addSigned128(totalLo, totalHi, lo.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, lo.GetElem(1))
		totalLo, totalHi = addSigned128(totalLo, totalHi, hi.GetElem(0))
		totalLo, totalHi = addSigned128(totalLo, totalHi, hi.GetElem(1))
	}
	archsimd.ClearAVXUpperBits()
	for ; i < n; i++ {
		totalLo, totalHi = addSigned128(totalLo, totalHi, xs[i])
	}
	res := int64(totalLo)
	if totalHi != res>>63 {
		return 0, false
	}
	return res, true
}

// SumInt64AVX sums xs using strictly 128-bit AVX with exact 128-bit overflow verification.
// Caller must ensure HasAVX() is true.
func SumInt64AVX(xs []int64) (sum int64, ok bool) {
	n := len(xs)
	if n < 2 {
		return SumInt64Scalar(xs)
	}
	safeMaskArr := [2]uint64{decSafeMag, decSafeMag}
	safeMask := archsimd.LoadUint64x2Array(&safeMaskArr)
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
			orAbs = orAbs.Or(v.Xor(sign).AsUint64x2())
			acc = acc.Add(v)
			i += 2
		}
		if !orAbs.And(safeMask).IsZero() {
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

// AddSliceInt64AVX512 computes overflow-checked dst[i] = a[i] + b[i] using AVX-512.
// Caller must ensure HasAVX512() is true.
func AddSliceInt64AVX512(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	var zeroI archsimd.Int64x8
	i := 0
	for i+8 <= n {
		av := archsimd.LoadInt64x8(a[i:])
		bv := archsimd.LoadInt64x8(b[i:])
		sv := av.Add(bv)
		ovf := av.Xor(sv).And(bv.Xor(sv))
		if ovf.Less(zeroI).ToBits() != 0 {
			archsimd.ClearAVXUpperBits()
			return AddSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
		}
		sv.Store(dst[i:])
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	return AddSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// AddSliceInt64AVX2 computes overflow-checked dst[i] = a[i] + b[i] using AVX2.
// Caller must ensure HasAVX2() is true.
func AddSliceInt64AVX2(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	signMask := archsimd.BroadcastUint64x4(decSignBit)
	i := 0
	for i+4 <= n {
		av := archsimd.LoadInt64x4(a[i:])
		bv := archsimd.LoadInt64x4(b[i:])
		sv := av.Add(bv)
		ovf := av.Xor(sv).And(bv.Xor(sv))
		if !ovf.AsUint64x4().And(signMask).IsZero() {
			archsimd.ClearAVXUpperBits()
			return AddSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
		}
		sv.Store(dst[i:])
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	return AddSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// AddSliceInt64AVX computes overflow-checked dst[i] = a[i] + b[i] using strictly 128-bit AVX.
// Caller must ensure HasAVX() is true.
func AddSliceInt64AVX(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	signMaskArr := [2]uint64{decSignBit, decSignBit}
	signMask := archsimd.LoadUint64x2Array(&signMaskArr)
	i := 0
	for i+2 <= n {
		av := archsimd.LoadInt64x2(a[i:])
		bv := archsimd.LoadInt64x2(b[i:])
		sv := av.Add(bv)
		ovf := av.Xor(sv).And(bv.Xor(sv))
		if !ovf.AsUint64x2().And(signMask).IsZero() {
			return AddSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
		}
		sv.Store(dst[i:])
		i += 2
	}
	return AddSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// SubSliceInt64AVX512 computes overflow-checked dst[i] = a[i] - b[i] using AVX-512.
// Caller must ensure HasAVX512() is true.
func SubSliceInt64AVX512(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	var zeroI archsimd.Int64x8
	i := 0
	for i+8 <= n {
		av := archsimd.LoadInt64x8(a[i:])
		bv := archsimd.LoadInt64x8(b[i:])
		dv := av.Sub(bv)
		ovf := av.Xor(bv).And(av.Xor(dv))
		if ovf.Less(zeroI).ToBits() != 0 {
			archsimd.ClearAVXUpperBits()
			return SubSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
		}
		dv.Store(dst[i:])
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	return SubSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// SubSliceInt64AVX2 computes overflow-checked dst[i] = a[i] - b[i] using AVX2.
// Caller must ensure HasAVX2() is true.
func SubSliceInt64AVX2(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	signMask := archsimd.BroadcastUint64x4(decSignBit)
	i := 0
	for i+4 <= n {
		av := archsimd.LoadInt64x4(a[i:])
		bv := archsimd.LoadInt64x4(b[i:])
		dv := av.Sub(bv)
		ovf := av.Xor(bv).And(av.Xor(dv))
		if !ovf.AsUint64x4().And(signMask).IsZero() {
			archsimd.ClearAVXUpperBits()
			return SubSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
		}
		dv.Store(dst[i:])
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	return SubSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// SubSliceInt64AVX computes overflow-checked dst[i] = a[i] - b[i] using strictly 128-bit AVX.
// Caller must ensure HasAVX() is true.
func SubSliceInt64AVX(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	signMaskArr := [2]uint64{decSignBit, decSignBit}
	signMask := archsimd.LoadUint64x2Array(&signMaskArr)
	i := 0
	for i+2 <= n {
		av := archsimd.LoadInt64x2(a[i:])
		bv := archsimd.LoadInt64x2(b[i:])
		dv := av.Sub(bv)
		ovf := av.Xor(bv).And(av.Xor(dv))
		if !ovf.AsUint64x2().And(signMask).IsZero() {
			return SubSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
		}
		dv.Store(dst[i:])
		i += 2
	}
	return SubSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// CmpSliceInt64AVX512 compares a and b elementwise into dst (-1/0/+1) using AVX-512.
// Caller must ensure HasAVX512() is true.
func CmpSliceInt64AVX512(dst []int8, a, b []int64) {
	n := min(len(dst), min(len(a), len(b)))
	i := 0
	for i+8 <= n {
		av := archsimd.LoadInt64x8(a[i:])
		bv := archsimd.LoadInt64x8(b[i:])
		gt := av.Greater(bv).ToBits()
		lt := bv.Greater(av).ToBits()
		dc := dst[i : i+8 : i+8]
		dc[0] = int8((gt>>0)&1) - int8((lt>>0)&1)
		dc[1] = int8((gt>>1)&1) - int8((lt>>1)&1)
		dc[2] = int8((gt>>2)&1) - int8((lt>>2)&1)
		dc[3] = int8((gt>>3)&1) - int8((lt>>3)&1)
		dc[4] = int8((gt>>4)&1) - int8((lt>>4)&1)
		dc[5] = int8((gt>>5)&1) - int8((lt>>5)&1)
		dc[6] = int8((gt>>6)&1) - int8((lt>>6)&1)
		dc[7] = int8((gt>>7)&1) - int8((lt>>7)&1)
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	CmpSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// CmpSliceInt64AVX2 compares a and b elementwise into dst (-1/0/+1) using AVX2.
// Caller must ensure HasAVX2() is true.
func CmpSliceInt64AVX2(dst []int8, a, b []int64) {
	n := min(len(dst), min(len(a), len(b)))
	i := 0
	for i+4 <= n {
		av := archsimd.LoadInt64x4(a[i:])
		bv := archsimd.LoadInt64x4(b[i:])
		gt := av.Greater(bv).ToBits()
		lt := bv.Greater(av).ToBits()
		dc := dst[i : i+4 : i+4]
		dc[0] = int8((gt>>0)&1) - int8((lt>>0)&1)
		dc[1] = int8((gt>>1)&1) - int8((lt>>1)&1)
		dc[2] = int8((gt>>2)&1) - int8((lt>>2)&1)
		dc[3] = int8((gt>>3)&1) - int8((lt>>3)&1)
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	CmpSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// CmpSliceInt64AVX compares a and b elementwise into dst (-1/0/+1) using strictly 128-bit AVX.
// Caller must ensure HasAVX() is true.
func CmpSliceInt64AVX(dst []int8, a, b []int64) {
	n := min(len(dst), min(len(a), len(b)))
	i := 0
	for i+2 <= n {
		av := archsimd.LoadInt64x2(a[i:])
		bv := archsimd.LoadInt64x2(b[i:])
		gt := av.Greater(bv).ToBits()
		lt := bv.Greater(av).ToBits()
		dst[i] = int8((gt>>0)&1) - int8((lt>>0)&1)
		dst[i+1] = int8((gt>>1)&1) - int8((lt>>1)&1)
		i += 2
	}
	CmpSliceInt64Scalar(dst[i:n], a[i:n], b[i:n])
}

// ============================================================================
// 5. 4-wide / 8-wide Mixed-Scale Scaling (ScaleAccumUint32 / ScaleUint32ToUint64)
// ============================================================================

// addShift32Accum merges split 32-bit lane totals (sumLo, sumHi*2^32) into 128-bit (hi, lo).
func addShift32Accum(hi, lo, sumLo, sumHi uint64) (uint64, uint64) {
	var c uint64
	lo, c = bits.Add64(lo, sumLo, 0)
	hi += c
	lo, c = bits.Add64(lo, sumHi<<32, 0)
	hi += (sumHi >> 32) + c
	return hi, lo
}

// ScaleAccumUint32AVX512 computes sum(uint64(coeffs[i])*uint64(scales[i]))
// using AVX-512 VPMOVZXDQ + VPMULLQ (8 products/iter) with split 32-bit accumulators.
// Caller must ensure HasAVX512() is true.
func ScaleAccumUint32AVX512(coeffs, scales []uint32) (hi, lo uint64) {
	n := min(len(coeffs), len(scales))
	if n < 8 {
		return ScaleAccumUint32Scalar(coeffs, scales)
	}
	mask32 := archsimd.BroadcastUint64x8(0xFFFF_FFFF)
	i := 0
	for i+8 <= n {
		// Each lane accumulates values <= 2^32-1, so up to 2^30 steps cannot overflow uint64.
		steps := min((n-i)/8, 1<<24)
		var accLo, accHi archsimd.Uint64x8
		for range steps {
			cv := archsimd.LoadUint32x8(coeffs[i:]).ExtendToUint64()
			sv := archsimd.LoadUint32x8(scales[i:]).ExtendToUint64()
			p := cv.Mul(sv)
			accLo = accLo.Add(p.And(mask32))
			accHi = accHi.Add(p.ShiftAllRight(32))
			i += 8
		}
		var loArr, hiArr [8]uint64
		accLo.StoreArray(&loArr)
		accHi.StoreArray(&hiArr)
		for k := range 8 {
			hi, lo = addShift32Accum(hi, lo, loArr[k], hiArr[k])
		}
	}
	archsimd.ClearAVXUpperBits()
	for ; i < n; i++ {
		p := uint64(coeffs[i]) * uint64(scales[i])
		var c uint64
		lo, c = bits.Add64(lo, p, 0)
		hi += c
	}
	return hi, lo
}

// ScaleAccumUint32AVX2 computes sum(uint64(coeffs[i])*uint64(scales[i]))
// using AVX2 VPMULUDQ (Uint32x8.MulWidenEven, 8 products/iter) with split 32-bit accumulators.
// Caller must ensure HasAVX2() is true.
func ScaleAccumUint32AVX2(coeffs, scales []uint32) (hi, lo uint64) {
	n := min(len(coeffs), len(scales))
	if n < 8 {
		return ScaleAccumUint32Scalar(coeffs, scales)
	}
	mask32 := archsimd.BroadcastUint64x4(0xFFFF_FFFF)
	i := 0
	for i+8 <= n {
		// 2 products per lane per iter, each <= 2^32-1 => 2^24 iters <= 2^57 << 2^64.
		steps := min((n-i)/8, 1<<24)
		var accLo, accHi archsimd.Uint64x4
		for range steps {
			cv := archsimd.LoadUint32x8(coeffs[i:])
			sv := archsimd.LoadUint32x8(scales[i:])
			p0 := cv.MulWidenEven(sv)
			accLo = accLo.Add(p0.And(mask32))
			accHi = accHi.Add(p0.ShiftAllRight(32))
			p1 := cv.AsUint64x4().ShiftAllRight(32).AsUint32x8().MulWidenEven(
				sv.AsUint64x4().ShiftAllRight(32).AsUint32x8(),
			)
			accLo = accLo.Add(p1.And(mask32))
			accHi = accHi.Add(p1.ShiftAllRight(32))
			i += 8
		}
		l0, l1 := accLo.GetLo(), accLo.GetHi()
		h0, h1 := accHi.GetLo(), accHi.GetHi()
		hi, lo = addShift32Accum(hi, lo, l0.GetElem(0), h0.GetElem(0))
		hi, lo = addShift32Accum(hi, lo, l0.GetElem(1), h0.GetElem(1))
		hi, lo = addShift32Accum(hi, lo, l1.GetElem(0), h1.GetElem(0))
		hi, lo = addShift32Accum(hi, lo, l1.GetElem(1), h1.GetElem(1))
	}
	archsimd.ClearAVXUpperBits()
	for ; i < n; i++ {
		p := uint64(coeffs[i]) * uint64(scales[i])
		var c uint64
		lo, c = bits.Add64(lo, p, 0)
		hi += c
	}
	return hi, lo
}

// ScaleAccumUint32AVX computes sum(uint64(coeffs[i])*uint64(scales[i])) using
// strictly 128-bit AVX VPMULUDQ (Uint32x4.MulWidenEven, 4 products/iter).
// Caller must ensure HasAVX() is true.
func ScaleAccumUint32AVX(coeffs, scales []uint32) (hi, lo uint64) {
	n := min(len(coeffs), len(scales))
	if n < 4 {
		return ScaleAccumUint32Scalar(coeffs, scales)
	}
	mask32Arr := [2]uint64{0xFFFF_FFFF, 0xFFFF_FFFF}
	mask32 := archsimd.LoadUint64x2Array(&mask32Arr)
	i := 0
	for i+4 <= n {
		steps := min((n-i)/4, 1<<24)
		var accLo, accHi archsimd.Uint64x2
		for range steps {
			cv := archsimd.LoadUint32x4(coeffs[i:])
			sv := archsimd.LoadUint32x4(scales[i:])
			p0 := cv.MulWidenEven(sv)
			accLo = accLo.Add(p0.And(mask32))
			accHi = accHi.Add(p0.ShiftAllRight(32))
			p1 := cv.AsUint64x2().ShiftAllRight(32).AsUint32x4().MulWidenEven(
				sv.AsUint64x2().ShiftAllRight(32).AsUint32x4(),
			)
			accLo = accLo.Add(p1.And(mask32))
			accHi = accHi.Add(p1.ShiftAllRight(32))
			i += 4
		}
		hi, lo = addShift32Accum(hi, lo, accLo.GetElem(0), accHi.GetElem(0))
		hi, lo = addShift32Accum(hi, lo, accLo.GetElem(1), accHi.GetElem(1))
	}
	for ; i < n; i++ {
		p := uint64(coeffs[i]) * uint64(scales[i])
		var c uint64
		lo, c = bits.Add64(lo, p, 0)
		hi += c
	}
	return hi, lo
}

// ScaleUint32ToUint64AVX512 writes uint64(coeffs[i])*uint64(scales[i]) using AVX-512.
// Caller must ensure HasAVX512() is true.
func ScaleUint32ToUint64AVX512(dst []uint64, coeffs, scales []uint32) {
	n := min(len(dst), min(len(coeffs), len(scales)))
	i := 0
	for i+8 <= n {
		cv := archsimd.LoadUint32x8(coeffs[i:]).ExtendToUint64()
		sv := archsimd.LoadUint32x8(scales[i:]).ExtendToUint64()
		cv.Mul(sv).Store(dst[i:])
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	ScaleUint32ToUint64Scalar(dst[i:n], coeffs[i:n], scales[i:n])
}

// ScaleUint32ToUint64AVX2 writes uint64(coeffs[i])*uint64(scales[i]) using AVX2 VPMULUDQ.
// Caller must ensure HasAVX2() is true.
func ScaleUint32ToUint64AVX2(dst []uint64, coeffs, scales []uint32) {
	n := min(len(dst), min(len(coeffs), len(scales)))
	i := 0
	for i+4 <= n {
		cv := archsimd.LoadUint32x4(coeffs[i:]).ExtendToUint64().AsUint32x8()
		sv := archsimd.LoadUint32x4(scales[i:]).ExtendToUint64().AsUint32x8()
		cv.MulWidenEven(sv).Store(dst[i:])
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	ScaleUint32ToUint64Scalar(dst[i:n], coeffs[i:n], scales[i:n])
}

// ScaleUint32ToUint64AVX writes uint64(coeffs[i])*uint64(scales[i]) using strictly 128-bit AVX.
// Caller must ensure HasAVX() is true.
func ScaleUint32ToUint64AVX(dst []uint64, coeffs, scales []uint32) {
	n := min(len(dst), min(len(coeffs), len(scales)))
	i := 0
	for i+4 <= n {
		cv := archsimd.LoadUint32x4(coeffs[i:])
		sv := archsimd.LoadUint32x4(scales[i:])
		lo := cv.ExtendLo2ToUint64().AsUint32x4().MulWidenEven(sv.ExtendLo2ToUint64().AsUint32x4())
		hi := cv.PermuteScalars(2, 3, 2, 3).ExtendLo2ToUint64().AsUint32x4().MulWidenEven(
			sv.PermuteScalars(2, 3, 2, 3).ExtendLo2ToUint64().AsUint32x4(),
		)
		lo.Store(dst[i:])
		hi.Store(dst[i+2:])
		i += 4
	}
	ScaleUint32ToUint64Scalar(dst[i:n], coeffs[i:n], scales[i:n])
}

// ============================================================================
// 6. Multi-Limb Base-10^18 Add / Sub / Cmp / MulSmall & Base-10^9 MAC
// ============================================================================

// LimbAddBase18AVX512 adds base-10^18 limb slices using AVX-512 (8 limbs/iter)
// with parallel carry-lookahead propagation over GreaterEqual(1e18).ToBits().
// Caller must ensure HasAVX512() is true.
func LimbAddBase18AVX512(dst, a, b []uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	if n < 8 {
		return LimbAddBase18Scalar(dst, a, b)
	}
	baseVec := archsimd.BroadcastUint64x8(LimbBase18)
	baseM1Vec := archsimd.BroadcastUint64x8(LimbBase18 - 1)
	oneVec := archsimd.BroadcastUint64x8(1)
	var carry uint32
	i := 0
	for i+8 <= n {
		s := archsimd.LoadUint64x8(a[i:]).Add(archsimd.LoadUint64x8(b[i:]))
		g := uint32(s.GreaterEqual(baseVec).ToBits())
		p := uint32(s.Equal(baseM1Vec).ToBits())
		carryIn := (((g << 1) | carry) + p) ^ p
		if carryIn != 0 {
			addMask := archsimd.Mask64x8FromBits(uint8(carryIn))
			subMask := archsimd.Mask64x8FromBits(uint8(carryIn >> 1))
			s = s.Add(oneVec).IfElse(addMask, s)
			s = s.Sub(baseVec).IfElse(subMask, s)
		}
		s.Store(dst[i:])
		carry = (carryIn >> 8) & 1
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	return limbAddBase18CarryScalar(dst[i:n], a[i:n], b[i:n], uint64(carry))
}

// LimbAddBase18AVX2 adds base-10^18 limb slices using AVX2 (4 limbs/iter)
// with parallel carry-lookahead propagation.
// Caller must ensure HasAVX2() is true.
func LimbAddBase18AVX2(dst, a, b []uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	if n < 4 {
		return LimbAddBase18Scalar(dst, a, b)
	}
	baseVec := archsimd.BroadcastUint64x4(LimbBase18)
	baseM1U := archsimd.BroadcastUint64x4(LimbBase18 - 1)
	baseM1I := archsimd.BroadcastInt64x4(int64(LimbBase18 - 1))
	bitPosArr := [4]uint64{1, 2, 4, 8}
	bitPosSubArr := [4]uint64{2, 4, 8, 16}
	bitPos := archsimd.LoadUint64x4Array(&bitPosArr)
	bitPosSub := archsimd.LoadUint64x4Array(&bitPosSubArr)
	var carry uint32
	i := 0
	for i+4 <= n {
		s := archsimd.LoadUint64x4(a[i:]).Add(archsimd.LoadUint64x4(b[i:]))
		// Since a[k], b[k] < 10^18, s[k] < 2*10^18 < 2^63, so signed > (base-1) == unsigned >= base.
		g := uint32(s.BitsToInt64().Greater(baseM1I).ToBits())
		p := uint32(s.Equal(baseM1U).ToBits())
		carryIn := (((g << 1) | carry) + p) ^ p
		if carryIn != 0 {
			cVec := archsimd.BroadcastUint64x4(uint64(carryIn))
			addMask := cVec.And(bitPos).Equal(bitPos).ToInt64x4().AsUint64x4()
			subMask := cVec.And(bitPosSub).Equal(bitPosSub).ToInt64x4().AsUint64x4()
			s = s.Sub(addMask).Sub(baseVec.And(subMask))
		}
		s.Store(dst[i:])
		carry = (carryIn >> 4) & 1
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	return limbAddBase18CarryScalar(dst[i:n], a[i:n], b[i:n], uint64(carry))
}

// LimbAddBase18AVX adds base-10^18 limb slices using strictly 128-bit AVX (2 limbs/iter).
// Caller must ensure HasAVX() is true.
func LimbAddBase18AVX(dst, a, b []uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	if n < 2 {
		return LimbAddBase18Scalar(dst, a, b)
	}
	baseM1UArr := [2]uint64{LimbBase18 - 1, LimbBase18 - 1}
	baseM1IArr := [2]int64{int64(LimbBase18 - 1), int64(LimbBase18 - 1)}
	baseM1U := archsimd.LoadUint64x2Array(&baseM1UArr)
	baseM1I := archsimd.LoadInt64x2Array(&baseM1IArr)
	var carry uint32
	i := 0
	for i+2 <= n {
		s := archsimd.LoadUint64x2(a[i:]).Add(archsimd.LoadUint64x2(b[i:]))
		g := uint32(s.BitsToInt64().Greater(baseM1I).ToBits())
		p := uint32(s.Equal(baseM1U).ToBits())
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

// LimbSubBase18AVX512 subtracts base-10^18 limb slices using AVX-512 (8 limbs/iter)
// with parallel borrow-lookahead propagation.
// Caller must ensure HasAVX512() is true.
func LimbSubBase18AVX512(dst, a, b []uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	if n < 8 {
		return LimbSubBase18Scalar(dst, a, b)
	}
	baseVec := archsimd.BroadcastUint64x8(LimbBase18)
	oneVec := archsimd.BroadcastUint64x8(1)
	var zeroU archsimd.Uint64x8
	var borrow uint32
	i := 0
	for i+8 <= n {
		av := archsimd.LoadUint64x8(a[i:])
		bv := archsimd.LoadUint64x8(b[i:])
		d := av.Sub(bv)
		g := uint32(av.Less(bv).ToBits())
		p := uint32(d.Equal(zeroU).ToBits())
		borrowIn := (((g << 1) | borrow) + p) ^ p
		if borrowIn != 0 {
			subMask := archsimd.Mask64x8FromBits(uint8(borrowIn))
			addMask := archsimd.Mask64x8FromBits(uint8(borrowIn >> 1))
			d = d.Sub(oneVec).IfElse(subMask, d)
			d = d.Add(baseVec).IfElse(addMask, d)
		}
		d.Store(dst[i:])
		borrow = (borrowIn >> 8) & 1
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	return limbSubBase18BorrowScalar(dst[i:n], a[i:n], b[i:n], uint64(borrow))
}

// LimbSubBase18AVX2 subtracts base-10^18 limb slices using AVX2 (4 limbs/iter)
// with parallel borrow-lookahead propagation.
// Caller must ensure HasAVX2() is true.
func LimbSubBase18AVX2(dst, a, b []uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	if n < 4 {
		return LimbSubBase18Scalar(dst, a, b)
	}
	baseVec := archsimd.BroadcastUint64x4(LimbBase18)
	var zeroU archsimd.Uint64x4
	var zeroI archsimd.Int64x4
	bitPosArr := [4]uint64{1, 2, 4, 8}
	bitPosAddArr := [4]uint64{2, 4, 8, 16}
	bitPos := archsimd.LoadUint64x4Array(&bitPosArr)
	bitPosAdd := archsimd.LoadUint64x4Array(&bitPosAddArr)
	var borrow uint32
	i := 0
	for i+4 <= n {
		av := archsimd.LoadUint64x4(a[i:])
		bv := archsimd.LoadUint64x4(b[i:])
		d := av.Sub(bv)
		// Since a[k], b[k] < 10^18 < 2^63, d[k] < 0 (signed) iff a[k] < b[k].
		g := uint32(zeroI.Greater(d.BitsToInt64()).ToBits())
		p := uint32(d.Equal(zeroU).ToBits())
		borrowIn := (((g << 1) | borrow) + p) ^ p
		if borrowIn != 0 {
			bVec := archsimd.BroadcastUint64x4(uint64(borrowIn))
			subMask := bVec.And(bitPos).Equal(bitPos).ToInt64x4().AsUint64x4()
			addMask := bVec.And(bitPosAdd).Equal(bitPosAdd).ToInt64x4().AsUint64x4()
			d = d.Add(subMask).Add(baseVec.And(addMask))
		}
		d.Store(dst[i:])
		borrow = (borrowIn >> 4) & 1
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	return limbSubBase18BorrowScalar(dst[i:n], a[i:n], b[i:n], uint64(borrow))
}

// LimbSubBase18AVX subtracts base-10^18 limb slices using strictly 128-bit AVX (2 limbs/iter).
// Caller must ensure HasAVX() is true.
func LimbSubBase18AVX(dst, a, b []uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	if n < 2 {
		return LimbSubBase18Scalar(dst, a, b)
	}
	var zeroU archsimd.Uint64x2
	var zeroI archsimd.Int64x2
	var borrow uint32
	i := 0
	for i+2 <= n {
		av := archsimd.LoadUint64x2(a[i:])
		bv := archsimd.LoadUint64x2(b[i:])
		d := av.Sub(bv)
		g := uint32(zeroI.Greater(d.BitsToInt64()).ToBits())
		p := uint32(d.Equal(zeroU).ToBits())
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

// LimbCmpBase18AVX512 compares little-endian limb slices top-down using AVX-512.
// Caller must ensure HasAVX512() is true.
func LimbCmpBase18AVX512(a, b []uint64) int {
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
	for i >= 8 {
		i -= 8
		av := archsimd.LoadUint64x8(a[i:])
		bv := archsimd.LoadUint64x8(b[i:])
		if neq := av.NotEqual(bv).ToBits(); neq != 0 {
			archsimd.ClearAVXUpperBits()
			idx := i + 7 - bits.LeadingZeros8(neq)
			if a[idx] < b[idx] {
				return -1
			}
			return 1
		}
	}
	archsimd.ClearAVXUpperBits()
	for i > 0 {
		i--
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// LimbCmpBase18AVX2 compares little-endian limb slices top-down using AVX2.
// Caller must ensure HasAVX2() is true.
func LimbCmpBase18AVX2(a, b []uint64) int {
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
	for i >= 4 {
		i -= 4
		av := archsimd.LoadUint64x4(a[i:])
		bv := archsimd.LoadUint64x4(b[i:])
		if neq := (^av.Equal(bv).ToBits()) & 0xF; neq != 0 {
			archsimd.ClearAVXUpperBits()
			idx := i + 7 - bits.LeadingZeros8(neq)
			if a[idx] < b[idx] {
				return -1
			}
			return 1
		}
	}
	archsimd.ClearAVXUpperBits()
	for i > 0 {
		i--
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// LimbCmpBase18AVX compares little-endian limb slices top-down using strictly 128-bit AVX.
// Caller must ensure HasAVX() is true.
func LimbCmpBase18AVX(a, b []uint64) int {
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
		if neq := (^av.Equal(bv).ToBits()) & 0x3; neq != 0 {
			idx := i + 7 - bits.LeadingZeros8(neq)
			if a[idx] < b[idx] {
				return -1
			}
			return 1
		}
	}
	for i > 0 {
		i--
		if a[i] != b[i] {
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// LimbMulSmallBase18AVX512 multiplies base-10^18 limbs by m < 10^18 using AVX-512
// split 30-bit VPMULLQ partial products (8 limbs/iter) with carry normalization.
// Caller must ensure HasAVX512() is true.
func LimbMulSmallBase18AVX512(dst, a []uint64, m uint64) uint64 {
	n := min(len(dst), len(a))
	if n < 8 || m == 0 {
		return LimbMulSmallBase18Scalar(dst, a, m)
	}
	const mask30 = (uint64(1) << 30) - 1
	const mask60 = (uint64(1) << 60) - 1
	mask30Vec := archsimd.BroadcastUint64x8(mask30)
	mask60Vec := archsimd.BroadcastUint64x8(mask60)
	mLoVec := archsimd.BroadcastUint64x8(m & mask30)
	mHi := m >> 30
	mHiVec := archsimd.BroadcastUint64x8(mHi)

	var carry uint64
	i := 0
	for i+8 <= n {
		av := archsimd.LoadUint64x8(a[i:])
		aLo := av.And(mask30Vec)
		aHi := av.ShiftAllRight(30)
		p0 := aLo.Mul(mLoVec)
		var mid, p3 archsimd.Uint64x8
		if mHi == 0 {
			mid = aHi.Mul(mLoVec)
		} else {
			mid = aLo.Mul(mHiVec).Add(aHi.Mul(mLoVec))
			p3 = aHi.Mul(mHiVec)
		}
		lo0 := p0.Add(mid.And(mask30Vec).ShiftAllLeft(30))
		lo60 := lo0.And(mask60Vec)
		hi60 := p3.Add(mid.ShiftAllRight(30)).Add(lo0.ShiftAllRight(60))
		prodLo := lo60.Or(hi60.ShiftAllLeft(60))
		prodHi := hi60.ShiftAllRight(4)

		var loArr, hiArr [8]uint64
		prodLo.StoreArray(&loArr)
		prodHi.StoreArray(&hiArr)
		var outArr [8]uint64
		for k := range 8 {
			lo, c := bits.Add64(loArr[k], carry, 0)
			hi := hiArr[k] + c
			carry, outArr[k] = divBase18Scalar(hi, lo)
		}
		archsimd.LoadUint64x8Array(&outArr).Store(dst[i:])
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	return limbMulSmallBase18CarryScalar(dst[i:n], a[i:n], m, carry)
}

// LimbMulSmallBase18AVX2 multiplies base-10^18 limbs by m < 10^18 using 4-wide
// AVX2 VPMULUDQ (Uint32x8.MulWidenEven) split 30-bit partial products.
// Caller must ensure HasAVX2() is true.
func LimbMulSmallBase18AVX2(dst, a []uint64, m uint64) uint64 {
	n := min(len(dst), len(a))
	if n < 4 || m == 0 {
		return LimbMulSmallBase18Scalar(dst, a, m)
	}
	const mask30 = (uint64(1) << 30) - 1
	const mask60 = (uint64(1) << 60) - 1
	mask30Vec := archsimd.BroadcastUint64x4(mask30)
	mask60Vec := archsimd.BroadcastUint64x4(mask60)
	mLoVec := archsimd.BroadcastUint64x4(m & mask30).AsUint32x8()
	mHi := m >> 30
	mHiVec := archsimd.BroadcastUint64x4(mHi).AsUint32x8()

	var carry uint64
	i := 0
	for i+4 <= n {
		av := archsimd.LoadUint64x4(a[i:])
		aLo := av.And(mask30Vec).AsUint32x8()
		aHi := av.ShiftAllRight(30).AsUint32x8()
		p0 := aLo.MulWidenEven(mLoVec)
		var mid, p3 archsimd.Uint64x4
		if mHi == 0 {
			mid = aHi.MulWidenEven(mLoVec)
		} else {
			mid = aLo.MulWidenEven(mHiVec).Add(aHi.MulWidenEven(mLoVec))
			p3 = aHi.MulWidenEven(mHiVec)
		}
		lo0 := p0.Add(mid.And(mask30Vec).ShiftAllLeft(30))
		lo60 := lo0.And(mask60Vec)
		hi60 := p3.Add(mid.ShiftAllRight(30)).Add(lo0.ShiftAllRight(60))
		prodLo := lo60.Or(hi60.ShiftAllLeft(60))
		prodHi := hi60.ShiftAllRight(4)

		var loArr, hiArr [4]uint64
		prodLo.StoreArray(&loArr)
		prodHi.StoreArray(&hiArr)
		var outArr [4]uint64
		for k := range 4 {
			lo, c := bits.Add64(loArr[k], carry, 0)
			hi := hiArr[k] + c
			carry, outArr[k] = divBase18Scalar(hi, lo)
		}
		archsimd.LoadUint64x4Array(&outArr).Store(dst[i:])
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	return limbMulSmallBase18CarryScalar(dst[i:n], a[i:n], m, carry)
}

// LimbMulSmallBase18AVX multiplies base-10^18 limbs by m < 10^18 using strictly
// 128-bit AVX VPMULUDQ (Uint32x4.MulWidenEven, 2 limbs/iter).
// Caller must ensure HasAVX() is true.
func LimbMulSmallBase18AVX(dst, a []uint64, m uint64) uint64 {
	n := min(len(dst), len(a))
	if n < 2 || m == 0 {
		return LimbMulSmallBase18Scalar(dst, a, m)
	}
	const mask30 = (uint64(1) << 30) - 1
	const mask60 = (uint64(1) << 60) - 1
	mask30Arr := [2]uint64{mask30, mask30}
	mask60Arr := [2]uint64{mask60, mask60}
	mLoArr := [2]uint64{m & mask30, m & mask30}
	mHi := m >> 30
	mHiArr := [2]uint64{mHi, mHi}
	mask30Vec := archsimd.LoadUint64x2Array(&mask30Arr)
	mask60Vec := archsimd.LoadUint64x2Array(&mask60Arr)
	mLoVec := archsimd.LoadUint64x2Array(&mLoArr).AsUint32x4()
	mHiVec := archsimd.LoadUint64x2Array(&mHiArr).AsUint32x4()

	var carry uint64
	i := 0
	for i+2 <= n {
		av := archsimd.LoadUint64x2(a[i:])
		aLo := av.And(mask30Vec).AsUint32x4()
		aHi := av.ShiftAllRight(30).AsUint32x4()
		p0 := aLo.MulWidenEven(mLoVec)
		var mid, p3 archsimd.Uint64x2
		if mHi == 0 {
			mid = aHi.MulWidenEven(mLoVec)
		} else {
			mid = aLo.MulWidenEven(mHiVec).Add(aHi.MulWidenEven(mLoVec))
			p3 = aHi.MulWidenEven(mHiVec)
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

// LimbMulAddBase9AVX512 computes acc[i] += uint64(a[i]) * uint64(m) using AVX-512
// (8 MACs/iter). Caller must ensure HasAVX512() is true.
func LimbMulAddBase9AVX512(acc []uint64, a []uint32, m uint32) {
	n := min(len(acc), len(a))
	if m == 0 || n == 0 {
		return
	}
	mVec := archsimd.BroadcastUint64x8(uint64(m))
	i := 0
	for i+8 <= n {
		av := archsimd.LoadUint32x8(a[i:]).ExtendToUint64()
		cur := archsimd.LoadUint64x8(acc[i:])
		cur.Add(av.Mul(mVec)).Store(acc[i:])
		i += 8
	}
	archsimd.ClearAVXUpperBits()
	LimbMulAddBase9Scalar(acc[i:n], a[i:n], m)
}

// LimbMulAddBase9AVX2 computes acc[i] += uint64(a[i]) * uint64(m) using 4-wide
// AVX2 VPMULUDQ (Uint32x8.MulWidenEven, 2x unrolled = 8 MACs/iter).
// Caller must ensure HasAVX2() is true.
func LimbMulAddBase9AVX2(acc []uint64, a []uint32, m uint32) {
	n := min(len(acc), len(a))
	if m == 0 || n == 0 {
		return
	}
	mVec := archsimd.BroadcastUint64x4(uint64(m)).AsUint32x8()
	i := 0
	for i+8 <= n {
		ac := a[i : i+8 : i+8]
		cc := acc[i : i+8 : i+8]
		p0 := archsimd.LoadUint32x4(ac).ExtendToUint64().AsUint32x8().MulWidenEven(mVec)
		p1 := archsimd.LoadUint32x4(ac[4:]).ExtendToUint64().AsUint32x8().MulWidenEven(mVec)
		archsimd.LoadUint64x4(cc).Add(p0).Store(cc)
		archsimd.LoadUint64x4(cc[4:]).Add(p1).Store(cc[4:])
		i += 8
	}
	for i+4 <= n {
		p := archsimd.LoadUint32x4(a[i:]).ExtendToUint64().AsUint32x8().MulWidenEven(mVec)
		archsimd.LoadUint64x4(acc[i:]).Add(p).Store(acc[i:])
		i += 4
	}
	archsimd.ClearAVXUpperBits()
	LimbMulAddBase9Scalar(acc[i:n], a[i:n], m)
}

// LimbMulAddBase9AVX computes acc[i] += uint64(a[i]) * uint64(m) using strictly
// 128-bit AVX VPMULUDQ (Uint32x4.MulWidenEven, 4 MACs/iter).
// Caller must ensure HasAVX() is true.
func LimbMulAddBase9AVX(acc []uint64, a []uint32, m uint32) {
	n := min(len(acc), len(a))
	if m == 0 || n == 0 {
		return
	}
	mArr := [2]uint64{uint64(m), uint64(m)}
	mVec := archsimd.LoadUint64x2Array(&mArr).AsUint32x4()
	i := 0
	for i+4 <= n {
		av := archsimd.LoadUint32x4(a[i:])
		p0 := av.ExtendLo2ToUint64().AsUint32x4().MulWidenEven(mVec)
		p1 := av.PermuteScalars(2, 3, 2, 3).ExtendLo2ToUint64().AsUint32x4().MulWidenEven(mVec)
		archsimd.LoadUint64x2(acc[i:]).Add(p0).Store(acc[i:])
		archsimd.LoadUint64x2(acc[i+2:]).Add(p1).Store(acc[i+2:])
		i += 4
	}
	LimbMulAddBase9Scalar(acc[i:n], a[i:n], m)
}
