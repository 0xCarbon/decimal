// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/limbs"
)

// Parse accepts one liberal decimal grammar with no caller-imposed budget.
// Checked resource refusals and invalid literals return a typed Error.
// A string or a []byte is parsed in place, without a copy. Parse is generic:
// as an untyped function value write Parse[string] (or Parse[[]byte]).
func Parse[T Literal](s T) (Decimal, error) {
	return parseWithBudget(s, textLimits{}, "Parse")
}

// MustParse is for trusted literals. It panics with the Error returned
// by Parse, including checked resource refusal for a valid literal.
func MustParse[T Literal](s T) Decimal {
	d, err := Parse(s)
	if err != nil {
		panic(err)
	}
	return d
}

// parseWithBudget is the one decimal parser. Byte input is copied only into
// an *Error; a successful parse retains nothing from s. A short literal
// within both budgets returns from parseInline's single pass;
// everything else, including every refusal, is parseGeneral's.
func parseWithBudget[T Literal](s T, budget textLimits, op string) (Decimal, error) {
	if len(s) <= inlineParseMax && (budget.MaxInputBytes == 0 || uint64(len(s)) <= budget.MaxInputBytes) {
		if c, exponent, negative, ok := parseInline(s); ok &&
			(budget.MaxDigits == 0 || uint64(wordDigits(c)) <= budget.MaxDigits) {
			return inlineDecimal(uint128{lo: c}, exponent, negative), nil
		}
	}
	return parseGeneral(s, budget, op)
}

// parseGeneral owns the parse semantics: the input-byte budget, the
// grammar (scanDecimal), the exponent range, the coefficient-digit budget
// and storage in either band.
func parseGeneral[T Literal](s T, budget textLimits, op string) (Decimal, error) {
	fail := func(code ErrorCode, condition Conditions) (Decimal, error) {
		return Decimal{}, parseFailure(s, op, code, condition)
	}
	if budget.MaxInputBytes != 0 && uint64(len(s)) > budget.MaxInputBytes {
		return Decimal{}, parseBudgetError(s, op, AxisInputBytes, budget.MaxInputBytes)
	}
	parts, result := scanDecimal(s)
	switch result {
	case scanSyntax:
		return fail(ErrConversionSyntax, ConversionSyntax)
	case scanRange:
		return fail(ErrExponentRange, 0)
	}

	// Leading zeros take scan work but no coefficient storage; written
	// trailing zeros count as significant digits.
	integral, fraction := parts.integral, parts.fraction
	if len(integral) > 0 && integral[0] == '0' {
		integral = integral[zeroSpan(integral):]
	}
	if len(integral) == 0 && len(fraction) > 0 && fraction[0] == '0' {
		fraction = fraction[zeroSpan(fraction):]
	}
	significant := max(len(integral)+len(fraction), 1)
	if budget.MaxDigits != 0 && uint64(significant) > budget.MaxDigits {
		return Decimal{}, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
	}
	limbCount := int(digitLimbs(uint64(significant)))
	if uint64(limbCount) > maxPhysicalLimbs {
		return fail(ErrInsufficientStorage, InsufficientStorage)
	}
	exponent := int32(parts.exponent)
	if len(integral) == 0 && len(fraction) == 0 {
		return zeroDecimal(exponent), nil // zero keeps its requested exponent, without a sign
	}
	// At most 39 digits can fit below 2^128; the inline accumulation reports
	// overflow for the 39-digit values at or above it.
	if significant <= 39 {
		if lo, hi, ok := accumulateWords(0, 0, integral); ok {
			if lo, hi, ok = accumulateWords(lo, hi, fraction); ok {
				return inlineDecimal(uint128{lo, hi}, exponent, parts.negative), nil
			}
		}
	}
	if err := publishAllocCheck(limits{MaxAllocBytes: budget.MaxAllocBytes}, uint64(significant), uint64(limbCount), op); err != nil {
		return Decimal{}, err
	}
	return makeSlowDecimal(coefficientLimbs(parts, limbCount), exponent, parts.negative), nil
}

// inlineParseMax bounds the literals parseInline tries. A longer literal
// either has more than 19 significant digits or pads them with zeros or
// exponent digits; it defers after one comparison, so long inputs pay
// nothing for the fast path.
const inlineParseMax = 30

// parseInline is parseWithBudget's single-pass fast path: one
// left-to-right pass over at most inlineParseMax bytes of
// [+-]?D*(.D*)?([eE][+-]?D{1,9})? with at least one coefficient digit and
// at most 19 significant digits, which fit one word. It returns the
// coefficient, the effective exponent (|lexical| < 10^9 and fewer than 30
// fraction digits keep it inside int32) and the written sign; the
// significant-digit count is wordDigits(c), computed only when a caller
// needs it. ok=false only means defer: the general path owns every error
// and every literal outside these bounds.
func parseInline[T Literal](s T) (c uint64, exponent int32, negative, ok bool) {
	if len(s) == 0 || len(s) > inlineParseMax {
		return 0, 0, false, false
	}
	i := 0
	if s[0] == '-' || s[0] == '+' {
		negative = s[0] == '-'
		i = 1
	}
	// Leading zeros add nothing to c, so c wraps only past 19 significant
	// digits, and such a literal defers below.
	start := i
	for ; len(s)-i >= 8; i += 8 {
		x := load64(s[i : i+8])
		if !eightDigitsIn(x) {
			break
		}
		c = c*100_000_000 + uint64(eightDigits(x))
	}
	for ; i < len(s) && s[i]-'0' <= 9; i++ {
		c = c*10 + uint64(s[i]-'0')
	}
	integral := i - start
	digits, fraction := integral, 0
	if i < len(s) && s[i] == '.' {
		i++
		for ; len(s)-i >= 8; i += 8 {
			x := load64(s[i : i+8])
			if !eightDigitsIn(x) {
				break
			}
			c = c*100_000_000 + uint64(eightDigits(x))
		}
		for ; i < len(s) && s[i]-'0' <= 9; i++ {
			c = c*10 + uint64(s[i]-'0')
		}
		fraction = i - start - integral - 1
		digits += fraction
	}
	if digits == 0 {
		return 0, 0, false, false
	}
	if digits > 19 {
		// Only leading zeros can keep the significant digits within 19.
		lead := zeroSpan(s[start : start+integral])
		if lead == integral && fraction != 0 {
			lead += zeroSpan(s[i-fraction : i])
		}
		if digits-lead > 19 {
			return 0, 0, false, false
		}
	}
	if i < len(s) {
		if s[i]|0x20 != 'e' { // only 'e' and 'E' map to 'e'
			return 0, 0, false, false
		}
		i++
		negativeExp := false
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			negativeExp = s[i] == '-'
			i++
		}
		if n := len(s) - i; n == 0 || n > 9 {
			return 0, 0, false, false
		}
		for ; i < len(s); i++ {
			d := s[i] - '0'
			if d > 9 {
				return 0, 0, false, false
			}
			exponent = exponent*10 + int32(d)
		}
		if negativeExp {
			exponent = -exponent
		}
	}
	return c, exponent - int32(fraction), negative, true
}

// eightDigitsIn reports whether the little-endian word x holds eight ASCII
// digits, by swarDigitSpan's SWAR classification.
func eightDigitsIn(x uint64) bool {
	const high = 0x8080808080808080
	low := x &^ high
	return (^((low|high)-0x3030303030303030)|(low+0x4646464646464646)|x)&high == 0
}

// accumulateWords returns (hi:lo)*10^len(digits) + digits when the result
// stays below 2^128. Digits are consumed in 19-digit chunks that fit one
// word, eight at a time by SWAR (eightDigits). The words stay scalars so
// both remain in registers across the loop.
func accumulateWords[T Literal](lo, hi uint64, digits T) (uint64, uint64, bool) {
	for len(digits) != 0 {
		k := min(len(digits), 19)
		var chunk uint64
		i := 0
		for ; k-i >= 8; i += 8 {
			chunk = chunk*100_000_000 + uint64(eightDigits(load64(digits[i:i+8])))
		}
		for ; i < k; i++ {
			chunk = chunk*10 + uint64(digits[i]-'0')
		}
		digits = digits[k:]
		if lo|hi == 0 {
			lo = chunk
			continue
		}
		carry, low := bits.Mul64(lo, pow10Words[k])
		overflow, high := bits.Mul64(hi, pow10Words[k])
		low, c := bits.Add64(low, chunk, 0)
		high, c = bits.Add64(high, carry, c)
		if overflow != 0 || c != 0 {
			return lo, hi, false
		}
		lo, hi = low, high
	}
	return lo, hi, true
}

// coefficientLimbs forms a fresh immutable little-endian base-10^18 slice.
// It reads the two scanner spans directly, with no joined coefficient copy,
// converting each 18-digit group with two SWAR nine-digit steps.
func coefficientLimbs[T Literal](parts decimalParts[T], count int) []uint64 {
	out := make([]uint64, count)
	fillCoefficientLimbs(out, parts)
	return out
}

// fillCoefficientLimbs writes the spans' digits into out, which holds
// exactly their base-10^18 limb count.
func fillCoefficientLimbs[T Literal](out []uint64, parts decimalParts[T]) {
	integral, fraction := parts.integral, parts.fraction
	i, end := 0, len(fraction)
	for ; i+2 <= len(out) && end >= 36; i += 2 {
		end -= 36
		s := fraction[end : end+36]
		_ = s[35]
		o := out[i : i+2]
		_ = o[1]
		o[0] = uint64(nineDigits(s[18], load64(s[19:27])))*1_000_000_000 + uint64(nineDigits(s[27], load64(s[28:36])))
		o[1] = uint64(nineDigits(s[0], load64(s[1:9])))*1_000_000_000 + uint64(nineDigits(s[9], load64(s[10:18])))
	}
	for ; i < len(out) && end >= 18; i++ {
		end -= 18
		s := fraction[end : end+18]
		_ = s[17]
		out[i] = uint64(nineDigits(s[0], load64(s[1:9])))*1_000_000_000 + uint64(nineDigits(s[9], load64(s[10:18])))
	}
	if i == len(out) {
		return
	}
	if end != 0 { // the group straddles the decimal point
		start := max(len(integral)-(18-end), 0)
		out[i] = digitGroup18(integral[start:])*pow10Words[end] + digitGroup18(fraction[:end])
		i++
		end = start
	} else {
		end = len(integral)
	}
	for ; i+2 <= len(out) && end >= 36; i += 2 {
		end -= 36
		s := integral[end : end+36]
		_ = s[35]
		o := out[i : i+2]
		_ = o[1]
		o[0] = uint64(nineDigits(s[18], load64(s[19:27])))*1_000_000_000 + uint64(nineDigits(s[27], load64(s[28:36])))
		o[1] = uint64(nineDigits(s[0], load64(s[1:9])))*1_000_000_000 + uint64(nineDigits(s[9], load64(s[10:18])))
	}
	for ; i < len(out) && end >= 18; i++ {
		end -= 18
		s := integral[end : end+18]
		_ = s[17]
		out[i] = uint64(nineDigits(s[0], load64(s[1:9])))*1_000_000_000 + uint64(nineDigits(s[9], load64(s[10:18])))
	}
	if i < len(out) {
		out[i] = digitGroup18(integral[:end])
	}
}

// nineDigits converts nine validated ASCII digits: the leading digit lead
// times 10^8 plus the eight that follow it, loaded into x, by one SWAR
// step. It is not generic, so it inlines into each group loop.
func nineDigits(lead byte, x uint64) uint32 {
	return uint32(lead-'0')*100_000_000 + eightDigits(x)
}

// digitGroup18 converts at most eighteen validated ASCII digits.
func digitGroup18[T Literal](s T) uint64 {
	var v uint64
	if len(s) >= 16 {
		for i := range len(s) - 16 {
			v = v*10 + uint64(s[i]-'0')
		}
		hi := uint64(eightDigits(load64(s[len(s)-16 : len(s)-8])))
		lo := uint64(eightDigits(load64(s[len(s)-8:])))
		return (v*100_000_000+hi)*100_000_000 + lo
	}
	if len(s) >= 8 {
		for i := range len(s) - 8 {
			v = v*10 + uint64(s[i]-'0')
		}
		return v*100_000_000 + uint64(eightDigits(load64(s[len(s)-8:])))
	}
	for i := range len(s) {
		v = v*10 + uint64(s[i]-'0')
	}
	return v
}

// eightDigits converts eight ASCII digits, most significant byte first in
// memory (little-endian word), by pairwise SWAR multiply-adds.
func eightDigits(x uint64) uint32 {
	x -= 0x3030303030303030
	x = x*10 + x>>8 // adjacent digit pairs in the low byte of each 16 bits
	x = ((x&0x000000FF000000FF)*(100+(1_000_000<<32)) + (x>>16&0x000000FF000000FF)*(1+(10_000<<32))) >> 32
	return uint32(x)
}

// ParseToExponent rounds the literal's exact value once to the given
// exponent under mode, the shape of SQL CAST(text AS DECIMAL(p,s)).
// Whenever Parse succeeds it equals Parse followed by Quantize in value,
// cohort, Conditions and error identity; it also rounds literals whose
// effective exponent lies below int32 (1e-99999999999 at −2 is 0.00). A
// nonzero literal whose effective exponent exceeds int32 returns
// ErrExponentRange. Work is O(len(s) + result digits) and only the result's
// digits are stored, so a long literal rounded to a short result allocates
// nothing when the result is inline. Untrusted text should use
// ParseToExponentWithBudget: a far target pads up to 2^32 zeros.
// ParseToExponent parses s and rounds its exact value once to exponent using
// ctx's rounding mode, traps, and budget (MaxInputBytes, MaxDigits,
// MaxAllocBytes).
func ParseToExponent[T Literal](ctx Context, s T, exponent int32) (Decimal, Conditions, error) {
	result, events, err := parseToExponent(s, exponent, ctx.rounding, ctx.textLimits(), "ParseToExponent")
	if err != nil {
		return Decimal{}, 0, err
	}
	return contextOutcome(result, events, ctx.traps, "ParseToExponent")
}

// ParseContext rounds the literal's exact value once to ctx's precision with
// its guards, traps, and budget (GDA to-number in a non-clamping context): a
// value that fits the precision keeps its written exponent unless guards raise
// it to Etiny, precision 0 converts exactly, and guards resolve out-of-range
// exponents by Subnormal, Underflow or Overflow. A zero keeps its written
// exponent unclamped. Work is O(len(s)) plus the result's digits.
func ParseContext[T Literal](ctx Context, s T) (Decimal, Conditions, error) {
	return parseWithContext(s, ctx, ctx.textLimits(), "ParseContext")
}

// parsedDigits is a scanned literal as a rounding source: its significant
// digits (leading zeros stripped, trailing zeros kept) as two input spans,
// their count D, and the saturated effective exponent E.
type parsedDigits[T Literal] struct {
	parts  decimalParts[T]
	digits uint64
}

// scanRoundingSource applies the input-byte budget, then the grammar; an
// effective exponent outside int32 is kept (saturated) for the caller.
func scanRoundingSource[T Literal](s T, budget textLimits, op string) (parsedDigits[T], error) {
	if budget.MaxInputBytes != 0 && uint64(len(s)) > budget.MaxInputBytes {
		return parsedDigits[T]{}, parseBudgetError(s, op, AxisInputBytes, budget.MaxInputBytes)
	}
	if uint64(len(s)) >= 1<<58 {
		return parsedDigits[T]{}, parseFailure(s, op, ErrInsufficientStorage, InsufficientStorage)
	}
	parts, result := scanDecimal(s)
	if result == scanSyntax {
		return parsedDigits[T]{}, parseFailure(s, op, ErrConversionSyntax, ConversionSyntax)
	}
	parts.integral = parts.integral[zeroSpan(parts.integral):]
	if len(parts.integral) == 0 {
		parts.fraction = parts.fraction[zeroSpan(parts.fraction):]
	}
	return parsedDigits[T]{parts: parts, digits: uint64(len(parts.integral) + len(parts.fraction))}, nil
}

// parseFailure builds the text family's error with a DoS-safe bounded Input
// snippet (at most maxErrorInputBytes bytes copied, never copying multi-MB
// malformed inputs). A resource refusal of byte input leaves Input empty.
func parseFailure[T Literal](s T, op string, code ErrorCode, condition Conditions) error {
	if _, text := any(s).(string); !text && code == ErrInsufficientStorage {
		return newError(op, code)
	}
	return &Error{Op: op, Input: truncateInput(s), Code: code, Condition: condition}
}

// parseBudgetError builds a budget refusal error for the text family,
// populating Resource and Limit while keeping Input DoS-safe.
func parseBudgetError[T Literal](s T, op string, axis BudgetAxis, limit uint64) error {
	err := budgetError(op, axis, limit)
	if _, text := any(s).(string); text {
		err.Input = truncateInput(s)
	}
	return err
}

// digit returns significant digit i (0 is the most significant).
func (p *parsedDigits[T]) digit(i uint64) uint32 {
	if n := uint64(len(p.parts.integral)); i < n {
		return uint32(p.parts.integral[i] - '0')
	} else {
		return uint32(p.parts.fraction[i-n] - '0')
	}
}

// nonzeroFrom reports whether any significant digit at index i or later is
// nonzero, scanning the rest of both spans without allocating.
func (p *parsedDigits[T]) nonzeroFrom(i uint64) bool {
	if i >= p.digits {
		return false
	}
	n := uint64(len(p.parts.integral))
	if i < n {
		rest := p.parts.integral[i:]
		if zeroSpan(rest) < len(rest) {
			return true
		}
		i = n
	}
	rest := p.parts.fraction[i-n:]
	return zeroSpan(rest) < len(rest)
}

// prefix fills r with the leading k significant digits (1 ≤ k ≤ D); r
// holds exactly their limb count.
func (p *parsedDigits[T]) prefix(r []uint64, k uint64) {
	view := p.parts
	if n := uint64(len(view.integral)); k <= n {
		view.integral, view.fraction = view.integral[:k], view.fraction[:0]
	} else {
		view.fraction = view.fraction[:k-n]
	}
	fillCoefficientLimbs(r, view)
}

// class is the half class of the digits from index k on, which a rounding
// at digit k discards: the guard digit k against 5 and the sticky rest.
func (p *parsedDigits[T]) class(k uint64) divHalf {
	if k >= p.digits {
		return divExactClass
	}
	guard, sticky := p.digit(k), p.nonzeroFrom(k+1)
	switch {
	case guard == 0 && !sticky:
		return divExactClass
	case guard < 5:
		return divBelow
	case guard == 5 && !sticky:
		return divHalfClass
	default:
		return divAbove
	}
}

// retainedScratch returns scratch for the retained leading digits plus the
// finisher's carry limb: the 48-limb stack buffer when it fits, otherwise
// an admitted heap buffer.
func retainedScratch(stack *[divStackLimbs]uint64, digits uint64) ([]uint64, bool) {
	count := uint64(0)
	if digits > 0 {
		count = digitLimbs(digits)
	}
	if count+1 <= divStackLimbs {
		return stack[:count], true
	}
	if !divAdmitted(count+1, digits) {
		return nil, false
	}
	return make([]uint64, count, count+1), true
}

// retainedDigits builds R and its class for a rounding that discards the
// last drop significant digits (drop ≥ 0) or appends pad zeros (pad > 0).
func (p *parsedDigits[T]) retainedDigits(stack *[divStackLimbs]uint64, drop, pad uint64, budget textLimits) ([]uint64, divHalf, bool) {
	var keep uint64
	if drop < p.digits {
		keep = p.digits - drop
	}
	total, ok := arithmeticAdd(keep, pad)
	if !ok || !admitted(budget.MaxDigits, total, true) {
		return nil, 0, false
	}
	r, ok := retainedScratch(stack, total)
	if !ok {
		return nil, 0, false
	}
	class := divBelow
	switch {
	case keep == 0 && drop == p.digits:
		class = p.class(0)
		if class == divExactClass { // unreachable for a nonzero literal
			class = divBelow
		}
	case keep == 0:
	default:
		lowCount := digitLimbs(keep)
		p.prefix(r[:lowCount], keep)
		class = p.class(keep)
		if pad > 0 {
			r = shiftLimbsLeft(r, int(lowCount), pad)
		}
	}
	return r, class, true
}

// shiftLimbsLeft multiplies the value in r's first n limbs by 10^pad in
// place; r holds exactly the padded limb count and the carry fits.
func shiftLimbsLeft(r []uint64, n int, pad uint64) []uint64 {
	part := int(pad % decimalLimbDigits)
	if part != 0 {
		var carry uint64
		factor := pow10Words[part]
		for i := range n {
			pHi, pLo := bits.Mul64(r[i], factor)
			var c uint64
			pLo, c = bits.Add64(pLo, carry, 0)
			pHi += c
			carry, r[i] = limbs.DivBase128(pHi, pLo)
		}
		if carry != 0 {
			r[n] = carry
			n++
		}
	}
	whole := int(pad / decimalLimbDigits)
	copy(r[whole:whole+n], r[:n])
	clear(r[:whole])
	return trimLimbs(r[:whole+n])
}

func parseToExponent[T Literal](s T, target int32, mode RoundingMode, budget textLimits, op string) (Decimal, Conditions, error) {
	if mode > Exact {
		return quantizeInvalidMode(op)
	}
	// A short literal without a digit cap is Parse's single pass followed by
	// the inline Quantize kernel, the documented equivalence; every refusal
	// and every wider shape stays with the rounding source below.
	// A digit cap of at least 39 admits every inline result: the retained
	// digits and the rounded coefficient both stay below 2^128.
	if len(s) <= parseRoundInlineMax && (budget.MaxInputBytes == 0 || uint64(len(s)) <= budget.MaxInputBytes) {
		if len(s) <= inlineParseMax {
			if c, exponent, negative, ok := parseInline(s); ok {
				if c == 0 {
					if budget.MaxDigits != 0 && 1 > budget.MaxDigits {
						return Decimal{}, 0, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
					}
					return zeroDecimal(target), 0, nil
				}
				if result, events, refused, ok := inlineQuantize(inlineDecimal(uint128{lo: c}, exponent, negative), target, mode); ok && !refused {
					if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
						return Decimal{}, 0, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
					}
					return result, events, nil
				}
			}
		}
		// Up to 38 bytes the exact value is inline in two words.
		if exact, ok := parseExactWords(s); ok {
			if exact.isZero() {
				if budget.MaxDigits != 0 && 1 > budget.MaxDigits {
					return Decimal{}, 0, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
				}
				return zeroDecimal(target), 0, nil
			}
			if result, events, refused, ok := inlineQuantize(exact, target, mode); ok && !refused {
				if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
					return Decimal{}, 0, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
				}
				return result, events, nil
			}
		}
	}
	return parseToExponentSource(s, target, mode, budget, op)
}

// parseToExponentSource is parseToExponent over the rounding source: it
// owns every budget refusal and every shape.
func parseToExponentSource[T Literal](s T, target int32, mode RoundingMode, budget textLimits, op string) (Decimal, Conditions, error) {
	src, err := scanRoundingSource(s, budget, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	if src.digits == 0 {
		return zeroDecimal(target), 0, nil
	}
	e := src.parts.exponent
	if e > math.MaxInt32 {
		return Decimal{}, 0, parseFailure(s, op, ErrExponentRange, 0)
	}
	t := int64(target)
	var drop, pad uint64
	if t >= e {
		drop = uint64(t - e)
	} else {
		pad = uint64(e - t)
	}
	var stack [divStackLimbs]uint64
	r, class, ok := src.retainedDigits(&stack, drop, pad, budget)
	if !ok {
		if budget.MaxDigits != 0 {
			return Decimal{}, 0, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
		}
		return Decimal{}, 0, parseFailure(s, op, ErrInsufficientStorage, InsufficientStorage)
	}
	return parseOutcome(s, op)(finishToExponent(r, class, t, e, src.parts.negative, mode, 0, limits{MaxDigits: budget.MaxDigits, MaxAllocBytes: budget.MaxAllocBytes}, op))
}

func parseWithContext[T Literal](s T, ctx Context, budget textLimits, op string) (Decimal, Conditions, error) {
	if ctx.precision == 0 {
		// Precision 0 is exact Parse in one pass, with Parse's byte, digit,
		// grammar and range refusals: parseWithBudget's
		// body, inlined here to keep the call depth of a direct Parse.
		if len(s) <= inlineParseMax && (budget.MaxInputBytes == 0 || uint64(len(s)) <= budget.MaxInputBytes) {
			if c, exponent, negative, ok := parseInline(s); ok &&
				(budget.MaxDigits == 0 || uint64(wordDigits(c)) <= budget.MaxDigits) {
				return inlineDecimal(uint128{lo: c}, exponent, negative), 0, nil
			}
		}
		d, err := parseGeneral(s, budget, op)
		return d, 0, err
	}
	// A short literal that already fits the precision, the digit cap and the
	// guards' normal range is published as written with no Conditions: the
	// finisher has nothing to round, raise or flag. Zero keeps its exponent.
	if len(s) <= inlineParseMax && (budget.MaxInputBytes == 0 || uint64(len(s)) <= budget.MaxInputBytes) {
		if c, exponent, negative, ok := parseInline(s); ok {
			significant := wordDigits(c)
			if budget.MaxDigits == 0 || uint64(significant) <= budget.MaxDigits {
				adjusted := int64(exponent) + int64(significant) - 1
				if c == 0 || uint64(significant) <= uint64(ctx.precision) &&
					(!ctx.guarded() || adjusted >= int64(ctx.emin) && adjusted <= int64(ctx.emax)) {
					return inlineDecimal(uint128{lo: c}, exponent, negative), 0, nil
				}
			}
		}
	}
	// A literal of at most 38 bytes has an inline exact value: parse it
	// exactly and round the words once, as context arithmetic rounds an
	// exact inline result. A refusal of the exact parse, a zero and every
	// guard, Exact or range case defer to the rounding source, and so does
	// a budget that source refuses.
	if len(s) <= parseRoundInlineMax && (budget.MaxInputBytes == 0 || uint64(len(s)) <= budget.MaxInputBytes) {
		if exact, ok := parseExactWords(s); ok && !exact.isZero() {
			n := inlineDigits(exact.words)
			if budget.MaxDigits == 0 || min(n, uint64(ctx.precision)) <= budget.MaxDigits {
				if n <= uint64(ctx.precision) {
					if !ctx.guarded() || (int64(exact.exponent())+int64(n)-1 >= int64(ctx.emin) && int64(exact.exponent())+int64(n)-1 <= int64(ctx.emax)) {
						return exact, 0, nil
					}
				} else if rounded, events, ok := contextRoundInlineDigits(exact, n, ctx); ok {
					return contextOutcome(rounded, events, ctx.traps, op)
				}
			}
		}
	}
	return parseRounded(s, ctx, budget, op)
}

// parseRoundInlineMax bounds the literals whose exact value parseWithContext
// rounds in words: 38 bytes hold at most 38 digits, below 2^128.
const parseRoundInlineMax = 38

// parseExactWords is parseGeneral for a literal of at most
// parseRoundInlineMax bytes, whose exact value is inline. It allocates
// nothing: ok is false for a syntax or exponent-range refusal, which the
// caller's general path reports.
func parseExactWords[T Literal](s T) (Decimal, bool) {
	parts, result := scanDecimal(s)
	if result != scanOK {
		return Decimal{}, false
	}
	// Leading zeros add nothing, and 38 digits cannot overflow two words.
	lo, hi, ok := accumulateWords(0, 0, parts.integral)
	if ok {
		lo, hi, ok = accumulateWords(lo, hi, parts.fraction)
	}
	exponent := int32(parts.exponent)
	if lo|hi == 0 {
		return zeroDecimal(exponent), ok // zero carries no sign
	}
	return inlineDecimal(uint128{lo, hi}, exponent, parts.negative), ok
}

// parseRounded is parseWithContext at a nonzero precision for every
// literal: it scans the rounding source and rounds it once.
func parseRounded[T Literal](s T, ctx Context, budget textLimits, op string) (Decimal, Conditions, error) {
	src, err := scanRoundingSource(s, budget, op)
	if err != nil {
		return Decimal{}, 0, err
	}
	e := src.parts.exponent
	outside := e < math.MinInt32 || e > math.MaxInt32
	if src.digits == 0 {
		// Zero keeps its exponent unclamped and publishes through the Parse
		// path.
		if outside {
			return Decimal{}, 0, parseFailure(s, op, ErrExponentRange, 0)
		}
		d, err := parseWithBudget(s, textLimits{MaxDigits: budget.MaxDigits}, op)
		return d, 0, err
	}
	precision := int64(ctx.precision)
	var etiny int64
	if ctx.guarded() {
		etiny = int64(ctx.emin) - (precision - 1)
	}
	var stack [divStackLimbs]uint64
	digits := int64(src.digits)
	// Round at t′ = E + (D − p) when the literal exceeds the precision, and
	// at E when it fits (exact first); guards raise t′ to Etiny either way,
	// so only the result's digits are materialized and budgeted.
	tPrime := e
	if digits > precision {
		tPrime = e + digits - precision
	}
	if ctx.guarded() {
		tPrime = max(tPrime, etiny)
	}
	// Direct inline retention when a longer literal rounds to at most 38
	// digits in normal range: accumulate the leading p digits straight into
	// uint128 without building base-10^9 limbs or invoking finishContext.
	if digits > precision && precision <= 38 && tPrime >= math.MinInt32 && tPrime <= math.MaxInt32 &&
		(budget.MaxDigits == 0 || uint64(precision) <= budget.MaxDigits) &&
		(!ctx.guarded() || e+digits-1 >= int64(ctx.emin) && e+digits-1 <= int64(ctx.emax)) {
		if d, events, ok := src.roundInline(&ctx, tPrime); ok {
			return parseOutcome(s, op)(contextOutcome(d, events, ctx.traps, op))
		}
	}
	drop := uint64(tPrime - e)
	r, class, ok := src.retainedDigits(&stack, drop, 0, budget)
	if !ok {
		if budget.MaxDigits != 0 {
			return Decimal{}, 0, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
		}
		return Decimal{}, 0, parseFailure(s, op, ErrInsufficientStorage, InsufficientStorage)
	}
	return parseOutcome(s, op)(finishContext(r, class, tPrime, etiny, e, src.parts.negative, &ctx, 0, limits{MaxDigits: budget.MaxDigits, MaxAllocBytes: budget.MaxAllocBytes}, op))
}

// roundInline rounds a longer scanned literal directly to ctx.precision <= 38
// inline digits at tPrime = e + digits - p (in int32 and inside any normal
// guard window). Exact refusals and carry overflows defer (ok=false).
func (p *parsedDigits[T]) roundInline(ctx *Context, tPrime int64) (Decimal, Conditions, bool) {
	k := uint64(ctx.precision)
	class := p.class(k)
	inexact := class != divExactClass
	if inexact && ctx.rounding == Exact {
		return Decimal{}, 0, false
	}
	intPart, fracPart := p.parts.integral, p.parts.fraction
	if n := uint64(len(intPart)); k <= n {
		intPart, fracPart = intPart[:k], fracPart[:0]
	} else {
		fracPart = fracPart[:k-n]
	}
	lo, hi, ok := accumulateWords(0, 0, intPart)
	if ok && len(fracPart) != 0 {
		lo, hi, ok = accumulateWords(lo, hi, fracPart)
	}
	if !ok {
		return Decimal{}, 0, false
	}
	q := uint128{lo, hi}
	events := Rounded
	negative := p.parts.negative
	if inexact {
		guard, sticky := class.guardSticky()
		up := contextRoundUp(ctx.rounding, negative, guard, sticky, uint32(q.lo&1))
		events |= Inexact | roundingDirection(up, negative)
		if up {
			var carry uint64
			q.lo, carry = bits.Add64(q.lo, 1, 0)
			q.hi += carry
		}
	}
	if q == pow10Wide[k] {
		if tPrime++; tPrime > math.MaxInt32 {
			return Decimal{}, 0, false
		}
		q = pow10Wide[k-1]
	}
	if ctx.guarded() && tPrime+int64(k)-1 > int64(ctx.emax) {
		return Decimal{}, 0, false
	}
	return inlineDecimal(q, int32(tPrime), negative), events, true
}

// parseOutcome adapts a finisher's resource or range refusal to the parse
// family's error (parseFailure); conditions, traps and context errors pass
// through.
func parseOutcome[T Literal](s T, op string) func(Decimal, Conditions, error) (Decimal, Conditions, error) {
	return func(d Decimal, c Conditions, err error) (Decimal, Conditions, error) {
		// Operation refusals carry a code; context errors and trapped
		// condition sets pass through unchanged.
		if e, ok := err.(*Error); ok && e.Code != 0 && e.Code != ErrInvalidContext {
			if _, text := any(s).(string); !text && e.Code == ErrInsufficientStorage {
				return Decimal{}, 0, e // a resource refusal of bytes never copies them
			}
			return Decimal{}, 0, &Error{Op: op, Input: truncateInput(s), Code: e.Code, Condition: e.Condition, Resource: e.Resource, Limit: e.Limit}
		}
		return d, c, err
	}
}
