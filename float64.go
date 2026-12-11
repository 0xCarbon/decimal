// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/limbs"
	"github.com/0xCarbon/decimal/internal/tables"
)

// Binary64 interop. Every finite double is the dyadic rational ±m·2^e, whose
// decimal expansion terminates in at most 767 significant digits (768 for a
// midpoint between adjacent doubles). Shortest ingress (FromFloat64) runs
// direct Dragonbox over the 128-bit power-of-five table with zero ASCII
// staging; context ingress scales inline across all binary64 exponents via
// the same table and falls back to exact base-10^18 limb expansion only on
// straddling boundaries or wide precisions. Egress uses exact FP scaling for
// e ∈ [-22, +22] and single-sided 128-bit Eisel–Lemire for 1-word decimals,
// falling back to a two-sided 192-bit enclosure and exact uncompressed
// base-10^18 dyadic comparison only when needed. No math/big is involved.

// binary64Limbs holds an exact dyadic expansion of at most 768 digits (43
// base-10^18 limbs) plus a spare limb for the finisher's rounding carry.
const binary64Limbs = 44

// binary64TariffLimbs is the 9-digit logical tile count for float64 work tariffs.
const binary64TariffLimbs = 87

// binary64Top is the index just above MaxFloat64 in the monotone bit order
// of nonnegative doubles; its value is taken as 2^1024 (the +Inf pattern).
const binary64Top = 0x7FF0000000000000

// binary64Parts returns a finite f as ±m·2^e with m odd, or m = 0 for ±0.
func binary64Parts(f float64) (negative bool, m uint64, e int64) {
	negative, m, e = binary64Raw(math.Float64bits(f))
	if m == 0 {
		return negative, 0, 0
	}
	shift := bits.TrailingZeros64(m)
	return negative, m >> shift, e + int64(shift)
}

// binary64Raw decodes a bit pattern to its unreduced significand and
// exponent: the value of index b is m·2^e with ulp 2^e. The +Inf pattern
// decodes to 2^1024 for use as the search's upper bound.
func binary64Raw(b uint64) (negative bool, m uint64, e int64) {
	negative = b>>63 != 0
	exponent := int64(b>>52) & 0x7FF
	fraction := b & (1<<52 - 1)
	if exponent == 0 {
		return negative, fraction, -1074
	}
	return negative, fraction | 1<<52, exponent - 1075
}

// binary64Passes is the number of limb multiplication passes that expand
// 2^e or 5^−e: ⌈e/29⌉ for e ≥ 0 and ⌈−e/13⌉ for e < 0.
func binary64Passes(e int64) uint64 {
	if e >= 0 {
		return uint64(e+28) / 29
	}
	return uint64(-e+12) / 13
}

// expandDyadicPoint writes the exact base-10^18 limbs of m·2^e using one
// single-word multiply against the uncompressed tabulated 5^−e or 2^e (or a
// direct copy when m == 1), and reports the base-10^18 limb products spent.
// It serves −1075 ≤ e ≤ 1024, every point an egress comparison meets, and
// 0 < m < 2^55 < 10^18.
func expandDyadicPoint(buf *[binary64Limbs]uint64, m uint64, e int64) (ls []uint64, x int64, products uint64) {
	var power int64
	if e < 0 {
		power = -e
		x = e
	} else {
		power = tables.Float64TwoPowers + e
	}
	start, end := tables.Float64DyadicRange(int(power))
	width := end - start
	products = uint64(width)
	if m == 1 {
		for i := range width {
			buf[i] = tables.Float64DyadicLimb(start + i)
		}
		return buf[:width], x, products
	}
	// Each product limb·m + carry stays below 10^18·2^55 < 2^115, so hi < 2^51
	// and carry < m < 10^18; limbs.DivBase128 reduces each limb without DIVQ.
	var carry uint64
	for i := range width {
		hi, lo := bits.Mul64(tables.Float64DyadicLimb(start+i), m)
		lo, c := bits.Add64(lo, carry, 0)
		hi += c
		carry, buf[i] = limbs.DivBase128(hi, lo)
	}
	n := width
	if carry != 0 {
		buf[n] = carry
		n++
	}
	return buf[:n], x, products
}

func float64Nonfinite(f float64) bool { return math.IsNaN(f) || math.IsInf(f, 0) }

// inv5Pow holds {5^(-k) mod 2^64, floor((2^64-1) / 10^k)} for k = 0..15.
// For any r with 2^k | r, q := (r >> k) * inv5Pow[k].inv satisfies
// q <= inv5Pow[k].maxQ iff 10^k | r, in which case q == r / 10^k.
var inv5Pow = [16]struct{ inv, maxQ uint64 }{
	0:  {0x0000000000000001, math.MaxUint64},
	1:  {0xcccccccccccccccd, math.MaxUint64 / 10},
	2:  {0x8f5c28f5c28f5c29, math.MaxUint64 / 100},
	3:  {0x1cac083126e978d5, math.MaxUint64 / 1_000},
	4:  {0xd288ce703afb7e91, math.MaxUint64 / 10_000},
	5:  {0x5d4e8fb00bcbe61d, math.MaxUint64 / 100_000},
	6:  {0x790fb65668c26139, math.MaxUint64 / 1_000_000},
	7:  {0xe5032477ae8d46a5, math.MaxUint64 / 10_000_000},
	8:  {0xc767074b22e90e21, math.MaxUint64 / 100_000_000},
	9:  {0x8e47ce423a2e9c6d, math.MaxUint64 / 1_000_000_000},
	10: {0x4fa7f60d3ed61f49, math.MaxUint64 / 10_000_000_000},
	11: {0x0fee64690c913975, math.MaxUint64 / 100_000_000_000},
	12: {0x3662e0e1cf503eb1, math.MaxUint64 / 1_000_000_000_000},
	13: {0xa47a2cf9f6433fbd, math.MaxUint64 / 10_000_000_000_000},
	14: {0x54186f653140a659, math.MaxUint64 / 100_000_000_000_000},
	15: {0x7738164770402145, math.MaxUint64 / 1_000_000_000_000_000},
}

// FromFloat64 returns the shortest-round-trip decimal of a finite f: the
// shortest digits that strconv formats for f, which parse back to f,
// placed at the largest exponent not above 0 at which they are exact, so
// FromFloat64(100) is 100 and FromFloat64(0.1) is 0.1. ±0 gives the
// unsigned zero. NaN and ±Inf return ErrConversionSyntax.
func FromFloat64(f float64) (Decimal, error) {
	b := math.Float64bits(f)
	neg := b>>63 != 0
	absBits := b &^ (1 << 63)
	if absBits == 0 {
		return Decimal{}, nil
	}
	expBits := int(absBits >> 52)
	if expBits == 0x7FF {
		return fromFloat64Nonfinite()
	}
	frac := absBits & (1<<52 - 1)
	// An integer in [1, 2^53) is its own shortest round-trip decimal at
	// exponent 0: any shorter decimal is at least 1 away while the rounding
	// interval extends at most 0.5 on each side.
	if expBits >= 1023 && expBits <= 1075 {
		shift := uint(1075-expBits) & 63
		if frac&(uint64(1)<<shift-1) == 0 {
			return inlineDecimal(uint128{lo: (frac | 1<<52) >> shift}, 0, neg), nil
		}
	}
	if frac == 0 && expBits > 1 {
		c, exp := dragonboxIrregular(expBits)
		if exp <= 0 {
			return inlineDecimal(uint128{lo: c}, exp, neg), nil
		}
		return fromFloat64PositiveExp(c, exp, neg)
	}
	var sig uint64
	var binExp int
	if expBits == 0 {
		sig = frac
		binExp = -1074
	} else {
		sig = frac | 1<<52
		binExp = expBits - 1075
	}
	// Scale by 10^q where q = -floor(binExp * log10(2)) so the rounding
	// interval width D = 2^binExp * 10^q lies in [1, 10). Pre-shifting
	// uz = (2*sig + 1) << sh (sh = 128 - beta = binExp + (q*217706)>>16 ∈ [0, 3])
	// aligns the binary point at bit 128: Z = uz * M1 / 2^128,
	// D = M1 << (sh + 1) / 2^128, and a multiple of 10 (10*r, r = zi/10) lies
	// in [X, Z] iff (Z - 10*r) <= D.
	q := -((binExp * 315653) >> 20)
	entry := tables.Float64Power(q - tables.Float64TableMin)
	mlo1, carry := bits.Add64(entry[1], 1, 0)
	mhi1 := entry[0] + carry
	sh := uint(binExp+(q*217706)>>16) & 3
	sh1 := sh + 1 // ∈ [1, 4]
	rsh1 := (64 - sh1) & 63

	uz := (sig<<1 | 1) << sh
	h0, z0 := bits.Mul64(uz, mlo1)
	h1, l1 := bits.Mul64(uz, mhi1)
	z1, c1 := bits.Add64(h0, l1, 0)
	zi := h1 + c1

	r := zi / 10
	rem := zi - r*10
	dInt := mhi1 >> rsh1

	hasMul10 := false
	if rem < dInt {
		// Multiple of 10 strictly above lower endpoint; exclude only when
		// rem == 0 hits an excluded upper endpoint (odd sig and exact Z).
		hasMul10 = rem != 0 || sig&1 == 0 || z1 != 0 || z0 > uz
	} else if rem == dInt {
		// Tie on integer part of (Z - 10*r) vs D: compare fractional parts
		// (z1, z0) against (dFrac, dLo) = low 128 bits of M1 << (sh + 1).
		dLo := mlo1 << sh1
		dFrac := mhi1<<sh1 | mlo1>>rsh1
		x0, bx := bits.Sub64(z0, dLo, 0)
		x1, bx := bits.Sub64(z1, dFrac, bx)
		hasMul10 = bx != 0 || (sig&1 == 0 && x1 == 0 && x0 <= uz-(uint64(2)<<sh))
	}

	if hasMul10 {
		dexp := int32(1 - q)
		if r&1 == 0 {
			// Since 10^k = 2^k*5^k, tz10(r) <= tz2(r); testing tz = min(tz2(r), 15)
			// strips all trailing zeros in one multiply whenever the reduced
			// significand is odd (including 0.1, 1e-6, 12345.67).
			tz := bits.TrailingZeros64(r)
			if tz > 15 {
				tz = 15
			}
			e := inv5Pow[tz&15]
			if qt := (r >> uint(tz)) * e.inv; qt <= e.maxQ {
				r = qt
				dexp += int32(tz)
			} else {
				r, dexp = stripTrailingZeros15(r, dexp)
			}
		}
		if dexp <= 0 {
			return inlineDecimal(uint128{lo: r}, dexp, neg), nil
		}
		return fromFloat64PositiveExp(r, dexp, neg)
	}

	// No multiple of 10 in the rounding interval: compute V = Z - D/2 and
	// round to nearest integer, ties to even.
	dLo := mlo1 << sh1
	dFrac := mhi1<<sh1 | mlo1>>rsh1
	ms0 := dLo>>1 | dFrac<<63
	ms1 := dFrac>>1 | dInt<<63
	ms2 := dInt >> 1
	p0, bp := bits.Sub64(z0, ms0, 0)
	p1, bp := bits.Sub64(z1, ms1, bp)
	yi := zi - ms2 - bp
	if p1 > 1<<63 || (p1 == 1<<63 && (p0 > uz-(uint64(1)<<sh) || yi&1 != 0)) {
		yi++
	}
	dexp := int32(-q)
	if dexp <= 0 {
		return inlineDecimal(uint128{lo: yi}, dexp, neg), nil
	}
	return fromFloat64PositiveExp(yi, dexp, neg)
}

// stripTrailingZeros15 strips up to 15 trailing decimal zeros from even r < 10^16.
//
//go:noinline
func stripTrailingZeros15(r uint64, dexp int32) (uint64, int32) {
	if q8 := bits.RotateLeft64(r*0xc767074b22e90e21, -8); q8 <= math.MaxUint64/100_000_000 {
		r = q8
		dexp += 8
	}
	if q4 := bits.RotateLeft64(r*0xd288ce703afb7e91, -4); q4 <= math.MaxUint64/10_000 {
		r = q4
		dexp += 4
	}
	if q2 := bits.RotateLeft64(r*0x8f5c28f5c28f5c29, -2); q2 <= math.MaxUint64/100 {
		r = q2
		dexp += 2
	}
	if q1 := bits.RotateLeft64(r*0xcccccccccccccccd, -1); q1 <= math.MaxUint64/10 {
		r = q1
		dexp++
	}
	return r, dexp
}

//go:noinline
func fromFloat64Nonfinite() (Decimal, error) {
	return Decimal{}, newError("FromFloat64", ErrConversionSyntax)
}

//go:noinline
func fromFloat64PositiveExp(c uint64, exp int32, neg bool) (Decimal, error) {
	if w, ok := inlineScale(uint128{lo: c}, uint64(exp)); ok {
		return inlineDecimal(w, 0, neg), nil
	}
	// At most 309 digits: the pad is exact and bounded.
	d := inlineDecimal(uint128{lo: c}, exp, neg)
	padded, _, err := d.Quantize(0, Exact)
	if err != nil {
		return Decimal{}, err
	}
	return padded, nil
}

// dragonboxScale192 returns floor(u*(M+1)/2^beta) and whether the remainder
// is at most u (exact integer) for beta ∈ [124, 130] and u < 2^55.
func dragonboxScale192(u, mhi, mlo uint64, beta uint) (quo uint64, exact bool) {
	h0, l0 := bits.Mul64(u, mlo)
	h1, l1 := bits.Mul64(u, mhi)
	p0, c0 := bits.Add64(l0, u, 0)
	p1, c1 := bits.Add64(h0, l1, c0)
	p2 := h1 + c1
	if beta >= 128 {
		s := (beta - 128) & 63
		quo = p2 >> s
		exact = p2&(uint64(1)<<s-1) == 0 && p1 == 0 && p0 <= u
		return quo, exact
	}
	s := (128 - beta) & 63
	quo = p2<<s | p1>>((64-s)&63)
	exact = p1<<s == 0 && p0 <= u
	return quo, exact
}

// dragonboxIrregular handles the 2045 normal powers of two (frac == 0,
// expBits > 1), whose lower rounding interval is half the width of the upper.
//
//go:noinline
func dragonboxIrregular(expBits int) (c uint64, exp int32) {
	const u4 = uint64(1) << 54 // 4 * (1 << 52)
	binExp := expBits - 1075
	// Scale by 10^q where q = -floor(binExp*log10(2) - log10(4/3)) so the
	// irregular interval width (3/4)*2^binExp*10^q lies in [1, 10).
	q := -((binExp*315653 - 131008) >> 20)
	entry := tables.Float64Power(q - tables.Float64TableMin)
	mhi, mlo := entry[0], entry[1]
	s := float64PowerExponent(int64(q))
	beta := uint(-(int64(binExp-2) + int64(q) + s))

	xi, xExact := dragonboxScale192(u4-1, mhi, mlo, beta)
	zi, _ := dragonboxScale192(u4+2, mhi, mlo, beta)
	// sig = 1<<52 is always even, so both interval endpoints are included.
	r := zi / 10
	if r*10 > xi || (r*10 == xi && xExact) {
		dexp := int32(1 - q)
		if r&1 == 0 {
			if q8 := bits.RotateLeft64(r*0xc767074b22e90e21, -8); q8 <= math.MaxUint64/100_000_000 {
				r = q8
				dexp += 8
			}
			if q4 := bits.RotateLeft64(r*0xd288ce703afb7e91, -4); q4 <= math.MaxUint64/10_000 {
				r = q4
				dexp += 4
			}
			if q2 := bits.RotateLeft64(r*0x8f5c28f5c28f5c29, -2); q2 <= math.MaxUint64/100 {
				r = q2
				dexp += 2
			}
			if q1 := bits.RotateLeft64(r*0xcccccccccccccccd, -1); q1 <= math.MaxUint64/10 {
				r = q1
				dexp++
			}
		}
		return r, dexp
	}
	y2, y2Exact := dragonboxScale192(u4, mhi, mlo, beta-1)
	yi := y2 >> 1
	if y2&1 != 0 && (!y2Exact || yi&1 != 0) {
		yi++
	}
	if yi < xi || (yi == xi && !xExact) {
		yi = xi + 1
	}
	return yi, int32(-q)
}

// FromFloat64Exact returns the exact decimal value of a finite f, its full
// binary expansion (up to 767 significant digits), at the largest exponent
// not above 0 at which it is exact: FromFloat64Exact(0.1) is
// 0.1000000000000000055511151231257827021181583404541015625. ±0 gives the
// unsigned zero. NaN and ±Inf return ErrConversionSyntax.
func FromFloat64Exact(f float64) (Decimal, error) {
	const op = "FromFloat64Exact"
	if float64Nonfinite(f) {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	negative, m, e := binary64Parts(f)
	if m == 0 {
		return Decimal{}, nil
	}
	if e >= 0 {
		if int64(bits.Len64(m))+e <= 128 {
			if e == 0 {
				return inlineDecimal(uint128{lo: m}, 0, negative), nil
			}
			if e < 64 {
				s := uint(e)
				return inlineDecimal(uint128{lo: m << s, hi: m >> (64 - s)}, 0, negative), nil
			}
			return inlineDecimal(uint128{hi: m << uint(e-64)}, 0, negative), nil
		}
	} else if e >= -27 {
		// m < 2^53 is odd and 5^(-e) <= 5^27 < 2^63, so m*5^(-e) < 2^116 fits
		// in uint128 and is odd (no trailing decimal zeros).
		hi, lo := bits.Mul64(m, float64Fives[uint(-e)])
		return inlineDecimal(uint128{lo: lo, hi: hi}, int32(e), negative), nil
	}
	return fromFloat64ExactSlow(negative, m, e, op)
}

//go:noinline
func fromFloat64ExactSlow(negative bool, m uint64, e int64, op string) (Decimal, error) {
	var buf [binary64Limbs]uint64
	x, exponent, _ := expandDyadicPoint(&buf, m, e)
	return divPublish(divOutcome{r: x, exponent: exponent}, negative, 0, limits{}, op)
}

// FromFloat64ToExponent rounds the exact value of a finite f once to the
// given exponent under c's rounding mode, traps, and budget (without applying
// c's precision or guards to the target).
func (c Context) FromFloat64ToExponent(f float64, exponent int32) (Decimal, Conditions, error) {
	budget := c.limits()
	if f == 0 && c.rounding <= Exact && budget == (limits{}) {
		return contextOutcome(inlineDecimal(uint128{}, exponent, false), 0, c.traps, "Context.FromFloat64ToExponent")
	}
	if budget.MaxWork == 0 || budget.MaxWork >= 1 {
		if d, events, ok := float64ToExponentInline(f, exponent, c.rounding); ok {
			if budget.MaxDigits != 0 && d.CoefficientDigits() > budget.MaxDigits {
				return Decimal{}, 0, budgetError("Context.FromFloat64ToExponent", AxisDigits, budget.MaxDigits)
			}
			return contextOutcome(d, events, c.traps, "Context.FromFloat64ToExponent")
		}
	}
	result, events, err := fromFloat64ToExponent(f, exponent, c.rounding, budget, "Context.FromFloat64ToExponent")
	if err != nil {
		return Decimal{}, 0, err
	}
	return contextOutcome(result, events, c.traps, "Context.FromFloat64ToExponent")
}

// float64ToExponentInline is the unbudgeted FromFloat64ToExponent of a
// finite nonzero f = ±m·2^e at a target −19 ≤ t ≤ 19: for t ≤ 0 the value in
// units of 10^t is m·10^−t·2^e (shift of a 117-bit product); for t > 0 it
// divides the 128-bit integer or integer+fraction part by 10^t without limb
// expansion. ok is false for zero, non-finite values, an Exact refusal, an
// unknown mode, shifts leaving 128 bits, and every other target.
func float64ToExponentInline(f float64, target int32, mode RoundingMode) (Decimal, Conditions, bool) {
	if target > 19 || target < -19 || mode > Exact || float64Nonfinite(f) {
		return Decimal{}, 0, false
	}
	negative, m, e := binary64Parts(f)
	if m == 0 {
		return Decimal{}, 0, false
	}
	var q uint128
	class := divExactClass
	if target > 0 {
		t := int(target)
		half := pow10Words[t] >> 1
		switch {
		case e >= 0:
			if int64(bits.Len64(m))+e > 128 {
				return Decimal{}, 0, false
			}
			var u uint128
			if e == 0 {
				u = uint128{lo: m}
			} else if e < 64 {
				u = uint128{lo: m << uint(e), hi: m >> (64 - uint(e))}
			} else {
				u = uint128{hi: m << uint(e-64)}
			}
			var rem uint64
			q, rem = divPow10Wide(u, t)
			switch {
			case rem == 0:
			case rem < half:
				class = divBelow
			case rem == half:
				class = divHalfClass
			default:
				class = divAbove
			}
		case e <= -51:
			// |f| < 2^(53-51) = 4 < 5 <= 0.5*10^target for target >= 1.
			class = divBelow
		default:
			k := uint(-e)
			intPart := m >> k
			fracRem := m & (uint64(1)<<k - 1)
			qLo, rem := divPow10Word(intPart, t)
			q = uint128{lo: qLo}
			switch {
			case rem == 0 && fracRem == 0:
			case rem < half:
				class = divBelow
			case rem == half && fracRem == 0:
				class = divHalfClass
			default:
				class = divAbove
			}
		}
	} else {
		hi, lo := bits.Mul64(m, pow10Words[-target])
		switch {
		case e >= 0:
			width := int64(bits.Len64(lo))
			if hi != 0 {
				width = 64 + int64(bits.Len64(hi))
			}
			if width+e > 128 {
				return Decimal{}, 0, false
			}
			if e >= 64 {
				q = uint128{hi: lo << uint(e-64)}
			} else {
				q = uint128{lo: lo << uint(e), hi: hi<<uint(e) | lo>>(64-uint(e))}
			}
		case e <= -128:
			class = divBelow // 0 < m·10^−t < 2^117 ≤ 2^(−e−1)
		default:
			k := uint(-e)
			var rhi, rlo, halfHi, halfLo uint64 // the discarded low k bits and 2^(k−1)
			if k >= 64 {
				q = uint128{lo: hi >> (k - 64)}
				rhi, rlo = hi&(1<<(k-64)-1), lo
				if k == 64 {
					halfLo = 1 << 63
				} else {
					halfHi = 1 << (k - 65)
				}
			} else {
				q = uint128{lo: lo>>k | hi<<(64-k), hi: hi >> k}
				rlo, halfLo = lo&(1<<k-1), 1<<(k-1)
			}
			switch {
			case rhi|rlo == 0:
			case rhi < halfHi || rhi == halfHi && rlo < halfLo:
				class = divBelow
			case rhi == halfHi && rlo == halfLo:
				class = divHalfClass
			default:
				class = divAbove
			}
		}
	}
	var events Conditions
	inexact := class != divExactClass
	if inexact {
		if mode == Exact {
			return Decimal{}, 0, false
		}
		events = Inexact | Rounded
	} else if target > 0 {
		events = Rounded
	}
	guard, sticky := class.guardSticky()
	up := contextRoundUp(mode, negative, guard, sticky, uint32(q.lo&1))
	if inexact {
		events |= roundingDirection(up, negative)
	}
	if up {
		var carry uint64
		q.lo, carry = bits.Add64(q.lo, 1, 0)
		q.hi += carry // q < 2^117 (t <= 0) or q < 2^125 (t >= 1): never wraps
	}
	return inlineDecimal(q, target, negative), events, true
}

func fromFloat64ToExponent(f float64, target int32, mode RoundingMode, budget limits, op string) (Decimal, Conditions, error) {
	if mode > Exact {
		return quantizeInvalidMode(op)
	}
	if float64Nonfinite(f) {
		return syntaxFailure(op)
	}
	negative, m, e := binary64Parts(f)
	if m == 0 {
		return ratZero(target, budget, op)
	}
	t := int64(target)
	x := min(e, 0)
	var pad uint64
	if t < x {
		pad = uint64(x - t)
	}
	charge, ok := arithmeticAdd(binary64Passes(e)*binary64TariffLimbs, (pad+8)/9)
	if !ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if err := budget.checkWork(op, charge, true); err != nil {
		return Decimal{}, 0, err
	}
	var buf [binary64Limbs]uint64
	limbs, x, _ := expandDyadicPoint(&buf, m, e)
	if pad == 0 {
		r, class := dropDigits(limbs, divExactClass, uint64(t-x))
		return finishToExponent(r, class, t, 0, negative, mode, charge, budget, op)
	}
	digits, ok := arithmeticAdd(limbsDigits(limbs), pad)
	if !ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if err := budget.checkDigits(op, digits, true); err != nil {
		return Decimal{}, 0, err
	}
	// The padded value is exact, so its digit count is final: the whole
	// tariff W = B + 2N + 1 is checked before any allocation.
	if budget.MaxWork != 0 && !contextFinalWork(charge, digits, budget.MaxWork) {
		return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
	}
	count := digitLimbs(digits)
	var r []uint64
	if count < binary64Limbs {
		r = buf[:count] // in place; a padded value is exact and never carries
	} else {
		// The pad buffer and divPublish's owned copy are both live.
		twice, ok := arithmeticMul(digits, 2)
		if !ok || !ratAdmitted(0, twice) {
			return contextFailure(op, ErrInsufficientStorage)
		}
		if err := budget.checkAlloc(op, (count+1)*8); err != nil {
			return Decimal{}, 0, err
		}
		r = make([]uint64, count, count+1)
	}
	return finishToExponent(padLimbs(r, limbs, pad), divExactClass, t, 0, negative, mode, charge, budget, op)
}

// padLimbs writes X·10^pad into r, which holds exactly the padded limbs and
// may alias X's buffer (X then occupies r's low limbs): it multiplies by
// 10^(pad mod 18) in place, then moves the limbs up by pad/18 and clears the
// vacated low limbs. It returns r trimmed with its spare capacity.
func padLimbs(r, x []uint64, pad uint64) []uint64 {
	return shiftLimbsLeft(r, copy(r, x), pad)
}

// FromFloat64 rounds the exact value of a finite f once to c's precision with
// c's mode, guards, traps, and budget: the IEEE 754 convertFormat from
// binary64 to a decimal format such as Decimal64(). ExactContext (precision 0)
// converts exactly.
func (c Context) FromFloat64(f float64) (Decimal, Conditions, error) {
	return fromFloat64Context(f, c, c.limits(), "Context.FromFloat64", false)
}

// float64ContextInlineShape reports whether the word division serves a
// fraction ±m·2^e at the precision: a one-word denominator 2^−e, −63 ≤ e <
// 0, and a finite precision the inline division kernel rounds to.
func float64ContextInlineShape(e int64, precision uint32) bool {
	return e < 0 && e >= -63 && precision != 0 && precision <= inlineDivMaxPrecision
}

// float64ContextInline is fromFloat64Context for a fraction ±m·2^e, m odd,
// of float64ContextInlineShape.
func float64ContextInline(negative bool, m uint64, e int64, ctx *Context, budget limits, op string) (Decimal, Conditions, error, bool) {
	if budget.MaxWork != 0 && budget.MaxWork < 1 {
		return Decimal{}, 0, nil, false
	}
	return inlineDivContext(inlineDecimal(uint128{lo: m}, 0, negative), inlineDecimal(uint128{lo: 1 << uint(-e)}, 0, false), ctx, budget.MaxDigits, op)
}

// shiftRight192 returns floor(x / 2^shift) as uint128, whether all shifted-out
// bits are zero (exact), and ok=false if the quotient overflows 128 bits.
func shiftRight192(x [3]uint64, shift uint) (q uint128, exact, ok bool) {
	switch {
	case shift >= 192:
		return uint128{}, x[0]|x[1]|x[2] == 0, true
	case shift >= 128:
		s := shift - 128
		q.lo = x[2] >> s
		exact = x[0]|x[1] == 0 && x[2]&(uint64(1)<<s-1) == 0
		return q, exact, true
	case shift >= 64:
		s := shift - 64
		if s == 0 {
			return uint128{lo: x[1], hi: x[2]}, x[0] == 0, true
		}
		q = uint128{lo: x[1]>>s | x[2]<<(64-s), hi: x[2] >> s}
		exact = x[0] == 0 && x[1]&(uint64(1)<<s-1) == 0
		return q, exact, true
	case shift == 0:
		if x[2] != 0 {
			return uint128{}, false, false
		}
		return uint128{lo: x[0], hi: x[1]}, true, true
	default: // 1 <= shift < 64
		if x[2]>>shift != 0 {
			return uint128{}, false, false
		}
		rs := 64 - shift
		q = uint128{
			lo: x[0]>>shift | x[1]<<rs,
			hi: x[1]>>shift | x[2]<<rs,
		}
		exact = x[0]&(uint64(1)<<shift-1) == 0
		return q, exact, true
	}
}

// float64ContextScaleInline rounds ±m·2^e (m odd, 1 ≤ m < 2^53, e ∈ [-1074, 971])
// to ctx for any inline precision 1 ≤ p ≤ 38 across all binary64 exponents by
// scaling directly against the 128-bit power-of-five table (with a direct
// uint128 fast path for small exact integers and dyadics). It defers (ok=false)
// whenever the 192-bit enclosure straddles an integer or half-integer boundary.
func float64ContextScaleInline(negative bool, m uint64, e int64, ctx *Context, budget limits, op string) (Decimal, Conditions, error, bool) {
	if ctx.precision == 0 || ctx.precision > inlineDivMaxPrecision {
		return Decimal{}, 0, nil, false
	}
	if budget.MaxWork != 0 && budget.MaxWork < 1 {
		return Decimal{}, 0, nil, false
	}
	p := int64(ctx.precision)
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (p - 1)
	}
	// Small exact integers and dyadic fractions that already fit in 127 bits.
	if e >= 0 {
		if int64(bits.Len64(m))+e <= 127 {
			var q uint128
			if e == 0 {
				q = uint128{lo: m}
			} else if e < 64 {
				s := uint(e)
				q = uint128{lo: m << s, hi: m >> (64 - s)}
			} else {
				q = uint128{hi: m << uint(e-64)}
			}
			if result, conditions, err, ok := finishContextInline(q, divExactClass, 0, etiny, 0, negative, ctx, budget.MaxDigits, op); ok {
				return result, conditions, err, true
			}
		}
	} else if e >= -27 {
		hi, lo := bits.Mul64(m, float64Fives[uint(-e)])
		if hi>>63 == 0 {
			if result, conditions, err, ok := finishContextInline(uint128{lo: lo, hi: hi}, divExactClass, e, etiny, 0, negative, ctx, budget.MaxDigits, op); ok {
				return result, conditions, err, true
			}
		}
	}

	// General all-exponent scaling: 2^(L-1+e) <= m·2^e < 2^(L+e), so
	// floor(log10(m·2^e)) is low or low+1.
	low := ((int64(bits.Len64(m)) - 1 + e) * 315653) >> 20
	tPrime := low - p + 1
	if ctx.guarded() {
		if low > int64(ctx.emax) {
			return Decimal{}, 0, nil, false
		}
		if tPrime < etiny {
			tPrime = etiny
		}
	}
	qExp := -tPrime
	if qExp < tables.Float64TableMin || qExp > tables.Float64TableMax {
		return Decimal{}, 0, nil, false
	}
	entry := tables.Float64Power(int(qExp - tables.Float64TableMin))
	h0, l0 := bits.Mul64(m, entry[1])
	h1, l1 := bits.Mul64(m, entry[0])
	mid, c := bits.Add64(h0, l1, 0)
	lo := [3]uint64{l0, mid, h1 + c}
	scale := e + qExp + float64PowerExponent(qExp)
	if scale >= 0 {
		return Decimal{}, 0, nil, false
	}
	shift := uint(-(scale + 1))
	cellLo, onLo, ok := shiftRight192(lo, shift)
	if !ok {
		return Decimal{}, 0, nil, false
	}
	var class divHalf
	if float64PowerExact(qExp) {
		switch {
		case onLo && cellLo.lo&1 == 0:
			class = divExactClass
		case onLo:
			class = divHalfClass
		case cellLo.lo&1 == 0:
			class = divBelow
		default:
			class = divAbove
		}
	} else {
		hi0, hc := bits.Add64(lo[0], m, 0)
		hi1, hc := bits.Add64(lo[1], 0, hc)
		hi := [3]uint64{hi0, hi1, lo[2] + hc}
		cellHi, _, ok := shiftRight192(hi, shift)
		if !ok || cellLo != cellHi {
			return Decimal{}, 0, nil, false
		}
		if cellLo.lo&1 == 0 {
			class = divBelow
		} else {
			class = divAbove
		}
	}
	q128 := uint128{lo: cellLo.lo>>1 | cellLo.hi<<63, hi: cellLo.hi >> 1}
	if q128 == (uint128{}) {
		return Decimal{}, 0, nil, false
	}
	return finishContextInline(q128, class, tPrime, etiny, 0, negative, ctx, budget.MaxDigits, op)
}

// fromFloat64Context is the Context.FromFloat64 kernel. Public entry points
// pass expand=false.
func fromFloat64Context(f float64, ctx Context, budget limits, op string, expand bool) (Decimal, Conditions, error) {
	if float64Nonfinite(f) {
		return syntaxFailure(op)
	}
	negative, m, e := binary64Parts(f)
	if m == 0 {
		if budget == (limits{}) {
			return Decimal{}, 0, nil
		}
		return ratZero(0, budget, op)
	}
	if !expand {
		if ctx.precision != 0 {
			if result, conditions, err, ok := float64ContextScaleInline(negative, m, e, &ctx, budget, op); ok {
				return result, conditions, err
			}
			if float64ContextInlineShape(e, ctx.precision) {
				if result, conditions, err, ok := float64ContextInline(negative, m, e, &ctx, budget, op); ok {
					return result, conditions, err
				}
			}
		} else if budget == (limits{}) {
			if e >= 0 && int64(bits.Len64(m))+e <= 128 {
				if e == 0 {
					return inlineDecimal(uint128{lo: m}, 0, negative), 0, nil
				}
				if e < 64 {
					s := uint(e)
					return inlineDecimal(uint128{lo: m << s, hi: m >> (64 - s)}, 0, negative), 0, nil
				}
				return inlineDecimal(uint128{hi: m << uint(e-64)}, 0, negative), 0, nil
			}
			if e < 0 && e >= -27 {
				hi, lo := bits.Mul64(m, float64Fives[uint(-e)])
				return inlineDecimal(uint128{lo: lo, hi: hi}, int32(e), negative), 0, nil
			}
		}
	}
	return fromFloat64ContextExpand(negative, m, e, &ctx, budget, op)
}

//go:noinline
func fromFloat64ContextExpand(negative bool, m uint64, e int64, ctx *Context, budget limits, op string) (Decimal, Conditions, error) {
	charge := binary64Passes(e) * binary64TariffLimbs
	var buf [binary64Limbs]uint64
	ls, x, _ := expandDyadicPoint(&buf, m, e)
	if ctx.precision == 0 {
		result, err := finishExact(ls, x, uint64(-x), negative, charge, budget, op)
		return result, 0, err
	}
	precision := int64(ctx.precision)
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (precision - 1)
	}
	digits := int64(limbsDigits(ls))
	if digits <= precision {
		// Exact first: the expansion already fits the precision.
		return finishContext(ls, divExactClass, x, etiny, 0, negative, ctx, charge, budget, op)
	}
	tPrime := x + digits - precision
	if ctx.guarded() {
		tPrime = max(tPrime, etiny)
	}
	r, class := dropDigits(ls, divExactClass, uint64(tPrime-x))
	return finishContext(r, class, tPrime, etiny, 0, negative, ctx, charge, budget, op)
}

// dyadicWork counts an egress call's exact dyadic comparisons and the limb
// products their expansions spent.
type dyadicWork struct {
	compares uint64
	products uint64
}

// dyadicComparer compares |d| with dyadic points m·2^e. A coefficient
// longer than dyadicPrefixLimbs limbs is read through its leading limbs
// plus one sticky bit for the rest: every compared point has at most 768
// significant digits within two decades of d, so it lies on the prefix's
// digit grid.
type dyadicComparer struct {
	view     coefficientView
	exponent int32
	adjusted int64
	sticky   bool
	work     dyadicWork
}

const dyadicPrefixLimbs = 45

func newDyadicComparer(d Decimal) dyadicComparer {
	c := dyadicComparer{view: coefficientViewOf(d), exponent: d.exponent()}
	c.adjusted = clampAdjusted(adjusted(&c.view, int64(d.exponent())))
	if c.view.slow != nil && c.view.count > dyadicPrefixLimbs {
		dropped := c.view.count - dyadicPrefixLimbs
		for _, limb := range c.view.slow[:dropped] {
			if limb != 0 {
				c.sticky = true
				break
			}
		}
		c.view.slow = c.view.slow[dropped:]
		c.view.count = dyadicPrefixLimbs
		// The prefix's exponent stays near the adjusted exponent, which the
		// callers bound to the binary64 decades before comparing.
		c.exponent = int32(c.adjusted - int64(limbsDigits(c.view.slow)) + 1)
	}
	return c
}

// clampAdjusted reads a 128-bit adjusted exponent as an int64 saturated
// to ±2^40, far beyond every binary64 decade.
func clampAdjusted(a adjustedExponent) int64 {
	const limit = 1 << 40
	switch {
	case a.hi > 0 || a.hi == 0 && a.lo > limit:
		return limit
	case a.hi < -1 || a.hi == -1 && a.lo < ^uint64(limit-1):
		return -limit
	default:
		return int64(a.lo)
	}
}

// dyadicAdjustedLow is ⌊k·log10 2⌋, exact for |k| ≤ 2200 with the
// constant bracketing log10 2 on the side of k's sign.
func dyadicAdjustedLow(k int64) int64 {
	magnitude, c := uint64(k), uint64(301029995663981195)
	if k < 0 {
		magnitude, c = uint64(-k), 301029995663981196
	}
	hi, lo := bits.Mul64(magnitude, c)
	q, rem := bits.Div64(hi, lo, 1_000_000_000_000_000_000)
	if k >= 0 {
		return int64(q)
	}
	if rem != 0 {
		q++
	}
	return -int64(q)
}

// compare returns sign(|d| − m·2^e) for m < 2^55; m = 0 is the zero point.
func (c *dyadicComparer) compare(m uint64, e int64) int {
	if m == 0 {
		return 1
	}
	// The point lies in [2^(L−1+e), 2^(L+e)), so its adjusted exponent is
	// a or a+1 with a = ⌊(L−1+e)·log10 2⌋.
	low := dyadicAdjustedLow(int64(bits.Len64(m)) - 1 + e)
	if c.adjusted < low {
		return -1
	}
	if c.adjusted > low+1 {
		return 1
	}
	var buf [binary64Limbs]uint64
	limbs, x, products := expandDyadicPoint(&buf, m, e)
	c.work.compares++
	c.work.products += products
	point := coefficientView{slow: limbs, count: len(limbs)}
	cmp := compareMagnitude(&c.view, int64(c.exponent), &point, x)
	if cmp == 0 && c.sticky {
		return 1
	}
	return cmp
}

// compareIndex compares |d| with the nonnegative double of bit pattern b.
func (c *dyadicComparer) compareIndex(b uint64) int {
	if b == binary64Top {
		return c.compare(1, 1024)
	}
	_, m, e := binary64Raw(b)
	return c.compare(m, e)
}

// Float64 returns the double nearest d (ties to even) with its exactness
// and direction: Conditions is 0 when the double equals d exactly (an
// exact subnormal reports Subnormal alone), and otherwise
// Inexact|Rounded with Increased or Decreased, plus Overflow for ±Inf and
// Underflow|Subnormal for an inexact result below 2^−1022 (tininess before
// rounding). A nonzero d that rounds to zero returns a zero with d's sign.
func (d Decimal) Float64() (float64, Conditions) {
	if d.slow == nil && d.words.hi == 0 {
		w := d.words.lo
		if w == 0 {
			return 0, 0
		}
		e := d.exponent()
		if w < 1<<53 && e >= -22 && e <= 22 {
			if e == 0 {
				f := float64(w)
				if d.negative() {
					f = -f
				}
				return f, 0
			}
			if e < 0 {
				k := uint(-e)
				f := float64(w) / float64Pow10[k]
				b := math.Float64bits(f)
				m := b&(1<<52-1) | 1<<52
				s := 1075 - int(b>>52) - int(k)
				if s >= 1 && s <= 127 {
					phi, plo := bits.Mul64(m, float64Fives[k])
					var whi, wlo uint64
					if s < 64 {
						whi, wlo = w>>(64-uint(s)), w<<uint(s)
					} else {
						whi = w << (uint(s) - 64)
					}
					var conditions Conditions
					if phi != whi || plo != wlo {
						up := phi > whi || phi == whi && plo > wlo
						conditions = Inexact | Rounded | roundingDirection(up, d.negative())
					}
					if d.negative() {
						f = -f
					}
					return f, conditions
				}
			} else {
				k := uint(e)
				f := float64(w) * float64Pow10[k]
				b := math.Float64bits(f)
				s := int(b>>52) - 1075 - int(k)
				var conditions Conditions
				if s > 0 {
					m := b&(1<<52-1) | 1<<52
					phi, plo := bits.Mul64(w, float64Fives[k])
					mhi, mlo := m>>(64-uint(s)), m<<uint(s)
					if mhi != phi || mlo != plo {
						up := mhi > phi || mhi == phi && mlo > plo
						conditions = Inexact | Rounded | roundingDirection(up, d.negative())
					}
				}
				if d.negative() {
					f = -f
				}
				return f, conditions
			}
		}
		if f, conditions, ok := float64EiselLemire(w, int64(e), d.negative()); ok {
			return f, conditions
		}
	}
	return d.float64Rounded(TiesToEven)
}

// Float64Approx returns the IEEE-754 binary64 value nearest d (ties to even),
// returning ±Inf on overflow and ±0 on underflow (matching Float64's value
// without computing Conditions). For exact small-scale (e ∈ [-22, +22],
// w < 2^53) and 1-word decimals it skips the exactness-verification multiply.
func (d Decimal) Float64Approx() float64 {
	if d.slow == nil && d.words.hi == 0 {
		w := d.words.lo
		if w == 0 {
			return 0
		}
		e := d.exponent()
		if w < 1<<53 && e >= -22 && e <= 22 {
			var f float64
			switch {
			case e == 0:
				f = float64(w)
			case e > 0:
				f = float64(w) * float64Pow10[uint(e)]
			default:
				f = float64(w) / float64Pow10[uint(-e)]
			}
			if d.negative() {
				f = -f
			}
			return f
		}
		q := int64(e)
		if q >= -342 && q <= 308 {
			lz := uint(bits.LeadingZeros64(w))
			entry := tables.Float64Power(int(q - tables.Float64TableMin))
			hi, _ := bits.Mul64(w<<lz, entry[0])
			msb := hi >> 63
			shift := uint(9 + msb)
			mask := uint64(1)<<shift - 1
			lowBits := hi & mask
			mant54 := hi >> shift
			if lowBits != mask && (lowBits != 0 || mant54&1 == 0) {
				biasedExp := 1213 + int64(msb) + float64PowerExponent(q) + q - int64(lz)
				if biasedExp >= 1 && biasedExp <= 2046 {
					b := uint64(biasedExp-1)<<52 + (mant54 >> 1)
					if mant54&1 != 0 {
						b++
					}
					return float64WithSign(b, d.negative())
				}
			}
		}
	}
	f, _ := d.float64Rounded(TiesToEven)
	return f
}

// float64EiselLemire is a single-sided 128-bit Eisel–Lemire fast path for
// 1-word nonzero decimals w·10^q (q ∈ [-342, 308]): one 64×64->128 multiply
// against the high 64 bits of 5^q resolves 99.6% of normal-range values with
// exact Conditions without a two-sided 192-bit enclosure.
func float64EiselLemire(w uint64, q int64, negative bool) (float64, Conditions, bool) {
	if q < -342 || q > 308 {
		return 0, 0, false
	}
	lz := uint(bits.LeadingZeros64(w))
	entry := tables.Float64Power(int(q - tables.Float64TableMin))
	hi, _ := bits.Mul64(w<<lz, entry[0])
	msb := hi >> 63
	shift := uint(9 + msb)
	mask := uint64(1)<<shift - 1
	lowBits := hi & mask
	if lowBits == 0 || lowBits == mask {
		return 0, 0, false
	}
	biasedExp := 1213 + int64(msb) + float64PowerExponent(q) + q - int64(lz)
	if biasedExp < 1 || biasedExp > 2046 {
		return 0, 0, false
	}
	mant54 := hi >> shift
	b := uint64(biasedExp-1)<<52 + (mant54 >> 1)
	up := mant54&1 != 0
	if up {
		b++
		if b == binary64Top {
			f, conditions := float64Overflow(TiesToEven, negative)
			return f, conditions, true
		}
	}
	return float64WithSign(b, negative), Inexact | Rounded | roundingDirection(up, negative), true
}

// Float64 returns the float64 selected from d by c's rounding mode, with
// Conditions and traps applied. Exact mode refuses an inexact conversion with
// an *Error trapping Inexact.
func (c Context) Float64(d Decimal) (float64, Conditions, error) {
	const op = "Context.Float64"
	if c.rounding > Exact {
		return 0, 0, newError(op, ErrInvalidContext)
	}
	f, conditions := d.float64Rounded(c.rounding)
	if c.rounding == Exact && conditions&Inexact != 0 {
		return 0, 0, conditionError(op, Inexact, "")
	}
	if trapped := conditions & c.traps; trapped != 0 {
		return 0, conditions, conditionError(op, trapped, "")
	}
	return f, conditions, nil
}

func (d Decimal) float64Rounded(mode RoundingMode) (float64, Conditions) {
	f, conditions, _ := d.float64Work(mode)
	return f, conditions
}

// float64Work is float64Rounded that also reports the exact dyadic
// comparisons it spent.
func (d Decimal) float64Work(mode RoundingMode) (f float64, conditions Conditions, work dyadicWork) {
	if d.isZero() {
		return 0, 0, dyadicWork{}
	}
	negative := d.negative()
	place, ok := d.binary64PlaceSmall()
	if !ok {
		if place, ok = d.binary64PlaceEiselLemire(); !ok {
			if place, work, ok = d.binary64PlaceBounded(); !ok {
				place, work = d.binary64PlaceGeneral()
			}
		}
	}
	b, class := place.index, place.class
	if b >= binary64Top {
		f, conditions = float64Overflow(mode, negative)
		return f, conditions, work
	}
	if b < 1<<52 { // the floor lies below 2^−1022, so 0 < |d| < 2^−1022
		conditions = Subnormal
	}
	if class == divExactClass {
		return float64WithSign(b, negative), conditions, work
	}
	guard, sticky := class.guardSticky()
	up := contextRoundUp(mode, negative, guard, sticky, uint32(b&1))
	if up {
		b++
		if b == binary64Top {
			f, conditions = float64Overflow(mode, negative)
			return f, conditions, work
		}
	}
	conditions |= Inexact | Rounded | roundingDirection(up, negative)
	if conditions&Subnormal != 0 {
		conditions |= Underflow
	}
	return float64WithSign(b, negative), conditions, work
}

// binary64Place locates a nonzero |d| among the nonnegative doubles: index
// is the largest bit pattern whose value is at most |d| (binary64Top when
// |d| ≥ 2^1024), and class places |d| against that double and the midpoint
// above it.
type binary64Place struct {
	index uint64
	class divHalf
}

// float64Pow10 holds 10^0 through 10^22, the powers of ten that binary64
// represents exactly.
var float64Pow10 = [23]float64{
	1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11,
	1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22,
}

// float64Fives holds 5^0 through 5^27 (every power of five fitting in uint64).
var float64Fives = [28]uint64{
	1, 5, 25, 125, 625, 3_125, 15_625, 78_125, 390_625, 1_953_125, 9_765_625, 48_828_125,
	244_140_625, 1_220_703_125, 6_103_515_625, 30_517_578_125, 152_587_890_625,
	762_939_453_125, 3_814_697_265_625, 19_073_486_328_125, 95_367_431_640_625,
	476_837_158_203_125, 2_384_185_791_015_625,
	11_920_928_955_078_125, 59_604_644_775_390_625, 298_023_223_876_953_125,
	1_490_116_119_384_765_625, 7_450_580_596_923_828_125,
}

// binary64PlaceSmall places a one-word coefficient w < 2^53 at an exponent
// −22 ≤ e ≤ 22: w and 10^|e| are both exact doubles, so one IEEE division or
// multiplication is the nearest double f = m·2^x of w·10^e, and one 128-bit
// integer comparison places the exact value against f (and against the
// midpoint for e > 0, where 5^e·w can reach 54+ bits). ok is false for every
// other shape.
func (d Decimal) binary64PlaceSmall() (binary64Place, bool) {
	w, e := d.words.lo, d.exponent()
	if d.slow != nil || d.words.hi != 0 || w-1 >= 1<<53-1 || e > 22 || e < -22 {
		return binary64Place{}, false
	}
	if e == 0 {
		return binary64Place{index: math.Float64bits(float64(w)), class: divExactClass}, true
	}
	if e < 0 {
		k := uint(-e)
		b := math.Float64bits(float64(w) / float64Pow10[k])
		m := b&(1<<52-1) | 1<<52
		s := 1075 - int(b>>52) - int(k) // f·10^k = m·5^k / 2^s
		if s < 1 || s > 127 {
			return binary64Place{}, false // unreachable: 2 ≤ s ≤ 105
		}
		phi, plo := bits.Mul64(m, float64Fives[k]) // m·5^k
		var whi, wlo uint64                        // w·2^s
		if s < 64 {
			whi, wlo = w>>(64-uint(s)), w<<uint(s)
		} else {
			whi = w << (uint(s) - 64)
		}
		switch {
		case phi == whi && plo == wlo:
			return binary64Place{index: b, class: divExactClass}, true
		case phi < whi || phi == whi && plo < wlo:
			return binary64Place{index: b, class: divBelow}, true
		}
		return binary64Place{index: b - 1, class: divAbove}, true
	}
	k := uint(e)
	b := math.Float64bits(float64(w) * float64Pow10[k])
	s := int(b>>52) - 1075 - int(k) // f / 2^k = m·2^s vs w·5^k
	if s <= 0 {
		return binary64Place{index: b, class: divExactClass}, true
	}
	m := b&(1<<52-1) | 1<<52
	phi, plo := bits.Mul64(w, float64Fives[k]) // w·5^k
	mhi, mlo := m>>(64-uint(s)), m<<uint(s)    // m·2^s (1 ≤ s ≤ 53)
	if mhi == phi && mlo == plo {
		return binary64Place{index: b, class: divExactClass}, true
	}
	if mhi < phi || mhi == phi && mlo < plo {
		// f < |d|: check if |d| is exactly at the midpoint above f (half = 2^(s-1)).
		dlo, borrow := bits.Sub64(plo, mlo, 0)
		dhi := phi - mhi - borrow
		if dhi == 0 && dlo == uint64(1)<<uint(s-1) {
			return binary64Place{index: b, class: divHalfClass}, true
		}
		return binary64Place{index: b, class: divBelow}, true
	}
	// f > |d|: floor is b-1; check if |d| is exactly at the midpoint below f.
	dlo, borrow := bits.Sub64(mlo, plo, 0)
	dhi := mhi - phi - borrow
	halfShift := uint(s - 1)
	if m == 1<<52 {
		halfShift = uint(s - 2)
	}
	if dhi == 0 && dlo == uint64(1)<<halfShift {
		return binary64Place{index: b - 1, class: divHalfClass}, true
	}
	return binary64Place{index: b - 1, class: divAbove}, true
}

// binary64PlaceEiselLemire places a 1-word nonzero |d| = w·10^q using a single
// 64×64->128 multiply against the high 64 bits of 5^q. Whenever the top
// product lies strictly inside a normal half-ulp cell (99.6% of inputs), it
// returns the exact placement without a two-sided 192-bit enclosure.
func (d Decimal) binary64PlaceEiselLemire() (binary64Place, bool) {
	if d.slow != nil || d.words.hi != 0 {
		return binary64Place{}, false
	}
	w := d.words.lo
	q := int64(d.exponent())
	if w == 0 || q < -342 || q > 308 {
		return binary64Place{}, false
	}
	lz := uint(bits.LeadingZeros64(w))
	entry := tables.Float64Power(int(q - tables.Float64TableMin))
	hi, _ := bits.Mul64(w<<lz, entry[0])
	msb := hi >> 63
	shift := uint(9 + msb)
	mask := uint64(1)<<shift - 1
	lowBits := hi & mask
	if lowBits == 0 || lowBits == mask {
		return binary64Place{}, false
	}
	biasedExp := 1213 + int64(msb) + float64PowerExponent(q) + q - int64(lz)
	if biasedExp < 1 || biasedExp > 2046 {
		return binary64Place{}, false
	}
	mant54 := hi >> shift
	b := uint64(biasedExp-1)<<52 + (mant54 >> 1)
	class := divBelow
	if mant54&1 != 0 {
		class = divAbove
	}
	return binary64Place{index: b, class: class}, true
}

// binary64PlaceGeneral is the reference placement: it searches the bit
// patterns with exact dyadic comparisons.
func (d Decimal) binary64PlaceGeneral() (binary64Place, dyadicWork) {
	c := newDyadicComparer(d)
	// 10^308 < 2^1024 ≤ 10^309, and 10^−325 < 2^−1075.
	if c.adjusted >= 309 || c.adjusted == 308 && c.compare(1, 1024) >= 0 {
		return binary64Place{index: binary64Top, class: divAbove}, c.work
	}
	if c.adjusted <= -326 {
		return binary64Place{class: divBelow}, c.work
	}
	b := c.floorIndex()
	class := divExactClass
	if c.compareIndex(b) != 0 {
		_, m, e := binary64Raw(b)
		switch c.compare(2*m+1, e-1) {
		case -1:
			class = divBelow
		case 0:
			class = divHalfClass
		default:
			class = divAbove
		}
	}
	return binary64Place{index: b, class: class}, c.work
}

// binary64PlaceBounded places |d| from its leading 64 bits or 19 digits
// and the 128-bit power of five, in work independent of the exponent.
// The truncations enclose |d| in lo ≤ |d| ≤ hi, both products
// of at most 192 bits; when lo and hi fall in the same half-ulp cell that
// cell is the answer, and when one cell boundary separates them a single
// exact comparison against it decides. ok is false otherwise, which the
// 2^−59 enclosure width makes unreachable; the caller then takes the
// general path.
func (d Decimal) binary64PlaceBounded() (place binary64Place, work dyadicWork, ok bool) {
	w, sticky, t, q, verdict := binary64Lead(d)
	switch {
	case verdict > 0:
		return binary64Place{index: binary64Top, class: divAbove}, dyadicWork{}, true
	case verdict < 0:
		return binary64Place{class: divBelow}, dyadicWork{}, true
	}
	lo, hi, exact, e := binary64Enclosure(w, sticky, t, q)
	posLo, onLo := binary64Position(lo, e)
	if exact {
		return binary64Settle(posLo, onLo), dyadicWork{}, true
	}
	// lo < |d| < hi strictly: ε > 0 or dropped digits are nonzero.
	posHi, _ := binary64Position(hi, e)
	switch posHi {
	case posLo:
		return binary64Settle(posLo, false), dyadicWork{}, true
	case posLo + 1:
		c := newDyadicComparer(d)
		var cmp int
		if b := posHi >> 1; posHi&1 == 0 {
			cmp = c.compareIndex(b)
		} else {
			_, m, e := binary64Raw(b)
			cmp = c.compare(2*m+1, e-1)
		}
		switch cmp {
		case -1:
			return binary64Settle(posLo, false), c.work, true
		case 0:
			return binary64Settle(posHi, true), c.work, true
		}
		return binary64Settle(posHi, false), c.work, true
	}
	return binary64Place{}, dyadicWork{}, false
}

// binary64Settle turns a half-ulp cell position into a placement: the
// position is 2·index plus 1 above the midpoint, and onBoundary says |d|
// is the cell's lower end.
func binary64Settle(pos uint64, onBoundary bool) binary64Place {
	place := binary64Place{index: min(pos>>1, binary64Top)}
	switch {
	case place.index == binary64Top: // |d| ≥ 2^1024
		place.class = divAbove
	case onBoundary && pos&1 == 0:
		place.class = divExactClass
	case onBoundary:
		place.class = divHalfClass
	case pos&1 == 0:
		place.class = divBelow
	default:
		place.class = divAbove
	}
	return place
}

// binary64Lead reads a nonzero |d| as (w + f)·2^t·10^q with 0 ≤ f < 1 and
// sticky reporting f > 0: an inline coefficient keeps its leading 64 bits,
// a limb coefficient its leading 19 digits. verdict is +1 when |d| ≥
// 2^1024 and −1 when |d| < 2^−1075, both decided by the exponent alone;
// otherwise q lies in the power table.
func binary64Lead(d Decimal) (w uint64, sticky bool, t, q int64, verdict int) {
	if d.slow == nil {
		// Every inline coefficient is below 2^128 < 10^39.
		switch {
		case d.exponent() > 308: // |d| ≥ 10^309
			return 0, false, 0, 0, 1
		case d.exponent() < tables.Float64TableMin: // |d| < 10^(39−364)
			return 0, false, 0, 0, -1
		}
		hi, lo := d.words.hi, d.words.lo
		if hi == 0 {
			return lo, false, 0, int64(d.exponent()), 0
		}
		z := uint(bits.LeadingZeros64(hi))
		return hi<<z | lo>>(64-z), lo<<z != 0, int64(64 - z), int64(d.exponent()), 0
	}
	limbs := d.slowLimbs()
	n := len(limbs)
	a := clampAdjusted(adjusted(&coefficientView{slow: limbs, count: n}, int64(d.exponent())))
	switch {
	case a >= 309:
		return 0, false, 0, 0, 1
	case a <= -326:
		return 0, false, 0, 0, -1
	}
	// Gather leading 19 digits from the top one or two base-10^18 limbs;
	// the rest only feeds sticky.
	i := n - 1
	w = limbs[i]
	digits := int64(limbDigits(limbs[i]))
	if i--; i >= 0 {
		if digits+decimalLimbDigits <= 19 {
			w = w*decimalLimbBase + limbs[i]
			digits += decimalLimbDigits
			i--
		} else {
			keep := 19 - digits
			q, rem := divPow10Word(limbs[i], int(decimalLimbDigits-keep))
			w = w*pow10Words[keep] + q
			sticky = rem != 0
			digits = 19
			i--
		}
	}
	for ; i >= 0 && !sticky; i-- {
		sticky = limbs[i] != 0
	}
	return w, sticky, 0, a - digits + 1, 0
}

func float64WithSign(b uint64, negative bool) float64 {
	if negative {
		b |= 1 << 63
	}
	return math.Float64frombits(b)
}

// float64Overflow is the IEEE 754 §7.4 overflow result for |r∞| above
// MaxFloat64; TiesTowardZero and AwayFromZero overflow to infinity by
// analogy with the nearest modes.
func float64Overflow(mode RoundingMode, negative bool) (float64, Conditions) {
	infinite := true
	switch mode {
	case TowardZero, Exact:
		infinite = false
	case TowardPositiveInfinity:
		infinite = !negative
	case TowardNegativeInfinity:
		infinite = negative
	}
	result := math.MaxFloat64
	if infinite {
		result = math.Inf(1)
	}
	if negative {
		result = -result
	}
	return result, Overflow | Inexact | Rounded | roundingDirection(infinite, negative)
}

// floorIndex returns the largest index b ≤ 0x7FEFFFFFFFFFFFFF with
// v(b) ≤ |d|, for 0 < |d| < 2^1024. It starts from a float estimate and
// gallops then bisects on exact comparisons, so the estimate affects only
// the number of comparisons.
func (c *dyadicComparer) floorIndex() uint64 {
	const top = binary64Top - 1
	b := min(math.Float64bits(c.estimate()), top)
	if c.compareIndex(b) >= 0 {
		// Gallop up to a bound whose value exceeds |d|; binary64Top does.
		low, step := b, uint64(1)
		high := uint64(binary64Top)
		for {
			probe := low + step
			if probe >= binary64Top {
				break
			}
			if c.compareIndex(probe) < 0 {
				high = probe
				break
			}
			low, step = probe, step*2
		}
		return c.bisect(low, high)
	}
	// Gallop down to an index whose value is at most |d|; index 0 (zero) is.
	high, step := b, uint64(1)
	low := uint64(0)
	for step <= high {
		probe := high - step
		if c.compareIndex(probe) >= 0 {
			low = probe
			break
		}
		high, step = probe, step*2
	}
	return c.bisect(low, high)
}

// bisect narrows v(low) ≤ |d| < v(high) to adjacent indices.
func (c *dyadicComparer) bisect(low, high uint64) uint64 {
	for high-low > 1 {
		mid := low + (high-low)/2
		if c.compareIndex(mid) >= 0 {
			low = mid
		} else {
			high = mid
		}
	}
	return low
}

// estimate approximates |d| from its leading 19 digits; the decimal
// exponent is already bounded to the binary64 decades, and each
// math.Pow10 factor stays finite and nonzero.
func (c *dyadicComparer) estimate() float64 {
	var lead uint64
	digits := 0
	cursor := newDigitCursor(&c.view)
	for digits < 19 {
		digit, ok := cursor.next()
		if !ok {
			break
		}
		lead = lead*10 + uint64(digit)
		digits++
	}
	scale := int(c.adjusted) - digits + 1
	value := float64(lead)
	switch {
	case scale < -300:
		value = value * 1e-300 * math.Pow10(scale+300)
	case scale > 300:
		value = value * 1e300 * math.Pow10(scale-300)
	default:
		value *= math.Pow10(scale)
	}
	return value
}

// CompareFloat64 orders d against the exact binary rational of f without
// converting either: −1, 0 or +1 as d is less than, equal to or greater
// than f. ±0 equals every zero, +Inf exceeds every Decimal and −Inf is
// below every Decimal; NaN is unordered and returns ErrInvalidOperation.
// The float nearest 0.1 exceeds the decimal 0.1.
func CompareFloat64(d Decimal, f float64) (int, error) {
	cmp, _, err := d.compareFloat64Work(f)
	return cmp, err
}

// compareFloat64Work is CompareFloat64 that also reports the exact dyadic
// comparisons it spent.
func (d Decimal) compareFloat64Work(f float64) (int, dyadicWork, error) {
	switch {
	case math.IsNaN(f):
		return 0, dyadicWork{}, newError("CompareFloat64", ErrInvalidOperation)
	case math.IsInf(f, 1):
		return -1, dyadicWork{}, nil
	case math.IsInf(f, -1):
		return 1, dyadicWork{}, nil
	}
	negative, m, e := binary64Parts(f)
	switch {
	case m == 0 && d.isZero():
		return 0, dyadicWork{}, nil
	case d.isZero():
		if negative {
			return 1, dyadicWork{}, nil
		}
		return -1, dyadicWork{}, nil
	case m == 0 || d.negative() != negative:
		if d.negative() {
			return -1, dyadicWork{}, nil
		}
		return 1, dyadicWork{}, nil
	}
	var cmp int
	var work dyadicWork
	place, ok := d.binary64PlaceSmall()
	if !ok {
		place, ok = d.binary64PlaceEiselLemire()
	}
	if ok {
		// |d| lies in [v(index), v(index+1)) and equals v(index) only in
		// the exact class; bit patterns order the nonnegative doubles.
		magnitude := math.Float64bits(f) &^ (1 << 63)
		switch {
		case magnitude > place.index:
			cmp = -1
		case magnitude < place.index || place.class != divExactClass:
			cmp = 1
		}
	} else {
		cmp, work = d.compareBinary64(m, e)
	}
	if d.negative() {
		cmp = -cmp
	}
	return cmp, work, nil
}

// compareBinary64 returns sign(|d| − m·2^e) for nonzero d and 0 < m <
// 2^53 from d's 192-bit enclosure, with one exact comparison only when the
// enclosure contains the point.
func (d Decimal) compareBinary64(m uint64, e int64) (int, dyadicWork) {
	w, sticky, t, q, verdict := binary64Lead(d)
	if verdict != 0 { // beyond every double's magnitude
		return verdict, dyadicWork{}
	}
	lo, hi, exact, scale := binary64Enclosure(w, sticky, t, q)
	low := binary64CompareScaled(lo, scale, m, e)
	switch {
	case exact:
		return low, dyadicWork{}
	case low >= 0: // |d| > lo ≥ the point
		return 1, dyadicWork{}
	case binary64CompareScaled(hi, scale, m, e) <= 0:
		return -1, dyadicWork{}
	}
	c := newDyadicComparer(d)
	return c.compare(m, e), c.work
}

// float64PowerExponent is s with 5^q = (M + ε)·2^s for the table entry M:
// ⌊q·log2 5⌋ − 127, where ⌊q·log2 10⌋ = ⌊217706·q/2^16⌋ over the table.
func float64PowerExponent(q int64) int64 {
	return (q*217706)>>16 - q - 127
}

// float64PowerExact reports that the table entry for q is all of 5^q:
// 5^55 < 2^128 < 5^56.
func float64PowerExact(q int64) bool {
	return q >= 0 && q <= 55
}

// binary64Enclosure returns lo ≤ (w + f)·2^t·10^q ≤ hi as 192-bit
// multiples of 2^e. exact reports lo equal to the value, which needs both
// f = 0 and an exact power (5^q < 2^128, q ≥ 0); otherwise both bounds
// are strict. The width is below 2^−59 of the value.
func binary64Enclosure(w uint64, sticky bool, t, q int64) ([3]uint64, [3]uint64, bool, int64) {
	entry := tables.Float64Power(int(q - tables.Float64TableMin))
	mhi, mlo := entry[0], entry[1]
	h0, l0 := bits.Mul64(w, mlo)
	h1, l1 := bits.Mul64(w, mhi)
	mid, c := bits.Add64(h0, l1, 0)
	lo0, lo1, lo2 := l0, mid, h1+c
	e := float64PowerExponent(q) + q + t
	exactPower := float64PowerExact(q)
	if exactPower && !sticky {
		return [3]uint64{lo0, lo1, lo2}, [3]uint64{lo0, lo1, lo2}, true, e
	}
	hi0, hi1, hi2 := lo0, lo1, lo2
	if !exactPower { // the table entry is truncated: 5^q < (M + 1)·2^s, so w·(M + 1) = lo + w
		var carry uint64
		hi0, carry = bits.Add64(hi0, w, 0)
		hi1, carry = bits.Add64(hi1, 0, carry)
		hi2 += carry
	}
	if sticky { // f < 1 adds less than one more (M + 1) (or M when exact)
		var carry uint64
		if !exactPower {
			carry = 1
		}
		hi0, carry = bits.Add64(hi0, mlo, carry)
		hi1, carry = bits.Add64(hi1, mhi, carry)
		hi2 += carry
	}
	return [3]uint64{lo0, lo1, lo2}, [3]uint64{hi0, hi1, hi2}, false, e
}

func bitLen192(x [3]uint64) int {
	switch {
	case x[2] != 0:
		return 128 + bits.Len64(x[2])
	case x[1] != 0:
		return 64 + bits.Len64(x[1])
	}
	return bits.Len64(x[0])
}

// binary64Position returns the half-ulp cell of v = x·2^e > 0 as 2·b + r:
// b is the largest bit pattern whose value is at most v and r is 1 when v
// lies at or above the midpoint over it. onBoundary reports v at the
// cell's lower end, a double or a midpoint. Every v ≥ 2^1024 is the cell
// 2·binary64Top.
func binary64Position(x [3]uint64, e int64) (pos uint64, onBoundary bool) {
	l := int64(bitLen192(x)) + e // 2^(l−1) ≤ v < 2^l
	if l > 1024 {
		return 2 * binary64Top, false
	}
	ulp := max(l-53, -1074)
	shift := ulp - 1 - e // cell = ⌊x/2^shift⌋ < 2^54
	var cell uint64
	switch {
	case shift <= 0: // then x < 2^54
		cell, onBoundary = x[0]<<uint(-shift), true
	case shift >= 192:
		cell = 0
	default:
		k, r := shift/64, uint(shift%64)
		switch k {
		case 0:
			cell = x[0] >> r
			if r > 0 {
				cell |= x[1] << (64 - r)
			}
			onBoundary = x[0]&(1<<r-1) == 0
		case 1:
			cell = x[1] >> r
			if r > 0 {
				cell |= x[2] << (64 - r)
			}
			onBoundary = x[0] == 0 && x[1]&(1<<r-1) == 0
		default:
			cell = x[2] >> r
			onBoundary = x[0]|x[1] == 0 && x[2]&(1<<r-1) == 0
		}
	}
	b := uint64(ulp+1074)<<52 + cell>>1
	return 2*b + cell&1, onBoundary
}

// binary64CompareScaled returns sign(x·2^ex − m·2^em) for x ≥ 2^127 and
// 0 < m < 2^64.
func binary64CompareScaled(x [3]uint64, ex int64, m uint64, em int64) int {
	nx, nm := bitLen192(x), bits.Len64(m)
	if lx, lm := int64(nx)+ex, int64(nm)+em; lx != lm {
		if lx < lm {
			return -1
		}
		return 1
	}
	var y [3]uint64
	shift := nx - nm
	k, r := shift/64, uint(shift%64)
	y[k] = m << r
	if r > 0 && k < 2 {
		y[k+1] = m >> (64 - r)
	}
	for i := 2; i >= 0; i-- {
		if x[i] != y[i] {
			if x[i] < y[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}
