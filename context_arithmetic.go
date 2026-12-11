// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"
)

// Add returns a + b rounded once under c.
func (c Context) Add(a, b Decimal) (Decimal, Conditions, error) {
	return a.contextAddSub(b, c, "Context.Add", false, true, nil)
}

// Sub returns a - b rounded once under c.
func (c Context) Sub(a, b Decimal) (Decimal, Conditions, error) {
	return a.contextAddSub(b, c, "Context.Sub", true, true, nil)
}

// Mul returns a * b rounded once under c.
func (c Context) Mul(a, b Decimal) (Decimal, Conditions, error) {
	return a.contextMulDirect(b, c)
}

func (d Decimal) contextMulDirect(other Decimal, ctx Context) (Decimal, Conditions, error) {
	if ctx.precision == 0 {
		result, err := d.multiply(other, ctx.limits(), "Context.Mul")
		return result, 0, err
	}
	var maxWork, maxDigits uint64
	if ctx.budget != nil {
		maxWork = ctx.budget.MaxWork
		maxDigits = ctx.budget.MaxDigits
	}
	if d.slow == nil && other.slow == nil && (maxWork == 0 || maxWork >= 1) {
		e := int64(d.exponent()) + int64(other.exponent())
		if d.words.hi != 0 && other.words.hi != 0 && ctx.precision <= 38 {
			a, b := d.words, other.words
			h00, l00 := bits.Mul64(a.lo, b.lo)
			h01, l01 := bits.Mul64(a.lo, b.hi)
			h10, l10 := bits.Mul64(a.hi, b.lo)
			h11, l11 := bits.Mul64(a.hi, b.hi)
			t, c1 := bits.Add64(h00, l01, 0)
			w1, t := bits.Add64(t, l10, 0)
			c1 += t
			t, c2 := bits.Add64(h01, h10, 0)
			t, c3 := bits.Add64(t, l11, 0)
			w2, t := bits.Add64(t, c1, 0)
			w3 := h11 + c2 + c3 + t
			if rounded, events, ok := contextRoundWideRegs(l00, w1, w2, w3, e, d.negative() != other.negative(), &ctx); ok {
				if maxDigits != 0 && maxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > maxDigits {
					return Decimal{}, 0, budgetError("Context.Mul", AxisDigits, maxDigits)
				}
				if ctx.traps == 0 {
					return rounded, events, nil
				}
				return contextOutcome(rounded, events, ctx.traps, "Context.Mul")
			}
		} else if exact, ok := inlineMul(d, other); ok {
			if rounded, events, served := contextFinishInline(exact, ctx); served {
				if maxDigits != 0 && maxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > maxDigits {
					return Decimal{}, 0, budgetError("Context.Mul", AxisDigits, maxDigits)
				}
				if events == 0 || ctx.traps == 0 {
					return rounded, events, nil
				}
				return contextOutcome(rounded, events, ctx.traps, "Context.Mul")
			}
		} else if !d.isZero() && !other.isZero() {
			w := mulWide(d.words, other.words)
			if rounded, events, ok := contextRoundWideRegs(w[0], w[1], w[2], w[3], e, d.negative() != other.negative(), &ctx); ok {
				if maxDigits != 0 && maxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > maxDigits {
					return Decimal{}, 0, budgetError("Context.Mul", AxisDigits, maxDigits)
				}
				if ctx.traps == 0 {
					return rounded, events, nil
				}
				return contextOutcome(rounded, events, ctx.traps, "Context.Mul")
			}
		}
	}
	return d.contextMulPath(other, ctx, ctx.limits(), "Context.Mul", false)
}

// contextAddSub is the context Add/Sub kernel. Public entry points pass
// reduce=true: at p > 0 the operands are first reduced by
// contextReduceShapes, budgeted or not, and every charge and stream then
// works on the reduced operands. reduce=false keeps the unreduced logical
// plan over the full aligned span; only tests take it, as the general
// reference path the reduction is pinned against. A non-nil charge receives
// the base charge B of the p > 0 plan, budgeted or not, so tests can pin the
// work of unbudgeted calls without timing them; public entry points pass nil.
func (d Decimal) contextAddSub(other Decimal, ctx Context, op string, subtract, reduce bool, charge *uint64) (Decimal, Conditions, error) {
	if ctx.precision == 0 {
		result, err := d.addSub(other, ctx.limits(), op, subtract)
		return result, 0, err
	}
	var maxWork, maxDigits uint64
	if ctx.budget != nil {
		maxWork = ctx.budget.MaxWork
		maxDigits = ctx.budget.MaxDigits
	}
	if d.slow == nil && other.slow == nil && (maxWork == 0 || maxWork >= 1) {
		// Fast zero-operand shortcut for inline operands before aligned
		// arithmetic or general limb streams. If deferred (e.g. guard or tight
		// budget), go straight to contextAddSubGeneral — never into remote/wide.
		if d.words.lo|d.words.hi == 0 || other.words.lo|other.words.hi == 0 {
			if reduce && charge == nil && ctx.precision <= 38 {
				if rounded, events, served := contextAddSubZeroInline(d, other, subtract, &ctx, maxWork); served {
					if maxDigits != 0 && maxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > maxDigits {
						return Decimal{}, 0, budgetError(op, AxisDigits, maxDigits)
					}
					if events == 0 || ctx.traps == 0 {
						return rounded, events, nil
					}
					return contextOutcome(rounded, events, ctx.traps, op)
				}
			}
			return d.contextAddSubGeneral(other, ctx, op, subtract, reduce, charge)
		}
		ae, be := int64(d.exponent()), int64(other.exponent())
		gap := ae - be
		if gap < 0 {
			gap = -gap
		}
		if gap > 38 {
			if reduce && charge == nil && ctx.precision <= 38 {
				if rounded, events, served := contextAddSubRemoteInline(d, other, subtract, &ctx, maxWork); served {
					if maxDigits != 0 && maxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > maxDigits {
						return Decimal{}, 0, budgetError(op, AxisDigits, maxDigits)
					}
					if ctx.traps == 0 {
						return rounded, events, nil
					}
					return contextOutcome(rounded, events, ctx.traps, op)
				}
			}
			return d.contextAddSubGeneral(other, ctx, op, subtract, reduce, charge)
		}
		if d.words.hi != 0 && other.words.hi != 0 && ctx.precision <= 38 {
			var a, b wide256
			var exponent int64
			if ae >= be {
				exponent = be
				b = wide256{other.words.lo, other.words.hi}
				if gap == 0 {
					a = wide256{d.words.lo, d.words.hi}
				} else if gap <= 19 {
					a = mulWide64(d.words, pow10Words[gap&31])
				} else {
					a = mulWide(d.words, pow10Wide[gap&63])
				}
			} else {
				exponent = ae
				a = wide256{d.words.lo, d.words.hi}
				if gap <= 19 {
					b = mulWide64(other.words, pow10Words[gap&31])
				} else {
					b = mulWide(other.words, pow10Wide[gap&63])
				}
			}
			negative := d.negative()
			var w0, w1, w2, w3 uint64
			zeroed := false
			if negative == (other.negative() != subtract) {
				var c uint64
				w0, c = bits.Add64(a[0], b[0], 0)
				w1, c = bits.Add64(a[1], b[1], c)
				w2, c = bits.Add64(a[2], b[2], c)
				w3 = a[3] + b[3] + c
			} else {
				var borrow uint64
				w0, borrow = bits.Sub64(a[0], b[0], 0)
				w1, borrow = bits.Sub64(a[1], b[1], borrow)
				w2, borrow = bits.Sub64(a[2], b[2], borrow)
				w3, borrow = bits.Sub64(a[3], b[3], borrow)
				if borrow != 0 {
					w0, borrow = bits.Sub64(0, w0, 0)
					w1, borrow = bits.Sub64(0, w1, borrow)
					w2, borrow = bits.Sub64(0, w2, borrow)
					w3 = 0 - w3 - borrow
					negative = !negative
				} else if w0|w1|w2|w3 == 0 {
					zeroed = true
				}
			}
			if !zeroed {
				if rounded, events, ok := contextRoundWideRegs(w0, w1, w2, w3, exponent, negative, &ctx); ok {
					if maxDigits != 0 && maxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > maxDigits {
						return Decimal{}, 0, budgetError(op, AxisDigits, maxDigits)
					}
					if ctx.traps == 0 {
						return rounded, events, nil
					}
					return contextOutcome(rounded, events, ctx.traps, op)
				}
			}
		} else if exact, ok := inlineAddSub(d, other, subtract); ok {
			if rounded, events, served := contextFinishInline(exact, ctx); served {
				if maxDigits != 0 && maxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > maxDigits {
					return Decimal{}, 0, budgetError(op, AxisDigits, maxDigits)
				}
				if events == 0 || ctx.traps == 0 {
					return rounded, events, nil
				}
				return contextOutcome(rounded, events, ctx.traps, op)
			}
		} else if sum, exponent, negative, ok := wideAddSub(d, other, subtract); ok {
			if rounded, events, ok := contextRoundWideRegs(sum[0], sum[1], sum[2], sum[3], exponent, negative, &ctx); ok {
				if maxDigits != 0 && maxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > maxDigits {
					return Decimal{}, 0, budgetError(op, AxisDigits, maxDigits)
				}
				if ctx.traps == 0 {
					return rounded, events, nil
				}
				return contextOutcome(rounded, events, ctx.traps, op)
			}
		}
	}
	return d.contextAddSubGeneral(other, ctx, op, subtract, reduce, charge)
}

// contextAddSubZeroInline handles inline context Add/Sub when at least one
// operand is zero and ctx.precision <= 38 without building limb views.
// Any guard exception, exponent out-of-range, or tight budget defers (ok=false)
// to contextAddSubGeneral so all refusals stay bit-identical.
func contextAddSubZeroInline(d, other Decimal, subtract bool, ctx *Context, maxWork uint64) (Decimal, Conditions, bool) {
	dZero := d.words.lo|d.words.hi == 0
	oZero := other.words.lo|other.words.hi == 0
	if dZero && oZero {
		if maxWork != 0 && maxWork < 8 {
			return Decimal{}, 0, false
		}
		ideal := min(d.exponent(), other.exponent())
		if ctx.guarded() {
			etiny := int64(ctx.emin) - int64(ctx.precision) + 1
			if int64(ideal) < etiny || ideal > ctx.emax {
				return Decimal{}, 0, false
			}
		}
		return zeroDecimal(ideal), 0, true
	}
	var nz Decimal
	var zeroExp int32
	if dZero {
		nz = other
		if subtract {
			nz = nz.negated()
		}
		zeroExp = d.exponent()
	} else {
		nz = d
		zeroExp = other.exponent()
	}
	var dnz uint64
	if nz.words.hi == 0 {
		dnz = uint64(bits.Len64(nz.words.lo)) * 1233 >> 12
		if nz.words.lo >= pow10Words[dnz&31] {
			dnz++
		}
	} else {
		dnz = inlineDigits(nz.words)
	}
	if maxWork != 0 && maxWork < 4*max(dnz, uint64(ctx.precision))+16 {
		return Decimal{}, 0, false
	}
	enz := int64(nz.exponent())
	p := int64(ctx.precision)
	if ctx.guarded() {
		adj := enz + int64(dnz) - 1
		if adj < int64(ctx.emin) || adj > int64(ctx.emax) {
			return Decimal{}, 0, false
		}
	}
	if int64(zeroExp) >= enz {
		return contextFinishInline(nz, *ctx)
	}
	if dnz > uint64(p) {
		return contextRoundInlineDigits(nz, dnz, *ctx)
	}
	target := max(int64(zeroExp), enz+int64(dnz)-p)
	if target < math.MinInt32 || target > math.MaxInt32 {
		return Decimal{}, 0, false
	}
	k := uint64(enz - target)
	var scaled uint128
	if k == 0 {
		scaled = nz.words
	} else if nz.words.hi == 0 && k <= 19 {
		hi, lo := bits.Mul64(nz.words.lo, pow10Words[k&31])
		scaled = uint128{lo, hi}
	} else if nz.words.hi == 0 && k <= 38 {
		pw := pow10Wide[k&63]
		carry, low := bits.Mul64(nz.words.lo, pw.lo)
		ov, high := bits.Mul64(nz.words.lo, pw.hi)
		high, c := bits.Add64(high, carry, 0)
		if ov|c != 0 {
			return Decimal{}, 0, false
		}
		scaled = uint128{low, high}
	} else {
		var fits bool
		scaled, fits = inlineScale(nz.words, k)
		if !fits {
			return Decimal{}, 0, false
		}
	}
	var events Conditions
	if target > int64(zeroExp) {
		events = Rounded
	}
	return inlineDecimal(scaled, int32(target), nz.negative()), events, true
}

// contextAddSubRemoteInline handles inline context Add/Sub when two nonzero
// operands have a far exponent gap (the smaller operand lies strictly below
// both the larger operand's last digit and two places below the rounding
// position), avoiding limb views and contextAddSubGeneral completely.
func contextAddSubRemoteInline(d, other Decimal, subtract bool, ctx *Context, maxWork uint64) (Decimal, Conditions, bool) {
	if ctx.rounding == Exact {
		return Decimal{}, 0, false
	}
	if maxWork != 0 && maxWork < 6*uint64(ctx.precision)+32 {
		return Decimal{}, 0, false
	}
	var da, db uint64
	if d.words.hi == 0 {
		da = uint64(bits.Len64(d.words.lo)) * 1233 >> 12
		if d.words.lo >= pow10Words[da&31] {
			da++
		}
	} else {
		da = inlineDigits(d.words)
	}
	if other.words.hi == 0 {
		db = uint64(bits.Len64(other.words.lo)) * 1233 >> 12
		if other.words.lo >= pow10Words[db&31] {
			db++
		}
	} else {
		db = inlineDigits(other.words)
	}
	ea, eb := int64(d.exponent()), int64(other.exponent())
	adjA, adjB := ea+int64(da)-1, eb+int64(db)-1
	aNeg := d.negative()
	bNeg := other.negative() != subtract
	large, dL, eL, adjL, largeNeg := d, da, ea, adjA, aNeg
	adjS, smallNeg := adjB, bNeg
	if adjB > adjA {
		large, dL, eL, adjL, largeNeg = other, db, eb, adjB, bNeg
		adjS, smallNeg = adjA, aNeg
	}
	p := int64(ctx.precision)
	position := min(eL, adjL-p-1) - 1
	if adjS >= position || position < math.MinInt32 {
		return Decimal{}, 0, false
	}
	// Defer guard boundaries (adjL near Emin/Emax) so Subnormal/Overflow stay with general path.
	if ctx.guarded() && (adjL <= int64(ctx.emin) || adjL >= int64(ctx.emax)) {
		return Decimal{}, 0, false
	}
	if dL > uint64(p) {
		return Decimal{}, 0, false
	}
	target := adjL - p + 1
	if target-1 < math.MinInt32 || target+1 > math.MaxInt32 {
		return Decimal{}, 0, false
	}
	k := uint64(p) - dL
	var w uint128
	if k == 0 {
		w = large.words
	} else if large.words.hi == 0 && k <= 19 {
		hi, lo := bits.Mul64(large.words.lo, pow10Words[k&31])
		w = uint128{lo, hi}
	} else if large.words.hi == 0 && k <= 38 {
		pw := pow10Wide[k&63]
		carry, low := bits.Mul64(large.words.lo, pw.lo)
		ov, high := bits.Mul64(large.words.lo, pw.hi)
		high, c := bits.Add64(high, carry, 0)
		if ov|c != 0 {
			return Decimal{}, 0, false
		}
		w = uint128{low, high}
	} else {
		var fits bool
		w, fits = inlineScale(large.words, k)
		if !fits {
			return Decimal{}, 0, false
		}
	}
	if largeNeg == smallNeg {
		var up bool
		if ctx.rounding != TiesToEven {
			up = contextRoundUp(ctx.rounding, largeNeg, 0, true, uint32(w.lo&1))
		}
		events := Rounded | Inexact | roundingDirection(up, largeNeg)
		if up {
			var carry uint64
			w.lo, carry = bits.Add64(w.lo, 1, 0)
			w.hi += carry
			if w == pow10Wide[p&63] {
				w = pow10Wide[(p-1)&63]
				target++
			}
		}
		return inlineDecimal(w, int32(target), largeNeg), events, true
	}
	// Opposite signs: subtracting a tiny remote positive quantity borrows 1 ULP.
	if ctx.rounding == TiesToEven {
		// guard=9, sticky=true always rounds up back to w at target!
		return inlineDecimal(w, int32(target), largeNeg), Rounded | Inexact | roundingDirection(true, largeNeg), true
	}
	var q uint128
	if w == pow10Wide[(p-1)&63] {
		p10 := pow10Wide[p&63]
		var borrow uint64
		q.lo, borrow = bits.Sub64(p10.lo, 1, 0)
		q.hi = p10.hi - borrow
		target--
	} else {
		var borrow uint64
		q.lo, borrow = bits.Sub64(w.lo, 1, 0)
		q.hi = w.hi - borrow
	}
	up := contextRoundUp(ctx.rounding, largeNeg, 9, true, uint32(q.lo&1))
	events := Rounded | Inexact | roundingDirection(up, largeNeg)
	if up {
		var carry uint64
		q.lo, carry = bits.Add64(q.lo, 1, 0)
		q.hi += carry
		if q == pow10Wide[p&63] {
			q = pow10Wide[(p-1)&63]
			target++
		}
	}
	return inlineDecimal(q, int32(target), largeNeg), events, true
}

// contextAddSubInline is the inline part of contextAddSub at p > 0 without
// its budget gate, for a caller that has admitted the call by its own
// bound: the exact inline sum when it already fits the context, or that sum
// or the 256-bit sum rounded once. served is false when neither applies;
// nothing is charged or refused here, and the caller then takes its
// general path.
func (d Decimal) contextAddSubInline(other Decimal, ctx Context, op string, subtract bool) (result Decimal, events Conditions, served bool, err error) {
	if d.slow != nil || other.slow != nil {
		return Decimal{}, 0, false, nil
	}
	if exact, ok := inlineAddSub(d, other, subtract); ok {
		if rounded, events, served := contextFinishInline(exact, ctx); served {
			if events == 0 {
				return rounded, 0, true, nil
			}
			result, events, err = contextOutcome(rounded, events, ctx.traps, op)
			return result, events, true, err
		}
	} else if sum, exponent, negative, ok := wideAddSub(d, other, subtract); ok {
		if rounded, events, ok := contextRoundWide(sum, exponent, negative, ctx); ok {
			result, events, err = contextOutcome(rounded, events, ctx.traps, op)
			return result, events, true, err
		}
	}
	return Decimal{}, 0, false, nil
}

// contextAddSubGeneral is the planned, charged stream path of contextAddSub
// at p > 0; it owns every budget charge and refusal.
func (d Decimal) contextAddSubGeneral(other Decimal, ctx Context, op string, subtract, reduce bool, charge *uint64) (Decimal, Conditions, error) {
	budget := ctx.limits()
	p := contextPlan{a: coefficientViewOf(d), b: coefficientViewOf(other), ideal: int64(min(d.exponent(), other.exponent())), greaterA: true}
	aZero, bZero := p.a.count == 0, p.b.count == 0
	if aZero && bZero {
		p.zero, p.base = true, 1
		if err := budget.checkWork(op, 1, true); err != nil {
			return Decimal{}, 0, err
		}
		if charge != nil {
			*charge = p.base
		}
		return contextRun(p, ctx, budget, op)
	}
	da, validA := arithmeticDigits(&p.a)
	db, validB := arithmeticDigits(&p.b)
	if !validA || !validB {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if reduce && contextMayReduce(nonzeroDigits(da, aZero), d.exponent(), nonzeroDigits(db, bZero), other.exponent(), int64(ctx.precision), contextFloor(ctx)) {
		d, other = contextReduceKernel(d, other, &p.a, &p.b, &da, &db, aZero, bZero, ctx)
		p.ideal = int64(min(d.exponent(), other.exponent()))
	}
	e := int32(p.ideal)
	p.sa = uint64(int64(d.exponent()) - int64(e))
	p.sb = uint64(int64(other.exponent()) - int64(e))
	var spanA, spanB uint64
	var valid bool
	if !aZero {
		spanA, valid = arithmeticAdd(da, p.sa)
		if !valid {
			return contextFailure(op, ErrInsufficientStorage)
		}
	}
	if !bZero {
		spanB, valid = arithmeticAdd(db, p.sb)
		if !valid {
			return contextFailure(op, ErrInsufficientStorage)
		}
	}
	length := max(spanA, spanB)
	bSign := other.negative()
	if subtract && !bZero {
		bSign = !bSign
	}
	p.add = d.negative() == bSign
	p.negative = d.negative()
	if aZero != bZero {
		p.add = true
		if aZero {
			p.negative = bSign
		}
		p.base = length
		if !admitted(budget.MaxWork, p.base, true) {
			return contextFailure(op, ErrInsufficientStorage)
		}
		p.groups = digitLimbs(length)
		if charge != nil {
			*charge = p.base
		}
		return contextRun(p, ctx, budget, op)
	}
	inputs, valid := arithmeticAdd(da, db)
	if !p.add {
		if !admitted(budget.MaxWork, inputs, valid) {
			return contextFailure(op, ErrInsufficientStorage)
		}
		cmp := compareMagnitude(&p.a, int64(d.exponent()), &p.b, int64(other.exponent()))
		if cmp == 0 {
			p.zero, p.base = true, inputs
			if charge != nil {
				*charge = p.base
			}
			return contextRun(p, ctx, budget, op)
		}
		p.greaterA = cmp > 0
		if cmp < 0 {
			p.negative = bSign
		}
		twice, ok1 := arithmeticMul(inputs, 2)
		p.base, valid = arithmeticAdd(twice, length)
		valid = valid && ok1
		p.groups = digitLimbs(length)
	} else {
		planned, ok1 := arithmeticAdd(length, 1)
		if !ok1 {
			return contextFailure(op, ErrInsufficientStorage)
		}
		p.base, valid = arithmeticAdd(inputs, planned)
		p.groups = digitLimbs(planned)
	}
	if err := budget.checkWork(op, p.base, valid); err != nil {
		return Decimal{}, 0, err
	}
	if charge != nil {
		*charge = p.base
	}
	return contextRun(p, ctx, budget, op)
}

// contextAddSubPlan is contextAddSub's plan in term form, for FMA's
// unpublished product: the stream plan, and for opposite signs the full
// charge B that applies once the comparison finds the magnitudes unequal. Its
// admission follows the kernel's paths and charges exactly
// (TestFMAReductionMatchesUnreduced pins the two). The Decimal kernel keeps
// its inline form, which keeps term construction off its exact-fit path.
type contextAddSubPlan struct {
	contextPlan
	opposite  bool
	full      uint64
	fullValid bool
}

// admit plans a context Add/Sub at p > 0 and makes every refusal the
// operand shapes decide, before either coefficient is read. Every charge
// adds pre, the work the caller has already admitted (FMA's Mul charge).
// Only the opposite-sign comparison remains for finish, so FMA can build
// its product between the stages.
func (p *contextAddSubPlan) admit(a, b *addTerm, budget limits, pre uint64, op string) error {
	p.ideal, p.greaterA = min(a.exponent, b.exponent), true
	if a.zero && b.zero {
		var valid bool
		p.zero = true
		p.base, valid = arithmeticAdd(pre, 1)
		if err := budget.checkWork(op, p.base, valid); err != nil {
			return err
		}
		return nil
	}
	p.sa = uint64(a.exponent - p.ideal)
	p.sb = uint64(b.exponent - p.ideal)
	var spanA, spanB uint64
	var valid bool
	if !a.zero {
		if spanA, valid = arithmeticAdd(a.digits, p.sa); !valid {
			return newError(op, ErrInsufficientStorage)
		}
	}
	if !b.zero {
		if spanB, valid = arithmeticAdd(b.digits, p.sb); !valid {
			return newError(op, ErrInsufficientStorage)
		}
	}
	length := max(spanA, spanB)
	p.add = a.negative == b.negative
	p.negative = a.negative
	if a.zero != b.zero {
		p.add = true
		if a.zero {
			p.negative = b.negative
		}
		p.base, valid = arithmeticAdd(pre, length)
		if err := budget.checkWork(op, p.base, valid); err != nil {
			return err
		}
		p.groups = digitLimbs(length)
		return nil
	}
	inputs, valid1 := arithmeticAdd(a.digits, b.digits)
	if !p.add {
		// The comparison precharge; an equal magnitude publishes zero
		// with this base, and an unequal one charges the full B.
		p.opposite = true
		var valid2 bool
		p.base, valid2 = arithmeticAdd(pre, inputs)
		if err := budget.checkWork(op, p.base, valid1 && valid2); err != nil {
			return err
		}
		twice, valid3 := arithmeticMul(inputs, 2)
		charge, valid4 := arithmeticAdd(twice, length)
		p.full, valid = arithmeticAdd(pre, charge)
		p.fullValid = valid && valid1 && valid3 && valid4
		p.groups = digitLimbs(length)
		return nil
	}
	planned, valid2 := arithmeticAdd(length, 1)
	if !valid2 {
		return newError(op, ErrInsufficientStorage)
	}
	charge, valid3 := arithmeticAdd(inputs, planned)
	p.base, valid = arithmeticAdd(pre, charge)
	p.groups = digitLimbs(planned)
	if err := budget.checkWork(op, p.base, valid && valid1 && valid3); err != nil {
		return err
	}
	return nil
}

// finish runs an admitted plan over the terms' coefficients: the
// opposite-sign comparison and its full charge, then the finisher. The
// views are copied into a local stream plan, so a caller's stack scratch
// never escapes through the plan pointer.
func (p *contextAddSubPlan) finish(a, b *addTerm, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	plan := p.contextPlan
	plan.a, plan.b = a.v, b.v
	if p.opposite {
		cmp := compareMagnitude(&a.v, a.exponent, &b.v, b.exponent)
		if cmp == 0 {
			plan.zero = true
			return contextRun(plan, ctx, budget, op)
		}
		plan.greaterA = cmp > 0
		if cmp < 0 {
			plan.negative = b.negative
		}
		plan.base = p.full
		if err := budget.checkWork(op, plan.base, p.fullValid); err != nil {
			return Decimal{}, 0, err
		}
	}
	return contextRun(plan, ctx, budget, op)
}

// contextReduceKernel applies contextReduceShapes to the kernel's operands,
// returning values while updating views and digit counts in place: a reduced
// operand is 1·10^P or a zero, one digit either way. It stays out of line so
// the kernel, which also holds the exact-fit shortcut, keeps its frame.
//
//go:noinline
func contextReduceKernel(x, y Decimal, a, b *coefficientView, da, db *uint64, aZero, bZero bool, ctx Context) (Decimal, Decimal) {
	sx := Shape{Digits: nonzeroDigits(*da, aZero), Exponent: x.exponent(), Negative: x.negative()}
	sy := Shape{Digits: nonzeroDigits(*db, bZero), Exponent: y.exponent(), Negative: y.negative()}
	rx, ry := contextReduceShapes(sx, sy, ctx)
	if rx != sx {
		x = reducedOperand(x, sx, rx)
		*a, *da = coefficientViewOf(x), 1
	}
	if ry != sy {
		y = reducedOperand(y, sy, ry)
		*b, *db = coefficientViewOf(y), 1
	}
	return x, y
}

// contextMayReduce is a necessary condition for contextReduceShapes to change
// either shape, from the digit counts the kernel has already computed (0 for
// zero), the exponents, the precision p and the floor etiny (contextFloor),
// in a few integer comparisons; it is small enough to inline into the kernel.
// The planner then runs only where a reduction is possible:
//
//   - one zero: exactly when the clamp moves it, below both e_nz and pos−1,
//     pos = e_nz+d_nz−p, raised to Etiny under guards;
//   - two nonzero operands: the sticky substitution replaces only the
//     operand lo with the lower exponent, and only when the exponent gap is
//     at least d_lo+1 and at least d_lo−d_hi+p+3;
//   - a zero at or above the other operand's exponent, two zeros, or equal
//     exponents: never.
func contextMayReduce(dx uint64, ex int32, dy uint64, ey int32, p, etiny int64) bool {
	if ey > ex {
		dx, ex, dy, ey = dy, ey, dx, ex
	}
	gap := int64(ex) - int64(ey)
	if gap == 0 || dx == 0 {
		return false
	}
	if dy != 0 {
		return gap > int64(dy) && gap >= int64(dy)-int64(dx)+p+3
	}
	return int64(ey) < max(int64(ex)+int64(dx)-p, etiny)-1
}

// contextFloor is Etiny under guards, and otherwise below every position.
func contextFloor(ctx Context) int64 {
	if ctx.guarded() {
		return int64(ctx.emin) - int64(ctx.precision) + 1
	}
	return math.MinInt64
}

// nonzeroDigits is digits, or 0 for a zero coefficient.
func nonzeroDigits(digits uint64, zero bool) uint64 {
	if zero {
		return 0
	}
	return digits
}

// contextReduceShapes is the shape planner for context Add/Sub at p > 0. It
// maps operand shapes to reduced shapes that round identically in every mode,
// with and without guards and traps (same result, exponent, Conditions,
// direction and error), so that charges and streams depend on the precision
// and the operands' digits, not on their exponent gap:
//
//   - (a) Both nonzero: an operand lying entirely below
//     P = min(e_large, adj_large−p−1)−1 is replaced by the single digit 1
//     at exponent P, keeping its sign (the sticky substitution;
//     stickyRemoteShape).
//   - (b) Exactly one zero: its exponent is clamped to
//     e_zero' = max(e_zero, min(e_nz, pos−1)), where pos is the lowest kept
//     digit position adj_nz−p+1, raised to Etiny under guards
//     (clampZeroShape).
//   - (c) Otherwise (both zero) the shapes are unchanged; a zero at or
//     above the nonzero's exponent is unchanged by the clamp.
//
// The reduction never raises the aligned span or a digit count, so the
// reduced base charge B never exceeds the unreduced one.
func contextReduceShapes(x, y Shape, ctx Context) (Shape, Shape) {
	switch xZero, yZero := x.Digits == 0, y.Digits == 0; {
	case xZero && yZero:
		return x, y
	case xZero:
		x.Exponent = clampZeroShape(x.Exponent, y, ctx)
		return x, y
	case yZero:
		y.Exponent = clampZeroShape(y.Exponent, x, ctx)
		return x, y
	}
	return stickyRemoteShape(x, y, ctx.precision)
}

// stickyRemoteShape replaces a nonzero shape lying entirely below the
// rounding position of a finite-precision sum of two nonzero shapes with the
// single digit 1 (same sign) just below that position. Both operands then
// round identically in every mode: the result's top digit, rounding position
// and final exponent (at most one lower after a borrow, or Etiny) are
// unchanged, the substitute stays strictly below the guard digit, and the
// discarded tail remains nonzero. The exact sum would need work proportional
// to the exponent gap; the substitute needs O(precision), and budgeted calls
// charge the substitute's span.
func stickyRemoteShape(x, y Shape, precision uint32) (Shape, Shape) {
	adjustedX := int64(x.Exponent) + int64(x.Digits) - 1
	adjustedY := int64(y.Exponent) + int64(y.Digits) - 1
	swapped := adjustedY > adjustedX
	large, small, adjustedLarge, adjustedSmall := x, y, adjustedX, adjustedY
	if swapped {
		large, small, adjustedLarge, adjustedSmall = y, x, adjustedY, adjustedX
	}
	// Below the large operand's last digit and two places below the lowest
	// possible final rounding position (adjusted-precision after a borrow).
	position := min(int64(large.Exponent), adjustedLarge-int64(precision)-1) - 1
	if adjustedSmall >= position || position < math.MinInt32 {
		return x, y
	}
	small = Shape{Digits: 1, Exponent: int32(position), Negative: small.Negative}
	if swapped {
		return small, large
	}
	return large, small
}

// clampZeroShape returns the reduced exponent of a zero added to the nonzero
// shape nz: max(e_zero, min(e_nz, pos−1)). A zero at or above pos−1 keeps its
// exponent, including every case whose exact result is published unrounded at
// e_zero. Below it the padded zeros are discarded wherever they start: the
// clamp keeps a zero-only discard below pos, so Rounded, the cut, Subnormal
// and the final exponent are unchanged, and when e_nz < pos the nonzero's own
// digits force the same rounding.
func clampZeroShape(zero int32, nz Shape, ctx Context) int32 {
	position := int64(nz.Exponent) + int64(nz.Digits) - int64(ctx.precision)
	if ctx.guarded() {
		position = max(position, int64(ctx.emin)-int64(ctx.precision)+1)
	}
	return int32(max(int64(zero), min(int64(nz.Exponent), position-1)))
}

// reduceSpan is an operand for the context planner with an int64 exponent and
// a digit bracket lo ≤ digits ≤ hi: lo = hi for a Decimal, while FMA's
// product, reduced before it is built, has dx+dy−1 or dx+dy digits. A zero
// has lo = hi = 0.
type reduceSpan struct {
	lo, hi   uint64
	exponent int64
	negative bool
}

func spanOf(s Shape) reduceSpan {
	return reduceSpan{lo: s.Digits, hi: s.Digits, exponent: int64(s.Exponent), negative: s.Negative}
}

// contextReduceSpans is contextReduceShapes over spans, for FMA's product
// and addend; Add and Sub keep the Shape planner, and
// TestReduceSpansMatchShapes pins the two with lo = hi. A bracket is read
// on its safe side: a zero is clamped against the nonzero's lowest
// possible rounding position, and the sticky rule takes the large operand's
// least and the small operand's greatest adjusted exponent, so every
// reduction it makes is one the exact digit counts also permit.
func contextReduceSpans(x, y reduceSpan, ctx Context) (reduceSpan, reduceSpan) {
	switch xZero, yZero := x.hi == 0, y.hi == 0; {
	case xZero && yZero:
		return x, y
	case xZero:
		x.exponent = clampZeroSpan(x.exponent, y, ctx)
		return x, y
	case yZero:
		y.exponent = clampZeroSpan(y.exponent, x, ctx)
		return x, y
	}
	return stickyRemoteSpan(x, y, ctx.precision)
}

// stickyRemoteSpan is stickyRemoteShape over spans: it replaces a nonzero
// span lying entirely below the rounding position of a finite-precision sum
// of two nonzero spans with the single digit 1 (same sign) just below that
// position. Both operands then round identically in every mode: the result's
// top digit, rounding position and final exponent (at most one lower after a
// borrow, or Etiny) are unchanged, the substitute stays strictly below the
// guard digit, and the discarded tail remains nonzero. The exact sum would
// need work proportional to the exponent gap; the substitute needs
// O(precision), and budgeted calls charge the substitute's span. For int32
// inputs the substitute's exponent P fits: P ≤ e_large−1, and an operand is
// substituted only when it lies below P, so P > MinInt32.
func stickyRemoteSpan(x, y reduceSpan, precision uint32) (reduceSpan, reduceSpan) {
	xLo, xHi := x.exponent+int64(x.lo)-1, x.exponent+int64(x.hi)-1
	yLo, yHi := y.exponent+int64(y.lo)-1, y.exponent+int64(y.hi)-1
	large, small := &x, &y
	largeLo, smallHi := xLo, yHi
	switch {
	case xLo > yHi:
	case yLo > xHi:
		large, small, largeLo, smallHi = &y, &x, yLo, xHi
	default:
		return x, y
	}
	// Below the large operand's last digit and two places below the lowest
	// possible final rounding position (adjusted-precision after a borrow).
	position := min(large.exponent, largeLo-int64(precision)-1) - 1
	if smallHi >= position {
		return x, y
	}
	*small = reduceSpan{lo: 1, hi: 1, exponent: position, negative: small.negative}
	return x, y
}

// clampZeroSpan is clampZeroShape over spans: the reduced exponent of a zero
// added to the nonzero span nz: max(e_zero, min(e_nz, pos−1)). A zero at or
// above pos−1 keeps its exponent, including every case whose exact result is
// published unrounded at e_zero. Below it the padded zeros are discarded
// wherever they start: the clamp keeps a zero-only discard below pos, so
// Rounded, the cut, Subnormal and the final exponent are unchanged, and when
// e_nz < pos the nonzero's own digits force the same rounding. pos uses nz's
// least digit count, the safe side of a bracket.
func clampZeroSpan(zero int64, nz reduceSpan, ctx Context) int64 {
	position := nz.exponent + int64(nz.lo) - int64(ctx.precision)
	if ctx.guarded() {
		position = max(position, int64(ctx.emin)-int64(ctx.precision)+1)
	}
	return max(zero, min(nz.exponent, position-1))
}

// reduce applies a reduction of FMA's terms (contextReduceSpans) to t: an
// unchanged span keeps the term, a zero moves to the clamped exponent, and
// a remote term becomes 1·10^P at its sign.
func (t *addTerm) reduce(was, now reduceSpan) {
	switch {
	case now == was:
	case now.hi == 0:
		t.exponent = now.exponent
	default:
		*t = addTerm{v: coefficientView{inline: [3]uint64{1}, count: 1}, exponent: now.exponent, digits: 1, negative: now.negative}
	}
}

// reducedOperand is d reduced from shape was to shape now: unchanged, a
// zero at the clamped exponent, or 1·10^P at the reduced sign.
func reducedOperand(d Decimal, was, now Shape) Decimal {
	switch {
	case now == was:
		return d
	case now.Digits == 0:
		return zeroDecimal(now.Exponent)
	}
	return inlineDecimal(uint128{lo: 1}, now.Exponent, now.Negative)
}

// contextExactFits reports whether an exact inline result at its ideal
// exponent is already the context result with no condition: zero (which the
// context path returns unconditionally), or at most precision digits with
// an adjusted exponent inside any guards.
func contextExactFits(exact Decimal, ctx Context) bool {
	if exact.isZero() {
		return true
	}
	n := inlineDigits(exact.words)
	if n > uint64(ctx.precision) {
		return false
	}
	if !ctx.guarded() {
		return true
	}
	adjusted := int64(exact.exponent()) + int64(n) - 1
	return adjusted >= int64(ctx.emin) && adjusted <= int64(ctx.emax)
}

// contextFinishInline returns exact as-is when it fits ctx (with events 0),
// or rounds it once to ctx.precision when it exceeds precision and no guard
// intervenes, computing inlineDigits(exact.words) once.
func contextFinishInline(exact Decimal, ctx Context) (rounded Decimal, events Conditions, ok bool) {
	if exact.isZero() {
		return exact, 0, true
	}
	n, p := inlineDigits(exact.words), uint64(ctx.precision)
	if n <= p {
		if !ctx.guarded() {
			return exact, 0, true
		}
		adjusted := int64(exact.exponent()) + int64(n) - 1
		if adjusted >= int64(ctx.emin) && adjusted <= int64(ctx.emax) {
			return exact, 0, true
		}
		return Decimal{}, 0, false
	}
	return contextRoundInlineDigits(exact, n, ctx)
}

// contextRoundInline rounds an exact inline result at its ideal exponent,
// longer than the precision, once to the precision: the context result
// whenever no guard intervenes. The inline quantize kernel drops the excess
// digits; a carry out of all nines keeps the precision and raises the
// exponent. ok is false, deferring to the general
// path, for the Exact mode's refusal, an exponent leaving int32, and under
// guards a tiny exact value or a result above Emax.
func contextRoundInline(exact Decimal, ctx Context) (rounded Decimal, events Conditions, ok bool) {
	n := inlineDigits(exact.words)
	if n <= uint64(ctx.precision) {
		return Decimal{}, 0, false
	}
	return contextRoundInlineDigits(exact, n, ctx)
}

func contextRoundInlineDigits(exact Decimal, n uint64, ctx Context) (rounded Decimal, events Conditions, ok bool) {
	p := uint64(ctx.precision)
	cut := n - p
	target := int64(exact.exponent()) + int64(cut)
	if target > math.MaxInt32 || ctx.guarded() && int64(exact.exponent())+int64(n)-1 < int64(ctx.emin) {
		return Decimal{}, 0, false
	}
	negative := exact.negative()
	var refused bool
	if rounded, events, refused, ok = inlineQuantize(exact, int32(target), ctx.rounding); !ok || refused {
		return Decimal{}, 0, false
	}
	if rounded.words == pow10Wide[p] {
		if target++; target > math.MaxInt32 {
			return Decimal{}, 0, false
		}
		rounded = inlineDecimal(pow10Wide[p-1], int32(target), negative)
	}
	if ctx.guarded() && target+int64(p)-1 > int64(ctx.emax) {
		return Decimal{}, 0, false
	}
	return rounded, events, true
}

// wideAddSub is the exact sum or difference of two nonzero inline operands
// whose exponents differ by at most 38, at the smaller exponent: the shape
// addSubExact declines because the aligned operand leaves 128 bits. ok is
// false for a zero operand, a wider gap and an exact zero, which the
// general path owns.
func wideAddSub(d, other Decimal, subtract bool) (sum wide256, exponent int64, negative, ok bool) {
	if d.isZero() || other.isZero() {
		return sum, 0, false, false
	}
	a, b := wide256{d.words.lo, d.words.hi}, wide256{other.words.lo, other.words.hi}
	ae, be := int64(d.exponent()), int64(other.exponent())
	exponent = min(ae, be)
	if gap := max(ae, be) - exponent; gap > 38 {
		return sum, 0, false, false
	} else if ae > be {
		if gap <= 19 {
			a = mulWide64(d.words, pow10Words[gap&31])
		} else {
			a = mulWide(d.words, pow10Wide[gap&63])
		}
	} else if gap != 0 {
		if gap <= 19 {
			b = mulWide64(other.words, pow10Words[gap&31])
		} else {
			b = mulWide(other.words, pow10Wide[gap&63])
		}
	}
	negative = d.negative()
	if negative == (other.negative() != subtract) {
		return addWide(a, b), exponent, negative, true
	}
	switch a.cmp(b) {
	case 0:
		return sum, 0, false, false
	case 1:
		return subWide(a, b), exponent, negative, true
	}
	return subWide(b, a), exponent, !negative, true
}

// contextRoundWide is contextRoundInline for an exact nonzero 256-bit
// result at an exponent that may lie outside int32: it returns the result
// as it is when it fits the precision and any guards, and otherwise drops
// the excess digits in word divisions, the last of which leaves the guard
// digit. The precision must leave the rounded coefficient inline. ok is
// false wherever contextRoundInline defers.
func contextRoundWide(w wide256, exponent int64, negative bool, ctx Context) (rounded Decimal, events Conditions, ok bool) {
	return contextRoundWideRegs(w[0], w[1], w[2], w[3], exponent, negative, &ctx)
}

func contextRoundWideRegs(w0, w1, w2, w3 uint64, exponent int64, negative bool, ctx *Context) (rounded Decimal, events Conditions, ok bool) {
	p := uint64(ctx.precision)
	if p > 38 {
		return Decimal{}, 0, false
	}
	// Fast inline digit count directly from registers.
	var n uint64
	if w3 != 0 {
		n = (192 + uint64(bits.Len64(w3))) * 1233 >> 12
		idx := n & 127
		if p3 := pow10Wide256[idx][3]; w3 > p3 || w3 == p3 && (w2 > pow10Wide256[idx][2] || w2 == pow10Wide256[idx][2] && (w1 > pow10Wide256[idx][1] || w1 == pow10Wide256[idx][1] && w0 >= pow10Wide256[idx][0])) {
			n++
		}
	} else if w2 != 0 {
		n = (128 + uint64(bits.Len64(w2))) * 1233 >> 12
		idx := n & 127
		if p2 := pow10Wide256[idx][2]; w2 > p2 || w2 == p2 && (w1 > pow10Wide256[idx][1] || w1 == pow10Wide256[idx][1] && w0 >= pow10Wide256[idx][0]) {
			n++
		}
	} else {
		n = inlineDigits(uint128{w0, w1})
	}
	if n <= p {
		if exponent < math.MinInt32 || exponent > math.MaxInt32 {
			return Decimal{}, 0, false
		}
		exact := inlineDecimal(uint128{w0, w1}, int32(exponent), negative)
		return exact, 0, contextExactFits(exact, *ctx)
	}
	cut := n - p
	target := exponent + int64(cut)
	if target < math.MinInt32 || target > math.MaxInt32 || ctx.guarded() && exponent+int64(n)-1 < int64(ctx.emin) {
		return Decimal{}, 0, false
	}
	sticky := false
	if cut > 38 {
		ww := wide256{w0, w1, w2, w3}
		for cut > 38 {
			sticky = ww.divPow10(19) != 0 || sticky
			cut -= 19
		}
		w0, w1, w2, w3 = ww[0], ww[1], ww[2], ww[3]
	}
	step := int(cut)
	var q uint128
	var up, inexact bool
	if step <= 19 && w2|w3 == 0 {
		var rem uint64
		q, rem = divPow10Wide(uint128{w0, w1}, step)
		inexact = rem != 0 || sticky
		if inexact {
			if ctx.rounding == Exact {
				return Decimal{}, 0, false
			}
			half := pow10Words[step&31] >> 1
			if ctx.rounding == TiesToEven {
				up = rem > half || (rem == half && (sticky || q.lo&1 != 0))
			} else {
				var guard uint32
				switch {
				case rem < half:
					guard, sticky = 1, true
				case rem == half && !sticky:
					guard, sticky = 5, false
				default:
					guard, sticky = 5, true
				}
				up = contextRoundUp(ctx.rounding, negative, guard, sticky, uint32(q.lo&1))
			}
		}
	} else {
		// Inline single-pass 128-bit reciprocal division by 10^step (1..38).
		m := step & 63
		e := pow10Recip128[m]
		d := pow10Wide[m]
		var p2, p3, p4, p5 uint64
		if w3 == 0 {
			h0, _ := bits.Mul64(w0, e.mLo)
			h1, l1 := bits.Mul64(w1, e.mLo)
			a1, c := bits.Add64(l1, h0, 0)
			h2, l2 := bits.Mul64(w2, e.mLo)
			a2, c := bits.Add64(l2, h1, c)
			a3 := h2 + c

			bh0, b0 := bits.Mul64(w0, e.mHi)
			bh1, bl1 := bits.Mul64(w1, e.mHi)
			b1, c := bits.Add64(bl1, bh0, 0)
			bh2, bl2 := bits.Mul64(w2, e.mHi)
			b2, c := bits.Add64(bl2, bh1, c)
			b3 := bh2 + c

			_, c = bits.Add64(a1, b0, 0)
			p2, c = bits.Add64(a2, b1, c)
			p3, c = bits.Add64(a3, b2, c)
			p4 = b3 + c
		} else {
			h0, _ := bits.Mul64(w0, e.mLo)
			h1, l1 := bits.Mul64(w1, e.mLo)
			a1, c := bits.Add64(l1, h0, 0)
			h2, l2 := bits.Mul64(w2, e.mLo)
			a2, c := bits.Add64(l2, h1, c)
			h3, l3 := bits.Mul64(w3, e.mLo)
			a3, c := bits.Add64(l3, h2, c)
			a4 := h3 + c

			bh0, b0 := bits.Mul64(w0, e.mHi)
			bh1, bl1 := bits.Mul64(w1, e.mHi)
			b1, c := bits.Add64(bl1, bh0, 0)
			bh2, bl2 := bits.Mul64(w2, e.mHi)
			b2, c := bits.Add64(bl2, bh1, c)
			bh3, bl3 := bits.Mul64(w3, e.mHi)
			b3, c := bits.Add64(bl3, bh2, c)
			b4 := bh3 + c

			_, c = bits.Add64(a1, b0, 0)
			p2, c = bits.Add64(a2, b1, c)
			p3, c = bits.Add64(a3, b2, c)
			p4, c = bits.Add64(a4, b3, c)
			p5 = b4 + c
		}
		if e.shift < 192 {
			s := uint(e.shift - 128)
			q = uint128{lo: p2>>s | p3<<(64-s), hi: p3>>s | p4<<(64-s)}
		} else {
			s := uint(e.shift - 192)
			q = uint128{lo: p3>>s | p4<<(64-s), hi: p4>>s | p5<<(64-s)}
		}
		qh, ql := bits.Mul64(q.lo, d.lo)
		qh += q.lo*d.hi + q.hi*d.lo
		var borrow uint64
		rLo, borrow := bits.Sub64(w0, ql, 0)
		rHi, _ := bits.Sub64(w1, qh, borrow)
		if rHi > d.hi || (rHi == d.hi && rLo >= d.lo) {
			rLo, borrow = bits.Sub64(rLo, d.lo, 0)
			rHi -= d.hi + borrow
			var carry uint64
			q.lo, carry = bits.Add64(q.lo, 1, 0)
			q.hi += carry
		}
		inexact = rLo|rHi != 0 || sticky
		if inexact {
			if ctx.rounding == Exact {
				return Decimal{}, 0, false
			}
			halfHi := d.hi >> 1
			halfLo := d.lo>>1 | d.hi<<63
			if ctx.rounding == TiesToEven {
				up = rHi > halfHi || (rHi == halfHi && (rLo > halfLo || (rLo == halfLo && (sticky || q.lo&1 != 0))))
			} else {
				var guard uint32
				switch {
				case rHi < halfHi || (rHi == halfHi && rLo < halfLo):
					guard, sticky = 1, true
				case rHi == halfHi && rLo == halfLo && !sticky:
					guard, sticky = 5, false
				default:
					guard, sticky = 5, true
				}
				up = contextRoundUp(ctx.rounding, negative, guard, sticky, uint32(q.lo&1))
			}
		}
	}
	events = Rounded
	if inexact {
		events |= Inexact | roundingDirection(up, negative)
		if up {
			var carry uint64
			q.lo, carry = bits.Add64(q.lo, 1, 0)
			q.hi += carry
		}
	}
	if q == pow10Wide[p&63] {
		if target++; target > math.MaxInt32 {
			return Decimal{}, 0, false
		}
		q = pow10Wide[(p-1)&63]
	}
	if ctx.guarded() && target+int64(p)-1 > int64(ctx.emax) {
		return Decimal{}, 0, false
	}
	return inlineDecimal(q, int32(target), negative), events, true
}

// contextProductLimbs bounds the operands, in limbs taken together, whose
// exact product Context.Mul builds on the stack and rounds once. Longer
// operands stream the product instead, so that no call holds more than its
// result.
const contextProductLimbs = 64

func (d Decimal) contextMul(other Decimal, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	return d.contextMulPath(other, ctx, budget, op, false)
}

// contextMulPath is the context Mul kernel. Public entry points pass
// stream=false. stream=true takes neither the inline paths nor the stack
// product: only tests pass it, as the reference those paths are pinned
// against.
func (d Decimal) contextMulPath(other Decimal, ctx Context, budget limits, op string, stream bool) (Decimal, Conditions, error) {
	if ctx.precision == 0 {
		result, err := d.multiply(other, budget, op)
		return result, 0, err
	}
	// The exponent sum may leave int32: rounding, or a guard's overflow or
	// underflow, can still publish a result. The finisher refuses the ones
	// that cannot be stored.
	e := int64(d.exponent()) + int64(other.exponent())
	if !stream && d.slow == nil && other.slow == nil && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		if d.words.hi != 0 && other.words.hi != 0 && ctx.precision <= 38 {
			w := mulWide(d.words, other.words)
			if rounded, events, ok := contextRoundWideRegs(w[0], w[1], w[2], w[3], e, d.negative() != other.negative(), &ctx); ok {
				if budget.MaxDigits != 0 && budget.MaxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > budget.MaxDigits {
					return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
				}
				if ctx.traps == 0 {
					return rounded, events, nil
				}
				return contextOutcome(rounded, events, ctx.traps, op)
			}
		} else if exact, ok := inlineMul(d, other); ok {
			if rounded, events, served := contextFinishInline(exact, ctx); served {
				if budget.MaxDigits != 0 && budget.MaxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > budget.MaxDigits {
					return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
				}
				if events == 0 || ctx.traps == 0 {
					return rounded, events, nil
				}
				return contextOutcome(rounded, events, ctx.traps, op)
			}
		} else if !d.isZero() && !other.isZero() {
			w := mulWide(d.words, other.words)
			if rounded, events, ok := contextRoundWideRegs(w[0], w[1], w[2], w[3], e, d.negative() != other.negative(), &ctx); ok {
				if budget.MaxDigits != 0 && budget.MaxDigits < uint64(ctx.precision) && rounded.CoefficientDigits() > budget.MaxDigits {
					return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
				}
				if ctx.traps == 0 {
					return rounded, events, nil
				}
				return contextOutcome(rounded, events, ctx.traps, op)
			}
		}
	}
	a, b := coefficientViewOf(d), coefficientViewOf(other)
	p := contextPlan{a: a, b: b, ideal: e, negative: d.negative() != other.negative(), mul: true}
	if a.count == 0 || b.count == 0 {
		p.zero, p.base = true, 1
		if err := budget.checkWork(op, 1, true); err != nil {
			return Decimal{}, 0, err
		}
		return contextRun(p, ctx, budget, op)
	}
	da, validA := arithmeticDigits(&a)
	db, validB := arithmeticDigits(&b)
	if !validA || !validB {
		return contextFailure(op, ErrInsufficientStorage)
	}
	digits, valid := arithmeticAdd(da, db)
	if !valid {
		return contextFailure(op, ErrInsufficientStorage)
	}
	p.base, valid = mulWorkCharge(da, db, digits)
	if err := budget.checkWork(op, p.base, valid); err != nil {
		return Decimal{}, 0, err
	}
	p.groups, valid = arithmeticAdd(uint64(a.count), uint64(b.count))
	if !valid {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if !stream && p.groups <= contextProductLimbs {
		return contextRunProduct(&p, &ctx, budget, op)
	}
	if !stream {
		if res, cond, err, ok := contextRunMulTop(&p, &ctx, budget, op); ok {
			return res, cond, err
		}
	}
	return contextRun(p, ctx, budget, op)
}

// contextRunProduct is contextRun for a planned, admitted product short
// enough for the stack: one pass of the multiplication kernel, then the
// shared finisher rounds the exact product once.
func contextRunProduct(p *contextPlan, ctx *Context, budget limits, op string) (Decimal, Conditions, error) {
	var stack [contextProductLimbs + 1]uint64 // a spare limb for the rounding carry
	if !fillMultiply(stack[:p.groups], &p.a, &p.b) {
		return contextRun(*p, *ctx, budget, op)
	}
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (int64(ctx.precision) - 1)
	}
	return finishContext(trimLimbs(stack[:p.groups]), divExactClass, p.ideal, etiny, p.ideal, p.negative, ctx, p.base, budget, op)
}
