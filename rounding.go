// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"
)

// RoundToPrecision rounds d to c's precision under its mode, guards and traps.
// A value that fits within the precision and guards returns unchanged;
// ExactContext (precision 0) is the identity.
func (c Context) RoundToPrecision(d Decimal) (Decimal, Conditions, error) {
	return d.roundToPrecision(c, "Context.RoundToPrecision")
}

// roundToPrecision is GDA plus: context addition of a zero at the value's
// own exponent, so the exact sum is the value in its cohort and the context
// finisher rounds it once.
func (d Decimal) roundToPrecision(ctx Context, op string) (Decimal, Conditions, error) {
	if ctx.rounding > Exact {
		return contextFailure(op, ErrInvalidContext)
	}
	if ctx.precision != 0 {
		budget := ctx.limits()
		if d.slow == nil && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
			if rounded, events, served := contextFinishInline(d, ctx); served {
				if budget.MaxDigits != 0 && rounded.CoefficientDigits() > budget.MaxDigits {
					return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
				}
				if events == 0 {
					return rounded, 0, nil
				}
				return contextOutcome(rounded, events, ctx.traps, op)
			}
		} else if d.slow != nil && ctx.precision <= 38 {
			if rounded, events, served := roundSlowToInline(d, ctx); served {
				return contextOutcome(rounded, events, ctx.traps, op)
			}
		}
	}
	return d.contextAddSub(zeroDecimal(d.exponent()), ctx, op, false, true, nil)
}

// roundSlowToInline rounds a slow Decimal directly to ctx.precision <= 38
// inline digits without constructing a two-operand context stream. Every
// refusal, guard exception, and Exact-mode refusal defers (ok=false) to
// contextAddSub.
func roundSlowToInline(d Decimal, ctx Context) (Decimal, Conditions, bool) {
	limbs := d.slow.limbs
	if uint64(len(limbs)) > math.MaxUint64/18 {
		return Decimal{}, 0, false
	}
	n := limbsDigits(limbs)
	p := uint64(ctx.precision)
	if n <= p {
		return Decimal{}, 0, false
	}
	budget := ctx.limits()
	if budget.MaxDigits|budget.MaxWork != 0 {
		work, ok := contextFinalCharge(n, p)
		if !ok || !budget.admits(p, work) {
			return Decimal{}, 0, false
		}
	}
	cut := n - p
	target := int64(d.exponent()) + int64(cut)
	if target > math.MaxInt32 {
		return Decimal{}, 0, false
	}
	if ctx.guarded() {
		adjusted := int64(d.exponent()) + int64(n) - 1
		if adjusted < int64(ctx.emin) || adjusted > int64(ctx.emax) {
			return Decimal{}, 0, false
		}
	}
	whole := int(cut / 9)
	part := int(cut % 9)
	sticky := false
	var rem, half, keptLow uint64
	if part == 0 {
		for i := range whole - 1 {
			if limbs[i] != 0 {
				sticky = true
				break
			}
		}
		rem = uint64(limbs[whole-1])
		half = decimalLimbBase >> 1
	} else {
		for i := range whole {
			if limbs[i] != 0 {
				sticky = true
				break
			}
		}
		keptLow, rem = divPow10Word(uint64(limbs[whole]), part)
		half = pow10Words[part] >> 1
	}
	inexact := rem != 0 || sticky
	if inexact && ctx.rounding == Exact {
		return Decimal{}, 0, false
	}
	// Assemble the retained p <= 38 digits directly into uint128.
	var q uint128
	start := whole
	if part != 0 {
		start = whole + 1
	}
	for i := len(limbs) - 1; i >= start; i-- {
		if q.hi == 0 {
			hi, lo := bits.Mul64(q.lo, decimalLimbBase)
			lo, c := bits.Add64(lo, uint64(limbs[i]), 0)
			q = uint128{lo, hi + c}
		} else {
			c0, lo := bits.Mul64(q.lo, decimalLimbBase)
			hi := q.hi*decimalLimbBase + c0
			lo, c := bits.Add64(lo, uint64(limbs[i]), 0)
			q = uint128{lo, hi + c}
		}
	}
	if part != 0 {
		scale := pow10Words[9-part]
		if q.hi == 0 {
			hi, lo := bits.Mul64(q.lo, scale)
			lo, c := bits.Add64(lo, keptLow, 0)
			q = uint128{lo, hi + c}
		} else {
			c0, lo := bits.Mul64(q.lo, scale)
			hi := q.hi*scale + c0
			lo, c := bits.Add64(lo, keptLow, 0)
			q = uint128{lo, hi + c}
		}
	}
	events := Rounded
	negative := d.negative()
	if inexact {
		var guard uint32
		switch {
		case rem < half:
			guard, sticky = 1, true
		case rem == half && !sticky:
			guard, sticky = 5, false
		default:
			guard, sticky = 5, true
		}
		up := contextRoundUp(ctx.rounding, negative, guard, sticky, uint32(q.lo&1))
		events |= Inexact | roundingDirection(up, negative)
		if up {
			var carry uint64
			q.lo, carry = bits.Add64(q.lo, 1, 0)
			q.hi += carry
		}
	}
	if q == pow10Wide[p] {
		if target++; target > math.MaxInt32 {
			return Decimal{}, 0, false
		}
		q = pow10Wide[p-1]
	}
	if ctx.guarded() && target+int64(p)-1 > int64(ctx.emax) {
		return Decimal{}, 0, false
	}
	return inlineDecimal(q, int32(target), negative), events, true
}

// RoundToMultiple rounds d to the multiple of m nearest the value under c's
// rounding mode and budget (and traps): r·m where the integer r is decided
// once on the exact rational d/m, never on a truncated quotient, so there is
// no double rounding. The result has m's exponent. m must be positive; zero
// or negative m returns ErrInvalidOperation. Cash rounding of 2.525 to 0.05 is
// 2.50 under TiesToEven and 2.55 under TiesAwayFromZero.
func (c Context) RoundToMultiple(d, m Decimal) (Decimal, Conditions, error) {
	result, events, err := d.roundToMultiple(m, c.rounding, c.limits(), "Context.RoundToMultiple")
	if err != nil {
		return Decimal{}, 0, err
	}
	return contextOutcome(result, events, c.traps, "Context.RoundToMultiple")
}

func (d Decimal) roundToMultiple(m Decimal, mode RoundingMode, budget limits, op string) (Decimal, Conditions, error) {
	if mode <= Exact && !m.negative() && inlineDivShape(d, m) && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		unit := m.withExponent(0)
		if r, events, refused, ok := inlineDivToExponent(d, unit, m.exponent(), mode); ok && !refused {
			if events&Inexact == 0 {
				events = 0
			}
			if r.isZero() {
				if budget.MaxDigits != 0 && 1 > budget.MaxDigits {
					return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
				}
				return zeroDecimal(m.exponent()), events, nil
			}
			if product, ok := inlineMul(r.withExponent(0), unit); ok {
				if budget.MaxDigits != 0 && product.CoefficientDigits() > budget.MaxDigits {
					return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
				}
				return product.withExponent(m.exponent()), events, nil
			}
		}
	}
	return d.roundToMultipleLimbs(m, mode, budget, op)
}

// roundToMultipleLimbs is the general RoundToMultiple path. It owns every
// error, budget charge and refusal.
func (d Decimal) roundToMultipleLimbs(m Decimal, mode RoundingMode, budget limits, op string) (Decimal, Conditions, error) {
	if mode > Exact {
		return quantizeInvalidMode(op)
	}
	if m.isZero() || m.negative() {
		return contextFailure(op, ErrInvalidOperation)
	}
	mv := coefficientViewOf(m)
	dm, ok := arithmeticDigits(&mv)
	if !ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	// The digit envelope is N_r + dm, so a quotient may have
	// at most cap − dm digits. At or below dm digits only a zero quotient
	// fits, which needs |d| < m; otherwise refuse before any scratch.
	quotientBudget := limits{MaxWork: budget.MaxWork, MaxAllocBytes: budget.MaxAllocBytes}
	if limit := budget.MaxDigits; limit != 0 {
		quotientBudget.MaxDigits = limit - min(limit-1, dm)
		if limit <= dm && !d.isZero() {
			dv := coefficientViewOf(d)
			if compareMagnitude(&dv, int64(d.exponent()), &mv, int64(m.exponent())) >= 0 {
				return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
			}
		}
	}
	unit := m.withExponent(0).withNegative(false)
	var stack [divStackLimbs]uint32
	o, events, charge, err := d.divToExponentRound(&stack, unit, m.exponent(), mode, quotientBudget, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	// Only a value change is reported: an integral quotient whose ideal
	// exponent lies below the target is not a rounding.
	if events&Inexact == 0 {
		events = 0
	}
	r := trimLimbs(o.r)
	if len(r) == 0 {
		if err := budget.checkDigits(op, 1, true); err != nil {
			return Decimal{}, 0, err
		}
		if !contextFinalWork(charge, 1, budget.MaxWork) {
			return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
		}
		return zeroDecimal(m.exponent()), events, nil
	}
	nr := limbsDigits(r)
	digits, ok := arithmeticAdd(nr, dm)
	if err := budget.checkDigits(op, digits, ok); err != nil {
		return Decimal{}, 0, err
	}
	if budget.MaxWork != 0 {
		quotientWork, ok1 := contextFinalCharge(charge, nr)
		mulWork, ok2 := mulWorkCharge(nr, dm, digits)
		total, ok3 := arithmeticAdd(quotientWork, mulWork)
		if err := budget.checkWork(op, total, ok1 && ok2 && ok3); err != nil {
			return Decimal{}, 0, err
		}
	}
	quotient := coefficientView{slow: r, count: len(r)}
	count, err := arithmeticPhysicalLimbCount(uint64(len(r)+mv.count), op)
	if err != nil {
		return Decimal{}, 0, err
	}
	negative := d.negative()
	if digits <= 38 {
		var inline [6]uint32
		out := inline[:count]
		if !fillMultiply(out, &quotient, &mv) {
			return contextFailure(op, ErrInsufficientStorage)
		}
		return publishInlineArithmetic(out, m.exponent(), negative), events, nil
	}
	if err := publishAllocCheck(budget, digits, uint64(count), op); err != nil {
		return Decimal{}, 0, err
	}
	if count <= slowSmallLimbs+1 {
		var scratch [slowSmallLimbs + 1]uint32
		out := scratch[:count]
		if !fillMultiply(out, &quotient, &mv) {
			return contextFailure(op, ErrInsufficientStorage)
		}
		return publishScratch(out, m.exponent(), negative), events, nil
	}
	out := make([]uint32, count)
	if !fillMultiply(out, &quotient, &mv) {
		return contextFailure(op, ErrInsufficientStorage)
	}
	return publishOwned(out, m.exponent(), negative), events, nil
}
