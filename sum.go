// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math/bits"
	"slices"

	"github.com/0xCarbon/decimal/core/limbs"
	"github.com/0xCarbon/decimal/internal/simd"
	"github.com/0xCarbon/decimal/internal/unsafeutil"
)

// Sum returns the exact sum of values: the fold of Add, at the smallest operand
// exponent (the largest scale), with no rounding. The empty sum is zero (0E0).
// It fails only on a checked resource refusal, as Add does.
func Sum(values ...Decimal) (Decimal, error) {
	return sumValues(values, limits{}, "Sum")
}

// Sum returns the sum of values under c. When c has unlimited precision and no
// guards or traps (e.g. BudgetContext(b)), it computes the exact sum under c's
// budget; otherwise it computes the exact sum and rounds once under c.
func (c Context) Sum(values ...Decimal) (Decimal, Conditions, error) {
	if c.precision == 0 && !c.guarded() && c.traps == 0 {
		res, err := sumValues(values, c.limits(), "Context.Sum")
		return res, 0, err
	}
	exact, err := sumValues(values, c.limits(), "Context.Sum")
	if err != nil {
		return Decimal{}, 0, err
	}
	return exact.roundToPrecision(c, "Context.Sum")
}

// ShapeOfSum reads the SumShape of values in one pass over their headers.
func ShapeOfSum(values ...Decimal) SumShape {
	plan, _ := sumScan(values)
	return plan.shape
}

// sumPlan is the header scan's result: the shape, the digit envelope and
// whether every operand is inline within 19 exponent places of emin.
type sumPlan struct {
	shape    SumShape
	envelope uint64
	inline   bool
}

// sumScan reads each operand's sign, digits and exponent without touching
// its coefficient beyond the digit count. ok is false when a
// count leaves uint64.
func sumScan(values []Decimal) (sumPlan, bool) {
	p := sumPlan{inline: true}
	p.shape.Count = len(values)
	if len(values) == 0 {
		return p, true
	}
	// The running shape stays in locals and a one-word coefficient takes
	// the one-word digit count, which keeps the scan of short operands
	// cheap beside their addition.
	minExponent := values[0].exponent()
	maxExponent := minExponent
	var total uint64
	var maxAdjusted int64
	inline, nonzero, ok := true, false, true
	for i := range values {
		v := &values[i]
		e := v.exponent()
		minExponent, maxExponent = min(minExponent, e), max(maxExponent, e)
		var digits uint64
		switch {
		case v.slow != nil:
			inline = false
			view := coefficientViewOf(*v)
			var valid bool
			digits, valid = arithmeticDigits(&view)
			ok = ok && valid
		case v.words.hi != 0:
			digits = inlineDigits(v.words)
		case v.words.lo != 0:
			digits = uint64(wordDigits(v.words.lo))
		default:
			continue
		}
		var valid bool
		total, valid = arithmeticAdd(total, digits)
		ok = ok && valid
		if adjusted := int64(e) + int64(digits) - 1; !nonzero || adjusted > maxAdjusted {
			maxAdjusted = adjusted
		}
		nonzero = true
	}
	p.shape.MinExponent, p.shape.Digits, p.shape.MaxAdjusted, p.shape.Nonzero = minExponent, total, maxAdjusted, nonzero
	p.inline = inline && int64(maxExponent)-int64(minExponent) <= 19
	p.envelope, ok = sumEnvelope(p.shape, ok)
	return p, ok
}

// sumEnvelope is L = amax − emin + 1 + ⌈log10 k⌉, or 1 when every operand
// is zero.
func sumEnvelope(s SumShape, ok bool) (uint64, bool) {
	if !s.Nonzero {
		return 1, ok
	}
	carries := uint64(0)
	for n := uint64(1); n < uint64(s.Count); n *= 10 {
		carries++
	}
	span := s.MaxAdjusted - int64(s.MinExponent) + 1
	total, valid := arithmeticAdd(uint64(span), carries)
	return total, ok && valid
}

// sumCharges returns the full work W = k + Σdᵢ + 2·t(L), whose header
// precharge is B = k.
func sumCharges(s SumShape, envelope uint64) (work uint64, ok bool) {
	passes, ok1 := arithmeticMul(2, tariffTiles(envelope))
	work, ok2 := checkedSum(uint64(s.Count), s.Digits, passes)
	return work, ok1 && ok2
}

func sumValues(values []Decimal, budget limits, op string) (Decimal, error) {
	if len(values) == 0 {
		return Decimal{}, nil
	}
	if budget.MaxWork == 0 || uint64(len(values)) <= budget.MaxWork {
		if result, ok := sumInlineSinglePass(values); ok {
			if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
				return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
			}
			return result, nil
		}
	}
	return sumPlanned(values, budget, op)
}

// sumPlanned is the planned Sum of a nonempty list: the header scan, the
// charges and the admissions, then the inline or the limb accumulators. It
// owns every budget refusal.
func sumPlanned(values []Decimal, budget limits, op string) (Decimal, error) {
	if err := budget.checkWork(op, uint64(len(values)), true); err != nil {
		return Decimal{}, err
	}
	p, ok := sumScan(values)
	if !ok {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	if err := budget.checkDigits(op, p.envelope, true); err != nil {
		return Decimal{}, err
	}
	work, ok := sumCharges(p.shape, p.envelope)
	if err := budget.checkWork(op, work, ok); err != nil {
		return Decimal{}, err
	}
	if !p.shape.Nonzero {
		return zeroDecimal(p.shape.MinExponent), nil
	}
	if p.inline {
		return sumInline(values, p.shape.MinExponent), nil
	}
	return sumLimbs(values, p, budget, op)
}

// sumInlineSinglePass accumulates inline operands within 19 exponent places
// in one pass using a signed 256-bit two's-complement register accumulator.
// Each scaled operand is below 2^128·10^19 < 2^192, so fewer than 2^63 of
// them stay strictly inside (-2^255, 2^255), and rescaling the accumulator
// on a new minimum exponent is exact modulo 2^256. ok is false if any operand
// is slow or the exponent window exceeds 19.
func sumInlineSinglePass(values []Decimal) (Decimal, bool) {
	v0 := values[0]
	if v0.slow != nil {
		return Decimal{}, false
	}
	// Same-scale and small-delta mixed-scale SIMD fast paths: reinterpret []Decimal
	// as 4-word [slow, lo, hi, meta] quads on 64-bit !purego targets without allocating.
	if bits.UintSize == 64 && !unsafeutil.PureGo && len(values) >= 8 && v0.words.hi == 0 {
		if quads := unsafeutil.Uint64View(values); len(quads) == 4*len(values) {
			e0 := v0.exponent()
			if values[1].exponent() == e0 && values[2].exponent() == e0 && values[3].exponent() == e0 {
				if magLo, magHi, neg, ok := simd.SumDecimalQuads(quads); ok {
					return inlineDecimal(uint128{lo: magLo, hi: magHi}, e0, neg), true
				}
			}
			if magLo, magHi, minExp, neg, ok := simd.SumDecimalQuadsMixed(quads); ok {
				return inlineDecimal(uint128{lo: magLo, hi: magHi}, minExp, neg), true
			}
		}
	}
	emin := v0.exponent()
	emax := emin
	var a0, a1, a2, a3 uint64
	for i := range values {
		v := values[i]
		if v.slow != nil {
			return Decimal{}, false
		}
		e := v.exponent()
		if e < emin {
			if int64(emax)-int64(e) > 19 {
				return Decimal{}, false
			}
			if a0|a1|a2|a3 != 0 {
				m := pow10Words[(emin-e)&31]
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
			emax = e
			if int64(emax)-int64(emin) > 19 {
				return Decimal{}, false
			}
		}
		scale := pow10Words[(e-emin)&31]
		t1, t0 := bits.Mul64(v.words.lo, scale)
		var t2 uint64
		if v.words.hi != 0 {
			h1, l1 := bits.Mul64(v.words.hi, scale)
			var c uint64
			t1, c = bits.Add64(t1, l1, 0)
			t2 = h1 + c
		}
		// Branchless two's-complement add/subtract: sign is 0 or 1, mask is
		// 0 or ^0, so (t^mask)+sign equals +t for nonnegative and -t for negative.
		sign := uint64(v.meta) >> 63
		mask := uint64(int64(v.meta) >> 63)
		var c uint64
		a0, c = bits.Add64(a0, t0^mask, sign)
		a1, c = bits.Add64(a1, t1^mask, c)
		a2, c = bits.Add64(a2, t2^mask, c)
		a3 += mask + c
	}
	return finishSumWide(a0, a1, a2, a3, emin), true
}

func finishSumWide(a0, a1, a2, a3 uint64, emin int32) Decimal {
	if a0|a1|a2|a3 == 0 {
		return zeroDecimal(emin)
	}
	resultNegative := int64(a3) < 0
	if resultNegative {
		var b uint64
		a0, b = bits.Sub64(0, a0, 0)
		a1, b = bits.Sub64(0, a1, b)
		a2, b = bits.Sub64(0, a2, b)
		a3 = 0 - a3 - b
	}
	if a2|a3 == 0 {
		return inlineDecimal(uint128{a0, a1}, emin, resultNegative)
	}
	// At most 2^255 < 10^77: five base-10^18 limbs.
	w := wide256{a0, a1, a2, a3}
	var ls [5]uint64
	n := 0
	for w != (wide256{}) {
		ls[n] = w.divPow10(decimalLimbDigits)
		n++
	}
	return publishScratch(ls[:n], emin, resultNegative)
}

// sumInline adds inline operands within 19 exponent places of emin in a
// signed 256-bit register accumulator: each scaled operand is below
// 2^128·10^19 < 2^192, so fewer than 2^63 of them stay inside (-2^255, 2^255).
// It returns exactly what sumLimbs returns (TestSumInlineMatchesLimbs).
func sumInline(values []Decimal, emin int32) Decimal {
	if bits.UintSize == 64 && !unsafeutil.PureGo && len(values) >= 8 &&
		values[0].slow == nil && values[0].words.hi == 0 {
		if quads := unsafeutil.Uint64View(values); len(quads) == 4*len(values) {
			e0 := values[0].exponent()
			if values[1].exponent() == e0 && values[2].exponent() == e0 && values[3].exponent() == e0 {
				if magLo, magHi, neg, ok := simd.SumDecimalQuads(quads); ok {
					return inlineDecimal(uint128{lo: magLo, hi: magHi}, e0, neg)
				}
			}
			if magLo, magHi, minExp, neg, ok := simd.SumDecimalQuadsMixed(quads); ok {
				return inlineDecimal(uint128{lo: magLo, hi: magHi}, minExp, neg)
			}
		}
	}
	if !unsafeutil.PureGo && len(values) >= 16 &&
		values[0].words.hi == 0 && values[0].words.lo <= 0xFFFF_FFFF && !values[0].negative() &&
		int64(values[0].exponent())-int64(emin) <= 9 {
		if res, ok := sumInlineMixedUint32SIMD(values, emin); ok {
			return res
		}
	}
	var a0, a1, a2, a3 uint64
	for i := range values {
		v := values[i]
		scale := pow10Words[(v.exponent()-emin)&31]
		t1, t0 := bits.Mul64(v.words.lo, scale)
		var t2 uint64
		if v.words.hi != 0 {
			h1, l1 := bits.Mul64(v.words.hi, scale)
			var c uint64
			t1, c = bits.Add64(t1, l1, 0)
			t2 = h1 + c
		}
		sign := uint64(v.meta) >> 63
		mask := uint64(int64(v.meta) >> 63)
		var c uint64
		a0, c = bits.Add64(a0, t0^mask, sign)
		a1, c = bits.Add64(a1, t1^mask, c)
		a2, c = bits.Add64(a2, t2^mask, c)
		a3 += mask + c
	}
	return finishSumWide(a0, a1, a2, a3, emin)
}

// sumInlineMixedUint32SIMD accelerates mixed-scale Sum via simd.ScaleAccumUint32
// when all coefficients fit uint32, are non-negative, and lie within 9 exponent
// places of emin.
//
//go:noinline
func sumInlineMixedUint32SIMD(values []Decimal, emin int32) (Decimal, bool) {
	var coeffs, scales [64]uint32
	var accHi, accLo uint64
	for off := 0; off < len(values); off += len(coeffs) {
		n := min(len(values)-off, len(coeffs))
		for j := range n {
			v := values[off+j]
			d := int64(v.exponent()) - int64(emin)
			if v.words.hi != 0 || v.words.lo > 0xFFFF_FFFF || v.negative() || d < 0 || d > 9 {
				return Decimal{}, false
			}
			coeffs[j] = uint32(v.words.lo)
			scales[j] = uint32(pow10Words[d&31])
		}
		hi, lo := simd.ScaleAccumUint32(coeffs[:n], scales[:n])
		var c uint64
		accLo, c = bits.Add64(accLo, lo, 0)
		accHi += hi + c
	}
	return inlineDecimal(uint128{lo: accLo, hi: accHi}, emin, false), true
}

// sumAccumulateShifted adds v*10^offset into normalized base-10^18 slice acc
// in place, maintaining acc[i] < decimalLimbBase. Returns any carry past len(acc).
func sumAccumulateShifted(acc []uint64, v *coefficientView, offset uint64) uint64 {
	q, r := int(offset/decimalLimbDigits), int(offset%decimalLimbDigits)
	var carry uint64
	if r == 0 {
		for j := range v.count {
			s := acc[q+j] + v.limb(j) + carry
			if s >= decimalLimbBase {
				s -= decimalLimbBase
				carry = 1
			} else {
				carry = 0
			}
			acc[q+j] = s
		}
	} else {
		scale := pow10Words[r&31]
		var prevHi uint64
		for j := range v.count {
			pHi, pLo := bits.Mul64(v.limb(j), scale)
			hi, lo := limbs.DivBase128(pHi, pLo)
			// lo + prevHi < 10^18 always (lo is a multiple of 10^r and prevHi < 10^r).
			s := acc[q+j] + (lo + prevHi) + carry
			if s >= decimalLimbBase {
				s -= decimalLimbBase
				carry = 1
			} else {
				carry = 0
			}
			acc[q+j] = s
			prevHi = hi
		}
		carry += prevHi
	}
	for idx := q + v.count; carry != 0 && idx < len(acc); idx++ {
		s := acc[idx] + carry
		if s >= decimalLimbBase {
			acc[idx] = s - decimalLimbBase
			carry = 1
		} else {
			acc[idx] = s
			carry = 0
		}
	}
	return carry
}

// sumLimbs is the general path: two normalized base-10^18 accumulators of
// digitLimbs(L)+1 limbs each, in one scratch allocation.
func sumLimbs(values []Decimal, p sumPlan, budget limits, op string) (Decimal, error) {
	emin := int64(p.shape.MinExponent)
	width, count, err := sumScratch(p.envelope, op)
	if err != nil {
		return Decimal{}, err
	}
	var stack [2 * sumStackLimbs]uint64
	var scratch []uint64
	if count <= len(stack) {
		scratch = stack[:count]
	} else {
		if err := budget.checkAlloc(op, uint64(count)*8); err != nil {
			return Decimal{}, err
		}
		scratch = make([]uint64, count)
	}
	positive, negative := scratch[:width], scratch[width:]
	for i := range values {
		v := values[i]
		if v.isZero() {
			continue
		}
		acc := positive
		if v.negative() {
			acc = negative
		}
		offset := uint64(int64(v.exponent()) - emin)
		view := coefficientViewOf(v)
		sumAccumulateShifted(acc, &view, offset)
	}
	resultNegative := false
	if sumLimbsLess(positive, negative) {
		positive, negative = negative, positive
		resultNegative = true
	}
	if width <= sumStackLimbs {
		var out [sumStackLimbs]uint64
		sumDifference(out[:width], positive, negative)
		return publishScratch(out[:width], int32(emin), resultNegative), nil
	}
	if err := publishAllocCheck(budget, p.envelope, width, op); err != nil {
		return Decimal{}, err
	}
	out := make([]uint64, width)
	sumDifference(out, positive, negative)
	return publishOwned(out, int32(emin), resultNegative), nil
}

// sumDifference writes positive − negative (normalized base-10^18, positive
// not smaller) into out.
func sumDifference(out, positive, negative []uint64) {
	var borrow uint64
	for j := range positive {
		pv, nv := positive[j], negative[j]
		if pv < nv+borrow {
			out[j] = pv + decimalLimbBase - nv - borrow
			borrow = 1
		} else {
			out[j] = pv - nv - borrow
			borrow = 0
		}
	}
}

// sumScratch plans the general path's buffers for a digit envelope: two
// accumulators of width = digitLimbs(L) + 1 limbs, admitted physically as one
// allocation of 2·width limbs.
func sumScratch(envelope uint64, op string) (width uint64, count int, err error) {
	width = digitLimbs(envelope) + 1
	count, err = arithmeticPhysicalLimbCount(2*width, op)
	return width, count, err
}

// sumStackLimbs bounds the accumulators and result kept on the stack, so
// a sum of up to ~550 digits allocates only its published slice.
const sumStackLimbs = 32

func sumLimbsLess(a, b []uint64) bool {
	for j, v := range slices.Backward(a) {
		if v != b[j] {
			return v < b[j]
		}
	}
	return false
}
