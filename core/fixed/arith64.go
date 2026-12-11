// SPDX-License-Identifier: Apache-2.0

package fixed

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/internal/simd"
	"github.com/0xCarbon/decimal/internal/unsafeutil"
)

// pow5Words holds 5^0 through 5^27 (largest power of 5 fitting in uint64).
var pow5Words = [28]uint64{
	1,
	5,
	25,
	125,
	625,
	3_125,
	15_625,
	78_125,
	390_625,
	1_953_125,
	9_765_625,
	48_828_125,
	244_140_625,
	1_220_703_125,
	6_103_515_625,
	30_517_578_125,
	152_587_890_625,
	762_939_453_125,
	3_814_697_265_625,
	19_073_486_328_125,
	95_367_431_640_625,
	476_837_158_203_125,
	2_384_185_791_015_625,
	11_920_928_955_078_125,
	59_604_644_775_390_625,
	298_023_223_876_953_125,
	1_490_116_119_384_765_625,
	7_450_580_596_923_828_125,
}

// Modular inverses of 5^k modulo 2^64 for branch-minimal exact factor-5 stripping.
const (
	inv5Pow1  = uint64(0xcccccccccccccccd)
	inv5Pow2  = uint64(0x8f5c28f5c28f5c29)
	inv5Pow4  = uint64(0xd288ce703afb7e91)
	inv5Pow8  = uint64(0xc767074b22e90e21)
	inv5Pow16 = uint64(0xe4a4d1417cd9a041)
)

// stripFactors5Word divides out up to limit factors of 5 from x (x > 0).
func stripFactors5Word(x uint64, limit int) (uint64, int) {
	if x == 0 || limit <= 0 {
		return x, 0
	}
	count := 0
	if limit >= 16 {
		if q := x * inv5Pow16; q <= math.MaxUint64/152_587_890_625 {
			x, limit, count = q, limit-16, count+16
		}
	}
	if limit >= 8 {
		if q := x * inv5Pow8; q <= math.MaxUint64/390_625 {
			x, limit, count = q, limit-8, count+8
		}
	}
	if limit >= 4 {
		if q := x * inv5Pow4; q <= math.MaxUint64/625 {
			x, limit, count = q, limit-4, count+4
		}
	}
	if limit >= 2 {
		if q := x * inv5Pow2; q <= math.MaxUint64/25 {
			x, limit, count = q, limit-2, count+2
		}
	}
	if limit >= 1 {
		if q := x * inv5Pow1; q <= math.MaxUint64/5 {
			x, count = q, count+1
		}
	}
	return x, count
}

// halfClassDiv64 classifies rem / d against 1/2 for 0 <= rem < d (d > 0)
// without overflow even when d > 2^63.
func halfClassDiv64(rem, d uint64) arith.HalfClass {
	if rem == 0 {
		return arith.HalfExact
	}
	diff := d - rem
	if rem < diff {
		return arith.HalfBelow
	}
	if rem == diff {
		return arith.HalfEqual
	}
	return arith.HalfAbove
}

// Add returns the exact sum d + other at exponent min(d.Exponent(), other.Exponent()).
// It returns ErrOverflow if the exact coefficient exceeds uint64.
func (d Dec64) Add(other Dec64) (Dec64, error) {
	if d.meta == other.meta {
		sum, carry := bits.Add64(d.mag, other.mag, 0)
		if carry != 0 {
			return Dec64{}, ErrOverflow
		}
		if sum == 0 {
			return Dec64{meta: uint64(uint32(d.meta))}, nil
		}
		return Dec64{mag: sum, meta: d.meta}, nil
	}
	if uint32(d.meta) == uint32(other.meta) {
		// Same exponent, opposite signs (or one is zero).
		if d.mag == other.mag {
			return Dec64{meta: uint64(uint32(d.meta))}, nil
		}
		if d.mag > other.mag {
			return Dec64{mag: d.mag - other.mag, meta: d.meta}, nil
		}
		return Dec64{mag: other.mag - d.mag, meta: other.meta}, nil
	}
	return addDec64Scaled(d, other)
}

func addDec64Scaled(a, b Dec64) (Dec64, error) {
	ea, eb := a.Exponent(), b.Exponent()
	if ea < eb {
		a, b = b, a
		ea, eb = eb, ea
	}
	// Now ea > eb; target cohort exponent is eb.
	if a.mag == 0 {
		return b, nil
	}
	diff := int64(ea) - int64(eb)
	if diff > arith.MaxPow10Word {
		// Since a.mag >= 1 and 10^20 - MaxUint64 > MaxUint64, exact sum always overflows uint64.
		return Dec64{}, ErrOverflow
	}
	scaled := arith.Mul64x64(a.mag, arith.Pow10Word(int(diff)))
	if b.mag == 0 {
		if scaled.Hi != 0 {
			return Dec64{}, ErrOverflow
		}
		return FromParts64(scaled.Lo, eb, a.IsNegative()), nil
	}
	negA, negB := a.IsNegative(), b.IsNegative()
	if negA == negB {
		sum, carry := scaled.Add64(b.mag)
		if carry != 0 || sum.Hi != 0 {
			return Dec64{}, ErrOverflow
		}
		return FromParts64(sum.Lo, eb, negA), nil
	}
	b128 := arith.Uint128{Lo: b.mag}
	cmp := scaled.Cmp(b128)
	if cmp == 0 {
		return Dec64{meta: uint64(uint32(eb))}, nil
	}
	var mag arith.Uint128
	var neg bool
	if cmp > 0 {
		mag, _ = scaled.Sub(b128)
		neg = negA
	} else {
		mag, _ = b128.Sub(scaled)
		neg = negB
	}
	if mag.Hi != 0 {
		return Dec64{}, ErrOverflow
	}
	return FromParts64(mag.Lo, eb, neg), nil
}

// Sub returns the exact difference d - other at exponent min(d.Exponent(), other.Exponent()).
// It returns ErrOverflow if the exact coefficient exceeds uint64.
func (d Dec64) Sub(other Dec64) (Dec64, error) {
	return d.Add(other.Neg())
}

// Mul returns the exact product d * other at exponent d.Exponent() + other.Exponent().
// It returns ErrExponentRange if the sum of exponents leaves int32, or ErrOverflow
// if the exact coefficient exceeds uint64.
func (d Dec64) Mul(other Dec64) (Dec64, error) {
	exp := int64(d.Exponent()) + int64(other.Exponent())
	if exp < math.MinInt32 || exp > math.MaxInt32 {
		return Dec64{}, ErrExponentRange
	}
	if d.mag == 0 || other.mag == 0 {
		return Dec64{meta: uint64(uint32(int32(exp)))}, nil
	}
	hi, lo := bits.Mul64(d.mag, other.mag)
	if hi != 0 {
		return Dec64{}, ErrOverflow
	}
	neg := (d.meta^other.meta)&signBit != 0
	return Dec64{mag: lo, meta: makeMeta(int32(exp), neg)}, nil
}

// Quantize rounds d to targetExp under mode.
// It returns ErrInvalidOperation for an invalid mode, ErrOverflow when scaling
// up exceeds uint64, or ErrInexact when mode is arith.Exact and nonzero digits
// would be discarded.
func (d Dec64) Quantize(targetExp int32, mode arith.RoundingMode) (Dec64, error) {
	if !mode.Valid() {
		return Dec64{}, ErrInvalidOperation
	}
	curExp := d.Exponent()
	if curExp == targetExp {
		return d, nil
	}
	if d.mag == 0 {
		return Dec64{meta: uint64(uint32(targetExp))}, nil
	}
	neg := d.IsNegative()
	if targetExp < curExp {
		shift := int64(curExp) - int64(targetExp)
		if shift > arith.MaxPow10Word {
			return Dec64{}, ErrOverflow
		}
		hi, lo := bits.Mul64(d.mag, arith.Pow10Word(int(shift)))
		if hi != 0 {
			return Dec64{}, ErrOverflow
		}
		return FromParts64(lo, targetExp, neg), nil
	}
	shift := int64(targetExp) - int64(curExp)
	if shift > arith.MaxPow10Word {
		// d.mag < 2^64 < 5 * 10^19 = 0.5 * 10^20, so tail is strictly below half.
		if mode == arith.Exact {
			return Dec64{}, ErrInexact
		}
		if mode.RoundIncrement(neg, false, arith.HalfBelow) {
			return FromParts64(1, targetExp, neg), nil
		}
		return Dec64{meta: uint64(uint32(targetExp))}, nil
	}
	q, r := arith.DivPow10Word(d.mag, int(shift))
	half := arith.Pow10Word(int(shift)) >> 1
	hc := arith.HalfClassFromRemainder(r, half, false)
	if hc != arith.HalfExact && mode == arith.Exact {
		return Dec64{}, ErrInexact
	}
	if mode.RoundIncrement(neg, q&1 != 0, hc) {
		q++ // shift >= 1 implies q <= MaxUint64/10, so q++ cannot overflow.
	}
	return FromParts64(q, targetExp, neg), nil
}

// Round rounds d to places decimal places under mode (equivalent to
// Quantize(-places, mode)). places == math.MinInt32 returns ErrExponentRange.
func (d Dec64) Round(places int32, mode arith.RoundingMode) (Dec64, error) {
	if places == math.MinInt32 {
		return Dec64{}, ErrExponentRange
	}
	return d.Quantize(-places, mode)
}

// Div divides d by other, rounding the exact quotient once to targetExp under mode.
// Returns ErrInvalidOperation for an invalid mode, ErrDivisionUndefined for 0/0,
// ErrDivisionByZero for x/0, ErrInexact when mode is arith.Exact and the quotient
// at targetExp is not exact, or ErrOverflow when the rounded coefficient exceeds uint64.
func (d Dec64) Div(other Dec64, targetExp int32, mode arith.RoundingMode) (Dec64, error) {
	if !mode.Valid() {
		return Dec64{}, ErrInvalidOperation
	}
	if other.mag == 0 {
		if d.mag == 0 {
			return Dec64{}, ErrDivisionUndefined
		}
		return Dec64{}, ErrDivisionByZero
	}
	if d.mag == 0 {
		return Dec64{meta: uint64(uint32(targetExp))}, nil
	}
	neg := (d.meta^other.meta)&signBit != 0
	k := int64(d.Exponent()) - int64(other.Exponent()) - int64(targetExp)
	if k >= 0 {
		// floor((d.mag * 10^k) / other.mag) < 2^64 iff d.mag * 10^k < 2^64 * other.mag < 2^128.
		if k > arith.MaxPow10Uint128 {
			return Dec64{}, ErrOverflow
		}
		num, ok := (arith.Uint128{Lo: d.mag}).ScalePow10(int(k))
		if !ok || num.Hi >= other.mag {
			return Dec64{}, ErrOverflow
		}
		q, rem := bits.Div64(num.Hi, num.Lo, other.mag)
		hc := halfClassDiv64(rem, other.mag)
		if hc != arith.HalfExact && mode == arith.Exact {
			return Dec64{}, ErrInexact
		}
		if mode.RoundIncrement(neg, q&1 != 0, hc) {
			if q == math.MaxUint64 {
				return Dec64{}, ErrOverflow
			}
			q++
		}
		return FromParts64(q, targetExp, neg), nil
	}

	// k < 0: compute round(d.mag / (other.mag * 10^m), mode) where m = -k.
	m := -k
	if m > arith.MaxPow10Word {
		// other.mag * 10^20 >= 10^20 > 2 * MaxUint64 >= 2 * d.mag.
		if mode == arith.Exact {
			return Dec64{}, ErrInexact
		}
		if mode.RoundIncrement(neg, false, arith.HalfBelow) {
			return FromParts64(1, targetExp, neg), nil
		}
		return Dec64{meta: uint64(uint32(targetExp))}, nil
	}
	den := arith.Mul64x64(other.mag, arith.Pow10Word(int(m)))
	var q uint64
	var hc arith.HalfClass
	if den.Hi == 0 {
		q = d.mag / den.Lo
		rem := d.mag - q*den.Lo
		hc = halfClassDiv64(rem, den.Lo)
	} else {
		// d.mag < 2^64 <= den, so quotient is 0 and rem = d.mag.
		twiceRem := arith.Uint128{Lo: d.mag << 1, Hi: d.mag >> 63}
		switch cmp := twiceRem.Cmp(den); {
		case cmp < 0:
			hc = arith.HalfBelow
		case cmp == 0:
			hc = arith.HalfEqual
		default:
			hc = arith.HalfAbove
		}
	}
	if hc != arith.HalfExact && mode == arith.Exact {
		return Dec64{}, ErrInexact
	}
	if mode.RoundIncrement(neg, q&1 != 0, hc) {
		q++ // den >= 10 implies q < MaxUint64.
	}
	return FromParts64(q, targetExp, neg), nil
}

// DivExact returns the exact terminating quotient d / other at the ideal
// exponent d.Exponent() - other.Exponent(), or the largest exponent below it
// that holds the exact quotient. Returns ErrDivisionUndefined for 0/0,
// ErrDivisionByZero for x/0, ErrInexact for non-terminating quotients,
// ErrExponentRange if the result exponent leaves int32, or ErrOverflow if the
// exact coefficient exceeds uint64.
func (d Dec64) DivExact(other Dec64) (Dec64, error) {
	if other.mag == 0 {
		if d.mag == 0 {
			return Dec64{}, ErrDivisionUndefined
		}
		return Dec64{}, ErrDivisionByZero
	}
	ideal := int64(d.Exponent()) - int64(other.Exponent())
	if d.mag == 0 {
		if ideal < math.MinInt32 || ideal > math.MaxInt32 {
			return Dec64{}, ErrExponentRange
		}
		return Dec64{meta: uint64(uint32(int32(ideal)))}, nil
	}
	// Factor other.mag = 2^p2 * 5^p5 * oddCoprime10.
	p2 := bits.TrailingZeros64(other.mag)
	rem := other.mag >> uint(p2)
	rem, p5 := stripFactors5Word(rem, 27)
	q0 := d.mag
	if rem != 1 {
		if q0%rem != 0 {
			return Dec64{}, ErrInexact
		}
		q0 /= rem
	}
	// Cancel common factors of 2 and 5 between q0 and 2^p2 * 5^p5.
	if p2 > 0 {
		c2 := min(bits.TrailingZeros64(q0), p2)
		q0 >>= uint(c2)
		p2 -= c2
	}
	if p5 > 0 {
		var c5 int
		q0, c5 = stripFactors5Word(q0, p5)
		p5 -= c5
	}
	extra := max(p2, p5)
	targetExp := ideal - int64(extra)
	if targetExp < math.MinInt32 || targetExp > math.MaxInt32 {
		return Dec64{}, ErrExponentRange
	}
	if p2 > p5 {
		k5 := p2 - p5
		if k5 >= len(pow5Words) {
			return Dec64{}, ErrOverflow
		}
		hi, lo := bits.Mul64(q0, pow5Words[k5])
		if hi != 0 {
			return Dec64{}, ErrOverflow
		}
		q0 = lo
	} else if p5 > p2 {
		k2 := p5 - p2
		if bits.LeadingZeros64(q0) < k2 {
			return Dec64{}, ErrOverflow
		}
		q0 <<= uint(k2)
	}
	neg := (d.meta^other.meta)&signBit != 0
	return FromParts64(q0, int32(targetExp), neg), nil
}

// SumDec64 returns the exact sum of vals at the minimum exponent across vals,
// executing with zero heap allocations. Empty input returns 0E0. It returns
// ErrOverflow only when the true exact sum exceeds uint64 at the cohort exponent.
func SumDec64(vals []Dec64) (Dec64, error) {
	n := len(vals)
	if n == 0 {
		return Dec64{}, nil
	}
	if n == 1 {
		return vals[0], nil
	}
	// Same-scale and small-delta mixed-scale SIMD fast paths: reinterpret []Dec64
	// as interleaved [mag, meta] uint64 pairs without allocating (purego falls back cleanly).
	exp0 := vals[0].Exponent()
	if !unsafeutil.PureGo && n >= 4 {
		pairs := unsafeutil.Slice(&vals[0].mag, 2*n)
		if vals[1].Exponent() == exp0 && vals[2].Exponent() == exp0 && vals[3].Exponent() == exp0 {
			if magLo, magHi, neg, sameScale := simd.SumDec64Pairs(pairs); sameScale {
				if magHi != 0 {
					return Dec64{}, ErrOverflow
				}
				return FromParts64(magLo, exp0, neg), nil
			}
		}
		if magLo, magHi, minExp, neg, ok := simd.SumDec64PairsMixed(pairs); ok {
			if magHi != 0 {
				return Dec64{}, ErrOverflow
			}
			return FromParts64(magLo, minExp, neg), nil
		}
		return sumDec64Mixed(vals)
	}
	// Scalar / purego same-scale fast path (also handles n < 4).
	// Accumulate into unsigned 128-bit pos/neg totals, which cannot overflow
	// for any Go slice (len <= 2^63-1 => sum < 2^127 < 2^128).
	var pos, neg arith.Uint128
	sameScale := true
	for i := range n {
		v := vals[i]
		if v.Exponent() != exp0 {
			sameScale = false
			break
		}
		if v.mag == 0 {
			continue
		}
		if v.IsNegative() {
			neg, _ = neg.Add64(v.mag)
		} else {
			pos, _ = pos.Add64(v.mag)
		}
	}
	if sameScale {
		return finalizeSum64From128(pos, neg, exp0)
	}
	return sumDec64Mixed(vals)
}

func finalizeSum64From128(pos, neg arith.Uint128, exp int32) (Dec64, error) {
	cmp := pos.Cmp(neg)
	if cmp == 0 {
		return Dec64{meta: uint64(uint32(exp))}, nil
	}
	var mag arith.Uint128
	var isNeg bool
	if cmp > 0 {
		mag, _ = pos.Sub(neg)
	} else {
		mag, _ = neg.Sub(pos)
		isNeg = true
	}
	if mag.Hi != 0 {
		return Dec64{}, ErrOverflow
	}
	return FromParts64(mag.Lo, exp, isNeg), nil
}

func sumDec64Mixed(vals []Dec64) (Dec64, error) {
	minExp := vals[0].Exponent()
	hasNZ := false
	var maxNZExp int32
	for i := range len(vals) {
		v := vals[i]
		e := v.Exponent()
		if e < minExp {
			minExp = e
		}
		if v.mag != 0 {
			if !hasNZ || e > maxNZExp {
				maxNZExp = e
				hasNZ = true
			}
		}
	}
	if !hasNZ {
		return Dec64{meta: uint64(uint32(minExp))}, nil
	}
	spread := int64(maxNZExp) - int64(minExp)
	if spread <= arith.MaxPow10Word {
		// Every v.mag * 10^k fits in Uint128; summing into Uint256 never overflows.
		var pos, neg arith.Uint256
		for i := range len(vals) {
			v := vals[i]
			if v.mag == 0 {
				continue
			}
			k := int(int64(v.Exponent()) - int64(minExp))
			term := arith.Mul64x64(v.mag, arith.Pow10Word(k))
			if v.IsNegative() {
				addUint128To256(&neg, term)
			} else {
				addUint128To256(&pos, term)
			}
		}
		return finalizeSum64From256(pos, neg, minExp)
	}
	if spread <= arith.MaxPow10Uint128 {
		// Every v.mag * 10^k fits in Uint256; summing into uint320 never overflows.
		var pos, neg uint320
		for i := range len(vals) {
			v := vals[i]
			if v.mag == 0 {
				continue
			}
			k := int(int64(v.Exponent()) - int64(minExp))
			term := arith.Mul128(arith.Uint128{Lo: v.mag}, arith.Pow10Uint128(k))
			if v.IsNegative() {
				addUint256To320(&neg, term)
			} else {
				addUint256To320(&pos, term)
			}
		}
		return finalizeSum64From320(pos, neg, minExp)
	}
	return sumDec64WideWindow(vals, minExp, maxNZExp)
}

// sumDec64WideWindow evaluates exact mixed-scale sums whose exponents span more
// than 38 orders of magnitude using top-down sliding windows with zero allocations.
func sumDec64WideWindow(vals []Dec64, minExp, maxNZExp int32) (Dec64, error) {
	var res uint320
	resNeg := false
	hasRes := false
	resBase := int64(maxNZExp)
	hiExp := int64(maxNZExp)
	minE := int64(minExp)

	for {
		var winBase int64
		if !hasRes {
			// Jump to the highest remaining nonzero exponent <= hiExp.
			found := false
			var nextHi int64
			for i := range len(vals) {
				v := vals[i]
				if v.mag == 0 {
					continue
				}
				e := int64(v.Exponent())
				if e <= hiExp && (!found || e > nextHi) {
					nextHi = e
					found = true
				}
			}
			if !found {
				return Dec64{meta: uint64(uint32(minExp))}, nil
			}
			hiExp = nextHi
			winBase = max(minE, hiExp-arith.MaxPow10Uint128)
		} else {
			// Remaining elements below resBase sum to < len(vals) * 2^64 / 10 < 2^127.
			// If |res| >= 2^192, it can never cancel back into uint64.
			if res[3]|res[4] != 0 {
				return Dec64{}, ErrOverflow
			}
			step := min(resBase-minE, int64(18))
			winBase = resBase - step
			mul64Uint320(&res, arith.Pow10Word(int(step)))
			hiExp = resBase - 1
		}

		var pos, neg uint320
		if hasRes {
			if resNeg {
				neg = res
			} else {
				pos = res
			}
		}
		for i := range len(vals) {
			v := vals[i]
			if v.mag == 0 {
				continue
			}
			e := int64(v.Exponent())
			if e < winBase || e > hiExp {
				continue
			}
			k := int(e - winBase)
			term := arith.Mul128(arith.Uint128{Lo: v.mag}, arith.Pow10Uint128(k))
			if v.IsNegative() {
				addUint256To320(&neg, term)
			} else {
				addUint256To320(&pos, term)
			}
		}

		res, resNeg = subAbsUint320(pos, neg)
		hasRes = !isZeroUint320(res)
		resBase = winBase
		hiExp = winBase - 1
		if winBase == minE {
			break
		}
	}
	if !hasRes {
		return Dec64{meta: uint64(uint32(minExp))}, nil
	}
	if res[1]|res[2]|res[3]|res[4] != 0 {
		return Dec64{}, ErrOverflow
	}
	return FromParts64(res[0], minExp, resNeg), nil
}

func finalizeSum64From256(pos, neg arith.Uint256, exp int32) (Dec64, error) {
	cmp := pos.Cmp(neg)
	if cmp == 0 {
		return Dec64{meta: uint64(uint32(exp))}, nil
	}
	var mag arith.Uint256
	var isNeg bool
	if cmp > 0 {
		mag, _ = pos.Sub(neg)
	} else {
		mag, _ = neg.Sub(pos)
		isNeg = true
	}
	if mag[1]|mag[2]|mag[3] != 0 {
		return Dec64{}, ErrOverflow
	}
	return FromParts64(mag[0], exp, isNeg), nil
}

func finalizeSum64From320(pos, neg uint320, exp int32) (Dec64, error) {
	mag, isNeg := subAbsUint320(pos, neg)
	if isZeroUint320(mag) {
		return Dec64{meta: uint64(uint32(exp))}, nil
	}
	if mag[1]|mag[2]|mag[3]|mag[4] != 0 {
		return Dec64{}, ErrOverflow
	}
	return FromParts64(mag[0], exp, isNeg), nil
}
