// SPDX-License-Identifier: Apache-2.0

package fixed

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
)

const signBit uint64 = 1 << 63

// Literal is the text constraint accepted by generic decimal parsers: any
// string or byte slice type.
type Literal interface {
	~string | ~[]byte
}

// Error identifies a fixed-width decimal failure without mutable package state.
// Constant Error values convert to the error interface with zero allocations.
type Error uint8

const (
	// ErrOverflow reports a coefficient magnitude exceeding the fixed width
	// (2^64-1 for Dec64, 2^128-1 for Dec128).
	ErrOverflow Error = iota + 1
	// ErrExponentRange reports a result or literal exponent outside the int32
	// domain [math.MinInt32, math.MaxInt32].
	ErrExponentRange
	// ErrDivisionByZero reports a nonzero dividend divided by zero.
	ErrDivisionByZero
	// ErrDivisionUndefined reports zero divided by zero.
	ErrDivisionUndefined
	// ErrInexact reports an Exact-mode rounding refusal or a non-terminating
	// quotient in DivExact.
	ErrInexact
	// ErrConversionSyntax reports malformed text, JSON, or an unsupported SQL
	// scan source.
	ErrConversionSyntax
	// ErrInvalidOperation reports an invalid argument (such as an unknown
	// rounding mode, a nil destination receiver, or SQL NULL into a non-null type).
	ErrInvalidOperation
)

// Error returns a concise diagnostic message for e.
func (e Error) Error() string {
	switch e {
	case ErrOverflow:
		return "fixed decimal: overflow"
	case ErrExponentRange:
		return "fixed decimal: exponent out of range"
	case ErrDivisionByZero:
		return "fixed decimal: division by zero"
	case ErrDivisionUndefined:
		return "fixed decimal: division undefined"
	case ErrInexact:
		return "fixed decimal: inexact"
	case ErrConversionSyntax:
		return "fixed decimal: conversion syntax"
	case ErrInvalidOperation:
		return "fixed decimal: invalid operation"
	default:
		return "fixed decimal: unknown error"
	}
}

func makeMeta(exp int32, neg bool) uint64 {
	m := uint64(uint32(exp))
	if neg {
		m |= signBit
	}
	return m
}

// Dec64 is a pointer-free (noscan) 16-byte fixed-width decimal value holding
// an unsigned 64-bit magnitude (up to 19 full decimal digits, max 2^64-1) and
// a signed int32 base-ten exponent. Its zero value is 0E0. Zero is always
// unsigned.
type Dec64 struct {
	mag  uint64
	meta uint64 // bits 0..31: uint32(exp); bit 63: negative sign (0 when mag == 0)
}

// New64 constructs coeff * 10^exp as a Dec64. Zero is unsigned.
func New64(coeff int64, exp int32) Dec64 {
	if coeff < 0 {
		return Dec64{mag: -uint64(coeff), meta: uint64(uint32(exp)) | signBit}
	}
	return Dec64{mag: uint64(coeff), meta: uint64(uint32(exp))}
}

// FromParts64 constructs a Dec64 from an unsigned magnitude, exponent, and
// sign. Zero always clears the negative sign.
func FromParts64(mag uint64, exp int32, neg bool) Dec64 {
	if mag == 0 {
		return Dec64{meta: uint64(uint32(exp))}
	}
	return Dec64{mag: mag, meta: makeMeta(exp, neg)}
}

// FromInt64 constructs an exact Dec64 with value v at exponent 0.
func FromInt64(v int64) Dec64 {
	return New64(v, 0)
}

// FromUint64 constructs an exact non-negative Dec64 with value v at exponent 0.
func FromUint64(v uint64) Dec64 {
	return Dec64{mag: v}
}

// Parts returns the unsigned magnitude, stored exponent, and negative sign of d.
func (d Dec64) Parts() (mag uint64, exp int32, neg bool) {
	return d.mag, int32(d.meta), d.meta&signBit != 0
}

// Exponent returns the stored base-ten exponent of d.
func (d Dec64) Exponent() int32 { return int32(d.meta) }

// IsZero reports whether d == 0.
func (d Dec64) IsZero() bool { return d.mag == 0 }

// IsNegative reports whether d < 0.
func (d Dec64) IsNegative() bool { return d.meta&signBit != 0 }

// IsPositive reports whether d > 0.
func (d Dec64) IsPositive() bool { return d.mag != 0 && d.meta&signBit == 0 }

// Sign returns -1 if d < 0, 0 if d == 0, and +1 if d > 0.
func (d Dec64) Sign() int {
	if d.mag == 0 {
		return 0
	}
	if d.meta&signBit != 0 {
		return -1
	}
	return 1
}

// Neg returns -d, preserving the exponent. Zero remains unsigned.
func (d Dec64) Neg() Dec64 {
	if d.mag == 0 {
		return d
	}
	return Dec64{mag: d.mag, meta: d.meta ^ signBit}
}

// Abs returns |d|, preserving the exponent.
func (d Dec64) Abs() Dec64 {
	return Dec64{mag: d.mag, meta: d.meta &^ signBit}
}

// To128 widens d losslessly to a Dec128 with identical magnitude, exponent, and sign.
func (d Dec64) To128() Dec128 {
	return Dec128{words: arith.Uint128{Lo: d.mag}, meta: d.meta}
}

// Reduce returns d with all trailing decimal zeros stripped from its magnitude
// (without exceeding math.MaxInt32). Any zero reduces to canonical 0E0.
func (d Dec64) Reduce() Dec64 {
	if d.mag == 0 {
		return Dec64{}
	}
	exp := int32(d.meta)
	maxStrip := int64(math.MaxInt32) - int64(exp)
	limit := arith.MaxPow10Word
	if maxStrip < int64(limit) {
		limit = int(maxStrip)
	}
	mag, stripped := arith.StripTrailingZeros10Word(d.mag, limit)
	return Dec64{mag: mag, meta: makeMeta(exp+int32(stripped), d.meta&signBit != 0)}
}

// Compare compares d and other numerically (ignoring cohort differences) and
// returns -1 if d < other, 0 if d == other, or +1 if d > other.
func (d Dec64) Compare(other Dec64) int {
	if d.meta == other.meta {
		if d.mag == other.mag {
			return 0
		}
		if (d.mag < other.mag) != (d.meta&signBit != 0) {
			return -1
		}
		return 1
	}
	return compareDec64Slow(d, other)
}

func compareDec64Slow(a, b Dec64) int {
	sa, sb := a.Sign(), b.Sign()
	if sa != sb {
		if sa < sb {
			return -1
		}
		return 1
	}
	if sa == 0 {
		return 0
	}
	ea, eb := int64(a.Exponent()), int64(b.Exponent())
	da := arith.Digits10Word(a.mag)
	db := arith.Digits10Word(b.mag)
	adjA := ea + int64(da) - 1
	adjB := eb + int64(db) - 1
	var cmp int
	switch {
	case adjA < adjB:
		cmp = -1
	case adjA > adjB:
		cmp = 1
	case ea > eb:
		// adjA == adjB guarantees 1 <= ea-eb <= 19.
		scaled := arith.Mul64x64(a.mag, arith.Pow10Word(int(ea-eb)))
		cmp = scaled.Cmp(arith.Uint128{Lo: b.mag})
	case eb > ea:
		scaled := arith.Mul64x64(b.mag, arith.Pow10Word(int(eb-ea)))
		cmp = (arith.Uint128{Lo: a.mag}).Cmp(scaled)
	default:
		if a.mag < b.mag {
			cmp = -1
		} else if a.mag > b.mag {
			cmp = 1
		}
	}
	if sa < 0 {
		return -cmp
	}
	return cmp
}

// Equal reports whether d and other represent the same mathematical value,
// ignoring exponent/cohort differences (e.g. 1.0 == 1.00).
func (d Dec64) Equal(other Dec64) bool {
	return d.Compare(other) == 0
}

// Dec128 is a pointer-free (noscan) 24-byte fixed-width decimal value holding
// an unsigned 128-bit magnitude (up to 38 full decimal digits, max 2^128-1)
// and a signed int32 base-ten exponent. Its zero value is 0E0. Zero is always
// unsigned.
type Dec128 struct {
	words arith.Uint128
	meta  uint64 // bits 0..31: uint32(exp); bit 63: negative sign (0 when words.IsZero())
}

// New128 constructs a Dec128 from unsigned low/high 64-bit magnitude words,
// exponent, and sign. Zero always clears the negative sign.
func New128(lo, hi uint64, exp int32, neg bool) Dec128 {
	return FromUint128(arith.Uint128{Lo: lo, Hi: hi}, exp, neg)
}

// FromUint128 constructs a Dec128 from an unsigned Uint128 magnitude, exponent,
// and sign. Zero always clears the negative sign.
func FromUint128(w arith.Uint128, exp int32, neg bool) Dec128 {
	if w.IsZero() {
		return Dec128{meta: uint64(uint32(exp))}
	}
	return Dec128{words: w, meta: makeMeta(exp, neg)}
}

// Parts returns the unsigned 128-bit magnitude, stored exponent, and negative sign of d.
func (d Dec128) Parts() (w arith.Uint128, exp int32, neg bool) {
	return d.words, int32(d.meta), d.meta&signBit != 0
}

// Exponent returns the stored base-ten exponent of d.
func (d Dec128) Exponent() int32 { return int32(d.meta) }

// IsZero reports whether d == 0.
func (d Dec128) IsZero() bool { return d.words.IsZero() }

// IsNegative reports whether d < 0.
func (d Dec128) IsNegative() bool { return d.meta&signBit != 0 }

// IsPositive reports whether d > 0.
func (d Dec128) IsPositive() bool { return !d.words.IsZero() && d.meta&signBit == 0 }

// Sign returns -1 if d < 0, 0 if d == 0, and +1 if d > 0.
func (d Dec128) Sign() int {
	if d.words.IsZero() {
		return 0
	}
	if d.meta&signBit != 0 {
		return -1
	}
	return 1
}

// Neg returns -d, preserving the exponent. Zero remains unsigned.
func (d Dec128) Neg() Dec128 {
	if d.words.IsZero() {
		return d
	}
	return Dec128{words: d.words, meta: d.meta ^ signBit}
}

// Abs returns |d|, preserving the exponent.
func (d Dec128) Abs() Dec128 {
	return Dec128{words: d.words, meta: d.meta &^ signBit}
}

// To64 narrows d to a Dec64 preserving its exact cohort when the magnitude
// fits in uint64 (words.Hi == 0). Otherwise it returns (Dec64{}, false).
func (d Dec128) To64() (Dec64, bool) {
	if d.words.Hi != 0 {
		return Dec64{}, false
	}
	return Dec64{mag: d.words.Lo, meta: d.meta}, true
}

// Reduce returns d with all trailing decimal zeros stripped from its magnitude
// (without exceeding math.MaxInt32). Any zero reduces to canonical 0E0.
func (d Dec128) Reduce() Dec128 {
	if d.words.IsZero() {
		return Dec128{}
	}
	exp := int32(d.meta)
	maxStrip := int64(math.MaxInt32) - int64(exp)
	limit := arith.MaxPow10Uint128
	if maxStrip < int64(limit) {
		limit = int(maxStrip)
	}
	w, stripped := stripTrailingZeros10Uint128(d.words, limit)
	return Dec128{words: w, meta: makeMeta(exp+int32(stripped), d.meta&signBit != 0)}
}

func trailingZeros2Uint128(w arith.Uint128) int {
	if w.Lo != 0 {
		return bits.TrailingZeros64(w.Lo)
	}
	return 64 + bits.TrailingZeros64(w.Hi)
}

func stripTrailingZeros10Uint128(w arith.Uint128, limit int) (arith.Uint128, int) {
	if w.IsZero() || limit <= 0 {
		return w, 0
	}
	if w.Hi == 0 {
		lo, n := arith.StripTrailingZeros10Word(w.Lo, limit)
		return arith.Uint128{Lo: lo}, n
	}
	if w.Lo&1 != 0 {
		return w, 0
	}
	stripped := 0
	for w.Hi != 0 && limit >= arith.MaxPow10Word {
		if trailingZeros2Uint128(w) < arith.MaxPow10Word {
			break
		}
		q, r := arith.DivPow10Uint128(w, arith.MaxPow10Word)
		if r != 0 {
			break
		}
		w = q
		limit -= arith.MaxPow10Word
		stripped += arith.MaxPow10Word
	}
	if w.Hi == 0 {
		lo, n := arith.StripTrailingZeros10Word(w.Lo, limit)
		return arith.Uint128{Lo: lo}, stripped + n
	}
	tz := trailingZeros2Uint128(w)
	for _, step := range [5]int{16, 8, 4, 2, 1} {
		if tz >= step && limit >= step {
			q, r := arith.DivPow10Uint128(w, step)
			if r == 0 {
				w = q
				tz -= step
				limit -= step
				stripped += step
				if w.Hi == 0 {
					lo, n := arith.StripTrailingZeros10Word(w.Lo, limit)
					return arith.Uint128{Lo: lo}, stripped + n
				}
			}
		}
	}
	return w, stripped
}

// Compare compares d and other numerically (ignoring cohort differences) and
// returns -1 if d < other, 0 if d == other, or +1 if d > other.
func (d Dec128) Compare(other Dec128) int {
	if d.meta == other.meta {
		cmp := d.words.Cmp(other.words)
		if d.meta&signBit != 0 {
			return -cmp
		}
		return cmp
	}
	return compareDec128Slow(d, other)
}

func compareDec128Slow(a, b Dec128) int {
	sa, sb := a.Sign(), b.Sign()
	if sa != sb {
		if sa < sb {
			return -1
		}
		return 1
	}
	if sa == 0 {
		return 0
	}
	ea, eb := int64(a.Exponent()), int64(b.Exponent())
	da := a.words.Digits10()
	db := b.words.Digits10()
	adjA := ea + int64(da) - 1
	adjB := eb + int64(db) - 1
	var cmp int
	switch {
	case adjA < adjB:
		cmp = -1
	case adjA > adjB:
		cmp = 1
	case ea > eb:
		// adjA == adjB guarantees 1 <= ea-eb <= 38.
		scaled := arith.Mul128(a.words, arith.Pow10Uint128(int(ea-eb)))
		cmp = scaled.Cmp(arith.Uint256{b.words.Lo, b.words.Hi, 0, 0})
	case eb > ea:
		scaled := arith.Mul128(b.words, arith.Pow10Uint128(int(eb-ea)))
		cmp = (arith.Uint256{a.words.Lo, a.words.Hi, 0, 0}).Cmp(scaled)
	default:
		cmp = a.words.Cmp(b.words)
	}
	if sa < 0 {
		return -cmp
	}
	return cmp
}

// Equal reports whether d and other represent the same mathematical value,
// ignoring exponent/cohort differences (e.g. 1.0 == 1.00).
func (d Dec128) Equal(other Dec128) bool {
	return d.Compare(other) == 0
}

// NullDec64 is a pointer-free (noscan) 24-byte nullable Dec64.
type NullDec64 struct {
	Dec64 Dec64
	Valid bool
}

// Null64Of wraps d as a valid (non-null) NullDec64.
func Null64Of(d Dec64) NullDec64 {
	return NullDec64{Dec64: d, Valid: true}
}

// NullDec128 is a pointer-free (noscan) 32-byte nullable Dec128.
type NullDec128 struct {
	Dec128 Dec128
	Valid  bool
}

// Null128Of wraps d as a valid (non-null) NullDec128.
func Null128Of(d Dec128) NullDec128 {
	return NullDec128{Dec128: d, Valid: true}
}
