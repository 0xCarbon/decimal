// SPDX-License-Identifier: Apache-2.0

package cost

import (
	"math"
	"math/big"
	"math/bits"
	"strconv"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/limbs"
)

const radixStackWords = 64 // stack cap in core/limbs/radix.go

func fromWords64HeapBytes(t *costTally, nWords64 uint64) uint64 {
	if nWords64 <= 32 || nWords64 > math.MaxInt/8 {
		return 0
	}
	var heap uint64
	if nWords64 > radixStackWords {
		heap = allocBound(t, t.mul(8, nWords64))
	}
	arena := uint64(limbs.FromWords64ArenaLimbs(int(nWords64)))
	if arena > 0 {
		heap = t.add(heap, allocBound(t, t.mul(8, arena)))
	}
	return heap
}

func toWords64HeapBytes(t *costTally, nLimbs uint64) uint64 {
	if nLimbs <= 32 || nLimbs > math.MaxInt/8 {
		return 0
	}
	var heap uint64
	nWords64 := uint64(limbs.LimbsToWords64Len(int(nLimbs)))
	if nWords64 > radixStackWords {
		heap = allocBound(t, t.mul(8, nWords64))
	}
	arena := uint64(limbs.ToWords64ArenaLimbs(int(nLimbs)))
	if arena > 0 {
		heap = t.add(heap, allocBound(t, t.mul(8, arena)))
	}
	return heap
}

// --- Rational conversions ---

func ratZeroCost() Cost { return Cost{WorkUnits: 4, Digits: 1} }

func ratWords(bitCount uint64) uint64 { return (bitCount + 63) / 64 }

func ratPowerWords(k uint64) (uint64, bool) {
	hi, lo := bits.Mul64(k, 332193)
	if hi != 0 {
		return 0, false
	}
	return ratWords(lo/100000 + 1), true
}

func ratPowerCharge(w uint64) (uint64, bool) {
	sq, ok := checkedMul(w, w)
	if !ok {
		return 0, false
	}
	four, ok := checkedMul(sq, 4)
	if !ok {
		return 0, false
	}
	return checkedAdd((four+2)/3, w)
}

func ratQuotientDivisionCharge(wq, wb uint64) (uint64, bool) {
	t, ok := checkedMul(wq+1, wb+1)
	if !ok {
		return 0, false
	}
	return checkedMul(t, 2)
}

func ratDivisionCharge(wa, wb uint64) (uint64, bool) {
	if wa < wb {
		return checkedAdd(wa, wb)
	}
	t, ok := checkedMul(wa-wb+2, wb+1)
	if !ok {
		return 0, false
	}
	return checkedMul(t, 2)
}

func binaryEnvelope(n uint64) (u, w uint64, ok bool) {
	q, rem := n/100000, n%100000
	u, ok = checkedMul(q, 30103)
	if !ok {
		return 0, 0, false
	}
	if u, ok = checkedAdd(u, rem*30103/100000+1); !ok {
		return 0, 0, false
	}
	t, ok := checkedMul(1+(u-1)/9, 2)
	if !ok {
		return 0, 0, false
	}
	square, ok := checkedMul(t, t)
	if !ok {
		return 0, 0, false
	}
	w, ok = checkedAdd(square, t)
	return u, w, ok
}

func binaryAdmitted(sourceBytes, digits uint64) bool {
	maxObject := currentTarget.maxObjectBytes
	maxAddress := currentTarget.maxAddressBytes
	if maxObject == 0 {
		return false
	}
	limbs := digitLimbs(digits)
	if limbs > maxPhysicalLimbs {
		return false
	}
	result, ok := roundObject(limbs*8 + slowHolderBytes)
	if !ok || result > maxObject {
		return false
	}
	source, ok := roundObject(sourceBytes)
	if !ok {
		return false
	}
	total, ok := checkedAdd(result, source)
	return ok && total <= maxAddress
}

func ratConversionCharge(wq uint64) (uint64, uint64, bool) {
	bitCount, ok := checkedMul(wq, 64)
	if !ok {
		return 0, 0, false
	}
	u, _, ok := binaryEnvelope(bitCount)
	if !ok {
		return 0, 0, false
	}
	c, ok := checkedMul(u, 1+(u-1)/9)
	return c, u, ok
}

func ratScratchBytes(w uint64) (uint64, bool) {
	factor, ok := checkedMul(w, 8*(8+uint64(bits.Len64(w))))
	if !ok {
		return 0, false
	}
	return checkedAdd(factor, 8192)
}

func ratAdmitted(operandWords, resultDigits uint64) bool {
	maxObject := currentTarget.maxObjectBytes
	maxAddress := currentTarget.maxAddressBytes
	if maxObject == 0 {
		return false
	}
	scratch, ok := ratScratchBytes(operandWords)
	if !ok || scratch > maxAddress {
		return false
	}
	limbs := digitLimbs(resultDigits)
	if limbs > maxPhysicalLimbs {
		return false
	}
	result, ok := roundObject(limbs*8 + slowHolderBytes)
	if !ok || result > maxObject {
		return false
	}
	total, ok := checkedAdd(scratch, result)
	return ok && total <= maxAddress
}

func ratMaxFives(bd, a uint64) uint64 {
	hi, lo := bits.Mul64(bd-a, 430676558073393051)
	q, _ := bits.Div64(hi, lo, 1_000_000_000_000_000_000)
	return q
}

func ratExactTerms(bn, bd, bMax, m uint64) (charge, operandWords, quotientBound uint64, ok bool) {
	wn, wd := ratWords(bn), ratWords(bd)
	loop, ok1 := checkedMul(bMax, wd+1)
	quo, ok2 := ratDivisionCharge(wn, wd)
	wm, ok3 := ratPowerWords(m)
	power, ok4 := ratPowerCharge(wm)
	scale, ok5 := checkedMul(wn, wm)
	conversion, uc, ok6 := ratConversionCharge(wn + wm)
	charge, ok7 := checkedSum(loop, quo, power, scale, conversion, wn, wd)
	operands, ok8 := checkedSum(wn, wd, wn, wm)
	return charge, operands, uc, ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 && ok8
}

func ratExactWorst(bn, bd uint64) (charge, operandWords, quotientBound uint64, ok bool) {
	bMax := ratMaxFives(bd, 0)
	m := bMax
	if bd > 0 {
		m = max(bMax, bd-1)
	}
	return ratExactTerms(bn, bd, bMax, m)
}

func ratAdjustedLow(bn, bd uint64) (int64, bool) {
	if bn > math.MaxInt64 || bd > math.MaxInt64 {
		return 0, false
	}
	x := int64(bn) - int64(bd) - 1
	const low, high = 301029995663981195, 301029995663981196
	magnitude, c := uint64(x), uint64(low)
	if x < 0 {
		magnitude, c = uint64(-x), high
	}
	hi, lo := bits.Mul64(magnitude, c)
	if hi >= 1_000_000_000_000_000_000 {
		return 0, false
	}
	q, rem := bits.Div64(hi, lo, 1_000_000_000_000_000_000)
	if x >= 0 {
		return int64(q), true
	}
	if rem != 0 {
		q++
	}
	return -int64(q), true
}

type ratPlan struct {
	tiny          bool
	k             int64
	charge        uint64
	operandWords  uint64
	quotientBound uint64
	ok            bool
}

type ratSource struct {
	bn, bd uint64
}

func (s *ratSource) plan(t int64) ratPlan {
	var p ratPlan
	if t == math.MinInt64 {
		return p
	}
	p.k = -t
	wn, wd := ratWords(s.bn), ratWords(s.bd)
	if p.k < 0 {
		j := uint64(-p.k)
		hi, lo := bits.Mul64(j, 33219280948873623)
		if hi >= 10_000_000_000_000_000 {
			p.tiny, p.charge, p.ok = true, 1, true
			return p
		}
		floor, _ := bits.Div64(hi, lo, 10_000_000_000_000_000)
		if s.bn+1 < s.bd+floor {
			p.tiny, p.charge, p.ok = true, 1, true
			return p
		}
		wj, ok := ratPowerWords(j)
		if !ok {
			return p
		}
		wD := wd + wj
		power, ok1 := ratPowerCharge(wj)
		scale, ok2 := checkedMul(wd, wj)
		wq := uint64(1)
		if s.bn+1 > s.bd+floor {
			wq = ratWords(s.bn + 1 - s.bd - floor)
		}
		division, ok3 := ratQuotientDivisionCharge(wq, wD)
		conversion, uq, ok4 := ratConversionCharge(wq)
		charge, ok5 := checkedSum(power, scale, division, conversion, wn, wD)
		p.operandWords, _ = checkedSum(wn, wD, wq)
		p.charge, p.quotientBound = charge, uq
		p.ok = ok1 && ok2 && ok3 && ok4 && ok5
		return p
	}
	wk, ok := ratPowerWords(uint64(p.k))
	if !ok {
		return p
	}
	wN := wn + wk
	power, ok1 := ratPowerCharge(wk)
	scale, ok2 := checkedMul(wn, wk)
	division, ok3 := ratDivisionCharge(wN, wd)
	wq := uint64(1)
	if wN >= wd {
		wq = wN - wd + 1
	}
	conversion, uq, ok4 := ratConversionCharge(wq)
	charge, ok5 := checkedSum(power, scale, division, conversion, wN, wd)
	p.operandWords, _ = checkedSum(wN, wd, wq)
	p.charge, p.quotientBound = charge, uq
	p.ok = ok1 && ok2 && ok3 && ok4 && ok5
	return p
}

func ratCost(charge uint64, operandWords []uint64, nmax uint64) (Cost, error) {
	var t costTally
	work, ok := contextFinalCharge(charge, nmax)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	var heap uint64
	for _, w := range operandWords {
		scratch, ok := ratScratchBytes(w)
		if !ok {
			return estimateError(ErrInsufficientStorage)
		}
		heap = t.add(heap, scratch)
	}
	count := digitLimbs(nmax)
	if len(operandWords) > 0 {
		heap = t.add(heap, allocBound(&t, t.mul(8, count+1)))
	}
	heap = t.add(heap, publishBytes(&t, nmax, count))
	return finishCost(&t, Cost{WorkUnits: work, Digits: nmax, HeapBytes: heap})
}

func estimateFromRatExact(numBits, denBits uint64) (Cost, error) {
	if numBits == 0 {
		return ratZeroCost(), nil
	}
	if denBits == 0 {
		return estimateError(ErrConversionSyntax)
	}
	charge, words, uc, ok := ratExactWorst(numBits, denBits)
	if !ok || !ratAdmitted(words, uc+1) {
		return estimateError(ErrInsufficientStorage)
	}
	return ratCost(charge, []uint64{words}, uc)
}

// EstimateFromRatToExponent bounds converting a rational of (numBits, denBits)
// to a decimal at target exponent.
func EstimateFromRatToExponent(numBits, denBits uint64, target int32) (Cost, error) {
	if numBits == 0 {
		return ratZeroCost(), nil
	}
	if denBits == 0 {
		return estimateError(ErrConversionSyntax)
	}
	s := ratSource{bn: numBits, bd: denBits}
	p := s.plan(int64(target))
	if !p.ok || !p.tiny && !ratAdmitted(p.operandWords, p.quotientBound+1) {
		return estimateError(ErrInsufficientStorage)
	}
	if p.tiny {
		return ratCost(p.charge, nil, 1)
	}
	return ratCost(p.charge, []uint64{p.operandWords}, p.quotientBound+1)
}

// EstimateFromRat bounds converting a rational of (numBits, denBits) under ctx.
func EstimateFromRat(numBits, denBits uint64, ctx arith.ContextSpec) (Cost, error) {
	if ctx.Precision == 0 {
		return estimateFromRatExact(numBits, denBits)
	}
	if numBits == 0 {
		return ratZeroCost(), nil
	}
	if denBits == 0 {
		return estimateError(ErrConversionSyntax)
	}
	aLow, ok := ratAdjustedLow(numBits, denBits)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	precision := int64(ctx.Precision)
	tPrime := aLow - precision + 1
	if ctx.Guarded {
		tPrime = max(tPrime, int64(ctx.Emin)-(precision-1))
	}
	var t costTally
	var spent uint64
	var wordsBuf [2]uint64
	words := wordsBuf[:0]
	if uint64(ctx.Precision) > t.add(numBits, denBits) && !t.overflow {
		charge, w, uc, ok := ratExactWorst(numBits, denBits)
		if !ok || !ratAdmitted(w, uc+1) {
			return estimateError(ErrInsufficientStorage)
		}
		spent, words = charge, append(words, w)
	}
	s := ratSource{bn: numBits, bd: denBits}
	p := s.plan(tPrime)
	charge := t.add(spent, p.charge)
	if !p.ok || t.overflow || !p.tiny && !ratAdmitted(p.operandWords, p.quotientBound+1) {
		return estimateError(ErrInsufficientStorage)
	}
	if !p.tiny {
		words = append(words, p.operandWords)
	}
	return ratCost(charge, words, uint64(ctx.Precision))
}

// --- Float64 conversions ---

func float64Nonfinite(f float64) bool { return math.IsNaN(f) || math.IsInf(f, 0) }

func binary64Parts(f float64) (negative bool, m uint64, e int64) {
	b := math.Float64bits(f)
	negative = b>>63 != 0
	exp := int64(b>>52) & 0x7FF
	frac := b & (1<<52 - 1)
	if exp == 0 {
		m, e = frac, -1074
	} else {
		m, e = frac|1<<52, exp-1075
	}
	if m == 0 {
		return negative, 0, 0
	}
	shift := bits.TrailingZeros64(m)
	return negative, m >> shift, e + int64(shift)
}

func binary64Passes(e int64) uint64 {
	if e >= 0 {
		return uint64(e+28) / 29
	}
	return uint64(-e+12) / 13
}

// expandDyadicDigits computes the exact decimal digit count and exponent x = min(e, 0)
// of the odd-significand dyadic rational m * 2^e (m < 2^53, -1074 <= e <= 1023)
// using a zero-allocation stack base-10^9 expansion.
func expandDyadicDigits(m uint64, e int64) (digits uint64, x int64) {
	const base = 1_000_000_000
	var buf [binary64TariffLimbs]uint32
	n := 0
	for v := m; v != 0; {
		buf[n] = uint32(v % base)
		v /= base
		n++
	}
	mulBy := func(factor uint64) {
		var carry uint64
		for i := range n {
			p := uint64(buf[i])*factor + carry
			carry = p / base
			buf[i] = uint32(p - carry*base)
		}
		for carry != 0 {
			q := carry / base
			buf[n] = uint32(carry - q*base)
			carry = q
			n++
		}
	}
	if e >= 0 {
		rem := uint64(e)
		for rem >= 29 {
			mulBy(1 << 29)
			rem -= 29
		}
		if rem > 0 {
			mulBy(1 << rem)
		}
		x = 0
	} else {
		x = e
		rem := uint64(-e)
		for rem >= 13 {
			mulBy(1_220_703_125) // 5^13
			rem -= 13
		}
		if rem > 0 {
			f := uint64(1)
			for range rem {
				f *= 5
			}
			mulBy(f)
		}
	}
	if n == 0 {
		return 0, x
	}
	return uint64(n-1)*9 + uint64(arith.Digits10Word(uint64(buf[n-1]))), x
}

// EstimateFromFloat64ToExponent bounds converting float64 f to target exponent.
func EstimateFromFloat64ToExponent(f float64, target int32) (Cost, error) {
	if float64Nonfinite(f) {
		return estimateError(ErrConversionSyntax)
	}
	_, m, e := binary64Parts(f)
	if m == 0 {
		return ratZeroCost(), nil
	}
	t := int64(target)
	x := min(e, 0)
	var pad uint64
	if t < x {
		pad = uint64(x - t)
	}
	var tally costTally
	charge := tally.add(binary64Passes(e)*binary64TariffLimbs, (pad+8)/9)
	d, x := expandDyadicDigits(m, e)
	var n uint64
	var heap uint64
	switch {
	case pad != 0:
		n = tally.add(d, pad)
		count := digitLimbs(n)
		if count >= binary64Limbs {
			if !ratAdmitted(0, tally.mul(n, 2)) {
				return estimateError(ErrInsufficientStorage)
			}
			heap = allocBound(&tally, tally.mul(8, count+1))
		}
		heap = tally.add(heap, publishBytes(&tally, n, count))
	default:
		drop := uint64(t - x)
		n = 1
		if d > drop {
			n = d - drop + 1
		}
		heap = publishBytes(&tally, n, digitLimbs(n))
	}
	work, ok := contextFinalCharge(charge, n)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	return finishCost(&tally, Cost{WorkUnits: work, Digits: n, HeapBytes: heap})
}

// EstimateFromFloat64 bounds converting float64 f under ctx.
func EstimateFromFloat64(f float64, ctx arith.ContextSpec) (Cost, error) {
	if float64Nonfinite(f) {
		return estimateError(ErrConversionSyntax)
	}
	_, m, e := binary64Parts(f)
	if m == 0 {
		return ratZeroCost(), nil
	}
	d, x := expandDyadicDigits(m, e)
	n := d
	if p := uint64(ctx.Precision); p != 0 {
		n = min(d, p)
		if a := x + int64(d) - 1; ctx.Guarded && (a > int64(ctx.Emax) || d > p && a == int64(ctx.Emax)) {
			n = p
		}
	}
	return ratCost(binary64Passes(e)*binary64TariffLimbs, nil, n)
}

// --- BigInt / Rat / Binary conversions ---

type bigIntIngressPlan struct {
	u, w, limbs uint64
}

func bigIntIngressPreflight(n uint64, budget Budget, target targetLimits) (bigIntIngressPlan, bool) {
	if n == 0 || target.wordBits != 32 && target.wordBits != 64 || target.maxInt == 0 || target.maxObjectBytes == 0 || target.maxAddressBytes == 0 {
		return bigIntIngressPlan{}, false
	}
	q, r := n/100000, n%100000
	qpart, ok := checkedMul(q, 30103)
	if !ok {
		return bigIntIngressPlan{}, false
	}
	u, ok := checkedAdd(qpart, r*30103/100000)
	if !ok {
		return bigIntIngressPlan{}, false
	}
	u, ok = checkedAdd(u, 1)
	if !ok || !admitted(budget.MaxInputDigits, u, true) || !admitted(budget.MaxDigits, u, true) {
		return bigIntIngressPlan{}, false
	}
	plan := bigIntIngressPlan{u: u, limbs: digitLimbs(u)}
	if budget.MaxWork != 0 {
		t, ok := checkedMul(tariffTiles(u), 2)
		if !ok {
			return bigIntIngressPlan{}, false
		}
		square, ok := checkedMul(t, t)
		if !ok {
			return bigIntIngressPlan{}, false
		}
		plan.w, ok = checkedAdd(square, t)
		if !ok || plan.w > budget.MaxWork {
			return bigIntIngressPlan{}, false
		}
	}
	outputBytes, ok := checkedMul(plan.limbs, 8)
	if !ok || plan.limbs > target.maxInt || plan.limbs > (uint64(1)<<29)-1 || outputBytes > target.maxInt || slowHolderBytes > target.maxInt {
		return bigIntIngressPlan{}, false
	}
	sourceWords := 1 + (n-1)/target.wordBits
	if sourceWords > target.maxInt {
		return bigIntIngressPlan{}, false
	}
	sourceBytes, ok := checkedMul(sourceWords, target.wordBits/8)
	if !ok || sourceBytes > target.maxInt {
		return bigIntIngressPlan{}, false
	}
	sourceRounded, ok1 := roundObject(sourceBytes)
	outputRounded, ok2 := roundObject(outputBytes)
	holderRounded, ok3 := roundObject(slowHolderBytes)
	if !ok1 || !ok2 || !ok3 || outputRounded > target.maxObjectBytes || holderRounded > target.maxObjectBytes {
		return bigIntIngressPlan{}, false
	}
	total, ok := checkedSum(sourceRounded, outputRounded, holderRounded)
	if !ok || total > target.maxAddressBytes {
		return bigIntIngressPlan{}, false
	}
	return plan, true
}

func bigIntEgressWork(input, output uint64) (uint64, bool) {
	a, b := 1+(input-1)/9, 1+(output-1)/9
	total, ok := checkedAdd(a, b)
	if !ok {
		return 0, false
	}
	square, ok := checkedMul(total, total)
	if !ok {
		return 0, false
	}
	return checkedAdd(square, total)
}

func bigIntEgressWords(digits uint64) (int, bool) {
	target := currentTarget
	if digits == 0 || target.wordBits != 32 && target.wordBits != 64 || target.maxInt == 0 {
		return 0, false
	}
	q, r := digits/100000, digits%100000
	whole, ok := checkedMul(q, 332193)
	if !ok {
		return 0, false
	}
	partial := (r*332193 + 99999) / 100000
	bitBound, ok := checkedAdd(whole, partial)
	if !ok || bitBound == 0 {
		return 0, false
	}
	count := 1 + (bitBound-1)/target.wordBits
	wb := target.wordBits / 8
	bytes, ok := checkedMul(count, wb)
	if !ok || count > target.maxInt || bytes > target.maxInt {
		return 0, false
	}
	roundedBytes, ok1 := roundObject(bytes)
	roundedObject, ok2 := roundObject(bigIntObjectBytes)
	total, ok3 := checkedAdd(roundedBytes, roundedObject)
	if !ok1 || !ok2 || !ok3 || roundedBytes > target.maxObjectBytes || roundedObject > target.maxObjectBytes || total > target.maxAddressBytes {
		return 0, false
	}
	return int(count), true
}

func ratEgressCharge(digits, j, z uint64) (work, wc, wj uint64, ok bool) {
	numeratorDigits := digits - z
	wc = ratWords(numeratorDigits*332193/100000 + 1)
	wj, okj := ratPowerWords(j)
	power, okp := ratPowerCharge(wj)
	loop, okl := checkedMul(j+1, wc)
	convert, okc := bigIntEgressWork(numeratorDigits, numeratorDigits)
	var strip uint64
	if z > 0 {
		strip = digits
	}
	work, okw := checkedSum(convert, loop, power, wj, strip)
	return work, wc, wj, okj && okp && okl && okc && okw
}

// EstimateFromBigInt bounds converting a *big.Int of bitLen bits to Decimal.
func EstimateFromBigInt(bitLen uint64) (Cost, error) {
	if bitLen == 0 {
		return Cost{WorkUnits: 1, Digits: 1, InputDigits: 1}, nil
	}
	plan, ok := bigIntIngressPreflight(bitLen, Budget{MaxWork: math.MaxUint64}, currentTarget)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	var t costTally
	nWords64 := 1 + (bitLen-1)/64
	heap := t.add(publishBytes(&t, plan.u, plan.limbs), fromWords64HeapBytes(&t, nWords64))
	return finishCost(&t, Cost{
		WorkUnits:   plan.w,
		Digits:      plan.u,
		InputDigits: plan.u,
		HeapBytes:   heap,
	})
}

func estimateBigInt(x Shape) (Cost, error) {
	var t costTally
	if x.Digits == 0 {
		return finishCost(&t, Cost{HeapBytes: allocBound(&t, bigIntBytes)})
	}
	d := x.Digits
	var result uint64
	if x.Exponent < 0 {
		drop := uint64(-int64(x.Exponent))
		if drop >= d {
			return estimateError(ErrNonIntegral)
		}
		result = d - drop
	} else {
		result = t.add(d, uint64(x.Exponent))
	}
	work, ok := bigIntEgressWork(d, result)
	if !ok || t.overflow {
		return estimateError(ErrInsufficientStorage)
	}
	words, ok := bigIntEgressWords(result)
	if !ok {
		return estimateError(ErrInsufficientStorage)
	}
	heap := t.add(allocBound(&t, t.mul(uint64(words), wordBytes)), allocBound(&t, bigIntBytes))
	if x.Exponent >= 0 {
		heap = t.add(heap, toWords64HeapBytes(&t, digitLimbs(d)))
	}
	return finishCost(&t, Cost{WorkUnits: work, Digits: result, InputDigits: d, HeapBytes: heap})
}

// EstimateBigInt bounds converting x to a *big.Int.
func EstimateBigInt(x Shape) (Cost, error) {
	return estimateBigInt(x)
}

// EstimateRat bounds converting x to a *big.Rat.
func EstimateRat(x Shape) (Cost, error) {
	if x.Digits == 0 {
		var t costTally
		return finishCost(&t, Cost{HeapBytes: allocBound(&t, bigRatBytes)})
	}
	d := x.Digits
	if x.Exponent >= 0 {
		c, err := estimateBigInt(x)
		if err != nil {
			return c, err
		}
		var t costTally
		c.HeapBytes = t.add(c.HeapBytes, allocBound(&t, bigRatBytes))
		return finishCost(&t, c)
	}
	j := uint64(-int64(x.Exponent))
	var t costTally
	var c Cost
	c.InputDigits = d
	c.Digits = max(d, t.add(j, 1))
	for z := uint64(0); z <= min(1, d-1, j); z++ {
		work, wc, wj, ok := ratEgressCharge(d, j-z, z)
		if !ok || !ratAdmitted(wc+wj, d-z) {
			return estimateError(ErrInsufficientStorage)
		}
		scratch, ok := ratScratchBytes(wc + wj)
		if !ok {
			return estimateError(ErrInsufficientStorage)
		}
		integer := t.add(allocBound(&t, t.mul(wc, wordBytes)), allocBound(&t, bigIntBytes))
		heap := t.add(
			scratch,
			t.mul(3, integer),
			allocBound(&t, t.mul(wj, wordBytes)),
			allocBound(&t, bigIntBytes),
			allocBound(&t, bigRatBytes),
			t.mul(2, allocBound(&t, wordBytes)),
		)
		if z > 0 {
			heap = t.add(heap, publishBytes(&t, d, digitLimbs(d)))
		}
		c.WorkUnits, c.HeapBytes = max(c.WorkUnits, work), max(c.HeapBytes, heap)
	}
	return finishCost(&t, c)
}

func estimateBinary(n uint64, emptyIsZero bool) (Cost, error) {
	if n == 0 {
		if emptyIsZero {
			return Cost{}, nil
		}
		return estimateError(ErrConversionSyntax)
	}
	var t costTally
	u, w, ok := binaryEnvelope(t.mul(n, 8))
	if !ok || t.overflow || !binaryAdmitted(n, u) {
		return estimateError(ErrInsufficientStorage)
	}
	count := digitLimbs(u) + 1
	nWords64 := (n + 7) / 8
	heap := t.add(publishBytes(&t, u, count), fromWords64HeapBytes(&t, nWords64))
	return finishCost(&t, Cost{
		WorkUnits:   w,
		Digits:      u,
		InputDigits: u,
		HeapBytes:   heap,
	})
}

// EstimateCompose bounds Compose for a big-endian magnitude of coefficientBytes bytes.
func EstimateCompose(coefficientBytes uint64) (Cost, error) {
	return estimateBinary(coefficientBytes, true)
}

// EstimateNewTwosComplement bounds NewTwosComplement for a signed input of bytes bytes.
func EstimateNewTwosComplement(bytes uint64) (Cost, error) {
	return estimateBinary(bytes, false)
}

// --- Display formatting ---

type displayKind uint8

const (
	displayFixed displayKind = iota
	displayScientific
	displayEngineering
)

type displayPlan struct {
	kind                                      displayKind
	n, size, count, keep, fractional, leading uint64
	negative, zero, carry                     bool
	expNegative                               bool
	expMagnitude                              uint64
}

func displayAdd(a, b uint64) (uint64, bool) {
	if a > math.MaxUint64-b {
		return 0, false
	}
	return a + b, true
}

func displayExponent(n uint64, e int32) (negative bool, magnitude uint64) {
	if e >= 0 {
		return false, n - 1 + uint64(e)
	}
	m := uint64(-int64(e))
	if n-1 < m {
		return true, m - (n - 1)
	}
	return false, n - 1 - m
}

func displaySignedIncrement(negative bool, magnitude uint64) (bool, uint64) {
	if negative {
		if magnitude == 1 {
			return false, 0
		}
		return true, magnitude - 1
	}
	return false, magnitude + 1
}

func displayLimit() uint64 {
	return min(currentTarget.maxObjectBytes, uint64(math.MaxInt))
}

func (p *displayPlan) measure() bool {
	var size uint64
	limit := displayLimit()
	add := func(v uint64) bool {
		var ok bool
		size, ok = displayAdd(size, v)
		return ok && size <= limit
	}
	if p.negative && !add(1) {
		return false
	}
	switch p.kind {
	case displayFixed:
		integral := uint64(1)
		if p.count > p.fractional {
			integral = p.count - p.fractional
		}
		if !add(integral) {
			return false
		}
		if p.fractional > 0 && (!add(1) || !add(p.fractional)) {
			return false
		}
	case displayScientific, displayEngineering:
		if !add(p.count) {
			return false
		}
		leading := p.leading
		if p.kind == displayScientific {
			leading = 1
		}
		if p.count > leading && !add(1) {
			return false
		}
		if !add(2) {
			return false
		}
		var scratch [20]byte
		if !add(uint64(len(strconv.AppendUint(scratch[:0], p.expMagnitude, 10)))) {
			return false
		}
	}
	p.size = size
	return true
}

func (p *displayPlan) layout(exponent int32, places uint64, round func(cut uint64)) bool {
	n := p.n
	switch p.kind {
	case displayFixed:
		p.fractional = places
		if p.zero {
			p.count = 1
			break
		}
		if exponent >= 0 || places >= uint64(-int64(exponent)) {
			var grow uint64
			if exponent >= 0 {
				grow = places + uint64(exponent)
			} else {
				grow = places - uint64(-int64(exponent))
			}
			p.keep = n
			var ok bool
			p.count, ok = displayAdd(n, grow)
			if !ok {
				return false
			}
		} else {
			cut := uint64(-int64(exponent)) - places
			round(cut)
		}
	case displayScientific:
		p.expNegative, p.expMagnitude = displayExponent(n, exponent)
		if p.zero {
			p.expNegative, p.expMagnitude = false, 0
			p.count = places
			break
		}
		if places >= n {
			p.keep, p.count = n, places
		} else {
			round(n - places)
			p.count = places
			if p.carry {
				p.expNegative, p.expMagnitude = displaySignedIncrement(p.expNegative, p.expMagnitude)
			}
		}
	case displayEngineering:
		if p.zero {
			p.count, p.leading = 1, 1
			p.expMagnitude = 0
			break
		}
		negative, magnitude := displayExponent(n, exponent)
		var remainder uint64
		if negative {
			remainder = (3 - magnitude%3) % 3
			p.expNegative = true
			p.expMagnitude = magnitude + remainder
		} else {
			remainder = magnitude % 3
			p.expMagnitude = magnitude - remainder
		}
		if p.expMagnitude == 0 {
			p.expNegative = false
		}
		p.leading = remainder + 1
		p.keep, p.count = n, n
		if p.count < p.leading {
			p.count = p.leading
		}
	}
	return p.measure()
}

func estimateDisplay(kind displayKind, x Shape, places uint64, mode arith.RoundingMode) (Cost, error) {
	if !mode.Valid() || kind == displayScientific && places == 0 {
		return estimateError(ErrInvalidContext)
	}
	n := max(x.Digits, 1)
	up := mode != arith.Exact && mode.MayRoundUp(x.Negative)
	stickyUp := mode == arith.AwayFromZero ||
		mode == arith.TowardPositiveInfinity && !x.Negative ||
		mode == arith.TowardNegativeInfinity && x.Negative
	size := func(carry bool) (uint64, bool) {
		p := displayPlan{kind: kind, n: n, negative: x.Negative && x.Digits != 0, zero: x.Digits == 0}
		round := func(cut uint64) {
			if cut >= n {
				p.count = 1
				if carry && (cut == n && up || stickyUp) {
					p.carry = true
				} else {
					p.zero, p.negative = true, false
				}
				return
			}
			p.keep, p.count = n-cut, n-cut
			if carry && up {
				p.carry, p.count = true, n-cut+1
			}
		}
		if !p.layout(x.Exponent, places, round) {
			return 0, false
		}
		return p.size, true
	}
	carried, ok1 := size(true)
	plain, ok2 := size(false)
	if !ok1 || !ok2 {
		return estimateError(ErrInsufficientStorage)
	}
	var t costTally
	out := max(carried, plain)
	return finishCost(&t, Cost{WorkUnits: t.add(n, out), OutputBytes: out, HeapBytes: allocBound(&t, out)})
}

// EstimateFixed bounds fixed-point formatting for x with fractionalDigits places under mode.
func EstimateFixed(x Shape, fractionalDigits uint64, mode arith.RoundingMode) (Cost, error) {
	return estimateDisplay(displayFixed, x, fractionalDigits, mode)
}

// EstimateScientific bounds scientific formatting for x with significantDigits digits under mode.
func EstimateScientific(x Shape, significantDigits uint64, mode arith.RoundingMode) (Cost, error) {
	return estimateDisplay(displayScientific, x, significantDigits, mode)
}

// EstimateEngineering bounds engineering-notation formatting for x.
func EstimateEngineering(x Shape) (Cost, error) {
	return estimateDisplay(displayEngineering, x, 0, arith.TiesToEven)
}

// --- Text / JSON / SQL Scan parsing ---

// textErrorBytes bounds the heap allocation of a DoS-safe parse error whose
// captured input snippet is capped to at most 64 bytes plus length suffix.
func textErrorBytes(t *costTally, n uint64) uint64 {
	return t.add(allocBound(t, errorBytes), allocBound(t, min(n, 128)))
}

func textCap(digits, limit uint64) uint64 {
	if limit != 0 {
		return min(digits, limit)
	}
	return digits
}

func estimateParseExact(inputBytes, maxDigits uint64) (Cost, error) {
	var t costTally
	n := inputBytes
	digits := textCap(max(n, 1), maxDigits)
	count := digitLimbs(digits)
	heap := max(publishBytes(&t, digits, count), textErrorBytes(&t, n))
	return finishCost(&t, Cost{Digits: digits, InputBytes: n, HeapBytes: heap})
}

func parseRoundingCost(t *costTally, n, total, digits uint64) (Cost, error) {
	count := digitLimbs(max(total, 1))
	var heap uint64
	if count+1 > divStackLimbs {
		heap = allocBound(t, t.mul(8, count+1))
	}
	resultCount := digitLimbs(max(digits, 1))
	heap = t.add(heap, publishBytes(t, digits, resultCount))
	heap = max(heap, textErrorBytes(t, n))
	return finishCost(t, Cost{Digits: digits, InputBytes: n, HeapBytes: heap})
}

// EstimateParseToExponent bounds parsing inputBytes of decimal text rounded to target under budget.
func EstimateParseToExponent(inputBytes uint64, target int32, budget Budget) (Cost, error) {
	var t costTally
	n := inputBytes
	total := t.add(n, uint64(int64(math.MaxInt32)-int64(target)))
	total = textCap(total, budget.MaxDigits)
	digits := textCap(t.add(total, 1), budget.MaxDigits)
	return parseRoundingCost(&t, n, total, digits)
}

// EstimateParse bounds parsing inputBytes of decimal text under ctx and budget.
func EstimateParse(inputBytes uint64, ctx arith.ContextSpec, budget Budget) (Cost, error) {
	if ctx.Precision == 0 {
		return estimateParseExact(inputBytes, budget.MaxDigits)
	}
	var t costTally
	n := inputBytes
	result := min(uint64(ctx.Precision), max(n, 1))
	if ctx.Guarded {
		result = uint64(ctx.Precision)
	}
	retained := textCap(min(uint64(ctx.Precision), max(n, 1)), budget.MaxDigits)
	digits := textCap(result, budget.MaxDigits)
	c, err := parseRoundingCost(&t, n, retained, digits)
	if err != nil {
		return c, err
	}
	bare, _ := estimateParseExact(inputBytes, budget.MaxDigits)
	c.HeapBytes = max(c.HeapBytes, bare.HeapBytes)
	return c, nil
}

// EstimateParseJSON bounds parsing rawBytes of JSON decimal text under budget.
func EstimateParseJSON(rawBytes uint64, budget Budget) (Cost, error) {
	var t costTally
	c, err := estimateParseExact(rawBytes, budget.MaxDigits)
	if err != nil {
		return c, err
	}
	c.HeapBytes = t.add(c.HeapBytes, allocBound(&t, rawBytes))
	return finishCost(&t, c)
}

type decimalDecomposer interface {
	Decompose(buf []byte) (form byte, negative bool, coefficient []byte, exponent int32)
}

func int64Magnitude(v int64) uint64 {
	if v < 0 {
		return -uint64(v)
	}
	return uint64(v)
}

func integerSource(src any) (negative bool, magnitude uint64, ok bool) {
	var v int64
	switch s := src.(type) {
	case int64:
		v = s
	case int:
		v = int64(s)
	case int32:
		v = int64(s)
	case int16:
		v = int64(s)
	case int8:
		v = int64(s)
	case uint64:
		return false, s, true
	case uint:
		return false, uint64(s), true
	case uint32:
		return false, uint64(s), true
	case uint16:
		return false, uint64(s), true
	case uint8:
		return false, uint64(s), true
	default:
		return false, 0, false
	}
	return v < 0, int64Magnitude(v), true
}

func safeBitLength(wordCount, top, wordBits uint64) (uint64, bool) {
	topBits := uint64(bits.Len64(top))
	if wordCount == 0 || topBits == 0 || wordBits != 32 && wordBits != 64 || topBits > wordBits {
		return 0, false
	}
	hi, lo := bits.Mul64(wordCount-1, wordBits)
	if hi != 0 {
		return 0, false
	}
	n, carry := bits.Add64(lo, topBits, 0)
	return n, carry == 0
}

func scanBigIntBits(x *big.Int) (uint64, ErrorCode) {
	if x == nil {
		return 0, ErrConversionSyntax
	}
	words := x.Bits()
	if len(words) == 0 {
		return 0, 0
	}
	top := words[len(words)-1]
	if top == 0 {
		return 0, ErrConversionSyntax
	}
	n, ok := safeBitLength(uint64(len(words)), uint64(top), uint64(bits.UintSize))
	if !ok {
		return 0, ErrInsufficientStorage
	}
	return n, 0
}

func scanBigRatBits(r *big.Rat) (bn, bd uint64, code ErrorCode) {
	if r == nil || r.Denom().Sign() <= 0 {
		return 0, 0, ErrConversionSyntax
	}
	bn, cn := scanBigIntBits(r.Num())
	bd, cd := scanBigIntBits(r.Denom())
	if cn == ErrConversionSyntax || cd == ErrConversionSyntax {
		return 0, 0, ErrConversionSyntax
	}
	if cn != 0 {
		return 0, 0, cn
	}
	return bn, bd, cd
}

func estimateScanBigInt(x *big.Int) (Cost, error) {
	n, code := scanBigIntBits(x)
	if code != 0 {
		return estimateError(code)
	}
	c, err := EstimateFromBigInt(n)
	c.InputBytes = (n + 7) / 8
	return c, err
}

func estimateScanBigRat(r *big.Rat) (Cost, error) {
	bn, bd, code := scanBigRatBits(r)
	if code != 0 {
		return estimateError(code)
	}
	inputBytes := (bn+7)/8 + (bd+7)/8
	if bn == 0 {
		c := ratZeroCost()
		c.InputBytes = inputBytes
		return c, nil
	}
	a := uint64(r.Denom().TrailingZeroBits())
	shared := min(uint64(r.Num().TrailingZeroBits()), a)
	if a-shared > 1<<31 {
		return estimateError(ErrExponentRange)
	}
	bMax := ratMaxFives(bd, a)
	charge, words, uc, ok := ratExactTerms(bn, bd, bMax, max(a, bMax))
	if !ok || !ratAdmitted(words, uc+1) {
		return estimateError(ErrInsufficientStorage)
	}
	c, err := ratCost(charge, []uint64{words}, uc)
	c.InputBytes = inputBytes
	return c, err
}

func estimateScanFloat64(f float64) (Cost, error) {
	if float64Nonfinite(f) {
		return estimateError(ErrConversionSyntax)
	}
	_, m, e := binary64Parts(f)
	if m == 0 {
		return Cost{}, nil
	}
	digits, _ := expandDyadicDigits(m, e)
	var t costTally
	count := digitLimbs(digits)
	return finishCost(&t, Cost{
		WorkUnits: binary64Passes(e) * binary64TariffLimbs,
		Digits:    digits,
		HeapBytes: publishBytes(&t, digits, count),
	})
}

// EstimateScan bounds SQL Scan for src under budget.
func EstimateScan(src any, budget Budget) (Cost, error) {
	var n uint64
	switch s := src.(type) {
	case big.Int:
		return estimateScanBigInt(&s)
	case *big.Int:
		return estimateScanBigInt(s)
	case big.Rat:
		return estimateScanBigRat(&s)
	case *big.Rat:
		return estimateScanBigRat(s)
	case big.Float, *big.Float:
		return estimateError(ErrConversionSyntax)
	case nil:
		return Cost{}, nil
	case string:
		n = uint64(len(s))
	case []byte:
		n = uint64(len(s))
	case float64:
		return estimateScanFloat64(s)
	case float32:
		return estimateScanFloat64(float64(s))
	case decimalDecomposer:
		if budget.MaxInputBytes == 0 {
			return estimateError(ErrInsufficientStorage)
		}
		c, err := EstimateCompose(budget.MaxInputBytes)
		if err != nil {
			return c, err
		}
		c.InputBytes = budget.MaxInputBytes
		return c, nil
	default:
		if _, magnitude, ok := integerSource(src); ok {
			return Cost{WorkUnits: 1, Digits: uint64(arith.Digits10Word(magnitude))}, nil
		}
		return estimateError(ErrConversionSyntax)
	}
	c, err := estimateParseExact(n, budget.MaxDigits)
	if err != nil {
		return c, err
	}
	c.WorkUnits = n
	return c, nil
}
