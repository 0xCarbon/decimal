// SPDX-License-Identifier: Apache-2.0

package decimal

import "github.com/0xCarbon/decimal/core/ball"

// Exp, Ln, Log10, trigonometric, hyperbolic, and PowDecimal use certified
// binary-ball evaluation via core/ball. A finite context result is correctly
// rounded in every mode: Tier-1 runs stack-only 128/256-bit balls with zero
// heap allocations for p <= 34, and any TMD boundary, subnormal, slow operand,
// or high-precision call seamlessly escalates to Tier-2 ball.Workspace with
// doubling working precision until BallRoundDecimal certifies the rounding
// input for roundContext. An exact result that is not a finite decimal refuses;
// no fixed guard-digit count or iteration cap replaces the proof.

const expRemedy = "non-terminating exponential: supply a finite-precision context (Context.Exp)"

// Exp rounds e^d once to c's precision in c's mode, with guards and traps.
// Exp(0) is exactly 1E0; every other result is inexact, so ExactContext and
// Exact mode refuse it. A result beyond the stored exponent range without
// guards returns ErrExponentRange; guards overflow or underflow as context
// arithmetic does.
func (c Context) Exp(d Decimal) (Decimal, Conditions, error) {
	return d.exp(c, nil, "Context.Exp")
}

func (d Decimal) exp(ctx Context, ws *ball.Workspace, op string) (Decimal, Conditions, error) {
	if d.isZero() {
		return ballFinishExactOne(ctx, ctx.Budget(), op)
	}
	if ctx.precision == 0 {
		return Decimal{}, 0, conditionError(op, Inexact, expRemedy)
	}
	if ctx.rounding == Exact {
		return contextExactRefusal(op)
	}
	adj := decimalAdjusted(d)
	if adj >= expRangeDigits {
		budget := ctx.Budget()
		m := newEvaluationMeter(budget)
		if !d.negative() {
			if ctx.guarded() {
				return ballFinishOverflow(&m, false, ctx, op)
			}
			return contextFailure(op, ErrExponentRange)
		}
		if ctx.guarded() {
			return ballFinishTinyUnderflow(&m, false, ctx, op)
		}
		return contextFailure(op, ErrExponentRange)
	}
	if ball.IsTinyExp(adj, ctx.precision) {
		return ballFinishNearOne(!d.negative(), false, ctx, ctx.Budget(), op)
	}

	// Tier-1 zero-alloc fast path for inline operands at p <= 34.
	if d.slow == nil {
		p := ctx.precision
		if p <= 16 {
			b := ball.FromDecimalInline128(d.words.lo, d.words.hi, d.exponent(), d.negative()).Exp()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 64, ctx, op); done {
					return res, cond, err
				}
			}
		} else if p <= 34 {
			b := ball.FromDecimalInline256(d.words.lo, d.words.hi, d.exponent(), d.negative()).Exp()
			if lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, ctx.rounding); ok {
				if res, cond, err, done := ballFinishInline(lo, hi, e10, neg, dir, 128, ctx, op); done {
					return res, cond, err
				}
			}
		}
	}

	// Tier-2 arbitrary-precision certification.
	return ballCertify(ws, ctx, ctx.Budget(), op, 0, false, func(w *ball.Workspace, precBits int) (ball.Ball, ballRange) {
		inPrec := precBits + 64
		if adj > 0 {
			inPrec += int(adj)*4 + 32
		}
		x := decimalToBall(w, d, inPrec)
		return ball.Exp(w, x, precBits), ballRangeOK
	})
}
