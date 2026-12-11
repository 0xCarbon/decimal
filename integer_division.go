// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math/bits"

	"github.com/0xCarbon/decimal/core/limbs"
)

// Integer division: q = trunc(x/y) and n = nearestEven(x/y); Quo is q at
// exponent 0, Rem is x − q·y and RemNear is x − n·y, both at exponent
// min(ex, ey). Resources use the Div family's unit: a precharge B before
// any scan, a path charge C before the arena and W = B + C + 2N + 1.

// Quo returns the truncated integer quotient trunc(x/y) at exponent 0,
// exactly. It never rounds and has no precision limit. A zero divisor
// returns ErrDivisionByZero, or ErrDivisionUndefined for 0/0.
func (d Decimal) Quo(other Decimal) (Decimal, error) {
	return d.intDivideBare(other, intDivQuo, "Quo")
}

// Quo returns the truncated integer quotient trunc(a/b) under c: a finite
// precision p refuses a quotient of more than p digits with
// ErrDivisionImpossible, and exponent guards refuse an out-of-range result
// with ErrInvalidOperation.
func (c Context) Quo(a, b Decimal) (Decimal, Conditions, error) {
	return a.intDivide(b, intDivQuo, c, c.limits(), "Context.Quo", nil)
}

// Rem returns the exact remainder x − q·y of the truncated quotient at
// exponent min(ex, ey): 10.5 Rem 3 is 1.5 and 3 Rem 0.29 is 0.10. A nonzero
// remainder has the dividend's sign; zero is unsigned. The quotient is never
// materialized, so a large exponent gap costs O(log gap).
func (d Decimal) Rem(other Decimal) (Decimal, error) {
	return d.intDivideBare(other, intDivRem, "Rem")
}

// Rem returns the exact remainder a − trunc(a/b)·b under c: a finite precision
// refuses a truncated quotient of more than p digits with ErrDivisionImpossible,
// even when the remainder is zero; the remainder itself is never rounded.
func (c Context) Rem(a, b Decimal) (Decimal, Conditions, error) {
	return a.intDivide(b, intDivRem, c, c.limits(), "Context.Rem", nil)
}

// RemNear returns the exact x − n·y for the nearest integer n to x/y, a tie
// selecting the even n, at exponent min(ex, ey): 10 RemNear 6 is −2. A
// nonzero result may have either sign; zero is unsigned.
func (d Decimal) RemNear(other Decimal) (Decimal, error) {
	return d.intDivideBare(other, intDivRemNear, "RemNear")
}

// RemNear returns the exact a − nearestEven(a/b)·b under c. Its precision
// limits the truncated quotient q, as for Rem; a nearest n of p+1 digits is
// not a failure.
func (c Context) RemNear(a, b Decimal) (Decimal, Conditions, error) {
	return a.intDivide(b, intDivRemNear, c, c.limits(), "Context.RemNear", nil)
}

type intDivOp uint8

const (
	intDivQuo intDivOp = iota
	intDivRem
	intDivRemNear
)

// intDivPath names the integer-division paths.
type intDivPath uint8

const (
	intDivZeroDividend     intDivPath = iota // x = 0
	intDivQuotientZero                       // q = 0: Quo zero, Rem x, RemNear with δ ≤ −2
	intDivQuotientZeroNear                   // q = 0, RemNear with δ ≥ −1: compare |x| with |y| − |x|
	intDivQuotient                           // q ≠ 0, Quo: the division kernel at exponent 0
	intDivSplit                              // q ≠ 0, remainder, k < 0: kernel on the high part
	intDivStream                             // q ≠ 0, remainder, k ≥ 0: kernel on Cx·10^k
	intDivModular                            // q ≠ 0, remainder, k ≥ 0: Cx·10^k mod 2Cy
)

// intDivForce is the test seam that pins the stream/modular choice
// (TestRemStreamMatchesModular). Production never sets it.
type intDivForce uint8

const (
	intDivForceNone intDivForce = iota
	intDivForceStream
	intDivForceModular
)

// quoRemCount records integer-division work for the tariff tests through
// the division kernel's divCount seam: classification units (covered by B), path units
// including the kernel's own (covered by C), output limb writes (covered
// by 2N+1) and the arena. Production passes nil; it is never package state.
type quoRemCount struct {
	classify divCount
	path     divCount
	out      divCount
	arena    uint64 // limbs of the arena allocated or sliced, 0 if none
	taken    intDivPath
	force    intDivForce
}

func (c *quoRemCount) classifier() *divCount {
	if c == nil {
		return nil
	}
	return &c.classify
}

func (c *quoRemCount) pathCounter() *divCount {
	if c == nil {
		return nil
	}
	return &c.path
}

func (c *quoRemCount) output() *divCount {
	if c == nil {
		return nil
	}
	return &c.out
}

func (c *quoRemCount) forced() intDivForce {
	if c == nil {
		return intDivForceNone
	}
	return c.force
}

// intDivShape is what the planner sees: coefficient digits and exponents of
// two nonzero operands.
type intDivShape struct {
	dx, dy uint64
	ex, ey int32
}

func (s intDivShape) k() int64 { return int64(s.ex) - int64(s.ey) }

// delta is δ = (dx+ex) − (dy+ey): q = 0 when δ < 0, and otherwise a
// nonzero q has δ or δ+1 digits. Digit counts of addressable
// coefficients fit int64.
func (s intDivShape) delta() int64 {
	return int64(s.dx) + int64(s.ex) - int64(s.dy) - int64(s.ey)
}

// intDivPrecharge is B: 1 for a zero dividend, otherwise dx + dy + 1.
func intDivPrecharge(dx, dy uint64, xZero bool) (uint64, bool) {
	if xZero {
		return 1, true
	}
	return checkedSum(dx, dy, 1)
}

// intDivPlan is one path's charge C, result-digit envelope and arena.
type intDivPlan struct {
	path  intDivPath
	c     uint64
	nEnv  uint64
	arena uint64
	kp    divPlan
	ok    bool
}

// kernelPlan is the division kernel's plan K0 at division exponent 0 and its scratch
// S0 (numerator, divisor and quotient limbs).
func (s intDivShape) kernelPlan() (divPlan, uint64, bool) {
	src := divSource{dx: s.dx, dy: s.dy, ideal: s.k()}
	p := src.plan(0)
	if !p.ok || p.path != divDivide {
		return p, 0, false
	}
	num, den, quot := src.divScratch(p)
	arena, ok := checkedSum(num, den, quot)
	return p, arena, ok
}

// divideLimbsCharge is the division kernel's divideLimbs bound D(u, v) =
// 2(u−v+1)(v+1) + 2(u+v+1) for u ≥ v.
func divideLimbsCharge(u, v uint64) (uint64, bool) {
	loop, ok1 := arithmeticMul(u-v+1, v+1)
	loop, ok2 := arithmeticMul(loop, 2)
	norm, ok3 := checkedSum(u, v, 1)
	norm, ok4 := arithmeticMul(norm, 2)
	sum, ok5 := arithmeticAdd(loop, norm)
	return sum, ok1 && ok2 && ok3 && ok4 && ok5
}

// modularCharge is Cm = t(dx)·μH + bitlen(k)·(μS+μH) + μS + 8n′ + 4 with
// μH = 2n′+1+D(n′+1, n′) and μS = n′²+3n′+D(2n′, n′), and the arena 7n′+4.
// n′ = t(dy+1) bounds the limbs of 2·Cy.
func (s intDivShape) modularCharge() (c, arena uint64, ok bool) {
	np := tariffTiles(s.dy + 1)
	dh, ok1 := divideLimbsCharge(np+1, np)
	ds, ok2 := divideLimbsCharge(2*np, np)
	muH, ok3 := checkedSum(2*np, 1, dh)
	sq, ok4 := arithmeticMul(np, np)
	muS, ok5 := checkedSum(sq, 3*np, ds)
	horner, ok6 := arithmeticMul(tariffTiles(s.dx), muH)
	perBit, ok7 := arithmeticAdd(muS, muH)
	bitsTerm, ok8 := arithmeticMul(uint64(bits.Len64(uint64(s.k()))), perBit)
	c, ok9 := checkedSum(horner, bitsTerm, muS, 8*np, 4)
	physNP := digitLimbs(s.dy + 1)
	return c, 7*physNP + 4, ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 && ok8 && ok9
}

// planIntDiv selects the path after classification and prices it.
// qZero and Q come from the classifier; the estimators pass the shape's
// worst case. It is the one planner of the operations and estimators.
func planIntDiv(op intDivOp, s intDivShape, qZero bool, q uint64, force intDivForce) intDivPlan {
	k := s.k()
	if qZero {
		if op == intDivQuo {
			return intDivPlan{path: intDivQuotientZero, nEnv: 1, ok: true}
		}
		var pad uint64
		nEnv := s.dx
		if k > 0 {
			pad = s.dx
			nEnv = s.dx + uint64(k) // q = 0 and k > 0 imply dx + k ≤ dy
		}
		if op == intDivRemNear && s.delta() >= -1 {
			var sx, sy uint64
			if k >= 0 {
				sx = uint64(k)
			} else {
				sy = uint64(-k)
			}
			l := max(s.dx+sx, s.dy+sy) // δ ≥ −1 bounds the offset: l ≤ max(dx+1, dy)
			c, ok := checkedSum(4*s.dx, 4*s.dy, pad)
			return intDivPlan{path: intDivQuotientZeroNear, c: c, nEnv: max(l, nEnv), arena: digitLimbs(l), ok: ok}
		}
		return intDivPlan{path: intDivQuotientZero, c: pad, nEnv: nEnv, ok: true}
	}
	kp, s0, ok := s.kernelPlan()
	if op == intDivQuo {
		return intDivPlan{path: intDivQuotient, c: kp.charge, nEnv: q, arena: s0, kp: kp, ok: ok}
	}
	n := tariffTiles(s.dy)
	physN := digitLimbs(s.dy)
	if k < 0 {
		j := uint64(-k)
		c, okC := checkedSum(kp.charge, 3*j, 6*(n+1))
		return intDivPlan{path: intDivSplit, c: c, nEnv: min(s.dx, s.dy+j), arena: s0 + physN + 1, kp: kp, ok: ok && okC}
	}
	cs, okS := arithmeticAdd(kp.charge, 6*(n+1))
	okS = okS && ok
	var cm, am uint64
	var okM bool
	if force != intDivForceStream {
		cm, am, okM = s.modularCharge()
	}
	if force == intDivForceModular {
		okS = false
	}
	switch {
	case okS && (!okM || cs <= cm):
		return intDivPlan{path: intDivStream, c: cs, nEnv: s.dy, arena: s0 + physN + 1, kp: kp, ok: true}
	case okM:
		return intDivPlan{path: intDivModular, c: cm, nEnv: s.dy, arena: am, ok: true}
	}
	return intDivPlan{}
}

// intDivWork is W = B + C + 2N + 1, the Div finisher over B + C.
func intDivWork(b, c, n uint64) (uint64, bool) {
	bc, ok := arithmeticAdd(b, c)
	if !ok {
		return 0, false
	}
	return contextFinalCharge(bc, n)
}

func (d Decimal) intDivideBare(other Decimal, op intDivOp, name string) (Decimal, error) {
	if other.isZero() {
		return Decimal{}, divZero(d, name)
	}
	xZero := d.isZero()
	if !xZero {
		if d.slow == nil && other.slow == nil {
			if result, ok := inlineIntDivideBare(d, other, op); ok {
				return result, nil
			}
		}
		if result, ok := fastWideIntDivide(d, other, op); ok {
			return result, nil
		}
	}
	result, _, err := d.intDivideGeneral(other, op, Context{}, limits{}, name, nil, xZero)
	return result, err
}

// intDivide is the family's one kernel. It resolves failures in a fixed
// eight-stage order and allocates at most one arena, after the B and C
// admissions, and one result, after the final caps.
func (d Decimal) intDivide(other Decimal, op intDivOp, ctx Context, budget limits, name string, c *quoRemCount) (Decimal, Conditions, error) {
	// Stage 1: a zero divisor, before any budget.
	if other.isZero() {
		return Decimal{}, 0, divZero(d, name)
	}
	xZero := d.isZero()
	if c == nil && !xZero {
		if d.slow == nil && other.slow == nil && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
			if result, events, ok := inlineIntDivide(d, other, op, &ctx); ok {
				if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
					return Decimal{}, 0, budgetError(name, AxisDigits, budget.MaxDigits)
				}
				return contextOutcome(result, events, ctx.traps, name)
			}
		}
		if budget == (limits{}) && ctx.precision == 0 && !ctx.guarded() {
			if result, ok := fastWideIntDivide(d, other, op); ok {
				return result, 0, nil
			}
		}
	}
	return d.intDivideGeneral(other, op, ctx, budget, name, c, xZero)
}

func (d Decimal) intDivideGeneral(other Decimal, op intDivOp, ctx Context, budget limits, name string, c *quoRemCount, xZero bool) (Decimal, Conditions, error) {
	var s intDivShape
	s.ex, s.ey = d.exponent(), other.exponent()
	x, y := coefficientViewOf(d), coefficientViewOf(other)
	s.dx, _ = arithmeticDigits(&x)
	s.dy, _ = arithmeticDigits(&y)
	// Stage 2: the classification precharge B, before reading a digit.
	b, ok := intDivPrecharge(s.dx, s.dy, xZero)
	if !ok {
		return contextFailure(name, ErrInsufficientStorage)
	}
	if err := budget.checkWork(name, b, true); err != nil {
		return Decimal{}, 0, err
	}
	qZero, q := true, uint64(1)
	if !xZero {
		qZero, q = classifyIntDiv(&x, &y, s, c.classifier())
	}
	// Stage 3: quotient fit, even when the remainder would be zero.
	if ctx.precision != 0 && q > uint64(ctx.precision) {
		return contextFailure(name, ErrDivisionImpossible)
	}
	// Stage 4: the stored exponent t, and Quo's known adjusted exponent.
	t := int64(min(s.ex, s.ey))
	if op == intDivQuo {
		t = 0
	}
	if !intDivStoredRange(t, ctx) || ctx.guarded() && op == intDivQuo && !qZero && int64(q)-1 > int64(ctx.emax) {
		return contextFailure(name, ErrInvalidOperation)
	}
	// Stage 5: the path charge and the physical admission of the arena
	// with the result envelope, before the arena; Quo also knows N = Q.
	var plan intDivPlan
	if xZero {
		plan = intDivPlan{path: intDivZeroDividend, nEnv: 1, ok: true}
	} else {
		plan = planIntDiv(op, s, qZero, q, c.forced())
	}
	bc, okBC := arithmeticAdd(b, plan.c)
	if !plan.ok || !okBC {
		return contextFailure(name, ErrInsufficientStorage)
	}
	if err := budget.checkWork(name, bc, true); err != nil {
		return Decimal{}, 0, err
	}
	if op == intDivQuo {
		if err := budget.checkDigits(name, plan.nEnv, true); err != nil {
			return Decimal{}, 0, err
		}
		if budget.MaxWork != 0 {
			w, ok := intDivWork(b, plan.c, plan.nEnv)
			if err := budget.checkWork(name, w, ok); err != nil {
				return Decimal{}, 0, err
			}
		}
	}
	if !divAdmitted(plan.arena, plan.nEnv) {
		return contextFailure(name, ErrInsufficientStorage)
	}
	if plan.arena > divStackLimbs {
		if err := budget.checkAlloc(name, plan.arena*8); err != nil {
			return Decimal{}, 0, err
		}
	}
	if c != nil {
		c.taken = plan.path
		c.arena = plan.arena
	}
	var stack [divStackLimbs]uint64
	var arena []uint64
	if plan.arena > 0 {
		if plan.arena <= divStackLimbs {
			arena = stack[:plan.arena]
		} else {
			arena = make([]uint64, plan.arena)
		}
	}
	var r intDivResult
	switch plan.path {
	case intDivZeroDividend:
		r = intDivResult{n: 1, zero: true}
	case intDivQuotientZero:
		r = quotientZeroResult(op, s, d.negative())
	case intDivQuotientZeroNear:
		r = quotientZeroNearResult(arena, &x, &y, s, d.negative(), c.pathCounter())
	case intDivQuotient, intDivSplit, intDivStream:
		r = kernelResult(arena, op, &x, &y, s, plan.kp, d.negative(), other.negative(), c.pathCounter())
	case intDivModular:
		r = modularResult(arena, op, &x, &y, s, d.negative(), c.pathCounter())
	}
	// Stage 6: a guarded remainder's adjusted exponent, once N is known.
	if ctx.guarded() && op != intDivQuo && !r.zero && t+int64(r.n)-1 > int64(ctx.emax) {
		return contextFailure(name, ErrInvalidOperation)
	}
	// Stage 7: the remainders' final digit and work caps, before the result.
	if op != intDivQuo {
		if err := budget.checkDigits(name, r.n, true); err != nil {
			return Decimal{}, 0, err
		}
		if budget.MaxWork != 0 {
			w, ok := intDivWork(b, plan.c, r.n)
			if err := budget.checkWork(name, w, ok); err != nil {
				return Decimal{}, 0, err
			}
		}
	}
	// Stage 8: publish; Subnormal alone, which a trap converts.
	result := r.publish(d, &x, int32(t), c)
	var events Conditions
	if ctx.guarded() && !r.zero && t+int64(r.n)-1 < int64(ctx.emin) {
		events = Subnormal
	}
	return contextOutcome(result, events, ctx.traps, name)
}

const (
	fastIntDivSmallLimbs = 16
	fastIntDivStackLimbs = 34
)

// fastWideIntDivide handles unbudgeted, unlimited, unguarded integer division
// for nonzero operands whose numerator and quotient fit in a small stack buffer
// (always below the Burnikel–Ziegler threshold, so zero scratch heap allocs).
func fastWideIntDivide(d, other Decimal, op intDivOp) (Decimal, bool) {
	var xBuf, yBuf [3]uint64
	var xs, ys []uint64
	if d.slow != nil {
		xs = d.slowLimbs()
	} else {
		xs = xBuf[:wordLimbs(&xBuf, d.words.hi, d.words.lo)]
	}
	if other.slow != nil {
		ys = other.slowLimbs()
	} else {
		ys = yBuf[:wordLimbs(&yBuf, other.words.hi, other.words.lo)]
	}
	ex, ey := d.exponent(), other.exponent()
	if ex == ey {
		un, vn := len(xs), len(ys)
		if un < vn {
			if op == intDivQuo {
				return zeroDecimal(0), true
			}
			if op == intDivRem {
				return d, true
			}
			return Decimal{}, false
		}
		if un == vn {
			cmp := limbs.Compare(xs, ys)
			if cmp < 0 {
				if op == intDivQuo {
					return zeroDecimal(0), true
				}
				if op == intDivRem {
					return d, true
				}
				return Decimal{}, false
			}
			if cmp == 0 {
				if op == intDivQuo {
					return inlineDecimal(uint128{lo: 1}, 0, d.negative() != other.negative()), true
				}
				return zeroDecimal(ex), true
			}
		}
		qLen := un - vn + 1
		if un+1+qLen <= fastIntDivSmallLimbs {
			var buf [fastIntDivSmallLimbs]uint64
			num := buf[:un+1]
			quot := buf[un+1 : un+1+qLen]
			copy(num, xs)
			q, remZero := limbs.DivModWithScratch(num, un, ys, quot, nil)
			if op == intDivQuo {
				return publishScratch(q, 0, d.negative() != other.negative()), true
			}
			if remZero {
				return zeroDecimal(ex), true
			}
			if op == intDivRem {
				return publishScratch(num[:vn], ex, d.negative()), true
			}
			return finishFastRemNear(q, num[:vn], ys, ex, d.negative()), true
		}
		return fastWideIntDivideSameExpMedium(xs, ys, op, ex, d.negative(), other.negative())
	}
	return fastWideIntDivideShifted(xs, ys, op, ex, ey, d.negative(), other.negative())
}

func fastWideIntDivideSameExpMedium(xs, ys []uint64, op intDivOp, ex int32, xNeg, yNeg bool) (Decimal, bool) {
	un, vn := len(xs), len(ys)
	qLen := un - vn + 1
	if un+1+qLen > fastIntDivStackLimbs {
		return Decimal{}, false
	}
	var buf [fastIntDivStackLimbs]uint64
	num := buf[:un+1]
	quot := buf[un+1 : un+1+qLen]
	copy(num, xs)
	q, remZero := limbs.DivModWithScratch(num, un, ys, quot, nil)
	return finishFastWideIntDiv(op, q, num[:vn], ys, remZero, ex, xNeg, yNeg), true
}

func fastWideIntDivideShifted(xs, ys []uint64, op intDivOp, ex, ey int32, xNeg, yNeg bool) (Decimal, bool) {
	k := int64(ex) - int64(ey)
	vn := len(ys)
	if k > 0 {
		if k > fastIntDivStackLimbs*decimalLimbDigits {
			return Decimal{}, false
		}
		whole := int(k / decimalLimbDigits)
		unMax := len(xs) + whole
		if k%decimalLimbDigits != 0 {
			unMax++
		}
		numLen := max(unMax, vn) + 1
		qLen := max(unMax-vn+1, 1)
		if numLen+qLen > fastIntDivStackLimbs {
			return Decimal{}, false
		}
		var buf [fastIntDivStackLimbs]uint64
		shifted := limbs.ShiftLeftDigits(buf[:unMax], xs, uint64(k))
		un := len(shifted)
		num := buf[:max(un, vn)+1]
		if un < vn || (un == vn && limbs.Compare(shifted, ys) < 0) {
			if op == intDivQuo {
				return zeroDecimal(0), true
			}
			if op == intDivRem {
				return publishScratch(shifted, ey, xNeg), true
			}
			// q = 0 (even): round up only when 2*shifted > ys.
			if doubleCompareFast(num[:vn], ys, false) == divAbove {
				up := limbs.Sub(num[:vn], ys, num[:vn])
				return publishScratch(up, ey, !xNeg), true
			}
			return publishScratch(shifted, ey, xNeg), true
		}
		q, remZero := limbs.DivModWithScratch(num, un, ys, buf[numLen:numLen+un-vn+1], nil)
		return finishFastWideIntDiv(op, q, num[:vn], ys, remZero, ey, xNeg, yNeg), true
	}

	// k < 0: fast path for Quo only (Rem/RemNear use split complement logic).
	if op != intDivQuo {
		return Decimal{}, false
	}
	j := uint64(-k)
	whole := j / decimalLimbDigits
	if whole >= uint64(len(xs)) {
		return zeroDecimal(0), true
	}
	remLimbs := len(xs) - int(whole)
	if remLimbs < vn {
		return zeroDecimal(0), true
	}
	qLen := remLimbs - vn + 1
	if remLimbs+1+qLen > fastIntDivStackLimbs {
		return Decimal{}, false
	}
	var buf [fastIntDivStackLimbs]uint64
	num := buf[:remLimbs+1]
	part := int(j % decimalLimbDigits)
	w := int(whole)
	var un int
	if part == 0 {
		un = copy(num, xs[w:])
	} else {
		scale := pow10Words[decimalLimbDigits-part]
		prevHi, _ := divPow10Word(xs[w], part)
		for i := w + 1; i < len(xs); i++ {
			pHi, pLo := bits.Mul64(xs[i], scale)
			hi, lo := limbs.DivBase128(pHi, pLo)
			num[un] = prevHi + lo
			un++
			prevHi = hi
		}
		num[un] = prevHi
		un++
	}
	for un > 0 && num[un-1] == 0 {
		un--
	}
	if un < vn || (un == vn && limbs.Compare(num[:un], ys) < 0) {
		return zeroDecimal(0), true
	}
	quot := buf[remLimbs+1 : remLimbs+1+un-vn+1]
	q, _ := limbs.DivModWithScratch(num[:un+1], un, ys, quot, nil)
	return publishScratch(q, 0, xNeg != yNeg), true
}

func finishFastRemNear(q, rem, ys []uint64, t int32, xNeg bool) Decimal {
	odd := len(q) > 0 && q[0]&1 == 1
	cmp := doubleCompareFast(rem, ys, false)
	if cmp == divAbove || (cmp == divHalfClass && odd) {
		up := limbs.Sub(rem, ys, rem)
		return publishScratch(up, t, !xNeg)
	}
	return publishScratch(rem, t, xNeg)
}

func finishFastWideIntDiv(op intDivOp, q, rem, ys []uint64, remZero bool, t int32, xNeg, yNeg bool) Decimal {
	if op == intDivQuo {
		return publishScratch(q, 0, xNeg != yNeg)
	}
	if remZero {
		return zeroDecimal(t)
	}
	if op == intDivRemNear {
		return finishFastRemNear(q, rem, ys, t, xNeg)
	}
	return publishScratch(rem, t, xNeg)
}

// inlineIntDivideBare is the unbudgeted, unlimited, unguarded specialization
// of inlineIntDivide for Decimal.Quo, Decimal.Rem, and Decimal.RemNear.
func inlineIntDivideBare(d, other Decimal, op intDivOp) (Decimal, bool) {
	ex, ey := d.exponent(), other.exponent()
	t := min(ex, ey)
	x, okx := inlineScale(d.words, uint64(int64(ex)-int64(t)))
	y, oky := inlineScale(other.words, uint64(int64(ey)-int64(t)))
	if !okx || !oky {
		return Decimal{}, false
	}
	q, r := inlineDivMod(x, y)
	if op == intDivQuo {
		return inlineDecimal(q, 0, d.negative() != other.negative()), true
	}
	negative := d.negative()
	if op == intDivRemNear && r != (uint128{}) {
		var rest uint128
		var borrow uint64
		rest.lo, borrow = bits.Sub64(y.lo, r.lo, 0)
		rest.hi, _ = bits.Sub64(y.hi, r.hi, borrow)
		if cmp := inlineCompare(r, rest); cmp > 0 || cmp == 0 && q.lo&1 != 0 {
			r, negative = rest, !negative
		}
	}
	return inlineDecimal(r, t, negative), true
}

// inlineIntDivide is intDivide for two nonzero inline operands whose
// coefficients, aligned at t = min(ex, ey), both stay below 2^128: one
// two-word division gives q = trunc(x/y) and the remainder at t. It applies
// the kernel's stages 3, 4, 6 and 8 to the same q, stored exponent and
// result digits, and reports ok=false for every refusal, which the general
// path then owns. It charges nothing: the caller admits a budget.
func inlineIntDivide(d, other Decimal, op intDivOp, ctx *Context) (Decimal, Conditions, bool) {
	ex, ey := d.exponent(), other.exponent()
	t := min(ex, ey)
	x, okx := inlineScale(d.words, uint64(int64(ex)-int64(t)))
	y, oky := inlineScale(other.words, uint64(int64(ey)-int64(t)))
	if !okx || !oky {
		return Decimal{}, 0, false
	}
	q, r := inlineDivMod(x, y)
	if ctx.precision != 0 && inlineDigits(q) > uint64(ctx.precision) {
		return Decimal{}, 0, false
	}
	var result Decimal
	stored := int64(t)
	if op == intDivQuo {
		stored = 0
		result = inlineDecimal(q, 0, d.negative() != other.negative())
	} else {
		negative := d.negative()
		if op == intDivRemNear && r != (uint128{}) {
			// The nearest quotient is q+1 when 2r > y, or on a tie with
			// q odd; the remainder is then r − y, of the opposite sign.
			var rest uint128
			var borrow uint64
			rest.lo, borrow = bits.Sub64(y.lo, r.lo, 0)
			rest.hi, _ = bits.Sub64(y.hi, r.hi, borrow)
			if cmp := inlineCompare(r, rest); cmp > 0 || cmp == 0 && q.lo&1 != 0 {
				r, negative = rest, !negative
			}
		}
		result = inlineDecimal(r, t, negative)
	}
	if !ctx.guarded() {
		return result, 0, true
	}
	if !intDivStoredRange(stored, *ctx) {
		return Decimal{}, 0, false
	}
	if result.isZero() {
		return result, 0, true
	}
	adjusted := stored + int64(inlineDigits(result.words)) - 1
	if adjusted > int64(ctx.emax) {
		return Decimal{}, 0, false
	}
	var events Conditions
	if adjusted < int64(ctx.emin) {
		events = Subnormal
	}
	return result, events, true
}

// inlineDivMod is the truncated quotient and remainder of two-word
// magnitudes, y nonzero. A one-word divisor takes two word divisions. A
// two-word divisor has a one-word quotient: the estimate from the top word
// of the normalized divisor is at most two too large (Knuth D), and the
// product q̂·y is walked down to at most x.
func inlineDivMod(x, y uint128) (q, r uint128) {
	if y.hi == 0 {
		if x.hi == 0 {
			return uint128{lo: x.lo / y.lo}, uint128{lo: x.lo % y.lo}
		}
		var rem uint64
		q.hi, rem = bits.Div64(0, x.hi, y.lo)
		q.lo, rem = bits.Div64(rem, x.lo, y.lo)
		return q, uint128{lo: rem}
	}
	if inlineCompare(x, y) < 0 {
		return uint128{}, x
	}
	s := uint(bits.LeadingZeros64(y.hi))
	yh := y.hi<<s | y.lo>>(64-s)
	qhat, _ := bits.Div64(x.hi>>(64-s), x.hi<<s|x.lo>>(64-s), yh)
	ph, pl := bits.Mul64(qhat, y.lo)
	th, tl := bits.Mul64(qhat, y.hi)
	pm, carry := bits.Add64(ph, tl, 0)
	pt := th + carry
	for pt != 0 || pm > x.hi || pm == x.hi && pl > x.lo {
		qhat--
		var borrow uint64
		pl, borrow = bits.Sub64(pl, y.lo, 0)
		pm, borrow = bits.Sub64(pm, y.hi, borrow)
		pt -= borrow
	}
	var borrow uint64
	r.lo, borrow = bits.Sub64(x.lo, pl, 0)
	r.hi, _ = bits.Sub64(x.hi, pm, borrow)
	return uint128{lo: qhat}, r
}

// classifyIntDiv decides q = 0, or q's digit count Q, from the exponents
// and one limb-wise comparison of the significands aligned at their leading
// digits. It charges at most dx + dy units and never scans an exponent gap.
func classifyIntDiv(x, y *coefficientView, s intDivShape, c *divCount) (qZero bool, q uint64) {
	c.add(1) // exponent metadata
	delta := s.delta()
	if delta < 0 {
		return true, 1
	}
	cmp := classifyCompareSignificands(x, s.dx, y, s.dy, c)
	if delta == 0 {
		return cmp < 0, 1
	}
	if cmp < 0 {
		return false, uint64(delta)
	}
	return false, uint64(delta) + 1
}

// classifyCompareSignificands compares two nonzero coefficients aligned at
// their leading digits (equivalently comparing x * 10^(dy-dx) against y)
// limb-by-limb in base-10^18 instead of digit-by-digit.
func classifyCompareSignificands(x *coefficientView, dx uint64, y *coefficientView, dy uint64, c *divCount) int {
	if dx == dy {
		xs, ys := x.limbs(), y.limbs()
		for i := len(xs) - 1; i >= 0; i-- {
			c.add(2)
			if xs[i] != ys[i] {
				if xs[i] < ys[i] {
					return -1
				}
				return 1
			}
		}
		return 0
	}
	sign := 1
	a, b, da, db := x, y, dx, dy
	if da > db {
		a, b, da, db, sign = y, x, dy, dx, -1
	}
	shift := db - da
	whole, rem := shift/decimalLimbDigits, int(shift%decimalLimbDigits)
	as, bs := a.limbs(), b.limbs()
	if rem == 0 {
		w := int(whole)
		for i := len(bs) - 1; i >= 0; i-- {
			var av uint64
			if i >= w {
				av = as[i-w]
				c.add(1)
			}
			bv := bs[i]
			c.add(1)
			if av != bv {
				if av < bv {
					return -sign
				}
				return sign
			}
		}
		return 0
	}
	mul := pow10Words[rem&31]
	idx := len(bs) - 1 - int(whole)
	var loCarry uint64
	if idx < len(as) {
		pHi, pLo := bits.Mul64(as[idx], mul)
		_, loCarry = limbs.DivBase128(pHi, pLo)
	}
	for i := len(bs) - 1; i >= 0; i-- {
		av := loCarry
		idx--
		if idx >= 0 {
			pHi, pLo := bits.Mul64(as[idx], mul)
			hi, lo := limbs.DivBase128(pHi, pLo)
			loCarry = lo
			av += hi
			c.add(1)
		} else {
			loCarry = 0
		}
		bv := bs[i]
		c.add(1)
		if av != bv {
			if av < bv {
				return -sign
			}
			return sign
		}
	}
	return 0
}

// intDivEmit names how a result's coefficient is produced after the caps.
type intDivEmit uint8

const (
	intDivEmitLimbs   intDivEmit = iota // limbs already hold the coefficient
	intDivEmitOperand                   // the dividend itself (q = 0 Rem, ex ≤ ey)
	intDivEmitShifted                   // Cx·10^k (q = 0 Rem, k > 0)
	intDivEmitSplit                     // high·10^j + L, or high·10^j + (10^j − L)
)

// intDivResult is a finished result before publication: its exact digit
// count N (1 for zero) is known and nothing is allocated yet.
type intDivResult struct {
	emit       intDivEmit
	limbs      []uint64 // intDivEmitLimbs; the split's high part
	n          uint64
	zero       bool
	negative   bool
	shift      uint64 // intDivEmitShifted: k; intDivEmitSplit: j
	complement bool   // intDivEmitSplit: the low part is 10^j − L
}

func (r *intDivResult) publish(d Decimal, x *coefficientView, t int32, c *quoRemCount) Decimal {
	if r.zero {
		return zeroDecimal(t)
	}
	switch r.emit {
	case intDivEmitOperand:
		return d
	case intDivEmitLimbs:
		c.output().add(uint64(len(r.limbs)))
		return publishScratch(r.limbs, t, r.negative)
	}
	count := digitLimbs(r.n)
	if count <= slowStackLimbs {
		var small [slowStackLimbs]uint64
		r.fill(small[:count], x, c)
		return publishScratch(small[:count], t, r.negative)
	}
	out := make([]uint64, count)
	r.fill(out, x, c)
	return publishOwned(out, t, r.negative)
}

func (r *intDivResult) fill(out []uint64, x *coefficientView, c *quoRemCount) {
	if r.emit == intDivEmitShifted {
		for i := range out {
			out[i] = shiftedLimb(x, r.shift, i)
		}
		dx, _ := arithmeticDigits(x)
		c.pathCounter().add(dx)
		c.output().add(uint64(len(out)))
	} else {
		emitSplit(out, x, r.shift, r.limbs, r.complement, c)
	}
	c.output().add(uint64(len(out)))
}

func shiftedLimb(v *coefficientView, shift uint64, i int) uint64 {
	return alignedLimb(v, shift, uint64(i))
}

func quotientZeroResult(op intDivOp, s intDivShape, negative bool) intDivResult {
	if op == intDivQuo {
		return intDivResult{n: 1, zero: true}
	}
	k := s.k()
	if k <= 0 {
		return intDivResult{emit: intDivEmitOperand, n: s.dx, negative: negative}
	}
	return intDivResult{emit: intDivEmitShifted, n: s.dx + uint64(k), negative: negative, shift: uint64(k)}
}

func quotientZeroNearResult(arena []uint64, x, y *coefficientView, s intDivShape, negative bool, c *divCount) intDivResult {
	k := s.k()
	var sx, sy uint64
	if k >= 0 {
		sx = uint64(k)
	} else {
		sy = uint64(-k)
	}
	var borrow uint64
	for i := range arena {
		a, b := shiftedLimb(x, sx, i), shiftedLimb(y, sy, i)
		if b < a+borrow {
			arena[i] = b + decimalLimbBase - a - borrow
			borrow = 1
		} else {
			arena[i] = b - a - borrow
			borrow = 0
		}
	}
	c.add(3 * uint64(len(arena)))
	cmp := 0
	for i := len(arena) - 1; i >= 0 && cmp == 0; i-- {
		a := shiftedLimb(x, sx, i)
		c.add(2)
		switch {
		case a > arena[i]:
			cmp = 1
		case a < arena[i]:
			cmp = -1
		}
	}
	if cmp > 0 {
		dl := trimLimbs(arena)
		return intDivResult{limbs: dl, n: limbsDigits(dl), negative: !negative}
	}
	return quotientZeroResult(intDivRem, s, negative)
}

func kernelResult(arena []uint64, op intDivOp, x, y *coefficientView, s intDivShape, p divPlan, xNeg, yNeg bool, c *divCount) intDivResult {
	tn, n := digitLimbs(p.dn), digitLimbs(s.dy)
	nl, dl := max(tn, n)+1, n
	var ql uint64 = 2
	if tn >= n {
		ql = tn - n + 2
	}
	num, quot, extra := arena[:nl], arena[nl+dl:nl+dl+ql], arena[nl+dl+ql:]
	un := buildKernelNumerator(x.limbs(), p, num, c)
	ys := y.limbs()
	vn := len(ys)
	c.add(s.dy)
	q, _ := divideLimbs(num[:max(un, vn)+1], un, ys, quot, c)
	if op == intDivQuo {
		return intDivResult{limbs: q, n: limbsDigits(q), negative: xNeg != yNeg}
	}
	odd := len(q) > 0 && q[0]&1 == 1
	rem := trimLimbs(num[:vn])
	if p.k >= 0 {
		if op == intDivRemNear && nearUp(rem, y, extra, odd, 0, c) {
			up := subtractFromCoefficient(y, rem, extra, c)
			return intDivResult{limbs: up, n: limbsDigits(up), negative: !xNeg}
		}
		return remainderLimbs(rem, xNeg)
	}
	return splitResult(op, x, y, uint64(-p.k), rem, extra, odd, xNeg, c)
}

func buildKernelNumerator(xs []uint64, p divPlan, num []uint64, c *divCount) int {
	if p.k >= 0 {
		k := uint64(p.k)
		whole, part := k/decimalLimbDigits, int(k%decimalLimbDigits)
		clear(num[:whole])
		if part == 0 {
			copy(num[whole:], xs)
			top := uint64(len(xs)) + whole
			clear(num[top:])
			c.add(p.reads)
			return int(top)
		}
		d := decimalLimbDigits - part
		e := pow10Reciprocals[d&31]
		div := pow10Words[d&31]
		scale := pow10Words[part&31]
		rsh := uint8(d)
		recMul := e.mul
		recShift := e.shift
		dst := num[whole : whole+uint64(len(xs))]
		var carry uint64
		for i, x := range xs {
			q, _ := bits.Mul64(x>>rsh, recMul)
			q >>= recShift
			dst[i] = (x-q*div)*scale + carry
			carry = q
		}
		top := uint64(len(xs)) + whole
		if carry != 0 {
			num[top] = carry
			top++
		}
		clear(num[top:])
		c.add(p.reads)
		return int(top)
	}
	clear(num)
	j := uint64(-p.k)
	whole, part := int(j/decimalLimbDigits), int(j%decimalLimbDigits)
	n := 0
	if whole < len(xs) {
		if part == 0 {
			n = copy(num, xs[whole:])
		} else {
			scale := pow10Words[decimalLimbDigits-part]
			prevHi, _ := divPow10Word(xs[whole], part)
			for i := whole + 1; i < len(xs); i++ {
				pHi, pLo := bits.Mul64(xs[i], scale)
				hi, lo := limbs.DivBase128(pHi, pLo)
				num[n] = prevHi + lo
				n++
				prevHi = hi
			}
			num[n] = prevHi
			n++
		}
	}
	for n > 1 && num[n-1] == 0 {
		n--
	}
	c.add(p.dn)
	return n
}

func remainderLimbs(r []uint64, negative bool) intDivResult {
	r = trimLimbs(r)
	if len(r) == 0 {
		return intDivResult{n: 1, zero: true}
	}
	return intDivResult{limbs: r, n: limbsDigits(r), negative: negative}
}

func nearUp(rem []uint64, y *coefficientView, x2 []uint64, odd bool, low lowClass, c *divCount) bool {
	vn := y.count
	var carry uint64
	for i := range vn {
		var v uint64
		if i < len(rem) {
			v = rem[i]
		}
		v = v*2 + carry
		if v >= decimalLimbBase {
			x2[i] = v - decimalLimbBase
			carry = 1
		} else {
			x2[i] = v
			carry = 0
		}
	}
	x2[vn] = carry
	c.add(uint64(2*vn + 2))
	switch compareLimbs(x2[:vn+1], y) {
	case 1:
		return true
	case 0:
		return low.nonzero() || odd
	}
	if !incrementCompareEqual(x2[:vn+1], vn, y) {
		return false
	}
	c.add(uint64(vn + 1))
	switch low.sign() {
	case 1:
		return true
	case 0:
		return odd
	}
	return false
}

type lowClass uint8

func (l lowClass) nonzero() bool { return l&4 != 0 }
func (l lowClass) sign() int     { return int(l&3) - 1 }

func splitLowClass(x *coefficientView, j uint64, c *divCount) lowClass {
	top, sticky, _ := quantizeDiscard(x, j)
	c.add(j)
	var l lowClass
	if top != 0 || sticky {
		l = 4
	}
	switch {
	case top > 5 || top == 5 && sticky:
		return l | 2
	case top == 5:
		return l | 1
	}
	return l
}

func subtractFromCoefficient(y *coefficientView, r, dst []uint64, c *divCount) []uint64 {
	var borrow uint64
	for i := range y.count {
		var ri uint64
		if i < len(r) {
			ri = r[i]
		}
		yi := y.limb(i)
		if yi < ri+borrow {
			dst[i] = yi + decimalLimbBase - ri - borrow
			borrow = 1
		} else {
			dst[i] = yi - ri - borrow
			borrow = 0
		}
	}
	c.add(uint64(y.count))
	return trimLimbs(dst[:y.count])
}

func splitResult(op intDivOp, x, y *coefficientView, j uint64, hrem, extra []uint64, odd, xNeg bool, c *divCount) intDivResult {
	var low lowClass
	up := false
	if op == intDivRemNear {
		low = splitLowClass(x, j, c)
		up = nearUp(hrem, y, extra, odd, low, c)
	}
	high := hrem
	complement := false
	if up {
		high = subtractFromCoefficient(y, hrem, extra, c)
		if low.nonzero() {
			complement = true
			for i := range high {
				if high[i] > 0 {
					high[i]--
					break
				}
				high[i] = decimalLimbBase - 1
			}
			c.add(uint64(len(high)))
			high = trimLimbs(high)
		}
	}
	high = trimLimbs(high)
	var n uint64
	switch {
	case len(high) > 0:
		n = j + limbsDigits(high)
	case complement:
		n = complementDigits(x, j, c)
	default:
		n = lowDigits(x, j, c)
		if n == 0 {
			return intDivResult{n: 1, zero: true}
		}
	}
	return intDivResult{emit: intDivEmitSplit, limbs: high, n: n, negative: xNeg != up, shift: j, complement: complement}
}

func lowLimb(x *coefficientView, j, i uint64) uint64 {
	limb := x.limb(int(i))
	if i == j/decimalLimbDigits {
		_, r := divPow10Word(limb, int(j%decimalLimbDigits))
		return r
	}
	return limb
}

func lowWidth(j, i uint64) uint64 {
	if i == j/decimalLimbDigits {
		return j % decimalLimbDigits
	}
	return decimalLimbDigits
}

func lowBase(j, i uint64) uint64 {
	if i == j/decimalLimbDigits {
		return pow10Words[j%decimalLimbDigits]
	}
	return decimalLimbBase
}

func lowDigits(x *coefficientView, j uint64, c *divCount) uint64 {
	for i := digitLimbs(j); i > 0; i-- {
		c.add(lowWidth(j, i-1))
		if v := lowLimb(x, j, i-1); v != 0 {
			return decimalLimbDigits*(i-1) + uint64(limbDigits(v))
		}
	}
	return 0
}

func complementDigits(x *coefficientView, j uint64, c *divCount) uint64 {
	lj := digitLimbs(j)
	i := lj
	for i > 0 {
		c.add(lowWidth(j, i-1))
		if lowLimb(x, j, i-1) != lowBase(j, i-1)-1 {
			break
		}
		i--
	}
	if i == 0 {
		return 1
	}
	i--
	li := lowLimb(x, j, i)
	below := false
	for m := i; m > 0 && !below; m-- {
		c.add(lowWidth(j, m-1))
		below = lowLimb(x, j, m-1) != 0
	}
	if below {
		return decimalLimbDigits*i + uint64(limbDigits(lowBase(j, i)-1-li))
	}
	return decimalLimbDigits*i + uint64(limbDigits(lowBase(j, i)-li))
}

func emitSplit(out []uint64, x *coefficientView, j uint64, high []uint64, complement bool, c *quoRemCount) {
	nl := min(digitLimbs(j), uint64(len(out)))
	carry := uint64(1)
	for i := range nl {
		v := lowLimb(x, j, i)
		if complement {
			base := lowBase(j, i)
			v = base - 1 - v + carry
			carry = 0
			if v == base {
				v, carry = 0, 1
			}
		}
		out[i] = v
		c.pathCounter().add(lowWidth(j, i))
	}
	c.output().add(nl)
	whole, part := j/decimalLimbDigits, int(j%decimalLimbDigits)
	if part == 0 {
		for i, h := range high {
			out[whole+uint64(i)] += h
			c.output().add(1)
		}
		return
	}
	factor := pow10Words[part]
	for i, h := range high {
		pHi, pLo := bits.Mul64(h, factor)
		hi, lo := limbs.DivBase128(pHi, pLo)
		out[whole+uint64(i)] += lo
		c.output().add(1)
		if hi != 0 {
			out[whole+uint64(i)+1] += hi
			c.output().add(1)
		}
	}
}

// mod64Recip holds precomputed Möller–Granlund 2-by-1 reciprocal constants
// for fast division-free modular multiplication mod m (m >= 2).
type mod64Recip struct {
	m, norm, inv uint64
	lz           uint
}

func newMod64Recip(m uint64) mod64Recip {
	lz := uint(bits.LeadingZeros64(m))
	norm := m << lz
	inv, _ := bits.Div64(^norm, ^uint64(0), norm)
	return mod64Recip{m: m, norm: norm, inv: inv, lz: lz}
}

func (r mod64Recip) reduce128(hi, lo uint64) uint64 {
	if hi == 0 {
		if lo < r.m {
			return lo
		}
		_, rem := divPow10Step(lo>>(64-r.lz), lo<<r.lz, r.norm, r.inv)
		return rem >> r.lz
	}
	// First reduce hi mod m if needed so u1 < norm.
	if hi >= r.m {
		if r.lz == 0 {
			hi -= r.m
		} else {
			_, rem := divPow10Step(hi>>(64-r.lz), hi<<r.lz, r.norm, r.inv)
			hi = rem >> r.lz
		}
	}
	var u1, u0 uint64
	if r.lz == 0 {
		u1, u0 = hi, lo
	} else {
		u1 = hi<<r.lz | lo>>(64-r.lz)
		u0 = lo << r.lz
	}
	_, rem := divPow10Step(u1, u0, r.norm, r.inv)
	return rem >> r.lz
}

func (r mod64Recip) mulMod(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	return r.reduce128(hi, lo)
}

func (r mod64Recip) pow10Mod(k uint64) uint64 {
	res := uint64(1)
	if r.m == 1 {
		return 0
	}
	base := uint64(10) % r.m
	for k > 0 {
		if k&1 != 0 {
			res = r.mulMod(res, base)
		}
		k >>= 1
		if k != 0 {
			base = r.mulMod(base, base)
		}
	}
	return res
}

// mod128Reduce computes w mod m for 256-bit w and 128-bit m (m.hi != 0)
// using normalized 3-by-2 schoolbook reduction.
func mod128Reduce(w wide256, m uint128) uint128 {
	s := uint(bits.LeadingZeros64(m.hi))
	var mNorm uint128
	if s == 0 {
		mNorm = m
	} else {
		mNorm = uint128{lo: m.lo << s, hi: m.hi<<s | m.lo>>(64-s)}
	}
	inv, _ := bits.Div64(^mNorm.hi, ^uint64(0), mNorm.hi)
	// Shift w left by s into 5 words u[0..4].
	var u [5]uint64
	if s == 0 {
		u[0], u[1], u[2], u[3] = w[0], w[1], w[2], w[3]
	} else {
		u[0] = w[0] << s
		u[1] = w[1]<<s | w[0]>>(64-s)
		u[2] = w[2]<<s | w[1]>>(64-s)
		u[3] = w[3]<<s | w[2]>>(64-s)
		u[4] = w[3] >> (64 - s)
	}
	// Reduce from top word down: 3 steps (i = 2, 1, 0).
	for i := 2; i >= 0; i-- {
		u2, u1, u0 := u[i+2], u[i+1], u[i]
		if u2 == 0 && (u1 < mNorm.hi || u1 == mNorm.hi && u0 < mNorm.lo) {
			continue
		}
		var q uint64
		if u2 >= mNorm.hi {
			q = ^uint64(0)
		} else {
			q, _ = divPow10Step(u2, u1, mNorm.hi, inv)
		}
		// Compute q * mNorm (3 words: p2, p1, p0).
		p1a, p0 := bits.Mul64(q, mNorm.lo)
		p2, p1b := bits.Mul64(q, mNorm.hi)
		p1, carry := bits.Add64(p1a, p1b, 0)
		p2 += carry
		// Subtract p from (u2, u1, u0); add back mNorm at most twice if underflow.
		var b uint64
		u0, b = bits.Sub64(u0, p0, 0)
		u1, b = bits.Sub64(u1, p1, b)
		u2, b = bits.Sub64(u2, p2, b)
		for b != 0 {
			var c uint64
			u0, c = bits.Add64(u0, mNorm.lo, 0)
			u1, c = bits.Add64(u1, mNorm.hi, c)
			u2, c = bits.Add64(u2, 0, c)
			b -= c
		}
		for u2 != 0 || u1 > mNorm.hi || (u1 == mNorm.hi && u0 >= mNorm.lo) {
			var b2 uint64
			u0, b2 = bits.Sub64(u0, mNorm.lo, 0)
			u1, b2 = bits.Sub64(u1, mNorm.hi, b2)
			u2 -= b2
		}
		u[i], u[i+1], u[i+2] = u0, u1, u2
	}
	if s == 0 {
		return uint128{lo: u[0], hi: u[1]}
	}
	return uint128{lo: u[0]>>s | u[1]<<(64-s), hi: u[1] >> s}
}

func mulMod128(a, b, m uint128) uint128 {
	return mod128Reduce(mulWide(a, b), m)
}

func pow10Mod128(k uint64, m uint128) uint128 {
	res := uint128{lo: 1}
	base := uint128{lo: 10}
	for k > 0 {
		if k&1 != 0 {
			res = mulMod128(res, base, m)
		}
		k >>= 1
		if k != 0 {
			base = mod128Reduce(sqrWide(base), m)
		}
	}
	return res
}

// modularResult64 computes modularResult in 64-bit registers using
// Möller–Granlund reciprocal reduction when 2*Cy < 2^64.
func modularResult64(arena []uint64, op intDivOp, x *coefficientView, cy uint64, k uint64, xNeg bool, c *divCount) intDivResult {
	m := cy * 2
	rec := newMod64Recip(m)
	baseMod := decimalLimbBase % m
	var acc uint64
	for i := x.count - 1; i >= 0; i-- {
		if acc != 0 {
			acc = rec.mulMod(acc, baseMod)
		}
		xi := x.limb(i)
		if xi >= m {
			xi %= m
		}
		acc += xi
		if acc >= m {
			acc -= m
		}
	}
	pw := rec.pow10Mod(k)
	z := rec.mulMod(acc, pw)
	c.add(uint64(x.count) + uint64(bits.Len64(k)) + 2)
	odd := z >= cy
	r := z
	if odd {
		r -= cy
	}
	if op == intDivRemNear && r != 0 {
		rest := cy - r
		if r > rest || (r == rest && odd) {
			r = rest
			xNeg = !xNeg
		}
	}
	if r == 0 {
		return intDivResult{n: 1, zero: true}
	}
	if r < decimalLimbBase {
		arena[0] = r
		return remainderLimbs(arena[:1], xNeg)
	}
	q, rem := divPow10Word(r, decimalLimbDigits)
	arena[0], arena[1] = rem, q
	return remainderLimbs(arena[:2], xNeg)
}

// modularResult128 computes modularResult in 128-bit registers when
// 2^64 <= 2*Cy < 2^128 (covers all Decimal128 / <=38-digit divisors).
func modularResult128(arena []uint64, op intDivOp, x *coefficientView, y uint128, k uint64, xNeg bool, c *divCount) intDivResult {
	m := uint128{lo: y.lo << 1, hi: y.hi<<1 | y.lo>>63}
	baseMod := uint128{lo: decimalLimbBase} // < 2^60 < m
	var acc uint128
	for i := x.count - 1; i >= 0; i-- {
		if acc.lo|acc.hi != 0 {
			acc = mulMod128(acc, baseMod, m)
		}
		var carry uint64
		acc.lo, carry = bits.Add64(acc.lo, x.limb(i), 0)
		acc.hi += carry
		if inlineCompare(acc, m) >= 0 {
			var b uint64
			acc.lo, b = bits.Sub64(acc.lo, m.lo, 0)
			acc.hi -= m.hi + b
		}
	}
	pw := pow10Mod128(k, m)
	z := mulMod128(acc, pw, m)
	c.add(uint64(x.count) + uint64(bits.Len64(k)) + 4)
	odd := inlineCompare(z, y) >= 0
	r := z
	if odd {
		var b uint64
		r.lo, b = bits.Sub64(z.lo, y.lo, 0)
		r.hi = z.hi - y.hi - b
	}
	if op == intDivRemNear && (r.lo|r.hi != 0) {
		var rest uint128
		var b uint64
		rest.lo, b = bits.Sub64(y.lo, r.lo, 0)
		rest.hi = y.hi - r.hi - b
		if cmp := inlineCompare(r, rest); cmp > 0 || (cmp == 0 && odd) {
			r = rest
			xNeg = !xNeg
		}
	}
	if r.lo|r.hi == 0 {
		return intDivResult{n: 1, zero: true}
	}
	var buf [3]uint64
	n := wordLimbs(&buf, r.hi, r.lo)
	copy(arena[:n], buf[:n])
	return remainderLimbs(arena[:n], xNeg)
}

func modularResult(arena []uint64, op intDivOp, x, y *coefficientView, s intDivShape, xNeg bool, c *divCount) intDivResult {
	// Fast 64-bit and 128-bit modular exponentiation paths before multi-limb Knuth-D.
	if y.count == 1 && y.limb(0) < 1<<63 {
		return modularResult64(arena, op, x, y.limb(0), uint64(s.k()), xNeg, c)
	}
	if y.count <= 3 {
		if yDec, ok := publishInline(y.limbs(), 0, false); ok && yDec.words.hi < 1<<63 {
			if yDec.words.hi == 0 && yDec.words.lo < 1<<63 {
				return modularResult64(arena, op, x, yDec.words.lo, uint64(s.k()), xNeg, c)
			}
			return modularResult128(arena, op, x, yDec.words, uint64(s.k()), xNeg, c)
		}
	}
	np := int(digitLimbs(s.dy + 1))
	ms, acc, pw := arena[:np], arena[np:2*np], arena[2*np:3*np]
	tt := arena[3*np : 5*np+1]
	qs := arena[5*np+1 : 6*np+3]
	x2 := arena[6*np+3 : 7*np+4]
	// M = 2·Cy.
	var carry uint64
	for i := range y.count {
		w := y.limb(i)*2 + carry
		if w >= decimalLimbBase {
			ms[i] = w - decimalLimbBase
			carry = 1
		} else {
			ms[i] = w
			carry = 0
		}
	}
	mn := y.count
	if carry != 0 {
		ms[mn] = carry
		mn++
	}
	c.add(uint64(y.count))
	m := ms[:mn]
	reduce := func(un int, dst []uint64) {
		for un > 0 && tt[un-1] == 0 {
			un--
			c.add(1)
		}
		if un >= mn {
			divideLimbs(tt[:un+1], un, m, qs, c)
		}
		copy(dst[:mn], tt[:mn])
		clear(dst[mn:])
		c.add(uint64(mn))
	}
	for i := x.count - 1; i >= 0; i-- {
		clear(tt)
		copy(tt[1:], acc[:mn])
		tt[0] = x.limb(i)
		c.add(uint64(mn) + 1)
		reduce(mn+1, acc)
	}
	mulMod := func(u, v, dst []uint64) {
		clear(tt)
		c.add(uint64(2 * mn))
		for i := range mn {
			ui := u[i]
			if ui == 0 {
				continue
			}
			var cr uint64
			for jj := range mn {
				pHi, pLo := bits.Mul64(ui, v[jj])
				var c1, c2 uint64
				pLo, c1 = bits.Add64(pLo, tt[i+jj], 0)
				pLo, c2 = bits.Add64(pLo, cr, 0)
				pHi += c1 + c2
				cr, tt[i+jj] = limbs.DivBase128(pHi, pLo)
			}
			tt[i+mn] = cr
			c.add(uint64(mn))
		}
		reduce(2*mn, dst)
	}
	clear(pw)
	pw[0] = 1
	c.add(uint64(mn))
	k := uint64(s.k())
	for bit := bits.Len64(k) - 1; bit >= 0; bit-- {
		mulMod(pw, pw, pw)
		if k>>uint(bit)&1 == 1 {
			clear(tt)
			var cr uint64
			for i := range mn {
				pHi, pLo := bits.Mul64(pw[i], 10)
				var c0 uint64
				pLo, c0 = bits.Add64(pLo, cr, 0)
				pHi += c0
				cr, tt[i] = limbs.DivBase128(pHi, pLo)
			}
			tt[mn] = cr
			c.add(uint64(mn) + 1)
			reduce(mn+1, pw)
		}
	}
	mulMod(acc, pw, acc) // z
	z := trimLimbs(acc[:mn])
	odd := compareLimbs(z, y) >= 0
	c.add(uint64(mn))
	r := z
	if odd {
		var borrow uint64
		for i := range z {
			var yi uint64
			if i < y.count {
				yi = y.limb(i)
			}
			if z[i] < yi+borrow {
				z[i] = z[i] + decimalLimbBase - yi - borrow
				borrow = 1
			} else {
				z[i] = z[i] - yi - borrow
				borrow = 0
			}
		}
		c.add(uint64(len(z)))
		r = trimLimbs(z)
	}
	if op == intDivRemNear && nearUp(r, y, x2, odd, 0, c) {
		up := subtractFromCoefficient(y, r, pw, c)
		return intDivResult{limbs: up, n: limbsDigits(up), negative: !xNeg}
	}
	return remainderLimbs(r, xNeg)
}

// intDivStoredRange reports whether the stored exponent t fits the guards.
func intDivStoredRange(t int64, ctx Context) bool {
	if !ctx.guarded() {
		return true
	}
	etiny := int64(ctx.emin) - (int64(ctx.precision) - 1)
	return t >= etiny && t <= int64(ctx.emax)
}
