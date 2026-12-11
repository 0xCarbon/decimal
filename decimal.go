// SPDX-License-Identifier: Apache-2.0

package decimal

import "math/bits"

// uint128 is the comparable unsigned inline coefficient, low word first.
// Struct fields allow the compiler to assign both words to registers.
type uint128 struct{ lo, hi uint64 }

// signExponent packs metadata into one uint64:
//   - bits 0..31:  int32 exponent
//   - bits 32..60: 29-bit slow limb count (base-10^18 uint64 limbs; 0 for inline)
//   - bit  61:     reduced hint bit
//   - bit  62:     reserved 0
//   - bit  63:     sign bit (1 for negative)
type signExponent uint64

const (
	decimalExponentMask signExponent = 0xFFFF_FFFF
	decimalSlowLenShift              = 32
	decimalSlowLenMax                = (1 << 29) - 1
	decimalSlowLenMask  signExponent = decimalSlowLenMax << decimalSlowLenShift
	decimalReducedBit   signExponent = 1 << 61
	decimalSignBit      signExponent = 1 << 63
)

// packSignExponent is branchless: the 0/1 select of negative lowers to a
// flag move, shifted to bit 63.
func packSignExponent(exponent int32, negative bool) signExponent {
	var sign signExponent
	if negative {
		sign = 1
	}
	return signExponent(uint32(exponent)) | sign<<63
}

func packSlowMeta(exponent int32, slowLen int, negative bool) signExponent {
	return packSignExponent(exponent, negative) | signExponent(uint64(slowLen))<<decimalSlowLenShift
}

func (m signExponent) exponent() int32 { return int32(uint32(m)) }
func (m signExponent) slowLen() int    { return int((m & decimalSlowLenMask) >> decimalSlowLenShift) }
func (m signExponent) reduced() bool   { return m&decimalReducedBit != 0 }
func (m signExponent) negative() bool  { return int64(m) < 0 }

func inlineDecimal(words uint128, exponent int32, negative bool) Decimal {
	return Decimal{words: words, meta: packSignExponent(exponent, negative && words.lo|words.hi != 0)}
}

func zeroDecimal(exponent int32) Decimal {
	return Decimal{meta: packSignExponent(exponent, false)}
}

func (d Decimal) exponent() int32 { return d.meta.exponent() }
func (d Decimal) negative() bool  { return d.meta.negative() }

func (d Decimal) withExponent(exponent int32) Decimal {
	d.meta = (d.meta &^ (decimalExponentMask | decimalReducedBit)) | signExponent(uint32(exponent))
	return d
}

func (d Decimal) withNegative(negative bool) Decimal {
	d.meta &^= decimalSignBit
	if negative && !d.isZero() {
		d.meta |= decimalSignBit
	}
	return d
}

func (d Decimal) negated() Decimal {
	if !d.isZero() {
		d.meta ^= decimalSignBit
	}
	return d
}

// slowStackLimbs is the stack scratch size for small slow-band builders
// (8 base-10^18 limbs = 144 decimal digits, 64 bytes on stack).
const slowStackLimbs = 8

// conversionScratchLimbs is the stack scratch of byte-envelope conversions.
const conversionScratchLimbs = slowStackLimbs

// publishScratch publishes base-10^18 limbs the caller keeps as scratch:
// inline below 2^128, otherwise copied into a single noscan []uint64 slice.
// It never retains limbs.
func publishScratch(s []uint64, exponent int32, negative bool) Decimal {
	s = trimLimbs(s)
	if d, ok := publishInline(s, exponent, negative); ok {
		return d
	}
	owned := make([]uint64, len(s))
	copy(owned, s)
	return makeSlowDecimal(owned, exponent, negative)
}

// publishOwned publishes base-10^18 limbs the caller hands over: inline below
// 2^128, otherwise directly referencing the caller's single noscan []uint64
// allocation with zero additional heap allocation.
func publishOwned(s []uint64, exponent int32, negative bool) Decimal {
	s = trimLimbs(s)
	if d, ok := publishInline(s, exponent, negative); ok {
		return d
	}
	return makeSlowDecimal(s, exponent, negative)
}

// publishInline returns trimmed base-10^18 limbs as zero or as inline words
// when the value is below 2^128.
func publishInline(s []uint64, exponent int32, negative bool) (Decimal, bool) {
	switch len(s) {
	case 0:
		return zeroDecimal(exponent), true
	case 1:
		return inlineDecimal(uint128{lo: s[0]}, exponent, negative), true
	case 2:
		// s[1]*10^18 + s[0] < 10^36 < 2^128 always fits uint128.
		hi, lo := bits.Mul64(s[1], decimalLimbBase)
		lo, c := bits.Add64(lo, s[0], 0)
		return inlineDecimal(uint128{lo, hi + c}, exponent, negative), true
	case 3:
		if s[2] > 340 {
			return Decimal{}, false
		}
		// Compute (s[2]*10^18 + s[1])*10^18 + s[0] with overflow check.
		hi, lo := bits.Mul64(s[2], decimalLimbBase)
		var c uint64
		lo, c = bits.Add64(lo, s[1], 0)
		hi += c
		c0, pLo := bits.Mul64(lo, decimalLimbBase)
		ov, pHi := bits.Mul64(hi, decimalLimbBase)
		pHi, c1 := bits.Add64(pHi, c0, 0)
		pLo, c2 := bits.Add64(pLo, s[0], 0)
		pHi, c3 := bits.Add64(pHi, 0, c2)
		if ov|c1|c3 != 0 {
			return Decimal{}, false
		}
		return inlineDecimal(uint128{pLo, pHi}, exponent, negative), true
	default:
		return Decimal{}, false
	}
}

// New constructs a decimal from a signed 64-bit coefficient and an int32
// exponent, preserving the requested exponent even for zero.
func New(coefficient int64, exponent int32) Decimal {
	magnitude := uint64(coefficient)
	negative := coefficient < 0
	if negative {
		magnitude = -magnitude // unsigned arithmetic handles MinInt64
	}
	return inlineDecimal(uint128{lo: magnitude}, exponent, negative)
}

// Zero returns the zero value at exponent zero.
func Zero() Decimal { return Decimal{} }

// One returns one at exponent zero.
func One() Decimal { return New(1, 0) }

func (d Decimal) isZero() bool {
	return d.slow == nil && d.words.lo|d.words.hi == 0
}

// Exponent returns the stored base-ten exponent as constructed: the value is
// coefficient × 10^Exponent. It is never normalized, so 1.10 reports -2;
// Reduce is the explicit normalization.
func (d Decimal) Exponent() int32 { return d.exponent() }

// CoefficientDigits returns the number of decimal digits in the stored
// coefficient, counting written trailing zeros. Zero reports one digit.
func (d Decimal) CoefficientDigits() uint64 {
	switch {
	case d.isZero():
		return 1
	case d.slow == nil:
		return inlineDigits(d.words)
	default:
		v := coefficientViewOf(d)
		n, _ := arithmeticDigits(&v) // an addressable limb slice always fits
		return n
	}
}
