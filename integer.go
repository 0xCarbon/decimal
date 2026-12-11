// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math/big"
	"math/bits"

	"github.com/0xCarbon/decimal/core/limbs"
	"github.com/0xCarbon/decimal/internal/tariff"
)

// FromInt constructs an exact decimal integer at exponent zero from any signed
// Go integer type.
func FromInt[T ~int | ~int8 | ~int16 | ~int32 | ~int64](value T) Decimal {
	return New(int64(value), 0)
}

// FromUint constructs an exact decimal integer at exponent zero from any
// unsigned Go integer type.
func FromUint[T ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr](value T) Decimal {
	return inlineDecimal(uint128{lo: uint64(value)}, 0, false)
}

// FromInt64 constructs an exact decimal integer at exponent zero.
func FromInt64(value int64) Decimal { return New(value, 0) }

// FromUint64 constructs an exact decimal integer at exponent zero.
func FromUint64(value uint64) Decimal {
	return inlineDecimal(uint128{lo: value}, 0, false)
}

// Int64 returns the exact numeric integer. A fractional or out-of-range
// value returns zero and a typed error without materializing a large integer.
func (d Decimal) Int64() (int64, error) {
	if d.isZero() {
		return 0, nil
	}
	limit := uint64(1<<63 - 1)
	if d.negative() {
		limit++
	}
	if d.slow == nil && d.words.hi == 0 {
		if d.exponent() == 0 {
			if d.words.lo > limit {
				return 0, newError("Int64", ErrIntegerRange)
			}
			return signedMagnitude(d.words.lo, d.negative()), nil
		}
		magnitude, code := wordInteger(d.words.lo, d.exponent(), limit)
		if code != 0 {
			return 0, newError("Int64", code)
		}
		return signedMagnitude(magnitude, d.negative()), nil
	}
	return d.int64Limbs(limit)
}

// int64Limbs is the general limb path for coefficients of two or more words.
func (d Decimal) int64Limbs(limit uint64) (int64, error) {
	v := coefficientViewOf(d)
	digits, ok := arithmeticDigits(&v)
	if !ok {
		return 0, newError("Int64", ErrIntegerRange)
	}
	var drop, extra uint64
	if d.exponent() < 0 {
		drop = uint64(-int64(d.exponent()))
		if drop >= digits || !integerLowDigitsZero(&v, drop) {
			return 0, newError("Int64", ErrNonIntegral)
		}
	} else {
		extra = uint64(d.exponent())
	}
	resultDigits := digits - drop + extra
	if resultDigits > 19 {
		return 0, newError("Int64", ErrIntegerRange)
	}
	magnitude, ok := integerMagnitude(&v, digits, drop, extra, limit)
	if !ok {
		return 0, newError("Int64", ErrIntegerRange)
	}
	return signedMagnitude(magnitude, d.negative()), nil
}

// signedMagnitude negates in two's complement; 2^63 maps to MinInt64.
func signedMagnitude(magnitude uint64, negative bool) int64 {
	if negative {
		return int64(-magnitude)
	}
	return int64(magnitude)
}

// wordInteger converts a nonzero one-word coefficient times 10^exponent to an
// exact integer at most limit. It returns ErrNonIntegral before range.
func wordInteger(coefficient uint64, exponent int32, limit uint64) (uint64, ErrorCode) {
	if exponent < 0 {
		if exponent < -19 {
			return 0, ErrNonIntegral // 10^20 exceeds every nonzero word
		}
		q, r := divPow10Word(coefficient, int(-exponent))
		if r != 0 {
			return 0, ErrNonIntegral
		}
		coefficient = q
	} else if exponent > 0 {
		if exponent > 19 {
			return 0, ErrIntegerRange
		}
		high, low := bits.Mul64(coefficient, pow10Words[exponent])
		if high != 0 {
			return 0, ErrIntegerRange
		}
		coefficient = low
	}
	if coefficient > limit {
		return 0, ErrIntegerRange
	}
	return coefficient, 0
}

// Uint64 returns the exact numeric integer or an error if the value is
// fractional or outside the unsigned 64-bit range.
func (d Decimal) Uint64() (uint64, error) {
	if d.isZero() {
		return 0, nil
	}
	if d.slow == nil && d.words.hi == 0 {
		if d.exponent() == 0 && !d.negative() {
			return d.words.lo, nil
		}
		limit := ^uint64(0)
		if d.negative() {
			limit = 0 // any nonzero negative integer is out of range
		}
		magnitude, code := wordInteger(d.words.lo, d.exponent(), limit)
		if code != 0 {
			return 0, newError("Uint64", code)
		}
		return magnitude, nil
	}
	return d.uint64Limbs()
}

// uint64Limbs is the general limb path for coefficients of two or more words.
func (d Decimal) uint64Limbs() (uint64, error) {
	v := coefficientViewOf(d)
	digits, ok := arithmeticDigits(&v)
	if !ok {
		return 0, newError("Uint64", ErrIntegerRange)
	}
	var drop, extra uint64
	if d.exponent() < 0 {
		drop = uint64(-int64(d.exponent()))
		if drop >= digits || !integerLowDigitsZero(&v, drop) {
			return 0, newError("Uint64", ErrNonIntegral)
		}
	} else {
		extra = uint64(d.exponent())
	}
	if d.negative() || digits-drop+extra > 20 {
		return 0, newError("Uint64", ErrIntegerRange)
	}
	magnitude, ok := integerMagnitude(&v, digits, drop, extra, ^uint64(0))
	if !ok {
		return 0, newError("Uint64", ErrIntegerRange)
	}
	return magnitude, nil
}

func integerLowDigitsZero(v *coefficientView, count uint64) bool {
	whole, part := count/decimalLimbDigits, count%decimalLimbDigits
	for i := range whole {
		if v.limb(int(i)) != 0 {
			return false
		}
	}
	if part == 0 {
		return true
	}
	_, rem := divPow10Word(v.limb(int(whole)), int(part))
	return rem == 0
}

func integerMagnitude(v *coefficientView, digits, drop, extra, limit uint64) (uint64, bool) {
	var magnitude uint64
	for position := digits; position > drop; {
		position--
		digit := uint64(quantizeDigit(v, position))
		if magnitude > (limit-digit)/10 {
			return 0, false
		}
		magnitude = magnitude*10 + digit
	}
	for range extra {
		if magnitude > limit/10 {
			return 0, false
		}
		magnitude *= 10
	}
	return magnitude, true
}

// bigIntObjectBytes conservatively covers big.Int's bool and slice header.
const bigIntObjectBytes = tariff.BigIntObjectBytes

func bigIntRoundObject(size uint64) (uint64, bool) {
	return tariff.RoundPage(size)
}

// bigIntTarget is the physical plan for one Go target: its big.Word width,
// Go int maximum and portable object/address ceilings derived from bits.UintSize.
type bigIntTarget struct{ wordBits, maxInt, maxAddressBytes, maxObjectBytes uint64 }

type bigIntIngressPlan struct {
	u, w, limbs, sourceBytes, outputBytes, holderBytes         uint64
	sourceRoundedBytes, outputRoundedBytes, holderRoundedBytes uint64
}

func bigIntIngressRuntimeTarget() bigIntTarget {
	rt := tariff.RuntimeTarget()
	return bigIntTarget{
		wordBits:        rt.WordBits,
		maxInt:          rt.MaxInt,
		maxAddressBytes: rt.MaxAddressBytes,
		maxObjectBytes:  rt.MaxObjectBytes,
	}
}

// bigIntTargetFor plans a target whose big.Word and int are wordBits wide.
// An unknown word size yields zero limits, which fail closed.
func bigIntTargetFor(wordBits uint64) bigIntTarget {
	rt := tariff.TargetFor(wordBits)
	return bigIntTarget{
		wordBits:        rt.WordBits,
		maxInt:          rt.MaxInt,
		maxAddressBytes: rt.MaxAddressBytes,
		maxObjectBytes:  rt.MaxObjectBytes,
	}
}

// bigIntIngressSafeBitLength derives the full-width bit length of a
// normalized Bits view from its length and top word alone. Unlike
// big.Int.BitLen it cannot wrap on 32-bit targets.
func bigIntIngressSafeBitLength(wordCount, top, wordBits uint64) (uint64, bool) {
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

// bigIntIngressPreflight checks the quotas for a nonzero n-bit source and
// every planned allocation, counting the live source words, before any
// coefficient word is read.
func bigIntIngressPreflight(n uint64, budget Budget, target bigIntTarget) (bigIntIngressPlan, bool) {
	if n == 0 || target.wordBits != 32 && target.wordBits != 64 || target.maxInt == 0 || target.maxObjectBytes == 0 || target.maxAddressBytes == 0 {
		return bigIntIngressPlan{}, false
	}
	q, r := n/100000, n%100000
	qpart, ok := arithmeticMul(q, 30103)
	if !ok {
		return bigIntIngressPlan{}, false
	}
	u, ok := arithmeticAdd(qpart, r*30103/100000) // r < 100000
	if !ok {
		return bigIntIngressPlan{}, false
	}
	u, ok = arithmeticAdd(u, 1)
	if !ok || !admitted(budget.MaxInputDigits, u, true) || !admitted(budget.MaxDigits, u, true) {
		return bigIntIngressPlan{}, false
	}
	plan := bigIntIngressPlan{u: u, limbs: digitLimbs(u), holderBytes: slowHolderBytes}
	if budget.MaxWork != 0 {
		t, ok := arithmeticMul(tariffTiles(u), 2)
		if !ok {
			return bigIntIngressPlan{}, false
		}
		square, ok := arithmeticMul(t, t)
		if !ok {
			return bigIntIngressPlan{}, false
		}
		plan.w, ok = arithmeticAdd(square, t)
		if !ok || plan.w > budget.MaxWork {
			return bigIntIngressPlan{}, false
		}
	}
	plan.outputBytes, ok = arithmeticMul(plan.limbs, 8)
	if !ok || plan.limbs > target.maxInt || plan.limbs > decimalSlowLenMax || plan.outputBytes > target.maxInt || plan.holderBytes > target.maxInt {
		return bigIntIngressPlan{}, false
	}
	sourceWords := 1 + (n-1)/target.wordBits
	if sourceWords > target.maxInt {
		return bigIntIngressPlan{}, false
	}
	plan.sourceBytes, ok = arithmeticMul(sourceWords, target.wordBits/8)
	if !ok || plan.sourceBytes > target.maxInt {
		return bigIntIngressPlan{}, false
	}
	if plan.sourceRoundedBytes, ok = bigIntRoundObject(plan.sourceBytes); !ok {
		return bigIntIngressPlan{}, false
	}
	if plan.outputRoundedBytes, ok = bigIntRoundObject(plan.outputBytes); !ok {
		return bigIntIngressPlan{}, false
	}
	plan.holderRoundedBytes, ok = bigIntRoundObject(plan.holderBytes)
	if !ok || plan.outputRoundedBytes > target.maxObjectBytes || plan.holderRoundedBytes > target.maxObjectBytes {
		return bigIntIngressPlan{}, false
	}
	total, ok := arithmeticAdd(plan.sourceRoundedBytes, plan.outputRoundedBytes)
	if !ok {
		return bigIntIngressPlan{}, false
	}
	total, ok = arithmeticAdd(total, plan.holderRoundedBytes)
	if !ok || total > target.maxAddressBytes {
		return bigIntIngressPlan{}, false
	}
	return plan, true
}

// FromBigInt constructs the exact integer value at exponent zero. A nil
// source, or one whose Bits view has a zero highest word after raw mutation,
// returns ErrConversionSyntax; a source beyond the platform's addressable
// allocation returns ErrInsufficientStorage. The result never aliases the
// source, which must not be mutated concurrently.
func FromBigInt(value *big.Int) (Decimal, error) {
	return fromBigInt(value, Budget{}, "FromBigInt")
}

// FromBigInt converts value to an exact Decimal at exponent zero under c's
// Budget (MaxInputDigits, MaxDigits, MaxAllocBytes, MaxWork).
func (c Context) FromBigInt(value *big.Int) (Decimal, error) {
	return fromBigInt(value, c.Budget(), "Context.FromBigInt")
}

// fromBigInt converts on the running target. A well-formed source of at most
// 128 bits takes the 0-alloc inline fast path whenever physical digit and
// fast-path work (1) caps admit it.
func fromBigInt(value *big.Int, budget Budget, op string) (Decimal, error) {
	if budget.MaxWork == 0 || budget.MaxWork >= 1 {
		if d, ok := fromBigIntInline(value); ok {
			digits := d.CoefficientDigits()
			if budget.MaxInputDigits != 0 && digits > budget.MaxInputDigits {
				return Decimal{}, budgetError(op, AxisInputDigits, budget.MaxInputDigits)
			}
			if budget.MaxDigits != 0 && digits > budget.MaxDigits {
				return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
			}
			return d, nil
		}
	}
	return fromBigIntOnTarget(value, budget, op, bigIntIngressRuntimeTarget())
}

// fromBigIntInline is the conversion of a well-formed magnitude
// below 2^128 on the running target: zero, or at most 128 bits of words
// with a nonzero top word, which are the inline coefficient as they are.
// The preflight admits every such source on every 32- and 64-bit target
// (its three planned objects round to one page each), so only the copy
// remains. ok is false for nil, malformed and longer sources.
func fromBigIntInline(value *big.Int) (Decimal, bool) {
	if value == nil {
		return Decimal{}, false
	}
	words := value.Bits()
	if len(words) > 128/bits.UintSize || len(words) != 0 && words[len(words)-1] == 0 {
		return Decimal{}, false
	}
	var w uint128
	if bits.UintSize == 64 {
		switch len(words) {
		case 2:
			w.hi = uint64(words[1])
			fallthrough
		case 1:
			w.lo = uint64(words[0])
		}
	} else {
		for i, word := range words { // at most four 32-bit words
			if i < 2 {
				w.lo |= uint64(word) << (32 * uint(i))
			} else {
				w.hi |= uint64(word) << (32 * uint(i-2))
			}
		}
	}
	return inlineDecimal(w, 0, value.Sign() < 0), true
}

func fromBigIntOnTarget(value *big.Int, budget Budget, op string, target bigIntTarget) (Decimal, error) {
	if value == nil {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	// Bits returns a borrowed slice header. Read only its length and top word
	// before admission; never mutate or retain its backing storage.
	words := value.Bits()
	if len(words) == 0 {
		if budget.MaxInputDigits != 0 && 1 > budget.MaxInputDigits {
			return Decimal{}, budgetError(op, AxisInputDigits, budget.MaxInputDigits)
		}
		if budget.MaxDigits != 0 && 1 > budget.MaxDigits {
			return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
		}
		if budget.MaxWork != 0 && 1 > budget.MaxWork {
			return Decimal{}, budgetError(op, AxisWork, budget.MaxWork)
		}
		return Decimal{}, nil
	}
	top := words[len(words)-1]
	if top == 0 {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	n, ok := bigIntIngressSafeBitLength(uint64(len(words)), uint64(top), uint64(bits.UintSize))
	if !ok {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	plan, ok := bigIntIngressPreflight(n, budget, target)
	if !ok {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	if plan.limbs <= conversionScratchLimbs {
		var scratch [conversionScratchLimbs]uint64
		used, ok := bigIntFill(scratch[:plan.limbs], words, n)
		if !ok {
			return arithmeticFailure(op, ErrInsufficientStorage)
		}
		return publishScratch(scratch[:used], 0, value.Sign() < 0), nil
	}
	out := make([]uint64, int(plan.limbs))
	used, ok := bigIntFill(out, words, n)
	if !ok {
		return arithmeticFailure(op, ErrInsufficientStorage)
	}
	return publishOwned(out[:used], 0, value.Sign() < 0), nil
}

// bigIntFill converts the n-bit magnitude in words into base-10^18 limbs in
// out, sized by the proved envelope, and returns the count used; false
// reports an internal invariant breach.
func bigIntFill(out []uint64, words []big.Word, n uint64) (int, bool) {
	if bits.UintSize == 64 {
		wordCount := int(1 + (n-1)/64)
		if wordCount > 32 {
			var wStack [512]uint64
			var w64 []uint64
			if wordCount <= len(wStack) {
				w64 = wStack[:wordCount]
			} else {
				w64 = make([]uint64, wordCount)
			}
			for i := range wordCount {
				w64[i] = uint64(words[i])
			}
			res := limbs.FromWords64(out, w64)
			if len(res) == 0 || res[len(res)-1] == 0 {
				return 0, false
			}
			return len(res), true
		}
		used := 0
		for wi := wordCount - 1; wi >= 0; wi-- {
			carry := uint64(words[wi])
			for j := range used {
				q, rem := limbs.DivBase128(out[j], carry)
				out[j] = rem
				carry = q
			}
			for carry != 0 {
				if used == len(out) { // unreachable under the proved U envelope
					return 0, false
				}
				q := carry / decimalLimbBase
				out[used] = carry - q*decimalLimbBase
				carry = q
				used++
			}
		}
		if used == 0 || out[used-1] == 0 { // internal invariant
			return 0, false
		}
		return used, true
	}
	chunks := int(1 + (n-1)/32)
	n64 := (chunks + 1) / 2
	if n64 > 32 {
		var wStack [512]uint64
		var w64 []uint64
		if n64 <= len(wStack) {
			w64 = wStack[:n64]
		} else {
			w64 = make([]uint64, n64)
		}
		for i := range n64 {
			lo := uint64(words[2*i])
			var hi uint64
			if 2*i+1 < chunks {
				hi = uint64(words[2*i+1])
			}
			w64[i] = lo | hi<<32
		}
		res := limbs.FromWords64(out, w64)
		if len(res) == 0 || res[len(res)-1] == 0 {
			return 0, false
		}
		return len(res), true
	}
	used := 0
	for chunkIndex := chunks; chunkIndex > 0; chunkIndex-- {
		carry := uint64(words[chunkIndex-1])
		for j := range used {
			p := out[j]
			q, rem := limbs.DivBase128(p>>32, p<<32|carry)
			out[j] = rem
			carry = q
		}
		for carry != 0 {
			if used == len(out) {
				return 0, false
			}
			q := carry / decimalLimbBase
			out[used] = carry - q*decimalLimbBase
			carry = q
			used++
		}
	}
	if used == 0 || out[used-1] == 0 { // internal invariant
		return 0, false
	}
	return used, true
}

// BigInt sets z to the exact numeric integer and returns z, reusing z's
// words when they have room; a nil z allocates a new *big.Int, as
// big.Float.Int does. A fractional value returns ErrNonIntegral; checked
// growth may return ErrInsufficientStorage before allocating the result. On
// a refusal z is not modified.
func (d Decimal) BigInt(z *big.Int) (*big.Int, error) {
	return d.bigIntWithBudget(z, Budget{}, "BigInt")
}

// BigInt converts an integral Decimal to *big.Int under c's Budget
// (MaxInputDigits, MaxDigits, MaxAllocBytes, MaxWork). When z is nonnil, its
// value is replaced on success; on error z is unchanged.
func (c Context) BigInt(d Decimal, z *big.Int) (*big.Int, error) {
	return d.bigIntWithBudget(z, c.Budget(), "Context.BigInt")
}

func bigIntEgressWork(input, output uint64) (uint64, bool) {
	a, b := 1+(input-1)/9, 1+(output-1)/9
	total, ok := arithmeticAdd(a, b)
	if !ok {
		return 0, false
	}
	square, ok := arithmeticMul(total, total)
	if !ok {
		return 0, false
	}
	return arithmeticAdd(square, total)
}

// bigIntEgressWords plans both heap objects before either is allocated. It
// cannot promise that addressable memory is available.
func bigIntEgressWords(digits uint64) (int, bool) {
	count, ok := bigIntEgressWordsForTarget(digits, bigIntIngressRuntimeTarget())
	return int(count), ok // count <= the running target's MaxInt
}

// bigIntEgressWordsForTarget is the physical admission path shared by live
// calls and synthetic boundary probes; it returns the planned word count.
func bigIntEgressWordsForTarget(digits uint64, target bigIntTarget) (uint64, bool) {
	if digits == 0 || target.wordBits != 32 && target.wordBits != 64 || target.maxInt == 0 {
		return 0, false
	}
	q, r := digits/100000, digits%100000
	whole, ok := arithmeticMul(q, 332193)
	if !ok {
		return 0, false
	}
	partial := (r*332193 + 99999) / 100000
	bitBound, ok := arithmeticAdd(whole, partial)
	if !ok || bitBound == 0 {
		return 0, false
	}
	count := 1 + (bitBound-1)/target.wordBits
	wordBytes := target.wordBits / 8 // Go 1.27.1 big.Word is uint.
	bytes, ok := arithmeticMul(count, wordBytes)
	if !ok || count > target.maxInt || bytes > target.maxInt {
		return 0, false
	}
	roundedBytes, ok := bigIntRoundObject(bytes)
	if !ok {
		return 0, false
	}
	roundedObject, ok := bigIntRoundObject(bigIntObjectBytes)
	if !ok {
		return 0, false
	}
	total, ok := arithmeticAdd(roundedBytes, roundedObject)
	if !ok || roundedBytes > target.maxObjectBytes || roundedObject > target.maxObjectBytes || total > target.maxAddressBytes {
		return 0, false
	}
	return count, true
}

// bigIntEgressAdmitted reports whether budget admits the general BigInt
// conversion of an integral value with a digits-digit coefficient and a
// resultDigits-digit integer: its input-digit, result-digit and work caps,
// which read nothing else.
func bigIntEgressAdmitted(digits, resultDigits uint64, budget *Budget) bool {
	if budget.MaxInputDigits != 0 && digits > budget.MaxInputDigits || budget.MaxDigits != 0 && resultDigits > budget.MaxDigits {
		return false
	}
	if budget.MaxWork == 0 {
		return true
	}
	work, ok := bigIntEgressWork(digits, resultDigits)
	return ok && work <= budget.MaxWork
}

// bigIntInline is the BigInt of a nonzero inline coefficient whose integer
// stays below 2^128: the scaled or exactly divided words are stored
// directly. ok is false, with z untouched, for every refusal and every
// other shape; the general path owns those. It charges nothing: the caller
// admits a budget.
func (d Decimal) bigIntInline(z *big.Int) (*big.Int, bool) {
	w := d.words
	if e := d.exponent(); e > 0 {
		var ok bool
		if w, ok = inlineScale(w, uint64(e)); !ok {
			return nil, false
		}
	} else if e < 0 {
		if e < -19 {
			return nil, false
		}
		var r uint64
		w, r = divPow10Wide(w, int(-e))
		if r != 0 || w.lo|w.hi == 0 {
			return nil, false // fractional: the general path refuses
		}
	}
	// The general path's word count, so both paths size z alike.
	// Every w < 2^128 has at most 39 digits (at most 2 words on 64-bit,
	// 4 on 32-bit), which every Go target admits.
	var wordCount, needed int
	if bits.UintSize == 64 && w.hi == 0 && w.lo < 10_000_000_000_000_000_000 {
		wordCount, needed = 1, 1
	} else {
		digits := inlineDigits(w)
		bitBound := (digits*332193 + 99999) / 100000
		wordCount = int(1 + (bitBound-1)/bits.UintSize)
		needed = (bits.Len64(w.lo) + bits.UintSize - 1) / bits.UintSize
		if w.hi != 0 {
			needed = 64/bits.UintSize + (bits.Len64(w.hi)+bits.UintSize-1)/bits.UintSize
		}
		if wordCount < needed {
			return nil, false
		}
	}
	var words []big.Word
	if z != nil {
		if b := z.Bits(); cap(b) >= wordCount {
			words = b[:wordCount]
			clear(words)
		}
	}
	if words == nil {
		words = make([]big.Word, wordCount)
	}
	if bits.UintSize == 64 {
		words[0] = big.Word(w.lo)
		if w.hi != 0 {
			words[1] = big.Word(w.hi)
		}
	} else {
		for i := range needed {
			if i < 2 {
				words[i] = big.Word(uint32(w.lo >> (32 * uint(i))))
			} else {
				words[i] = big.Word(uint32(w.hi >> (32 * uint(i-2))))
			}
		}
	}
	if z == nil {
		z = new(big.Int)
	}
	z.SetBits(words[:needed])
	if d.negative() {
		z.Neg(z)
	}
	return z, true
}

func (d Decimal) bigIntWithBudget(z *big.Int, budget Budget, op string) (*big.Int, error) {
	if d.isZero() {
		if z == nil {
			return new(big.Int), nil
		}
		return z.SetInt64(0), nil
	}
	if d.slow == nil && budget.MaxAllocBytes == 0 && (budget.MaxWork == 0 || budget.MaxWork >= 1) {
		if budget.MaxInputDigits|budget.MaxDigits != 0 {
			digits := inlineDigits(d.words)
			if budget.MaxInputDigits != 0 && digits > budget.MaxInputDigits {
				return nil, budgetError(op, AxisInputDigits, budget.MaxInputDigits)
			}
			resultDigits := digits
			if e := int64(d.exponent()); e >= 0 {
				resultDigits += uint64(e)
			} else if drop := uint64(-e); drop < digits {
				resultDigits -= drop
			} else {
				return nil, newError(op, ErrNonIntegral)
			}
			if budget.MaxDigits != 0 && resultDigits > budget.MaxDigits {
				if d.exponent() >= 0 {
					return nil, budgetError(op, AxisDigits, budget.MaxDigits)
				}
				return d.bigIntGeneral(z, budget, op)
			}
		}
		if out, ok := d.bigIntInline(z); ok {
			return out, nil
		}
	}
	return d.bigIntGeneral(z, budget, op)
}

// bigIntGeneral is the general BigInt conversion of a nonzero value: it
// owns every budget charge and refusal.
func (d Decimal) bigIntGeneral(z *big.Int, budget Budget, op string) (*big.Int, error) {
	refuse := func(code ErrorCode) (*big.Int, error) {
		return nil, newError(op, code)
	}
	v := coefficientViewOf(d)
	digits, ok := arithmeticDigits(&v)
	if !ok {
		return refuse(ErrInsufficientStorage)
	}
	if budget.MaxInputDigits != 0 && digits > budget.MaxInputDigits {
		return nil, budgetError(op, AxisInputDigits, budget.MaxInputDigits)
	}
	var drop, extra, resultDigits uint64
	if d.exponent() < 0 {
		drop = uint64(-int64(d.exponent()))
		if drop >= digits {
			return refuse(ErrNonIntegral)
		}
		resultDigits = digits - drop
		if budget.MaxWork != 0 {
			work, valid := bigIntEgressWork(digits, resultDigits)
			if !valid || work > budget.MaxWork {
				return nil, budgetError(op, AxisWork, budget.MaxWork)
			}
		}
		if !integerLowDigitsZero(&v, drop) {
			return refuse(ErrNonIntegral)
		}
	} else {
		extra = uint64(d.exponent())
		resultDigits, ok = arithmeticAdd(digits, extra)
		if !ok {
			return refuse(ErrInsufficientStorage)
		}
	}
	if budget.MaxDigits != 0 && resultDigits > budget.MaxDigits {
		return nil, budgetError(op, AxisDigits, budget.MaxDigits)
	}
	if d.exponent() >= 0 && budget.MaxWork != 0 {
		work, valid := bigIntEgressWork(digits, resultDigits)
		if !valid || work > budget.MaxWork {
			return nil, budgetError(op, AxisWork, budget.MaxWork)
		}
	}
	wordCount, ok := bigIntEgressWords(resultDigits)
	if !ok {
		return refuse(ErrInsufficientStorage)
	}
	// Reuse z's words when they fit: every refusal below is an internal
	// invariant (the envelope bounds the words and the low digits were
	// checked zero), so admitted calls do not leave z modified on failure.
	var words []big.Word
	if z != nil {
		if b := z.Bits(); cap(b) >= wordCount {
			words = b[:wordCount]
			clear(words)
		}
	}
	if words == nil {
		words = make([]big.Word, wordCount)
	}
	used := 0
	appendGroup := func(factor, digit uint) bool {
		carry := digit
		for i := range used {
			hi, lo := bits.Mul(uint(words[i]), factor)
			sum, overflow := bits.Add(lo, carry, 0)
			words[i] = big.Word(sum)
			carry = hi + overflow
		}
		if carry != 0 {
			if used == len(words) {
				return false
			}
			words[used] = big.Word(carry)
			used++
		}
		return true
	}
	appendLimb18 := func(limb uint64) bool {
		if bits.UintSize == 64 {
			base64 := uint64(decimalLimbBase)
			return appendGroup(uint(base64), uint(limb))
		}
		const halfBase = 1_000_000_000
		hi, lo := limb/halfBase, limb%halfBase
		if used != 0 || hi != 0 {
			if !appendGroup(halfBase, uint(hi)) {
				return false
			}
		}
		return appendGroup(halfBase, uint(lo))
	}
	if drop == 0 {
		if v.count > 32 {
			n64 := limbs.LimbsToWords64Len(v.count)
			var wStack [512]uint64
			var wBuf []uint64
			if n64 <= len(wStack) {
				wBuf = wStack[:n64]
			} else {
				wBuf = make([]uint64, n64)
			}
			w64 := limbs.ToWords64(wBuf, v.limbs())
			if bits.UintSize == 64 {
				if len(w64) > len(words) {
					return refuse(ErrInsufficientStorage)
				}
				for i, w := range w64 {
					words[i] = big.Word(w)
				}
				used = len(w64)
			} else {
				for _, w := range w64 {
					if used >= len(words) {
						return refuse(ErrInsufficientStorage)
					}
					words[used] = big.Word(uint32(w))
					used++
					if hi := uint32(w >> 32); hi != 0 || used < len(words) {
						if used >= len(words) {
							return refuse(ErrInsufficientStorage)
						}
						words[used] = big.Word(hi)
						used++
					}
				}
				for used > 0 && words[used-1] == 0 {
					used--
				}
			}
		} else {
			for i := v.count - 1; i >= 0; i-- {
				if !appendLimb18(v.limb(i)) {
					return refuse(ErrInsufficientStorage)
				}
			}
		}
		if bits.UintSize == 64 {
			base64 := uint64(decimalLimbBase)
			baseFactor := uint(base64)
			for range extra / decimalLimbDigits {
				if !appendGroup(baseFactor, 0) {
					return refuse(ErrInsufficientStorage)
				}
			}
			if rem := extra % decimalLimbDigits; rem != 0 && !appendGroup(uint(pow10Words[rem]), 0) {
				return refuse(ErrInsufficientStorage)
			}
		} else {
			const halfBase = 1_000_000_000
			for range extra / 9 {
				if !appendGroup(halfBase, 0) {
					return refuse(ErrInsufficientStorage)
				}
			}
			if rem := extra % 9; rem != 0 && !appendGroup(uint(pow10Words[rem]), 0) {
				return refuse(ErrInsufficientStorage)
			}
		}
	} else {
		whole, rem := drop/decimalLimbDigits, drop%decimalLimbDigits
		var remainder uint64
		for i := v.count - 1; i >= int(whole); i-- {
			limb := v.limb(i)
			var quotient uint64
			if rem == 0 {
				quotient = limb
			} else {
				q, r := divPow10Word(limb, int(rem))
				quotient = remainder*pow10Words[decimalLimbDigits-rem] + q
				remainder = r
			}
			if !appendLimb18(quotient) {
				return refuse(ErrInsufficientStorage)
			}
		}
		if remainder != 0 {
			return refuse(ErrNonIntegral)
		}
	}
	if z == nil {
		z = new(big.Int)
	}
	z.SetBits(words[:used])
	if d.negative() {
		z.Neg(z)
	}
	return z, nil
}
