// SPDX-License-Identifier: Apache-2.0

package decimal

import "github.com/0xCarbon/decimal/core/ball"

const (
	sinhRemedy  = "non-terminating hyperbolic sine: supply a finite-precision context (Context.Sinh)"
	coshRemedy  = "non-terminating hyperbolic cosine: supply a finite-precision context (Context.Cosh)"
	tanhRemedy  = "non-terminating hyperbolic tangent: supply a finite-precision context (Context.Tanh)"
	asinhRemedy = "non-terminating inverse hyperbolic sine: supply a finite-precision context (Context.Asinh)"
	acoshRemedy = "non-terminating inverse hyperbolic cosine: supply a finite-precision context (Context.Acosh)"
	atanhRemedy = "non-terminating inverse hyperbolic tangent: supply a finite-precision context (Context.Atanh)"
)

// Sinh rounds sinh d once to c's precision in c's mode, with guards and traps;
// Sinh(0) is exact 0E0 and every other finite d is inexact.
func (c Context) Sinh(d Decimal) (Decimal, Conditions, error) {
	return d.sinh(c, nil, "Context.Sinh")
}

// Cosh rounds cosh d once to c's precision in c's mode, with guards and traps;
// Cosh(0) is exact 1E0 and every other finite d is inexact.
func (c Context) Cosh(d Decimal) (Decimal, Conditions, error) {
	return d.cosh(c, nil, "Context.Cosh")
}

// Tanh rounds tanh d once to c's precision in c's mode, with guards and traps;
// Tanh(0) is exact 0E0 and every other finite d is inexact.
func (c Context) Tanh(d Decimal) (Decimal, Conditions, error) {
	return d.tanh(c, nil, "Context.Tanh")
}

// Asinh rounds asinh d once to c's precision in c's mode, with guards and
// traps; Asinh(0) is exact 0E0 and every other finite d is inexact.
func (c Context) Asinh(d Decimal) (Decimal, Conditions, error) {
	return d.asinh(c, nil, "Context.Asinh")
}

// Acosh rounds acosh d ≥ 0 once to c's precision in c's mode, with guards and
// traps; Acosh(1) is exact 0E0 and d < 1 returns ErrInvalidOperation.
func (c Context) Acosh(d Decimal) (Decimal, Conditions, error) {
	return d.acosh(c, nil, "Context.Acosh")
}

// Atanh rounds atanh d once to c's precision in c's mode, with guards and
// traps; Atanh(0) is exact 0E0, d = ±1 returns ErrDivisionByZero, and |d| > 1
// returns ErrInvalidOperation.
func (c Context) Atanh(d Decimal) (Decimal, Conditions, error) {
	return d.atanh(c, nil, "Context.Atanh")
}

func (d Decimal) sinh(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if d.isZero() {
		return ballFinishExactZero(ctx.Budget(), op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, sinhRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	adj := decimalAdjusted(d)
	if adj >= expRangeDigits {
		if ctx.guarded() {
			m := newEvaluationMeter(ctx.Budget())
			return ballFinishOverflow(&m, d.negative(), ctx, op)
		}
		return contextFailure(op, ErrExponentRange)
	}
	if canUseTinyOddShortcut(d, adj, ctx.precision) {
		return ballFinishTinyOdd(d, true, ctx, ctx.Budget(), op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Sinh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Sinh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	return ballCertify(ws, ctx, ctx.Budget(), op, 0, d.negative(), func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		inPrec := precBits + 64
		if adj > 0 {
			inPrec += int(adj)*4 + 32
		}
		x := decimalToBall(w, d, inPrec)
		return ball.Sinh(w, x, precBits), ballRangeOK
	})
}

func (d Decimal) cosh(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if d.isZero() {
		return ballFinishExactOne(ctx, ctx.Budget(), op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, coshRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	adj := decimalAdjusted(d)
	if adj >= expRangeDigits {
		if ctx.guarded() {
			m := newEvaluationMeter(ctx.Budget())
			return ballFinishOverflow(&m, false, ctx, op)
		}
		return contextFailure(op, ErrExponentRange)
	}
	if ball.IsTinyEven(adj, ctx.precision) {
		return ballFinishNearOne(true, false, ctx, ctx.Budget(), op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Cosh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Cosh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	return ballCertify(ws, ctx, ctx.Budget(), op, 0, false, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		inPrec := precBits + 64
		if adj > 0 {
			inPrec += int(adj)*4 + 32
		}
		x := decimalToBall(w, d, inPrec)
		return ball.Cosh(w, x, precBits), ballRangeOK
	})
}

func (d Decimal) tanh(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if d.isZero() {
		return ballFinishExactZero(ctx.Budget(), op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, tanhRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	adj := decimalAdjusted(d)
	if ball.IsHugeTanh(adj, ctx.precision) {
		return ballFinishNearOne(false, d.negative(), ctx, ctx.Budget(), op)
	}
	if canUseTinyOddShortcut(d, adj, ctx.precision) {
		return ballFinishTinyOdd(d, false, ctx, ctx.Budget(), op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Tanh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Tanh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	return ballCertify(ws, ctx, ctx.Budget(), op, 0, d.negative(), func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		x := decimalToBall(w, d, precBits+64)
		return ball.Tanh(w, x, precBits), ballRangeOK
	})
}

func (d Decimal) asinh(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if d.isZero() {
		return ballFinishExactZero(ctx.Budget(), op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, asinhRemedy)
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
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Asinh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Asinh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	return ballCertify(ws, ctx, ctx.Budget(), op, 0, d.negative(), func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		x := decimalToBall(w, d, precBits+64)
		return ball.Asinh(w, x, precBits), ballRangeOK
	})
}

func (d Decimal) acosh(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if d.negative() || d.isZero() {
		return contextFailure(op, ErrInvalidOperation)
	}
	budget := ctx.Budget()
	meter := newEvaluationMeter(budget)
	c, status := compareMagOne(d, &meter)
	if status.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, status)
	}
	if c < 0 {
		return contextFailure(op, ErrInvalidOperation)
	}
	if c == 0 {
		return ballFinishExactZero(budget, op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, acoshRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), false).Acosh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), false).Acosh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	// Avoid cancellation when d is very close to 1: acosh(1+delta) = 2*asinh(sqrt(delta/2)).
	if delta, nearOne, st := nearOneDelta(d, &meter); st.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, st)
	} else if nearOne {
		return ballCertify(ws, ctx, budget, op, 0, false, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
			workP := precBits + 64
			db := decimalToBall(w, delta, workP)
			res := ball.Asinh(w, ball.Sqrt(w, db.ScalePow2(-1), workP), workP).ScalePow2(1)
			return ball.Round(w, res, precBits), ballRangeOK
		})
	}
	return ballCertify(ws, ctx, budget, op, 0, false, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		x := decimalToBall(w, d, precBits+64)
		return ball.Acosh(w, x, precBits), ballRangeOK
	})
}

func (d Decimal) atanh(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	budget := ctx.Budget()
	meter := newEvaluationMeter(budget)
	c, status := compareMagOne(d, &meter)
	if status.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, status)
	}
	if c > 0 {
		return contextFailure(op, ErrInvalidOperation)
	}
	if c == 0 {
		return contextFailure(op, ErrDivisionByZero)
	}
	if d.isZero() {
		return ballFinishExactZero(budget, op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, atanhRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	adj := decimalAdjusted(d)
	if canUseTinyOddShortcut(d, adj, ctx.precision) {
		return ballFinishTinyOdd(d, true, ctx, budget, op)
	}
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Atanh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Atanh()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}
	// Avoid cancellation when |d| is very close to 1: atanh(|d|) = 0.5*ln((2-delta)/delta).
	if delta, nearOne, st := nearOneDelta(d.Abs(), &meter); st.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, st)
	} else if nearOne {
		oneMinus := delta.Neg()
		neg := d.negative()
		return ballCertify(ws, ctx, budget, op, 0, neg, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
			workP := precBits + 64
			om := decimalToBall(w, oneMinus, workP)
			two := ball.FromUint64(w, 2, false)
			res := ball.Ln(w, ball.Div(w, ball.Sub(w, two, om, workP), om, workP), workP).ScalePow2(-1)
			res.Negative = neg
			return ball.Round(w, res, precBits), ballRangeOK
		})
	}
	return ballCertify(ws, ctx, budget, op, 0, d.negative(), func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		x := decimalToBall(w, d, precBits+64)
		return ball.Atanh(w, x, precBits), ballRangeOK
	})
}
