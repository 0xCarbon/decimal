// SPDX-License-Identifier: Apache-2.0

package decimal

import "github.com/0xCarbon/decimal/core/ball"

const (
	sinRemedy   = "non-terminating sine: supply a finite-precision context (Context.Sin)"
	cosRemedy   = "non-terminating cosine: supply a finite-precision context (Context.Cos)"
	tanRemedy   = "non-terminating tangent: supply a finite-precision context (Context.Tan)"
	asinRemedy  = "non-terminating arcsine: supply a finite-precision context (Context.Asin)"
	acosRemedy  = "non-terminating arccosine: supply a finite-precision context (Context.Acos)"
	atanRemedy  = "non-terminating arctangent: supply a finite-precision context (Context.Atan)"
	atan2Remedy = "non-terminating arctangent: supply a finite-precision context (Context.Atan2)"
)

// Sin rounds sin d (d in radians) once to c's precision in c's mode, with
// guards and traps; Sin(0) is exact 0E0 and every other finite d is inexact.
func (c Context) Sin(d Decimal) (Decimal, Conditions, error) {
	return d.sin(c, nil, "Context.Sin")
}

// Cos rounds cos d (d in radians) once to c's precision in c's mode, with
// guards and traps; Cos(0) is exact 1E0 and every other finite d is inexact.
func (c Context) Cos(d Decimal) (Decimal, Conditions, error) {
	return d.cos(c, nil, "Context.Cos")
}

// Tan rounds tan d (d in radians) once to c's precision in c's mode, with
// guards and traps; Tan(0) is exact 0E0 and every other finite d is inexact.
func (c Context) Tan(d Decimal) (Decimal, Conditions, error) {
	return d.tan(c, nil, "Context.Tan")
}

// Asin rounds arcsin d in [−π/2, π/2] once to c's precision in c's mode, with
// guards and traps; Asin(0) is exact 0E0 and |d| > 1 returns
// ErrInvalidOperation.
func (c Context) Asin(d Decimal) (Decimal, Conditions, error) {
	return d.asin(c, nil, "Context.Asin")
}

// Acos rounds arccos d in [0, π] once to c's precision in c's mode, with
// guards and traps; Acos(1) is exact 0E0 and |d| > 1 returns
// ErrInvalidOperation.
func (c Context) Acos(d Decimal) (Decimal, Conditions, error) {
	return d.acos(c, nil, "Context.Acos")
}

// Atan rounds arctan d in (−π/2, π/2) once to c's precision in c's mode, with
// guards and traps; Atan(0) is exact 0E0 and every other finite d is inexact.
func (c Context) Atan(d Decimal) (Decimal, Conditions, error) {
	return d.atan(c, nil, "Context.Atan")
}

// Atan2 rounds atan2(y, x) in (−π, π] once to c's precision in c's mode, with
// guards and traps (y first, matching math.Atan2(y, x)). Atan2(0, x > 0) is
// exact 0E0; (0, 0) returns ErrInvalidOperation.
func (c Context) Atan2(y, x Decimal) (Decimal, Conditions, error) {
	return y.atan2(x, c, nil, "Context.Atan2")
}

func (d Decimal) sin(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if d.isZero() {
		return ballFinishExactZero(ctx.Budget(), op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, sinRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	adj := decimalAdjusted(d)
	if canUseTinyOddShortcut(d, adj, ctx.precision) {
		return ballFinishTinyOdd(d, false, ctx, ctx.Budget(), op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Sin()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Sin()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	budget := ctx.Budget()
	extraBits := ballTrigExtraBits(adj)
	if extraBits > 0 {
		m := newEvaluationMeter(budget)
		if err := ballAdmitExtraBits(&m, extraBits, op); err != nil {
			return Decimal{}, 0, err
		}
	}
	return ballCertify(ws, ctx, budget, op, 0, d.negative(), func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		inPrec := precBits + int(extraBits) + 64
		x := decimalToBall(w, d, inPrec)
		return ball.Sin(w, x, precBits), ballRangeOK
	})
}

func (d Decimal) cos(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if d.isZero() {
		return ballFinishExactOne(ctx, ctx.Budget(), op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, cosRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	adj := decimalAdjusted(d)
	if ball.IsTinyEven(adj, ctx.precision) {
		return ballFinishNearOne(false, false, ctx, ctx.Budget(), op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Cos()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Cos()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	budget := ctx.Budget()
	extraBits := ballTrigExtraBits(adj)
	if extraBits > 0 {
		m := newEvaluationMeter(budget)
		if err := ballAdmitExtraBits(&m, extraBits, op); err != nil {
			return Decimal{}, 0, err
		}
	}
	return ballCertify(ws, ctx, budget, op, 0, false, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		inPrec := precBits + int(extraBits) + 64
		x := decimalToBall(w, d, inPrec)
		return ball.Cos(w, x, precBits), ballRangeOK
	})
}

func (d Decimal) tan(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if d.isZero() {
		return ballFinishExactZero(ctx.Budget(), op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, tanRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	adj := decimalAdjusted(d)
	if canUseTinyOddShortcut(d, adj, ctx.precision) {
		return ballFinishTinyOdd(d, true, ctx, ctx.Budget(), op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Tan()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Tan()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	budget := ctx.Budget()
	extraBits := ballTrigExtraBits(adj)
	if extraBits > 0 {
		m := newEvaluationMeter(budget)
		if err := ballAdmitExtraBits(&m, extraBits, op); err != nil {
			return Decimal{}, 0, err
		}
	}
	return ballCertify(ws, ctx, budget, op, 0, d.negative(), func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		inPrec := precBits + int(extraBits) + 64
		x := decimalToBall(w, d, inPrec)
		return ball.Tan(w, x, precBits), ballRangeOK
	})
}

func (d Decimal) asin(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	budget := ctx.Budget()
	meter := newEvaluationMeter(budget)
	c, status := compareMagOne(d, &meter)
	if status.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, status)
	}
	if c > 0 {
		return contextFailure(op, ErrInvalidOperation)
	}
	if d.isZero() {
		return ballFinishExactZero(budget, op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, asinRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	if c == 0 {
		return ballPiHalf(d.negative(), ctx, ws, budget, op)
	}
	adj := decimalAdjusted(d)
	if canUseTinyOddShortcut(d, adj, ctx.precision) {
		return ballFinishTinyOdd(d, true, ctx, budget, op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Asin()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Asin()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	// Avoid cancellation when |d| is very close to 1: asin(|d|) = pi/2 - 2*atan(sqrt(delta/(2-delta))).
	if delta, nearOne, st := nearOneDelta(d.Abs(), &meter); st.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, st)
	} else if nearOne {
		// delta = |d| - 1 < 0, so oneMinus = -delta > 0.
		oneMinus := delta.Neg()
		neg := d.negative()
		return ballCertify(ws, ctx, budget, op, 0, neg, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
			workP := precBits + 64
			om := decimalToBall(w, oneMinus, workP)
			two := ball.FromUint64(w, 2, false)
			op := ball.Sub(w, two, om, workP)
			arg := ball.Sqrt(w, ball.Div(w, om, op, workP), workP)
			res := ball.Sub(w, ball.PiHalf(w, workP), ball.Atan(w, arg, workP).ScalePow2(1), precBits)
			res.Negative = neg
			return res, ballRangeOK
		})
	}
	return ballCertify(ws, ctx, budget, op, 0, d.negative(), func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		x := decimalToBall(w, d, precBits+64)
		return ball.Asin(w, x, precBits), ballRangeOK
	})
}

func (d Decimal) acos(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	budget := ctx.Budget()
	meter := newEvaluationMeter(budget)
	c, status := compareMagOne(d, &meter)
	if status.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, status)
	}
	if c > 0 {
		return contextFailure(op, ErrInvalidOperation)
	}
	if c == 0 && !d.negative() {
		return ballFinishExactZero(budget, op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, acosRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	if d.isZero() {
		return ballPiHalf(false, ctx, ws, budget, op)
	}
	if c == 0 && d.negative() {
		return ballPi(false, ctx, ws, budget, op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Acos()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Acos()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	// Avoid cancellation when |d| is very close to 1: acos(|d|) = 2*atan(sqrt((1-|d|)/(1+|d|))).
	if delta, nearOne, st := nearOneDelta(d.Abs(), &meter); st.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, st)
	} else if nearOne {
		oneMinus := delta.Neg()
		neg := d.negative()
		return ballCertify(ws, ctx, budget, op, 0, false, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
			workP := precBits + 64
			om := decimalToBall(w, oneMinus, workP)
			two := ball.FromUint64(w, 2, false)
			op := ball.Sub(w, two, om, workP)
			arg := ball.Sqrt(w, ball.Div(w, om, op, workP), workP)
			posAcos := ball.Atan(w, arg, workP).ScalePow2(1)
			if neg {
				return ball.Sub(w, ball.Pi(w, workP), posAcos, precBits), ballRangeOK
			}
			return ball.Round(w, posAcos, precBits), ballRangeOK
		})
	}
	return ballCertify(ws, ctx, budget, op, 0, false, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		x := decimalToBall(w, d, precBits+64)
		return ball.Acos(w, x, precBits), ballRangeOK
	})
}

func (d Decimal) atan(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if d.isZero() {
		return ballFinishExactZero(ctx.Budget(), op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, atanRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	adj := decimalAdjusted(d)
	if canUseTinyOddShortcut(d, adj, ctx.precision) {
		return ballFinishTinyOdd(d, false, ctx, ctx.Budget(), op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Atan()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Atan()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	return ballCertify(ws, ctx, ctx.Budget(), op, 0, d.negative(), func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		x := decimalToBall(w, d, precBits+64)
		return ball.Atan(w, x, precBits), ballRangeOK
	})
}

func (y Decimal) atan2(x Decimal, ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if y.isZero() && x.isZero() {
		return contextFailure(op, ErrInvalidOperation)
	}
	budget := ctx.Budget()
	if y.isZero() && !x.negative() {
		return ballFinishExactZero(budget, op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, atan2Remedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	if y.isZero() {
		// Negative x-axis: +pi.
		return ballPi(false, ctx, ws, budget, op)
	}
	if x.isZero() {
		// Vertical axis: ±pi/2.
		return ballPiHalf(y.negative(), ctx, ws, budget, op)
	}

	// Tier-1 zero-alloc fast path for inline operands at p <= 34.
	if y.slow == nil && x.slow == nil {
		// Cancel common exponent so large matched exponents stay near 1.
		ye, xe := int64(y.exponent()), int64(x.exponent())
		diff := ye - xe
		var yExp, xExp int32
		if diff >= -1000000000 && diff <= 1000000000 {
			yExp = int32(diff)
			xExp = 0
		} else {
			yExp = y.exponent()
			xExp = x.exponent()
		}
		p := ctx.precision
		if p <= 16 {
			by := ball.FromDecimalInline128(y.words.lo, y.words.hi, yExp, y.negative())
			bx := ball.FromDecimalInline128(x.words.lo, x.words.hi, xExp, x.negative())
			b := ball.Atan2_128(by, bx)
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			by := ball.FromDecimalInline256(y.words.lo, y.words.hi, yExp, y.negative())
			bx := ball.FromDecimalInline256(x.words.lo, x.words.hi, xExp, x.negative())
			b := ball.Atan2_256(by, bx)
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}

	// Shift both operands by -adjX so x has magnitude in [1, 10) and y/x is exact.
	shift := -decimalAdjusted(x)
	return ballCertify(ws, ctx, budget, op, 0, y.negative(), func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		by := decimalToBallShifted(w, y, shift, precBits+64)
		bx := decimalToBallShifted(w, x, shift, precBits+64)
		return ball.Atan2(w, by, bx, precBits), ballRangeOK
	})
}

// ballPiHalf evaluates ±pi/2 via Tier-1 (0 allocs for p <= 34) or Tier-2.
func ballPiHalf(neg bool, ctx Context, ws *ball.Workspace, budget Budget, op string) (Decimal, Conditions, error) {
	p := ctx.precision
	if p <= 16 {
		b := ball.PiHalf128()
		b.Neg = neg
		if lo, hi, e10, n, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
			if res, cond, err, done := ballFinishInline(lo, hi, e10, n, dir, 32, ctx, op); done {
				return res, cond, err
			}
		}
	} else if p <= 34 {
		b := ball.PiHalf256()
		b.Neg = neg
		if lo, hi, e10, n, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
			if res, cond, err, done := ballFinishInline(lo, hi, e10, n, dir, 64, ctx, op); done {
				return res, cond, err
			}
		}
	}
	return ballCertify(ws, ctx, budget, op, 0, neg, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		b := ball.PiHalf(w, precBits)
		b.Negative = neg
		return b, ballRangeOK
	})
}

// ballPi evaluates ±pi via Tier-1 (0 allocs for p <= 34) or Tier-2.
func ballPi(neg bool, ctx Context, ws *ball.Workspace, budget Budget, op string) (Decimal, Conditions, error) {
	p := ctx.precision
	if p <= 16 {
		b := ball.Pi128()
		b.Neg = neg
		if lo, hi, e10, n, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
			if res, cond, err, done := ballFinishInline(lo, hi, e10, n, dir, 32, ctx, op); done {
				return res, cond, err
			}
		}
	} else if p <= 34 {
		b := ball.Pi256()
		b.Neg = neg
		if lo, hi, e10, n, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
			if res, cond, err, done := ballFinishInline(lo, hi, e10, n, dir, 64, ctx, op); done {
				return res, cond, err
			}
		}
	}
	return ballCertify(ws, ctx, budget, op, 0, neg, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		b := ball.Pi(w, precBits)
		b.Negative = neg
		return b, ballRangeOK
	})
}
