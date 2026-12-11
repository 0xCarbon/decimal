// SPDX-License-Identifier: Apache-2.0

package decimal

import "github.com/0xCarbon/decimal/core/ball"

const (
	lnRemedy    = "non-terminating logarithm: supply a finite-precision context (Context.Ln)"
	log10Remedy = "non-terminating logarithm: supply a finite-precision context (Context.Log10)"
)

// Ln rounds ln d once to c's precision in c's mode, with guards and traps.
// Ln(1) is exactly 0E0; every other positive input is inexact, so ExactContext
// and Exact mode refuse it. Negative d returns ErrInvalidOperation and zero
// returns ErrDivisionByZero.
func (c Context) Ln(d Decimal) (Decimal, Conditions, error) {
	return d.ln(c, nil, false, "Context.Ln")
}

// Log10 rounds log10 d once to c's precision in c's mode, with guards and
// traps. For a power of ten 10^k it is the exact integer k at exponent 0 (or
// rounded to c's precision); every other positive d is inexact. Negative d
// returns ErrInvalidOperation and zero returns ErrDivisionByZero.
func (c Context) Log10(d Decimal) (Decimal, Conditions, error) {
	return d.ln(c, nil, true, "Context.Log10")
}

func (d Decimal) ln(ctx Context, ws *ball.Workspace, ten bool, op string) (Decimal, Conditions, error) {
	switch {
	case d.isZero():
		return contextFailure(op, ErrDivisionByZero)
	case d.negative():
		return contextFailure(op, ErrInvalidOperation)
	}

	budget := ctx.Budget()
	meter := newEvaluationMeter(budget)
	k, unit, status := isPowerOf10(d, &meter)
	if status.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, status)
	}
	if unit {
		if k == 0 {
			return ballFinishExactZero(budget, op)
		}
		if ten {
			return ballFinishExactInt64(k, ctx, budget, op)
		}
		// Ln(10^k) = k * ln(10) is irrational for k != 0.
		if ctx.precision == 0 {
			return Decimal{}, 0, conditionError(op, Inexact, lnRemedy)
		}
		if ctx.rounding == Exact {
			return contextExactRefusal(op)
		}
		p := ctx.precision
		if p <= 16 {
			b := ball.Ball128FromInt64(k).Mul(ball.Ln10_128())
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.Ball256FromInt64(k).Mul(ball.Ln10_256())
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
		return ballCertify(ws, ctx, budget, op, 0, k < 0, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
			ln10 := ball.Ln10(w, precBits+48)
			var uk uint64
			if k < 0 {
				uk = uint64(-k)
			} else {
				uk = uint64(k)
			}
			res := ball.MulUint64(w, ln10, uk, precBits)
			res.Negative = k < 0
			return res, ballRangeOK
		})
	}

	if ctx.precision == 0 {
		remedy := lnRemedy
		if ten {
			remedy = log10Remedy
		}
		return Decimal{}, 0, conditionError(op, Inexact, remedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}

	// Tier-1 zero-alloc fast path for inline operands at p <= 34.
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			x128 := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), false)
			var b ball.Ball128
			if ten {
				b = x128.Log10()
			} else {
				b = x128.Ln()
			}
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			x256 := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), false)
			var b ball.Ball256
			if ten {
				b = x256.Log10()
			} else {
				b = x256.Ln()
			}
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}

	// For slow operands very close to 1 (|x - 1| < 10^-12), extract exact
	// delta = x - 1 directly in decimal to avoid cancellation.
	delta, nearOne, status := nearOneDelta(d, &meter)
	if status.code != 0 {
		return Decimal{}, 0, evaluationFailure(op, status)
	}
	if nearOne {
		// ln(1 + delta) = 2 * atanh(delta / (2 + delta)); no cancellation!
		remBudget := budget
		if budget.MaxWork != 0 {
			remBudget.MaxWork = meter.remaining
		}
		return ballCertify(ws, ctx, remBudget, op, 0, delta.negative(), func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
			workP := precBits + 48
			db := decimalToBall(w, delta, workP)
			two := ball.FromUint64(w, 2, false)
			z := ball.Div(w, db, ball.Add(w, two, db, workP), workP)
			lnVal := ball.Atanh(w, z, workP).ScalePow2(1)
			if ten {
				return ball.Div(w, lnVal, ball.Ln10(w, workP), precBits), ballRangeOK
			}
			return ball.Round(w, lnVal, precBits), ballRangeOK
		})
	}

	// Tier-2 arbitrary-precision certification.
	return ballCertify(ws, ctx, budget, op, 0, false, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		x := decimalToBall(w, d, precBits+64)
		if ten {
			return ball.Log10(w, x, precBits), ballRangeOK
		}
		return ball.Ln(w, x, precBits), ballRangeOK
	})
}
