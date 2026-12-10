// SPDX-License-Identifier: Apache-2.0

package decimal

const (
	lnRemedy    = "non-terminating logarithm: supply a finite-precision context (Context.Ln)"
	log10Remedy = "non-terminating logarithm: supply a finite-precision context (Context.Log10)"
)

// Ln rounds ln d once to c's precision in c's mode, with guards and traps.
// Ln(1) is exactly 0E0; every other positive input is inexact, so ExactContext
// and Exact mode refuse it. Negative d returns ErrInvalidOperation and zero
// returns ErrDivisionByZero.
func (c Context) Ln(d Decimal) (Decimal, Conditions, error) {
	return d.ln(c, c.Budget(), false, "Context.Ln")
}

// Log10 rounds log10 d once to c's precision in c's mode, with guards and
// traps. For a power of ten 10^k it is the exact integer k at exponent 0 (or
// rounded to c's precision); every other positive d is inexact. Negative d
// returns ErrInvalidOperation and zero returns ErrDivisionByZero.
func (c Context) Log10(d Decimal) (Decimal, Conditions, error) {
	return d.ln(c, c.Budget(), true, "Context.Log10")
}

func (d Decimal) ln(ctx Context, budget Budget, ten bool, op string) (Decimal, Conditions, error) {
	ev := newEvaluator(budget)
	return ev.ln(d, ctx, ten, op)
}

func (ev *evaluator) ln(x Decimal, ctx Context, ten bool, op string) (Decimal, Conditions, error) {
	switch {
	case x.isZero():
		return contextFailure(op, ErrDivisionByZero)
	case x.negative():
		return contextFailure(op, ErrInvalidOperation)
	}
	pr := evalProblem{kind: evalLn}
	if ten {
		pr.kind = evalLog10
	}
	v := coefficientViewOf(x)
	digits, _ := arithmeticDigits(&v)
	pr.ln = ev.newLnInput(v, digits, int64(x.exponent()))
	if !ev.ok() {
		return ev.failure(op)
	}
	if pr.ln.unit {
		// x = 10^k: ln 1 = 0 and log10 x = k, exact at exponent 0.
		k := pr.ln.k
		if k == 0 {
			return ev.finishZero(op)
		}
		if ten {
			var buf [4]uint32
			n := evalSmall(buf[:], uint64(max(k, -k)), false)
			return ev.finishExact(buf[:len(n.m):len(buf)], 0, 0, k < 0, &ctx, op)
		}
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
	return ev.certify(&pr, &ctx, op)
}
