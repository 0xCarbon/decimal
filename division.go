// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/limbs"
	"github.com/0xCarbon/decimal/internal/tariff"
)

// Division design: one exact-source kernel produces the truncated coefficient at a chosen
// exponent plus the half class of the discarded part, and one finisher
// applies the mode, guards, conditions, resources and traps.

const divRemedy = "non-terminating quotient: supply a finite-precision context (Context.Div) or an explicit exponent (Context.DivToExponent)"

// Div returns the exact quotient at the ideal exponent (the dividend's
// exponent minus the divisor's), or the nearest exponent below it that
// holds a terminating quotient: 2.400/2.0 is 1.20 and 1/4 is 0.25. A
// non-terminating quotient such as 1/3 returns a *Error with
// Condition Inexact and a remedy, never a silently chosen scale. A zero
// divisor returns ErrDivisionByZero, or ErrDivisionUndefined for 0/0.
func (d Decimal) Div(other Decimal) (Decimal, error) {
	return d.divExact(other, limits{}, "Div")
}

// Div rounds the exact quotient a/b once to c's precision under its mode,
// guards and traps. An exact quotient keeps the exponent closest to the ideal
// exponent that fits the precision. ExactContext (precision 0) behaves as Div.
func (c Context) Div(a, b Decimal) (Decimal, Conditions, error) {
	return a.divContext(b, c, c.limits(), "Context.Div")
}

// DivToExponent rounds the exact quotient a/b once to exactly targetExponent
// under c's rounding mode, traps, and budget (without applying c's precision
// or guards to the target). It is not Context.Div followed by Quantize, which
// could round twice.
func (c Context) DivToExponent(a, b Decimal, targetExponent int32) (Decimal, Conditions, error) {
	result, events, err := a.divToExponent(b, targetExponent, c.rounding, c.limits(), "Context.DivToExponent")
	if err != nil {
		return Decimal{}, 0, err
	}
	return contextOutcome(result, events, c.traps, "Context.DivToExponent")
}

// divHalf classifies the discarded part of a truncated quotient against
// half a unit of the retained last place.
type divHalf uint8

const (
	divExactClass divHalf = iota
	divBelow
	divHalfClass
	divAbove
)

// guardSticky maps a half class onto contextRoundUp's inputs, which makes
// every mode round exactly as the context arithmetic does.
func (c divHalf) guardSticky() (uint32, bool) {
	switch c {
	case divBelow:
		return 1, true
	case divHalfClass:
		return 5, false
	case divAbove:
		return 6, false
	default:
		return 0, false
	}
}

// divCount records kernel work units for the tariff tests. Production calls
// pass nil; the kernel never keeps package state.
type divCount struct{ units uint64 }

func (c *divCount) add(n uint64) {
	if c != nil {
		c.units += n
	}
}

// divSource is the exact quotient x/y of two nonzero coefficients scaled by
// 10^ideal.
type divSource struct {
	x, y     coefficientView
	dx, dy   uint64
	ideal    int64
	negative bool
}

func newDivSource(d, other Decimal) divSource {
	s := divSource{x: coefficientViewOf(d), y: coefficientViewOf(other)}
	s.dx, _ = arithmeticDigits(&s.x)
	s.dy, _ = arithmeticDigits(&s.y)
	s.ideal = int64(d.exponent()) - int64(other.exponent())
	s.negative = d.negative() != other.negative()
	return s
}

// divPath names the kernel path for exponent t.
type divPath uint8

const (
	divTiny     divPath = iota // R = 0, below half, no division
	divHighZero                // k < 0 with no high part: R = 0, class from L = Cx
	divDivide                  // long division of an dn-digit numerator
)

type divPlan struct {
	path   divPath
	k      int64  // ideal - t
	dn     uint64 // numerator digits for divDivide
	reads  uint64 // r = dx + max(k,0)
	charge uint64 // B
	ok     bool   // B computed without overflow
}

// plan classifies the path for target exponent t and computes the
// precharge B.
// divUnlimitedTarget is the exact Div's division exponent t = ideal − kMax,
// kMax = ⌈3.322·dy⌉ fractional digits (enough for any terminating
// quotient), or the refusal code; shared with the estimators.
func divUnlimitedTarget(dy uint64, ideal int64) (t int64, kMax uint64, code ErrorCode) {
	kMax, ok := arithmeticMul(dy, 3322)
	if !ok {
		return 0, 0, ErrInsufficientStorage
	}
	kMax = (kMax + 999) / 1000
	if ideal < math.MinInt32 || kMax > uint64(math.MaxInt64/2) || ideal-int64(kMax) > math.MaxInt32 {
		return 0, 0, ErrExponentRange
	}
	return ideal - int64(kMax), kMax, 0
}

// divContextTarget is the context division exponent t′ = (dx−dy)+ideal−p,
// which leaves p or p+1 digits, raised to Etiny under guards.
func divContextTarget(dx, dy uint64, ideal int64, ctx Context) (tPrime, etiny int64) {
	precision := int64(ctx.precision)
	tPrime = int64(dx) - int64(dy) + ideal - precision
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (precision - 1)
		tPrime = max(tPrime, etiny)
	}
	return tPrime, etiny
}

func (s *divSource) plan(t int64) divPlan {
	var p divPlan
	k, ok := subInt64(s.ideal, t)
	if !ok {
		return p
	}
	p.k = k
	lower := min(1+(s.dx-1)/9, 1+(s.dy-1)/9)
	// Tiny shortcut: dx + k <= dy - 2.
	if k < 0 && k != math.MinInt64 && s.dx+2 <= s.dy+uint64(-k) || k >= 0 && s.dx+uint64(k)+2 <= s.dy {
		p.path, p.charge, p.ok = divTiny, lower+1, true
		return p
	}
	if k < 0 && uint64(-k) >= s.dx {
		p.path = divHighZero
		p.reads = s.dx
		p.charge, p.ok = checkedSum(p.reads, s.dy, lower)
		return p
	}
	p.path = divDivide
	if k >= 0 {
		p.dn, ok = arithmeticAdd(s.dx, uint64(k))
		if !ok {
			return p
		}
		p.reads = p.dn
	} else {
		p.dn = s.dx - uint64(-k)
		p.reads = s.dx
	}
	tn, n := 1+(p.dn-1)/9, 1+(s.dy-1)/9
	base, ok := checkedSum(p.reads, s.dy, lower)
	if !ok {
		return p
	}
	if tn < n {
		p.charge, p.ok = base, true
		return p
	}
	loop, ok1 := arithmeticMul(tn-n+1, n+1)
	loop, ok2 := arithmeticMul(loop, 2)
	norm, ok3 := checkedSum(tn, n, 1)
	norm, ok4 := arithmeticMul(norm, 2)
	p.charge, ok = checkedSum(loop, norm, base)
	p.ok = ok && ok1 && ok2 && ok3 && ok4
	return p
}

func subInt64(a, b int64) (int64, bool) {
	r := a - b
	if (b > 0 && r > a) || (b < 0 && r < a) {
		return 0, false
	}
	return r, true
}

func checkedSum(values ...uint64) (uint64, bool) {
	var total uint64
	for _, v := range values {
		var ok bool
		if total, ok = arithmeticAdd(total, v); !ok {
			return 0, false
		}
	}
	return total, true
}

// divScratch sizes the numerator (with Knuth's extra limb), divisor and
// quotient (with a carry limb for rounding) buffers of a divDivide plan
// in physical base-10^18 limbs.
func (s *divSource) divScratch(p divPlan) (num, den, quot uint64) {
	tn, n := digitLimbs(p.dn), digitLimbs(s.dy)
	// The numerator buffer also holds the doubled remainder (n+1 limbs).
	num, den = max(tn, n)+1, n
	if tn >= n {
		quot = tn - n + 2
	} else {
		quot = 2
	}
	return num, den, quot
}

const divStackLimbs = 48

// divDigits computes R = trunc(|x/y| / 10^t) into quot and returns the used
// quotient limbs and the half class of the discarded part.
func (s *divSource) divDigits(p divPlan, num, den, quot []uint64, c *divCount) ([]uint64, divHalf) {
	switch p.path {
	case divTiny:
		c.add(1)
		return quot[:0], divBelow
	case divHighZero:
		// R = 0; the full remainder is L = Cx against Cy·10^j with D = Cy.
		c.add(s.dx)
		return quot[:0], s.lowClass(p.k, s.y.count == 1 && s.y.limb(0) == 1, false)
	}
	un := s.buildNumerator(p, num, c)
	vn := s.y.count
	c.add(s.dy)
	var q []uint64
	var remZero bool
	ys := s.y.limbs()
	if p.dn < s.dy {
		q = quot[:0]
		remZero = un == 0 || (un == 1 && num[0] == 0)
	} else {
		q, remZero = divideLimbs(num[:max(un, vn)+1], un, ys, quot, c)
	}
	if p.k >= 0 {
		// Compare twice the remainder (now in num[:vn]) with Cy.
		return q, doubleCompareFast(num[:vn], ys, remZero)
	}
	// k < 0: D = Cy - 2·Hrem decides together with the low part L.
	cmp := doubleCompare(num[:vn+1], vn, &s.y, remZero)
	switch cmp {
	case divAbove: // D < 0
		c.add(uint64(-p.k))
		return q, divAbove
	case divHalfClass: // D = 0
		_, sticky, lowNonzero := s.lowParts(p.k, c)
		if sticky || lowNonzero {
			return q, divAbove
		}
		return q, divHalfClass
	}
	// 2·Hrem < Cy: D = 1 exactly when 2·Hrem + 1 = Cy.
	dIsOne := incrementCompareEqual(num[:vn+1], vn, &s.y)
	c.add(uint64(-p.k))
	return q, s.lowClass(p.k, dIsOne, !remZero)
}

// lowParts returns the digit of Cx at position j-1 (j = -k), whether any
// lower digit is nonzero, and whether that digit is nonzero.
func (s *divSource) lowParts(k int64, c *divCount) (top uint32, sticky, topNonzero bool) {
	j := uint64(-k)
	c.add(j)
	top, sticky, _ = quantizeDiscard(&s.x, j)
	return top, sticky, top != 0
}

// lowClass applies the D >= 1 rows: with D = 1 the low part L alone decides
// against half of 10^j; with D >= 2 the remainder is below half unless it
// is zero. hremNonzero reports Hrem != 0.
func (s *divSource) lowClass(k int64, dIsOne, hremNonzero bool) divHalf {
	j := uint64(-k)
	top, sticky, _ := quantizeDiscard(&s.x, j)
	lowZero := top == 0 && !sticky
	if !dIsOne {
		if !hremNonzero && lowZero {
			return divExactClass
		}
		return divBelow
	}
	switch {
	case top < 5:
		if !hremNonzero && lowZero {
			return divExactClass
		}
		return divBelow
	case top == 5 && !sticky:
		return divHalfClass
	default:
		return divAbove
	}
}

// buildNumerator writes Cx·10^k (k >= 0) or trunc(Cx/10^-k) into num and
// returns its limb count; num[count] is zero for Algorithm D.
func (s *divSource) buildNumerator(p divPlan, num []uint64, c *divCount) int {
	xs := s.x.limbs()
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

// divideLimbs runs Knuth Algorithm D / Burnikel–Ziegler in base 10^18 via core/limbs.DivModWithScratch.
func divideLimbs(u []uint64, un int, v []uint64, q []uint64, c *divCount) ([]uint64, bool) {
	if c != nil {
		vn := len(v)
		if un >= vn {
			if vn == 1 {
				c.add(uint64(un))
			} else {
				c.add(uint64(un+1+vn) + uint64(un-vn+1)*uint64(vn+1) + uint64(2*vn))
			}
		}
	}
	return limbs.DivModWithScratch(u, un, v, q, nil)
}

// doubleCompareFast classifies 2*r against y (0 <= r < y, len(r) == len(y))
// top-down without mutating r. Typically terminates on the top limb.
func doubleCompareFast(r, y []uint64, remZero bool) divHalf {
	if remZero {
		return divExactClass
	}
	var carryOut uint64
	for i := len(y) - 1; i >= 0; i-- {
		target := carryOut*decimalLimbBase + y[i]
		d2 := r[i] << 1
		if d2 > target {
			return divAbove
		}
		if d2+1 < target {
			return divBelow
		}
		carryOut = target - d2 // 0 or 1
	}
	if carryOut == 0 {
		return divHalfClass
	}
	return divBelow
}

func trimLimbs(s []uint64) []uint64 {
	return limbs.Trim(s)
}

func doubleCompare(r []uint64, vn int, y *coefficientView, remZero bool) divHalf {
	if remZero {
		return divExactClass
	}
	var carry uint64
	for i := range vn {
		t := r[i]*2 + carry
		if t >= decimalLimbBase {
			t -= decimalLimbBase
			carry = 1
		} else {
			carry = 0
		}
		r[i] = t
	}
	r[vn] = carry
	switch compareLimbs(r[:vn+1], y) {
	case -1:
		return divBelow
	case 0:
		return divHalfClass
	default:
		return divAbove
	}
}

func incrementCompareEqual(r []uint64, vn int, y *coefficientView) bool {
	for i := 0; i <= vn; i++ {
		if r[i]++; r[i] < decimalLimbBase {
			break
		}
		r[i] = 0
	}
	return compareLimbs(r[:vn+1], y) == 0
}

func compareLimbs(a []uint64, y *coefficientView) int {
	a = trimLimbs(a)
	if len(a) != y.count {
		if len(a) < y.count {
			return -1
		}
		return 1
	}
	ys := y.limbs()
	for i := len(a); i > 0; i-- {
		av, yv := a[i-1], ys[i-1]
		if av != yv {
			if av < yv {
				return -1
			}
			return 1
		}
	}
	return 0
}

func limbsDigits(s []uint64) uint64 {
	if len(s) == 0 {
		return 0
	}
	return uint64(len(s)-1)*decimalLimbDigits + uint64(limbDigits(s[len(s)-1]))
}

func dropDigits(r []uint64, class divHalf, n uint64) ([]uint64, divHalf) {
	if n == 0 {
		return r, class
	}
	if n < decimalLimbDigits && (len(r) > 1 || len(r) == 1 && r[0] >= pow10Words[n&31]) {
		e := pow10Reciprocals[n&31]
		div := pow10Words[n&31]
		scale := pow10Words[(decimalLimbDigits-n)&31]
		rsh := uint8(n)
		recMul := e.mul
		recShift := e.shift
		var rem uint64
		for i := len(r) - 1; i >= 0; i-- {
			x := r[i]
			q, _ := bits.Mul64(x>>rsh, recMul)
			q >>= recShift
			r[i] = rem*scale + q
			rem = x - q*div
		}
		r = trimLimbs(r)
		half := div >> 1
		sticky := class != divExactClass
		switch {
		case rem == 0 && !sticky:
			return r, divExactClass
		case rem < half:
			return r, divBelow
		case rem == half && !sticky:
			return r, divHalfClass
		default:
			return r, divAbove
		}
	}
	digits := limbsDigits(r)
	if n > digits {
		exact := len(r) == 0 && class == divExactClass
		clear(r)
		if exact {
			return r[:0], divExactClass
		}
		return r[:0], divBelow
	}
	view := coefficientView{slow: r, count: len(r)}
	guard, sticky, _ := quantizeDiscard(&view, n)
	sticky = sticky || class != divExactClass
	shiftRightDigits(r, n)
	r = trimLimbs(r)
	switch {
	case guard == 0 && !sticky:
		return r, divExactClass
	case guard < 5:
		return r, divBelow
	case guard == 5 && !sticky:
		return r, divHalfClass
	default:
		return r, divAbove
	}
}

func shiftRightDigits(r []uint64, n uint64) {
	limbs.ShiftRightDigits(r, n)
}

func trailingZeroDigits(r []uint64) uint64 {
	var z uint64
	for _, limb := range r {
		if limb == 0 {
			z += decimalLimbDigits
			continue
		}
		z += uint64(arith.TrailingZeros10Word(limb))
		break
	}
	return z
}

func incrementLimbs(r []uint64) []uint64 {
	return limbs.Increment(r)
}

func divScratchBuffers(stack *[divStackLimbs]uint64, s *divSource, p divPlan, resultDigits uint64) (num, den, quot []uint64, ok bool) {
	n, d, q := uint64(0), uint64(0), uint64(2)
	if p.path == divDivide {
		n, d, q = s.divScratch(p)
	}
	total, ok := checkedSum(n, d, q)
	if !ok || !divAdmitted(total, resultDigits) {
		return nil, nil, nil, false
	}
	var buf []uint64
	if total <= divStackLimbs {
		buf = stack[:total]
	} else {
		buf = make([]uint64, total)
	}
	return buf[:n], buf[n : n+d], buf[n+d : total], true
}

func divAdmitted(scratchLimbs, resultDigits uint64) bool {
	return divAdmittedLive(scratchLimbs, resultDigits, 0)
}

func divScratchHeap(count, stackLimit uint64) (uint64, bool) {
	if count <= stackLimit {
		return 0, true
	}
	rt := tariff.RuntimeTarget()
	if rt.MaxObjectBytes == 0 || count > uint64(math.MaxInt)/8 {
		return 0, false
	}
	bytes, ok := tariff.RoundPage(count * 8)
	return bytes, ok && bytes <= rt.MaxObjectBytes
}

func divAdmittedLive(scratchLimbs, resultDigits, liveBytes uint64) bool {
	rt := tariff.RuntimeTarget()
	if rt.MaxObjectBytes == 0 {
		return false
	}
	scratchBytes, ok := divScratchHeap(scratchLimbs, divStackLimbs)
	if !ok {
		return false
	}
	var resultBytes uint64
	if resultDigits > 38 {
		count := digitLimbs(resultDigits)
		if count > maxPhysicalLimbs {
			return false
		}
		resultBytes, ok = tariff.RoundPage(count * 8)
		if !ok || resultBytes > rt.MaxObjectBytes {
			return false
		}
	}
	total, ok := checkedSum(liveBytes, scratchBytes, resultBytes)
	return ok && total <= rt.MaxAddressBytes
}

type divOutcome struct {
	r        []uint64
	exponent int64
	events   Conditions
}

// divPublish checks the int32 exponent, final digit and work quotas, and
// publishes the coefficient. The result never aliases scratch.
func divPublish(o divOutcome, negative bool, charge uint64, budget limits, op string) (Decimal, error) {
	if o.exponent < math.MinInt32 || o.exponent > math.MaxInt32 {
		return Decimal{}, newError(op, ErrExponentRange)
	}
	r := trimLimbs(o.r)
	n := max(limbsDigits(r), 1)
	if err := budget.checkDigits(op, n, true); err != nil {
		return Decimal{}, err
	}
	if !contextFinalWork(charge, n, budget.MaxWork) {
		return Decimal{}, budgetError(op, AxisWork, budget.MaxWork)
	}
	if len(r) == 0 {
		return zeroDecimal(int32(o.exponent)), nil
	}
	if n <= 38 {
		return publishInlineArithmetic(r, int32(o.exponent), negative), nil
	}
	if err := publishAllocCheck(budget, n, uint64(len(r)), op); err != nil {
		return Decimal{}, err
	}
	return publishScratch(r, int32(o.exponent), negative), nil
}

// divZero reports the zero-divisor outcomes.
func divZero(d Decimal, op string) error {
	if d.isZero() {
		return newError(op, ErrDivisionUndefined)
	}
	return newError(op, ErrDivisionByZero)
}

func (d Decimal) divExact(other Decimal, budget limits, op string) (Decimal, error) {
	result, _, err := d.divUnlimited(other, budget, op)
	return result, err
}

// divUnlimited is bare Div and a context with unlimited precision.
func (d Decimal) divUnlimited(other Decimal, budget limits, op string) (Decimal, Conditions, error) {
	if inlineDivOperands(d, other) && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		if result, ok := inlineDivExact(d, other); ok {
			if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
				return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
			}
			return result, 0, nil
		}
	}
	return d.divUnlimitedLimbs(other, budget, op)
}

// divUnlimitedLimbs is the general exact-division path.
func (d Decimal) divUnlimitedLimbs(other Decimal, budget limits, op string) (Decimal, Conditions, error) {
	if other.isZero() {
		return Decimal{}, 0, divZero(d, op)
	}
	ideal := int64(d.exponent()) - int64(other.exponent())
	if d.isZero() {
		if ideal < math.MinInt32 || ideal > math.MaxInt32 {
			return contextFailure(op, ErrExponentRange)
		}
		if err := budget.checkDigits(op, 1, true); err != nil {
			return Decimal{}, 0, err
		}
		if !contextFinalWork(1, 1, budget.MaxWork) {
			return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
		}
		return zeroDecimal(int32(ideal)), 0, nil
	}
	s := newDivSource(d, other)
	t, kMax, code := divUnlimitedTarget(s.dy, ideal)
	if code != 0 {
		return contextFailure(op, code)
	}
	p := s.plan(t)
	if !p.ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if err := budget.checkWork(op, p.charge, true); err != nil {
		return Decimal{}, 0, err
	}
	var stack [divStackLimbs]uint64
	if total := s.scratchTotal(p); total > divStackLimbs {
		if err := budget.checkAlloc(op, total*8); err != nil {
			return Decimal{}, 0, err
		}
	}
	num, den, quot, admittedPlan := divScratchBuffers(&stack, &s, p, p.dn)
	if !admittedPlan {
		return contextFailure(op, ErrInsufficientStorage)
	}
	r, class := s.divDigits(p, num, den, quot, nil)
	if class != divExactClass {
		return Decimal{}, 0, conditionError(op, Inexact, divRemedy)
	}
	result, err := finishExact(r, t, kMax, s.negative, p.charge, budget, op)
	return result, 0, err
}

// finishExact publishes an exact quotient R at exponent t after stripping
// up to maxStrip trailing zeros toward the ideal exponent. It is shared by
// every exact source; each source refuses a non-terminating value with
// its own remedy message before calling it.
func finishExact(r []uint64, t int64, maxStrip uint64, negative bool, charge uint64, budget limits, op string) (Decimal, error) {
	z := min(trailingZeroDigits(r), maxStrip)
	shiftRightDigits(r, z)
	return divPublish(divOutcome{r: r, exponent: t + int64(z)}, negative, charge, budget, op)
}

func (d Decimal) divToExponent(other Decimal, target int32, mode RoundingMode, budget limits, op string) (Decimal, Conditions, error) {
	if (budget.MaxWork == 0 || budget.MaxWork >= 1) && mode <= Exact && inlineDivShape(d, other) {
		if result, events, refused, ok := inlineDivToExponent(d, other, target, mode); ok {
			if refused {
				return contextExactRefusal(op)
			}
			if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
				return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
			}
			return result, events, nil
		}
	}
	return d.divToExponentLimbs(other, target, mode, budget, op)
}

// divToExponentLimbs is the general DivToExponent path.
func (d Decimal) divToExponentLimbs(other Decimal, target int32, mode RoundingMode, budget limits, op string) (Decimal, Conditions, error) {
	var stack [divStackLimbs]uint64
	o, events, charge, err := d.divToExponentRound(&stack, other, target, mode, budget, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	result, err := divPublish(o, d.negative() != other.negative(), charge, budget, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	return result, events, nil
}

// divToExponentRound is DivToExponent up to publication: the rounded
// coefficient at exponent target with its Conditions and the admitted
// charge, which divPublish completes with W = charge + 2N + 1. A zero
// dividend gives an empty coefficient (RoundToMultiple reuses it).
// The coefficient may alias the caller's stack, which keeps small
// quotients off the heap.
func (d Decimal) divToExponentRound(stack *[divStackLimbs]uint64, other Decimal, target int32, mode RoundingMode, budget limits, op string) (divOutcome, Conditions, uint64, error) {
	if mode > Exact {
		_, _, err := quantizeInvalidMode(op)
		return divOutcome{}, 0, 0, err
	}
	if other.isZero() {
		return divOutcome{}, 0, 0, divZero(d, op)
	}
	if d.isZero() {
		return divOutcome{exponent: int64(target)}, 0, 1, nil
	}
	s := newDivSource(d, other)
	t := int64(target)
	p := s.plan(t)
	if !p.ok {
		return divOutcome{}, 0, 0, newError(op, ErrInsufficientStorage)
	}
	if err := budget.checkWork(op, p.charge, true); err != nil {
		return divOutcome{}, 0, 0, err
	}
	resultDigits := uint64(1)
	if p.path == divDivide && p.dn >= s.dy {
		resultDigits = p.dn - s.dy + 2
		// The quotient has at least dn-dy digits; refuse a result that
		// cannot fit the digit quota before allocating the scratch.
		if budget.MaxDigits != 0 && p.dn-s.dy > budget.MaxDigits {
			return divOutcome{}, 0, 0, budgetError(op, AxisDigits, budget.MaxDigits)
		}
	}
	if total := s.scratchTotal(p); total > divStackLimbs {
		if err := budget.checkAlloc(op, total*8); err != nil {
			return divOutcome{}, 0, 0, err
		}
	}
	num, den, quot, admittedPlan := divScratchBuffers(stack, &s, p, resultDigits)
	if !admittedPlan {
		return divOutcome{}, 0, 0, newError(op, ErrInsufficientStorage)
	}
	r, class := s.divDigits(p, num, den, quot, nil)
	o, events, err := roundToExponent(r, class, t, s.ideal, s.negative, mode, op)
	return o, events, p.charge, err
}

// finishToExponent rounds a truncated coefficient R with its half class
// once at exactly exponent t under mode. r must have a
// spare zero limb beyond its length for the rounding carry.
func finishToExponent(r []uint64, class divHalf, t, ideal int64, negative bool, mode RoundingMode, charge uint64, budget limits, op string) (Decimal, Conditions, error) {
	o, events, err := roundToExponent(r, class, t, ideal, negative, mode, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	result, err := divPublish(o, negative, charge, budget, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	return result, events, nil
}

// roundToExponent is finishToExponent before publication.
func roundToExponent(r []uint64, class divHalf, t, ideal int64, negative bool, mode RoundingMode, op string) (divOutcome, Conditions, error) {
	inexact := class != divExactClass
	if mode == Exact && inexact {
		_, _, err := contextExactRefusal(op)
		return divOutcome{}, 0, err
	}
	events := Conditions(0)
	if inexact {
		events = Inexact | Rounded
	} else if t > ideal {
		events = Rounded
	}
	guard, sticky := class.guardSticky()
	var low uint32
	if len(r) > 0 {
		low = uint32(r[0] & 1)
	}
	up := contextRoundUp(mode, negative, guard, sticky, low)
	if inexact {
		events |= roundingDirection(up, negative)
	}
	if up {
		r = incrementLimbs(r)
	}
	return divOutcome{r: r, exponent: t}, events, nil
}

func (d Decimal) divContext(other Decimal, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	if ctx.precision == 0 {
		return d.divUnlimited(other, budget, op)
	}
	if (budget.MaxWork == 0 || budget.MaxWork >= 1) && ctx.precision <= inlineDivMaxPrecision && inlineDivShape(d, other) {
		if result, conditions, err, ok := inlineDivContext(d, other, &ctx, budget.MaxDigits, op); ok {
			return result, conditions, err
		}
	}
	return d.divContextLimbs(other, ctx, budget, op)
}

// divContextLimbs is the general finite-precision Context.Div path.
func (d Decimal) divContextLimbs(other Decimal, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	if other.isZero() {
		return Decimal{}, 0, divZero(d, op)
	}
	ideal := int64(d.exponent()) - int64(other.exponent())
	if d.isZero() {
		if ideal < math.MinInt32 || ideal > math.MaxInt32 {
			return contextFailure(op, ErrExponentRange)
		}
		if err := budget.checkDigits(op, 1, true); err != nil {
			return Decimal{}, 0, err
		}
		if !contextFinalWork(1, 1, budget.MaxWork) {
			return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
		}
		return zeroDecimal(int32(ideal)), 0, nil
	}
	if budget == (limits{}) {
		if res, cond, err, ok := d.divContextFast(other, ideal, &ctx, op); ok {
			return res, cond, err
		}
	}
	s := newDivSource(d, other)
	tPrime, etiny := divContextTarget(s.dx, s.dy, s.ideal, ctx)
	p := s.plan(tPrime)
	if !p.ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if err := budget.checkWork(op, p.charge, true); err != nil {
		return Decimal{}, 0, err
	}
	return s.contextQuotient(p, tPrime, etiny, &ctx, p.charge, budget, op, nil, 0, true)
}

// divContextFast serves unbudgeted Context.Div for moderate multi-limb
// quotients (up to ~600 digits) without divPlan/tariff/exactProbe overhead.
func (d Decimal) divContextFast(other Decimal, ideal int64, ctx *Context, op string) (Decimal, Conditions, error, bool) {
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
	dx := uint64(len(xs)-1)*decimalLimbDigits + uint64(limbDigits(xs[len(xs)-1]))
	dy := uint64(len(ys)-1)*decimalLimbDigits + uint64(limbDigits(ys[len(ys)-1]))
	tPrime, etiny := divContextTarget(dx, dy, ideal, *ctx)
	k, ok := subInt64(ideal, tPrime)
	if !ok || k < 0 {
		return Decimal{}, 0, nil, false
	}
	dn, ok := arithmeticAdd(dx, uint64(k))
	if !ok || dn < dy {
		return Decimal{}, 0, nil, false
	}
	tn := int(digitLimbs(dn))
	vn := len(ys)
	qLen := tn - vn + 2
	const fastStack = 64
	if tn+1+qLen > fastStack {
		return Decimal{}, 0, nil, false
	}
	var stack [fastStack]uint64
	num := stack[:tn+1]
	quot := stack[tn+1 : tn+1+qLen]

	whole := int(uint64(k) / decimalLimbDigits)
	part := int(uint64(k) % decimalLimbDigits)
	var un int
	if part == 0 {
		copy(num[whole:], xs)
		un = whole + len(xs)
	} else {
		dShift := decimalLimbDigits - part
		e := pow10Reciprocals[dShift&31]
		div := pow10Words[dShift&31]
		scale := pow10Words[part&31]
		rsh := uint8(dShift)
		recMul := e.mul
		recShift := e.shift
		dst := num[whole : whole+len(xs)]
		var carry uint64
		for i, x := range xs {
			q, _ := bits.Mul64(x>>rsh, recMul)
			q >>= recShift
			dst[i] = (x-q*div)*scale + carry
			carry = q
		}
		un = whole + len(xs)
		if carry != 0 {
			num[un] = carry
			un++
		}
	}
	r, remZero := limbs.DivModWithScratch(num[:max(un, vn)+1], un, ys, quot, nil)
	class := doubleCompareFast(num[:vn], ys, remZero)
	res, cond, err := finishContext(r, class, tPrime, etiny, ideal, d.negative() != other.negative(), ctx, 0, limits{}, op)
	return res, cond, err, true
}

// exactProbe chooses an exact-first target without adopting bare Div's
// int32-exponent restrictions. Every terminating reduced denominator has
// at most ceil(3.322*dy) fractional places. The plan reserves at least
// lower+tn-n+1 units beyond a conservative counted-work bound, so a probe
// within that slack plus a full fallback still obeys the tariff.
func (s *divSource) exactProbe(p divPlan, target int64) (divPlan, int64, bool) {
	if !p.ok || p.path != divDivide || p.k < 0 || p.dn < s.dy {
		return divPlan{}, 0, false
	}
	k, ok := arithmeticMul(s.dy, 3322)
	if ok {
		k, ok = arithmeticAdd(k, 999)
	}
	if !ok || k/1000 > math.MaxInt64 {
		return divPlan{}, 0, false
	}
	t, ok := subInt64(s.ideal, int64(k/1000))
	if !ok || t <= target {
		return divPlan{}, 0, false
	}
	trial := s.plan(t)
	tn, n := 1+(p.dn-1)/9, 1+(s.dy-1)/9
	lower := min(1+(s.dx-1)/9, n)
	slack, ok := checkedSum(lower, tn-n, 1)
	return trial, t, ok && trial.ok && trial.charge <= slack
}

func (s *divSource) scratchTotal(p divPlan) uint64 {
	if p.path != divDivide {
		return 2
	}
	n, d, q := s.divScratch(p)
	return n + d + q // each <= the checked digit plan; inputs fit int64
}

// probeResultDigits covers exact publication, including guarded overflow's
// genuinely p-digit maximum finite value. A probe returns only when exact
// (or refusing Exact), so its prefix never owns an inexact rounding decision.
func (s *divSource) probeResultDigits(p divPlan, ctx *Context) uint64 {
	n := uint64(1)
	if p.dn >= s.dy {
		n = p.dn - s.dy + 1
	}
	if ctx.guarded() && ctx.rounding != Exact {
		adjusted, ok := subInt64(s.ideal, int64(s.dy)-int64(s.dx))
		if !ok || adjusted > int64(ctx.emax) {
			return uint64(ctx.precision)
		}
	}
	return min(n, uint64(ctx.precision))
}

// tryExactContext has its own frame: an unsuccessful probe's scratch is
// unreachable before fallback allocates. Heap estimates count both allocations.
func (s *divSource) tryExactContext(p divPlan, target, etiny int64, ctx *Context, charge uint64, budget limits, op string, cnt *divCount, liveBytes uint64) (Decimal, Conditions, error, bool) {
	bound := s.probeResultDigits(p, ctx)
	if !divAdmittedLive(s.scratchTotal(p), bound, liveBytes) {
		return Decimal{}, 0, nil, false
	}
	var stack [divStackLimbs]uint64
	num, den, quot, ok := divScratchBuffers(&stack, s, p, bound)
	if !ok {
		return Decimal{}, 0, nil, false
	}
	r, class := s.divDigits(p, num, den, quot, cnt)
	if class == divExactClass {
		v, c, err := finishContext(r, class, target, etiny, s.ideal, s.negative, ctx, charge, budget, op)
		return v, c, err, true
	}
	if ctx.rounding == Exact {
		v, c, err := contextExactRefusal(op)
		return v, c, err, true
	}
	return Decimal{}, 0, nil, false
}

// contextQuotient computes the context quotient under the plan's
// precharge, target and finisher. probe is a test seam; production always
// enables it.
func (s *divSource) contextQuotient(p divPlan, target, etiny int64, ctx *Context, charge uint64, budget limits, op string, cnt *divCount, liveBytes uint64, probe bool) (Decimal, Conditions, error) {
	if !p.ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if err := budget.checkWork(op, charge, true); err != nil {
		return Decimal{}, 0, err
	}
	if trial, t, ok := s.exactProbe(p, target); probe && ok {
		if total := s.scratchTotal(trial); total <= divStackLimbs || budget.checkAlloc(op, total*8) == nil {
			if v, c, err, done := s.tryExactContext(trial, t, etiny, ctx, charge, budget, op, cnt, liveBytes); done {
				return v, c, err
			}
		}
	}
	bound := uint64(ctx.precision) + 1
	if total := s.scratchTotal(p); total > divStackLimbs {
		if err := budget.checkAlloc(op, total*8); err != nil {
			return Decimal{}, 0, err
		}
	}
	if !divAdmittedLive(s.scratchTotal(p), bound, liveBytes) {
		return contextFailure(op, ErrInsufficientStorage)
	}
	var stack [divStackLimbs]uint64
	num, den, quot, ok := divScratchBuffers(&stack, s, p, bound)
	if !ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	r, class := s.divDigits(p, num, den, quot, cnt)
	return finishContext(r, class, target, etiny, s.ideal, s.negative, ctx, charge, budget, op)
}

// finishContext rounds a truncated coefficient R′ computed at t′ (holding
// at least p digits, or empty when the value lies below 10^Etiny, or an
// exact R′ of fewer than p digits from an exact-first source, published at
// t′) once to the context precision with guards, conditions and traps.
// r must have a spare zero limb for the rounding carry.
func finishContext(r []uint64, class divHalf, tPrime, etiny, ideal int64, negative bool, ctx *Context, charge uint64, budget limits, op string) (Decimal, Conditions, error) {
	out, verdict := roundContext(r, class, tPrime, etiny, ideal, negative, ctx)
	switch verdict {
	case contextOverflows:
		return contextOverflow(charge, negative, *ctx, budget, op)
	case contextRefusesExact:
		return contextExactRefusal(op)
	case contextBroken:
		return contextFailure(op, ErrInsufficientStorage)
	}
	result, err := divPublish(divOutcome{r: out.r, exponent: out.exponent}, negative, charge, budget, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	return contextOutcome(result, out.events, ctx.traps, op)
}

// contextVerdict is roundContext's non-publishing outcome.
type contextVerdict uint8

const (
	contextPublishes contextVerdict = iota
	contextOverflows
	contextRefusesExact
	contextBroken // an internal invariant failed
)

// roundContext is the finisher's numerical core, shared by every producer
// of a truncated prefix and class: it rounds once in the context's mode,
// applies guards and returns the coefficient, exponent and conditions to
// publish, or the overflow or Exact refusal that replaces publication.
func roundContext(r []uint64, class divHalf, tPrime, etiny, ideal int64, negative bool, ctx *Context) (divOutcome, contextVerdict) {
	precision := int64(ctx.precision)
	// An empty R' means the value lies below 10^t' = 10^Etiny: tiny.
	adjusted := tPrime + int64(limbsDigits(r)) - 1
	if len(r) == 0 {
		adjusted = tPrime - 1
	}
	var tiny bool
	t := adjusted - precision + 1
	if ctx.guarded() {
		if adjusted > int64(ctx.emax) {
			if ctx.rounding == Exact {
				return divOutcome{}, contextRefusesExact
			}
			return divOutcome{}, contextOverflows
		}
		tiny = adjusted < int64(ctx.emin)
		t = max(t, etiny)
	}
	drop, ok := subInt64(t, tPrime)
	if ok && drop < 0 && class == divExactClass {
		// An exact R′ shorter than p digits (an exact-first source) is
		// already the result at t′; there is nothing to round or pad.
		t, drop = tPrime, 0
	}
	if !ok || drop < 0 {
		return divOutcome{}, contextBroken // invariant: t′ never exceeds t
	}
	r, class = dropDigits(r, class, uint64(drop))
	inexact := class != divExactClass
	if ctx.rounding == Exact && inexact {
		return divOutcome{}, contextRefusesExact
	}
	events := Conditions(0)
	switch {
	case inexact:
		events = Inexact | Rounded
	case t > ideal:
		events = Rounded
	case t < ideal && len(r) > 0:
		z := min(trailingZeroDigits(r), uint64(ideal-t))
		shiftRightDigits(r, z)
		r = trimLimbs(r)
		t += int64(z)
	}
	guard, sticky := class.guardSticky()
	var low uint32
	if len(r) > 0 {
		low = uint32(r[0] & 1)
	}
	up := contextRoundUp(ctx.rounding, negative, guard, sticky, low)
	if inexact {
		events |= roundingDirection(up, negative)
	}
	if up {
		r = incrementLimbs(r)
		if limbsDigits(r) > uint64(precision) {
			shiftRightDigits(r, 1)
			r = trimLimbs(r)
			t++
		}
	}
	if ctx.guarded() {
		if len(r) > 0 && t+int64(limbsDigits(r))-1 > int64(ctx.emax) {
			return divOutcome{}, contextOverflows
		}
		if tiny {
			events |= Subnormal
			if inexact {
				events |= Underflow
			}
		}
	}
	return divOutcome{r: r, exponent: t, events: events}, contextPublishes
}

// Inline division fast paths. They serve calls whose budget admits
// inlineDivWork and whose operands are nonzero inline coefficients, and
// they report ok=false for every case they do not prove equal to the
// general path, which keeps the documented semantics.

// inlineDivMaxPrecision bounds the context precision the inline path
// serves: the general path's physical admission of a p+1-digit result never
// refuses at or below it, so only the numerical outcome remains to match.
const inlineDivMaxPrecision = 38

// inlineDivOperands reports whether d / other has the inline fast-path shape.
func inlineDivOperands(d, other Decimal) bool {
	return d.slow == nil && other.slow == nil && other.words.hi == 0 && other.words.lo != 0 && d.words != (uint128{})
}

// inlineDivShape is inlineDivOperands without the one-word divisor: the
// shape of the rounding fast paths, whose two-word divisors divide a
// 256-bit numerator.
func inlineDivShape(d, other Decimal) bool {
	return d.slow == nil && other.slow == nil && other.words != (uint128{}) && d.words != (uint128{})
}

// inlineDivTruncWide is inlineDivTrunc for a two-word divisor, served for
// 0 ≤ k ≤ 38 when the quotient of the 256-bit numerator x·10^k is inline
// with room for a rounding increment.
func inlineDivTruncWide(x, y uint128, k int64) (uint128, divHalf, bool) {
	if k < 0 || k > 38 {
		return uint128{}, 0, false
	}
	q, r, ok := divWide(mulWide(x, pow10Wide[k]), y)
	if !ok {
		return uint128{}, 0, false
	}
	return q, inlineHalf(r, y), true
}

// divWide is the truncated quotient and remainder of a 256-bit numerator
// by a two-word divisor (v.hi ≠ 0): Knuth's algorithm D over 64-bit digits,
// two quotient digits from a normalized divisor once u < 2^128·v is verified.
// ok is false when the quotient reaches 2^127.
func divWide(u wide256, v uint128) (q, r uint128, ok bool) {
	s := uint(bits.LeadingZeros64(v.hi))
	v1, v0 := v.hi<<s|v.lo>>(64-s), v.lo<<s
	un := [5]uint64{u[0] << s, u[1]<<s | u[0]>>(64-s), u[2]<<s | u[1]>>(64-s), u[3]<<s | u[2]>>(64-s), u[3] >> (64 - s)}
	// If the top three normalized words already reach v, quotient >= 2^128.
	if un[4] != 0 || un[3] > v1 || un[3] == v1 && un[2] >= v0 {
		return uint128{}, uint128{}, false
	}
	var quotient [2]uint64
	for j := 1; j >= 0; j-- {
		if un[j+2] == 0 && un[j+1] < v1 {
			continue
		}
		// Estimate from the top two words; the remainder invariant keeps
		// un[j+2] ≤ v1, and equality means the digit is 2^64−1 or one less.
		var qhat, rhat uint64
		settled := false
		if un[j+2] >= v1 {
			qhat = ^uint64(0)
			var carry uint64
			rhat, carry = bits.Add64(un[j+1], v1, 0)
			settled = carry != 0
		} else {
			qhat, rhat = bits.Div64(un[j+2], un[j+1], v1)
		}
		// With a two-digit divisor the test against the third numerator
		// digit is exact: q̂·v0 ≤ r̂·2^64 + un[j] is q̂·v ≤ un[j..j+2], so
		// the subtraction below never borrows and needs no add-back.
		for !settled {
			ph, pl := bits.Mul64(qhat, v0)
			if ph < rhat || ph == rhat && pl <= un[j] {
				break
			}
			qhat--
			var carry uint64
			rhat, carry = bits.Add64(rhat, v1, 0)
			settled = carry != 0
		}
		ph0, pl0 := bits.Mul64(qhat, v0)
		ph1, pl1 := bits.Mul64(qhat, v1)
		mid, carry := bits.Add64(pl1, ph0, 0)
		var borrow uint64
		un[j], borrow = bits.Sub64(un[j], pl0, 0)
		un[j+1], borrow = bits.Sub64(un[j+1], mid, borrow)
		un[j+2] -= ph1 + carry + borrow
		quotient[j] = qhat
	}
	if quotient[1]>>63 != 0 {
		return uint128{}, uint128{}, false
	}
	return uint128{quotient[0], quotient[1]}, uint128{un[0]>>s | un[1]<<(64-s), un[1] >> s}, true
}

// inlineDivWord divides a two-word magnitude by a nonzero word.
func inlineDivWord(x uint128, y uint64) (q uint128, r uint64) {
	if x.hi == 0 {
		return uint128{lo: x.lo / y}, x.lo % y
	}
	if x.hi < y {
		q.lo, r = bits.Div64(x.hi, x.lo, y)
		return q, r
	}
	q.hi, r = bits.Div64(0, x.hi, y)
	q.lo, r = bits.Div64(r, x.lo, y)
	return q, r
}

// inlineHalfWord classifies a one-word remainder r of a division by d
// (0 <= r < d) against half of d without forming 2r.
func inlineHalfWord(r, d uint64) divHalf {
	if r == 0 {
		return divExactClass
	}
	rest := d - r
	if r < rest {
		return divBelow
	}
	if r == rest {
		return divHalfClass
	}
	return divAbove
}

// inlineHalf classifies a remainder r of a division by d (0 <= r < d)
// against half of d without forming 2r, which could overflow.
func inlineHalf(r, d uint128) divHalf {
	if r.lo|r.hi == 0 {
		return divExactClass
	}
	restLo, borrow := bits.Sub64(d.lo, r.lo, 0)
	restHi := d.hi - r.hi - borrow
	if r.hi < restHi || r.hi == restHi && r.lo < restLo {
		return divBelow
	}
	if r.hi == restHi && r.lo == restLo {
		return divHalfClass
	}
	return divAbove
}

// inlineDivTrunc is divDigits for an inline dividend x and one-word divisor
// y: R = trunc(x·10^k / y) and the half class of the discarded part, with
// k = ideal − t. It reports ok=false when x·10^k leaves 128 bits or a
// negative k needs a divisor y·10^-k wider than the kernel covers.
func inlineDivTrunc(x uint128, y uint64, k int64) (uint128, divHalf, bool) {
	switch {
	case k >= 0:
		if k > 38 {
			return uint128{}, 0, false
		}
		n, fits := inlineScale(x, uint64(k))
		if !fits {
			return inlineDivTruncScaled(x, y, k)
		}
		q, r := inlineDivWord(n, y)
		return q, inlineHalfWord(r, y), true
	case k <= -39:
		// x < 2^128 and 2x < 10^39 <= y·10^-k: R = 0 below half.
		return uint128{}, divBelow, true
	case k < -19:
		return uint128{}, 0, false
	}
	p := pow10Words[-k]
	var divisor uint128
	divisor.hi, divisor.lo = bits.Mul64(y, p)
	if divisor.hi == 0 {
		q, r := inlineDivWord(x, divisor.lo)
		return q, inlineHalfWord(r, divisor.lo), true
	}
	// x = q1·y + r1 and q1 = q·10^j + r2, so x = q·(y·10^j) + r2·y + r1
	// with 0 <= r2·y + r1 < y·10^j.
	q1, r1 := inlineDivWord(x, y)
	q, r2 := divPow10Wide(q1, int(-k))
	var rem uint128
	var carry uint64
	rem.hi, rem.lo = bits.Mul64(r2, y)
	rem.lo, carry = bits.Add64(rem.lo, r1, 0)
	rem.hi += carry
	return q, inlineHalf(rem, divisor), true
}

// inlineDivTruncScaled is inlineDivTrunc for 0 ≤ k ≤ 38 when x·10^k leaves
// two words but not four: word divisions of the 256-bit numerator, served
// when the quotient is inline with room for a rounding increment. It stays
// out of line so that the two-word case keeps a small frame.
//
//go:noinline
func inlineDivTruncScaled(x uint128, y uint64, k int64) (uint128, divHalf, bool) {
	w := mulWide(x, pow10Wide[k])
	r := w.divSmall(y)
	if w[2]|w[3] != 0 || w[1]>>63 != 0 {
		return uint128{}, 0, false
	}
	return uint128{w[0], w[1]}, inlineHalf(uint128{lo: r}, uint128{lo: y}), true
}

// inlineDivToExponent is divToExponentRound and divPublish over two words:
// the same truncated coefficient and class, rounded by roundToExponent's
// rule. The parity of the retained coefficient is the parity of its low
// limb because the limb base is even.
func inlineDivToExponent(d, other Decimal, target int32, mode RoundingMode) (result Decimal, events Conditions, exactRefusal, ok bool) {
	ideal := int64(d.exponent()) - int64(other.exponent())
	var q uint128
	var class divHalf
	if other.words.hi == 0 {
		q, class, ok = inlineDivTrunc(d.words, other.words.lo, ideal-int64(target))
	} else {
		q, class, ok = inlineDivTruncWide(d.words, other.words, ideal-int64(target))
	}
	if !ok {
		return Decimal{}, 0, false, false
	}
	inexact := class != divExactClass
	if mode == Exact && inexact {
		return Decimal{}, 0, true, true
	}
	if inexact {
		events = Inexact | Rounded
	} else if int64(target) > ideal {
		events = Rounded
	}
	negative := d.negative() != other.negative()
	guard, sticky := class.guardSticky()
	up := contextRoundUp(mode, negative, guard, sticky, uint32(q.lo&1))
	if inexact {
		events |= roundingDirection(up, negative)
	}
	if up {
		// A rounded quotient has a divisor y >= 2 or a scale-down k < 0,
		// so q < 2^127 and the increment stays inline.
		var carry uint64
		q.lo, carry = bits.Add64(q.lo, 1, 0)
		q.hi += carry
	}
	return inlineDecimal(q, target, negative), events, false, true
}

// inlineDivExact is divUnlimited for the inline shape. With y = 2^a·5^b·m
// and gcd(m, 10) = 1, x/y terminates exactly when m divides x, and then
// the least k >= 0 with y | x·10^k is at most max(a, b) <= kMax. The
// general path's result is x·10^k/y at exponent ideal − k: its trailing-zero
// strip stops at the ideal exponent or at a nonzero digit. Long division
// finds k one digit at a time. Nontermination, a quotient leaving 128 bits
// and exponents outside int32 defer to the general path.
// pow5Words holds 5^0 through 5^27, every power of five below 2^64.
var pow5Words = [28]uint64{
	1, 5, 25, 125, 625, 3_125, 15_625, 78_125, 390_625, 1_953_125,
	9_765_625, 48_828_125, 244_140_625, 1_220_703_125, 6_103_515_625,
	30_517_578_125, 152_587_890_625, 762_939_453_125, 3_814_697_265_625,
	19_073_486_328_125, 95_367_431_640_625, 476_837_158_203_125,
	2_384_185_791_015_625, 11_920_928_955_078_125, 59_604_644_775_390_625,
	298_023_223_876_953_125, 1_490_116_119_384_765_625, 7_450_580_596_923_828_125,
}

func inlineDivExact(d, other Decimal) (Decimal, bool) {
	ideal := int64(d.exponent()) - int64(other.exponent())
	if ideal < math.MinInt32 || ideal > math.MaxInt32 {
		return Decimal{}, false
	}
	y := other.words.lo
	// Factor y = 2^a * 5^b * m with gcd(m, 10) == 1.
	a := uint(bits.TrailingZeros64(y))
	m := y >> a
	var b uint
	if m != 1 {
		for {
			q5 := m * inv5Pow1
			if q5 > math.MaxUint64/5 {
				break
			}
			m, b = q5, b+1
		}
	}
	w := d.words
	// If y has a factor coprime to 10, divide x by m once; non-zero remainder is non-terminating.
	if m != 1 {
		var rem uint64
		w, rem = inlineDivWord(w, m)
		if rem != 0 {
			return Decimal{}, false
		}
	}
	// Cancel shared factors of 2 between w and 2^a.
	if a > 0 {
		var tz uint
		if w.lo != 0 {
			tz = uint(bits.TrailingZeros64(w.lo))
		} else {
			tz = 64 + uint(bits.TrailingZeros64(w.hi))
		}
		if s := min(a, tz); s > 0 {
			if s >= 64 {
				w = uint128{lo: w.hi >> (s - 64)}
			} else {
				w = uint128{lo: w.lo>>s | w.hi<<(64-s), hi: w.hi >> s}
			}
			a -= s
		}
	}
	// Cancel shared factors of 5 between w and 5^b without hardware division.
	for b > 0 {
		if w.hi == 0 {
			q5 := w.lo * inv5Pow1
			if q5 > math.MaxUint64/5 {
				break
			}
			w.lo = q5
			b--
		} else {
			qLo := w.lo * inv5Pow1
			carry, _ := bits.Mul64(qLo, 5)
			if w.hi < carry {
				break
			}
			qHi := (w.hi - carry) * inv5Pow1
			if qHi > math.MaxUint64/5 {
				break
			}
			w = uint128{lo: qLo, hi: qHi}
			b--
		}
	}
	k := max(a, b)
	if k == 0 {
		return inlineDecimal(w, int32(ideal), d.negative() != other.negative()), true
	}
	if ideal-int64(k) < math.MinInt32 {
		return Decimal{}, false
	}
	// Scale w by 2^(k-a) * 5^(k-b): at least one of (k-a), (k-b) is 0.
	if a > b {
		f5 := a - b
		if f5 > 27 {
			return Decimal{}, false
		}
		f := pow5Words[f5]
		if w.hi == 0 {
			hi, lo := bits.Mul64(w.lo, f)
			w = uint128{lo, hi}
		} else {
			carry, lo := bits.Mul64(w.lo, f)
			overflow, hi := bits.Mul64(w.hi, f)
			hi, c := bits.Add64(hi, carry, 0)
			if overflow|c != 0 {
				return Decimal{}, false
			}
			w = uint128{lo, hi}
		}
	} else if b > a {
		shift := b - a
		if shift >= 128 {
			return Decimal{}, false
		}
		if shift >= 64 {
			if w.hi != 0 || w.lo>>(128-shift) != 0 {
				return Decimal{}, false
			}
			w = uint128{lo: 0, hi: w.lo << (shift - 64)}
		} else {
			if w.hi>>(64-shift) != 0 {
				return Decimal{}, false
			}
			w = uint128{lo: w.lo << shift, hi: w.hi<<shift | w.lo>>(64-shift)}
		}
	}
	return inlineDecimal(w, int32(ideal-int64(k)), d.negative() != other.negative()), true
}

// inlineStripWide removes trailing decimal zeros from a two-word q below
// 2^127, at most limit of them and at most the 19 of its low part: q is
// h·10^19 + l with h below 2^64, the zeros of l are counted in one word,
// and q/10^m is h·10^(19−m) + l/10^m. It returns the quotient and m; a
// caller continues on a one-word quotient, which is h when m is 19.
//
//go:noinline
func inlineStripWide(q uint128, limit int64) (uint128, int64) {
	qw, low := divPow10Wide(q, 19)
	high := qw.lo
	if low == 0 {
		m := min(int64(19), limit)
		if m == 19 {
			return uint128{lo: high}, 19
		}
		hi, lo := bits.Mul64(high, pow10Words[(19-m)&31])
		return uint128{lo, hi}, m
	}
	maxStrip := int(min(int64(19), limit))
	low, stripped := arith.StripTrailingZeros10Word(low, maxStrip)
	m := int64(stripped)
	if m == 0 {
		return q, 0
	}
	hi, lo := bits.Mul64(high, pow10Words[(19-m)&31])
	lo, carry := bits.Add64(lo, low, 0)
	return uint128{lo, hi + carry}, m
}

// finishContextInline is finishContext, unbudgeted, for a nonzero truncated
// coefficient R′ held in two words: roundContext's steps in word
// arithmetic, published inline. ok is false, deferring to finishContext,
// for an overflow, an Exact refusal, a drop of more than 19 digits or of
// every digit, and an exponent outside int32.
func finishContextInline(q uint128, class divHalf, tPrime, etiny, ideal int64, negative bool, ctx *Context, maxDigits uint64, op string) (Decimal, Conditions, error, bool) {
	if q == (uint128{}) || q.hi>>63 != 0 {
		return Decimal{}, 0, nil, false
	}
	precision := int64(ctx.precision)
	n := int64(inlineDigits(q))
	adjusted := tPrime + n - 1
	t := adjusted - precision + 1
	tiny := false
	if ctx.guarded() {
		if adjusted > int64(ctx.emax) {
			return Decimal{}, 0, nil, false
		}
		tiny = adjusted < int64(ctx.emin)
		t = max(t, etiny)
	}
	drop := t - tPrime
	if drop < 0 {
		if class != divExactClass {
			return Decimal{}, 0, nil, false
		}
		t, drop = tPrime, 0
	}
	if drop > 0 {
		if drop > 19 || drop > n {
			return Decimal{}, 0, nil, false
		}
		var rem uint64
		q, rem = divPow10Wide(q, int(drop))
		half := pow10Words[drop] >> 1
		switch {
		case rem == 0 && class == divExactClass:
			class = divExactClass
		case rem < half:
			class = divBelow
		case rem == half && class == divExactClass:
			class = divHalfClass
		default:
			class = divAbove
		}
	}
	inexact := class != divExactClass
	if inexact && ctx.rounding == Exact {
		return Decimal{}, 0, nil, false
	}
	var events Conditions
	switch {
	case inexact:
		events = Inexact | Rounded
	case t > ideal:
		events = Rounded
	case t < ideal && q != (uint128{}):
		if q.hi != 0 {
			var stripped int64
			q, stripped = inlineStripWide(q, ideal-t)
			t += stripped
			if q.hi != 0 {
				break
			}
		}
		w, stripped := arith.StripTrailingZeros10Word(q.lo, int(min(ideal-t, 19)))
		q.lo = w
		t += int64(stripped)
	}
	guard, sticky := class.guardSticky()
	up := contextRoundUp(ctx.rounding, negative, guard, sticky, uint32(q.lo&1))
	if inexact {
		events |= roundingDirection(up, negative)
	}
	if up {
		var carry uint64
		q.lo, carry = bits.Add64(q.lo, 1, 0)
		q.hi += carry
		if precision <= 38 && q == pow10Wide[precision] {
			q = pow10Wide[precision-1]
			t++
		}
	}
	if ctx.guarded() {
		if up && q != (uint128{}) && t+int64(inlineDigits(q))-1 > int64(ctx.emax) {
			return Decimal{}, 0, nil, false
		}
		if tiny {
			events |= Subnormal
			if inexact {
				events |= Underflow
			}
		}
	}
	if t < math.MinInt32 || t > math.MaxInt32 {
		return Decimal{}, 0, nil, false
	}
	if maxDigits != 0 && inlineDigits(q) > maxDigits {
		return Decimal{}, 0, budgetError(op, AxisDigits, maxDigits), true
	}
	result, conditions, err := contextOutcome(inlineDecimal(q, int32(t), negative), events, ctx.traps, op)
	return result, conditions, err, true
}

// inlineDivContext computes divContext's truncated coefficient R′ at t′
// with inlineDivTrunc and hands it, as limbs with a spare carry limb, to the
// shared finisher. The general path reaches the same finisher with the same
// R′, class, t′ and Etiny, or publishes an exact-first probe that
// TestDivExactProbeMatchesGeneral pins to it; unbudgeted charges never
// refuse.
func inlineDivContext(d, other Decimal, ctx *Context, maxDigits uint64, op string) (Decimal, Conditions, error, bool) {
	ideal := int64(d.exponent()) - int64(other.exponent())
	tPrime, etiny := divContextTarget(inlineDigits(d.words), inlineDigits(other.words), ideal, *ctx)
	var q uint128
	var class divHalf
	var ok bool
	if other.words.hi == 0 {
		q, class, ok = inlineDivTrunc(d.words, other.words.lo, ideal-tPrime)
	} else {
		q, class, ok = inlineDivTruncWide(d.words, other.words, ideal-tPrime)
	}
	if !ok {
		return Decimal{}, 0, nil, false
	}
	negative := d.negative() != other.negative()
	if result, conditions, err, ok := finishContextInline(q, class, tPrime, etiny, ideal, negative, ctx, maxDigits, op); ok {
		return result, conditions, err, true
	}
	var buf [4]uint64
	n := wordLimbs((*[3]uint64)(buf[:3]), q.hi, q.lo)
	result, conditions, err := finishContext(buf[:n], class, tPrime, etiny, ideal, negative, ctx, 0, limits{MaxDigits: maxDigits}, op)
	return result, conditions, err, true
}
