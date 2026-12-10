// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"errors"
	"iter"
	"math"
	"math/bits"
)

// Accumulator accumulates an exact running sum (or sum of products) across
// streaming inputs, rounding at most once on Result when constructed from a
// finite-precision Context. The zero value is ready for exact, unbudgeted use.
//
// While terms remain inline within a 19-digit exponent window, Accumulator
// keeps the running sum in a 256-bit signed register with 0 allocations.
// Larger exponent spans or slow-path operands spill into reusable base-10^9
// limb accumulators, enforcing Context.Budget (MaxDigits, MaxWork,
// MaxAllocBytes) incrementally before allocating or growing buffers.
//
// Unlike Decimal and Context, an Accumulator is mutable and must not be
// shared concurrently across goroutines.
type Accumulator struct {
	ctx        Context
	lim        limits
	a0, a1     uint64
	a2, a3     uint64
	emin       int32
	emax       int32
	hasVal     bool
	slow       bool
	inlineCnt  uint64
	work       uint64
	allocBytes uint64

	pos           []uint64
	neg           []uint64
	slowEmin      int32
	slowNormCount uint32
	maxAdjusted   int64
	hasNonzero    bool
	conditions    Conditions
}

// NewAccumulator returns an exact, unbudgeted Accumulator.
func NewAccumulator() *Accumulator {
	return &Accumulator{}
}

// NewAccumulator returns an Accumulator that enforces c's Budget incrementally
// and, when c has finite precision, guards, or traps, rounds once on Result.
func (c Context) NewAccumulator() *Accumulator {
	return &Accumulator{
		ctx: c,
		lim: c.limits(),
	}
}

// Reset clears the accumulated sum, work counter, and conditions while
// retaining any already-allocated slow-path scratch capacity for reuse.
func (a *Accumulator) Reset() {
	a.a0, a.a1, a.a2, a.a3 = 0, 0, 0, 0
	a.emin, a.emax = 0, 0
	a.hasVal = false
	a.slow = false
	a.inlineCnt = 0
	a.work = 0
	a.allocBytes = 0
	clear(a.pos)
	clear(a.neg)
	a.pos = a.pos[:0]
	a.neg = a.neg[:0]
	a.slowEmin = 0
	a.slowNormCount = 0
	a.maxAdjusted = 0
	a.hasNonzero = false
	a.conditions = 0
}

// Conditions returns the GDA conditions raised by the most recent Result call.
func (a *Accumulator) Conditions() Conditions {
	return a.conditions
}

// Add adds d to the running exact sum. On a budget refusal it returns an
// *Error without mutating the accumulator.
func (a *Accumulator) Add(d Decimal) error {
	return a.add(d, "Accumulator.Add")
}

// AddMul adds the exact product x*y to the running exact sum. On exponent
// overflow or budget refusal it returns an *Error without mutating the
// accumulator.
func (a *Accumulator) AddMul(x, y Decimal) error {
	return a.addMul(x, y, "Accumulator.AddMul")
}

// AddSeq adds every value yielded by seq to the running exact sum, stopping on
// the first error.
func (a *Accumulator) AddSeq(seq iter.Seq[Decimal]) error {
	for d := range seq {
		if err := a.add(d, "Accumulator.AddSeq"); err != nil {
			return err
		}
	}
	return nil
}

// Result returns the accumulated sum, rounding once under the accumulator's
// Context if it has finite precision, guards, or traps. Result does not reset
// the accumulator and may be called multiple times.
func (a *Accumulator) Result() (Decimal, error) {
	res, _, err := a.result("Accumulator.Result")
	return res, err
}

// Dot returns the dot product Σ xs[i]*ys[i] evaluated with exact accumulation
// and at most one final rounding under c. Mismatched lengths return
// ErrInvalidOperation; empty slices return 0.
func (c Context) Dot(xs, ys []Decimal) (Decimal, Conditions, error) {
	if len(xs) != len(ys) {
		return contextFailure("Context.Dot", ErrInvalidOperation)
	}
	if len(xs) == 0 {
		return Decimal{}, 0, nil
	}
	var acc Accumulator
	acc.ctx = c
	acc.lim = c.limits()
	for i := range xs {
		if err := acc.addMul(xs[i], ys[i], "Context.Dot"); err != nil {
			return Decimal{}, 0, err
		}
	}
	return acc.result("Context.Dot")
}

func (a *Accumulator) add(d Decimal, op string) error {
	if a.lim.MaxWork != 0 && a.work >= a.lim.MaxWork {
		return budgetError(op, AxisWork, a.lim.MaxWork)
	}
	if a.slow || d.slow != nil || a.inlineCnt >= (1<<58) {
		return a.addSlow(d, op)
	}
	e := d.exponent()
	a0, a1, a2, a3 := a.a0, a.a1, a.a2, a.a3
	emin, emax := a.emin, a.emax
	if !a.hasVal {
		emin, emax = e, e
	} else if a0|a1|a2|a3 == 0 {
		// Accumulated value is zero: no nonzero digits to rescale, so
		// updating emin never requires spilling to slow limbs.
		if e < emin {
			emin = e
		}
		emax = emin
		if e > emax && int64(e)-int64(emin) > 19 {
			return a.addSlow(d, op)
		}
		if e > emax {
			emax = e
		}
	} else if e < emin {
		if int64(emax)-int64(e) > 19 {
			return a.addSlow(d, op)
		}
		if a0|a1|a2|a3 != 0 {
			m := pow10Words[emin-e]
			var h0, h1, h2, c uint64
			h0, a0 = bits.Mul64(a0, m)
			h1, a1 = bits.Mul64(a1, m)
			a1, c = bits.Add64(a1, h0, 0)
			h2, a2 = bits.Mul64(a2, m)
			a2, c = bits.Add64(a2, h1, c)
			a3 = a3*m + h2 + c
		}
		emin = e
	} else if e > emax {
		if int64(e)-int64(emin) > 19 {
			return a.addSlow(d, op)
		}
		emax = e
	}
	scale := pow10Words[e-emin]
	t1, t0 := bits.Mul64(d.words.lo, scale)
	var t2 uint64
	if d.words.hi != 0 {
		h1, l1 := bits.Mul64(d.words.hi, scale)
		var c uint64
		t1, c = bits.Add64(t1, l1, 0)
		t2 = h1 + c
	}
	sign := uint64(d.meta) >> 63
	mask := uint64(int64(d.meta) >> 63)
	var c uint64
	a0, c = bits.Add64(a0, t0^mask, sign)
	a1, c = bits.Add64(a1, t1^mask, c)
	a2, c = bits.Add64(a2, t2^mask, c)
	a3 += mask + c

	if a.lim.MaxDigits != 0 {
		if digits := wide256SignedDigits(a0, a1, a2, a3); digits > a.lim.MaxDigits {
			return budgetError(op, AxisDigits, a.lim.MaxDigits)
		}
	}
	a.a0, a.a1, a.a2, a.a3 = a0, a1, a2, a3
	a.emin, a.emax = emin, emax
	a.hasVal = true
	a.inlineCnt++
	a.work++
	return nil
}

func (a *Accumulator) addMul(x, y Decimal, op string) error {
	if p, ok, err := x.mulExact(y, 0); ok {
		if err != nil {
			return newError(op, ErrExponentRange)
		}
		return a.add(p, op)
	}
	e := int64(x.exponent()) + int64(y.exponent())
	if e < math.MinInt32 || e > math.MaxInt32 {
		return newError(op, ErrExponentRange)
	}
	remLim := a.lim
	if remLim.MaxWork != 0 {
		if a.work >= remLim.MaxWork {
			return budgetError(op, AxisWork, remLim.MaxWork)
		}
		remLim.MaxWork -= a.work
	}
	if remLim.MaxAllocBytes != 0 {
		if a.allocBytes >= remLim.MaxAllocBytes {
			return budgetError(op, AxisAllocBytes, remLim.MaxAllocBytes)
		}
		remLim.MaxAllocBytes -= a.allocBytes
	}
	prod, err := x.multiplyLimbs(y, remLim, op, int32(e))
	if err != nil {
		var decErr *Error
		if errors.As(err, &decErr) {
			switch decErr.Resource {
			case AxisWork:
				decErr.Limit = a.lim.MaxWork
			case AxisAllocBytes:
				decErr.Limit = a.lim.MaxAllocBytes
			}
		}
		return err
	}
	return a.addSlow(prod, op)
}

func (a *Accumulator) addSlow(d Decimal, op string) error {
	dExp := d.exponent()
	dZero := d.isZero()
	var dDigits uint64
	var dMaxAdj int64
	if !dZero {
		if d.slow != nil {
			view := coefficientViewOf(d)
			var ok bool
			dDigits, ok = arithmeticDigits(&view)
			if !ok {
				return newError(op, ErrInsufficientStorage)
			}
		} else {
			dDigits = inlineDigits(d.words)
		}
		dMaxAdj = int64(dExp) + int64(dDigits) - 1
	}

	// Determine current envelope before touching or allocating any buffers.
	curEmin := dExp
	curHasNonzero := false
	var curMaxAdj int64
	if a.slow {
		curEmin = a.slowEmin
		curHasNonzero = a.hasNonzero
		curMaxAdj = a.maxAdjusted
	} else if a.hasVal {
		curEmin = a.emin
		if a.a0|a.a1|a.a2|a.a3 != 0 {
			curHasNonzero = true
			curDigits := wide256SignedDigits(a.a0, a.a1, a.a2, a.a3)
			curMaxAdj = int64(a.emin) + int64(curDigits) - 1
		}
	}

	newEmin := min(curEmin, dExp)
	newHasNonzero := curHasNonzero || !dZero
	newMaxAdj := curMaxAdj
	if !dZero && (!curHasNonzero || dMaxAdj > newMaxAdj) {
		newMaxAdj = dMaxAdj
	}

	var envelope uint64 = 1
	if newHasNonzero {
		span := newMaxAdj - int64(newEmin) + 1
		if span < 1 {
			span = 1
		}
		var ok bool
		envelope, ok = arithmeticAdd(uint64(span), 1)
		if !ok {
			return newError(op, ErrInsufficientStorage)
		}
	}
	if err := a.lim.checkDigits(op, envelope, true); err != nil {
		return err
	}

	width, _, err := sumScratch(envelope, op)
	if err != nil {
		return err
	}
	needLen := int(width)

	// Charge incremental work: operand limbs + shift work if slowEmin decreases.
	var dLimbs uint64 = 1
	if !dZero {
		view := coefficientViewOf(d)
		dLimbs = uint64(view.count)
	}
	stepWork := uint64(1) + dLimbs
	if a.slow && newEmin < a.slowEmin {
		var ok bool
		stepWork, ok = arithmeticAdd(stepWork, uint64(len(a.pos)))
		if !ok {
			return newError(op, ErrInsufficientStorage)
		}
	}
	nextWork, ok := arithmeticAdd(a.work, stepWork)
	if err := a.lim.checkWork(op, nextWork, ok); err != nil {
		return err
	}

	// Pre-check allocation footprint before allocating or growing slices.
	if needLen > len(a.pos) {
		if err := a.checkSlowAlloc(needLen, op); err != nil {
			return err
		}
	}

	// Commit transition to slow mode if needed.
	if !a.slow {
		a.ensureSlowLen(needLen)
		a.slowEmin = newEmin
		a.slow = true
		if a.hasVal && a.a0|a.a1|a.a2|a.a3 != 0 {
			a.spillInline(newEmin)
		}
		a.a0, a.a1, a.a2, a.a3 = 0, 0, 0, 0
		a.inlineCnt = 0
	} else {
		if newEmin < a.slowEmin {
			if a.hasNonzero {
				if err := a.normalizeSlow(op); err != nil {
					return err
				}
				delta := uint64(int64(a.slowEmin) - int64(newEmin))
				oldLen := len(a.pos)
				shiftNeed := oldLen + int(delta/9) + 2
				if shiftNeed > needLen {
					needLen = shiftNeed
					if err := a.checkSlowAlloc(needLen, op); err != nil {
						return err
					}
				}
				a.ensureSlowLen(needLen)
				shiftLimbsUp(a.pos, oldLen, delta)
				shiftLimbsUp(a.neg, oldLen, delta)
			} else if needLen > len(a.pos) {
				a.ensureSlowLen(needLen)
			}
			a.slowEmin = newEmin
		} else if needLen > len(a.pos) {
			a.ensureSlowLen(needLen)
		}
	}

	// Accumulate d into pos or neg.
	if !dZero {
		acc := a.pos
		if d.negative() {
			acc = a.neg
		}
		offset := uint64(int64(dExp) - int64(a.slowEmin))
		q, r := int(offset/9), offset%9
		scale := pow10Words[r]
		view := coefficientViewOf(d)
		if q+view.count+1 > len(acc) {
			grow := q + view.count + 1
			if err := a.checkSlowAlloc(grow, op); err != nil {
				return err
			}
			a.ensureSlowLen(grow)
			if d.negative() {
				acc = a.neg
			} else {
				acc = a.pos
			}
		}
		for j := range view.count {
			x := uint64(view.limb(j)) * scale
			acc[q+j] += x % decimalLimbBase
			acc[q+j+1] += x / decimalLimbBase
		}
		a.slowNormCount++
		if a.slowNormCount >= 1<<30 {
			if err := a.normalizeSlow(op); err != nil {
				return err
			}
			a.slowNormCount = 0
		}
	}

	a.hasVal = true
	a.hasNonzero = newHasNonzero
	a.maxAdjusted = newMaxAdj
	a.work = nextWork
	return nil
}

func (a *Accumulator) checkSlowAlloc(needLen int, op string) error {
	if a.lim.MaxAllocBytes == 0 {
		return nil
	}
	bytes, ok := arithmeticMul(uint64(needLen), 16)
	if !ok {
		return newError(op, ErrInsufficientStorage)
	}
	return a.lim.checkAlloc(op, bytes)
}

func (a *Accumulator) ensureSlowLen(needLen int) {
	if needLen <= len(a.pos) {
		return
	}
	if needLen <= cap(a.pos) && needLen <= cap(a.neg) {
		oldLen := len(a.pos)
		a.pos = a.pos[:needLen]
		a.neg = a.neg[:needLen]
		clear(a.pos[oldLen:])
		clear(a.neg[oldLen:])
		a.allocBytes = uint64(cap(a.pos)) * 16
		return
	}
	newCap := needLen
	if double := cap(a.pos) * 2; double > newCap {
		if a.lim.MaxAllocBytes == 0 || uint64(double)*16 <= a.lim.MaxAllocBytes {
			newCap = double
		}
	}
	nextPos := make([]uint64, needLen, newCap)
	nextNeg := make([]uint64, needLen, newCap)
	copy(nextPos, a.pos)
	copy(nextNeg, a.neg)
	a.pos = nextPos
	a.neg = nextNeg
	a.allocBytes = uint64(newCap) * 16
}

func (a *Accumulator) spillInline(newEmin int32) {
	m0, m1, m2, m3 := a.a0, a.a1, a.a2, a.a3
	neg := int64(m3) < 0
	if neg {
		var b uint64
		m0, b = bits.Sub64(0, m0, 0)
		m1, b = bits.Sub64(0, m1, b)
		m2, b = bits.Sub64(0, m2, b)
		m3 = 0 - m3 - b
	}
	w := wide256{m0, m1, m2, m3}
	var limbs [slowSmallLimbs]uint32
	n := 0
	for w != (wide256{}) {
		limbs[n] = uint32(w.divPow10(9))
		n++
	}
	acc := a.pos
	if neg {
		acc = a.neg
	}
	offset := uint64(int64(a.emin) - int64(newEmin))
	q, r := int(offset/9), offset%9
	scale := pow10Words[r]
	for j := range n {
		x := uint64(limbs[j]) * scale
		acc[q+j] += x % decimalLimbBase
		acc[q+j+1] += x / decimalLimbBase
	}
}

func (a *Accumulator) normalizeSlow(op string) error {
	cPos := normalizeLimbsCarry(a.pos)
	cNeg := normalizeLimbsCarry(a.neg)
	if cPos|cNeg == 0 {
		return nil
	}
	top := max(cPos, cNeg)
	digits := uint64(len(a.pos))*9 + uint64(wordDigits(top))
	if err := a.lim.checkDigits(op, digits, true); err != nil {
		return err
	}
	need := len(a.pos) + 1
	if err := a.checkSlowAlloc(need, op); err != nil {
		return err
	}
	oldLen := len(a.pos)
	a.ensureSlowLen(need)
	a.pos[oldLen] = cPos
	a.neg[oldLen] = cNeg
	if adj := int64(a.slowEmin) + int64(digits) - 1; !a.hasNonzero || adj > a.maxAdjusted {
		a.maxAdjusted = adj
	}
	return nil
}

func (a *Accumulator) result(op string) (Decimal, Conditions, error) {
	if !a.hasVal {
		a.conditions = 0
		return Decimal{}, 0, nil
	}
	var exact Decimal
	if !a.slow {
		if a.a2|a.a3 != 0 && a.lim.MaxAllocBytes != 0 {
			if err := publishAllocCheck(a.lim, 77, slowSmallLimbs, op); err != nil {
				return Decimal{}, 0, err
			}
		}
		exact = finishSumWide(a.a0, a.a1, a.a2, a.a3, a.emin)
	} else {
		if err := a.normalizeSlow(op); err != nil {
			return Decimal{}, 0, err
		}
		positive, negative := a.pos, a.neg
		resultNegative := false
		if sumLimbsLess(positive, negative) {
			positive, negative = negative, positive
			resultNegative = true
		}
		width := len(positive)
		if width <= sumStackLimbs {
			var out [sumStackLimbs]uint32
			sumDifference(out[:width], positive, negative)
			exact = publishScratch(out[:width], a.slowEmin, resultNegative)
		} else {
			if err := publishAllocCheck(a.lim, uint64(width)*9, uint64(width), op); err != nil {
				return Decimal{}, 0, err
			}
			out := make([]uint32, width)
			sumDifference(out, positive, negative)
			exact = publishOwned(out, a.slowEmin, resultNegative)
		}
		if a.lim.MaxDigits != 0 && exact.CoefficientDigits() > a.lim.MaxDigits {
			return Decimal{}, 0, budgetError(op, AxisDigits, a.lim.MaxDigits)
		}
	}
	if a.ctx.precision == 0 && !a.ctx.guarded() && a.ctx.traps == 0 {
		a.conditions = 0
		return exact, 0, nil
	}
	res, conds, err := exact.roundToPrecision(a.ctx, op)
	a.conditions = conds
	return res, conds, err
}

func normalizeLimbsCarry(acc []uint64) uint64 {
	var carry uint64
	for j := range acc {
		v := acc[j] + carry
		acc[j] = v % decimalLimbBase
		carry = v / decimalLimbBase
	}
	return carry
}

// shiftLimbsUp multiplies a normalized base-10^9 slice (length oldLen, grown
// to at least oldLen + delta/9 + 2) in-place by 10^delta.
func shiftLimbsUp(acc []uint64, oldLen int, delta uint64) {
	if delta == 0 || oldLen == 0 {
		return
	}
	q, r := int(delta/9), delta%9
	scale := pow10Words[r]
	for j := oldLen - 1; j >= 0; j-- {
		v := acc[j]
		acc[j] = 0
		if v == 0 {
			continue
		}
		x := v * scale
		acc[j+q] += x % decimalLimbBase
		if x >= decimalLimbBase {
			acc[j+q+1] += x / decimalLimbBase
		}
	}
}

func wide256SignedDigits(a0, a1, a2, a3 uint64) uint64 {
	if a0|a1|a2|a3 == 0 {
		return 1
	}
	if int64(a3) < 0 {
		var b uint64
		a0, b = bits.Sub64(0, a0, 0)
		a1, b = bits.Sub64(0, a1, b)
		a2, b = bits.Sub64(0, a2, b)
		a3 = 0 - a3 - b
	}
	if a2|a3 == 0 {
		return inlineDigits(uint128{a0, a1})
	}
	w := wide256{a0, a1, a2, a3}
	var n uint64
	var top uint64
	for w != (wide256{}) {
		top = w.divPow10(9)
		n++
	}
	return (n-1)*9 + uint64(wordDigits(top))
}
