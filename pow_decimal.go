// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"
	"slices"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/ball"
	"github.com/0xCarbon/decimal/core/cost"
	"github.com/0xCarbon/decimal/core/limbs"
	"github.com/0xCarbon/decimal/internal/tariff"
)

const powDecimalRemedy = "non-terminating power: supply a finite-precision context (Context.PowDecimal)"

// PowDecimal rounds d^y once to c's precision in c's mode, with guards and
// traps. Exact powers keep the cohort nearest the ideal one that fits;
// mathematical exactness alone decides Inexact, so (81/16)^0.5 = 2.25 at two
// digits is an exact tie. ExactContext computes exact finite powers and
// refuses irrational or non-terminating ones with Inexact.
func (c Context) PowDecimal(d, y Decimal) (Decimal, Conditions, error) {
	return d.powDecimal(y, c, nil, "Context.PowDecimal")
}

func (d Decimal) powDecimal(y Decimal, ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	ev := newEvaluator(ctx.Budget())
	return ev.powDecimal(d, y, ctx, ws, op)
}

func (ev *evaluator) powDecimal(x, y Decimal, ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	switch {
	case y.isZero():
		return ev.powInt32(x, 0, ctx, op)
	case x.isZero() && y.negative():
		return contextFailure(op, ErrDivisionByZero) // known from the headers
	}
	if ok, negHalf := isHalfInline(y); ok {
		if result, cond, err, handled := ev.powHalf(x, y, negHalf, ctx, ws, op); handled {
			return result, cond, err
		}
	}
	e := ev.classifyExponent(y)
	if !ev.ok() {
		return ev.failure(op)
	}
	if e.small {
		return ev.powInt32(x, e.n32, ctx, op)
	}
	switch {
	case x.isZero():
		if y.negative() {
			return contextFailure(op, ErrDivisionByZero)
		}
		ideal := int64(0)
		if e.integer {
			// The cohort exponent y·e of a zero.
			if ideal = powSaturatedProduct(y, x.exponent()); ideal < math.MinInt32 || ideal > math.MaxInt32 {
				return contextFailure(op, ErrExponentRange)
			}
		}
		result := ev.publish(nil, ideal, false)
		if !ev.ok() {
			return ev.failure(op)
		}
		return result, 0, nil
	case x.negative() && !e.integer:
		return contextFailure(op, ErrInvalidOperation)
	}
	neg := x.negative() && e.odd
	p := uint64(ctx.precision)
	var stackAr [16]uint32
	var ar evalArena
	if x.slow == nil {
		ar = evalArena{free: stackAr[:]}
	} else {
		v := coefficientViewOf(x)
		ar = ev.arena(4*uint64(v.count) + 2)
		defer ev.release(&ar)
	}
	base := ev.factorBase(&ar, x)
	r := ev.powRational(&base, y, e)
	if !ev.ok() {
		return ev.failure(op)
	}
	// Integral y > 0 keeps the repeated-multiplication cohort y·e; y < 0
	// and nonintegers use the shortest exact form.
	cohort := e.integer && !y.negative()
	ideal := r.h
	if cohort {
		ideal = powSaturatedProduct(y, x.exponent())
	}
	switch {
	case !r.finite:
		return ev.powInexact(x, y, neg, &ctx, ws, op)
	case r.overflow && r.tenPower:
		// 10^(A·y) with A·y beyond int64: a range verdict, exact or not,
		// except that a bare cohort at exponent 0 has an unstorable
		// coefficient, exactly as for any other base.
		if p == 0 && cohort && x.exponent() == 0 && !r.tiny {
			ev.fail(evaluationStatus{code: ErrInsufficientStorage})
			return ev.failure(op)
		}
		if p == 0 || !ctx.guarded() {
			return contextFailure(op, ErrExponentRange)
		}
		if ctx.rounding == Exact {
			return contextExactRefusal(op)
		}
		return ev.powOutOfRange(neg, r.tiny, &ctx, op)
	case r.overflow:
		// S has more than 2^62 digits.
		if p == 0 {
			if cohort && x.exponent() == 0 || !cohort && !r.tiny {
				ev.fail(evaluationStatus{code: ErrInsufficientStorage})
				return ev.failure(op)
			}
			return contextFailure(op, ErrExponentRange)
		}
		return ev.powInexact(x, y, neg, &ctx, ws, op)
	}
	if p != 0 {
		limit := p + 3
		if ctx.rounding == Exact {
			limit = p
		}
		if r.longer(&base, limit) {
			// Not a boundary the finisher can see: the enclosure decides.
			return ev.powInexact(x, y, neg, &ctx, ws, op)
		}
	} else {
		if cohort && (ideal < math.MinInt32 || ideal > math.MaxInt32) || !cohort && r.h < math.MinInt32 {
			return contextFailure(op, ErrExponentRange)
		}
		// The published coefficient is S followed by the cohort zeros, both
		// known here: refuse the digit cap before any allocation.
		if limit := ev.meter.budget.MaxDigits; limit != 0 {
			pad := powPad(r.h, ideal, cohort)
			if pad >= limit || r.longer(&base, limit-pad) {
				ev.fail(ev.meter.resultDigits(math.MaxUint64))
				return ev.failure(op)
			}
		}
	}
	root := base.c
	if base.unit() {
		r.m = 0 // 1^m
	} else {
		var perfect bool
		root, perfect = ev.intRootPower(base.c, uint64(r.n))
		if !ev.ok() {
			return ev.failure(op)
		}
		if !perfect {
			return ev.powInexact(x, y, neg, &ctx, ws, op)
		}
	}
	return ev.powExact(root, r, neg, ideal, cohort, &ctx, op)
}

// isHalfInline reports whether an inline Decimal y equals +0.5 or -0.5
// in any cohort (e.g. 0.5, 0.500, 5E-1, 50E-2).
func isHalfInline(y Decimal) (ok, neg bool) {
	if y.slow != nil {
		return false, false
	}
	e := y.exponent()
	if e == -1 {
		return y.words.hi == 0 && y.words.lo == 5, y.negative()
	}
	if e > -1 || e < -38 {
		return false, false
	}
	// y = ±5 * 10^k * 10^(-1-k), with k = -1 - e in [1, 37].
	k := uint64(-1 - int64(e))
	if k <= 18 {
		return y.words.hi == 0 && y.words.lo == 5*pow10Words[k&31], y.negative()
	}
	p := pow10Wide[k&63]
	hi, lo := bits.Mul64(p.lo, 5)
	return y.words.lo == lo && y.words.hi == p.hi*5+hi, y.negative()
}

// stripTrailingZerosInline strips all trailing decimal zeros from a nonzero
// inline coefficient w, returning the reduced coefficient and the zero count.
func stripTrailingZerosInline(w uint128) (uint128, int64) {
	if w.hi == 0 {
		if w.lo%10 != 0 {
			return w, 0
		}
		lo, stripped := arith.StripTrailingZeros10Word(w.lo, 19)
		return uint128{lo: lo}, int64(stripped)
	}
	if w.lo&1 != 0 {
		return w, 0
	}
	w, tz := inlineStripWide(w, 38)
	if w.hi == 0 && w.lo%10 == 0 {
		lo, extra := arith.StripTrailingZeros10Word(w.lo, 19)
		return uint128{lo: lo}, tz + int64(extra)
	}
	return w, tz
}

// reduceInlinePositive returns x reduced to shortest form when its reduced
// exponent fits int32; ok is false if stripping trailing zeros would exceed
// MaxInt32.
func reduceInlinePositive(x Decimal) (Decimal, bool) {
	w, tz := stripTrailingZerosInline(x.words)
	if tz == 0 {
		return x, true
	}
	e64 := int64(x.exponent()) + tz
	if e64 > math.MaxInt32 {
		return Decimal{}, false
	}
	return inlineDecimal(w, int32(e64), false), true
}

// powHalf dispatches y = ±0.5 directly through Sqrt (and certified reciprocal
// for y = -0.5), preserving PowDecimal's shortest exact cohort, conditions,
// guards, traps, budget accounting, and Error.Op/Remedy semantics.
func (ev *evaluator) powHalf(x, y Decimal, negHalf bool, ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error, bool) {
	budgeted := ev.meter.budget != (Budget{})
	if budgeted {
		// Exponent classification precedes domain checks on a negative base.
		if !ev.charge(11) {
			res, cond, err := ev.failure(op)
			return res, cond, err, true
		}
	}
	if x.isZero() {
		// x == 0 with y == -0.5 already returned ErrDivisionByZero above.
		result := ev.publish(nil, 0, false)
		if !ev.ok() {
			res, cond, err := ev.failure(op)
			return res, cond, err, true
		}
		return result, 0, nil, true
	}
	if x.negative() {
		res, cond, err := contextFailure(op, ErrInvalidOperation)
		return res, cond, err, true
	}
	if x.slow == nil {
		xr, ok := reduceInlinePositive(x)
		if !ok {
			return Decimal{}, 0, nil, false
		}
		if !negHalf {
			res, cond, err, handled := ev.powPosHalfInline(xr, ctx, budgeted, op)
			return res, cond, err, handled
		}
		res, cond, err, handled := ev.powNegHalfInline(xr, x, y, ctx, ws, budgeted, op)
		return res, cond, err, handled
	}
	// Slow x with y = +0.5, unbudgeted and moderate precision (or exact):
	// reduce x if it does not clamp at MaxInt32, then dispatch to Sqrt.
	if !negHalf && !budgeted && (ctx.precision == 0 || ctx.precision <= 4096) {
		xr := x.Reduce()
		if xr.slow == nil || xr.slowLimbs()[0]%10 != 0 {
			res, cond, err := xr.sqrtContext(ctx, limits{}, op, nil)
			return res, cond, rewritePowRemedy(err), true
		}
	}
	return Decimal{}, 0, nil, false
}

func rewritePowRemedy(err error) error {
	if ce, ok := err.(*Error); ok && (ce.Remedy == sqrtRemedy || ce.Remedy == divRemedy) {
		ce.Remedy = powDecimalRemedy
	}
	return err
}

// powPosHalfInline computes xr^0.5 for a positive reduced inline xr. Because
// 10 does not divide xr's coefficient, any exact square root R·10^⌊e/2⌋ is
// already in shortest form (10 ∤ R), matching PowDecimal's exact cohort.
func (ev *evaluator) powPosHalfInline(xr Decimal, ctx Context, budgeted bool, op string) (Decimal, Conditions, error, bool) {
	if !budgeted {
		if ctx.precision == 0 {
			if root, exact, ok := xr.sqrtExactInline(xr.exponent()>>1, limits{}); ok {
				if !exact {
					return Decimal{}, 0, conditionError(op, Inexact, powDecimalRemedy), true
				}
				return root, 0, nil, true
			}
			res, cond, err := xr.sqrtUnlimited(limits{}, op, nil)
			return res, cond, rewritePowRemedy(err), true
		}
		if ctx.precision <= sqrtInlineMaxPrecision {
			if res, cond, err, ok := xr.sqrtContextInline(&ctx, 0, op); ok {
				return res, cond, err, true
			}
			res, cond, err := xr.sqrtContext(ctx, limits{}, op, nil)
			return res, cond, rewritePowRemedy(err), true
		}
		// High precision (including MaxUint32): check exact inline root first
		// so exact squares never allocate p-digit scratch.
		if root, exact, ok := xr.sqrtExactInline(xr.exponent()>>1, limits{}); ok {
			if exact {
				if res, cond, err, ok := finishExactInlineRoot(root, &ctx, 0, op); ok {
					return res, cond, err, true
				}
				return Decimal{}, 0, nil, false
			}
			if ctx.rounding == Exact {
				res, cond, err := contextExactRefusal(op)
				return res, cond, err, true
			}
		}
		res, cond, err := xr.sqrtContext(ctx, limits{}, op, nil)
		return res, cond, rewritePowRemedy(err), true
	}

	// Budgeted path: check exact inline root first for huge precisions so
	// exact squares stay cheap under tight budgets.
	if ctx.precision > sqrtInlineMaxPrecision {
		if !ev.charge(16) {
			res, cond, err := ev.failure(op)
			return res, cond, err, true
		}
		if root, exact, ok := xr.sqrtExactInline(xr.exponent()>>1, limits{}); ok {
			if exact {
				if s := ev.meter.resultDigits(root.CoefficientDigits()); s.code != 0 {
					ev.fail(s)
					res, cond, err := ev.failure(op)
					return res, cond, err, true
				}
				if res, cond, err, ok := finishExactInlineRoot(root, &ctx, ev.meter.budget.MaxDigits, op); ok {
					return res, cond, err, true
				}
				return Decimal{}, 0, nil, false
			}
			if ctx.rounding == Exact {
				res, cond, err := contextExactRefusal(op)
				return res, cond, err, true
			}
		}
	}

	est, estErr := cost.EstimateSqrt(ShapeOf(xr), ctx.Spec())
	switch {
	case estErr == nil:
		ev.fail(ev.meter.phase(est.WorkUnits, est.HeapBytes))
	case estErr == ErrInsufficientStorage && ev.meter.budget.MaxWork != 0:
		ev.fail(ev.meter.unitRefusal())
	default:
		ev.charge(1)
	}
	if !ev.ok() {
		res, cond, err := ev.failure(op)
		return res, cond, err, true
	}
	lim := limits{
		MaxDigits:     ev.meter.budget.MaxDigits,
		MaxAllocBytes: ev.meter.budget.MaxAllocBytes,
	}
	var res Decimal
	var cond Conditions
	var err error
	if ctx.precision == 0 {
		res, cond, err = xr.sqrtUnlimited(lim, op, nil)
	} else {
		res, cond, err = xr.sqrtContext(ctx, lim, op, nil)
	}
	err = rewritePowRemedy(err)
	if oe, ok := err.(*Error); ok && lim.MaxDigits != 0 && oe.Code == ErrInsufficientStorage && oe.Resource == 0 {
		ev.fail(ev.meter.resultDigits(math.MaxUint64))
		r, c, e := ev.failure(op)
		return r, c, e, true
	}
	if err == nil {
		if s := ev.meter.resultDigits(res.CoefficientDigits()); s.code != 0 {
			ev.fail(s)
			r, c, e := ev.failure(op)
			return r, c, e, true
		}
	}
	return res, cond, err, true
}

func finishExactInlineRoot(root Decimal, ctx *Context, maxDigits uint64, op string) (Decimal, Conditions, error, bool) {
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (int64(ctx.precision) - 1)
	}
	t := int64(root.exponent())
	return finishContextInline(root.words, divExactClass, t, etiny, t, false, ctx, maxDigits, op)
}

// powNegHalfInline computes xr^(-0.5) = 1/sqrt(xr) for a positive reduced
// inline xr. Exact square roots dispatch directly to One/root (single
// rounding, exact shortest cohort); irrational roots at p <= 34 use a
// certified wide256 bracket r < sqrt(N) < r+1 and compare floor(2·10^K/(r+1))
// with ceil(2·10^K/r)-1, falling back to powInexact only on rare TMD ties.
func (ev *evaluator) powNegHalfInline(xr, x, y Decimal, ctx Context, ws *ball.Workspace, budgeted bool, op string) (Decimal, Conditions, error, bool) {
	if ctx.precision == 0 {
		if budgeted {
			est, err := cost.EstimateSqrt(ShapeOf(xr), ctx.Spec())
			if err == nil {
				ev.fail(ev.meter.phase(est.WorkUnits, est.HeapBytes))
			} else if err == ErrInsufficientStorage && ev.meter.budget.MaxWork != 0 {
				ev.fail(ev.meter.unitRefusal())
			}
			if !ev.ok() {
				r, c, e := ev.failure(op)
				return r, c, e, true
			}
		}
		root, exact, ok := xr.sqrtExactInline(xr.exponent()>>1, limits{})
		if !ok {
			return Decimal{}, 0, nil, false
		}
		if !exact {
			return Decimal{}, 0, conditionError(op, Inexact, powDecimalRemedy), true
		}
		res, cond, err := ev.powInvExactRoot(root, ctx, budgeted, op)
		return res, cond, err, true
	}

	if ctx.precision > 34 {
		// Probe exact inline root first so exact powers (e.g. 4^-0.5 at huge p)
		// finish without huge allocations, and Exact mode refuses irrational fast.
		if root, exact, ok := xr.sqrtExactInline(xr.exponent()>>1, limits{}); ok {
			if exact {
				if !budgeted {
					if exactInv, err := One().divExact(root, limits{}, op); err == nil && exactInv.slow == nil {
						if res, cond, err, ok := finishExactInlineRoot(exactInv, &ctx, 0, op); ok {
							return res, cond, err, true
						}
					}
				}
				res, cond, err := ev.powInvExactRoot(root, ctx, budgeted, op)
				return res, cond, err, true
			}
			if ctx.rounding == Exact {
				res, cond, err := contextExactRefusal(op)
				return res, cond, err, true
			}
		}
		res, cond, err := ev.powInexact(x, y, false, &ctx, ws, op)
		return res, cond, err, true
	}

	if budgeted {
		estSqrt, err1 := cost.EstimateSqrt(ShapeOf(xr), ctx.Spec())
		estDiv, err2 := cost.EstimateDiv(ShapeOf(One()), Shape{Digits: uint64(ctx.precision) + 3}, ctx.Spec())
		switch {
		case err1 == nil && err2 == nil:
			w, ok1 := arithmeticAdd(estSqrt.WorkUnits, estDiv.WorkUnits)
			h, ok2 := arithmeticAdd(estSqrt.HeapBytes, estDiv.HeapBytes)
			if ok1 && ok2 {
				ev.fail(ev.meter.phase(w, h))
			} else if ev.meter.budget.MaxWork != 0 {
				ev.fail(ev.meter.unitRefusal())
			}
		case (err1 == ErrInsufficientStorage || err2 == ErrInsufficientStorage) && ev.meter.budget.MaxWork != 0:
			ev.fail(ev.meter.unitRefusal())
		default:
			ev.charge(1)
		}
		if !ev.ok() {
			r, c, e := ev.failure(op)
			return r, c, e, true
		}
	}

	dx := inlineDigits(xr.words)
	w := uint64(ctx.precision) + 3
	minS := max(2*w-1, dx)
	k := int64(minS - dx)
	if (int64(xr.exponent())-k)&1 != 0 {
		k++
	}
	if dx+uint64(k) > 75 {
		return Decimal{}, 0, nil, false
	}

	n := scaleInlineWide256(xr.words, uint64(k))
	r, rem, ok := sqrtWideRem(n)
	if !ok {
		return Decimal{}, 0, nil, false
	}
	if rem == (wide256{}) {
		// Exact square root: compute reduced root and divide 1/root once.
		root, exact, ok := xr.sqrtExactInline(xr.exponent()>>1, limits{})
		if !ok || !exact {
			return Decimal{}, 0, nil, false
		}
		res, cond, err := ev.powInvExactRoot(root, ctx, budgeted, op)
		return res, cond, err, true
	}

	// Irrational square root: r < sqrt(N) < r+1 strictly, so 1/sqrt(x) is irrational.
	if ctx.rounding == Exact {
		res, cond, err := contextExactRefusal(op)
		return res, cond, err, true
	}

	ts := (int64(xr.exponent()) - k) >> 1
	dr := int64(inlineDigits(r))
	adj := -ts - dr // exact adjusted exponent of 1/sqrt(xr)
	var etiny int64
	t := adj - int64(ctx.precision) + 1
	if ctx.guarded() {
		if adj > int64(ctx.emax) {
			res, cond, err := ev.overflow(false, &ctx, op)
			return res, cond, err, true
		}
		etiny = int64(ctx.emin) - (int64(ctx.precision) - 1)
		if t < etiny {
			t = etiny
		}
	}

	K := -ts - t
	if K < 0 {
		var empty [1]uint32
		res, cond, err := ev.finish(empty[:0], divBelow, t, etiny, t, false, &ctx, op)
		return res, cond, err, true
	}
	if K <= 76 {
		num := pow10Wide256[K&127]
		num.mulSmall(2) // 2 * 10^K < 2^254
		rPlus1 := uint128{lo: r.lo + 1, hi: r.hi}
		if rPlus1.lo == 0 {
			rPlus1.hi++
		}
		loQ, _, okLo := divWideAny(num, rPlus1)
		hiQ, hiRem, okHi := divWideAny(num, r)
		if okLo && okHi {
			if hiRem == (uint128{}) {
				var borrow uint64
				hiQ.lo, borrow = bits.Sub64(hiQ.lo, 1, 0)
				hiQ.hi -= borrow
			}
			if loQ == hiQ {
				// Certified: floor(2*v/10^t) == loQ exactly.
				q := uint128{lo: loQ.lo>>1 | loQ.hi<<63, hi: loQ.hi >> 1}
				class := divBelow
				if loQ.lo&1 != 0 {
					class = divAbove
				}
				if q == (uint128{}) {
					var empty [1]uint32
					res, cond, err := ev.finish(empty[:0], class, t, etiny, t, false, &ctx, op)
					return res, cond, err, true
				}
				if res, cond, err, ok := finishContextInline(q, class, t, etiny, t, false, &ctx, ev.meter.budget.MaxDigits, op); ok {
					return res, cond, err, true
				}
			}
		}
	}
	// Rare TMD boundary or carry-out overflow: fall back to certified ball path.
	res, cond, err := ev.powInexact(x, y, false, &ctx, ws, op)
	return res, cond, err, true
}

func (ev *evaluator) powInvExactRoot(root Decimal, ctx Context, budgeted bool, op string) (Decimal, Conditions, error) {
	if budgeted && ctx.precision == 0 {
		est, err := cost.EstimateDiv(ShapeOf(One()), ShapeOf(root), ctx.Spec())
		switch {
		case err == nil:
			ev.fail(ev.meter.phase(est.WorkUnits, est.HeapBytes))
		case err == ErrInsufficientStorage && ev.meter.budget.MaxWork != 0:
			ev.fail(ev.meter.unitRefusal())
		default:
			ev.charge(1)
		}
		if !ev.ok() {
			return ev.failure(op)
		}
	}
	lim := limits{
		MaxDigits:     ev.meter.budget.MaxDigits,
		MaxAllocBytes: ev.meter.budget.MaxAllocBytes,
	}
	var res Decimal
	var cond Conditions
	var err error
	if ctx.precision == 0 {
		res, err = One().divExact(root, lim, op)
	} else {
		res, cond, err = One().divContext(root, ctx, lim, op)
	}
	err = rewritePowRemedy(err)
	if oe, ok := err.(*Error); ok && lim.MaxDigits != 0 && oe.Code == ErrInsufficientStorage && oe.Resource == 0 {
		ev.fail(ev.meter.resultDigits(math.MaxUint64))
		return ev.failure(op)
	}
	if err == nil {
		if s := ev.meter.resultDigits(res.CoefficientDigits()); s.code != 0 {
			ev.fail(s)
			return ev.failure(op)
		}
	}
	return res, cond, err
}

// scaleInlineWide256 returns w * 10^k in wide256 for w * 10^k < 2^256.
func scaleInlineWide256(w uint128, k uint64) wide256 {
	if w.hi == 0 {
		n := pow10Wide256[k&127]
		n.mulSmall(w.lo)
		return n
	}
	n := mulWide(w, pow10Wide[min(k, 38)&63])
	for rest := uint64(max(k, 38)) - 38; rest > 0; {
		step := min(rest, 19)
		n.mulSmall(pow10Words[step&31])
		rest -= step
	}
	return n
}

// divWideAny divides a wide256 numerator by a nonzero uint128 divisor.
func divWideAny(u wide256, v uint128) (q, r uint128, ok bool) {
	if v.hi != 0 {
		return divWide(u, v)
	}
	if u[3] != 0 || u[2] >= v.lo {
		return uint128{}, uint128{}, false
	}
	q.hi, r.lo = bits.Div64(u[2], u[1], v.lo)
	q.lo, r.lo = bits.Div64(r.lo, u[0], v.lo)
	return q, r, true
}

// powInexact settles a power that is not a finite decimal with at most p+3
// significant digits: bare and Exact forms refuse, others certify via core/ball.
func (ev *evaluator) powInexact(x, y Decimal, neg bool, ctx *Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, powDecimalRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	remBudget := ev.meter.budget
	if remBudget.MaxWork != 0 {
		remBudget.MaxWork = ev.meter.remaining
		if remBudget.MaxWork == 0 {
			ev.fail(ev.meter.unitRefusal())
			return ev.failure(op)
		}
	}

	// Tier-1 zero-alloc fast path for inline operands at p <= 34.
	if x.slow == nil && y.slow == nil {
		p := ctx.precision
		if p <= 16 {
			bx := ball.FromDecimalInline128(x.words.lo, x.words.hi, x.exponent(), false)
			by := ball.FromDecimalInline128(y.words.lo, y.words.hi, y.exponent(), y.negative())
			b := ball.Pow128(bx, by)
			if neg {
				b = b.Negate()
			}
			if lo, hi, e10, n, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, n, dir, 128, *ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			bx := ball.FromDecimalInline256(x.words.lo, x.words.hi, x.exponent(), false)
			by := ball.FromDecimalInline256(y.words.lo, y.words.hi, y.exponent(), y.negative())
			b := ball.Pow256(bx, by)
			if neg {
				b = b.Negate()
			}
			if lo, hi, e10, n, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, n, dir, 256, *ctx, op); done {
					return res, cond, err
				}
			}
		}
	}

	// Check if |x| is a slow operand very close to 1 to avoid ln(|x|) cancellation.
	absX := x.Abs()
	delta, nearOne, status := nearOneDelta(absX, &ev.meter)
	if status.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, status)
	}
	if remBudget.MaxWork != 0 {
		remBudget.MaxWork = ev.meter.remaining
	}
	yAdj := decimalAdjusted(y)
	p := ctx.precision

	return ballCertify(ws, *ctx, remBudget, op, 0, neg, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		extra := 64
		if yAdj > 0 {
			extra += int(min(yAdj*4, 64))
		}
		workP := precBits + extra
		var lx ball.Ball
		if nearOne {
			db := decimalToBall(w, delta, workP)
			two := ball.FromUint64(w, 2, false)
			zArg := ball.Div(w, db, ball.Add(w, two, db, workP), workP)
			lx = ball.Atanh(w, zArg, workP).ScalePow2(1)
		} else {
			bx := decimalToBall(w, absX, workP)
			lx = ball.Ln(w, bx, workP)
		}
		by := decimalToBall(w, y, workP)
		z := ball.Mul(w, by, lx, workP)
		if z.IsWide() || w.Aborted() {
			return ball.WideBall(), ballRangeWide
		}
		if topBit, zNeg, ok := ballCertifiedTopBit(z); ok {
			if topBit >= 39 {
				if !zNeg {
					return ball.Ball{}, ballRangeHuge
				}
				return ball.Ball{}, ballRangeTiny
			}
			if topBit < -int64(p)*4-32 {
				if !zNeg {
					return ball.Ball{}, ballRangeNearOneAbove
				}
				return ball.Ball{}, ballRangeNearOneBelow
			}
		}
		res := ball.Exp(w, z, precBits)
		if neg {
			res = res.Negate()
		}
		return res, ballRangeOK
	})
}

// powOutOfRange publishes a guarded overflow or a value below a tenth of
// the Etiny quantum.
func (ev *evaluator) powOutOfRange(neg, tiny bool, ctx *Context, op string) (Decimal, Conditions, error) {
	if !tiny {
		return ev.overflow(neg, ctx, op)
	}
	etiny := int64(ctx.emin) - (int64(ctx.precision) - 1)
	var r [1]uint32
	return ev.finish(r[:0], divBelow, etiny, etiny, etiny, neg, ctx, op)
}

// powSaturatedProduct is y·e for an integral |y| > MaxInt32, saturated far
// outside the int32 range; only comparisons with stored exponents use it.
// One such product is a stored exponent: 2^31·(−1) = MinInt32.
func powSaturatedProduct(y Decimal, e int32) int64 {
	const far = int64(1) << 62
	switch {
	case e == 0:
		return 0
	case e == -1 && y.Equal(inlineDecimal(uint128{lo: 1 << 31}, 0, false)):
		return math.MinInt32
	case y.negative() != (e < 0):
		return -far
	default:
		return far
	}
}

// powInt32 is PowDecimal on an int32-valued exponent: Pow's semantics,
// admitted as one phase of Pow's completion Cost (its work plus cumulative
// heap bound), then the adaptive family's result digit cap.
func (ev *evaluator) powInt32(x Decimal, n int32, ctx Context, op string) (Decimal, Conditions, error) {
	est, err := cost.EstimatePow(ShapeOf(x), n, ctx.Spec())
	switch {
	case err == nil:
		ev.fail(ev.meter.phase(est.WorkUnits, est.HeapBytes))
	case err == ErrInsufficientStorage && ev.meter.budget.MaxWork != 0:
		ev.fail(ev.meter.unitRefusal())
	default:
		ev.charge(1) // a shape-determined refusal: Pow refuses before work
	}
	if !ev.ok() {
		return ev.failure(op)
	}
	// Pow refuses its digit cap before allocating; only that cap can refuse
	// storage for a result of at most cap digits, so its storage refusal is
	// the adaptive digit limit.
	limit := ev.meter.budget.MaxDigits
	result, conditions, err := x.powContext(n, ctx, limits{MaxDigits: limit}, op, nil)
	if oe, ok := err.(*Error); ok && limit != 0 && oe.Code == ErrInsufficientStorage && oe.Resource == 0 {
		ev.fail(ev.meter.resultDigits(math.MaxUint64))
		return ev.failure(op)
	}
	if ce, ok := err.(*Error); ok && ce.Remedy == powRemedy {
		ce.Remedy = powDecimalRemedy
	}
	// A refusal returns zero, which one digit always admits.
	if s := ev.meter.resultDigits(result.CoefficientDigits()); s.code != 0 {
		ev.fail(s)
		return ev.failure(op)
	}
	return result, conditions, err
}

// powExponent classifies y = cy·10^ey from its digits, never by converting
// it to a machine integer: integrality, int32 fit and parity, or, for a
// noninteger, the reduced denominator 2^alpha·5^beta.
type powExponent struct {
	integer     bool
	small       bool
	n32         int32
	odd         bool
	alpha, beta uint64
}

func (ev *evaluator) classifyExponent(y Decimal) powExponent {
	if y.slow == nil {
		return ev.classifyExponentInline(y)
	}
	v := coefficientViewOf(y)
	digits, _ := arithmeticDigits(&v)
	if !ev.charge(uint64(v.count) + 10) {
		return powExponent{}
	}
	tz := countTrailingZeros(&v)
	ey := int64(y.exponent())
	var c powExponent
	if ey+int64(tz) >= 0 {
		c.integer = true
		c.odd = ey <= 0 && quantizeDigit(&v, uint64(-ey))%2 == 1
		if int64(digits)+ey <= 10 {
			var n uint64
			for i := int64(digits) - 1; i >= max(0, -ey); i-- {
				n = 10*n + uint64(quantizeDigit(&v, uint64(i)))
			}
			for range max(0, ey) {
				n *= 10
			}
			limit := uint64(math.MaxInt32)
			if y.negative() {
				limit++
			}
			if n <= limit {
				c.small = true
				c.n32 = int32(int64(n))
				if y.negative() {
					c.n32 = int32(-int64(n))
				}
			}
		}
		return c
	}
	// y = cy/10^K, K = −ey, reduces by 2^min(K, v2(cy)) and 5^min(K, v5(cy)).
	k := uint64(-ey)
	var two, five uint64
	switch last := quantizeDigit(&v, tz); {
	case last%2 == 0:
		two = ev.coefficientValuation(&v, tz, 2, k-tz)
	case last == 5:
		five = ev.coefficientValuation(&v, tz, 5, k-tz)
	}
	c.alpha = k - min(k, tz+two)
	c.beta = k - min(k, tz+five)
	return c
}

// classifyExponentInline classifies an inline Decimal exponent completely in
// registers with zero heap allocations.
func (ev *evaluator) classifyExponentInline(y Decimal) powExponent {
	if !ev.charge(11) {
		return powExponent{}
	}
	w, tz := stripTrailingZerosInline(y.words)
	ey := int64(y.exponent())
	var c powExponent
	if sum := ey + tz; sum >= 0 {
		c.integer = true
		c.odd = sum == 0 && w.lo&1 == 1
		if w.hi == 0 && sum <= 10 {
			hi, lo := bits.Mul64(w.lo, pow10Words[uint64(sum)&31])
			limit := uint64(math.MaxInt32)
			if y.negative() {
				limit++
			}
			if hi == 0 && lo <= limit {
				c.small = true
				c.n32 = int32(int64(lo))
				if y.negative() {
					c.n32 = int32(-int64(lo))
				}
			}
		}
		return c
	}
	// y = ±w / 10^rem with 10 ∤ w, rem = -(ey + tz) >= 1.
	rem := uint64(-(ey + tz))
	var two, five uint64
	if w.lo&1 == 0 {
		var tz2 uint64
		if w.lo != 0 {
			tz2 = uint64(bits.TrailingZeros64(w.lo))
		} else {
			tz2 = 64 + uint64(bits.TrailingZeros64(w.hi))
		}
		two = min(tz2, rem)
	} else {
		five = inlineValuation5(w, rem)
	}
	c.alpha = rem - two
	c.beta = rem - five
	return c
}

// inlineValuation5 returns min(v_5(w), limit) for a nonzero uint128 w.
func inlineValuation5(w uint128, limit uint64) uint64 {
	// Since 2^64 ≡ 1 (mod 5), w % 5 == (w.hi%5 + w.lo%5) % 5.
	if limit == 0 || (w.hi%5+w.lo%5)%5 != 0 {
		return 0
	}
	const pow5_12 = uint64(244_140_625)
	var count uint64
	if w.hi != 0 {
		for count+12 <= limit && w.hi != 0 {
			qh, rem := bits.Div64(0, w.hi, pow5_12)
			ql, rem := bits.Div64(rem, w.lo, pow5_12)
			if rem != 0 {
				break
			}
			w = uint128{lo: ql, hi: qh}
			count += 12
		}
		for count < limit && w.hi != 0 {
			qh, rem := bits.Div64(0, w.hi, 5)
			ql, rem := bits.Div64(rem, w.lo, 5)
			if rem != 0 {
				return count
			}
			w = uint128{lo: ql, hi: qh}
			count++
		}
	}
	v := w.lo
	for count+12 <= limit && v%pow5_12 == 0 {
		v /= pow5_12
		count += 12
	}
	for count < limit && v%5 == 0 {
		v /= 5
		count++
	}
	return count
}

// coefficientValuation is min(v_p(C/10^tz), limit) from an admitted copy.
func (ev *evaluator) coefficientValuation(v *coefficientView, tz uint64, p, limit uint64) uint64 {
	n9 := 2 * v.count
	ar := ev.arena(2*uint64(n9) + 2)
	defer ev.release(&ar)
	buf, tmp := ev.take(&ar, n9+1), ev.take(&ar, n9+1)
	if !ev.ok() || !ev.charge(2*uint64(n9)) {
		return 0
	}
	used := evalUnpackView(buf, v)
	evalShiftRightDigits(buf[:used], tz)
	_, n := ev.valuation(evalTrimLimbs(buf[:used]), tmp, p, limit)
	return n
}

// valuation divides the trimmed integer n by p ∈ {2, 5} while divisible,
// at most limit times, alternating with tmp, and returns the quotient.
// Uses O(1) low-limb divisibility probes (since 10^9 = 2^9·5^9), branch-free
// bit shifts for p=2, and an exponential valuationLadder for high powers.
func (ev *evaluator) valuation(n, tmp []uint32, p, limit uint64) ([]uint32, uint64) {
	if len(n) == 0 || limit == 0 {
		return n, 0
	}
	var count uint64
	if p == 2 {
		// Fast O(1) check on low limb: 10^9 = 2^9 * 5^9, so v_2(n) < 9 iff
		// bits.TrailingZeros32(n[0]) < 9.
		z0 := min(uint64(bits.TrailingZeros32(n[0])), 9, limit)
		if z0 == 0 {
			return n, 0
		}
		if z0 < 9 || z0 == limit || len(n) == 1 {
			if len(n) == 1 {
				z0 = min(uint64(bits.TrailingZeros32(n[0])), limit)
			}
			return ev.divPow2Limbs(n, tmp, uint(z0)), z0
		}
		// Strip up to 2 chunks of 2^34 (pure bit shifts, zero DIVQ) before
		// escalating to the exponential ladder on large numbers.
		const shift34 = 34
		const mask34 = (uint64(1) << shift34) - 1
		chunks := 0
		for len(n) > 0 && count+shift34 <= limit {
			if n[0]&511 != 0 {
				break
			}
			if len(n) >= 2 {
				lo2 := uint64(n[0]) + uint64(n[1])*evalLimbBase
				if lo2&((1<<18)-1) != 0 {
					break
				}
			}
			if !ev.charge(uint64(len(n))) {
				return n, count
			}
			var r uint64
			for i := len(n) - 1; i >= 0; i-- {
				cur := r*evalLimbBase + uint64(n[i])
				tmp[i] = uint32(cur >> shift34)
				r = cur & mask34
			}
			if r != 0 {
				break
			}
			n, tmp = evalTrimLimbs(tmp[:len(n)]), n[:cap(n)]
			count += shift34
			chunks++
			if chunks == 2 && len(n) >= 8 && limit-count >= 128 {
				var added uint64
				n, added = ev.valuationLadder(n, 2, limit-count)
				count += added
				if !ev.ok() {
					return n, count
				}
				break
			}
		}
		// Finish remaining factors of 2 (< 34 or remaining after ladder).
		for len(n) > 0 && count < limit {
			rem := limit - count
			z := min(uint64(bits.TrailingZeros32(n[0])), 9, rem)
			if len(n) == 1 {
				z = min(uint64(bits.TrailingZeros32(n[0])), rem)
			} else if z == 9 && rem > 9 {
				lo2 := uint64(n[0]) + uint64(n[1])*evalLimbBase
				z = min(uint64(bits.TrailingZeros64(lo2)), 18, rem)
				if len(n) == 2 {
					z = min(uint64(bits.TrailingZeros64(lo2)), rem)
				}
			}
			if z == 0 {
				break
			}
			n, tmp = ev.divPow2Limbs(n, tmp, uint(z)), n[:cap(n)]
			if !ev.ok() {
				return n, count
			}
			count += z
		}
		return n, count
	}

	// p == 5.
	const pow5_14 = uint64(6_103_515_625) // 5^14 < 2^64/10^9
	const step5 = uint64(14)
	z0 := valuation5LowLimb(n[0], min(9, limit))
	if z0 == 0 {
		return n, 0
	}
	if z0 < 9 || z0 == limit || len(n) == 1 {
		if len(n) == 1 {
			z0 = valuation5Word(uint64(n[0]), limit)
		}
		return ev.divExactSmallLimbs(n, tmp, pow5Uint64(z0)), z0
	}
	chunks := 0
	for len(n) > 0 && count+step5 <= limit {
		if n[0]%1_953_125 != 0 {
			break
		}
		if len(n) >= 2 {
			lo2 := uint64(n[0]) + uint64(n[1])*evalLimbBase
			if lo2%pow5_14 != 0 {
				break
			}
		}
		if !ev.charge(uint64(len(n))) {
			return n, count
		}
		var r uint64
		for i := len(n) - 1; i >= 0; i-- {
			cur := r*evalLimbBase + uint64(n[i])
			tmp[i], r = uint32(cur/pow5_14), cur%pow5_14
		}
		if r != 0 {
			break
		}
		n, tmp = evalTrimLimbs(tmp[:len(n)]), n[:cap(n)]
		count += step5
		chunks++
		if chunks == 2 && len(n) >= 8 && limit-count >= 64 {
			var added uint64
			n, added = ev.valuationLadder(n, 5, limit-count)
			count += added
			if !ev.ok() {
				return n, count
			}
			break
		}
	}
	// Finish remaining factors of 5 (< 14 or remaining after ladder).
	for len(n) > 0 && count < limit {
		rem := limit - count
		var z uint64
		if len(n) == 1 {
			z = valuation5Word(uint64(n[0]), rem)
		} else {
			z = valuation5LowLimb(n[0], min(9, rem))
			if z == 9 && rem > 9 {
				lo2 := uint64(n[0]) + uint64(n[1])*evalLimbBase
				maxZ := min(uint64(14), rem)
				for z < maxZ && lo2%pow5Uint64(z+1) == 0 {
					z++
				}
			}
		}
		if z == 0 {
			break
		}
		n, tmp = ev.divExactSmallLimbs(n, tmp, pow5Uint64(z)), n[:cap(n)]
		if !ev.ok() {
			return n, count
		}
		count += z
	}
	return n, count
}

func valuation5LowLimb(v uint32, limit uint64) uint64 {
	if v == 0 {
		return limit
	}
	var c uint64
	for c < limit && v%5 == 0 {
		v /= 5
		c++
	}
	return c
}

func valuation5Word(v, limit uint64) uint64 {
	var c uint64
	for c < limit && v%5 == 0 {
		v /= 5
		c++
	}
	return c
}

func pow5Uint64(k uint64) uint64 {
	switch k {
	case 0:
		return 1
	case 1:
		return 5
	case 2:
		return 25
	case 3:
		return 125
	case 4:
		return 625
	case 5:
		return 3_125
	case 6:
		return 15_625
	case 7:
		return 78_125
	case 8:
		return 390_625
	case 9:
		return 1_953_125
	case 10:
		return 9_765_625
	case 11:
		return 48_828_125
	case 12:
		return 244_140_625
	case 13:
		return 1_220_703_125
	case 14:
		return 6_103_515_625
	}
	p := uint64(6_103_515_625)
	for range k - 14 {
		p *= 5
	}
	return p
}

// divPow2Limbs divides n by 2^s (exact, 1 <= s <= 34) into tmp and trims.
func (ev *evaluator) divPow2Limbs(n, tmp []uint32, s uint) []uint32 {
	if !ev.charge(uint64(len(n))) {
		return n
	}
	mask := (uint64(1) << s) - 1
	var r uint64
	for i := len(n) - 1; i >= 0; i-- {
		cur := r*evalLimbBase + uint64(n[i])
		tmp[i] = uint32(cur >> s)
		r = cur & mask
	}
	return evalTrimLimbs(tmp[:len(n)])
}

// divExactSmallLimbs divides n by d (exact, d < 2^64/10^9) into tmp and trims.
func (ev *evaluator) divExactSmallLimbs(n, tmp []uint32, d uint64) []uint32 {
	if !ev.charge(uint64(len(n))) {
		return n
	}
	var r uint64
	for i := len(n) - 1; i >= 0; i-- {
		cur := r*evalLimbBase + uint64(n[i])
		tmp[i], r = uint32(cur/d), cur%d
	}
	return evalTrimLimbs(tmp[:len(n)])
}

// evalArena64 is a single metered []uint64 allocation for base-10^18 kernels.
type evalArena64 struct {
	free   []uint64
	ticket evaluationAllocation
	owned  bool
}

func (ev *evaluator) arena64(words uint64) evalArena64 {
	if !ev.ok() {
		return evalArena64{}
	}
	bytes, ok := arithmeticMul(words, 8)
	if !ok {
		if ev.meter.budget.MaxWork != 0 {
			ev.fail(ev.meter.unitRefusal())
		} else {
			ev.fail(evaluationStatus{code: ErrInsufficientStorage})
		}
		return evalArena64{}
	}
	ticket, s := ev.meter.admitObject(bytes)
	if s.code != 0 {
		ev.fail(s)
		return evalArena64{}
	}
	ev.objects++
	return evalArena64{free: make([]uint64, words), ticket: ticket, owned: true}
}

func (ev *evaluator) release64(a *evalArena64) {
	if a.owned {
		ev.meter.release(a.ticket)
		*a = evalArena64{}
	}
}

// valuationLadder divides out large powers of p ∈ {2, 5} from n in O(log v)
// subquadratic steps using base-10^18 core/limbs Sqr and DivModWithScratch.
// The returned quotient is written back into n's backing slice.
func (ev *evaluator) valuationLadder(n []uint32, p, limit uint64) ([]uint32, uint64) {
	m := (len(n) + 1) / 2
	if m < 4 {
		return n, 0
	}
	var s0, p0 uint64
	if p == 2 {
		s0, p0 = 59, uint64(1)<<59
	} else {
		s0, p0 = 25, 298_023_223_876_953_125 // 5^25 < 10^18
	}
	if limit < s0 {
		return n, 0
	}

	// Quick O(1) low-18-digit divisibility check before allocating the ladder.
	const pow5_18 = uint64(3_814_697_265_625)
	lo18 := uint64(n[0]) + uint64(n[1])*evalLimbBase
	if p == 2 && lo18&((1<<18)-1) != 0 || p == 5 && lo18%pow5_18 != 0 {
		return n, 0
	}

	divScratch := limbs.DivModScratch(m, max(1, m/2+1))
	sqrScratch := limbs.SqrScratch(max(1, m/2+1))
	workLen := max(divScratch, sqrScratch, 64)
	ladderCap := 2*m + 64
	totalWords := uint64(4*(m+2) + ladderCap + workLen)
	ar := ev.arena64(totalWords)
	if !ev.ok() {
		return n, 0
	}
	defer ev.release64(&ar)

	off := 0
	alloc := func(size int) []uint64 {
		s := ar.free[off : off+size : off+size]
		off += size
		return s
	}
	curBuf := alloc(m + 2)
	uBuf := alloc(m + 2)
	vBuf := alloc(m + 2)
	qBuf := alloc(m + 2)
	ladderBuf := alloc(ladderCap)
	work := alloc(workLen)

	cur := evalPack18(curBuf[:m], n)
	var levels [40][]uint64
	var exps [40]uint64
	ladderBuf[0] = p0
	levels[0] = ladderBuf[:1]
	exps[0] = s0
	nextOff := 1

	canDivLow := func(c []uint64) bool {
		if len(c) == 0 {
			return false
		}
		if p == 2 {
			return c[0]&((1<<18)-1) == 0
		}
		return c[0]%pow5_18 == 0
	}

	tryDiv := func(div []uint64) ([]uint64, bool) {
		un, vn := len(cur), len(div)
		if un < vn || !canDivLow(cur) {
			return nil, false
		}
		if !ev.chargeProduct(uint64(un-vn+1), uint64(vn), uint64(un+vn)) {
			return nil, false
		}
		copy(uBuf[:un], cur)
		uBuf[un] = 0
		copy(vBuf[:vn], div)
		quot, remZero := limbs.DivModWithScratch(uBuf[:un+1], un, vBuf[:vn], qBuf[:un-vn+1], work)
		if !remZero {
			return nil, false
		}
		return quot, true
	}

	var added uint64
	top := 0
	// Climb up: divide by p^(s0 * 2^j), squaring the divisor each step.
	for top < len(levels) && ev.ok() {
		if added+exps[top] > limit || len(levels[top]) > len(cur) {
			break
		}
		quot, ok := tryDiv(levels[top])
		if !ok {
			break
		}
		copy(curBuf, quot)
		cur = curBuf[:len(quot)]
		added += exps[top]

		// Square levels[top] for the next rung if it can still fit in cur and limit.
		curL := len(levels[top])
		if top+1 >= len(levels) || added+2*exps[top] > limit || 2*curL-1 > len(cur) || nextOff+2*curL > len(ladderBuf) {
			break
		}
		if !ev.chargeProduct(uint64(curL), uint64(curL), uint64(curL)) {
			break
		}
		dst := ladderBuf[nextOff : nextOff+2*curL]
		clear(dst)
		limbs.Sqr(dst, levels[top], work)
		trimmed := limbs.Trim(dst)
		levels[top+1] = trimmed
		nextOff += len(trimmed)
		exps[top+1] = 2 * exps[top]
		top++
	}

	// Walk down: greedily divide out remaining powers from top down to 0.
	for i := top; i >= 0 && ev.ok(); i-- {
		for added+exps[i] <= limit && len(levels[i]) <= len(cur) && ev.ok() {
			quot, ok := tryDiv(levels[i])
			if !ok {
				break
			}
			copy(curBuf, quot)
			cur = curBuf[:len(quot)]
			added += exps[i]
		}
		if !canDivLow(cur) {
			break
		}
	}

	if added == 0 {
		return n, 0
	}
	// Unpack base-10^18 cur back into n's base-10^9 backing slice.
	out := n[:cap(n)]
	k := 0
	for _, w := range cur {
		out[k] = uint32(w % evalLimbBase)
		hi := uint32(w / evalLimbBase)
		if k+1 < len(out) {
			out[k+1] = hi
			k += 2
		} else {
			k++
		}
	}
	return evalTrimLimbs(out[:k]), added
}

// powBase is |x| = C·2^A·5^B with gcd(C, 10) = 1, from an admitted copy.
type powBase struct {
	c    []uint32 // C, trimmed
	a, b int64
}

func (ev *evaluator) factorBase(ar *evalArena, x Decimal) powBase {
	v := coefficientViewOf(x)
	n9 := 2 * v.count
	buf, tmp := ev.take(ar, n9+1), ev.take(ar, n9+1)
	if !ev.ok() || !ev.charge(3*uint64(n9)) {
		return powBase{}
	}
	tz := countTrailingZeros(&v)
	used := evalUnpackView(buf, &v)
	evalShiftRightDigits(buf[:used], tz)
	c := evalTrimLimbs(buf[:used])
	var s2, s5 uint64
	switch last := c[0] % 10; {
	case last%2 == 0:
		c, s2 = ev.valuation(c, tmp, 2, math.MaxUint64)
	case last == 5:
		c, s5 = ev.valuation(c, tmp, 5, math.MaxUint64)
	}
	e := int64(x.exponent()) + int64(tz)
	return powBase{c: c, a: e + int64(s2), b: e + int64(s5)}
}

func (b *powBase) unit() bool { return len(b.c) == 1 && b.c[0] == 1 }

// log2Floor is a lower bound on log2 C in thousandths: C ≥ top·10^(9(n−1)).
func (b *powBase) log2Floor() uint64 {
	n := uint64(len(b.c))
	return uint64(bits.Len32(b.c[n-1])-1)*1000 + (n-1)*29_897
}

// powValue describes x^y for y = m/n reduced: rational iff n divides A, B
// and C's maximal perfect-power exponent, and a finite decimal iff also
// C = 1 or y > 0. Then x^y = S·10^h with S = R^m·2^e2·5^e5 free of
// trailing zeros and R = C^(1/n); the root itself is tested only once the
// value is known to be short.
type powValue struct {
	finite   bool
	overflow bool // m, A·y or B·y exceeds int64
	tenPower bool // C = 1 and A = B: x^y = 10^(A·y)
	tiny     bool // an overflowing smallest exponent is negative
	m, n     int64
	e2, e5   int64
	h        int64
}

func (ev *evaluator) powRational(b *powBase, y Decimal, e powExponent) powValue {
	var r powValue
	if !ev.ok() {
		return r
	}
	if b.unit() && b.a == 0 && b.b == 0 {
		// x = 1: S = 1 at exponent 0 for every y, whatever its denominator.
		r.finite, r.tenPower, r.n = true, true, 1
		return r
	}
	n := uint64(1)
	if !e.integer {
		if e.alpha > 62 || e.beta > 26 {
			return r // n > 2^62 divides neither A nor B, and x ≠ 1
		}
		n <<= e.alpha
		for range e.beta {
			if n *= 5; n > 1<<62 {
				return r
			}
		}
	}
	if b.a%int64(n) != 0 || b.b%int64(n) != 0 {
		return r
	}
	// C = c^k with k < log2 C < 3.33·digits(C) ≤ 30·limbs: n | k needs n below.
	if !b.unit() && (y.negative() || n > 30*uint64(len(b.c))) {
		return r // C > 1 with y < 0 keeps a prime other than 2 or 5
	}
	r.finite, r.n = true, int64(n)
	r.tenPower = b.unit() && b.a == b.b
	m, ok := ev.exponentNumerator(y, n)
	if !ev.ok() {
		return r
	}
	a, ok1 := mulInt64(b.a/int64(n), m)
	c, ok2 := mulInt64(b.b/int64(n), m)
	if !ok || !ok1 || !ok2 {
		r.overflow = true
		// The smaller of A·y and B·y is hugely negative when a nonzero
		// valuation has the opposite sign of y.
		r.tiny = b.a != 0 && (b.a < 0) != y.negative() || b.b != 0 && (b.b < 0) != y.negative()
		return r
	}
	r.m, r.h = m, min(a, c)
	r.e2, r.e5 = a-r.h, c-r.h
	if r.e2 < 0 || r.e5 < 0 || r.h < -(1<<61) || r.h > 1<<61 {
		r.overflow = true
		r.tiny = r.h < 0
	}
	return r
}

// exponentNumerator is m = y·n, an integer, when it fits int64.
// Inline exponents are computed entirely in registers with zero allocations.
func (ev *evaluator) exponentNumerator(y Decimal, n uint64) (int64, bool) {
	if y.slow == nil {
		return ev.exponentNumeratorInline(y, n)
	}
	v := coefficientViewOf(y)
	digits, _ := arithmeticDigits(&v)
	if int64(digits)+int64(y.exponent()) > 19 {
		return 0, false // |y| ≥ 10^19 > 2^63
	}
	L := 2*v.count + 2
	ar := ev.arena(uint64(3 * (L + 4)))
	defer ev.release(&ar)
	yb, pb := ev.take(&ar, L+4), ev.take(&ar, 2*(L+4))
	if !ev.ok() {
		return 0, false
	}
	var nb [3]uint32
	yn := ev.load(yb, &v, digits, int64(y.exponent()), false, L, false)
	prod := ev.mul(pb, yn, evalSmall(nb[:], n, false), L+3, false)
	if !ev.charge(uint64(len(prod.m))) {
		return 0, false
	}
	u, ok := evalUint(evalStripZeros(prod))
	if !ok || u > math.MaxInt64 {
		return 0, false
	}
	if y.negative() {
		return -int64(u), true
	}
	return int64(u), true
}

// exponentNumeratorInline computes m = y·n in registers for inline y.
func (ev *evaluator) exponentNumeratorInline(y Decimal, n uint64) (int64, bool) {
	if !ev.charge(3) {
		return 0, false
	}
	if y.isZero() {
		return 0, true
	}
	ey := int64(y.exponent())
	digits := inlineDigits(y.words)
	if int64(digits)+ey > 19 {
		return 0, false // |y| ≥ 10^19 > 2^63
	}
	if ey >= 0 {
		// digits + ey <= 19 implies y.words.hi == 0 and ey <= 18.
		hi, lo := bits.Mul64(y.words.lo, pow10Words[uint64(ey)&31])
		if hi != 0 {
			return 0, false
		}
		if n != 1 {
			hi, lo = bits.Mul64(lo, n)
			if hi != 0 {
				return 0, false
			}
		}
		if lo > math.MaxInt64 {
			return 0, false
		}
		if y.negative() {
			return -int64(lo), true
		}
		return int64(lo), true
	}
	// ey < 0: m = (y.words * n) / 10^(-ey), guaranteed exact integer.
	// Since y.words < 2^128 and n <= 2^62, the product fits in 3 uint64 words (< 2^190 < 10^58).
	k := uint64(-ey)
	if k > 57 {
		return 0, false
	}
	p1, p0 := bits.Mul64(y.words.lo, n)
	p2, t := bits.Mul64(y.words.hi, n)
	var carry uint64
	p1, carry = bits.Add64(p1, t, 0)
	p2 += carry

	for k > 0 {
		step := int(min(k, 19))
		if p2 == 0 {
			q, rem := divPow10Wide(uint128{lo: p0, hi: p1}, step)
			if rem != 0 {
				return 0, false
			}
			p1, p0 = q.hi, q.lo
		} else {
			d := pow10Words[step&31]
			var rem uint64
			p2, rem = bits.Div64(0, p2, d)
			p1, rem = bits.Div64(rem, p1, d)
			p0, rem = bits.Div64(rem, p0, d)
			if rem != 0 {
				return 0, false
			}
		}
		k -= uint64(step)
	}
	if p2 != 0 || p1 != 0 || p0 > math.MaxInt64 {
		return 0, false
	}
	if y.negative() {
		return -int64(p0), true
	}
	return int64(p0), true
}

// evalStripZeros drops zero low limbs.
func evalStripZeros(x evalNum) evalNum {
	for len(x.m) > 0 && x.m[0] == 0 {
		x.m = x.m[1:]
		x.e++
	}
	return x
}

func mulInt64(a, b int64) (int64, bool) {
	hi, lo := bits.Mul64(uint64(max(a, -a)), uint64(max(b, -b)))
	if a == math.MinInt64 || b == math.MinInt64 || hi != 0 || lo > math.MaxInt64 {
		return 0, false
	}
	if (a < 0) != (b < 0) {
		return -int64(lo), true
	}
	return int64(lo), true
}

// longer reports that S certainly has more than limit digits, from
// log10 S ≥ y·log10 C + e2·log10 2 + e5·log10 5 with log10 C bounded by C's
// bit length, log10 2 > 0.30102 and log10 5 > 0.69897.
func (r *powValue) longer(b *powBase, limit uint64) bool {
	// Units of 10^−8. An overflowing sum proves only log10 S ≥ 2^64·10^−8.
	const saturated = math.MaxUint64 / 100_000_000
	var sum uint64
	if !b.unit() {
		hi, lo := bits.Mul64(uint64(r.m), b.log2Floor()*30_102)
		if hi >= uint64(r.n) {
			return limit <= saturated
		}
		sum, _ = bits.Div64(hi, lo, uint64(r.n))
	}
	for _, t := range [2][2]uint64{{uint64(r.e2), 30_102_000}, {uint64(r.e5), 69_897_000}} {
		hi, lo := bits.Mul64(t[0], t[1])
		var c uint64
		sum, c = bits.Add64(sum, lo, 0)
		if hi != 0 || c != 0 {
			return limit <= saturated
		}
	}
	// digits(S) = ⌊log10 S⌋+1 exceeds limit once log10 S ≥ limit.
	hi, threshold := bits.Mul64(limit, 100_000_000)
	return hi == 0 && sum >= threshold
}

// powExact computes S = R^m·2^e2·5^e5 exactly and publishes S·10^h at its
// cohort: toward the ideal exponent of an integral cohort, or padded down
// to MaxInt32 when the shortest exponent exceeds it.
func (ev *evaluator) powExact(root []uint32, r powValue, neg bool, ideal int64, cohort bool, ctx *Context, op string) (Decimal, Conditions, error) {
	pad := powPad(r.h, ideal, cohort)
	room := pad
	if ctx.precision != 0 {
		room = min(pad, uint64(ctx.precision)) // at most p zeros can return
	}
	ar, s := ev.intProduct(root, uint64(r.m), uint64(r.e2), uint64(r.e5), room)
	defer ev.release(&ar)
	if !ev.ok() {
		return ev.failure(op)
	}
	if ctx.precision != 0 {
		// Restore only the zeros that fit the precision; a noninteger
		// cohort above MaxInt32 either fits entirely or rounds.
		p, d := uint64(ctx.precision), evalLimbsDigits(s)
		room := p - min(p, d)
		if cohort {
			pad = min(pad, room)
		} else if pad > room {
			pad = 0
		}
	}
	h := r.h
	if pad > 0 {
		s = ev.shiftLeftDigits(s, pad)
		h -= int64(pad)
	}
	if !cohort {
		ideal = h // the shortest representable exponent, after any padding
	}
	if !ev.ok() {
		return ev.failure(op)
	}
	return ev.finishExact(s, h, ideal, neg, ctx, op)
}

// powPad is the number of cohort zeros an exact S·10^h gains: toward the
// ideal exponent of an integral cohort, or down to MaxInt32.
func powPad(h, ideal int64, cohort bool) uint64 {
	switch {
	case cohort && ideal < h:
		return uint64(h - ideal)
	case h > math.MaxInt32:
		return uint64(h - math.MaxInt32)
	}
	return 0
}

// shiftLeftDigits multiplies the limbs s, whose buffer has room for the
// shift and a spare limb, by 10^k in place.
func (ev *evaluator) shiftLeftDigits(s []uint32, k uint64) []uint32 {
	whole, part := int(k/9), k%9
	n := len(s) + whole + 1
	if n+1 > cap(s) || !ev.charge(uint64(n)) {
		ev.broken()
		return s
	}
	full := s[:n+1]
	clear(full[len(s):])
	f := uint64(evalPowers[part])
	// From the top down every source limb is read before its slot is
	// rewritten; a shifted limb's high and low parts occupy disjoint digits.
	for i, v := range slices.Backward(s) {
		v := uint64(v) * f
		full[i+whole+1] += uint32(v / evalLimbBase)
		full[i+whole] = uint32(v % evalLimbBase)
	}
	clear(full[:whole])
	return evalTrimLimbs(full[:n])
}

// intProduct returns S = root^m·2^e2·5^e5 in an admitted arena whose final
// buffer also holds pad more digits and a carry limb.
func (ev *evaluator) intProduct(root []uint32, m, e2, e5, pad uint64) (evalArena, []uint32) {
	// Digits: m·digits(root) + e2·log10 2 + e5·log10 5 + 2, checked.
	var tally tariff.Tally
	rootDigits := evalLimbsDigits(root)
	d := tally.Add(tally.Mul(m, rootDigits), e2/3+1, tally.Mul(e5, 7)/10+1, 2)
	padded := tally.Add2(d, pad)
	if tally.Overflow || padded > 1<<50 {
		ev.fail(evaluationStatus{code: ErrInsufficientStorage})
		return evalArena{}, nil
	}
	// Products need twice S's limbs; only the output also holds the pad.
	limbsCount, outLimbs := int(d/9)+3, int(padded/9)+3
	ar := ev.arena(uint64(6*limbsCount + 2*outLimbs + 16))
	x, y, t, out := ev.take(&ar, 2*limbsCount+2), ev.take(&ar, 2*limbsCount+2), ev.take(&ar, 2*limbsCount+2), ev.take(&ar, 2*outLimbs+2)
	if !ev.ok() {
		return ar, nil
	}
	var one [3]uint32
	acc := evalOne(out)
	if m > 0 && !(len(root) == 1 && root[0] == 1) {
		acc = ev.intPower(x, y, evalNum{m: root}, m, evalExact)
		acc = ev.round(out, acc, evalExact, false)
	}
	for _, f := range [2][2]uint64{{2, e2}, {5, e5}} {
		if f[1] == 0 {
			continue
		}
		fp := ev.intPower(x, y, evalSmall(one[:], f[0], false), f[1], evalExact)
		acc = ev.round(out, ev.mul(t, acc, fp, evalExact, false), evalExact, false)
	}
	if !ev.ok() {
		return ar, nil
	}
	// acc is an integer; its limbs from exponent 0 up, zero filled.
	res := out[:acc.top()]
	if acc.e > 0 {
		copy(res[acc.e:], acc.m)
		clear(res[:acc.e])
	}
	return ar, res
}

// intPower is b^k exactly by left-to-right binary powering between the
// two buffers.
func (ev *evaluator) intPower(x, y []uint32, b evalNum, k uint64, L int) evalNum {
	acc := ev.round(x, b, L, false)
	for i := bits.Len64(k) - 2; i >= 0 && ev.ok(); i-- {
		sq := ev.mul(y, acc, acc, L, false)
		acc = ev.round(x, sq, L, false)
		if k>>uint(i)&1 == 1 {
			acc = ev.round(x, ev.mul(y, acc, b, L, false), L, false)
		}
	}
	return acc
}

// Modular power-residue bitmasks for O(1) / linear prefiltering before intRoot.
// Every constant is verified exhaustively in pow_decimal_test.go.
const (
	// Squares mod m: bit r is set iff r ≡ x^2 (mod m) for some integer x.
	sqMask64 uint64 = 1<<0 | 1<<1 | 1<<4 | 1<<9 | 1<<16 | 1<<17 | 1<<25 | 1<<33 | 1<<36 | 1<<41 | 1<<49 | 1<<57
	sqMask5  uint64 = 1<<0 | 1<<1 | 1<<4
	sqMask9  uint64 = 1<<0 | 1<<1 | 1<<4 | 1<<7
	sqMask7  uint64 = 1<<0 | 1<<1 | 1<<2 | 1<<4
	sqMask11 uint64 = 1<<0 | 1<<1 | 1<<3 | 1<<4 | 1<<5 | 1<<9
	sqMask13 uint64 = 1<<0 | 1<<1 | 1<<3 | 1<<4 | 1<<9 | 1<<10 | 1<<12
	sqMask19 uint64 = 1<<0 | 1<<1 | 1<<4 | 1<<5 | 1<<6 | 1<<7 | 1<<9 | 1<<11 | 1<<16 | 1<<17
	sqMask37 uint64 = 1<<0 | 1<<1 | 1<<3 | 1<<4 | 1<<7 | 1<<9 | 1<<10 | 1<<11 | 1<<12 | 1<<16 | 1<<21 | 1<<25 | 1<<26 | 1<<27 | 1<<28 | 1<<30 | 1<<33 | 1<<34 | 1<<36

	// Fifth powers mod m: bit r is set iff r ≡ x^5 (mod m) for some integer x.
	fifthMask25 uint64 = 1<<0 | 1<<1 | 1<<7 | 1<<18 | 1<<24
	fifthMask11 uint64 = 1<<0 | 1<<1 | 1<<10
	fifthMask31 uint64 = 1<<0 | 1<<1 | 1<<5 | 1<<6 | 1<<25 | 1<<26 | 1<<30
	fifthMask41 uint64 = 1<<0 | 1<<1 | 1<<3 | 1<<9 | 1<<14 | 1<<27 | 1<<32 | 1<<38 | 1<<40
	fifthMask61 uint64 = 1<<0 | 1<<1 | 1<<11 | 1<<13 | 1<<14 | 1<<21 | 1<<29 | 1<<32 | 1<<40 | 1<<47 | 1<<48 | 1<<50 | 1<<60

	// 10^9 - 1 = 81 * 37 * 333667  => 10^9 ≡ +1 (mod 9*37 = 333).
	// 10^9 + 1 = 7 * 11 * 13 * 19 * 52579 => 10^9 ≡ -1 (mod 7*11*13*19 = 19019).
	sqModSum  uint64 = 9 * 37
	sqModDiff uint64 = 7 * 11 * 13 * 19
	// Composite modulus for fifth-power primes with gcd(5, p-1) = 5.
	fifthModProd uint64 = 31 * 41 * 61
	fifthBaseMod uint64 = evalLimbBase % fifthModProd
)

// maybePowerResidue rejects non-k-th-powers (k ∈ {2, 5}) using modular
// power-residue filters without heap allocation. Returns false when c is
// provably not a perfect k-th power.
func (ev *evaluator) maybePowerResidue(c []uint32, k uint64) bool {
	if len(c) == 0 {
		return true
	}
	lo := uint64(c[0])
	if k == 2 {
		// O(1) checks: 10^9 = 512 * 5^9, so c mod 64 == c[0] mod 64 and c mod 5 == c[0] mod 5.
		if (sqMask64>>(lo&63))&1 == 0 || (sqMask5>>(lo%5))&1 == 0 {
			return false
		}
		if !ev.charge(uint64(len(c))) {
			return false
		}
		var even, odd uint64
		for i := 0; i < len(c); i += 2 {
			even += uint64(c[i])
			if i+1 < len(c) {
				odd += uint64(c[i+1])
			}
			// Keep accumulators far below uint64 overflow on giant slices.
			if i&0x3fff == 0x3ffe {
				even %= sqModSum * sqModDiff
				odd %= sqModSum * sqModDiff
			}
		}
		sum := (even + odd) % sqModSum
		if (sqMask9>>(sum%9))&1 == 0 || (sqMask37>>(sum%37))&1 == 0 {
			return false
		}
		diff := (even%sqModDiff + sqModDiff - odd%sqModDiff) % sqModDiff
		if (sqMask7>>(diff%7))&1 == 0 ||
			(sqMask11>>(diff%11))&1 == 0 ||
			(sqMask13>>(diff%13))&1 == 0 ||
			(sqMask19>>(diff%19))&1 == 0 {
			return false
		}
		return true
	}

	if k == 5 {
		// O(1) check: 10^9 ≡ 0 (mod 25), so c mod 25 == c[0] mod 25.
		if (fifthMask25>>(lo%25))&1 == 0 {
			return false
		}
		if !ev.charge(uint64(len(c))) {
			return false
		}
		// Mod 11 via alternating limb sum (10^9 ≡ -1 mod 11).
		var even, odd uint64
		for i := 0; i < len(c); i += 2 {
			even += uint64(c[i])
			if i+1 < len(c) {
				odd += uint64(c[i+1])
			}
		}
		diff11 := (even%11 + 11 - odd%11) % 11
		if (fifthMask11>>diff11)&1 == 0 {
			return false
		}
		// Mod 31 * 41 * 61 via Horner evaluation.
		if !ev.charge(uint64(len(c))) {
			return false
		}
		var rem uint64
		for i := len(c) - 1; i >= 0; i-- {
			rem = (rem*fifthBaseMod + uint64(c[i])) % fifthModProd
		}
		if (fifthMask31>>(rem%31))&1 == 0 ||
			(fifthMask41>>(rem%41))&1 == 0 ||
			(fifthMask61>>(rem%61))&1 == 0 {
			return false
		}
		return true
	}
	return true
}

// intRootPower returns C^(1/n) for n = 2^α·5^β by successive exact square
// and fifth roots, and false once a root is not exact.
func (ev *evaluator) intRootPower(c []uint32, n uint64) ([]uint32, bool) {
	if n > 1 && len(c) > 0 {
		// O(1) higher 2-adic prefilter for odd C: an odd 2^j-th power satisfies
		// C ≡ 1 (mod 2^(j+2)), up to 2^9 = 512 | 10^9.
		if c[0]&1 == 1 && n%2 == 0 {
			j := min(uint(bits.TrailingZeros64(n)), 7)
			mask := uint32((1 << (j + 2)) - 1)
			if c[0]&mask != 1 {
				return nil, false
			}
		}
		// If 10 | n, check fifth-power residues up front before taking square roots.
		if n%2 == 0 && n%5 == 0 {
			if !ev.maybePowerResidue(c, 5) {
				return nil, false
			}
		}
	}
	for n > 1 && ev.ok() {
		k := uint64(2)
		if n%2 != 0 {
			k = 5
		}
		root, exact := ev.intRoot(c, k)
		if !exact {
			return nil, false
		}
		c, n = root, n/k
	}
	return c, ev.ok()
}

// intRoot is ⌊N^(1/k)⌋ for k ∈ {2, 5} and whether it is exact, using a modular
// power-residue prefilter, inline word fast paths for small inputs, and an
// integer Newton iteration seeded from math.Pow to ~45+ bits on step 0.
func (ev *evaluator) intRoot(c []uint32, k uint64) ([]uint32, bool) {
	if !ev.maybePowerResidue(c, k) {
		return nil, false
	}
	// Register fast paths for small c (zero arena allocation).
	if k == 2 && len(c) <= 4 {
		return ev.intRootSqSmall(c)
	}
	if k == 5 && len(c) <= 2 {
		return ev.intRoot5Small(c)
	}

	N := evalNum{m: c}
	size := 3*len(c) + 16
	ar := ev.arena(uint64(8 * size))
	// The root outlives this arena only through its caller's copy below.
	xb, yb, pb, qb, sb, tb, rb := ev.take(&ar, size), ev.take(&ar, size), ev.take(&ar, size), ev.take(&ar, size), ev.take(&ar, 2*size), ev.take(&ar, size), ev.take(&ar, size)
	if !ev.ok() {
		ev.release(&ar)
		return nil, false
	}
	var kb [3]uint32
	x := ev.intRootSeed(xb, c, k)
	for ev.ok() {
		if !ev.charge(1) {
			break
		}
		var xp evalNum
		if k == 2 {
			xp = x
		} else {
			// k == 5: compute x^4 = (x^2)^2 in two squarings instead of three multiplies.
			x2 := ev.round(rb, ev.mul(tb, x, x, evalExact, false), evalExact, false)
			xp = ev.round(pb, ev.mul(tb, x2, x2, evalExact, false), evalExact, false)
		}
		q := evalFloor(ev.div(qb, sb, N, xp, int(N.top()-xp.top())+3, false))
		var t evalNum
		if k == 2 {
			t = ev.add(yb, x, q, evalExact, false)
		} else {
			t = ev.mul(tb, x, evalSmall(kb[:], k-1, false), evalExact, false)
			t = ev.add(yb, t, q, evalExact, false)
		}
		y := evalFloor(ev.divSmall(tb, t, k, int(t.top())+2, false))
		if !ev.charge(uint64(len(x.m) + len(y.m))) {
			break
		}
		if cmpMag(y, x) >= 0 {
			break
		}
		x = ev.round(xb, y, evalExact, false)
	}
	var xp evalNum
	if k == 2 {
		xp = ev.round(pb, ev.mul(tb, x, x, evalExact, false), evalExact, false)
	} else {
		x2 := ev.round(rb, ev.mul(tb, x, x, evalExact, false), evalExact, false)
		x4 := ev.round(pb, ev.mul(tb, x2, x2, evalExact, false), evalExact, false)
		xp = ev.round(pb, ev.mul(tb, x4, x, evalExact, false), evalExact, false)
	}
	// The comparison, clear and copy-back each visit at most cap(c) limbs.
	perfect := ev.charge(3*uint64(cap(c))+uint64(len(xp.m))) && cmpMag(xp, N) == 0
	if !perfect {
		ev.release(&ar)
		return nil, false
	}
	// Copy the root back into c's own buffer, which it never outgrows.
	out := c[:cap(c)]
	clear(out)
	for i := range x.m {
		out[int(x.e)+i] = x.m[i]
	}
	ev.release(&ar)
	return evalTrimLimbs(out[:x.top()]), true
}

// intRootSeed computes an upper-bound seed x0 >= floor(N^(1/k)) accurate to
// ~45+ bits using math.Sqrt (k=2) or math.Pow(val, 1/k) on the top 3 limbs.
func (ev *evaluator) intRootSeed(xb, c []uint32, k uint64) evalNum {
	tn := len(c)
	m := min(tn, 3)
	var f float64
	for i := tn - 1; i >= tn-m; i-- {
		f = f*float64(evalLimbBase) + float64(c[i])
	}
	// N < (f*(1+4e-15) + 1) * 10^(9*(tn-m)).
	e := uint64(9 * (tn - m))
	q := e / k
	r := e % k
	val := (f*(1+4e-15) + 1) * float64(evalPowers[r])
	var g float64
	if k == 2 {
		g = math.Sqrt(val)
	} else {
		g = math.Pow(val, 1.0/float64(k))
	}
	// Shift decimal digits from 10^q into g to fill ~15 decimal digits (~50 bits).
	for q > 0 && g < 1e14 {
		g *= 10
		q--
	}
	seed := uint64(math.Ceil(g*(1+1e-13))) + 1
	limbExp := int64(q / 9)
	part := q % 9
	var sb, pb [3]uint32
	if part == 0 {
		x := ev.round(xb, evalSmall(sb[:], seed, false), evalExact, false)
		x.e += limbExp
		return ev.checked(x)
	}
	x := ev.mul(xb, evalSmall(sb[:], seed, false), evalSmall(pb[:], uint64(evalPowers[part]), false), evalExact, false)
	x.e += limbExp
	return ev.checked(x)
}

// intRootSqSmall checks exact square root of a <=4-limb (< 10^36 < 2^128) integer in registers.
func (ev *evaluator) intRootSqSmall(c []uint32) ([]uint32, bool) {
	if !ev.charge(uint64(len(c)) + 4) {
		return nil, false
	}
	var w uint128
	for i := len(c) - 1; i >= 0; i-- {
		hi, lo := bits.Mul64(w.lo, evalLimbBase)
		w.hi = w.hi*evalLimbBase + hi
		var carry uint64
		w.lo, carry = bits.Add64(lo, uint64(c[i]), 0)
		w.hi += carry
	}
	r := sqrtWords(w)
	hi, lo := bits.Mul64(r, r)
	if hi != w.hi || lo != w.lo {
		return nil, false
	}
	return writeUint64ToEvalLimbs(c, r), true
}

// intRoot5Small checks exact fifth root of a <=2-limb (< 10^18) integer in registers.
func (ev *evaluator) intRoot5Small(c []uint32) ([]uint32, bool) {
	if !ev.charge(uint64(len(c)) + 4) {
		return nil, false
	}
	val := uint64(c[0])
	if len(c) == 2 {
		val += uint64(c[1]) * evalLimbBase
	}
	// val < 10^18 => val^(1/5) < 3982, so r^5 fits uint64 with huge margin.
	r := uint64(math.Pow(float64(val), 0.2))
	pow5 := func(x uint64) uint64 {
		x2 := x * x
		return x2 * x2 * x
	}
	for r > 0 && pow5(r) > val {
		r--
	}
	for pow5(r+1) <= val {
		r++
	}
	if pow5(r) != val {
		return nil, false
	}
	return writeUint64ToEvalLimbs(c, r), true
}

func writeUint64ToEvalLimbs(c []uint32, r uint64) []uint32 {
	out := c[:cap(c)]
	clear(out)
	n := 0
	for ; r != 0; n++ {
		out[n] = uint32(r % evalLimbBase)
		r /= evalLimbBase
	}
	return evalTrimLimbs(out[:n])
}

// evalFloor truncates a nonnegative endpoint to an integer.
func evalFloor(x evalNum) evalNum {
	if x.e >= 0 {
		return x
	}
	if int64(len(x.m)) <= -x.e {
		return evalNum{}
	}
	x.m = x.m[-x.e:]
	x.e = 0
	return x
}
