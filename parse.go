// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/limbs"
	"github.com/0xCarbon/decimal/internal/simd"
)

// Parse accepts one liberal decimal grammar with no caller-imposed budget.
// Checked resource refusals and invalid literals return a typed Error.
// A string or a []byte is parsed in place, without a copy. Parse is generic:
// as an untyped function value write Parse[string] (or Parse[[]byte]).
func Parse[T Literal](s T) (Decimal, error) {
	n := len(s)
	if uint(n-1) < inlineParseMax {
		var d Decimal
		var st inlineParseStatus
		if n <= 19 {
			d, st = parseInline64(s, false)
		} else {
			d, st = parseInlineWide(s, false)
		}
		if st == inlineOK {
			return d, nil
		}
		return parseSlow(s, st, "Parse")
	}
	return parseSlow(s, inlineDefer, "Parse")
}

//go:noinline
func parseSlow[T Literal](s T, st inlineParseStatus, op string) (Decimal, error) {
	if st == inlineSyntax {
		return Decimal{}, parseFailure(s, op, ErrConversionSyntax, ConversionSyntax)
	}
	return parseGeneral(s, textLimits{}, op)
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
// an *Error; a successful parse retains nothing from s. A literal of up to
// inlineParseMax bytes and 38 digits returns from parseInline128's single pass
// (including immediate syntax and digit-budget refusals); everything else
// defers directly to parseGeneral.
func parseWithBudget[T Literal](s T, budget textLimits, op string) (Decimal, error) {
	if len(s) <= inlineParseMax && (budget.MaxInputBytes == 0 || uint64(len(s)) <= budget.MaxInputBytes) {
		w, exponent, negative, st := parseInline128(s, false)
		if st == inlineOK {
			if budget.MaxDigits == 0 || inlineDigits(w) <= budget.MaxDigits {
				return inlineDecimal(w, exponent, negative), nil
			}
			return Decimal{}, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
		}
		if st == inlineSyntax {
			return Decimal{}, parseFailure(s, op, ErrConversionSyntax, ConversionSyntax)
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

// inlineParseStatus reports the tri-state outcome of parseInline128.
type inlineParseStatus uint8

const (
	// inlineOK means s is a valid literal whose exact coefficient fits in
	// uint128 and whose effective exponent fits in int32.
	inlineOK inlineParseStatus = iota
	// inlineDefer means s exceeds the inline length, digit, or exponent-length
	// bounds and must be handled by the general parser.
	inlineDefer
	// inlineSyntax means s is definitely syntactically invalid (and not an
	// exponent-range error), allowing callers to report ErrConversionSyntax
	// directly without rescanning.
	inlineSyntax
)

// inlineParseMax bounds the literals parseInline128 tries: optional sign, up to
// 38 digits, optional decimal point, and up to a 9-digit exponent (plus padding)
// fit within 64 bytes. Longer inputs defer after one comparison.
const inlineParseMax = 64

// parseInline128 is the unified single-pass 128-bit parser for both liberal
// decimal literals (strictJSON == false) and strict RFC 8259 bare JSON numbers
// (strictJSON == true: no leading '+', no leading zero before digits, and
// digits required on both sides of '.').
//
// Literals of at most 19 bytes dispatch to parseInline64 (strictly one uint64
// accumulator, zero 128-bit registers). Literals of 20..64 bytes dispatch to
// parseInlineWide (up to 38 digits via parallel 16-digit / 8-digit / 4-digit
// in-register SWAR combining into uint128 with at most one or two 64x64->128
// multiplies).
func parseInline128[T Literal](s T, strictJSON bool) (words uint128, exponent int32, negative bool, status inlineParseStatus) {
	n := len(s)
	if n == 0 {
		return uint128{}, 0, false, inlineSyntax
	}
	if n > inlineParseMax {
		return uint128{}, 0, false, inlineDefer
	}
	var d Decimal
	var st inlineParseStatus
	if n <= 19 {
		d, st = parseInline64(s, strictJSON)
	} else {
		d, st = parseInlineWide(s, strictJSON)
	}
	if st != inlineOK {
		return uint128{}, 0, false, st
	}
	return d.words, d.exponent(), d.negative(), inlineOK
}

// parseInline64 parses a literal of 1..19 bytes directly into an inline
// Decimal strictly in one uint64 register with zero function calls and zero
// 128-bit arithmetic.
//
//go:noinline
func parseInline64[T Literal](s T, strictJSON bool) (Decimal, inlineParseStatus) {
	const (
		maskF0 = 0xF0F0F0F0F0F0F0F0
		ascii0 = 0x3030303030303030
		six    = 0x0606060606060606
		high32 = 0x80808080
	)
	n := len(s)
	i := 0
	negative := false
	if s[0] == '-' {
		negative = true
		i = 1
	} else if !strictJSON && s[0] == '+' {
		i = 1
	}
	var c uint64
	start := i
	for n-i >= 8 {
		x := load64(s[i : i+8])
		other := ((x & maskF0) ^ ascii0) | (((x + six) & maskF0) ^ ascii0)
		if other == 0 {
			c = c*100_000_000 + uint64(eightDigits(x))
			i += 8
			continue
		}
		if k := bits.TrailingZeros64(other) >> 3; k > 0 {
			c = consumePartial64(c, x, k)
			i += k
		}
		goto intDone64
	}
	for ; i < n; i++ {
		d := s[i] - '0'
		if d > 9 {
			break
		}
		c = c*10 + uint64(d)
	}
intDone64:
	integral := i - start
	if strictJSON && (integral == 0 || integral > 1 && s[start] == '0') {
		return Decimal{}, inlineSyntax
	}
	fraction := 0
	if i < n && s[i] == '.' {
		i++
		fstart := i
		for n-i >= 8 {
			x := load64(s[i : i+8])
			other := ((x & maskF0) ^ ascii0) | (((x + six) & maskF0) ^ ascii0)
			if other == 0 {
				c = c*100_000_000 + uint64(eightDigits(x))
				i += 8
				continue
			}
			if k := bits.TrailingZeros64(other) >> 3; k > 0 {
				c = consumePartial64(c, x, k)
				i += k
			}
			goto fracDone64
		}
		if n-i >= 4 {
			x32 := load32(s[i : i+4])
			low32 := x32 &^ high32
			if (^(low32+0x50505050)|(low32+0x46464646)|x32)&high32 == 0 {
				c = c*10000 + uint64(fourDigits(x32))
				i += 4
			}
		}
		for ; i < n; i++ {
			d := s[i] - '0'
			if d > 9 {
				break
			}
			c = c*10 + uint64(d)
		}
	fracDone64:
		fraction = i - fstart
		if strictJSON && fraction == 0 {
			return Decimal{}, inlineSyntax
		}
	}
	if integral+fraction == 0 {
		return Decimal{}, inlineSyntax
	}
	var exponent int32
	if i < n {
		if s[i]|0x20 != 'e' {
			return Decimal{}, inlineSyntax
		}
		i++
		negativeExp := false
		if i < n && (s[i] == '+' || s[i] == '-') {
			negativeExp = s[i] == '-'
			i++
		}
		rem := n - i
		if rem == 0 {
			return Decimal{}, inlineSyntax
		}
		if rem > 9 {
			return Decimal{}, inlineDefer
		}
		for ; i < n; i++ {
			d := s[i] - '0'
			if d > 9 {
				return Decimal{}, inlineSyntax
			}
			exponent = exponent*10 + int32(d)
		}
		if negativeExp {
			exponent = -exponent
		}
	}
	return inlineDecimal(uint128{lo: c}, exponent-int32(fraction), negative), inlineOK
}

// parseInlineWide parses a literal of 20..64 bytes (up to 38 total digits)
// directly into an inline Decimal. Common dotted (1..7 fractional digits) and
// unbroken 20..38-digit integer forms execute in a compact leaf using parallel
// SWAR (and AVX2/NEON simd.Parse32Digits for unbroken >=32-digit runs); rarer
// shapes (scientific notation, >=8 fractional digits, >38 digits, or syntax
// errors) defer to parseInlineWideGeneral.
//
//go:noinline
func parseInlineWide[T Literal](s T, strictJSON bool) (Decimal, inlineParseStatus) {
	const (
		maskF0 = 0xF0F0F0F0F0F0F0F0
		ascii0 = 0x3030303030303030
		six    = 0x0606060606060606
	)
	_ = s[19] // n >= 20 guaranteed by caller
	negative := false
	if s[0] == '-' {
		negative = true
		s = s[1:]
	} else if !strictJSON && s[0] == '+' {
		s = s[1:]
	}
	n := len(s)
	_ = s[18] // n >= 19 after optional sign

	// Fast exit for 16 integral + '.' + 2..7 fractional digits (18..23d, including 22d):
	// skips BSRQ entirely and validates all 3 words in one combined check.
	if n <= 24 && s[16] == '.' {
		if strictJSON && s[0] == '0' {
			return Decimal{}, inlineSyntax
		}
		rem := n - 17 // 2..7
		d0 := load64(s[0:8]) ^ ascii0
		d1 := load64(s[8:16]) ^ ascii0
		dt := (load64(s[n-8:n]) ^ ascii0) & (^uint64(0) << (uint((8-rem)<<3) & 63))
		if ((d0|(d0+six))|(d1|(d1+six))|(dt|(dt+six)))&maskF0 == 0 {
			wLo := uint64(eightDigitsRaw(d0))*100_000_000 + uint64(eightDigitsRaw(d1))
			frac := uint64(eightDigitsRaw(dt))
			hi, lo := bits.Mul64(wLo, pow10Words[rem&7])
			lo, carry := bits.Add64(lo, frac, 0)
			return inlineDecimal(uint128{lo: lo, hi: hi + carry}, -int32(rem), negative), inlineOK
		}
		return parseInlineWideGeneral(s, negative, strictJSON)
	}

	xt := load64(s[n-8 : n])
	dt := xt ^ ascii0
	ot := (dt | (dt + six)) & maskF0
	if ot != 0 {
		dotInTail := (bits.Len64(ot) - 1) >> 3 // 0..7
		if dotInTail < 7 && byte(xt>>(uint(dotInTail<<3)&63)) == '.' {
			rem := 7 - dotInTail
			dotPos := n - 8 + dotInTail // >= 11 since n >= 19
			if strictJSON && s[0] == '0' {
				return Decimal{}, inlineSyntax
			}
			switch {
			case dotPos >= 25 && dotPos <= 31:
				// Covers 25..31 integral + 1..7 fractional digits (including all 34d Decimal128).
				// Merge the remaining k integral digits and fractional digits into one 8-digit
				// word d34 so only 4 eightDigitsRaw pipelines execute (instead of 5).
				d0 := load64(s[0:8]) ^ ascii0
				d1 := load64(s[8:16]) ^ ascii0
				d2 := load64(s[16:24]) ^ ascii0
				k := dotPos - 24
				m := k + rem // 2..14 digits after byte 24
				if m > 8 {
					// 33..38 total digits: pack s[24:24+k] + first (8-k) frac digits into d34.
					d3Raw := load64(s[24:32]) ^ ascii0
					fracAligned := dt >> (uint((dotInTail+1)<<3) & 63)
					d34 := (d3Raw & (^uint64(0) >> (uint((8-k)<<3) & 63))) | (fracAligned << (uint(k<<3) & 63))
					if ((d0|(d0+six))|(d1|(d1+six))|(d2|(d2+six))|(d34|(d34+six)))&maskF0 == 0 {
						hi16 := uint64(eightDigitsRaw(d0))*100_000_000 + uint64(eightDigitsRaw(d1))
						lo16 := uint64(eightDigitsRaw(d2))*100_000_000 + uint64(eightDigitsRaw(d34))
						tail := m - 8 // 1..6 remaining validated digits at top of dt
						if tail <= 3 {
							var vTail uint64
							if tail == 2 {
								vTail = uint64(byte(dt>>48))*10 + uint64(byte(dt>>56))
							} else if tail == 1 {
								vTail = dt >> 56
							} else {
								vTail = uint64(byte(dt>>40))*100 + uint64(byte(dt>>48))*10 + uint64(byte(dt>>56))
							}
							loPart := lo16*pow10Words[tail&7] + vTail
							hi, lo := bits.Mul64(hi16, pow10Words[(16+tail)&31])
							lo, carry := bits.Add64(lo, loPart, 0)
							return inlineDecimal(uint128{lo: lo, hi: hi + carry}, -int32(rem), negative), inlineOK
						}
						wHi, wLo := bits.Mul64(hi16, 10_000_000_000_000_000)
						wLo, c0 := bits.Add64(wLo, lo16, 0)
						wHi += c0
						vTail := uint64(eightDigitsRaw(dt & (^uint64(0) << (uint((8-tail)<<3) & 63))))
						p := pow10Words[tail&7]
						hi, lo := bits.Mul64(wLo, p)
						lo, carry := bits.Add64(lo, vTail, 0)
						return inlineDecimal(uint128{lo: lo, hi: wHi*p + hi + carry}, -int32(rem), negative), inlineOK
					}
					break
				}
				// 26..32 total digits: k integral + rem fractional digits all fit in one word d34.
				d3Top := (load64(s[dotPos-8:dotPos]) ^ ascii0) & (^uint64(0) << (uint((8-k)<<3) & 63))
				dtTop := dt & (^uint64(0) << (uint((dotInTail+1)<<3) & 63))
				d34 := (d3Top >> (uint(rem<<3) & 63)) | dtTop
				if ((d0|(d0+six))|(d1|(d1+six))|(d2|(d2+six))|(d34|(d34+six)))&maskF0 == 0 {
					hi16 := uint64(eightDigitsRaw(d0))*100_000_000 + uint64(eightDigitsRaw(d1))
					loPart := uint64(eightDigitsRaw(d2))*pow10Words[m&15] + uint64(eightDigitsRaw(d34))
					hi, lo := bits.Mul64(hi16, pow10Words[(8+m)&31])
					lo, carry := bits.Add64(lo, loPart, 0)
					return inlineDecimal(uint128{lo: lo, hi: hi + carry}, -int32(rem), negative), inlineOK
				}
			case dotPos > 16 && dotPos <= 24:
				d0 := load64(s[0:8]) ^ ascii0
				d1 := load64(s[8:16]) ^ ascii0
				remInt := dotPos - 16
				d2 := (load64(s[dotPos-8:dotPos]) ^ ascii0) & (^uint64(0) << (uint((8-remInt)<<3) & 63))
				if ((d0|(d0+six))|(d1|(d1+six))|(d2|(d2+six)))&maskF0 == 0 {
					wLo := uint64(eightDigitsRaw(d0))*100_000_000 + uint64(eightDigitsRaw(d1))
					frac := uint64(eightDigitsRaw(dt & (^uint64(0) << (uint((dotInTail+1)<<3) & 63))))
					loPart := uint64(eightDigitsRaw(d2))*pow10Words[rem&7] + frac
					hi, lo := bits.Mul64(wLo, pow10Words[(remInt+rem)&31])
					lo, carry := bits.Add64(lo, loPart, 0)
					return inlineDecimal(uint128{lo: lo, hi: hi + carry}, -int32(rem), negative), inlineOK
				}
			case dotPos < 16:
				d0 := load64(s[0:8]) ^ ascii0
				k := dotPos - 8
				d1 := (load64(s[dotPos-8:dotPos]) ^ ascii0) & (^uint64(0) << (uint((8-k)<<3) & 63))
				if ((d0|(d0+six))|(d1|(d1+six)))&maskF0 == 0 {
					wLo := uint64(eightDigitsRaw(d0))*pow10Words[k&7] + uint64(eightDigitsRaw(d1))
					frac := uint64(eightDigitsRaw(dt & (^uint64(0) << (uint((dotInTail+1)<<3) & 63))))
					hi, lo := bits.Mul64(wLo, pow10Words[rem&7])
					lo, carry := bits.Add64(lo, frac, 0)
					return inlineDecimal(uint128{lo: lo, hi: hi + carry}, -int32(rem), negative), inlineOK
				}
			case dotPos+rem <= 38:
				// 32..37 integral digits + '.' + 1..6 fractional digits via SIMD Parse32Digits.
				if hi16, lo16, ok := parse32Digits(s[:32]); ok {
					wHi, wLo := bits.Mul64(hi16, 10_000_000_000_000_000)
					wLo, c0 := bits.Add64(wLo, lo16, 0)
					wHi += c0
					frac := uint64(eightDigitsRaw(dt & (^uint64(0) << (uint((dotInTail+1)<<3) & 63))))
					k := dotPos - 32
					if k == 0 {
						p := pow10Words[rem&7]
						hi, lo := bits.Mul64(wLo, p)
						lo, carry := bits.Add64(lo, frac, 0)
						return inlineDecimal(uint128{lo: lo, hi: wHi*p + hi + carry}, -int32(rem), negative), inlineOK
					}
					d2 := (load64(s[dotPos-8:dotPos]) ^ ascii0) & (^uint64(0) << (uint((8-k)<<3) & 63))
					if ((d2 | (d2 + six)) & maskF0) == 0 {
						loPart := uint64(eightDigitsRaw(d2))*pow10Words[rem&7] + frac
						p := pow10Words[(k+rem)&7]
						hi, lo := bits.Mul64(wLo, p)
						lo, carry := bits.Add64(lo, loPart, 0)
						return inlineDecimal(uint128{lo: lo, hi: wHi*p + hi + carry}, -int32(rem), negative), inlineOK
					}
				}
			}
		}
	} else if n <= 38 {
		if n >= 32 {
			// Unbroken 32..38-digit integer straight into SIMD Parse32Digits.
			if hi16, lo16, ok := parse32Digits(s[:32]); ok {
				if strictJSON && s[0] == '0' {
					return Decimal{}, inlineSyntax
				}
				wHi, wLo := bits.Mul64(hi16, 10_000_000_000_000_000)
				wLo, c0 := bits.Add64(wLo, lo16, 0)
				wHi += c0
				if tail := n - 32; tail > 0 {
					vTail := uint64(eightDigitsRaw(dt & (^uint64(0) << (uint((8-tail)<<3) & 63))))
					p := pow10Words[tail&7]
					hi, lo := bits.Mul64(wLo, p)
					lo, carry := bits.Add64(lo, vTail, 0)
					return inlineDecimal(uint128{lo: lo, hi: wHi*p + hi + carry}, 0, negative), inlineOK
				}
				return inlineDecimal(uint128{lo: wLo, hi: wHi}, 0, negative), inlineOK
			}
		} else {
			// Unbroken 19..31-digit integer (dt already validated).
			d0 := load64(s[0:8]) ^ ascii0
			d1 := load64(s[8:16]) ^ ascii0
			if n <= 24 {
				if ((d0|(d0+six))|(d1|(d1+six)))&maskF0 == 0 {
					if strictJSON && s[0] == '0' {
						return Decimal{}, inlineSyntax
					}
					wLo := uint64(eightDigitsRaw(d0))*100_000_000 + uint64(eightDigitsRaw(d1))
					tail := n - 16
					vTail := uint64(eightDigitsRaw(dt & (^uint64(0) << (uint((8-tail)<<3) & 63))))
					hi, lo := bits.Mul64(wLo, pow10Words[tail&15])
					lo, carry := bits.Add64(lo, vTail, 0)
					return inlineDecimal(uint128{lo: lo, hi: hi + carry}, 0, negative), inlineOK
				}
			} else {
				d2 := load64(s[16:24]) ^ ascii0
				if ((d0|(d0+six))|(d1|(d1+six))|(d2|(d2+six)))&maskF0 == 0 {
					if strictJSON && s[0] == '0' {
						return Decimal{}, inlineSyntax
					}
					wLo := uint64(eightDigitsRaw(d0))*100_000_000 + uint64(eightDigitsRaw(d1))
					tail := n - 24
					v2 := uint64(eightDigitsRaw(d2))
					vTail := uint64(eightDigitsRaw(dt & (^uint64(0) << (uint((8-tail)<<3) & 63))))
					loPart := v2*pow10Words[tail&7] + vTail
					hi, lo := bits.Mul64(wLo, pow10Words[(n-16)&15])
					lo, carry := bits.Add64(lo, loPart, 0)
					return inlineDecimal(uint128{lo: lo, hi: hi + carry}, 0, negative), inlineOK
				}
			}
		}
	}
	return parseInlineWideGeneral(s, negative, strictJSON)
}

// parseInlineWideGeneral handles all remaining 20..64-byte inline shapes
// (scientific notation, >=8 fractional digits, leading dot, >38 digits, or
// syntax errors) after the optional sign has been stripped.
//
//go:noinline
func parseInlineWideGeneral[T Literal](s T, negative, strictJSON bool) (Decimal, inlineParseStatus) {
	const (
		maskF0 = 0xF0F0F0F0F0F0F0F0
		ascii0 = 0x3030303030303030
		six    = 0x0606060606060606
		high32 = 0x80808080
	)
	n := len(s)
	i := 0
	var wLo, wHi uint64
	var wDigits int
	var c uint64
	var cDigits int

	for n-i >= 8 {
		x := load64(s[i : i+8])
		d := x ^ ascii0
		other := (d | (d + six)) & maskF0
		if other == 0 {
			if cDigits > 11 {
				if wDigits == 0 {
					wLo = c
				} else {
					p := pow10Words[cDigits&31]
					hi, lo := bits.Mul64(wLo, p)
					lo, carry := bits.Add64(lo, c, 0)
					wLo, wHi = lo, wHi*p+hi+carry
				}
				wDigits += cDigits
				c, cDigits = 0, 0
			}
			if wDigits+cDigits+8 > 38 {
				return Decimal{}, inlineDefer
			}
			c = c*100_000_000 + uint64(eightDigitsRaw(d))
			cDigits += 8
			i += 8
			continue
		}
		if k := bits.TrailingZeros64(other) >> 3; k > 0 {
			if cDigits+k > 19 {
				if wDigits == 0 {
					wLo = c
				} else {
					p := pow10Words[cDigits&31]
					hi, lo := bits.Mul64(wLo, p)
					lo, carry := bits.Add64(lo, c, 0)
					wLo, wHi = lo, wHi*p+hi+carry
				}
				wDigits += cDigits
				c, cDigits = 0, 0
			}
			if wDigits+cDigits+k > 38 {
				return Decimal{}, inlineDefer
			}
			c = consumePartial64(c, x, k)
			cDigits += k
			i += k
		}
		goto intDone
	}
	for ; i < n; i++ {
		d := s[i] - '0'
		if d > 9 {
			break
		}
		if cDigits == 19 {
			if wDigits == 0 {
				wLo = c
			} else {
				p := pow10Words[19]
				hi, lo := bits.Mul64(wLo, p)
				lo, carry := bits.Add64(lo, c, 0)
				wLo, wHi = lo, wHi*p+hi+carry
			}
			wDigits += 19
			c, cDigits = 0, 0
		}
		if wDigits+cDigits >= 38 {
			return Decimal{}, inlineDefer
		}
		c = c*10 + uint64(d)
		cDigits++
	}
intDone:
	integral := i
	if strictJSON && (integral == 0 || integral > 1 && s[0] == '0') {
		return Decimal{}, inlineSyntax
	}

	fraction := 0
	if i < n && s[i] == '.' {
		i++
		fstart := i
		for n-i >= 8 {
			x := load64(s[i : i+8])
			d := x ^ ascii0
			other := (d | (d + six)) & maskF0
			if other == 0 {
				if cDigits > 11 {
					if wDigits == 0 {
						wLo = c
					} else {
						p := pow10Words[cDigits&31]
						hi, lo := bits.Mul64(wLo, p)
						lo, carry := bits.Add64(lo, c, 0)
						wLo, wHi = lo, wHi*p+hi+carry
					}
					wDigits += cDigits
					c, cDigits = 0, 0
				}
				if wDigits+cDigits+8 > 38 {
					return Decimal{}, inlineDefer
				}
				c = c*100_000_000 + uint64(eightDigitsRaw(d))
				cDigits += 8
				i += 8
				continue
			}
			if k := bits.TrailingZeros64(other) >> 3; k > 0 {
				if cDigits+k > 19 {
					if wDigits == 0 {
						wLo = c
					} else {
						p := pow10Words[cDigits&31]
						hi, lo := bits.Mul64(wLo, p)
						lo, carry := bits.Add64(lo, c, 0)
						wLo, wHi = lo, wHi*p+hi+carry
					}
					wDigits += cDigits
					c, cDigits = 0, 0
				}
				if wDigits+cDigits+k > 38 {
					return Decimal{}, inlineDefer
				}
				c = consumePartial64(c, x, k)
				cDigits += k
				i += k
			}
			goto fracDone
		}
		if n-i >= 4 {
			x32 := load32(s[i : i+4])
			low32 := x32 &^ high32
			if (^(low32+0x50505050)|(low32+0x46464646)|x32)&high32 == 0 {
				if cDigits > 15 {
					if wDigits == 0 {
						wLo = c
					} else {
						p := pow10Words[cDigits&31]
						hi, lo := bits.Mul64(wLo, p)
						lo, carry := bits.Add64(lo, c, 0)
						wLo, wHi = lo, wHi*p+hi+carry
					}
					wDigits += cDigits
					c, cDigits = 0, 0
				}
				if wDigits+cDigits+4 > 38 {
					return Decimal{}, inlineDefer
				}
				c = c*10000 + uint64(fourDigits(x32))
				cDigits += 4
				i += 4
			}
		}
		for ; i < n; i++ {
			d := s[i] - '0'
			if d > 9 {
				break
			}
			if cDigits == 19 {
				if wDigits == 0 {
					wLo = c
				} else {
					p := pow10Words[19]
					hi, lo := bits.Mul64(wLo, p)
					lo, carry := bits.Add64(lo, c, 0)
					wLo, wHi = lo, wHi*p+hi+carry
				}
				wDigits += 19
				c, cDigits = 0, 0
			}
			if wDigits+cDigits >= 38 {
				return Decimal{}, inlineDefer
			}
			c = c*10 + uint64(d)
			cDigits++
		}
	fracDone:
		fraction = i - fstart
		if strictJSON && fraction == 0 {
			return Decimal{}, inlineSyntax
		}
	}
	if integral+fraction == 0 {
		return Decimal{}, inlineSyntax
	}
	var exponent int32
	if i < n {
		if s[i]|0x20 != 'e' {
			return Decimal{}, inlineSyntax
		}
		i++
		negativeExp := false
		if i < n && (s[i] == '+' || s[i] == '-') {
			negativeExp = s[i] == '-'
			i++
		}
		rem := n - i
		if rem == 0 {
			return Decimal{}, inlineSyntax
		}
		if rem > 9 {
			return Decimal{}, inlineDefer
		}
		for ; i < n; i++ {
			d := s[i] - '0'
			if d > 9 {
				return Decimal{}, inlineSyntax
			}
			exponent = exponent*10 + int32(d)
		}
		if negativeExp {
			exponent = -exponent
		}
	}
	if wDigits == 0 {
		return inlineDecimal(uint128{lo: c}, exponent-int32(fraction), negative), inlineOK
	}
	if cDigits > 0 {
		p := pow10Words[cDigits&31]
		hi, lo := bits.Mul64(wLo, p)
		lo, carry := bits.Add64(lo, c, 0)
		wLo, wHi = lo, wHi*p+hi+carry
	}
	return inlineDecimal(uint128{lo: wLo, hi: wHi}, exponent-int32(fraction), negative), inlineOK
}

// eightDigitsRaw converts eight validated decimal digits (each byte in [0, 9],
// most-significant digit in byte 0) into their uint32 value in [0, 99_999_999].
func eightDigitsRaw(d uint64) uint32 {
	d = ((d * 2561) >> 8) & 0x00FF00FF00FF00FF
	d = ((d * 6553601) >> 16) & 0x0000FFFF0000FFFF
	return uint32(d>>32) + uint32(d)*10000
}

// consumePartial64 appends the low k validated ASCII digits (1..7, byte 0 most
// significant) from the little-endian word x onto c using branchless SWAR:
// shifting x up into the top k bytes and padding the low 8-k bytes with '0'
// lets eightDigits evaluate all k digits with zero loops and zero memory loads.
func consumePartial64(c, x uint64, k int) uint64 {
	y := (x << (uint((8-k)<<3) & 63)) | (0x3030303030303030 >> (uint(k<<3) & 63))
	return c*pow10Words[k&7] + uint64(eightDigits(y))
}

// load32 reads four bytes little-endian; the compiler fuses it into one load.
func load32[T Literal](t T) uint32 {
	_ = t[3]
	return uint32(t[0]) | uint32(t[1])<<8 | uint32(t[2])<<16 | uint32(t[3])<<24
}

// fourDigits converts four validated ASCII digits packed little-endian into
// their uint32 value in [0, 9999].
func fourDigits(v uint32) uint32 {
	v -= 0x30303030
	v = (v&0x00FF00FF)*10 + ((v >> 8) & 0x00FF00FF)
	return (v&0x0000FFFF)*100 + (v >> 16)
}

// parse16Digits validates and parses 16 ASCII digits from s[:16] using
// internal/simd (AVX2/AVX-128/NEON under GOEXPERIMENT=simd, SWAR otherwise).
func parse16Digits[T Literal](s T) (uint64, bool) {
	switch v := any(s).(type) {
	case []byte:
		return simd.Parse16Digits(v)
	case string:
		return simd.Parse16DigitsString(v)
	}
	if len(s) < 16 {
		return 0, false
	}
	x0, x1 := load64(s[0:8]), load64(s[8:16])
	if !eightDigitsIn(x0) || !eightDigitsIn(x1) {
		return 0, false
	}
	return uint64(eightDigits(x0))*100_000_000 + uint64(eightDigits(x1)), true
}

// parse32Digits validates and parses 32 ASCII digits from s[:32] using
// internal/simd (AVX2/AVX-128/NEON under GOEXPERIMENT=simd, SWAR otherwise).
func parse32Digits[T Literal](s T) (uint64, uint64, bool) {
	switch v := any(s).(type) {
	case []byte:
		return simd.Parse32Digits(v)
	case string:
		return simd.Parse32DigitsString(v)
	}
	if len(s) < 32 {
		return 0, 0, false
	}
	hi, okHi := parse16Digits(s[:16])
	lo, okLo := parse16Digits(s[16:32])
	if !okHi || !okLo {
		return 0, 0, false
	}
	return hi, lo, true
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
		if k >= 16 {
			chunk, _ = parse16Digits(digits[:16])
			i = 16
		}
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
// converting each 36-digit pair with SIMD Parse32Digits / Parse16Digits.
func coefficientLimbs[T Literal](parts decimalParts[T], count int) []uint64 {
	out := make([]uint64, count)
	fillCoefficientLimbs(out, parts)
	return out
}

// fillCoefficientLimbs writes the spans' digits into out, which holds
// exactly their base-10^18 limb count.
func fillCoefficientLimbs[T Literal](out []uint64, parts decimalParts[T]) {
	switch f := any(parts.fraction).(type) {
	case []byte:
		fillCoefficientLimbsBytes(out, any(parts.integral).([]byte), f)
		return
	case string:
		fillCoefficientLimbsString(out, any(parts.integral).(string), f)
		return
	}
	fillCoefficientLimbsGeneric(out, parts.integral, parts.fraction)
}

func fillCoefficientLimbsBytes(out []uint64, integral, fraction []byte) {
	i, end := 0, len(fraction)
	for ; i+2 <= len(out) && end >= 36; i += 2 {
		end -= 36
		s := fraction[end : end+36]
		_ = s[35]
		o := out[i : i+2]
		_ = o[1]
		hi16, lo16, _ := simd.Parse32Digits(s[4:36])
		top14 := hi16 / 100
		mid2 := hi16 - top14*100
		top4 := uint64(fourDigits(load32(s[0:4])))
		o[0] = mid2*10_000_000_000_000_000 + lo16
		o[1] = top4*100_000_000_000_000 + top14
	}
	for ; i < len(out) && end >= 18; i++ {
		end -= 18
		s := fraction[end : end+18]
		_ = s[17]
		lo16, _ := simd.Parse16Digits(s[2:18])
		out[i] = (uint64(s[0]-'0')*10+uint64(s[1]-'0'))*10_000_000_000_000_000 + lo16
	}
	if i == len(out) {
		return
	}
	if end != 0 {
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
		hi16, lo16, _ := simd.Parse32Digits(s[4:36])
		top14 := hi16 / 100
		mid2 := hi16 - top14*100
		top4 := uint64(fourDigits(load32(s[0:4])))
		o[0] = mid2*10_000_000_000_000_000 + lo16
		o[1] = top4*100_000_000_000_000 + top14
	}
	for ; i < len(out) && end >= 18; i++ {
		end -= 18
		s := integral[end : end+18]
		_ = s[17]
		lo16, _ := simd.Parse16Digits(s[2:18])
		out[i] = (uint64(s[0]-'0')*10+uint64(s[1]-'0'))*10_000_000_000_000_000 + lo16
	}
	if i < len(out) {
		out[i] = digitGroup18(integral[:end])
	}
}

func fillCoefficientLimbsString(out []uint64, integral, fraction string) {
	i, end := 0, len(fraction)
	for ; i+2 <= len(out) && end >= 36; i += 2 {
		end -= 36
		s := fraction[end : end+36]
		_ = s[35]
		o := out[i : i+2]
		_ = o[1]
		hi16, lo16, _ := simd.Parse32DigitsString(s[4:36])
		top14 := hi16 / 100
		mid2 := hi16 - top14*100
		top4 := uint64(fourDigits(load32(s[0:4])))
		o[0] = mid2*10_000_000_000_000_000 + lo16
		o[1] = top4*100_000_000_000_000 + top14
	}
	for ; i < len(out) && end >= 18; i++ {
		end -= 18
		s := fraction[end : end+18]
		_ = s[17]
		lo16, _ := simd.Parse16DigitsString(s[2:18])
		out[i] = (uint64(s[0]-'0')*10+uint64(s[1]-'0'))*10_000_000_000_000_000 + lo16
	}
	if i == len(out) {
		return
	}
	if end != 0 {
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
		hi16, lo16, _ := simd.Parse32DigitsString(s[4:36])
		top14 := hi16 / 100
		mid2 := hi16 - top14*100
		top4 := uint64(fourDigits(load32(s[0:4])))
		o[0] = mid2*10_000_000_000_000_000 + lo16
		o[1] = top4*100_000_000_000_000 + top14
	}
	for ; i < len(out) && end >= 18; i++ {
		end -= 18
		s := integral[end : end+18]
		_ = s[17]
		lo16, _ := simd.Parse16DigitsString(s[2:18])
		out[i] = (uint64(s[0]-'0')*10+uint64(s[1]-'0'))*10_000_000_000_000_000 + lo16
	}
	if i < len(out) {
		out[i] = digitGroup18(integral[:end])
	}
}

func fillCoefficientLimbsGeneric[T Literal](out []uint64, integral, fraction T) {
	i, end := 0, len(fraction)
	for ; i+2 <= len(out) && end >= 36; i += 2 {
		end -= 36
		s := fraction[end : end+36]
		_ = s[35]
		o := out[i : i+2]
		_ = o[1]
		hi16, lo16, _ := parse32Digits(s[4:36])
		top14 := hi16 / 100
		mid2 := hi16 - top14*100
		top4 := uint64(fourDigits(load32(s[0:4])))
		o[0] = mid2*10_000_000_000_000_000 + lo16
		o[1] = top4*100_000_000_000_000 + top14
	}
	for ; i < len(out) && end >= 18; i++ {
		end -= 18
		s := fraction[end : end+18]
		_ = s[17]
		lo16, _ := parse16Digits(s[2:18])
		out[i] = (uint64(s[0]-'0')*10+uint64(s[1]-'0'))*10_000_000_000_000_000 + lo16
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
		hi16, lo16, _ := parse32Digits(s[4:36])
		top14 := hi16 / 100
		mid2 := hi16 - top14*100
		top4 := uint64(fourDigits(load32(s[0:4])))
		o[0] = mid2*10_000_000_000_000_000 + lo16
		o[1] = top4*100_000_000_000_000 + top14
	}
	for ; i < len(out) && end >= 18; i++ {
		end -= 18
		s := integral[end : end+18]
		_ = s[17]
		lo16, _ := parse16Digits(s[2:18])
		out[i] = (uint64(s[0]-'0')*10+uint64(s[1]-'0'))*10_000_000_000_000_000 + lo16
	}
	if i < len(out) {
		out[i] = digitGroup18(integral[:end])
	}
}

// digitGroup18 converts at most eighteen validated ASCII digits.
func digitGroup18[T Literal](s T) uint64 {
	var v uint64
	if len(s) >= 16 {
		for i := range len(s) - 16 {
			v = v*10 + uint64(s[i]-'0')
		}
		lo16, _ := parse16Digits(s[len(s)-16:])
		return v*10_000_000_000_000_000 + lo16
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

// eightDigits converts eight validated ASCII digits packed little-endian
// (most-significant byte in byte 0) into their uint32 value in [0, 99_999_999]
// via Lemire's compact 3-multiply SWAR reduction (10 instructions, zero branches).
func eightDigits(x uint64) uint32 {
	x -= 0x3030303030303030
	x = ((x * 2561) >> 8) & 0x00FF00FF00FF00FF
	x = ((x * 6553601) >> 16) & 0x0000FFFF0000FFFF
	return uint32(x>>32) + uint32(x)*10000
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
	// A literal of up to 38 digits within the input-byte cap uses parseInline128
	// followed by inlineQuantize in a single pass; wider literals and any
	// Exact/guard/range cases defer to the rounding source below.
	if len(s) <= inlineParseMax && (budget.MaxInputBytes == 0 || uint64(len(s)) <= budget.MaxInputBytes) {
		w, exponent, negative, st := parseInline128(s, false)
		if st == inlineOK {
			if w.lo|w.hi == 0 {
				if budget.MaxDigits != 0 && 1 > budget.MaxDigits {
					return Decimal{}, 0, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
				}
				return zeroDecimal(target), 0, nil
			}
			if result, events, refused, ok := inlineQuantize(inlineDecimal(w, exponent, negative), target, mode); ok && !refused {
				if budget.MaxDigits != 0 && result.CoefficientDigits() > budget.MaxDigits {
					return Decimal{}, 0, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
				}
				return result, events, nil
			}
		} else if st == inlineSyntax {
			return Decimal{}, 0, parseFailure(s, op, ErrConversionSyntax, ConversionSyntax)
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
		// grammar and range refusals.
		if len(s) <= inlineParseMax && (budget.MaxInputBytes == 0 || uint64(len(s)) <= budget.MaxInputBytes) {
			w, exponent, negative, st := parseInline128(s, false)
			if st == inlineOK {
				if budget.MaxDigits == 0 || inlineDigits(w) <= budget.MaxDigits {
					return inlineDecimal(w, exponent, negative), 0, nil
				}
				return Decimal{}, 0, parseBudgetError(s, op, AxisDigits, budget.MaxDigits)
			}
			if st == inlineSyntax {
				return Decimal{}, 0, parseFailure(s, op, ErrConversionSyntax, ConversionSyntax)
			}
		}
		d, err := parseGeneral(s, budget, op)
		return d, 0, err
	}
	// A literal of up to 38 digits is parsed in one pass into uint128; if it
	// fits the precision and normal range it publishes directly, otherwise
	// contextRoundInlineDigits rounds the inline words once.
	if len(s) <= inlineParseMax && (budget.MaxInputBytes == 0 || uint64(len(s)) <= budget.MaxInputBytes) {
		w, exponent, negative, st := parseInline128(s, false)
		if st == inlineOK {
			exact := inlineDecimal(w, exponent, negative)
			if w.lo|w.hi == 0 {
				if budget.MaxDigits == 0 || 1 <= budget.MaxDigits {
					return exact, 0, nil
				}
			} else {
				n := inlineDigits(w)
				if budget.MaxDigits == 0 || min(n, uint64(ctx.precision)) <= budget.MaxDigits {
					if n <= uint64(ctx.precision) {
						adjusted := int64(exponent) + int64(n) - 1
						if !ctx.guarded() || (adjusted >= int64(ctx.emin) && adjusted <= int64(ctx.emax)) {
							return exact, 0, nil
						}
					} else if rounded, events, ok := contextRoundInlineDigits(exact, n, ctx); ok {
						return contextOutcome(rounded, events, ctx.traps, op)
					}
				}
			}
		} else if st == inlineSyntax {
			return Decimal{}, 0, parseFailure(s, op, ErrConversionSyntax, ConversionSyntax)
		}
	}
	return parseRounded(s, ctx, budget, op)
}

// parseRoundInlineMax bounds the literals whose exact value parseExactWords
// parses in two inline words: 38 bytes hold at most 38 digits, below 2^128.
const parseRoundInlineMax = 38

// parseExactWords parses a literal of at most parseRoundInlineMax bytes into
// an inline Decimal without allocating. ok is false for syntax or range
// refusals, which the caller's general path reports.
func parseExactWords[T Literal](s T) (Decimal, bool) {
	if w, exponent, negative, st := parseInline128(s, false); st == inlineOK {
		return inlineDecimal(w, exponent, negative), true
	} else if st == inlineSyntax {
		return Decimal{}, false
	}
	parts, result := scanDecimal(s)
	if result != scanOK {
		return Decimal{}, false
	}
	lo, hi, ok := accumulateWords(0, 0, parts.integral)
	if ok {
		lo, hi, ok = accumulateWords(lo, hi, parts.fraction)
	}
	exponent := int32(parts.exponent)
	if lo|hi == 0 {
		return zeroDecimal(exponent), ok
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
