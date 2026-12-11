// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/limbs"
)

// Add returns the exact sum at the minimum operand exponent, or Decimal{}
// with a checked resource error. It uses no caller quota and never rounds.
func (d Decimal) Add(other Decimal) (Decimal, error) {
	if (uint64(d.meta^other.meta)|(uint64(d.meta)>>32))|(d.words.hi|other.words.hi) == 0 {
		d.words.lo, d.words.hi = bits.Add64(d.words.lo, other.words.lo, 0)
		return d, nil
	}
	return d.addExact(other)
}

// Sub returns the exact difference at the minimum operand exponent, or
// Decimal{} with a checked resource error. Exact zero is unsigned.
func (d Decimal) Sub(other Decimal) (Decimal, error) {
	if (uint64(d.meta^other.meta)|(uint64(d.meta)>>32))|(d.words.hi|other.words.hi) == 0 && d.words.lo >= other.words.lo {
		d.words.lo -= other.words.lo
		return d, nil
	}
	return d.subExact(other)
}

// Mul returns the exact product at the checked exponent sum. An out-of-int32
// sum returns Decimal{} and ErrExponentRange, including for a zero operand.
// Checked resource refusal returns Decimal{} and ErrInsufficientStorage.
func (d Decimal) Mul(other Decimal) (Decimal, error) {
	if (uint64(d.meta|other.meta)>>32)|(d.words.hi|other.words.hi) == 0 {
		if e := int64(int32(d.meta)) + int64(int32(other.meta)); int64(int32(e)) == e {
			d.words.hi, d.words.lo = bits.Mul64(d.words.lo, other.words.lo)
			d.meta = signExponent(uint32(e))
			return d, nil
		}
	}
	return d.mulSlow(other)
}

//go:noinline
func (d Decimal) addExact(other Decimal) (Decimal, error) {
	if d.slow != nil || other.slow != nil {
		return d.addSubLimbs(other, limits{}, "Add", false)
	}
	a, b := d.words, other.words
	ae, e := d.exponent(), other.exponent()
	sign := d.meta & decimalSignBit
	bSign := other.meta & decimalSignBit
	if ae > e {
		k := uint64(int64(ae) - int64(e))
		if a.hi != 0 || k > 19 {
			res, _, err := d.addSubWide(other, exactLimbs)
			return res, err
		}
		a.hi, a.lo = bits.Mul64(a.lo, pow10Words[k&31])
	} else if ae < e {
		k := uint64(int64(e) - int64(ae))
		if b.hi != 0 || k > 19 {
			res, _, err := d.addSubWide(other, exactLimbs)
			return res, err
		}
		b.hi, b.lo = bits.Mul64(b.lo, pow10Words[k&31])
		e = ae
	}
	var sum uint128
	if sign == bSign {
		var carry uint64
		sum.lo, carry = bits.Add64(a.lo, b.lo, 0)
		sum.hi, carry = bits.Add64(a.hi, b.hi, carry)
		if carry != 0 {
			return d.addSubLimbs(other, limits{}, "Add", false)
		}
	} else {
		var borrow uint64
		sum.lo, borrow = bits.Sub64(a.lo, b.lo, 0)
		sum.hi, borrow = bits.Sub64(a.hi, b.hi, borrow)
		if borrow != 0 {
			sum.lo, borrow = bits.Sub64(0, sum.lo, 0)
			sum.hi, _ = bits.Sub64(0, sum.hi, borrow)
			sign = bSign
		}
	}
	if sum.lo|sum.hi == 0 {
		sign = 0
	}
	return Decimal{words: sum, meta: signExponent(uint32(e)) | sign}, nil
}

//go:noinline
func (d Decimal) subExact(other Decimal) (Decimal, error) {
	if d.slow != nil || other.slow != nil {
		return d.addSubLimbs(other, limits{}, "Sub", true)
	}
	a, b := d.words, other.words
	ae, e := d.exponent(), other.exponent()
	sign := d.meta & decimalSignBit
	bSign := (other.meta & decimalSignBit) ^ decimalSignBit
	if ae > e {
		k := uint64(int64(ae) - int64(e))
		if a.hi != 0 || k > 19 {
			res, _, err := d.addSubWide(other, exactLimbs|exactSubtract)
			return res, err
		}
		a.hi, a.lo = bits.Mul64(a.lo, pow10Words[k&31])
	} else if ae < e {
		k := uint64(int64(e) - int64(ae))
		if b.hi != 0 || k > 19 {
			res, _, err := d.addSubWide(other, exactLimbs|exactSubtract)
			return res, err
		}
		b.hi, b.lo = bits.Mul64(b.lo, pow10Words[k&31])
		e = ae
	}
	var sum uint128
	if sign == bSign {
		var carry uint64
		sum.lo, carry = bits.Add64(a.lo, b.lo, 0)
		sum.hi, carry = bits.Add64(a.hi, b.hi, carry)
		if carry != 0 {
			return d.addSubLimbs(other, limits{}, "Sub", true)
		}
	} else {
		var borrow uint64
		sum.lo, borrow = bits.Sub64(a.lo, b.lo, 0)
		sum.hi, borrow = bits.Sub64(a.hi, b.hi, borrow)
		if borrow != 0 {
			sum.lo, borrow = bits.Sub64(0, sum.lo, 0)
			sum.hi, _ = bits.Sub64(0, sum.hi, borrow)
			sign = bSign
		}
	}
	if sum.lo|sum.hi == 0 {
		sign = 0
	}
	return Decimal{words: sum, meta: signExponent(uint32(e)) | sign}, nil
}

//go:noinline
func (d Decimal) mulSlow(other Decimal) (Decimal, error) {
	result, _, err := d.mulExact(other, exactLimbs)
	return result, err
}

type exactMode uint8

const (
	exactSubtract exactMode = 1 << iota
	exactLimbs
)

func addSubMode(subtract bool) exactMode {
	if subtract {
		return exactSubtract
	}
	return 0
}

func (d Decimal) addSubExact(other Decimal, mode exactMode) (Decimal, bool, error) {
	if d.slow != nil || other.slow != nil {
		return d.addSubDeclined(other, mode)
	}
	a, b := d.words, other.words
	ae, e := d.exponent(), other.exponent()
	sign := d.meta & decimalSignBit
	bSign := other.meta & decimalSignBit
	if mode&exactSubtract != 0 {
		bSign ^= decimalSignBit
	}
	if ae > e {
		k := uint64(int64(ae) - int64(e))
		if a.hi != 0 || k > 19 {
			return d.addSubWide(other, mode)
		}
		a.hi, a.lo = bits.Mul64(a.lo, pow10Words[k&31])
	} else if ae < e {
		k := uint64(int64(e) - int64(ae))
		if b.hi != 0 || k > 19 {
			return d.addSubWide(other, mode)
		}
		b.hi, b.lo = bits.Mul64(b.lo, pow10Words[k&31])
		e = ae
	}
	var sum uint128
	if sign == bSign {
		var carry uint64
		sum.lo, carry = bits.Add64(a.lo, b.lo, 0)
		sum.hi, carry = bits.Add64(a.hi, b.hi, carry)
		if carry != 0 {
			return d.addSubDeclined(other, mode)
		}
	} else {
		var borrow uint64
		sum.lo, borrow = bits.Sub64(a.lo, b.lo, 0)
		sum.hi, borrow = bits.Sub64(a.hi, b.hi, borrow)
		if borrow != 0 {
			sum.lo, borrow = bits.Sub64(0, sum.lo, 0)
			sum.hi, _ = bits.Sub64(0, sum.hi, borrow)
			sign = bSign
		}
	}
	if sum.lo|sum.hi == 0 {
		sign = 0
	}
	return Decimal{words: sum, meta: signExponent(uint32(e)) | sign}, true, nil
}

//go:noinline
func (d Decimal) addSubWide(other Decimal, mode exactMode) (Decimal, bool, error) {
	x, y := d, other
	ok := false
	if xe, ye := x.exponent(), y.exponent(); xe > ye {
		x.words, ok = inlineScale(x.words, uint64(int64(xe)-int64(ye)))
		x = x.withExponent(ye)
	} else {
		y.words, ok = inlineScale(y.words, uint64(int64(ye)-int64(xe)))
		y = y.withExponent(xe)
	}
	if ok {
		if result, ok, _ := x.addSubExact(y, mode&^exactLimbs); ok {
			return result, true, nil
		}
	}
	return d.addSubDeclined(other, mode)
}

//go:noinline
func (d Decimal) addSubDeclined(other Decimal, mode exactMode) (Decimal, bool, error) {
	if mode&exactLimbs == 0 {
		return Decimal{}, false, nil
	}
	op, subtract := "Add", mode&exactSubtract != 0
	if subtract {
		op = "Sub"
	}
	result, err := d.addSubLimbs(other, limits{}, op, subtract)
	return result, true, err
}

func (d Decimal) mulExact(other Decimal, mode exactMode) (Decimal, bool, error) {
	e := int64(d.exponent()) + int64(other.exponent())
	if e < math.MinInt32 || e > math.MaxInt32 || d.slow != nil || other.slow != nil {
		return d.mulDeclined(other, mode)
	}
	a, b := d.words, other.words
	high, low := bits.Mul64(a.lo, b.lo)
	if a.hi|b.hi != 0 {
		if a.hi != 0 && b.hi != 0 {
			return d.mulDeclined(other, mode)
		}
		crossA, lowA := bits.Mul64(a.hi, b.lo)
		crossB, lowB := bits.Mul64(a.lo, b.hi)
		var c1, c2 uint64
		high, c1 = bits.Add64(high, lowA, 0)
		high, c2 = bits.Add64(high, lowB, 0)
		if crossA|crossB|c1|c2 != 0 {
			return d.mulDeclined(other, mode)
		}
	}
	sign := (d.meta ^ other.meta) & decimalSignBit
	if low|high == 0 {
		sign = 0
	}
	return Decimal{words: uint128{low, high}, meta: signExponent(uint32(e)) | sign}, true, nil
}

//go:noinline
func (d Decimal) mulDeclined(other Decimal, mode exactMode) (Decimal, bool, error) {
	if mode&exactLimbs == 0 {
		return Decimal{}, false, nil
	}
	e := int64(d.exponent()) + int64(other.exponent())
	if e < math.MinInt32 || e > math.MaxInt32 {
		result, err := arithmeticFailure("Mul", ErrExponentRange)
		return result, true, err
	}
	result, err := d.multiplyLimbs(other, limits{}, "Mul", int32(e))
	return result, true, err
}

func arithmeticFailure(op string, code ErrorCode) (Decimal, error) {
	return Decimal{}, newError(op, code)
}

func arithmeticAdd(a, b uint64) (uint64, bool) {
	s, carry := bits.Add64(a, b, 0)
	return s, carry == 0
}
func arithmeticMul(a, b uint64) (uint64, bool) {
	hi, lo := bits.Mul64(a, b)
	return lo, hi == 0
}
func admitted(limit, amount uint64, ok bool) bool {
	return limit == 0 || ok && amount <= limit
}

func arithmeticDigits(v *coefficientView) (uint64, bool) {
	if v.count == 0 {
		return 1, true
	}
	base, ok := arithmeticMul(uint64(v.count-1), decimalLimbDigits)
	if !ok {
		return 0, false
	}
	return arithmeticAdd(base, uint64(limbDigits(v.limb(v.count-1))))
}

// tariffTiles is 1+(d-1)/9, the logical nine-digit work-tariff tile count.
func tariffTiles(d uint64) uint64 { return 1 + (d-1)/9 }

// mulWorkCharge uses logical nine-digit tiles matching core/cost.
func mulWorkCharge(d1, d2, digits uint64) (uint64, bool) {
	if d1 == 0 || d2 == 0 {
		return 0, false
	}
	pairs, ok := arithmeticMul(tariffTiles(d1), tariffTiles(d2))
	if !ok {
		return 0, false
	}
	return arithmeticAdd(pairs, digits)
}

// digitLimbs is 1+(d-1)/18, the physical base-10^18 limb count for d >= 1.
func digitLimbs(d uint64) uint64 { return 1 + (d-1)/decimalLimbDigits }

// maxPhysicalLimbs caps a base-10^18 []uint64 slice to both addressable memory
// (MaxInt/8) and the 29-bit slowLen field in Decimal.meta.
const maxPhysicalLimbs = min(uint64(math.MaxInt)/8, uint64(decimalSlowLenMax))

// arithmeticPhysicalLimbCount is the shared Add/Sub/Mul checked allocation preflight.
func arithmeticPhysicalLimbCount(count uint64, op string) (int, error) {
	if count == 0 || count > maxPhysicalLimbs {
		return 0, newError(op, ErrInsufficientStorage)
	}
	return int(count), nil
}

func arithmeticLimbCount(digits uint64, op string) (int, error) {
	if digits == 0 {
		return 0, newError(op, ErrInsufficientStorage)
	}
	return arithmeticPhysicalLimbCount(digitLimbs(digits), op)
}

// additionNeedsCarry scans virtual aligned base-10^18 groups high to low.
func additionNeedsCarry(a *coefficientView, sa uint64, b *coefficientView, sb uint64, length uint64) bool {
	if length == 0 {
		return false
	}
	top := (length - 1) / decimalLimbDigits
	topWidth := 1 + (length-1)%decimalLimbDigits
	topBase := decimalLimbBase
	if topWidth < decimalLimbDigits {
		topBase = pow10Words[topWidth]
	}
	for group := top + 1; group > 0; {
		group--
		base := decimalLimbBase
		if group == top {
			base = topBase
		}
		sum := alignedLimb(a, sa, group) + alignedLimb(b, sb, group)
		if sum != base-1 {
			return sum >= base
		}
	}
	return false
}

// alignedLimb reads one base-10^18 limb of a virtually shifted coefficient.
func alignedLimb(v *coefficientView, shift, index uint64) uint64 {
	whole, rem := shift/decimalLimbDigits, int(shift%decimalLimbDigits)
	if index < whole {
		return 0
	}
	j := index - whole
	if rem == 0 {
		if j < uint64(v.count) {
			return v.limb(int(j))
		}
		return 0
	}
	var low, high uint64
	if j < uint64(v.count) {
		pHi, pLo := bits.Mul64(v.limb(int(j)), pow10Words[rem])
		_, low = limbs.DivBase128(pHi, pLo)
	}
	if j > 0 && j-1 < uint64(v.count) {
		high, _ = divPow10Word(v.limb(int(j-1)), decimalLimbDigits-rem)
	}
	return low + high
}

func addSubCompareCharge(da, db uint64) (uint64, bool) { return arithmeticAdd(da, db) }

func addSubOppositeCharge(da, db, L uint64) (uint64, bool) {
	comparison, ok1 := arithmeticAdd(da, db)
	twice, ok2 := arithmeticMul(comparison, 2)
	work, ok3 := arithmeticAdd(twice, L)
	return work, ok1 && ok2 && ok3
}

func addSubSameCharge(da, db, L uint64) (uint64, bool) {
	inputs, ok1 := arithmeticAdd(da, db)
	planned, ok2 := arithmeticAdd(L, 1)
	work, ok3 := arithmeticAdd(inputs, planned)
	return work, ok1 && ok2 && ok3
}

func (d Decimal) addSub(other Decimal, budget limits, op string, subtract bool) (Decimal, error) {
	if d.slow == nil && other.slow == nil && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		if result, ok := inlineAddSub(d, other, subtract); ok {
			if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
				return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
			}
			return result, nil
		}
	}
	return d.addSubLimbs(other, budget, op, subtract)
}

func (d Decimal) addSubLimbs(other Decimal, budget limits, op string, subtract bool) (Decimal, error) {
	e := min(d.exponent(), other.exponent())
	a, b := coefficientViewOf(d), coefficientViewOf(other)
	aZero, bZero := a.count == 0, b.count == 0
	if aZero && bZero {
		if err := budget.checkDigits(op, 1, true); err != nil {
			return Decimal{}, err
		}
		if err := budget.checkWork(op, 1, true); err != nil {
			return Decimal{}, err
		}
		return zeroDecimal(e), nil
	}
	da, oka := arithmeticDigits(&a)
	db, okb := arithmeticDigits(&b)
	if !oka || !okb {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	sa := uint64(int64(d.exponent()) - int64(e))
	sb := uint64(int64(other.exponent()) - int64(e))
	spanA, spanB := uint64(0), uint64(0)
	var ok bool
	if !aZero {
		spanA, ok = arithmeticAdd(da, sa)
		if !ok {
			return arithmeticFailure(op, ErrInsufficientStorage)
		}
	}
	if !bZero {
		spanB, ok = arithmeticAdd(db, sb)
		if !ok {
			return arithmeticFailure(op, ErrInsufficientStorage)
		}
	}
	L := max(spanA, spanB)
	bSign := other.negative()
	if subtract && !bZero {
		bSign = !bSign
	}
	negative := d.negative()
	add := d.negative() == bSign
	greaterA := true
	if aZero != bZero {
		add = true
		negative = d.negative()
		if aZero {
			negative = bSign
		}
		if err := budget.checkWork(op, L, true); err != nil {
			return Decimal{}, err
		}
	} else if !add {
		comparison, valid := addSubCompareCharge(da, db)
		if err := budget.checkWork(op, comparison, valid); err != nil {
			return Decimal{}, err
		}
		cmp := compareMagnitude(&a, int64(d.exponent()), &b, int64(other.exponent()))
		if cmp == 0 {
			if err := budget.checkDigits(op, 1, true); err != nil {
				return Decimal{}, err
			}
			return zeroDecimal(e), nil
		}
		greaterA = cmp > 0
		if !greaterA {
			negative = bSign
		}
		if budget.MaxWork != 0 {
			work, ok := addSubOppositeCharge(da, db, L)
			if err := budget.checkWork(op, work, ok); err != nil {
				return Decimal{}, err
			}
		}
	} else {
		planned, ok := arithmeticAdd(L, 1)
		if !ok {
			return arithmeticFailure(op, ErrInsufficientStorage)
		}
		if budget.MaxWork != 0 {
			work, ok := addSubSameCharge(da, db, L)
			if err := budget.checkWork(op, work, ok); err != nil {
				return Decimal{}, err
			}
		}
		if budget.MaxDigits == L {
			if additionNeedsCarry(&a, sa, &b, sb, L) {
				return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
			}
		} else if budget.MaxDigits == 0 || budget.MaxDigits > L {
			L = planned
		}
	}
	if err := budget.checkDigits(op, L, true); err != nil {
		return Decimal{}, err
	}
	count, err := arithmeticLimbCount(L, op)
	if err != nil {
		return Decimal{}, err
	}
	if aZero != bZero {
		if aZero && sb == 0 {
			result := other
			result = result.withNegative(bSign)
			return result, nil
		}
		if bZero && sa == 0 {
			return d, nil
		}
	}
	if L <= 38 {
		var inline [3]uint64
		out := inline[:count]
		fillAddSub(out, &a, sa, &b, sb, add, greaterA)
		return publishInlineArithmetic(out, e, negative), nil
	}
	if err := publishAllocCheck(budget, L, uint64(count), op); err != nil {
		return Decimal{}, err
	}
	if count <= slowStackLimbs {
		var scratch [slowStackLimbs]uint64
		out := scratch[:count]
		fillAddSub(out, &a, sa, &b, sb, add, greaterA)
		return publishScratch(out, e, negative), nil
	}
	out := make([]uint64, count)
	fillAddSub(out, &a, sa, &b, sb, add, greaterA)
	return publishOwned(out, e, negative), nil
}

type addTerm struct {
	v        coefficientView
	exponent int64
	digits   uint64
	negative bool
	zero     bool
}

func (t *addTerm) load(d Decimal, negate bool) bool {
	t.v.load(d)
	t.exponent, t.negative, t.zero = int64(d.exponent()), d.negative(), t.v.count == 0
	if negate && !t.zero {
		t.negative = !t.negative
	}
	var valid bool
	t.digits, valid = arithmeticDigits(&t.v)
	return valid
}

type addSubPlan struct {
	e              int64
	sa, sb, L      uint64
	pre            uint64
	add, negative  bool
	zero, opposite bool
	scan           bool
	count          int
}

type addSelf uint8

const (
	addSelfNone addSelf = iota
	addSelfA
	addSelfB
)

func addSubAdmit(a, b *addTerm, budget limits, pre uint64, op string) (addSubPlan, error) {
	p := addSubPlan{e: min(a.exponent, b.exponent), pre: pre}
	if a.zero && b.zero {
		work, valid := arithmeticAdd(pre, 1)
		if err := budget.checkDigits(op, 1, true); err != nil {
			return p, err
		}
		if err := budget.checkWork(op, work, valid); err != nil {
			return p, err
		}
		p.zero = true
		return p, nil
	}
	p.sa = uint64(a.exponent - p.e)
	p.sb = uint64(b.exponent - p.e)
	var spanA, spanB uint64
	var valid bool
	if !a.zero {
		if spanA, valid = arithmeticAdd(a.digits, p.sa); !valid {
			return p, newError(op, ErrInsufficientStorage)
		}
	}
	if !b.zero {
		if spanB, valid = arithmeticAdd(b.digits, p.sb); !valid {
			return p, newError(op, ErrInsufficientStorage)
		}
	}
	p.L = max(spanA, spanB)
	p.negative = a.negative
	p.add = a.negative == b.negative
	switch {
	case a.zero != b.zero:
		p.add = true
		if a.zero {
			p.negative = b.negative
		}
		work, valid := arithmeticAdd(pre, p.L)
		if err := budget.checkWork(op, work, valid); err != nil {
			return p, err
		}
	case !p.add:
		p.opposite = true
		comparison, valid1 := addSubCompareCharge(a.digits, b.digits)
		work, valid2 := arithmeticAdd(pre, comparison)
		if err := budget.checkWork(op, work, valid1 && valid2); err != nil {
			return p, err
		}
		return p, nil
	default:
		planned, valid := arithmeticAdd(p.L, 1)
		if !valid {
			return p, newError(op, ErrInsufficientStorage)
		}
		if budget.MaxWork != 0 {
			charge, valid1 := addSubSameCharge(a.digits, b.digits, p.L)
			work, valid2 := arithmeticAdd(pre, charge)
			if err := budget.checkWork(op, work, valid1 && valid2); err != nil {
				return p, err
			}
		}
		if budget.MaxDigits == p.L {
			p.scan = true
		} else if budget.MaxDigits == 0 || budget.MaxDigits > p.L {
			p.L = planned
		}
	}
	if err := budget.checkDigits(op, p.L, true); err != nil {
		return p, err
	}
	var err error
	p.count, err = arithmeticLimbCount(p.L, op)
	return p, err
}

func (p *addSubPlan) unchanged(a, b *addTerm) addSelf {
	switch {
	case p.zero || a.zero == b.zero:
		return addSelfNone
	case a.zero && p.sb == 0:
		return addSelfB
	case b.zero && p.sa == 0:
		return addSelfA
	}
	return addSelfNone
}

func addSubFinish(p *addSubPlan, a, b *addTerm, budget limits, op string) (Decimal, error) {
	if p.zero {
		return zeroDecimal(int32(p.e)), nil
	}
	greaterA := true
	if p.opposite {
		cmp := compareMagnitude(&a.v, a.exponent, &b.v, b.exponent)
		if cmp == 0 {
			if err := budget.checkDigits(op, 1, true); err != nil {
				return Decimal{}, err
			}
			return zeroDecimal(int32(p.e)), nil
		}
		greaterA = cmp > 0
		if !greaterA {
			p.negative = b.negative
		}
		if budget.MaxWork != 0 {
			charge, valid1 := addSubOppositeCharge(a.digits, b.digits, p.L)
			work, valid2 := arithmeticAdd(p.pre, charge)
			if err := budget.checkWork(op, work, valid1 && valid2); err != nil {
				return Decimal{}, err
			}
		}
		if err := budget.checkDigits(op, p.L, true); err != nil {
			return Decimal{}, err
		}
	}
	if p.scan && additionNeedsCarry(&a.v, p.sa, &b.v, p.sb, p.L) {
		return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
	}
	count := p.count
	if p.opposite {
		var err error
		if count, err = arithmeticLimbCount(p.L, op); err != nil {
			return Decimal{}, err
		}
	}
	e := int32(p.e)
	if p.L <= 38 {
		var inline [3]uint64
		out := inline[:count]
		fillAddSub(out, &a.v, p.sa, &b.v, p.sb, p.add, greaterA)
		return publishInlineArithmetic(out, e, p.negative), nil
	}
	if err := publishAllocCheck(budget, p.L, uint64(count), op); err != nil {
		return Decimal{}, err
	}
	if count <= slowStackLimbs {
		var scratch [slowStackLimbs]uint64
		out := scratch[:count]
		fillAddSub(out, &a.v, p.sa, &b.v, p.sb, p.add, greaterA)
		return publishScratch(out, e, p.negative), nil
	}
	out := make([]uint64, count)
	fillAddSub(out, &a.v, p.sa, &b.v, p.sb, p.add, greaterA)
	return publishOwned(out, e, p.negative), nil
}

// shiftStream yields base-10^18 limbs of a*10^shift in ascending index order.
type shiftStream struct {
	limbs    []uint64
	n        uint64
	whole    uint64
	scale    uint64 // 10^(shift%18) when shift%18 != 0; 0 otherwise
	div      uint64 // 10^(18 - shift%18)
	recMul   uint64 // reciprocal multiplier for div
	carry    uint64
	rsh      uint8 // 18 - shift%18
	recShift uint8 // reciprocal post-shift for div
}

func newShiftStream(v *coefficientView, shift uint64) shiftStream {
	ls := v.limbs()
	s := shiftStream{limbs: ls, n: uint64(len(ls)), whole: shift / decimalLimbDigits}
	if rem := int(shift % decimalLimbDigits); rem != 0 {
		d := decimalLimbDigits - rem
		e := pow10Reciprocals[d&31]
		s.scale = pow10Words[rem&31]
		s.div = pow10Words[d&31]
		s.recMul = e.mul
		s.rsh = uint8(d)
		s.recShift = e.shift
	}
	return s
}

func (s *shiftStream) next(i uint64) uint64 {
	if idx := i - s.whole; idx < s.n {
		x := s.limbs[idx]
		if s.scale == 0 {
			return x
		}
		q, _ := bits.Mul64(x>>s.rsh, s.recMul)
		q >>= s.recShift
		res := (x-q*s.div)*s.scale + s.carry
		s.carry = q
		return res
	}
	c := s.carry
	s.carry = 0
	return c
}

func fillAddSub(out []uint64, a *coefficientView, sa uint64, b *coefficientView, sb uint64, add, greaterA bool) {
	if sa == 0 && sb == 0 {
		as, bs := a.limbs(), b.limbs()
		if add {
			var carry uint64
			for i := range out {
				var ad, bd uint64
				if i < len(as) {
					ad = as[i]
				}
				if i < len(bs) {
					bd = bs[i]
				}
				sum := ad + bd + carry
				if sum >= decimalLimbBase {
					sum -= decimalLimbBase
					carry = 1
				} else {
					carry = 0
				}
				out[i] = sum
			}
			return
		}
		hi, lo := as, bs
		if !greaterA {
			hi, lo = bs, as
		}
		var borrow uint64
		for i := range out {
			var h, l uint64
			if i < len(hi) {
				h = hi[i]
			}
			if i < len(lo) {
				l = lo[i]
			}
			if h < l+borrow {
				out[i] = h + decimalLimbBase - l - borrow
				borrow = 1
			} else {
				out[i] = h - l - borrow
				borrow = 0
			}
		}
		return
	}
	as := newShiftStream(a, sa)
	bs := newShiftStream(b, sb)
	var carry uint64
	if add {
		for i := range out {
			sum := as.next(uint64(i)) + bs.next(uint64(i)) + carry
			if sum >= decimalLimbBase {
				sum -= decimalLimbBase
				carry = 1
			} else {
				carry = 0
			}
			out[i] = sum
		}
		return
	}
	for i := range out {
		ad := as.next(uint64(i))
		bd := bs.next(uint64(i))
		high, low := ad, bd
		if !greaterA {
			high, low = low, high
		}
		if high < low+carry {
			out[i] = high + decimalLimbBase - low - carry
			carry = 1
		} else {
			out[i] = high - low - carry
			carry = 0
		}
	}
}

func (d Decimal) multiply(other Decimal, budget limits, op string) (Decimal, error) {
	e := int64(d.exponent()) + int64(other.exponent())
	if e < math.MinInt32 || e > math.MaxInt32 {
		return arithmeticFailure(op, ErrExponentRange)
	}
	if d.slow == nil && other.slow == nil && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		if result, ok := inlineMul(d, other); ok {
			if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
				return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
			}
			return result, nil
		}
	}
	return d.multiplyLimbs(other, budget, op, int32(e))
}

func (d Decimal) multiplyLimbs(other Decimal, budget limits, op string, exponent int32) (Decimal, error) {
	return d.multiplyLimbsWithScratch(other, budget, op, exponent, nil)
}

func (d Decimal) multiplyLimbsWithScratch(other Decimal, budget limits, op string, exponent int32, mulScratch []uint64) (Decimal, error) {
	e := int64(exponent)
	a, b := coefficientViewOf(d), coefficientViewOf(other)
	if a.count == 0 || b.count == 0 {
		if err := budget.checkDigits(op, 1, true); err != nil {
			return Decimal{}, err
		}
		if err := budget.checkWork(op, 1, true); err != nil {
			return Decimal{}, err
		}
		return zeroDecimal(int32(e)), nil
	}
	da, oka := arithmeticDigits(&a)
	db, okb := arithmeticDigits(&b)
	if !oka || !okb {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	digits, ok := arithmeticAdd(da, db)
	if !ok {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	if err := budget.checkDigits(op, digits, true); err != nil {
		return Decimal{}, err
	}
	if budget.MaxWork != 0 {
		work, ok := mulWorkCharge(da, db, digits)
		if err := budget.checkWork(op, work, ok); err != nil {
			return Decimal{}, err
		}
	}
	physical, ok := arithmeticAdd(uint64(a.count), uint64(b.count))
	if !ok {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	count, err := arithmeticPhysicalLimbCount(physical, op)
	if err != nil {
		return Decimal{}, err
	}
	if digits <= 38 {
		var inline [4]uint64
		out := inline[:count]
		if !fillMultiplyWithScratch(out, &a, &b, mulScratch) {
			return arithmeticFailure(op, ErrInsufficientStorage)
		}
		return publishInlineArithmetic(out, int32(e), d.negative() != other.negative()), nil
	}
	if err := publishAllocCheck(budget, digits, uint64(count), op); err != nil {
		return Decimal{}, err
	}
	if count <= slowStackLimbs {
		var scratch [slowStackLimbs]uint64
		out := scratch[:count]
		if !fillMultiplyWithScratch(out, &a, &b, mulScratch) {
			return arithmeticFailure(op, ErrInsufficientStorage)
		}
		return publishScratch(out, int32(e), d.negative() != other.negative()), nil
	}
	out := make([]uint64, count)
	if !fillMultiplyWithScratch(out, &a, &b, mulScratch) {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	return publishOwned(out, int32(e), d.negative() != other.negative()), nil
}

// publishInlineArithmetic accepts at most 38 logical digits, which always
// fit the unsigned 128-bit inline words; its caller's array stays on stack.
func publishInlineArithmetic(s []uint64, exponent int32, negative bool) Decimal {
	s = trimLimbs(s)
	d, _ := publishInline(s, exponent, negative)
	return d
}
