// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/big"
	"math/bits"

	"github.com/0xCarbon/decimal/core/limbs"
	"github.com/0xCarbon/decimal/internal/tariff"
)

// Rational interop: one scaled binary division at the math/big boundary
// produces the truncated quotient and its half class, and the shared
// division finishers round, guard, flag and publish it exactly as the Div family does.

const ratRemedy = "non-terminating rational: supply a finite-precision context (Context.FromRat) or an explicit exponent (Context.FromRatToExponent)"

// FromRat converts a rational exactly. A terminating rational (reduced
// denominator 2^a·5^b) is returned at the largest exponent not above zero
// that holds it (5/2 is 2.5, 100/1 is 100); a non-terminating rational
// returns a *Error with Condition Inexact and a remedy. A nil r or a
// source whose raw words are malformed returns ErrConversionSyntax.
func FromRat(r *big.Rat) (Decimal, error) {
	if n, d, ok := ratInlineOperands(r); ok && d.words.hi == 0 {
		if q, ok := inlineDivExact(n, d); ok {
			return q, nil
		}
	}
	d, _, err := fromRatExact(r, limits{}, "FromRat")
	return d, err
}

// ratInlineOperands returns a well-formed rational whose nonzero numerator
// and positive denominator each fit in 128 bits as two exponent-zero decimals:
// n/d is then the inline division kernels' shape, whose exact, context, and
// to-exponent results at ideal exponent 0 are FromRat's. ok is false for nil,
// zero, malformed, and wider (>128-bit) sources.
func ratInlineOperands(r *big.Rat) (n, d Decimal, ok bool) {
	if r == nil {
		return Decimal{}, Decimal{}, false
	}
	num, den := r.Num(), r.Denom()
	nw, nok := ratUint128(num)
	dw, dok := ratUint128(den)
	if !nok || !dok || den.Sign() <= 0 {
		return Decimal{}, Decimal{}, false
	}
	return inlineDecimal(nw, 0, num.Sign() < 0), inlineDecimal(dw, 0, false), true
}

// ratUint128 is |x| when its well-formed words hold a nonzero 128-bit value.
func ratUint128(x *big.Int) (uint128, bool) {
	words := x.Bits()
	if len(words) == 0 || words[len(words)-1] == 0 {
		return uint128{}, false
	}
	if bits.UintSize == 64 {
		switch len(words) {
		case 1:
			return uint128{lo: uint64(words[0])}, true
		case 2:
			return uint128{lo: uint64(words[0]), hi: uint64(words[1])}, true
		default:
			return uint128{}, false
		}
	}
	if len(words) > 4 {
		return uint128{}, false
	}
	var lo, hi uint64
	lo = uint64(words[0])
	if len(words) >= 2 {
		lo |= uint64(words[1]) << 32
	}
	if len(words) >= 3 {
		hi = uint64(words[2])
	}
	if len(words) == 4 {
		hi |= uint64(words[3]) << 32
	}
	return uint128{lo: lo, hi: hi}, true
}

// FromRat rounds r once to c's precision under c's mode, guards, traps, and
// budget, as Context.Div rounds a quotient. ExactContext behaves as FromRat.
func (c Context) FromRat(r *big.Rat) (Decimal, Conditions, error) {
	return fromRatContext(r, c, c.limits(), "Context.FromRat")
}

// FromRatToExponent rounds r once to exactly targetExponent under c's
// rounding mode, traps, and budget (without applying c's precision or guards
// to the target).
func (c Context) FromRatToExponent(r *big.Rat, targetExponent int32) (Decimal, Conditions, error) {
	limit := c.limits()
	if c.rounding <= Exact && (limit.MaxWork == 0 || limit.MaxWork >= 1) {
		if n, d, ok := ratInlineOperands(r); ok {
			if result, events, refused, ok := inlineDivToExponent(n, d, targetExponent, c.rounding); ok && !refused {
				if limit.MaxDigits != 0 && result.CoefficientDigits() > limit.MaxDigits {
					return Decimal{}, 0, budgetError("Context.FromRatToExponent", AxisDigits, limit.MaxDigits)
				}
				return contextOutcome(result, events, c.traps, "Context.FromRatToExponent")
			}
		}
	}
	result, events, err := fromRatToExponent(r, targetExponent, c.rounding, limit, "Context.FromRatToExponent")
	if err != nil {
		return Decimal{}, 0, err
	}
	return contextOutcome(result, events, c.traps, "Context.FromRatToExponent")
}

// ratSource is a validated rational n/d with d > 0. A nil d denotes
// denominator one, avoiding materialization before budget admission.
type ratSource struct {
	n, d     *big.Int
	bn, bd   uint64 // checked bit lengths of |n| and d
	negative bool
	zero     bool
}

func syntaxFailure(op string) (Decimal, Conditions, error) {
	return Decimal{}, 0, newError(op, ErrConversionSyntax)
}

// readRat validates the caller's rational through checked Bits views: a
// malformed zero-top word slice or a nonpositive denominator (possible only
// through raw reference writes) is invalid source input.
func readRat(r *big.Rat) (ratSource, bool) {
	if r.IsInt() {
		// Denom's implicit one must not escape into the source descriptor.
		// Its sign still needs validation: raw mutation can create -1,
		// and IsInt compares the magnitude alone.
		if r.Denom().Sign() <= 0 {
			return ratSource{}, false
		}
		n := r.Num()
		bn, ok := checkedBitLength(n)
		return ratSource{n: n, bn: bn, bd: 1, zero: bn == 0, negative: n.Sign() < 0}, ok
	}
	n, d := r.Num(), r.Denom()
	var s ratSource
	s.n, s.d = n, d
	if d.Sign() <= 0 {
		return s, false
	}
	var ok bool
	if s.bn, ok = checkedBitLength(n); !ok {
		return s, false
	}
	if s.bd, ok = checkedBitLength(d); !ok {
		return s, false
	}
	s.zero = s.bn == 0
	s.negative = n.Sign() < 0
	return s, true
}

// checkedBitLength derives the bit length of |x| from its Bits view with
// the checked metadata rules; it cannot wrap on 32-bit targets.
func checkedBitLength(x *big.Int) (uint64, bool) {
	words := x.Bits()
	if len(words) == 0 {
		return 0, true
	}
	top := words[len(words)-1]
	if top == 0 {
		return 0, false
	}
	return bigIntIngressSafeBitLength(uint64(len(words)), uint64(top), uint64(bits.UintSize))
}

// ratWords is the 64-bit word count of an n-bit magnitude.
func ratWords(bitCount uint64) uint64 { return (bitCount + 63) / 64 }

// ratPowerWords bounds the words of 10^k with the constant 332193/100000 >
// log2 10.
func ratPowerWords(k uint64) (uint64, bool) {
	hi, lo := bits.Mul64(k, 332193)
	if hi != 0 {
		return 0, false
	}
	return ratWords(lo/100000 + 1), true
}

// ratPowerCharge is the square-and-multiply bound ⌈4·w²/3⌉ + w for 10^k.
func ratPowerCharge(w uint64) (uint64, bool) {
	sq, ok := arithmeticMul(w, w)
	if !ok {
		return 0, false
	}
	four, ok := arithmeticMul(sq, 4)
	if !ok {
		return 0, false
	}
	return arithmeticAdd((four+2)/3, w)
}

// ratQuotientDivisionCharge is the schoolbook bound 2·(wq+1)·(wb+1) for a
// quotient of at most wq words by a divisor of at most wb words.
func ratQuotientDivisionCharge(wq, wb uint64) (uint64, bool) {
	t, ok := arithmeticMul(wq+1, wb+1)
	if !ok {
		return 0, false
	}
	return arithmeticMul(t, 2)
}

// ratDivisionCharge is 2·(wa−wb+2)·(wb+1) when wa ≥ wb, else wa+wb.
func ratDivisionCharge(wa, wb uint64) (uint64, bool) {
	if wa < wb {
		return arithmeticAdd(wa, wb)
	}
	t, ok := arithmeticMul(wa-wb+2, wb+1)
	if !ok {
		return 0, false
	}
	return arithmeticMul(t, 2)
}

// ratConversionCharge bounds converting a wq-word quotient to base-10^9
// limbs: Uq·⌈Uq/9⌉ with Uq = ⌊64·wq·30103/100000⌋+1.
func ratConversionCharge(wq uint64) (uint64, uint64, bool) {
	bitCount, ok := arithmeticMul(wq, 64)
	if !ok {
		return 0, 0, false
	}
	u, _, ok := binaryEnvelope(bitCount)
	if !ok {
		return 0, 0, false
	}
	c, ok := arithmeticMul(u, 1+(u-1)/9)
	return c, u, ok
}

// ratScratchBytes is the toolchain-pinned math/big scratch envelope for w
// planned operand words: 8·w·(8+⌈log2 w⌉) + 8 KiB. Go 1.27.1's recursive
// multiplication and Exp keep O(w·log w) cumulative temporaries, so a
// constant factor is falsified by measurement;
// TestFromRatScratchEnvelope pins the envelope over a sweep.
func ratScratchBytes(w uint64) (uint64, bool) {
	factor, ok := arithmeticMul(w, 8*(8+uint64(bits.Len64(w))))
	if !ok {
		return 0, false
	}
	return arithmeticAdd(factor, 8192)
}

// ratAdmitted checks the math/big scratch envelope plus the result limbs
// against the target's address window before the first allocation.
// quotientDigitsFloor is a lower bound on the digits of q = ⌊|n|·10^k/d⌋
// from the bit lengths alone, zero when they prove nothing. With C just
// below and C′ just above log2 10: for k ≥ 0, |n|·10^k ≥ 2^(bn−1+⌊kC⌋) and
// d < 2^bd; for k < 0, d·10^−k < 2^(bd+⌊−kC′⌋+1). Either way q ≥ 2^L − 1
// for the resulting L, and 2^L − 1 has at least ⌊L·0.30102⌋ digits.
func (s *ratSource) quotientDigitsFloor(k int64) uint64 {
	const scale = 10_000_000_000_000_000
	gain, loss := s.bn-1, s.bd
	if k >= 0 {
		hi, lo := bits.Mul64(uint64(k), 33219280948873623)
		if hi >= scale {
			return 0
		}
		floor, _ := bits.Div64(hi, lo, scale)
		gain += floor
	} else {
		hi, lo := bits.Mul64(uint64(-k), 33219280948873624)
		if hi >= scale {
			return 0
		}
		floor, _ := bits.Div64(hi, lo, scale)
		loss += floor + 1
	}
	if gain <= loss {
		return 0
	}
	hi, lo := bits.Mul64(gain-loss, 30102)
	digits, _ := bits.Div64(hi, lo, 100000)
	return digits
}

func ratAdmitted(operandWords, resultDigits uint64) bool {
	rt := tariff.RuntimeTarget()
	if rt.MaxObjectBytes == 0 {
		return false
	}
	scratch, ok := ratScratchBytes(operandWords)
	if !ok || scratch > rt.MaxAddressBytes {
		return false
	}
	count := digitLimbs(resultDigits)
	if count > maxPhysicalLimbs {
		return false
	}
	result, ok := tariff.RoundPage(count*8 + slowHolderBytes)
	if !ok || result > rt.MaxObjectBytes {
		return false
	}
	total, ok := arithmeticAdd(scratch, result)
	return ok && total <= rt.MaxAddressBytes
}

// ratPlan is a planned scaled division at exponent t.
type ratPlan struct {
	tiny          bool
	k             int64
	charge        uint64
	operandWords  uint64
	quotientBound uint64 // quotient digit bound Uq
	ok            bool
}

// plan classifies the path at exponent t (ideal exponent 0) and computes the
// precharge and the physical operand words from bit lengths only.
func (s *ratSource) plan(t int64) ratPlan {
	var p ratPlan
	if t == math.MinInt64 {
		return p
	}
	p.k = -t
	wn, wd := ratWords(s.bn), ratWords(s.bd)
	if p.k < 0 {
		j := uint64(-p.k)
		// ⌊j·C⌋ with C = 33219280948873623/10^16 < log2 10.
		hi, lo := bits.Mul64(j, 33219280948873623)
		if hi >= 10_000_000_000_000_000 {
			p.tiny, p.charge, p.ok = true, 1, true // j·C exceeds any bit length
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
		scale, ok2 := arithmeticMul(wd, wj)
		// wD over-counts D = d·10^j's words, so the quotient's words come
		// from D's least bit length, bd + ⌊j·C⌋: q < 2^(bn − bits(D) + 1).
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
	scale, ok2 := arithmeticMul(wn, wk)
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

// digits computes q = trunc(|n|·10^k / d) (or |n| / (d·10^−k)) and the half
// class of the discarded part, then converts q to base-10^18 limbs with a
// spare limb for the finisher's rounding carry.
func (s *ratSource) digits(p ratPlan) ([]uint64, divHalf) {
	if p.tiny {
		return make([]uint64, 0, 2), divBelow
	}
	// The signed numerator is used directly: QuoRem truncates toward zero,
	// so |q| and |rem| are the magnitudes' quotient and remainder.
	denominator := s.d
	if denominator == nil {
		denominator = big.NewInt(1) // admitted work, never the precharge
	}
	var dividend, divisor *big.Int
	if p.k >= 0 {
		dividend = new(big.Int).Exp(big.NewInt(10), big.NewInt(p.k), nil)
		dividend.Mul(dividend, s.n)
		divisor = denominator
	} else {
		divisor = new(big.Int).Exp(big.NewInt(10), big.NewInt(-p.k), nil)
		divisor.Mul(divisor, denominator)
		dividend = s.n
	}
	q, rem := new(big.Int).QuoRem(dividend, divisor, new(big.Int))
	q.Abs(q)
	rem.Abs(rem)
	class := divExactClass
	if rem.Sign() != 0 {
		switch rem.Lsh(rem, 1).Cmp(divisor) {
		case -1:
			class = divBelow
		case 0:
			class = divHalfClass
		default:
			class = divAbove
		}
	}
	return bigToLimbs(q), class
}

// ratTextConversionWords is the quotient size above which bigToLimbs uses
// math/big's subquadratic text conversion instead of word-by-word limb
// multiplication.
const ratTextConversionWords = 32

// bigToLimbs converts a nonnegative big.Int to little-endian base-10^18
// limbs, trimmed, with one spare zero limb of capacity.
func bigToLimbs(x *big.Int) []uint64 { return bigToLimbsCounted(x, nil) }

func bigToLimbsCounted(x *big.Int, count *ratCount) []uint64 {
	words := x.Bits()
	if len(words) > ratTextConversionWords {
		// math/big's divide-and-conquer text conversion is subquadratic;
		// its digits are packed into limbs eighteen at a time.
		text := x.Append(nil, 10)
		out := make([]uint64, digitLimbs(uint64(len(text)))+1)
		used := 0
		for end := len(text); end > 0; end -= decimalLimbDigits {
			var limb uint64
			for _, c := range text[max(end-decimalLimbDigits, 0):end] {
				limb = limb*10 + uint64(c-'0')
			}
			out[used] = limb
			used++
		}
		return out[:used]
	}
	return bigToLimbsByWords(x, count)
}

// bigToLimbsByWords is bigToLimbs by repeated limb multiplication, which
// allocates only the result.
func bigToLimbsByWords(x *big.Int, count *ratCount) []uint64 {
	words := x.Bits()
	n := uint64(len(words)) * uint64(bits.UintSize)
	u, _, _ := binaryEnvelope(max(n, 1))
	out := make([]uint64, digitLimbs(u)+1)
	used := 0
	if bits.UintSize == 64 {
		for wi := len(words) - 1; wi >= 0; wi-- {
			carry := uint64(words[wi])
			for i := range used {
				q, rem := limbs.DivBase128(out[i], carry)
				out[i] = rem
				carry = q
			}
			for carry != 0 {
				q := carry / decimalLimbBase
				out[used] = carry - q*decimalLimbBase
				carry = q
				used++
			}
			if count != nil {
				count.limbSteps += uint64(used)
			}
		}
	} else {
		for wi := len(words) - 1; wi >= 0; wi-- {
			carry := uint64(words[wi])
			for i := range used {
				p := out[i]
				q, rem := limbs.DivBase128(p>>32, p<<32|carry)
				out[i] = rem
				carry = q
			}
			for carry != 0 {
				q := carry / decimalLimbBase
				out[used] = carry - q*decimalLimbBase
				carry = q
				used++
			}
			if count != nil {
				count.limbSteps += uint64(used)
			}
		}
	}
	return out[:used]
}

// ratZero publishes the unsigned zero at exponent e under the one-digit,
// one-work tariff.
func ratZero(e int32, budget limits, op string) (Decimal, Conditions, error) {
	if !admitted(budget.MaxDigits, 1, true) || !contextFinalWork(1, 1, budget.MaxWork) {
		return contextFailure(op, ErrInsufficientStorage)
	}
	return zeroDecimal(e), 0, nil
}

func fromRatToExponent(r *big.Rat, target int32, mode RoundingMode, budget limits, op string) (Decimal, Conditions, error) {
	if r == nil {
		return syntaxFailure(op)
	}
	if mode > Exact {
		return quantizeInvalidMode(op)
	}
	s, ok := readRat(r)
	if !ok {
		return syntaxFailure(op)
	}
	if s.zero {
		return ratZero(target, budget, op)
	}
	t := int64(target)
	p := s.plan(t)
	if !p.ok || budget.MaxWork != 0 && p.charge > budget.MaxWork || !ratAdmitted(p.operandWords, p.quotientBound+1) {
		return contextFailure(op, ErrInsufficientStorage)
	}
	// A quotient that certainly exceeds the digit cap is refused before
	// the division builds it. The Exact mode first has to learn whether the
	// quotient is exact, which decides its refusal.
	if budget.MaxDigits != 0 && mode != Exact && !p.tiny && s.quotientDigitsFloor(p.k) > budget.MaxDigits {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if p.tiny {
		var tiny [2]uint64
		return finishToExponent(tiny[:0], divBelow, t, 0, s.negative, mode, p.charge, budget, op)
	}
	q, class := s.digits(p)
	return finishToExponent(q, class, t, 0, s.negative, mode, p.charge, budget, op)
}

// ratAdjustedLow is the lower bound a_lo: floorDiv((Δ−1)·c, 10^18) with the constant
// that underestimates log10 2 for the sign of Δ−1, so a_lo ≤ adjusted.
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

// fromRatContext serves a one-word numerator over a one-word denominator
// with the inline division kernels at ideal exponent 0: the exact quotient
// at precision 0, as FromRat does, and otherwise DivWithContext's rounding
// of the same quotient, which the general path reaches through the same
// finisher. A budget is admitted by ratExactInlineAdmitted at precision 0
// and by ratContextInlineAdmitted at a finite one; every other budget,
// shape and refusal stays with the general path.
func fromRatContext(r *big.Rat, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	if ctx.precision == 0 {
		if budget.MaxWork == 0 || budget.MaxWork >= 1 {
			if n, d, ok := ratInlineOperands(r); ok && d.words.hi == 0 {
				if q, ok := inlineDivExact(n, d); ok {
					if budget.MaxDigits != 0 && q.CoefficientDigits() > budget.MaxDigits {
						return Decimal{}, 0, budgetError(op, AxisDigits, budget.MaxDigits)
					}
					return q, 0, nil
				}
			}
		}
		return fromRatExact(r, budget, op)
	}
	if ctx.precision <= inlineDivMaxPrecision && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		if n, d, ok := ratInlineOperands(r); ok {
			if result, conditions, err, ok := inlineDivContext(n, d, &ctx, budget.MaxDigits, op); ok {
				return result, conditions, err
			}
		}
	}
	return fromRatContextGeneral(r, ctx, budget, op)
}

// fromRatContextGeneral is the general Context.FromRat path at a finite
// precision: it owns every budget charge and refusal.
func fromRatContextGeneral(r *big.Rat, ctx Context, budget limits, op string) (Decimal, Conditions, error) {
	if r == nil {
		return syntaxFailure(op)
	}
	s, ok := readRat(r)
	if !ok {
		return syntaxFailure(op)
	}
	if s.zero {
		return ratZero(0, budget, op)
	}
	precision := int64(ctx.precision)
	aLow, ok := ratAdjustedLow(s.bn, s.bd)
	if !ok {
		return contextFailure(op, ErrInsufficientStorage)
	}
	// With a_lo ≤ adjusted ≤ a_lo+1, q at t′ = a_lo−p+1 has p or p+1 digits.
	tPrime := aLow - precision + 1
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (precision - 1)
		tPrime = max(tPrime, etiny)
	}
	// Exact-first: a terminating value has at most bn+bd digits, so above
	// that precision it is exact and only a non-terminating value needs p
	// digits. Work then never grows with a precision the result does not
	// use. Each phase is precharged and admitted before it allocates; the
	// division phase is charged on top of the exact attempt.
	var spent uint64
	if bound, ok := arithmeticAdd(s.bn, s.bd); ok && uint64(ctx.precision) > bound {
		e := s.exactPlan()
		if e.ok && e.a-e.shared <= 1<<31 {
			if budget.MaxWork != 0 && e.charge > budget.MaxWork || !ratAdmitted(e.operandWords, e.quotientBound+1) {
				return contextFailure(op, ErrInsufficientStorage)
			}
			q, m, terminating := s.exactDigits(e)
			if terminating {
				return finishContext(q, divExactClass, -int64(m), etiny, 0, s.negative, &ctx, e.charge, budget, op)
			}
			spent = e.charge
		}
	}
	p := s.plan(tPrime)
	charge, ok := arithmeticAdd(spent, p.charge)
	if !p.ok || !ok || budget.MaxWork != 0 && charge > budget.MaxWork || !ratAdmitted(p.operandWords, p.quotientBound+1) {
		return contextFailure(op, ErrInsufficientStorage)
	}
	if spent != 0 && ctx.rounding == Exact {
		// The exact attempt proved the value does not terminate, so Exact
		// refuses without the division (a guarded overflow refuses alike).
		return contextExactRefusal(op)
	}
	if p.tiny {
		var tiny [2]uint64
		return finishContext(tiny[:0], divBelow, tPrime, etiny, 0, s.negative, &ctx, charge, budget, op)
	}
	q, class := s.digits(p)
	return finishContext(q, class, tPrime, etiny, 0, s.negative, &ctx, charge, budget, op)
}

func fromRatExact(r *big.Rat, budget limits, op string) (Decimal, Conditions, error) {
	if r == nil {
		return syntaxFailure(op)
	}
	s, ok := readRat(r)
	if !ok {
		return syntaxFailure(op)
	}
	if s.zero {
		return ratZero(0, budget, op)
	}
	e := s.exactPlan()
	if e.a-e.shared > 1<<31 {
		return contextFailure(op, ErrExponentRange)
	}
	if !e.ok || budget.MaxWork != 0 && e.charge > budget.MaxWork || !ratAdmitted(e.operandWords, e.quotientBound+1) {
		return contextFailure(op, ErrInsufficientStorage)
	}
	// An integer is its own exact result: one that certainly exceeds the
	// digit cap is refused before it is converted. A fraction first has to
	// show that it terminates, which the work cap bounds.
	if budget.MaxDigits != 0 && s.d == nil && s.quotientDigitsFloor(0) > budget.MaxDigits {
		return contextFailure(op, ErrInsufficientStorage)
	}
	q, m, terminating := s.exactDigits(e)
	if m > 1<<31 {
		return contextFailure(op, ErrExponentRange)
	}
	if !terminating {
		return Decimal{}, 0, conditionError(op, Inexact, ratRemedy)
	}
	result, err := finishExact(q, -int64(m), m, s.negative, e.charge, budget, op)
	return result, 0, err
}

// ratExactPlan is the bare path's precharge and operand words.
type ratExactPlan struct {
	a, shared, bMax uint64
	charge          uint64
	operandWords    uint64
	quotientBound   uint64
	ok              bool
}

// exactPlan computes the bare path's plan from bit lengths and trailing
// zero counts only. Only the twos are exact before the loop; twos
// shared by a non-reduced pair (written through Num or Denom) cancel by
// value, so exponent checks use a − shared.
func (s *ratSource) exactPlan() ratExactPlan {
	e := ratExactPlan{}
	if s.d != nil {
		e.a = uint64(s.d.TrailingZeroBits())
	}
	e.shared = min(uint64(s.n.TrailingZeroBits()), e.a)
	e.bMax = ratMaxFives(s.bd, e.a)
	e.charge, e.operandWords, e.quotientBound, e.ok = ratExactTerms(s.bn, s.bd, e.bMax, max(e.a, e.bMax))
	return e
}

// ratMaxFives bounds the fives of a denominator of bd bits with a trailing zero
// bits: ⌊(bd − a)·log5 2⌋.
func ratMaxFives(bd, a uint64) uint64 {
	hi, lo := bits.Mul64(bd-a, 430676558073393051)
	q, _ := bits.Div64(hi, lo, 1_000_000_000_000_000_000)
	return q
}

// ratExactTerms is the bare FromRat tariff for bit lengths bn,
// bd, a factor-5 loop of bMax iterations and a scale 10^m, m = max(a, bMax);
// shared by exactPlan and the estimators.
func ratExactTerms(bn, bd, bMax, m uint64) (charge, operandWords, quotientBound uint64, ok bool) {
	wn, wd := ratWords(bn), ratWords(bd)
	loop, ok1 := arithmeticMul(bMax, wd+1)
	quo, ok2 := ratDivisionCharge(wn, wd)
	wm, ok3 := ratPowerWords(m)
	power, ok4 := ratPowerCharge(wm)
	scale, ok5 := arithmeticMul(wn, wm)
	conversion, uc, ok6 := ratConversionCharge(wn + wm)
	charge, ok7 := checkedSum(loop, quo, power, scale, conversion, wn, wd)
	operands, ok8 := checkedSum(wn, wd, wn, wm)
	return charge, operands, uc, ok1 && ok2 && ok3 && ok4 && ok5 && ok6 && ok7 && ok8
}

// ratExactWorst is the bare tariff's maximum over every denominator of bd
// bits, whatever its trailing zero bits a ∈ [0, bd−1]: the
// loop term decreases in a (maximum at a = 0), and max(a, bMax(a)) is
// V-shaped (maximum at an endpoint), so the sum of per-term maxima is
// computed in O(1).
func ratExactWorst(bn, bd uint64) (charge, operandWords, quotientBound uint64, ok bool) {
	bMax := ratMaxFives(bd, 0)
	m := bMax
	if bd > 0 {
		m = max(bMax, bd-1)
	}
	return ratExactTerms(bn, bd, bMax, m)
}

// exactDigits runs the admitted bare path: it removes the fives of d by
// the precharged loop, tests whether d″ divides n, and returns the exact
// coefficient n·2^(m−a)·5^(m−b)/d″ with its exponent −m. terminating is
// false, with no coefficient, when the value does not terminate.
// ratCount records the FromRat family's own loop trip counts for tests;
// production passes nil, as divCount does for the division
// kernel.
type ratCount struct {
	fives     uint64 // successful factor-5 divisions (each removes ≥ 1 five)
	limbSteps uint64 // bigToLimbsByWords inner steps
}

// ratFivePrefix is the number of fives the valuation loops remove one at a
// time before continuing on fiveLadder: a valuation up to it costs exactly
// the single-five loop, divisions and allocations included.
const ratFivePrefix = 32

// fiveLadder removes the rest of a valuation once v fives are removed one
// at a time: it divides x > 0 by 5 while 5 divides it and v < limit, and
// returns the quotient, the spare buffer and the final v. quotient and rem
// are scratch; the result and the spare buffer are x and quotient in some
// order, and five holds 5 and is never modified.
//
// Ascending, x is divided by p_k = 5^(2^k) while it divides and p_{k+1} =
// p_k² still fits in x and the limit; when the ascent stops at k, the
// fives still to remove are t = min(ν5(x), limit−v) < 2^(k+1) (or < 2^k
// when p_k itself was declined), and a descent over p_k, …, p_0 removes
// exactly the binary digits of t, because p_i is taken iff 5^(2^i) | x
// and 2^i ≤ limit−v, that is iff t ≥ 2^i. The ladder takes O(log v)
// divisions whose divisors never exceed x or 5^limit, so its word
// operations stay within the charged loop term (limit or bMax)·(words+1)
// of the single-five loop it replaces; its powers sum to less than twice
// the largest, which is at most x.
func fiveLadder(x, quotient, rem, five *big.Int, limit, v uint64, count *ratCount) (*big.Int, *big.Int, uint64) {
	var powers [64]*big.Int
	powers[0] = five
	take := func(k int) bool {
		p := powers[k]
		if limit-v < 1<<k || p.BitLen() > x.BitLen() {
			return false // the limit, or p > x > 0, excludes p
		}
		quotient.QuoRem(x, p, rem)
		if rem.Sign() != 0 {
			return false
		}
		x, quotient = quotient, x
		v += 1 << k
		if count != nil {
			count.fives++
		}
		return true
	}
	k := 0
	for take(k) {
		p := powers[k]
		if k+1 == len(powers) || (limit-v)>>1 < 1<<k || 2*p.BitLen()-1 > x.BitLen() {
			k++ // p_{k+1} > x or beyond the limit: t < 2^(k+1)
			break
		}
		powers[k+1] = new(big.Int).Mul(p, p)
		k++
	}
	for k--; k >= 0; k-- {
		take(k)
	}
	return x, quotient, v
}

func (s *ratSource) exactDigits(e ratExactPlan) (q []uint64, m uint64, terminating bool) {
	return s.exactDigitsCounted(e, nil)
}

func (s *ratSource) exactDigitsCounted(e ratExactPlan, count *ratCount) (q []uint64, m uint64, terminating bool) {
	denominator := s.d
	if denominator == nil {
		denominator = big.NewInt(1) // admitted work, never the precharge
	}
	reduced := new(big.Int).Rsh(denominator, uint(e.a))
	five := big.NewInt(5)
	// One quotient and one remainder are reused across the loop, so its
	// allocation is O(words), not O(b·words).
	quotient, rem := new(big.Int), new(big.Int)
	// When count == nil (production), batch-strip 5^27 (largest power of 5 in uint64)
	// before falling into fiveLadder, cutting big.Int.QuoRem calls by up to 27x.
	var b uint64
	if count == nil {
		const pow5_27 = uint64(7_450_580_596_923_828_125)
		if reduced.BitLen() >= 63 {
			five27 := new(big.Int).SetUint64(pow5_27)
			for reduced.BitLen() >= 63 {
				quotient.QuoRem(reduced, five27, rem)
				if rem.Sign() != 0 {
					break
				}
				reduced, quotient = quotient, reduced
				b += 27
				if b >= 54 {
					reduced, quotient, b = fiveLadder(reduced, quotient, rem, five, math.MaxUint64, b, nil)
					break
				}
			}
		}
		for {
			quotient.QuoRem(reduced, five, rem)
			if rem.Sign() != 0 {
				break
			}
			reduced, quotient = quotient, reduced
			b++
		}
	} else {
		// The single-five loop, inline: a valuation reaching ratFivePrefix
		// continues on the block ladder.
		for {
			if b == ratFivePrefix {
				reduced, quotient, b = fiveLadder(reduced, quotient, rem, five, math.MaxUint64, b, count)
				break
			}
			quotient.QuoRem(reduced, five, rem)
			if rem.Sign() != 0 {
				break
			}
			reduced, quotient = quotient, reduced
			b++
			count.fives++
		}
	}
	a := e.a - e.shared
	m = max(a, b)
	if m > 1<<31 {
		return nil, m, false
	}
	numerator := new(big.Int).Abs(s.n)
	numerator.Rsh(numerator, uint(e.shared))
	quotient.QuoRem(numerator, reduced, rem) // quotient and reduced are distinct
	if rem.Sign() != 0 {
		return nil, m, false
	}
	quotient.Lsh(quotient, uint(m-a))
	quotient.Mul(quotient, new(big.Int).Exp(five, new(big.Int).SetUint64(m-b), nil))
	return bigToLimbsCounted(quotient, count), m, true
}

// Rat sets z to the exactly equal value in lowest terms and returns z; a
// nil z allocates a new *big.Rat, as big.Float.Rat does. On a refusal z is
// not modified.
func (d Decimal) Rat(z *big.Rat) (*big.Rat, error) {
	return d.ratWithBudget(z, Budget{}, "Rat")
}

// Rat converts d to an exact *big.Rat under c's Budget (MaxInputDigits,
// MaxDigits, MaxAllocBytes, MaxWork). When z is nonnil, its value is replaced
// on success; on error z is unchanged.
func (c Context) Rat(d Decimal, z *big.Rat) (*big.Rat, error) {
	return d.ratWithBudget(z, c.Budget(), "Context.Rat")
}

func (d Decimal) ratWithBudget(dst *big.Rat, budget Budget, op string) (*big.Rat, error) {
	if d.isZero() {
		return ratDestination(dst).SetInt64(0), nil
	}
	if budget.MaxAllocBytes == 0 && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		if d.slow == nil && d.exponent() >= -38 {
			if budget.MaxInputDigits|budget.MaxDigits == 0 {
				if out, ok := d.ratInline(dst); ok {
					return out, nil
				}
			} else if d.words.hi == 0 && d.exponent() < 0 && d.exponent() >= -19 {
				c := d.words.lo
				digits := uint64(wordDigits(c))
				if budget.MaxInputDigits != 0 && digits > budget.MaxInputDigits {
					return nil, budgetError(op, AxisInputDigits, budget.MaxInputDigits)
				}
				j := uint64(-int64(d.exponent()))
				var z uint64
				for z < j && c%10 == 0 {
					c /= 10
					z++
				}
				j -= z
				if budget.MaxDigits != 0 && (digits-z > budget.MaxDigits || j+1 > budget.MaxDigits) {
					return nil, budgetError(op, AxisDigits, budget.MaxDigits)
				}
				if out, ok := d.ratInline(dst); ok {
					return out, nil
				}
			}
		}
	}
	return d.ratGeneral(dst, budget, op)
}

// ratGeneral is the general Rat conversion of a nonzero value: it owns
// every budget charge and refusal.
func (d Decimal) ratGeneral(dst *big.Rat, budget Budget, op string) (*big.Rat, error) {
	refuse := func(code ErrorCode) (*big.Rat, error) { return nil, newError(op, code) }
	v := coefficientViewOf(d)
	digits, ok := arithmeticDigits(&v)
	if !ok {
		return refuse(ErrInsufficientStorage)
	}
	if budget.MaxInputDigits != 0 && digits > budget.MaxInputDigits {
		return nil, budgetError(op, AxisInputDigits, budget.MaxInputDigits)
	}
	if d.exponent() >= 0 {
		// Integral: numerator c·10^e over 1, through the BigInt egress path
		// and its envelope.
		n, err := d.bigIntWithBudget(nil, budget, op)
		if err != nil {
			return nil, err
		}
		// The Rat takes the fresh words by reference (SetBits), without the
		// copy SetInt makes; SetInt64 resets its denominator to 1.
		out := ratDestination(dst).SetInt64(1)
		out.Num().SetBits(n.Bits())
		if d.negative() {
			out.Num().Neg(out.Num())
		}
		return out, nil
	}
	// c·10^−j: strip trailing decimal zeros on the limbs first.
	j := uint64(-int64(d.exponent()))
	z := min(countTrailingZeros(&v), j)
	j -= z
	numeratorDigits := digits - z
	if budget.MaxDigits != 0 && (numeratorDigits > budget.MaxDigits || j+1 > budget.MaxDigits) {
		return nil, budgetError(op, AxisDigits, budget.MaxDigits)
	}
	work, wc, wj, ok := ratEgressCharge(digits, j, z)
	if !ok {
		return refuse(ErrInsufficientStorage)
	}
	if budget.MaxWork != 0 && work > budget.MaxWork {
		return nil, budgetError(op, AxisWork, budget.MaxWork)
	}
	if !ratAdmitted(wc+wj, numeratorDigits) {
		return refuse(ErrInsufficientStorage)
	}
	integral := d.withExponent(0).withNegative(false)
	if z > 0 {
		reduced, _, err := ExactContext().Quantize(integral, int32(z))
		if err != nil {
			return nil, err
		}
		integral = reduced
		integral = integral.withExponent(0)
	}
	c, err := integral.bigIntWithBudget(nil, Budget{}, op)
	if err != nil {
		return nil, err
	}
	// Remove common factors of 2 and 5 with the denominator 2^j·5^j.
	twos := min(uint64(c.TrailingZeroBits()), j)
	c.Rsh(c, uint(twos))
	five := big.NewInt(5)
	q, rem := new(big.Int), new(big.Int) // reused: O(words) allocation
	fives := uint64(0)
	if j >= 27 && c.BitLen() >= 63 {
		const pow5_27 = uint64(7_450_580_596_923_828_125)
		five27 := new(big.Int).SetUint64(pow5_27)
		for j-fives >= 27 && c.BitLen() >= 63 {
			q.QuoRem(c, five27, rem)
			if rem.Sign() != 0 {
				break
			}
			c, q = q, c
			fives += 27
			if fives >= 54 && j-fives >= 32 {
				c, _, fives = fiveLadder(c, q, rem, five, j, fives, nil)
				break
			}
		}
	}
	for fives < j {
		q.QuoRem(c, five, rem)
		if rem.Sign() != 0 {
			break
		}
		c, q = q, c
		fives++
	}
	den := new(big.Int).Exp(five, new(big.Int).SetUint64(j-fives), nil)
	den.Lsh(den, uint(j-twos))
	// The pair is already in lowest terms. The Rat takes both integers'
	// words by reference: no Set copies and no SetFrac normalization.
	// SetInt64 initializes the denominator so Denom returns a reference.
	out := ratDestination(dst).SetInt64(1)
	out.Num().SetBits(c.Bits())
	if d.negative() {
		out.Num().Neg(out.Num())
	}
	out.Denom().SetBits(den.Bits())
	return out, nil
}

// setBigUint128 stores a nonzero uint128 magnitude into z, reusing z's word
// slice when possible so caller-provided *big.Rat destinations avoid extra allocs.
func setBigUint128(z *big.Int, w uint128) {
	if w.hi == 0 {
		z.SetUint64(w.lo)
		return
	}
	if bits.UintSize == 64 {
		buf := z.Bits()
		if cap(buf) >= 2 {
			buf = buf[:2]
		} else {
			buf = make([]big.Word, 2)
		}
		buf[0] = big.Word(w.lo)
		buf[1] = big.Word(w.hi)
		z.SetBits(buf)
		return
	}
	var raw [4]big.Word
	raw[0] = big.Word(w.lo)
	raw[1] = big.Word(w.lo >> 32)
	raw[2] = big.Word(w.hi)
	raw[3] = big.Word(w.hi >> 32)
	n := 4
	for n > 0 && raw[n-1] == 0 {
		n--
	}
	buf := z.Bits()
	if cap(buf) >= n {
		buf = buf[:n]
	} else {
		buf = make([]big.Word, n)
	}
	copy(buf, raw[:n])
	z.SetBits(buf)
}

// pow5Uint128 returns 5^k for 0 <= k <= 38 as a uint128.
func pow5Uint128(k uint) uint128 {
	if k <= 27 {
		return uint128{lo: pow5Words[k]}
	}
	hi, lo := bits.Mul64(pow5Words[27], pow5Words[k-27])
	return uint128{lo: lo, hi: hi}
}

// ratInline is the Rat of an inline nonzero coefficient c at an exponent
// e >= -38 whose reduced numerator and denominator both fit in uint128:
// shared twos are shifted out, shared fives are divided via exact modular
// inverse inv5Pow1 (zero hardware divisions), and both uint128 values are
// written directly into *big.Rat.
func (d Decimal) ratInline(dst *big.Rat) (*big.Rat, bool) {
	if d.slow != nil || d.words.lo|d.words.hi == 0 {
		return nil, false
	}
	e := d.exponent()
	if e >= 0 {
		scaled, ok := inlineScale(d.words, uint64(e))
		if !ok {
			return nil, false
		}
		out := ratDestination(dst).SetInt64(1)
		setBigUint128(out.Num(), scaled)
		if d.negative() {
			out.Num().Neg(out.Num())
		}
		return out, true
	}
	if e < -38 {
		return nil, false
	}
	j := uint(-e)
	c := d.words
	if c.hi == 0 && j <= 19 {
		w := c.lo
		twos := min(uint(bits.TrailingZeros64(w)), j)
		w >>= twos
		fives := uint(0)
		for fives < j {
			q5 := w * inv5Pow1
			if q5 > math.MaxUint64/5 {
				break
			}
			w = q5
			fives++
		}
		out := ratDestination(dst).SetInt64(1)
		out.Num().SetUint64(w)
		if d.negative() {
			out.Num().Neg(out.Num())
		}
		out.Denom().SetUint64(float64Fives[j-fives] << (j - twos))
		return out, true
	}
	// General 128-bit inline fractional path (1 <= j <= 38):
	var tz uint
	if c.lo != 0 {
		tz = uint(bits.TrailingZeros64(c.lo))
	} else {
		tz = 64 + uint(bits.TrailingZeros64(c.hi))
	}
	twos := min(tz, j)
	if twos >= 64 {
		c = uint128{lo: c.hi >> (twos - 64)}
	} else if twos > 0 {
		c = uint128{lo: c.lo>>twos | c.hi<<(64-twos), hi: c.hi >> twos}
	}
	fives := uint(0)
	for fives < j {
		if c.hi == 0 {
			q5 := c.lo * inv5Pow1
			if q5 > math.MaxUint64/5 {
				break
			}
			c.lo = q5
			fives++
		} else {
			qLo := c.lo * inv5Pow1
			carry, _ := bits.Mul64(qLo, 5)
			if c.hi < carry {
				break
			}
			qHi := (c.hi - carry) * inv5Pow1
			if qHi > math.MaxUint64/5 {
				break
			}
			c = uint128{lo: qLo, hi: qHi}
			fives++
		}
	}
	// Denominator = 5^(j-fives) << (j-twos) <= 10^38 < 2^128.
	den := pow5Uint128(j - fives)
	shift := j - twos
	if shift > 0 {
		den = uint128{lo: den.lo << shift, hi: den.hi<<shift | den.lo>>(64-shift)}
	}
	out := ratDestination(dst).SetInt64(1)
	setBigUint128(out.Num(), c)
	if d.negative() {
		out.Num().Neg(out.Num())
	}
	setBigUint128(out.Denom(), den)
	return out, true
}

// ratDestination is dst, or a new *big.Rat for a nil dst; callers take it
// only once the conversion can no longer refuse.
func ratDestination(dst *big.Rat) *big.Rat {
	if dst == nil {
		return new(big.Rat)
	}
	return dst
}

// ratEgressCharge is Rat's tariff for a d-digit coefficient at exponent
// −(j+z) with z stripped trailing zeros, shared with
// the estimators: W_BigInt of the stripped coefficient, the
// factor-5 loop (j+1)·wc, the power P(wj) and wj, plus the limb strip d when
// z > 0; wc and wj are the numerator's and 10^j's word bounds.
func ratEgressCharge(digits, j, z uint64) (work, wc, wj uint64, ok bool) {
	numeratorDigits := digits - z
	wc = ratWords(numeratorDigits*332193/100000 + 1)
	wj, okj := ratPowerWords(j)
	power, okp := ratPowerCharge(wj)
	loop, okl := arithmeticMul(j+1, wc)
	convert, okc := bigIntEgressWork(numeratorDigits, numeratorDigits)
	var strip uint64
	if z > 0 {
		strip = digits
	}
	work, okw := checkedSum(convert, loop, power, wj, strip)
	return work, wc, wj, okj && okp && okl && okc && okw
}

// countTrailingZeros counts trailing decimal zeros of a nonzero coefficient.
func countTrailingZeros(v *coefficientView) uint64 {
	var z uint64
	for i := range v.count {
		limb := v.limb(i)
		if limb == 0 {
			z += decimalLimbDigits
			continue
		}
		for limb%10 == 0 {
			limb /= 10
			z++
		}
		break
	}
	return z
}
