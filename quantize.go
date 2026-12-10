// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/limbs"
)

// Quantize rounds to an explicit stored exponent under the selected mode.
func (d Decimal) Quantize(targetExponent int32, mode RoundingMode) (Decimal, Conditions, error) {
	if mode > Exact {
		return quantizeInvalidMode("Quantize")
	}
	diff := int64(d.exponent()) - int64(targetExponent)
	if diff == 0 {
		return d, 0, nil
	}
	if d.slow == nil && d.words.hi == 0 {
		w := d.words.lo
		if w == 0 {
			return zeroDecimal(targetExponent), 0, nil
		}
		if diff > 0 {
			if diff <= 19 {
				hi, lo := bits.Mul64(w, pow10Words[diff&31])
				return inlineDecimal(uint128{lo, hi}, targetExponent, d.negative()), 0, nil
			}
		} else if diff >= -19 {
			cut := int(-diff) & 31
			q, rem := divPow10Word(w, cut)
			if rem == 0 {
				return inlineDecimal(uint128{lo: q}, targetExponent, d.negative()), Rounded, nil
			}
			if mode == Exact {
				return contextExactRefusal("Quantize")
			}
			half := pow10Words[cut] >> 1
			neg := d.negative()
			var up bool
			switch mode {
			case TiesToEven:
				_, borrow := bits.Sub64(half, rem+(q&1), 0)
				up = borrow != 0
			case TiesAwayFromZero:
				up = rem >= half
			default:
				guard, sticky := uint32(1), false
				if rem >= half {
					guard, sticky = 5, rem > half
				}
				up = contextRoundUp(mode, neg, guard, sticky, uint32(q&1))
			}
			events := Rounded | Inexact | roundingDirection(up, neg)
			if up {
				q++
			}
			if q == 0 {
				return zeroDecimal(targetExponent), events, nil
			}
			return inlineDecimal(uint128{lo: q}, targetExponent, neg), events, nil
		}
	}
	return d.quantizeWideOrSlow(targetExponent, mode)
}

//go:noinline
func (d Decimal) quantizeWideOrSlow(targetExponent int32, mode RoundingMode) (Decimal, Conditions, error) {
	if d.slow == nil {
		if d.words.lo|d.words.hi == 0 {
			return zeroDecimal(targetExponent), 0, nil
		}
		if result, events, refused, ok := inlineQuantize(d, targetExponent, mode); ok {
			if refused {
				return contextExactRefusal("Quantize")
			}
			return result, events, nil
		}
	}
	return d.quantizeFallback(targetExponent, mode, "Quantize")
}

// Round rounds d to places decimal places under mode (an intuitive complement
// to Quantize with targetExponent = -places). Positive places keeps fractional
// digits (Round(2, TiesAwayFromZero) rounds to cents); zero rounds to an
// integer; negative places rounds to powers of ten (Round(-2, ...) rounds to
// hundreds). places == math.MinInt32 returns ErrExponentRange.
func (d Decimal) Round(places int32, mode RoundingMode) (Decimal, error) {
	if places == math.MinInt32 {
		return Decimal{}, newError("Round", ErrExponentRange)
	}
	if mode > Exact {
		return Decimal{}, newError("Round", ErrInvalidContext)
	}
	target := -places
	if d.exponent() == target {
		return d, nil
	}
	if d.slow == nil {
		if d.words.lo|d.words.hi == 0 {
			return zeroDecimal(target), nil
		}
		if result, _, refused, ok := inlineQuantize(d, target, mode); ok {
			if refused {
				return Decimal{}, conditionError("Round", Inexact, "")
			}
			return result, nil
		}
	}
	result, _, err := d.quantizeFallback(target, mode, "Round")
	return result, err
}

// Quantize rounds d to an explicit stored exponent under c.
func (c Context) Quantize(d Decimal, targetExponent int32) (Decimal, Conditions, error) {
	return d.quantize(targetExponent, c, c.limits(), "Context.Quantize")
}

// Round rounds d to places decimal places under c (targetExponent = -places).
// places == math.MinInt32 returns ErrExponentRange.
func (c Context) Round(d Decimal, places int32) (Decimal, Conditions, error) {
	if places == math.MinInt32 {
		return contextFailure("Context.Round", ErrExponentRange)
	}
	return d.quantize(-places, c, c.limits(), "Context.Round")
}

//go:noinline
func (d Decimal) quantizeFallback(targetExponent int32, mode RoundingMode, op string) (Decimal, Conditions, error) {
	return d.quantizeLimbs(targetExponent, Context{rounding: mode}, limits{}, op)
}

// RoundToIntegral rounds d to stored exponent zero under c.
func (c Context) RoundToIntegral(d Decimal) (Decimal, Conditions, error) {
	return d.quantize(0, c, c.limits(), "Context.RoundToIntegral")
}

func quantizeInvalidMode(op string) (Decimal, Conditions, error) {
	return Decimal{}, 0, newError(op, ErrInvalidContext)
}

// quantizeTariff is the Quantize charge, shared by quantizeLimbs
// and the estimators, for d digits at difference k = e − t.
// Growing (k > 0) charges and produces d + k digits; an equal exponent
// charges 1 and keeps d. Shrinking by c = −k precharges base d when c ≤ d
// (else 1), then charges base + length, where length is d − c digits plus
// one for an all-nines round-up carry when c < d, one digit when c = d, and
// a flat 2 with one digit when c > d.
func quantizeTariff(digits quantizeCount, difference int64, carry bool) (base, work, length quantizeCount) {
	one := quantizeCount{lo: 1}
	switch {
	case difference > 0:
		length = digits.addUint(uint64(difference))
		return one, length, length
	case difference == 0:
		return one, one, digits
	}
	cut := uint64(-difference)
	switch digits.cmpUint(cut) {
	case 1:
		length = digits.subUint(cut)
		if carry {
			length = length.addUint(1)
		}
		return digits, digits.add(length), length
	case 0:
		return digits, digits.add(one), one
	}
	return one, quantizeCount{lo: 2}, one
}

// quantizeCount is a two-word nonnegative digit/work count. A 64-bit slice
// can have a representable limb count but more than uint64 decimal digits.
type quantizeCount struct{ hi, lo uint64 }

func quantizeCountOf(v *coefficientView) quantizeCount {
	hi, lo := bits.Mul64(uint64(v.count-1), decimalLimbDigits)
	lo, carry := bits.Add64(lo, uint64(limbDigits(v.limb(v.count-1))), 0)
	return quantizeCount{hi + carry, lo}
}

func (c quantizeCount) add(other quantizeCount) quantizeCount {
	lo, carry := bits.Add64(c.lo, other.lo, 0)
	return quantizeCount{c.hi + other.hi + carry, lo}
}

func (c quantizeCount) addUint(n uint64) quantizeCount {
	lo, carry := bits.Add64(c.lo, n, 0)
	return quantizeCount{c.hi + carry, lo}
}

func (c quantizeCount) subUint(n uint64) quantizeCount {
	lo, borrow := bits.Sub64(c.lo, n, 0)
	return quantizeCount{c.hi - borrow, lo}
}

func (c quantizeCount) cmpUint(n uint64) int {
	if c.hi != 0 || c.lo > n {
		return 1
	}
	if c.lo < n {
		return -1
	}
	return 0
}

func quantizeAdmitted(limit uint64, n quantizeCount) bool {
	return limit == 0 || n.cmpUint(limit) <= 0
}

func quantizePhysicalCount(n quantizeCount, op string) (int, error) {
	if n.hi >= decimalLimbDigits {
		return 0, newError(op, ErrInsufficientStorage)
	}
	count, rem := bits.Div64(n.hi, n.lo, decimalLimbDigits)
	if rem != 0 {
		count++
	}
	return arithmeticPhysicalLimbCount(count, op)
}

func quantizeDigit(v *coefficientView, position uint64) uint32 {
	group := position / decimalLimbDigits
	if group >= uint64(v.count) {
		return 0
	}
	place := int(position % decimalLimbDigits)
	limb := v.limb(int(group))
	if place != 0 {
		limb, _ = divPow10Word(limb, place)
	}
	return uint32(limb % 10)
}

func quantizeDiscard(v *coefficientView, k uint64) (guard uint32, sticky bool, retainedLow uint32) {
	guard = quantizeDigit(v, k-1)
	group, place := (k-1)/decimalLimbDigits, int((k-1)%decimalLimbDigits)
	for i := range group {
		if v.limb(int(i)) != 0 {
			sticky = true
			break
		}
	}
	if place != 0 {
		if _, rem := divPow10Word(v.limb(int(group)), place); rem != 0 {
			sticky = true
		}
	}
	retainedLow = quantizeDigit(v, k)
	return
}

func quantizeAllNines(v *coefficientView, k uint64) bool {
	first, place := k/decimalLimbDigits, int(k%decimalLimbDigits)
	for index := first; index < uint64(v.count); index++ {
		limb := v.limb(int(index))
		width := uint32(decimalLimbDigits)
		if index == uint64(v.count-1) {
			width = limbDigits(limb)
		}
		if index == first && place != 0 {
			limb, _ = divPow10Word(limb, place)
			width -= uint32(place)
		}
		maximum := decimalLimbBase - 1
		if width < decimalLimbDigits {
			maximum = pow10Words[width] - 1
		}
		if limb != maximum {
			return false
		}
	}
	return true
}

func (d Decimal) quantize(target int32, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	if ctx.rounding > Exact {
		return quantizeInvalidMode(op)
	}
	if d.slow == nil && (budget.MaxWork == 0 || budget.MaxWork >= 1) && !d.isZero() && (!ctx.guarded() || quantizeTargetStorable(target, &ctx)) {
		if result, events, refused, ok := inlineQuantize(d, target, ctx.rounding); ok {
			if refused {
				return contextExactRefusal(op)
			}
			if ctx.precision == 0 {
				if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
					return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
				}
				return contextOutcome(result, events, ctx.traps, op)
			}
			if fits, subnormal := quantizeInlineFits(result, target, &ctx); fits {
				if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
					return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
				}
				return contextOutcome(result, events|subnormal, ctx.traps, op)
			}
		}
	}
	return d.quantizeLimbs(target, ctx, budget, op)
}

// quantizeTargetStorable is quantizeLimbs' first refusal, negated: a guarded
// context stores only targets in [Etiny, Emax].
func quantizeTargetStorable(target int32, ctx *Context) bool {
	if !ctx.guarded() {
		return true
	}
	etiny := int64(ctx.emin) - int64(ctx.precision-1)
	return int64(target) >= etiny && target <= ctx.emax
}

// quantizeInlineFits applies quantizeLimbs' precision and guard checks to
// an inline rounded result at a storable target, whose digit count is the
// general path's planned length: it reports whether the result is
// publishable, and Subnormal for a nonzero result below Emin. A result
// that does not fit is the general path's ErrInvalidOperation.
func quantizeInlineFits(result Decimal, target int32, ctx *Context) (fits bool, subnormal Conditions) {
	zero := result.isZero()
	length := uint64(1)
	if !zero {
		length = inlineDigits(result.words)
	}
	if ctx.precision != 0 && length > uint64(ctx.precision) {
		return false, 0
	}
	if ctx.guarded() && !zero {
		if length > uint64(int64(ctx.emax)-int64(target)+1) {
			return false, 0
		}
		if threshold := int64(ctx.emin) - int64(target) + 1; threshold > 0 && length < uint64(threshold) {
			subnormal = Subnormal
		}
	}
	return true, subnormal
}

// quantizeLimbs is the general target-rounding path; it owns every guard,
// precision and budget check.
func (d Decimal) quantizeLimbs(target int32, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	if ctx.guarded() {
		etiny := int64(ctx.emin) - int64(ctx.precision-1)
		if int64(target) < etiny || target > ctx.emax {
			return contextFailure(op, ErrInvalidOperation)
		}
	}
	if d.isZero() {
		one := quantizeCount{lo: 1}
		if !quantizeAdmitted(budget.MaxWork, one) {
			return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
		}
		if !quantizeAdmitted(budget.MaxDigits, one) {
			return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
		}
		return zeroDecimal(target), 0, nil
	}
	v := coefficientViewOf(d)
	digits := quantizeCountOf(&v)
	difference := int64(d.exponent()) - int64(target)
	base, work, length := quantizeTariff(digits, difference, false)
	var retained quantizeCount
	var cut uint64
	var grow, shrink, zero, roundUp, carryTop bool
	var events Conditions
	switch {
	case difference > 0:
		grow = true
	case difference < 0:
		shrink = true
		cut = uint64(-difference)
	}
	if !quantizeAdmitted(budget.MaxWork, base) {
		return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
	}
	if shrink {
		events = Rounded | Inexact
		var guard, low uint32
		sticky := true
		if digits.cmpUint(cut) >= 0 {
			guard, sticky, low = quantizeDiscard(&v, cut)
			if guard == 0 && !sticky {
				events = Rounded
			}
		}
		if ctx.rounding == Exact && events&Inexact != 0 {
			return contextExactRefusal(op)
		}
		roundUp = contextRoundUp(ctx.rounding, d.negative(), guard, sticky, low)
		if events&Inexact != 0 {
			events |= roundingDirection(roundUp, d.negative())
		}
		if digits.cmpUint(cut) > 0 {
			retained = digits.subUint(cut)
			carryTop = roundUp && quantizeAllNines(&v, cut)
			_, work, length = quantizeTariff(digits, difference, carryTop)
		} else {
			zero = !roundUp
		}
	}
	if ctx.precision != 0 && length.cmpUint(uint64(ctx.precision)) > 0 {
		return contextFailure(op, ErrInvalidOperation)
	}
	if ctx.guarded() && !zero {
		if length.cmpUint(uint64(int64(ctx.emax)-int64(target)+1)) > 0 {
			return contextFailure(op, ErrInvalidOperation)
		}
		threshold := int64(ctx.emin) - int64(target) + 1
		if threshold > 0 && length.cmpUint(uint64(threshold)) < 0 {
			events |= Subnormal
		}
	}
	if !quantizeAdmitted(budget.MaxDigits, length) {
		return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
	}
	if !quantizeAdmitted(budget.MaxWork, work) {
		return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
	}
	count, err := quantizePhysicalCount(length, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	if zero {
		return contextOutcome(zeroDecimal(target), events, ctx.traps, op)
	}
	if !grow && !shrink {
		return contextOutcome(d, events, ctx.traps, op)
	}
	fill := func(out []uint64) {
		switch {
		case grow:
			stream := newShiftStream(&v, uint64(difference))
			for i := range out {
				out[i] = stream.next(uint64(i))
			}
		case carryTop:
			place, remainder := bits.Div64(retained.hi, retained.lo, decimalLimbDigits)
			out[int(place)] = pow10Words[remainder]
		case retained.hi == 0 && retained.lo == 0:
			if roundUp {
				out[0] = 1
			}
		default:
			shiftLimbsRight(out, v.limbs(), cut)
			if roundUp {
				for i := range out {
					if out[i]++; out[i] < decimalLimbBase {
						break
					}
					out[i] = 0
				}
			}
		}
	}
	if length.cmpUint(38) <= 0 {
		var inline [3]uint64
		out := inline[:count]
		fill(out)
		return contextOutcome(publishInlineArithmetic(out, target, d.negative()), events, ctx.traps, op)
	}
	if err := publishAllocCheck(budget, length.lo, uint64(count), op); err != nil {
		return Decimal{}, 0, err
	}
	if count <= slowStackLimbs {
		var scratch [slowStackLimbs]uint64
		out := scratch[:count]
		fill(out)
		return contextOutcome(publishScratch(out, target, d.negative()), events, ctx.traps, op)
	}
	out := make([]uint64, count)
	fill(out)
	return contextOutcome(publishOwned(out, target, d.negative()), events, ctx.traps, op)
}

// shiftLimbsRight writes ⌊src/10^cut⌋ into dst (caller-zeroed beyond the
// returned length) and returns the number of limbs written.
func shiftLimbsRight(dst, src []uint64, cut uint64) int {
	whole, part := int(cut/decimalLimbDigits), int(cut%decimalLimbDigits)
	if whole >= len(src) {
		return 0
	}
	kept := min(len(dst), len(src)-whole)
	if part == 0 {
		copy(dst[:kept], src[whole:whole+kept])
		return kept
	}
	scale := pow10Words[decimalLimbDigits-part]
	prevHi, _ := divPow10Word(src[whole], part)
	for i := range kept {
		var nextLo, nextHi uint64
		if whole+i+1 < len(src) {
			pHi, pLo := bits.Mul64(src[whole+i+1], scale)
			nextHi, nextLo = limbs.DivBase128(pHi, pLo)
		}
		dst[i] = prevHi + nextLo
		prevHi = nextHi
	}
	return kept
}
