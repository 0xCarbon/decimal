// SPDX-License-Identifier: Apache-2.0

//go:build !goexperiment.simd || (!amd64 && !arm64)

package simd

// ActiveTier reports the active execution tier ("scalar") when GOEXPERIMENT=simd
// is disabled or when compiling for targets without dedicated archsimd kernels.
func ActiveTier() string { return "scalar" }

// SumDec64Pairs sums interleaved [mag, meta] Dec64 pairs when all share the
// same low-32-bit exponent, returning exact 128-bit magnitude, sign, and sameScale.
func SumDec64Pairs(pairs []uint64) (magLo, magHi uint64, neg bool, sameScale bool) {
	return SumDec64PairsScalar(pairs)
}

// SumDec64PairsMixed sums interleaved [mag, meta] Dec64 pairs whose exponents
// lie within a small window (maxExp - minExp <= 7).
func SumDec64PairsMixed(pairs []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	return SumDec64PairsMixedScalar(pairs)
}

// SumDecimalQuads sums interleaved 4-word Decimal quads [slow, lo, hi, meta]
// when all are inline 1-word and share the same low-32-bit exponent.
func SumDecimalQuads(quads []uint64) (magLo, magHi uint64, neg bool, ok bool) {
	return SumDecimalQuadsScalar(quads)
}

// SumDecimalQuadsMixed sums interleaved 4-word Decimal quads [slow, lo, hi, meta]
// when all are inline 1-word and exponents lie within a small window (maxExp - minExp <= 7).
func SumDecimalQuadsMixed(quads []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	return SumDecimalQuadsMixedScalar(quads)
}

// AddDec64Pairs computes a prefix of pairwise same-scale overflow-free Dec64 sums.
func AddDec64Pairs(dst, a, b []uint64) int {
	return AddDec64PairsScalar(dst, a, b)
}

// SubDec64Pairs computes a prefix of pairwise same-scale overflow-free Dec64 differences.
func SubDec64Pairs(dst, a, b []uint64) int {
	return SubDec64PairsScalar(dst, a, b)
}

// CmpDec64Pairs compares a prefix of pairwise same-scale Dec64 pairs into dst (-1/0/+1).
func CmpDec64Pairs(dst []int8, a, b []uint64) int {
	return CmpDec64PairsScalar(dst, a, b)
}

// SumInt64 returns the exact sum of xs if it fits in int64, or (0, false) on overflow.
func SumInt64(xs []int64) (sum int64, ok bool) {
	return SumInt64Scalar(xs)
}

// AddSliceInt64 computes elementwise dst[i] = a[i] + b[i], returning false on overflow.
func AddSliceInt64(dst, a, b []int64) bool {
	return AddSliceInt64Scalar(dst, a, b)
}

// SubSliceInt64 computes elementwise dst[i] = a[i] - b[i], returning false on overflow.
func SubSliceInt64(dst, a, b []int64) bool {
	return SubSliceInt64Scalar(dst, a, b)
}

// CmpSliceInt64 writes elementwise cmp(a[i], b[i]) (-1, 0, +1) into dst.
func CmpSliceInt64(dst []int8, a, b []int64) {
	CmpSliceInt64Scalar(dst, a, b)
}

// ScaleAccumUint32 returns the exact 128-bit unsigned dot product of coeffs and scales.
func ScaleAccumUint32(coeffs, scales []uint32) (hi, lo uint64) {
	return ScaleAccumUint32Scalar(coeffs, scales)
}

// ScaleUint32ToUint64 computes elementwise dst[i] = uint64(coeffs[i]) * uint64(scales[i]).
func ScaleUint32ToUint64(dst []uint64, coeffs, scales []uint32) {
	ScaleUint32ToUint64Scalar(dst, coeffs, scales)
}

// LimbAddBase18 computes dst[i] = (a[i] + b[i] + carry) mod 10^18, returning carry out.
func LimbAddBase18(dst, a, b []uint64) uint64 {
	return LimbAddBase18Scalar(dst, a, b)
}

// LimbSubBase18 computes dst[i] = (a[i] - b[i] - borrow) mod 10^18, returning borrow out.
func LimbSubBase18(dst, a, b []uint64) uint64 {
	return LimbSubBase18Scalar(dst, a, b)
}

// LimbCmpBase18 compares unsigned little-endian base-10^18 limb slices (-1, 0, +1).
func LimbCmpBase18(a, b []uint64) int {
	return LimbCmpBase18Scalar(a, b)
}

// LimbMulSmallBase18 computes dst[i] = (a[i]*m + carry) mod 10^18, returning carry out.
func LimbMulSmallBase18(dst, a []uint64, m uint64) uint64 {
	return LimbMulSmallBase18Scalar(dst, a, m)
}

// LimbMulAddBase9 computes acc[i] += uint64(a[i]) * uint64(m) with deferred carry.
func LimbMulAddBase9(acc []uint64, a []uint32, m uint32) {
	LimbMulAddBase9Scalar(acc, a, m)
}
