// SPDX-License-Identifier: Apache-2.0

package simd

import "math/bits"

const (
	// LimbBase18 is the decimal radix 10^18 used by core/limbs uint64 limbs.
	LimbBase18 uint64 = 1_000_000_000_000_000_000

	decSignBit        uint64 = 1 << 63
	decExpMask        uint64 = 0xFFFF_FFFF
	decSafeMag        uint64 = 0xF000_0000_0000_0000 // top 4 bits; zero => mag < 2^60 (safe for <= 8 adds)
	decSafeMag57      uint64 = 0xFE00_0000_0000_0000 // top 7 bits; zero => mag < 2^57 (safe for <= 64 adds)
	decMixedSafeMag32 uint64 = 0xFFFF_FFFF_0000_0000 // top 32 bits; zero => mag < 2^32 (mag*10^7 < 2^56, safe for <= 64 adds)
	decMixedSafeMag33 uint64 = 0xFFFF_FFFE_0000_0000 // top 31 bits; zero => mag < 2^33 (mag*10^7 < 2^57, safe for <= 64 adds)
	decAddHi2         uint64 = 0xC000_0000_0000_0000 // top 2 bits; zero => mag < 2^62
	mixedMaxSpan      int64  = 7                     // max exponent span (maxExp - minExp) for small-delta mixed-scale SIMD
	limb18Shift              = 4
	limb18Norm        uint64 = LimbBase18 << limb18Shift
	limb18Recip       uint64 = 0x2725dd1d243aba0e
)

// divBase18Scalar divides the 128-bit integer hi*2^64 + lo by 10^18 (requires
// hi < 10^18), returning exact quotient q and remainder r < 10^18.
func divBase18Scalar(hi, lo uint64) (q, r uint64) {
	x1 := hi<<limb18Shift | lo>>(64-limb18Shift)
	x0 := lo << limb18Shift
	t1, t0 := bits.Mul64(limb18Recip, x1)
	_, c := bits.Add64(t0, x0, 0)
	q, _ = bits.Add64(t1, x1, c)
	dq1, dq0 := bits.Mul64(limb18Norm, q)
	var borrow uint64
	r, borrow = bits.Sub64(x0, dq0, 0)
	if x1 != dq1+borrow {
		q++
		r -= limb18Norm
	}
	if r >= limb18Norm {
		q++
		r -= limb18Norm
	}
	return q, r >> limb18Shift
}

// addSigned128 adds signed int64 x into signed 128-bit accumulator (lo, hi).
func addSigned128(lo uint64, hi int64, x int64) (uint64, int64) {
	var c uint64
	lo, c = bits.Add64(lo, uint64(x), 0)
	hi += (x >> 63) + int64(c)
	return lo, hi
}

// finishSigned128 converts signed 128-bit (lo, hi) to canonical unsigned
// magnitude (magLo, magHi) and sign flag (zero is always unsigned).
func finishSigned128(lo uint64, hi int64) (magLo, magHi uint64, neg bool) {
	if hi < 0 {
		var b uint64
		magLo, b = bits.Sub64(0, lo, 0)
		magHi = uint64(-hi) - b
		return magLo, magHi, true
	}
	return lo, uint64(hi), false
}

// pow10Mixed returns 10^(k&7) for small mixed-scale exponent deltas 0..7.
func pow10Mixed(k uint32) uint64 {
	pow10 := [8]uint64{1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000}
	return pow10[k&7]
}

// addSigned128Prod adds (when neg=false) or subtracts (when neg=true) the
// unsigned product (pLo, pHi) with pHi < 2^62 into signed 128-bit (lo, hi),
// returning ok=false on signed 128-bit overflow.
func addSigned128Prod(lo uint64, hi int64, pLo, pHi uint64, neg bool) (uint64, int64, bool) {
	if neg {
		var b uint64
		lo, b = bits.Sub64(lo, pLo, 0)
		d := pHi + b
		newHi := hi - int64(d)
		if newHi > hi {
			return 0, 0, false
		}
		return lo, newHi, true
	}
	var c uint64
	lo, c = bits.Add64(lo, pLo, 0)
	d := pHi + c
	newHi := hi + int64(d)
	if newHi < hi {
		return 0, 0, false
	}
	return lo, newHi, true
}

// mulSigned128 multiplies signed 128-bit (lo, hi) by unsigned m (1 <= m <= 10^7),
// returning ok=false if the exact product overflows signed 128-bit.
func mulSigned128(lo uint64, hi int64, m uint64) (uint64, int64, bool) {
	if lo == 0 && hi == 0 || m == 1 {
		return lo, hi, true
	}
	if hi >= 0 {
		h0, l0 := bits.Mul64(lo, m)
		h1, l1 := bits.Mul64(uint64(hi), m)
		if h1 != 0 {
			return 0, 0, false
		}
		resHi, c := bits.Add64(l1, h0, 0)
		if c != 0 || resHi >= decSignBit {
			return 0, 0, false
		}
		return l0, int64(resHi), true
	}
	magLo, b := bits.Sub64(0, lo, 0)
	magHi := uint64(0) - uint64(hi) - b
	h0, l0 := bits.Mul64(magLo, m)
	h1, l1 := bits.Mul64(magHi, m)
	if h1 != 0 {
		return 0, 0, false
	}
	resHi, c := bits.Add64(l1, h0, 0)
	if c != 0 || resHi > decSignBit || (resHi == decSignBit && l0 != 0) {
		return 0, 0, false
	}
	outLo, ob := bits.Sub64(0, l0, 0)
	outHi := int64(uint64(0) - resHi - ob)
	return outLo, outHi, true
}

// sumDec64PairsBlockScalar accumulates interleaved [mag, meta] pairs into
// signed 128-bit (lo, hi), returning sameScale=false on the first exponent
// mismatch against exp0.
func sumDec64PairsBlockScalar(pairs []uint64, exp0 uint32, lo uint64, hi int64) (uint64, int64, bool) {
	n := len(pairs) &^ 1
	for i := 0; i < n; i += 2 {
		mag := pairs[i]
		meta := pairs[i+1]
		if uint32(meta) != exp0 {
			return 0, 0, false
		}
		if mag == 0 {
			continue
		}
		if meta&decSignBit != 0 {
			var b uint64
			lo, b = bits.Sub64(lo, mag, 0)
			hi -= int64(b)
		} else {
			var c uint64
			lo, c = bits.Add64(lo, mag, 0)
			hi += int64(c)
		}
	}
	return lo, hi, true
}

// SumDec64PairsScalar is the scalar reference implementation of SumDec64Pairs.
// pairs holds n interleaved [mag, meta] uint64 pairs (len >= 2*n; odd trailing
// element if any is ignored). It returns sameScale=true iff all pairs share
// the same low-32-bit exponent, along with the exact 128-bit magnitude and sign.
func SumDec64PairsScalar(pairs []uint64) (magLo, magHi uint64, neg bool, sameScale bool) {
	n := len(pairs) &^ 1
	if n == 0 {
		return 0, 0, false, true
	}
	exp0 := uint32(pairs[1])
	lo, hi, ok := sumDec64PairsBlockScalar(pairs[:n], exp0, 0, 0)
	if !ok {
		return 0, 0, false, false
	}
	magLo, magHi, neg = finishSigned128(lo, hi)
	return magLo, magHi, neg, true
}

// sumDecimalQuadsBlockScalar accumulates interleaved [slow, lo, hi, meta]
// quads into signed 128-bit (accLo, accHi), returning ok=false if any element
// has slow != 0, hi != 0, or exponent != exp0.
func sumDecimalQuadsBlockScalar(quads []uint64, exp0 uint32, accLo uint64, accHi int64) (uint64, int64, bool) {
	n := len(quads) &^ 3
	for i := 0; i < n; i += 4 {
		if quads[i]|quads[i+2] != 0 || uint32(quads[i+3]) != exp0 {
			return 0, 0, false
		}
		mag := quads[i+1]
		if mag == 0 {
			continue
		}
		if quads[i+3]&decSignBit != 0 {
			var b uint64
			accLo, b = bits.Sub64(accLo, mag, 0)
			accHi -= int64(b)
		} else {
			var c uint64
			accLo, c = bits.Add64(accLo, mag, 0)
			accHi += int64(c)
		}
	}
	return accLo, accHi, true
}

// SumDecimalQuadsScalar is the scalar reference implementation of SumDecimalQuads.
// quads holds n interleaved 4-word Decimal values [slow, lo, hi, meta] (len >= 4*n).
// It returns ok=true iff every element is inline 1-word (slow==0 && hi==0) and
// shares the same low-32-bit exponent, along with the exact 128-bit magnitude and sign.
func SumDecimalQuadsScalar(quads []uint64) (magLo, magHi uint64, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n == 0 {
		return 0, 0, false, true
	}
	exp0 := uint32(quads[3])
	accLo, accHi, valid := sumDecimalQuadsBlockScalar(quads[:n], exp0, 0, 0)
	if !valid {
		return 0, 0, false, false
	}
	magLo, magHi, neg = finishSigned128(accLo, accHi)
	return magLo, magHi, neg, true
}

// sumDec64PairsMixedBlockScalar accumulates interleaved [mag, meta] pairs into
// signed 128-bit (accLo, accHi) at running exponent baseExp, updating baseExp
// and maxExp as needed. It returns ok=false if maxExp - baseExp > mixedMaxSpan
// or on signed 128-bit overflow.
func sumDec64PairsMixedBlockScalar(
	pairs []uint64,
	baseExp, maxExp int32,
	accLo uint64, accHi int64,
) (uint64, int64, int32, int32, bool) {
	n := len(pairs) &^ 1
	pow10 := [8]uint64{1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000}
	for i := 0; i < n; i += 2 {
		meta := pairs[i+1]
		e := int32(meta)
		if e < baseExp {
			if int64(maxExp)-int64(e) > mixedMaxSpan {
				return 0, 0, 0, 0, false
			}
			var ok bool
			accLo, accHi, ok = mulSigned128(accLo, accHi, pow10[uint32(baseExp-e)&7])
			if !ok {
				return 0, 0, 0, 0, false
			}
			baseExp = e
		} else if e > maxExp {
			if int64(e)-int64(baseExp) > mixedMaxSpan {
				return 0, 0, 0, 0, false
			}
			maxExp = e
		}
		mag := pairs[i]
		if mag == 0 {
			continue
		}
		pHi, pLo := bits.Mul64(mag, pow10[uint32(e-baseExp)&7])
		var ok bool
		accLo, accHi, ok = addSigned128Prod(accLo, accHi, pLo, pHi, meta&decSignBit != 0)
		if !ok {
			return 0, 0, 0, 0, false
		}
	}
	return accLo, accHi, baseExp, maxExp, true
}

// SumDec64PairsMixedScalar is the scalar reference implementation of
// SumDec64PairsMixed. pairs holds n interleaved [mag, meta] uint64 pairs
// (len >= 2*n). It returns ok=true iff all exponents lie within mixedMaxSpan
// (maxExp - minExp <= 7) and the exact sum fits in signed 128-bit, returning
// canonical unsigned 128-bit magnitude, minimum exponent, and sign.
func SumDec64PairsMixedScalar(pairs []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	n := len(pairs) &^ 1
	if n == 0 {
		return 0, 0, 0, false, true
	}
	exp0 := int32(pairs[1])
	accLo, accHi, baseExp, _, valid := sumDec64PairsMixedBlockScalar(pairs[:n], exp0, exp0, 0, 0)
	if !valid {
		return 0, 0, 0, false, false
	}
	magLo, magHi, neg = finishSigned128(accLo, accHi)
	return magLo, magHi, baseExp, neg, true
}

// sumDecimalQuadsMixedBlockScalar accumulates interleaved [slow, lo, hi, meta]
// quads into signed 128-bit (accLo, accHi) at running exponent baseExp,
// updating baseExp and maxExp as needed. It returns ok=false if any element has
// slow != 0 or hi != 0, if maxExp - baseExp > mixedMaxSpan, or on signed 128-bit
// overflow.
func sumDecimalQuadsMixedBlockScalar(
	quads []uint64,
	baseExp, maxExp int32,
	accLo uint64, accHi int64,
) (uint64, int64, int32, int32, bool) {
	n := len(quads) &^ 3
	pow10 := [8]uint64{1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000}
	for i := 0; i < n; i += 4 {
		if quads[i]|quads[i+2] != 0 {
			return 0, 0, 0, 0, false
		}
		meta := quads[i+3]
		e := int32(meta)
		if e < baseExp {
			if int64(maxExp)-int64(e) > mixedMaxSpan {
				return 0, 0, 0, 0, false
			}
			var ok bool
			accLo, accHi, ok = mulSigned128(accLo, accHi, pow10[uint32(baseExp-e)&7])
			if !ok {
				return 0, 0, 0, 0, false
			}
			baseExp = e
		} else if e > maxExp {
			if int64(e)-int64(baseExp) > mixedMaxSpan {
				return 0, 0, 0, 0, false
			}
			maxExp = e
		}
		mag := quads[i+1]
		if mag == 0 {
			continue
		}
		pHi, pLo := bits.Mul64(mag, pow10[uint32(e-baseExp)&7])
		var ok bool
		accLo, accHi, ok = addSigned128Prod(accLo, accHi, pLo, pHi, meta&decSignBit != 0)
		if !ok {
			return 0, 0, 0, 0, false
		}
	}
	return accLo, accHi, baseExp, maxExp, true
}

// SumDecimalQuadsMixedScalar is the scalar reference implementation of
// SumDecimalQuadsMixed. quads holds n interleaved 4-word Decimal values
// [slow, lo, hi, meta] (len >= 4*n). It returns ok=true iff every element is
// inline 1-word (slow==0 && hi==0), all exponents lie within mixedMaxSpan
// (maxExp - minExp <= 7), and the exact sum fits in signed 128-bit.
func SumDecimalQuadsMixedScalar(quads []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool) {
	n := len(quads) &^ 3
	if n == 0 {
		return 0, 0, 0, false, true
	}
	exp0 := int32(quads[3])
	accLo, accHi, baseExp, _, valid := sumDecimalQuadsMixedBlockScalar(quads[:n], exp0, exp0, 0, 0)
	if !valid {
		return 0, 0, 0, false, false
	}
	magLo, magHi, neg = finishSigned128(accLo, accHi)
	return magLo, magHi, baseExp, neg, true
}

// AddDec64PairsScalar is the scalar reference implementation of AddDec64Pairs.
// It processes the longest prefix of pairs where a[i] and b[i] share the same
// low-32-bit exponent and both magnitudes are < 2^62 (guaranteed overflow-free),
// returning the count of Dec64 elements written to dst.
func AddDec64PairsScalar(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	for i := range n {
		j := 2 * i
		aMag, aMeta := a[j], a[j+1]
		bMag, bMeta := b[j], b[j+1]
		if uint32(aMeta) != uint32(bMeta) || (aMag|bMag)&decAddHi2 != 0 {
			return i
		}
		aSigned := int64(aMag)
		if aMeta&decSignBit != 0 {
			aSigned = -aSigned
		}
		bSigned := int64(bMag)
		if bMeta&decSignBit != 0 {
			bSigned = -bSigned
		}
		sum := aSigned + bSigned
		exp := uint64(uint32(aMeta))
		if sum < 0 {
			dst[j] = uint64(-sum)
			dst[j+1] = exp | decSignBit
		} else {
			dst[j] = uint64(sum)
			dst[j+1] = exp
		}
	}
	return n
}

// SubDec64PairsScalar is the scalar reference implementation of SubDec64Pairs.
// It processes the longest prefix of pairs where a[i] and b[i] share the same
// low-32-bit exponent and both magnitudes are < 2^62 (guaranteed overflow-free),
// returning the count of Dec64 elements written to dst.
func SubDec64PairsScalar(dst, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))) / 2
	for i := range n {
		j := 2 * i
		aMag, aMeta := a[j], a[j+1]
		bMag, bMeta := b[j], b[j+1]
		if uint32(aMeta) != uint32(bMeta) || (aMag|bMag)&decAddHi2 != 0 {
			return i
		}
		aSigned := int64(aMag)
		if aMeta&decSignBit != 0 {
			aSigned = -aSigned
		}
		bSigned := int64(bMag)
		if bMeta&decSignBit != 0 {
			bSigned = -bSigned
		}
		diff := aSigned - bSigned
		exp := uint64(uint32(aMeta))
		if diff < 0 {
			dst[j] = uint64(-diff)
			dst[j+1] = exp | decSignBit
		} else {
			dst[j] = uint64(diff)
			dst[j+1] = exp
		}
	}
	return n
}

// CmpDec64PairsScalar is the scalar reference implementation of CmpDec64Pairs.
// It processes the longest prefix of pairs where a[i] and b[i] share the same
// low-32-bit exponent and both magnitudes are < 2^63, writing -1, 0, or +1 to
// dst[i] and returning the count of elements compared.
func CmpDec64PairsScalar(dst []int8, a, b []uint64) int {
	n := min(len(dst), min(len(a), len(b))/2)
	for i := range n {
		j := 2 * i
		aMag, aMeta := a[j], a[j+1]
		bMag, bMeta := b[j], b[j+1]
		if uint32(aMeta) != uint32(bMeta) || (aMag|bMag)&decSignBit != 0 {
			return i
		}
		aSigned := int64(aMag)
		if aMeta&decSignBit != 0 {
			aSigned = -aSigned
		}
		bSigned := int64(bMag)
		if bMeta&decSignBit != 0 {
			bSigned = -bSigned
		}
		switch {
		case aSigned < bSigned:
			dst[i] = -1
		case aSigned > bSigned:
			dst[i] = 1
		default:
			dst[i] = 0
		}
	}
	return n
}

// SumInt64Scalar is the scalar reference implementation of SumInt64.
// It computes the exact mathematical sum of xs and returns (sum, true) iff the
// exact sum fits in int64; otherwise it returns (0, false).
func SumInt64Scalar(xs []int64) (sum int64, ok bool) {
	var lo uint64
	var hi int64
	for _, x := range xs {
		lo, hi = addSigned128(lo, hi, x)
	}
	res := int64(lo)
	if hi != res>>63 {
		return 0, false
	}
	return res, true
}

// AddSliceInt64Scalar is the scalar reference implementation of AddSliceInt64.
// It computes dst[i] = a[i] + b[i] for i < min(len(dst), len(a), len(b)),
// stopping and returning false on the first signed 64-bit overflow.
func AddSliceInt64Scalar(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	for i := range n {
		av, bv := a[i], b[i]
		s := av + bv
		if ((av ^ s) & (bv ^ s)) < 0 {
			return false
		}
		dst[i] = s
	}
	return true
}

// SubSliceInt64Scalar is the scalar reference implementation of SubSliceInt64.
// It computes dst[i] = a[i] - b[i] for i < min(len(dst), len(a), len(b)),
// stopping and returning false on the first signed 64-bit overflow.
func SubSliceInt64Scalar(dst, a, b []int64) bool {
	n := min(len(dst), min(len(a), len(b)))
	for i := range n {
		av, bv := a[i], b[i]
		d := av - bv
		if ((av ^ bv) & (av ^ d)) < 0 {
			return false
		}
		dst[i] = d
	}
	return true
}

// CmpSliceInt64Scalar is the scalar reference implementation of CmpSliceInt64.
// It writes -1, 0, or +1 to dst[i] for i < min(len(dst), len(a), len(b)).
func CmpSliceInt64Scalar(dst []int8, a, b []int64) {
	n := min(len(dst), min(len(a), len(b)))
	for i := range n {
		av, bv := a[i], b[i]
		switch {
		case av < bv:
			dst[i] = -1
		case av > bv:
			dst[i] = 1
		default:
			dst[i] = 0
		}
	}
}

// ScaleAccumUint32Scalar is the scalar reference implementation of ScaleAccumUint32.
// It returns the exact unsigned 128-bit sum (hi, lo) of uint64(coeffs[i])*uint64(scales[i])
// for i < min(len(coeffs), len(scales)).
func ScaleAccumUint32Scalar(coeffs, scales []uint32) (hi, lo uint64) {
	n := min(len(coeffs), len(scales))
	for i := range n {
		p := uint64(coeffs[i]) * uint64(scales[i])
		var c uint64
		lo, c = bits.Add64(lo, p, 0)
		hi += c
	}
	return hi, lo
}

// ScaleUint32ToUint64Scalar is the scalar reference implementation of ScaleUint32ToUint64.
// It writes uint64(coeffs[i]) * uint64(scales[i]) into dst[i] for
// i < min(len(dst), len(coeffs), len(scales)).
func ScaleUint32ToUint64Scalar(dst []uint64, coeffs, scales []uint32) {
	n := min(len(dst), min(len(coeffs), len(scales)))
	for i := range n {
		dst[i] = uint64(coeffs[i]) * uint64(scales[i])
	}
}

// LimbAddBase18Scalar is the scalar reference implementation of LimbAddBase18.
// It computes dst[i] = (a[i] + b[i] + carry) mod 10^18 for i < min(len(dst), len(a), len(b)),
// assuming all input limbs are < 10^18, and returns the final carry (0 or 1).
func LimbAddBase18Scalar(dst, a, b []uint64) uint64 {
	return limbAddBase18CarryScalar(dst, a, b, 0)
}

func limbAddBase18CarryScalar(dst, a, b []uint64, carry uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	for i := range n {
		s := a[i] + b[i] + carry
		if s >= LimbBase18 {
			s -= LimbBase18
			carry = 1
		} else {
			carry = 0
		}
		dst[i] = s
	}
	return carry
}

// LimbSubBase18Scalar is the scalar reference implementation of LimbSubBase18.
// It computes dst[i] = (a[i] - b[i] - borrow) mod 10^18 for i < min(len(dst), len(a), len(b)),
// assuming all input limbs are < 10^18, and returns the final borrow (0 or 1).
func LimbSubBase18Scalar(dst, a, b []uint64) uint64 {
	return limbSubBase18BorrowScalar(dst, a, b, 0)
}

func limbSubBase18BorrowScalar(dst, a, b []uint64, borrow uint64) uint64 {
	n := min(len(dst), min(len(a), len(b)))
	for i := range n {
		av, bv := a[i], b[i]
		if av < bv+borrow {
			dst[i] = av + LimbBase18 - bv - borrow
			borrow = 1
		} else {
			dst[i] = av - bv - borrow
			borrow = 0
		}
	}
	return borrow
}

// LimbCmpBase18Scalar is the scalar reference implementation of LimbCmpBase18.
// It compares unsigned little-endian base-10^18 limb slices a and b (ignoring
// leading zero limbs) and returns -1, 0, or +1.
func LimbCmpBase18Scalar(a, b []uint64) int {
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

// LimbMulSmallBase18Scalar is the scalar reference implementation of LimbMulSmallBase18.
// It computes dst[i] = (a[i]*m + carry) mod 10^18 for i < min(len(dst), len(a)),
// assuming a[i] < 10^18 and m < 10^18, and returns the final carry out (< 10^18).
func LimbMulSmallBase18Scalar(dst, a []uint64, m uint64) uint64 {
	return limbMulSmallBase18CarryScalar(dst, a, m, 0)
}

func limbMulSmallBase18CarryScalar(dst, a []uint64, m, carry uint64) uint64 {
	n := min(len(dst), len(a))
	if m == 0 {
		if carry == 0 {
			clear(dst[:n])
			return 0
		}
		if n == 0 {
			return carry
		}
		dst[0] = carry
		clear(dst[1:n])
		return 0
	}
	for i := range n {
		hi, lo := bits.Mul64(a[i], m)
		var c uint64
		lo, c = bits.Add64(lo, carry, 0)
		hi += c
		carry, dst[i] = divBase18Scalar(hi, lo)
	}
	return carry
}

// LimbMulAddBase9Scalar is the scalar reference implementation of LimbMulAddBase9.
// It computes acc[i] += uint64(a[i]) * uint64(m) for i < min(len(acc), len(a))
// with deferred carry normalization.
func LimbMulAddBase9Scalar(acc []uint64, a []uint32, m uint32) {
	n := min(len(acc), len(a))
	m64 := uint64(m)
	for i := range n {
		acc[i] += uint64(a[i]) * m64
	}
}
