// SPDX-License-Identifier: Apache-2.0

package cost

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/limbs"
)

const limbsStackScratch = 512 // 4 KB stack cap in core/limbs

func mulScratchBytes(t *costTally, na, nb uint64) uint64 {
	if na > math.MaxInt/8 || nb > math.MaxInt/8 {
		return 0
	}
	need := uint64(limbs.MulScratch(int(na), int(nb)))
	if need <= limbsStackScratch {
		return 0
	}
	return allocBound(t, t.mul(8, need))
}

type reduceSpan struct {
	lo, hi   uint64
	exponent int64
	negative bool
}

func spanOf(s Shape) reduceSpan {
	return reduceSpan{lo: s.Digits, hi: s.Digits, exponent: int64(s.Exponent), negative: s.Negative}
}

func contextReduceShapes(x, y Shape, ctx arith.ContextSpec) (Shape, Shape) {
	switch xZero, yZero := x.Digits == 0, y.Digits == 0; {
	case xZero && yZero:
		return x, y
	case xZero:
		x.Exponent = clampZeroShape(x.Exponent, y, ctx)
		return x, y
	case yZero:
		y.Exponent = clampZeroShape(y.Exponent, x, ctx)
		return x, y
	}
	return stickyRemoteShape(x, y, ctx.Precision)
}

func stickyRemoteShape(x, y Shape, precision uint32) (Shape, Shape) {
	adjustedX := int64(x.Exponent) + int64(x.Digits) - 1
	adjustedY := int64(y.Exponent) + int64(y.Digits) - 1
	swapped := adjustedY > adjustedX
	large, small, adjustedLarge, adjustedSmall := x, y, adjustedX, adjustedY
	if swapped {
		large, small, adjustedLarge, adjustedSmall = y, x, adjustedY, adjustedX
	}
	position := min(int64(large.Exponent), adjustedLarge-int64(precision)-1) - 1
	if adjustedSmall >= position || position < math.MinInt32 {
		return x, y
	}
	small = Shape{Digits: 1, Exponent: int32(position), Negative: small.Negative}
	if swapped {
		return small, large
	}
	return large, small
}

func clampZeroShape(zero int32, nz Shape, ctx arith.ContextSpec) int32 {
	position := int64(nz.Exponent) + int64(nz.Digits) - int64(ctx.Precision)
	if ctx.Guarded {
		position = max(position, int64(ctx.Emin)-int64(ctx.Precision)+1)
	}
	return int32(max(int64(zero), min(int64(nz.Exponent), position-1)))
}

func contextReduceSpans(x, y reduceSpan, ctx arith.ContextSpec) (reduceSpan, reduceSpan) {
	switch xZero, yZero := x.hi == 0, y.hi == 0; {
	case xZero && yZero:
		return x, y
	case xZero:
		x.exponent = clampZeroSpan(x.exponent, y, ctx)
		return x, y
	case yZero:
		y.exponent = clampZeroSpan(y.exponent, x, ctx)
		return x, y
	}
	return stickyRemoteSpan(x, y, ctx.Precision)
}

func stickyRemoteSpan(x, y reduceSpan, precision uint32) (reduceSpan, reduceSpan) {
	xLo, xHi := x.exponent+int64(x.lo)-1, x.exponent+int64(x.hi)-1
	yLo, yHi := y.exponent+int64(y.lo)-1, y.exponent+int64(y.hi)-1
	large, small := &x, &y
	largeLo, smallHi := xLo, yHi
	switch {
	case xLo > yHi:
	case yLo > xHi:
		large, small, largeLo, smallHi = &y, &x, yLo, xHi
	default:
		return x, y
	}
	position := min(large.exponent, largeLo-int64(precision)-1) - 1
	if smallHi >= position {
		return x, y
	}
	*small = reduceSpan{lo: 1, hi: 1, exponent: position, negative: small.negative}
	return x, y
}

func clampZeroSpan(zero int64, nz reduceSpan, ctx arith.ContextSpec) int64 {
	position := nz.exponent + int64(nz.lo) - int64(ctx.Precision)
	if ctx.Guarded {
		position = max(position, int64(ctx.Emin)-int64(ctx.Precision)+1)
	}
	return max(zero, min(nz.exponent, position-1))
}

func addSubOppositeCharge(da, db, L uint64) (uint64, bool) {
	comparison, ok1 := checkedAdd(da, db)
	twice, ok2 := checkedMul(comparison, 2)
	work, ok3 := checkedAdd(twice, L)
	return work, ok1 && ok2 && ok3
}

func addSubSameCharge(da, db, L uint64) (uint64, bool) {
	inputs, ok1 := checkedAdd(da, db)
	planned, ok2 := checkedAdd(L, 1)
	work, ok3 := checkedAdd(inputs, planned)
	return work, ok1 && ok2 && ok3
}

func mulWorkCharge(d1, d2, digits uint64) (uint64, bool) {
	if d1 == 0 || d2 == 0 {
		return 0, false
	}
	pairs, ok := checkedMul(1+(d1-1)/9, 1+(d2-1)/9)
	if !ok {
		return 0, false
	}
	return checkedAdd(pairs, digits)
}

func addSubTariff(t *costTally, x, y Shape, subtract bool) (work, digits uint64) {
	sx := reduceSpan{hi: x.Digits, exponent: int64(x.Exponent), negative: x.Negative}
	sy := reduceSpan{hi: y.Digits, exponent: int64(y.Exponent), negative: y.Negative != subtract}
	return addSubTariffSpan(t, sx, sy)
}

func addSubTariffSpan(t *costTally, x, y reduceSpan) (work, digits uint64) {
	e := min(x.exponent, y.exponent)
	sa, sb := uint64(x.exponent-e), uint64(y.exponent-e)
	dx, dy := max(x.hi, 1), max(y.hi, 1)
	spanX, spanY := t.add(dx, sa), t.add(dy, sb)
	L := max(spanX, spanY)
	var ok bool
	if x.negative == y.negative {
		work, ok = addSubSameCharge(dx, dy, L)
		digits = L
		if sa < spanY && sb < spanX {
			digits = t.add(L, 1)
		}
	} else {
		work, ok = addSubOppositeCharge(dx, dy, L)
		digits = L
	}
	if !ok {
		t.overflow = true
	}
	return work, digits
}

func estimateAddSubSpans(x, y reduceSpan) (Cost, error) {
	var t costTally
	work, digits := addSubTariffSpan(&t, x, y)
	count := digitLimbs(digits)
	if t.overflow || !limbCountOK(digits) {
		return estimateError(ErrInsufficientStorage)
	}
	heap := publishBytes(&t, digits, count)
	return finishCost(&t, Cost{WorkUnits: work, Digits: digits, HeapBytes: heap})
}

func estimateAddSub(x, y Shape, subtract bool) (Cost, error) {
	sx := reduceSpan{hi: x.Digits, exponent: int64(x.Exponent), negative: x.Negative}
	sy := reduceSpan{hi: y.Digits, exponent: int64(y.Exponent), negative: y.Negative != subtract}
	return estimateAddSubSpans(sx, sy)
}

func contextEstimate(base, exactDigits uint64, maxAdjusted int64, ctx arith.ContextSpec) (Cost, error) {
	var t costTally
	p := uint64(ctx.Precision)
	n := min(p, exactDigits)
	if ctx.Guarded && maxAdjusted > int64(ctx.Emax) {
		n = p
	}
	work, ok := contextFinalCharge(base, n)
	if !ok || !limbCountOK(n) {
		return estimateError(ErrInsufficientStorage)
	}
	count := digitLimbs(n)
	return finishCost(&t, Cost{WorkUnits: work, Digits: n, HeapBytes: publishBytes(&t, n, count)})
}

func estimateContextAddSub(x, y Shape, ctx arith.ContextSpec, subtract bool) (Cost, error) {
	if ctx.Precision == 0 {
		return estimateAddSub(x, y, subtract)
	}
	x, y = contextReduceShapes(x, y, ctx)
	switch {
	case x.Digits == 0 && y.Digits == 0:
		return contextEstimate(1, 1, math.MinInt64, ctx)
	case x.Digits == 0 || y.Digits == 0:
		nonzero, zero := x, y
		if x.Digits == 0 {
			nonzero, zero = y, x
		}
		var t costTally
		span := t.add(nonzero.Digits, uint64(int64(nonzero.Exponent)-int64(min(nonzero.Exponent, zero.Exponent))))
		if t.overflow {
			return estimateError(ErrInsufficientStorage)
		}
		return contextEstimate(span, span, int64(nonzero.Exponent)+int64(nonzero.Digits), ctx)
	}
	var t costTally
	base, digits := addSubTariff(&t, x, y, subtract)
	if t.overflow {
		return estimateError(ErrInsufficientStorage)
	}
	adjusted := max(int64(x.Exponent)+int64(x.Digits)-1, int64(y.Exponent)+int64(y.Digits)-1)
	return contextEstimate(base, digits, adjusted+2, ctx)
}

func contextAddSubEstimate(x, y reduceSpan, pre uint64, ctx arith.ContextSpec) (Cost, error) {
	var t costTally
	switch {
	case x.hi == 0 && y.hi == 0:
		return contextEstimate(t.add(pre, 1), 1, math.MinInt64, ctx)
	case x.hi == 0 || y.hi == 0:
		nonzero, zero := x, y
		if x.hi == 0 {
			nonzero, zero = y, x
		}
		span := t.add(nonzero.hi, uint64(nonzero.exponent-min(nonzero.exponent, zero.exponent)))
		base := t.add(pre, span)
		if t.overflow {
			return estimateError(ErrInsufficientStorage)
		}
		return contextEstimate(base, span, nonzero.exponent+int64(nonzero.hi), ctx)
	}
	base, digits := addSubTariffSpan(&t, x, y)
	base = t.add(base, pre)
	if t.overflow {
		return estimateError(ErrInsufficientStorage)
	}
	adjusted := max(x.exponent+int64(x.hi)-1, y.exponent+int64(y.hi)-1)
	return contextEstimate(base, digits, adjusted+2, ctx)
}

// EstimateAdd bounds addition under ctx (precision 0 is exact Add).
func EstimateAdd(x, y Shape, ctx arith.ContextSpec) (Cost, error) {
	return estimateContextAddSub(x, y, ctx, false)
}

// EstimateSub bounds subtraction under ctx (precision 0 is exact Sub).
func EstimateSub(x, y Shape, ctx arith.ContextSpec) (Cost, error) {
	return estimateContextAddSub(x, y, ctx, true)
}

func estimateMulWork(x, y Shape) (Cost, error) {
	var t costTally
	dx, dy := max(x.Digits, 1), max(y.Digits, 1)
	digits := t.add(dx, dy)
	work, ok := mulWorkCharge(dx, dy, digits)
	if !ok || t.overflow {
		return estimateError(ErrInsufficientStorage)
	}
	count := t.add(digitLimbs(dx), digitLimbs(dy))
	if !physicalLimbCountOK(count) {
		return estimateError(ErrInsufficientStorage)
	}
	heap := t.add(publishBytes(&t, digits, count), mulScratchBytes(&t, digitLimbs(dx), digitLimbs(dy)))
	return finishCost(&t, Cost{WorkUnits: work, Digits: digits, HeapBytes: heap})
}

// EstimateMul bounds multiplication under ctx (precision 0 is exact Mul).
func EstimateMul(x, y Shape, ctx arith.ContextSpec) (Cost, error) {
	if ctx.Precision == 0 {
		if e := int64(x.Exponent) + int64(y.Exponent); e < math.MinInt32 || e > math.MaxInt32 {
			return estimateError(ErrExponentRange)
		}
		return estimateMulWork(x, y)
	}
	exact, err := estimateMulWork(x, y)
	if err != nil {
		return exact, err
	}
	adjusted := int64(x.Exponent) + int64(max(x.Digits, 1)) - 1 + int64(y.Exponent) + int64(max(y.Digits, 1)) - 1
	return contextEstimate(exact.WorkUnits, exact.Digits, adjusted+2, ctx)
}

func fmaProductPlan(dx, dy uint64) (digits, charge uint64, valid bool) {
	if dx == 0 || dy == 0 {
		return 1, 1, true
	}
	digits, validD := checkedAdd(dx, dy)
	charge, validC := mulWorkCharge(dx, dy, digits)
	return digits, charge, validD && validC
}

func fmaEstimateProduct(t *costTally, x, y Shape) (digits, pre, heap uint64, ok bool) {
	digits, pre, ok = fmaProductPlan(x.Digits, y.Digits)
	if !ok || x.Digits == 0 || y.Digits == 0 {
		return digits, pre, 0, ok
	}
	count := t.add(digitLimbs(x.Digits), digitLimbs(y.Digits))
	if !physicalLimbCountOK(count) || t.overflow {
		return 0, 0, 0, false
	}
	if count > fmaStackLimbs {
		heap = allocBound(t, t.mul(8, count))
	}
	heap = t.add(heap, mulScratchBytes(t, digitLimbs(x.Digits), digitLimbs(y.Digits)))
	return digits, pre, heap, true
}

func estimateFMAExact(x, y, z Shape) (Cost, error) {
	e := int64(x.Exponent) + int64(y.Exponent)
	if e < math.MinInt32 || e > math.MaxInt32 {
		return estimateError(ErrExponentRange)
	}
	var t costTally
	digits, pre, scratch, ok := fmaEstimateProduct(&t, x, y)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	product := reduceSpan{lo: digits, hi: digits, exponent: e, negative: x.Negative != y.Negative}
	sum, err := estimateAddSubSpans(product, spanOf(z))
	if err != nil {
		return sum, err
	}
	sum.WorkUnits = t.add(sum.WorkUnits, pre)
	sum.HeapBytes = t.add(sum.HeapBytes, scratch)
	return finishCost(&t, sum)
}

// EstimateFMA bounds fused multiply-add (x*y + z) under ctx (precision 0 is exact).
func EstimateFMA(x, y, z Shape, ctx arith.ContextSpec) (Cost, error) {
	if ctx.Precision == 0 {
		return estimateFMAExact(x, y, z)
	}
	e := int64(x.Exponent) + int64(y.Exponent)
	if (x.Digits == 0 || y.Digits == 0) && z.Digits == 0 {
		if ideal := min(e, int64(z.Exponent)); ideal < math.MinInt32 || ideal > math.MaxInt32 {
			return estimateError(ErrExponentRange)
		}
	}
	var t costTally
	digits, pre, scratch, ok := fmaEstimateProduct(&t, x, y)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	product := reduceSpan{exponent: e, negative: x.Negative != y.Negative}
	if x.Digits != 0 && y.Digits != 0 {
		product.lo, product.hi = digits-1, digits
	}
	rp, rz := contextReduceSpans(product, spanOf(z), ctx)
	if rp != product {
		scratch = 0
	}
	c, err := contextAddSubEstimate(rp, rz, pre, ctx)
	if err != nil {
		return c, err
	}
	c.HeapBytes = t.add(c.HeapBytes, scratch)
	return finishCost(&t, c)
}

type quantizeCount struct{ hi, lo uint64 }

func (c quantizeCount) add(other quantizeCount) quantizeCount {
	lo, carry := bits.Add64(c.lo, other.lo, 0)
	return quantizeCount{c.hi + other.hi + carry, lo}
}

func (c quantizeCount) addUint(n uint64) quantizeCount {
	lo, carry := bits.Add64(c.lo, n, 0)
	return quantizeCount{c.hi + carry, lo}
}

func (c quantizeCount) subUint(n uint64) quantizeCount {
	lo, borrow := bits.Sub64(c.lo, n, 0)
	return quantizeCount{c.hi - borrow, lo}
}

func (c quantizeCount) cmpUint(n uint64) int {
	if c.hi != 0 || c.lo > n {
		return 1
	}
	if c.lo < n {
		return -1
	}
	return 0
}

func quantizePhysicalOK(n quantizeCount) bool {
	if n.hi >= 18 {
		return false
	}
	limbs, rem := bits.Div64(n.hi, n.lo, 18)
	if rem != 0 {
		limbs++
	}
	return physicalLimbCountOK(limbs)
}

func quantizeTariff(digits quantizeCount, difference int64, carry bool) (base, work, length quantizeCount) {
	one := quantizeCount{lo: 1}
	switch {
	case difference > 0:
		length = digits.addUint(uint64(difference))
		return one, length, length
	case difference == 0:
		return one, one, digits
	}
	cut := uint64(-difference)
	switch digits.cmpUint(cut) {
	case 1:
		length = digits.subUint(cut)
		if carry {
			length = length.addUint(1)
		}
		return digits, digits.add(length), length
	case 0:
		return digits, digits.add(one), one
	}
	return one, quantizeCount{lo: 2}, one
}

func estimateQuantize(x Shape, target int32, ctx arith.ContextSpec) (Cost, error) {
	if ctx.Guarded {
		etiny := int64(ctx.Emin) - int64(ctx.Precision-1)
		if int64(target) < etiny || target > ctx.Emax {
			return estimateError(ErrInvalidOperation)
		}
	}
	digits := quantizeCount{lo: max(x.Digits, 1)}
	difference := int64(x.Exponent) - int64(target)
	carry := difference < 0 && digits.cmpUint(uint64(-difference)) > 0 && ctx.Rounding.MayRoundUp(x.Negative)
	_, work, length := quantizeTariff(digits, difference, carry)
	_, _, exact := quantizeTariff(digits, difference, false)
	predict := x.Digits != 0 && !(ctx.Rounding == arith.Exact && difference < 0)
	if predict && (ctx.Precision != 0 && exact.cmpUint(uint64(ctx.Precision)) > 0 ||
		ctx.Guarded && exact.cmpUint(uint64(int64(ctx.Emax)-int64(target)+1)) > 0) {
		return estimateError(ErrInvalidOperation)
	}
	if work.hi != 0 || length.hi != 0 {
		return estimateError(ErrInsufficientStorage)
	}
	var t costTally
	var heap uint64
	if difference != 0 {
		if !quantizePhysicalOK(length) {
			return estimateError(ErrInsufficientStorage)
		}
		heap = publishBytes(&t, length.lo, digitLimbs(length.lo))
	}
	return finishCost(&t, Cost{WorkUnits: work.lo, Digits: length.lo, HeapBytes: heap})
}

// EstimateQuantize bounds quantization of x to target under ctx.
func EstimateQuantize(x Shape, target int32, ctx arith.ContextSpec) (Cost, error) {
	return estimateQuantize(x, target, ctx)
}

// EstimateRoundToIntegral bounds rounding x to exponent 0 under ctx.
func EstimateRoundToIntegral(x Shape, ctx arith.ContextSpec) (Cost, error) {
	return estimateQuantize(x, 0, ctx)
}

// EstimateRoundToPrecision bounds rounding x to ctx.Precision digits.
func EstimateRoundToPrecision(x Shape, ctx arith.ContextSpec) (Cost, error) {
	d := max(x.Digits, 1)
	if ctx.Precision == 0 {
		return Cost{WorkUnits: d, Digits: d}, nil
	}
	adjusted := int64(x.Exponent) + int64(d) - 1
	return contextEstimate(d, d, adjusted+1, ctx)
}

// EstimateRoundToMultiple bounds rounding x to the nearest multiple of m.
func EstimateRoundToMultiple(x, m Shape) (Cost, error) {
	if m.Digits == 0 || m.Negative {
		return estimateError(ErrInvalidOperation)
	}
	if x.Digits == 0 {
		return Cost{WorkUnits: 4, Digits: 1}, nil
	}
	quotient, err := EstimateDivToExponent(x, Shape{Digits: m.Digits}, m.Exponent)
	if err != nil {
		return Cost{}, err
	}
	var t costTally
	digits := t.add(quotient.Digits, m.Digits)
	mul, ok := mulWorkCharge(quotient.Digits, m.Digits, digits)
	if !ok {
		t.overflow = true
	}
	work := t.add(quotient.WorkUnits, mul)
	if !limbCountOK(digits) {
		return estimateError(ErrInsufficientStorage)
	}
	count := digitLimbs(digits)
	heap := t.add(quotient.HeapBytes, publishBytes(&t, digits, count), mulScratchBytes(&t, digitLimbs(quotient.Digits), digitLimbs(m.Digits)))
	return finishCost(&t, Cost{WorkUnits: work, Digits: digits, HeapBytes: heap})
}

func sumEnvelope(s SumShape) (uint64, bool) {
	if !s.Nonzero {
		return 1, true
	}
	carries := uint64(0)
	for n := uint64(1); n < uint64(s.Count); n *= 10 {
		carries++
	}
	span := s.MaxAdjusted - int64(s.MinExponent) + 1
	return checkedAdd(uint64(span), carries)
}

func sumCharges(s SumShape, envelope uint64) (uint64, bool) {
	passes, ok1 := checkedMul(2, tariffTiles(envelope))
	work, ok2 := checkedSum(uint64(s.Count), s.Digits, passes)
	return work, ok1 && ok2
}

// EstimateSum bounds exact Sum over operands of aggregate shape s.
func EstimateSum(s SumShape) (Cost, error) {
	if s.Count <= 0 {
		return Cost{}, nil
	}
	envelope, ok := sumEnvelope(s)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	work, ok := sumCharges(s, envelope)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	width := digitLimbs(envelope) + 1
	if !physicalLimbCountOK(2 * width) {
		return estimateError(ErrInsufficientStorage)
	}
	var t costTally
	var heap uint64
	count := digitLimbs(envelope)
	if width > sumStackLimbs {
		heap = allocBound(&t, t.mul(16, width))
		count = width
	}
	heap = t.add(heap, publishBytes(&t, envelope, count))
	return finishCost(&t, Cost{WorkUnits: work, Digits: envelope, HeapBytes: heap})
}
