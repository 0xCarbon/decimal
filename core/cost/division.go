// SPDX-License-Identifier: Apache-2.0

package cost

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/limbs"
)

func divBZScratchBytes(t *costTally, un, vn uint64) uint64 {
	if vn < 24 || un < vn+12 || un > math.MaxInt/8 || vn > math.MaxInt/8 {
		return 0
	}
	need := uint64(limbs.DivModScratch(int(un), int(vn)))
	if need <= limbsStackScratch {
		return 0
	}
	return allocBound(t, t.mul(8, need))
}

func sqrtRemScratchBytes(t *costTally, tn uint64) uint64 {
	if tn <= 2 || tn > math.MaxInt/8 {
		return 0
	}
	need := uint64(limbs.SqrtRemScratch(int(tn)))
	if need <= limbsStackScratch {
		return 0
	}
	return allocBound(t, t.mul(8, need))
}

func powMulScratchBytes(t *costTally, maxLimbs, baseLimbs uint64) uint64 {
	half := maxLimbs / 2
	if half <= 180 || maxLimbs > math.MaxInt/8 || baseLimbs > math.MaxInt/8 {
		return 0
	}
	need := uint64(max(limbs.SqrScratch(int(half)), limbs.MulScratch(int(maxLimbs), int(baseLimbs))))
	if need <= limbsStackScratch {
		return 0
	}
	return allocBound(t, t.mul(8, need))
}

type divPath uint8

const (
	divTiny divPath = iota
	divHighZero
	divDivide
)

type divPlan struct {
	path   divPath
	k      int64
	dn     uint64
	reads  uint64
	charge uint64
	ok     bool
}

type divSource struct {
	dx, dy uint64
	ideal  int64
}

func divUnlimitedTarget(dy uint64, ideal int64) (t int64, kMax uint64, code ErrorCode) {
	kMax, ok := checkedMul(dy, 3322)
	if !ok {
		return 0, 0, ErrInsufficientStorage
	}
	kMax = (kMax + 999) / 1000
	if ideal < math.MinInt32 || kMax > uint64(math.MaxInt64/2) || ideal-int64(kMax) > math.MaxInt32 {
		return 0, 0, ErrExponentRange
	}
	return ideal - int64(kMax), kMax, 0
}

func divContextTarget(dx, dy uint64, ideal int64, ctx arith.ContextSpec) (tPrime, etiny int64) {
	precision := int64(ctx.Precision)
	tPrime = int64(dx) - int64(dy) + ideal - precision
	if ctx.Guarded {
		etiny = int64(ctx.Emin) - (precision - 1)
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
		p.dn, ok = checkedAdd(s.dx, uint64(k))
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
	loop, ok1 := checkedMul(tn-n+1, n+1)
	loop, ok2 := checkedMul(loop, 2)
	norm, ok3 := checkedSum(tn, n, 1)
	norm, ok4 := checkedMul(norm, 2)
	p.charge, ok = checkedSum(loop, norm, base)
	p.ok = ok && ok1 && ok2 && ok3 && ok4
	return p
}

func (s *divSource) divScratch(p divPlan) (num, den, quot uint64) {
	tn, n := digitLimbs(p.dn), digitLimbs(s.dy)
	num, den = max(tn, n)+1, n
	if tn >= n {
		quot = tn - n + 2
	} else {
		quot = 2
	}
	return num, den, quot
}

func (s *divSource) scratchTotal(p divPlan) uint64 {
	if p.path != divDivide {
		return 2
	}
	n, d, q := s.divScratch(p)
	return n + d + q
}

func (s *divSource) exactProbe(p divPlan, target int64) (divPlan, int64, bool) {
	if !p.ok || p.path != divDivide || p.k < 0 || p.dn < s.dy {
		return divPlan{}, 0, false
	}
	k, ok := checkedMul(s.dy, 3322)
	if ok {
		k, ok = checkedAdd(k, 999)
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

func (s *divSource) probeResultDigits(p divPlan, ctx *arith.ContextSpec) uint64 {
	n := uint64(1)
	if p.dn >= s.dy {
		n = p.dn - s.dy + 1
	}
	if ctx.Guarded && ctx.Rounding != arith.Exact {
		adjusted, ok := subInt64(s.ideal, int64(s.dy)-int64(s.dx))
		if !ok || adjusted > int64(ctx.Emax) {
			return uint64(ctx.Precision)
		}
	}
	return min(n, uint64(ctx.Precision))
}

func divEstimate(dx, dy uint64, ideal, t int64, admitDigits, nmax uint64) (Cost, error) {
	return divEstimateWithProbe(dx, dy, ideal, t, admitDigits, nmax, nil)
}

func divEstimateWithProbe(dx, dy uint64, ideal, target int64, admitDigits, nmax uint64, ctx *arith.ContextSpec) (Cost, error) {
	s := divSource{dx: dx, dy: dy, ideal: ideal}
	p := s.plan(target)
	if !p.ok {
		return estimateError(ErrInsufficientStorage)
	}
	var t2 costTally
	n, d, q := uint64(0), uint64(0), uint64(2)
	if p.path == divDivide {
		n, d, q = s.divScratch(p)
	}
	total := t2.add(n, d, q)
	var probeHeap uint64
	probeAdmitted := false
	if ctx != nil {
		if trial, _, ok := s.exactProbe(p, target); ok {
			probeTotal := s.scratchTotal(trial)
			probeAdmitted = divAdmitted(probeTotal, s.probeResultDigits(trial, ctx))
			if probeAdmitted {
				if probeTotal > divStackLimbs {
					probeHeap = allocBound(&t2, t2.mul(8, probeTotal))
				}
				if trial.path == divDivide {
					probeHeap = t2.add(probeHeap, divBZScratchBytes(&t2, digitLimbs(trial.dn), digitLimbs(dy)))
				}
			}
		}
	}
	if t2.overflow || !divAdmitted(total, admitDigits) && !probeAdmitted {
		return estimateError(ErrInsufficientStorage)
	}
	work, ok := contextFinalCharge(p.charge, nmax)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	var heap uint64
	if total > divStackLimbs {
		heap = allocBound(&t2, t2.mul(8, total))
	}
	if p.path == divDivide {
		heap = t2.add(heap, divBZScratchBytes(&t2, digitLimbs(p.dn), digitLimbs(dy)))
	}
	count := digitLimbs(nmax)
	heap = t2.add(probeHeap, heap, publishBytes(&t2, nmax, count))
	return finishCost(&t2, Cost{WorkUnits: work, Digits: nmax, HeapBytes: heap})
}

func divZeroEstimate(x, y Shape) (Cost, error, bool) {
	switch {
	case y.Digits == 0 && x.Digits == 0:
		c, err := estimateError(ErrDivisionUndefined)
		return c, err, true
	case y.Digits == 0:
		c, err := estimateError(ErrDivisionByZero)
		return c, err, true
	case x.Digits == 0:
		if ideal := int64(x.Exponent) - int64(y.Exponent); ideal < math.MinInt32 || ideal > math.MaxInt32 {
			c, err := estimateError(ErrExponentRange)
			return c, err, true
		}
		return Cost{WorkUnits: 4, Digits: 1}, nil, true
	}
	return Cost{}, nil, false
}

func estimateDivExact(x, y Shape) (Cost, error) {
	if c, err, zero := divZeroEstimate(x, y); zero {
		return c, err
	}
	dx, dy := max(x.Digits, 1), max(y.Digits, 1)
	ideal := int64(x.Exponent) - int64(y.Exponent)
	t, kMax, code := divUnlimitedTarget(dy, ideal)
	if code != 0 {
		return estimateError(code)
	}
	var tally costTally
	dn := tally.add(dx, kMax)
	if tally.overflow {
		return estimateError(ErrInsufficientStorage)
	}
	nmax := uint64(1)
	if dn >= dy {
		nmax = dn - dy + 1
	}
	return divEstimate(dx, dy, ideal, t, dn, nmax)
}

// EstimateDivToExponent bounds division of x by y rounded to target exponent.
func EstimateDivToExponent(x, y Shape, target int32) (Cost, error) {
	if y.Digits == 0 {
		c, err, _ := divZeroEstimate(x, y)
		return c, err
	}
	if x.Digits == 0 {
		return Cost{WorkUnits: 4, Digits: 1}, nil
	}
	dx, dy := max(x.Digits, 1), max(y.Digits, 1)
	ideal := int64(x.Exponent) - int64(y.Exponent)
	s := divSource{dx: dx, dy: dy, ideal: ideal}
	p := s.plan(int64(target))
	nmax := uint64(1)
	if p.path == divDivide && p.dn >= dy {
		nmax = p.dn - dy + 2
	}
	return divEstimate(dx, dy, ideal, int64(target), nmax, nmax)
}

// EstimateDiv bounds division of x by y under ctx (precision 0 is exact Div).
func EstimateDiv(x, y Shape, ctx arith.ContextSpec) (Cost, error) {
	if ctx.Precision == 0 {
		return estimateDivExact(x, y)
	}
	if c, err, zero := divZeroEstimate(x, y); zero {
		return c, err
	}
	dx, dy := max(x.Digits, 1), max(y.Digits, 1)
	ideal := int64(x.Exponent) - int64(y.Exponent)
	tPrime, _ := divContextTarget(dx, dy, ideal, ctx)
	p := uint64(ctx.Precision)
	return divEstimateWithProbe(dx, dy, ideal, tPrime, p+1, p, &ctx)
}

// --- Integer division (Quo / Rem / RemNear) ---

type intDivOp uint8

const (
	intDivQuo intDivOp = iota
	intDivRem
	intDivRemNear
)

type intDivShape struct {
	dx, dy uint64
	ex, ey int32
}

func (s intDivShape) k() int64     { return int64(s.ex) - int64(s.ey) }
func (s intDivShape) delta() int64 { return int64(s.dx) + int64(s.ex) - int64(s.dy) - int64(s.ey) }

type intDivPlan struct {
	c     uint64
	nEnv  uint64
	arena uint64
	ok    bool
}

func intDivStoredRange(t int64, ctx arith.ContextSpec) bool {
	if !ctx.Guarded {
		return true
	}
	etiny := int64(ctx.Emin) - (int64(ctx.Precision) - 1)
	return t >= etiny && t <= int64(ctx.Emax)
}

func intDivPrecharge(dx, dy uint64, xZero bool) (uint64, bool) {
	if xZero {
		return 1, true
	}
	return checkedSum(dx, dy, 1)
}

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

func divideLimbsCharge(u, v uint64) (uint64, bool) {
	loop, ok1 := checkedMul(u-v+1, v+1)
	loop, ok2 := checkedMul(loop, 2)
	norm, ok3 := checkedSum(u, v, 1)
	norm, ok4 := checkedMul(norm, 2)
	sum, ok5 := checkedAdd(loop, norm)
	return sum, ok1 && ok2 && ok3 && ok4 && ok5
}

func (s intDivShape) modularCharge() (c, arena uint64, ok bool) {
	np := tariffTiles(s.dy + 1)
	dh, ok1 := divideLimbsCharge(np+1, np)
	ds, ok2 := divideLimbsCharge(2*np, np)
	muH, ok3 := checkedSum(2*np, 1, dh)
	sq, ok4 := checkedMul(np, np)
	muS, ok5 := checkedSum(sq, 3*np, ds)
	horner, ok6 := checkedMul(tariffTiles(s.dx), muH)
	perBit, ok7 := checkedAdd(muS, muH)
	bitsTerm, ok8 := checkedMul(uint64(bits.Len64(uint64(s.k()))), perBit)
	c, ok9 := checkedSum(horner, bitsTerm, muS, 8*np, 4)
	physNP := digitLimbs(s.dy + 1)
	return c, 7*physNP + 4, ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 && ok8 && ok9
}

func planIntDiv(op intDivOp, s intDivShape, qZero bool, q uint64) intDivPlan {
	k := s.k()
	if qZero {
		if op == intDivQuo {
			return intDivPlan{nEnv: 1, ok: true}
		}
		var pad uint64
		nEnv := s.dx
		if k > 0 {
			pad = s.dx
			nEnv = s.dx + uint64(k)
		}
		if op == intDivRemNear && s.delta() >= -1 {
			var sx, sy uint64
			if k >= 0 {
				sx = uint64(k)
			} else {
				sy = uint64(-k)
			}
			l := max(s.dx+sx, s.dy+sy)
			c, ok := checkedSum(4*s.dx, 4*s.dy, pad)
			return intDivPlan{c: c, nEnv: max(l, nEnv), arena: digitLimbs(l), ok: ok}
		}
		return intDivPlan{c: pad, nEnv: nEnv, ok: true}
	}
	kp, s0, ok := s.kernelPlan()
	if op == intDivQuo {
		return intDivPlan{c: kp.charge, nEnv: q, arena: s0, ok: ok}
	}
	n := tariffTiles(s.dy)
	physN := digitLimbs(s.dy)
	if k < 0 {
		j := uint64(-k)
		c, okC := checkedSum(kp.charge, 3*j, 6*(n+1))
		return intDivPlan{c: c, nEnv: min(s.dx, s.dy+j), arena: s0 + physN + 1, ok: ok && okC}
	}
	cs, okS := checkedAdd(kp.charge, 6*(n+1))
	okS = okS && ok
	cm, am, okM := s.modularCharge()
	switch {
	case okS && (!okM || cs <= cm):
		return intDivPlan{c: cs, nEnv: s.dy, arena: s0 + physN + 1, ok: true}
	case okM:
		return intDivPlan{c: cm, nEnv: s.dy, arena: am, ok: true}
	}
	return intDivPlan{}
}

func intDivWork(b, c, n uint64) (uint64, bool) {
	bc, ok := checkedAdd(b, c)
	if !ok {
		return 0, false
	}
	return contextFinalCharge(bc, n)
}

func intDivPathCost(plan intDivPlan, b uint64) (Cost, error) {
	if !plan.ok || !divAdmitted(plan.arena, plan.nEnv) {
		return Cost{}, ErrInsufficientStorage
	}
	w, ok := intDivWork(b, plan.c, plan.nEnv)
	if !ok {
		return Cost{}, ErrInsufficientStorage
	}
	var t costTally
	var heap uint64
	if plan.arena > divStackLimbs {
		heap = allocBound(&t, t.mul(8, plan.arena))
	}
	heap = t.add(heap, publishBytes(&t, plan.nEnv, digitLimbs(plan.nEnv)))
	if t.overflow {
		return Cost{}, ErrInsufficientStorage
	}
	return Cost{WorkUnits: w, Digits: plan.nEnv, HeapBytes: heap}, nil
}

func estimateIntDiv(x, y Shape, ctx arith.ContextSpec, op intDivOp) (Cost, error) {
	switch {
	case y.Digits == 0 && x.Digits == 0:
		return estimateError(ErrDivisionUndefined)
	case y.Digits == 0:
		return estimateError(ErrDivisionByZero)
	}
	t := int64(min(x.Exponent, y.Exponent))
	if op == intDivQuo {
		t = 0
	}
	if x.Digits == 0 {
		if !intDivStoredRange(t, ctx) {
			return estimateError(ErrInvalidOperation)
		}
		return Cost{WorkUnits: 4, Digits: 1}, nil
	}
	if x.Digits > 1<<62 || y.Digits > 1<<62 {
		return estimateError(ErrInsufficientStorage)
	}
	s := intDivShape{dx: x.Digits, dy: y.Digits, ex: x.Exponent, ey: y.Exponent}
	delta := s.delta()
	p := int64(ctx.Precision)
	if p != 0 && delta > p {
		return estimateError(ErrDivisionImpossible)
	}
	b, ok := intDivPrecharge(s.dx, s.dy, false)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	if !intDivStoredRange(t, ctx) || ctx.Guarded && op == intDivQuo && delta >= 1 && delta-1 > int64(ctx.Emax) {
		if p == 0 || delta < p {
			return estimateError(ErrInvalidOperation)
		}
		var tally costTally
		return Cost{WorkUnits: b, HeapBytes: allocBound(&tally, errorBytes)}, nil
	}
	var zeroCost, quotientCost Cost
	var zeroErr, quotientErr error = ErrInsufficientStorage, ErrInsufficientStorage
	if delta <= 0 {
		zeroCost, zeroErr = intDivPathCost(planIntDiv(op, s, true, 1), b)
	}
	if delta >= 0 {
		q := uint64(delta) + 1
		if p != 0 {
			q = min(q, uint64(p))
		}
		plan := planIntDiv(op, s, false, q)
		if p != 0 && delta == p && (!plan.ok || !divAdmitted(plan.arena, plan.nEnv)) {
			var tally costTally
			return Cost{WorkUnits: b, HeapBytes: allocBound(&tally, errorBytes)}, nil
		}
		quotientCost, quotientErr = intDivPathCost(plan, b)
	}
	switch {
	case zeroErr == nil && quotientErr == nil:
		return zeroCost.Max(quotientCost), nil
	case zeroErr == nil:
		return zeroCost, nil
	case quotientErr == nil:
		return quotientCost, nil
	}
	return estimateError(ErrInsufficientStorage)
}

// EstimateQuo bounds integer quotient trunc(x/y) under ctx.
func EstimateQuo(x, y Shape, ctx arith.ContextSpec) (Cost, error) {
	return estimateIntDiv(x, y, ctx, intDivQuo)
}

// EstimateRem bounds truncated-quotient remainder under ctx.
func EstimateRem(x, y Shape, ctx arith.ContextSpec) (Cost, error) {
	return estimateIntDiv(x, y, ctx, intDivRem)
}

// EstimateRemNear bounds nearest-even-quotient remainder under ctx.
func EstimateRemNear(x, y Shape, ctx arith.ContextSpec) (Cost, error) {
	return estimateIntDiv(x, y, ctx, intDivRemNear)
}

// --- Square root ---

func sqrtIterations(r uint64) uint64 {
	j := uint64(0)
	for j < 60 && uint64(15)<<j < r {
		j++
	}
	return max(1, j) + 3
}

func sqrtCharge(n, r uint64) (uint64, bool) {
	s := divSource{dx: 2 * r, dy: r}
	p := s.plan(0)
	loop, ok1 := checkedMul(sqrtIterations(r), p.charge)
	t := 1 + (r-1)/9
	square, ok2 := checkedMul(t, t)
	total, ok3 := checkedSum(n, loop, square)
	return total, p.ok && r <= math.MaxUint64/4 && ok1 && ok2 && ok3
}

type sqrtLayout struct {
	n, u, w uint64
}

func newSqrtLayout(s, r uint64) sqrtLayout {
	tn, tr := digitLimbs(s), digitLimbs(r)
	return sqrtLayout{
		n: tn + 1,
		u: max(tn+1, tr+2, 2*tr),
		w: max(tn-tr+1, tr+2),
	}
}

func (l sqrtLayout) total() (uint64, bool) {
	twice, ok1 := checkedMul(l.w, 2)
	total, ok2 := checkedSum(l.n, l.u, twice)
	return total, ok1 && ok2
}

type sqrtPlan struct {
	k    int64
	s, r uint64
}

func newSqrtPlan(dx uint64, k int64) sqrtPlan {
	p := sqrtPlan{k: k}
	if k < 0 && uint64(-k) >= dx {
		return p
	}
	if k >= 0 {
		p.s = dx + uint64(k)
	} else {
		p.s = dx - uint64(-k)
	}
	p.r = (p.s + 1) / 2
	return p
}

func sqrtContextTarget(dx uint64, e int32, ctx *arith.ContextSpec) (tPrime, etiny int64) {
	precision := int64(ctx.Precision)
	sum := int64(dx) + int64(e) - 2*precision - 1
	tPrime = sum >> 1
	if ctx.Guarded {
		etiny = int64(ctx.Emin) - (precision - 1)
		tPrime = max(tPrime, etiny)
	}
	return tPrime, etiny
}

func sqrtEstimate(work, s, r, n, admit uint64) (Cost, error) {
	var t costTally
	total, ok := newSqrtLayout(s, r).total()
	if !ok || !divAdmitted(total, admit) {
		return estimateError(ErrInsufficientStorage)
	}
	var heap uint64
	if total > sqrtStackLimbs {
		heap = allocBound(&t, t.mul(8, total))
	}
	heap = t.add(heap, sqrtRemScratchBytes(&t, digitLimbs(s)))
	if !limbCountOK(n) {
		return estimateError(ErrInsufficientStorage)
	}
	heap = t.add(heap, publishBytes(&t, n, digitLimbs(n)))
	return finishCost(&t, Cost{WorkUnits: work, Digits: n, HeapBytes: heap})
}

func estimateSqrtExact(x Shape) (Cost, error) {
	if x.Digits != 0 && x.Negative {
		return estimateError(ErrInvalidOperation)
	}
	if x.Digits == 0 {
		return Cost{WorkUnits: 1, Digits: 1}, nil
	}
	d := x.Digits
	if x.Exponent%2 != 0 {
		d++
	}
	p := newSqrtPlan(d, 0)
	charge, ok := sqrtCharge(p.s, p.r)
	if d < x.Digits || !ok {
		return estimateError(ErrInsufficientStorage)
	}
	return sqrtEstimate(charge, p.s, p.r, p.r, p.r)
}

// EstimateSqrt bounds square root of x under ctx (precision 0 is exact Sqrt).
func EstimateSqrt(x Shape, ctx arith.ContextSpec) (Cost, error) {
	if ctx.Precision == 0 {
		return estimateSqrtExact(x)
	}
	if x.Digits != 0 && x.Negative {
		return estimateError(ErrInvalidOperation)
	}
	if x.Digits == 0 {
		return Cost{WorkUnits: 4, Digits: 1}, nil
	}
	p := uint64(ctx.Precision)
	charge, ok := sqrtCharge(x.Digits, p+1)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	work, ok := contextFinalCharge(charge, p)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	tPrime, _ := sqrtContextTarget(x.Digits, x.Exponent, &ctx)
	plan := newSqrtPlan(x.Digits, int64(x.Exponent)-2*tPrime)
	if plan.s == 0 {
		var t costTally
		return finishCost(&t, Cost{WorkUnits: work, Digits: p, HeapBytes: publishBytes(&t, p, digitLimbs(p))})
	}
	return sqrtEstimate(work, plan.s, plan.r, p, p+1)
}

// --- Integer power ---

func powMagnitude(n int32) uint64 {
	if n < 0 {
		return uint64(-int64(n))
	}
	return uint64(n)
}

const powLog10Two = 5553023288523357132

func powLog2(y uint64, up bool) uint64 {
	var b uint64
	for range 62 {
		hi, lo := bits.Mul64(y, y)
		var bit uint64
		switch {
		case hi >= 1<<63:
			bit, y = 1, hi
			if up && lo != 0 {
				y++
			}
		case up:
			v, carry := bits.Add64(hi<<1|lo>>63, 0, 0)
			if lo<<1 != 0 {
				v, carry = bits.Add64(v, 1, 0)
			}
			if carry != 0 {
				bit, y = 1, 1<<63
			} else {
				y = v
			}
		default:
			y = hi<<1 | lo>>63
		}
		b = b<<1 | bit
	}
	return b
}

type powLog struct {
	lo, hi uint64
	one    bool
}

func powLog10(m uint64, up bool) (uint64, bool) {
	j := uint(0)
	for j < 3 && m >= uint64(2)<<j*1_000_000_000_000_000_000 {
		j++
	}
	q, r := bits.Div64(m>>(1+j), m<<(63-j), 1_000_000_000_000_000_000)
	if up && r != 0 {
		q++
	}
	frac := powLog2(q, up)
	if up {
		frac++
	}
	l2 := uint64(j)<<62 + frac
	c := uint64(powLog10Two)
	if up {
		c++
	}
	hi, lo := bits.Mul64(l2, c)
	if hi>>62 != 0 {
		return 0, true
	}
	v := hi<<2 | lo>>62
	if up && lo<<2 != 0 {
		if v == math.MaxUint64 {
			return 0, true
		}
		v++
	}
	return v, false
}

func newPowLog(m uint64, exact bool) powLog {
	lo, _ := powLog10(m, false)
	if !exact {
		m++
	}
	hi, one := powLog10(m, true)
	return powLog{lo: lo, hi: hi, one: one}
}

func (l powLog) digits(d, k uint64) (lo, hi uint64, ok bool) {
	if k == 0 {
		return 1, 1, true
	}
	capVal, ok1 := checkedMul(k, d)
	if !ok1 || capVal > math.MaxInt64/4 {
		return 0, 0, false
	}
	base := capVal - k
	f, _ := bits.Mul64(k, l.lo)
	lo = base + f + 1
	hi = capVal
	if !l.one {
		g, _ := bits.Mul64(k, l.hi)
		hi = base + g + 1
	}
	return lo, hi, true
}

type powPlan struct {
	charge, limbs uint64
	lo, hi        uint64
	ok            bool
}

func powStepCharge(a, b uint64) (uint64, bool) {
	ta, tb := tariffTiles(a), tariffTiles(b)
	tiles, ok1 := checkedMul(ta, tb)
	total, ok2 := checkedSum(tiles, a, b)
	return total, ok1 && ok2
}

func newPowPlan(l powLog, d, m uint64) powPlan {
	p := powPlan{limbs: digitLimbs(d), ok: true}
	td := digitLimbs(d)
	k := uint64(1)
	for i := bits.Len64(m) - 2; i >= 0; i-- {
		_, h, _ := l.digits(d, k)
		sq, ok2 := powStepCharge(h, h)
		var ok bool
		p.charge, ok = checkedSum(p.charge, sq)
		p.ok = p.ok && ok && ok2
		p.limbs = max(p.limbs, 2*digitLimbs(h))
		k *= 2
		if m>>uint(i)&1 == 1 {
			_, h, _ = l.digits(d, k)
			mul, ok2 := powStepCharge(h, d)
			p.charge, ok = checkedSum(p.charge, mul)
			p.ok = p.ok && ok && ok2
			p.limbs = max(p.limbs, digitLimbs(h)+td)
			k++
		}
	}
	var ok bool
	p.lo, p.hi, ok = l.digits(d, m)
	p.ok = p.ok && ok
	return p
}

func newPowPlanBound(l powLog, d, mMax uint64) powPlan {
	p := powPlan{limbs: digitLimbs(d), ok: true}
	td := digitLimbs(d)
	for i := bits.Len64(mMax) - 2; i >= 0; i-- {
		_, hs, ok1 := l.digits(d, mMax>>uint(i+1))
		_, hm, ok2 := l.digits(d, mMax>>uint(i))
		sq, ok3 := powStepCharge(hs, hs)
		mul, ok4 := powStepCharge(hm, d)
		var ok5 bool
		p.charge, ok5 = checkedSum(p.charge, sq, mul)
		p.ok = p.ok && ok1 && ok2 && ok3 && ok4 && ok5
		p.limbs = max(p.limbs, 2*digitLimbs(hs), digitLimbs(hm)+td)
	}
	var ok bool
	p.lo, p.hi, ok = l.digits(d, mMax)
	p.ok = p.ok && ok
	return p
}

func powPredicateSteps(five bool) (base, q, step uint64) {
	if five {
		return 5, 244_140_625, 12
	}
	return 2, 1 << 29, 29
}

func powPredicateMax(d uint64, five bool) uint64 {
	if five {
		return d/1000*1431 + d%1000*1431/1000
	}
	return d/1000*3322 + d%1000*3322/1000
}

func powPredicateCharge(d uint64, five bool) (uint64, bool) {
	_, _, step := powPredicateSteps(five)
	return checkedMul(tariffTiles(d), 1+powPredicateMax(d, five)/step)
}

func powGuard(m uint64) uint64 {
	g := uint64(0)
	for p := uint64(1); p < 2*m; p *= 10 {
		g++
	}
	return g + 2
}

func powDivCharge(dy, p uint64) (uint64, bool) {
	n := tariffTiles(dy)
	tn := tariffTiles(dy + p + 1)
	base, ok1 := checkedSum(dy+p+1, dy, 1)
	loop, ok2 := checkedMul((p+9)/9+1, n+1)
	loop, ok3 := checkedMul(loop, 2)
	norm, ok4 := checkedMul(tn+n+1, 2)
	total, ok5 := checkedSum(base, loop, norm)
	return total, ok1 && ok2 && ok3 && ok4 && ok5 && dy+p+1 > dy
}

func powDivLimbs(dy, p uint64) (num, den, quot uint64) {
	tn := digitLimbs(dy + p + 1)
	return tn + 1, digitLimbs(dy), tn + 1
}

func powLevelCharge(w, m, p uint64, reciprocal bool) (uint64, bool) {
	tw := tariffTiles(w)
	product, ok1 := checkedMul(tw, tw)
	product, ok2 := checkedSum(product, w, w)
	steps, ok3 := checkedMul(4, uint64(bits.Len64(m-1)))
	charge, ok4 := checkedMul(steps, product)
	ok := ok1 && ok2 && ok3 && ok4
	if reciprocal {
		div, ok5 := powDivCharge(w, p)
		div, ok6 := checkedMul(div, 2)
		charge, ok = checkedSum(charge, div)
		ok = ok && ok5 && ok6
	}
	return charge, ok
}

func powLevelLimbs(w, p uint64, reciprocal bool) uint64 {
	tw := digitLimbs(w)
	total := 4*(tw+1) + 2*tw + 1
	if reciprocal {
		num, den, quot := powDivLimbs(w, p)
		total += num + den + 2*quot
	}
	return total
}

func powExactLimbs(plan powPlan, strip, pad, p uint64, reciprocal bool) uint64 {
	total := 2*(plan.limbs+1) + strip
	if reciprocal {
		num, den, quot := powDivLimbs(plan.hi, p)
		return total + num + den + quot
	}
	return total + digitLimbs(pad) + 1
}

func powZeroEstimate(x Shape, n int32, work uint64) (Cost, error) {
	if n < 0 {
		return estimateError(ErrDivisionByZero)
	}
	if e := int64(n) * int64(x.Exponent); e < math.MinInt32 || e > math.MaxInt32 {
		return estimateError(ErrExponentRange)
	}
	return Cost{WorkUnits: work, Digits: 1}, nil
}

func divScratchCost(t *costTally, limbs uint64) uint64 {
	if limbs <= divStackLimbs {
		return 0
	}
	return allocBound(t, t.mul(8, limbs))
}

func powScratchBytes(t *costTally, limbs uint64) uint64 {
	if limbs <= powStackLimbs {
		return 0
	}
	return allocBound(t, t.mul(8, limbs))
}

func estimatePowExact(x Shape, n int32) (Cost, error) {
	switch {
	case n == 0:
		return Cost{WorkUnits: 1, Digits: 1}, nil
	case x.Digits == 0:
		return powZeroEstimate(x, n, 1)
	case n == 1:
		return EstimateRoundToPrecision(x, arith.ContextSpec{})
	case n == -1:
		return estimateDivExact(Shape{Digits: 1}, x)
	}
	m, d := powMagnitude(n), x.Digits
	var t costTally
	if n > 0 {
		if e := int64(m) * int64(x.Exponent); e < math.MinInt32 || e > math.MaxInt32 {
			return estimateError(ErrExponentRange)
		}
		plan := newPowPlan(powLog{one: true}, d, m)
		total := t.add(t.mul(2, plan.limbs+1), digitLimbs(d))
		if !plan.ok || t.overflow || !divAdmitted(total, plan.hi) {
			return estimateError(ErrInsufficientStorage)
		}
		heap := powScratchBytes(&t, total)
		heap = t.add(heap, powMulScratchBytes(&t, plan.limbs+1, digitLimbs(d)), publishBytes(&t, plan.hi, digitLimbs(plan.hi)))
		return finishCost(&t, Cost{WorkUnits: t.add(plan.charge, tariffTiles(d)), Digits: plan.hi, HeapBytes: heap})
	}
	var worst Cost
	for _, five := range []bool{false, true} {
		test, ok1 := powPredicateCharge(d, five)
		exponent, ok2 := checkedMul(powPredicateMax(d, five), m)
		base := uint64(5)
		if five {
			base = 2
		}
		plan := newPowPlanBound(newPowLog(base*1_000_000_000_000_000_000, true), 1, exponent)
		copyLimbs := digitLimbs(d)
		total := t.mul(2, plan.limbs+1)
		if !ok1 || !ok2 || !plan.ok || t.overflow || !divAdmitted(total, plan.hi) || !divAdmitted(copyLimbs, 0) {
			return estimateError(ErrInsufficientStorage)
		}
		heap := t.add(powScratchBytes(&t, copyLimbs), powScratchBytes(&t, total), powMulScratchBytes(&t, plan.limbs+1, 1), publishBytes(&t, plan.hi, digitLimbs(plan.hi)))
		worst = worst.Max(Cost{WorkUnits: t.add(tariffTiles(d), test, plan.charge), Digits: plan.hi, HeapBytes: heap})
	}
	return finishCost(&t, worst)
}

// EstimatePow bounds raising x to integer power n under ctx (precision 0 is exact Pow).
func EstimatePow(x Shape, n int32, ctx arith.ContextSpec) (Cost, error) {
	switch {
	case ctx.Precision == 0:
		return estimatePowExact(x, n)
	case n == 0:
		if ctx.Guarded && ctx.Emax < 0 {
			var t costTally
			work, ok := contextFinalCharge(1, uint64(ctx.Precision))
			if !ok {
				return estimateError(ErrInsufficientStorage)
			}
			p := uint64(ctx.Precision)
			return finishCost(&t, Cost{WorkUnits: work, Digits: p, HeapBytes: publishBytes(&t, p, digitLimbs(p))})
		}
		return Cost{WorkUnits: 4, Digits: 1}, nil
	case x.Digits == 0:
		return powZeroEstimate(x, n, 4)
	case n == 1:
		return EstimateRoundToPrecision(x, ctx)
	case n == -1:
		return EstimateDiv(Shape{Digits: 1}, x, ctx)
	}
	m, d, p := powMagnitude(n), x.Digits, uint64(ctx.Precision)
	reciprocal := n < 0
	var t costTally
	top := t.mul(m, d)
	work, heap := tariffTiles(d), uint64(0)
	for w := p + 1 + powGuard(m); w < top && !t.overflow; w = t.mul(w, 2) {
		level, ok := powLevelCharge(w, m, p, reciprocal)
		limbs := powLevelLimbs(w, p, reciprocal)
		if !ok || !reciprocal && !divAdmitted(limbs, p+1) {
			return estimateError(ErrInsufficientStorage)
		}
		work = t.add(work, level)
		heap = t.add(heap, powScratchBytes(&t, limbs))
	}
	plan := newPowPlan(powLog{one: true}, d, m)
	work = t.add(work, plan.charge)
	if reciprocal {
		div, ok := powDivCharge(plan.hi, p)
		if !ok {
			t.overflow = true
		}
		work = t.add(work, div)
	}
	limbs := powExactLimbs(plan, digitLimbs(d), p, p, reciprocal)
	if !plan.ok || t.overflow {
		return estimateError(ErrInsufficientStorage)
	}
	if reciprocal {
		power := t.add(t.mul(2, plan.limbs+1), digitLimbs(d))
		num, den, quot := powDivLimbs(plan.hi, p)
		division := t.add(num, den, quot)
		k := t.add(t.mul(plan.hi, 3322), 999) / 1000
		probeSource := divSource{dx: 1, dy: plan.hi}
		var probe, probeBZ uint64
		if k <= math.MaxInt64 {
			probePlan := probeSource.plan(-int64(k))
			if probePlan.ok {
				probe = probeSource.scratchTotal(probePlan)
				if probePlan.path == divDivide {
					probeBZ = divBZScratchBytes(&t, digitLimbs(probePlan.dn), digitLimbs(plan.hi))
				}
			}
		}
		divBZ := divBZScratchBytes(&t, digitLimbs(t.add(plan.hi, p, 1)), digitLimbs(plan.hi))
		heap = t.add(heap, powScratchBytes(&t, power), powMulScratchBytes(&t, plan.limbs+1, digitLimbs(d)), divScratchCost(&t, division), divBZ, divScratchCost(&t, probe), probeBZ)
	} else {
		if !divAdmitted(limbs, p+1) {
			return estimateError(ErrInsufficientStorage)
		}
		heap = t.add(heap, powScratchBytes(&t, limbs), powMulScratchBytes(&t, plan.limbs+1, digitLimbs(d)))
	}
	heap = t.add(heap, publishBytes(&t, p, digitLimbs(p)))
	work, ok := contextFinalCharge(work, p)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	return finishCost(&t, Cost{WorkUnits: work, Digits: p, HeapBytes: heap})
}
