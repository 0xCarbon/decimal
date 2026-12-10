// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/limbs"
)

// contextPlan describes the exact ideal-exponent result without a result
// coefficient. Its streams can be restarted for read-only preflight and the
// sole admitted publication pass.
type contextPlan struct {
	a, b               coefficientView
	ideal              int64
	sa, sb, groups     uint64
	base               uint64
	add, greaterA, mul bool
	negative, zero     bool
}

type shiftState struct {
	whole uint64
	mul   uint64
	carry uint64
}

func newShiftState(shift uint64) shiftState {
	var mul uint64
	if rem := shift % decimalLimbDigits; rem != 0 {
		mul = pow10Words[rem]
	}
	return shiftState{whole: shift / decimalLimbDigits, mul: mul}
}

func (s *shiftState) next(v *coefficientView, i uint64) uint64 {
	if i < s.whole {
		return 0
	}
	idx := i - s.whole
	if s.mul == 0 {
		if idx < uint64(v.count) {
			return v.limb(int(idx))
		}
		return 0
	}
	var lo, nextCarry uint64
	if idx < uint64(v.count) {
		pHi, pLo := bits.Mul64(v.limb(int(idx)), s.mul)
		nextCarry, lo = limbs.DivBase128(pHi, pLo)
	}
	res := lo + s.carry
	s.carry = nextCarry
	return res
}

type contextGroupStream struct {
	plan                       *contextPlan
	index                      uint64
	carryLo, carryMid, carryHi uint64
	sa, sb                     shiftState
}

func (s *contextGroupStream) next() (uint64, bool) {
	p := s.plan
	index := s.index
	s.index++
	if !p.mul {
		if index == 0 {
			s.sa = newShiftState(p.sa)
			s.sb = newShiftState(p.sb)
		}
		ad := s.sa.next(&p.a, index)
		bd := s.sb.next(&p.b, index)
		if p.add {
			sum := ad + bd + s.carryLo
			if sum >= decimalLimbBase {
				sum -= decimalLimbBase
				s.carryLo = 1
			} else {
				s.carryLo = 0
			}
			return sum, true
		}
		high, low := ad, bd
		if !p.greaterA {
			high, low = low, high
		}
		if high < low+s.carryLo {
			borrow := s.carryLo
			s.carryLo = 1
			return high + decimalLimbBase - low - borrow, true
		}
		result := high - low - s.carryLo
		s.carryLo = 0
		return result, true
	}
	t0, t1, t2 := s.carryLo, s.carryMid, s.carryHi
	na, nb := uint64(p.a.count), uint64(p.b.count)
	if index < na+nb-1 {
		start := uint64(0)
		if index >= nb {
			start = index - (nb - 1)
		}
		end := min(index, na-1)
		for i := start; i <= end; i++ {
			pHi, pLo := bits.Mul64(p.a.limb(int(i)), p.b.limb(int(index-i)))
			var carry uint64
			t0, carry = bits.Add64(t0, pLo, 0)
			t1, carry = bits.Add64(t1, pHi, carry)
			t2, carry = bits.Add64(t2, 0, carry)
			if carry != 0 {
				return 0, false
			}
		}
	}
	if t2 == 0 && t1 < decimalLimbBase {
		q0, r := limbs.DivBase128(t1, t0)
		s.carryHi, s.carryMid, s.carryLo = 0, 0, q0
		return r, true
	}
	q2, q1, q0, r := limbs.DivBase192(t2, t1, t0)
	s.carryHi, s.carryMid, s.carryLo = q2, q1, q0
	return r, true
}

func contextFailure(op string, code ErrorCode) (Decimal, Conditions, error) {
	return Decimal{}, 0, newError(op, code)
}

func contextExactRefusal(op string) (Decimal, Conditions, error) {
	return Decimal{}, 0, conditionError(op, Inexact, "")
}

func contextFinalWork(base, n, limit uint64) bool {
	if limit == 0 {
		return true
	}
	work, ok := contextFinalCharge(base, n)
	return admitted(limit, work, ok)
}

func contextFinalCharge(base, n uint64) (uint64, bool) {
	twice, ok1 := arithmeticMul(n, 2)
	increment, ok2 := arithmeticAdd(twice, 1)
	work, ok3 := arithmeticAdd(base, increment)
	return work, ok1 && ok2 && ok3
}

func contextExponentAdd(ideal int64, shift uint64) (int64, bool) {
	var maximum uint64
	if ideal < 0 {
		maximum = uint64(math.MaxInt64) + uint64(-ideal)
	} else {
		maximum = uint64(math.MaxInt64 - ideal)
	}
	if shift > maximum {
		return 0, false
	}
	return ideal + int64(shift), true
}

func contextRoundUp(mode RoundingMode, negative bool, guard uint32, sticky bool, retainedLow uint32) bool {
	inexact := guard != 0 || sticky
	switch mode {
	case TowardZero, Exact:
		return false
	case AwayFromZero:
		return inexact
	case TowardPositiveInfinity:
		return inexact && !negative
	case TowardNegativeInfinity:
		return inexact && negative
	case TiesToEven, TiesAwayFromZero, TiesTowardZero:
		if guard > 5 || guard == 5 && sticky {
			return true
		}
		if guard < 5 {
			return false
		}
		if mode == TiesAwayFromZero {
			return true
		}
		return mode == TiesToEven && retainedLow%2 == 1
	default:
		return false
	}
}

func contextOutcome(result Decimal, events Conditions, traps Conditions, op string) (Decimal, Conditions, error) {
	selected := events & traps
	if selected != 0 {
		return result, events &^ selected, conditionError(op, selected, "")
	}
	return result, events, nil
}

func contextRun(p contextPlan, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	if p.zero {
		return contextExactZero(&p, budget, op)
	}
	if !p.mul && p.groups <= contextSumLimbs {
		return contextRunSum(&p, &ctx, budget, op)
	}
	return contextRunStream(p, ctx, budget, op)
}

const contextSumLimbs = 64

// contextMulTopStack caps stack scratch for Mulders' short-product at 4 KB
// (512 uint64 limbs), ensuring zero heap allocations on the MulTop fast path.
const contextMulTopStack = 512

// contextRunMulTop computes Context.Mul for long operands (> contextProductLimbs)
// using Mulders' short-product (core/limbs.MulTop) on the stack, certifying
// the rounding class from the error bound 0 <= exact - approx <= maxErr <= 2.
// Falls back (ok = false) to contextRunStream on near-boundary ambiguity or
// when the required precision exceeds the stack budget.
func contextRunMulTop(p *contextPlan, ctx *Context, budget limits, op string) (Decimal, Conditions, error, bool) {
	as, bs := p.a.limbs(), p.b.limbs()
	na, nb := len(as), len(bs)
	prec := uint64(ctx.precision)
	pLimbs := int(digitLimbs(prec))
	k := pLimbs + 3
	if k >= na+nb {
		return Decimal{}, 0, nil, false
	}
	scratchNeed := limbs.MulTopScratch(na, nb, k)
	totalNeed := (k + 1) + scratchNeed
	if totalNeed > contextMulTopStack {
		return Decimal{}, 0, nil, false
	}
	var stack [contextMulTopStack]uint64
	dst := stack[: k : k+1]
	work := stack[k+1 : totalNeed]
	limbs.MulTop(dst, as, bs, work)
	qLo := trimLimbs(dst)
	if len(qLo) == 0 {
		return Decimal{}, 0, nil, false
	}
	shiftLimbs := na + nb - k
	shiftDigits, ok := arithmeticMul(uint64(shiftLimbs), decimalLimbDigits)
	if !ok {
		return Decimal{}, 0, nil, false
	}
	e, ok := contextExponentAdd(p.ideal, shiftDigits)
	if !ok {
		return Decimal{}, 0, nil, false
	}
	dLo := limbsDigits(qLo)
	adjusted := e + int64(dLo) - 1
	var etiny int64
	t := adjusted - int64(prec) + 1
	if ctx.guarded() {
		if adjusted > int64(ctx.emax) {
			if ctx.rounding == Exact {
				res, cond, err := contextExactRefusal(op)
				return res, cond, err, true
			}
			res, cond, err := contextOverflow(p.base, p.negative, *ctx, budget, op)
			return res, cond, err, true
		}
		etiny = int64(ctx.emin) - int64(prec-1)
		t = max(t, etiny)
	}
	if t <= e {
		return Decimal{}, 0, nil, false
	}
	drop := uint64(t - e)
	if drop < 3 || drop >= dLo {
		return Decimal{}, 0, nil, false
	}
	class, certified := mulTopClassify(qLo, drop)
	if !certified {
		return Decimal{}, 0, nil, false
	}
	limbs.ShiftRightDigits(qLo, drop)
	r := trimLimbs(qLo)
	if len(r) < cap(r) {
		r[:len(r)+1][len(r)] = 0
	}
	res, cond, err := finishContext(r, class, t, etiny, p.ideal, p.negative, ctx, p.base, budget, op)
	return res, cond, err, true
}

// mulTopClassify certifies the rounding half-class of P / 10^t from q = floor(P / B^s) - err
// where 0 <= err <= 2 (so P / B^s in [q, q + 3)), for drop >= 3 discarded digits.
// Returns (class, true) iff every value in [q, q + 3) yields the exact same
// quotient and strict half-class (divBelow or divAbove); otherwise returns (0, false).
func mulTopClassify(q []uint64, drop uint64) (divHalf, bool) {
	gPos := drop - 1
	gLimb := int(gPos / decimalLimbDigits)
	gOff := int(gPos % decimalLimbDigits)
	qv := q[gLimb]
	if gOff > 0 {
		qv, _ = divPow10Word(qv, gOff)
	}
	guard := qv % 10
	switch guard {
	case 1, 2, 3:
		return divBelow, true
	case 6, 7, 8:
		return divAbove, true
	case 0, 5:
		// Need strictly nonzero tail below gPos so value > exact (for 0) or > half (for 5).
		sticky := false
		for i := range gLimb {
			if q[i] != 0 {
				sticky = true
				break
			}
		}
		if !sticky && gOff > 0 {
			_, rem := divPow10Word(q[gLimb], gOff)
			sticky = rem != 0
		}
		if !sticky {
			return 0, false
		}
		if guard == 0 {
			return divBelow, true
		}
		return divAbove, true
	default:
		// guard == 4 or 9: need tail + 3 <= 10^gPos so q + 3 cannot cross the
		// half (for 4) or integer (for 9) boundary.
		safe := false
		if gLimb == 0 {
			_, rem := divPow10Word(q[0], gOff)
			safe = rem+3 <= pow10Words[gOff&31]
		} else {
			if q[0] < decimalLimbBase-10 {
				safe = true
			} else {
				for i := 1; i < gLimb; i++ {
					if q[i] != decimalLimbBase-1 {
						safe = true
						break
					}
				}
				if !safe && gOff > 0 {
					_, rem := divPow10Word(q[gLimb], gOff)
					safe = rem != pow10Words[gOff&31]-1
				}
			}
		}
		if !safe {
			return 0, false
		}
		if guard == 4 {
			return divBelow, true
		}
		return divAbove, true
	}
}

func contextRunSum(p *contextPlan, ctx *Context, budget limits, op string) (Decimal, Conditions, error) {
	var stack [contextSumLimbs + 1]uint64
	fillAddSub(stack[:p.groups], &p.a, p.sa, &p.b, p.sb, p.add, p.greaterA)
	r := trimLimbs(stack[:p.groups])
	if len(r) == 0 {
		return contextExactZero(p, budget, op)
	}
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (int64(ctx.precision) - 1)
	}
	return finishContext(r, divExactClass, p.ideal, etiny, p.ideal, p.negative, ctx, p.base, budget, op)
}

func contextRunStream(p contextPlan, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	stream := contextGroupStream{plan: &p}
	var top uint64
	var topIndex uint64
	for i := uint64(0); i < p.groups; i++ {
		limb, ok := stream.next()
		if !ok {
			return contextFailure(op, ErrInsufficientStorage)
		}
		if limb != 0 {
			top, topIndex = limb, i
		}
	}
	if top == 0 {
		return contextExactZero(&p, budget, op)
	}
	length, valid := arithmeticMul(topIndex, decimalLimbDigits)
	if valid {
		length, valid = arithmeticAdd(length, uint64(limbDigits(top)))
	}
	if !valid {
		return contextFailure(op, ErrInsufficientStorage)
	}
	precision := uint64(ctx.precision)
	cut := uint64(0)
	if length > precision {
		cut = length - precision
	}
	var tiny bool
	if ctx.guarded() {
		maxLength := int64(ctx.emax) - p.ideal + 1
		if maxLength <= 0 || length > uint64(maxLength) {
			if ctx.rounding == Exact {
				return contextExactRefusal(op)
			}
			return contextOverflow(p.base, p.negative, ctx, budget, op)
		}
		minLength := int64(ctx.emin) - p.ideal + 1
		tiny = minLength > 0 && length < uint64(minLength)
		if tiny {
			etiny := int64(ctx.emin) - int64(ctx.precision-1)
			quantum := etiny - p.ideal
			if quantum > 0 && uint64(quantum) > cut {
				cut = uint64(quantum)
			}
		}
	}
	retained := uint64(0)
	if cut < length {
		retained = length - cut
	}
	var guard, retainedLow uint32
	var sticky, allNines bool
	allNines = retained > 0
	if cut > 0 {
		stream = contextGroupStream{plan: &p}
		position := uint64(0)
		for i := uint64(0); i < p.groups && position < length; i++ {
			limb, ok := stream.next()
			if !ok {
				return contextFailure(op, ErrInsufficientStorage)
			}
			span := min(uint64(decimalLimbDigits), length-position)
			if position+span <= cut-1 {
				if limb != 0 {
					sticky = true
				}
				position += span
				continue
			}
			if position > cut && span == decimalLimbDigits {
				if limb != decimalLimbBase-1 {
					allNines = false
				}
				position += decimalLimbDigits
				continue
			}
			for range span {
				q := limb / 10
				digit := uint32(limb - q*10)
				limb = q
				switch {
				case position < cut-1:
					sticky = sticky || digit != 0
				case position == cut-1:
					guard = digit
				case position == cut:
					retainedLow = digit
				}
				if position >= cut && digit != 9 {
					allNines = false
				}
				position++
			}
		}
	}
	inexact := guard != 0 || sticky
	if ctx.rounding == Exact && inexact {
		return contextExactRefusal(op)
	}
	up := cut > 0 && contextRoundUp(ctx.rounding, p.negative, guard, sticky, retainedLow)
	carryTop := up && allNines
	exponent, valid := contextExponentAdd(p.ideal, cut)
	if !valid {
		return contextFailure(op, ErrExponentRange)
	}
	n := retained
	if carryTop {
		if retained < precision {
			n++
		} else {
			exponent++
		}
	}
	if n == 0 {
		n = 1
	}
	zero := retained == 0 && !up
	events := Conditions(0)
	if cut > 0 {
		events |= Rounded
	}
	if inexact {
		events |= Inexact | roundingDirection(up, p.negative)
	}
	if ctx.guarded() {
		if !zero && (exponent > int64(ctx.emax) || n > uint64(int64(ctx.emax)-exponent+1)) {
			return contextOverflow(p.base, p.negative, ctx, budget, op)
		}
		if tiny {
			events |= Subnormal
			if inexact {
				events |= Underflow
			}
		}
	}
	if exponent < math.MinInt32 || exponent > math.MaxInt32 {
		return contextFailure(op, ErrExponentRange)
	}
	if err := budget.checkDigits(op, n, true); err != nil {
		return Decimal{}, 0, err
	}
	if !contextFinalWork(p.base, n, budget.MaxWork) {
		return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
	}
	if zero {
		return contextOutcome(zeroDecimal(int32(exponent)), events, ctx.traps, op)
	}
	count, err := arithmeticLimbCount(n, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	if n <= 38 {
		var inline [3]uint64
		out := inline[:count]
		if !contextWrite(out, &p, length, cut, n, up, carryTop) {
			return contextFailure(op, ErrInsufficientStorage)
		}
		return contextOutcome(publishInlineArithmetic(out, int32(exponent), p.negative), events, ctx.traps, op)
	}
	if err := publishAllocCheck(budget, n, uint64(count), op); err != nil {
		return Decimal{}, 0, err
	}
	if count <= slowStackLimbs {
		var scratch [slowStackLimbs]uint64
		out := scratch[:count]
		if !contextWrite(out, &p, length, cut, n, up, carryTop) {
			return contextFailure(op, ErrInsufficientStorage)
		}
		return contextOutcome(publishScratch(out, int32(exponent), p.negative), events, ctx.traps, op)
	}
	out := make([]uint64, count)
	if !contextWrite(out, &p, length, cut, n, up, carryTop) {
		return contextFailure(op, ErrInsufficientStorage)
	}
	return contextOutcome(publishOwned(out, int32(exponent), p.negative), events, ctx.traps, op)
}

func contextExactZero(p *contextPlan, budget limits, op string) (Decimal, Conditions, error) {
	if p.ideal < math.MinInt32 || p.ideal > math.MaxInt32 {
		return contextFailure(op, ErrExponentRange)
	}
	if err := budget.checkDigits(op, 1, true); err != nil {
		return Decimal{}, 0, err
	}
	if !contextFinalWork(p.base, 1, budget.MaxWork) {
		return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
	}
	return zeroDecimal(int32(p.ideal)), 0, nil
}

func contextWrite(out []uint64, p *contextPlan, length, cut, n uint64, up, carryTop bool) bool {
	if carryTop {
		place := n - 1
		out[place/decimalLimbDigits] = pow10Words[place%decimalLimbDigits]
		return true
	}
	stream := contextGroupStream{plan: p}
	if cut == 0 {
		for i := range out {
			limb, ok := stream.next()
			if !ok {
				return false
			}
			out[i] = limb
		}
		return true
	}
	whole, part := cut/decimalLimbDigits, int(cut%decimalLimbDigits)
	totalGroups := min(p.groups, digitLimbs(length))
	if part == 0 {
		for i := range totalGroups {
			limb, ok := stream.next()
			if !ok {
				return false
			}
			if i >= whole && int(i-whole) < len(out) {
				out[i-whole] = limb
			}
		}
	} else {
		scale := pow10Words[decimalLimbDigits-part]
		var prevHi uint64
		outIdx := 0
		for i := range totalGroups {
			limb, ok := stream.next()
			if !ok {
				return false
			}
			if i < whole {
				continue
			}
			pHi, pLo := bits.Mul64(limb, scale)
			hi, lo := limbs.DivBase128(pHi, pLo)
			if i > whole && outIdx < len(out) {
				out[outIdx] = prevHi + lo
				outIdx++
			}
			prevHi = hi
		}
		if prevHi != 0 && outIdx < len(out) {
			out[outIdx] = prevHi
		}
	}
	if up {
		carry := true
		for i := range out {
			if out[i]++; out[i] < decimalLimbBase {
				carry = false
				break
			}
			out[i] = 0
		}
		return !carry
	}
	return true
}

func contextOverflow(base uint64, negative bool, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	n := uint64(ctx.precision)
	if err := budget.checkDigits(op, n, true); err != nil {
		return Decimal{}, 0, err
	}
	if !contextFinalWork(base, n, budget.MaxWork) {
		return Decimal{}, 0, budgetError(op, AxisWork, budget.MaxWork)
	}
	count, err := arithmeticLimbCount(n, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	exponent := int32(int64(ctx.emax) - int64(ctx.precision) + 1)
	events := Overflow | Inexact | Rounded | roundingDirection(false, negative)
	fill := func(out []uint64) {
		for i := range out {
			out[i] = decimalLimbBase - 1
		}
		width := 1 + (n-1)%decimalLimbDigits
		if width < decimalLimbDigits {
			out[len(out)-1] = pow10Words[width] - 1
		}
	}
	if n <= 38 {
		var inline [3]uint64
		out := inline[:count]
		fill(out)
		return contextOutcome(publishInlineArithmetic(out, exponent, negative), events, ctx.traps, op)
	}
	if err := publishAllocCheck(budget, n, uint64(count), op); err != nil {
		return Decimal{}, 0, err
	}
	if count <= slowStackLimbs {
		var scratch [slowStackLimbs]uint64
		out := scratch[:count]
		fill(out)
		return contextOutcome(publishScratch(out, exponent, negative), events, ctx.traps, op)
	}
	out := make([]uint64, count)
	fill(out)
	return contextOutcome(publishOwned(out, exponent, negative), events, ctx.traps, op)
}
