// SPDX-License-Identifier: Apache-2.0

package fixed

import (
	"math/bits"

	"github.com/0xCarbon/decimal/core/arith"
)

const flagNegative uint32 = 1

// Dec64 is a pointer-free (noscan) 16-byte fixed-width decimal value holding
// an unsigned 64-bit coefficient (up to 19 full decimal digits, max 2^64-1)
// and a signed int32 base-ten exponent. Its zero value is 0E0.
type Dec64 struct {
	coeff uint64
	exp   int32
	flags uint32
}

// NewDec64 constructs coefficient * 10^exponent as a Dec64. Zero is unsigned.
func NewDec64(coefficient int64, exponent int32) Dec64 {
	mag := uint64(coefficient)
	var flags uint32
	if coefficient < 0 {
		mag = -mag
		flags = flagNegative
	}
	return Dec64{coeff: mag, exp: exponent, flags: flags}
}

// Dec64FromParts constructs a Dec64 from an unsigned magnitude, exponent, and
// sign. Zero always clears the negative flag.
func Dec64FromParts(magnitude uint64, exponent int32, negative bool) Dec64 {
	var flags uint32
	if negative && magnitude != 0 {
		flags = flagNegative
	}
	return Dec64{coeff: magnitude, exp: exponent, flags: flags}
}

// Coeff returns the unsigned coefficient magnitude.
func (d Dec64) Coeff() uint64 { return d.coeff }

// Exponent returns the stored base-ten exponent.
func (d Dec64) Exponent() int32 { return d.exp }

// IsNegative reports whether d is strictly less than zero.
func (d Dec64) IsNegative() bool { return d.flags&flagNegative != 0 }

// IsZero reports whether d == 0.
func (d Dec64) IsZero() bool { return d.coeff == 0 }

// Dec128 widens d losslessly to a Dec128.
func (d Dec64) Dec128() Dec128 {
	return Dec128{words: arith.Uint128{Lo: d.coeff}, exp: d.exp, flags: d.flags}
}

// Dec128 is a pointer-free (noscan) 24-byte fixed-width decimal value holding
// an unsigned 128-bit coefficient (up to 38 full decimal digits, max 2^128-1)
// and a signed int32 base-ten exponent. Its zero value is 0E0.
type Dec128 struct {
	words arith.Uint128
	exp   int32
	flags uint32
}

// NewDec128 constructs a Dec128 from a signed two's-complement 128-bit
// coefficient (hi, lo) and base-ten exponent. Zero is unsigned.
func NewDec128(hi int64, lo uint64, exponent int32) Dec128 {
	high := uint64(hi)
	var flags uint32
	if hi < 0 {
		var borrow uint64
		lo, borrow = bits.Sub64(0, lo, 0)
		high, _ = bits.Sub64(0, high, borrow)
		flags = flagNegative
	}
	if high|lo == 0 {
		return Dec128{exp: exponent}
	}
	return Dec128{words: arith.Uint128{Lo: lo, Hi: high}, exp: exponent, flags: flags}
}

// Dec128FromParts constructs a Dec128 from an unsigned Uint128 magnitude,
// exponent, and sign. Zero always clears the negative flag.
func Dec128FromParts(words arith.Uint128, exponent int32, negative bool) Dec128 {
	var flags uint32
	if negative && !words.IsZero() {
		flags = flagNegative
	}
	return Dec128{words: words, exp: exponent, flags: flags}
}

// Words returns the unsigned 128-bit coefficient magnitude.
func (d Dec128) Words() arith.Uint128 { return d.words }

// Exponent returns the stored base-ten exponent.
func (d Dec128) Exponent() int32 { return d.exp }

// IsNegative reports whether d is strictly less than zero.
func (d Dec128) IsNegative() bool { return d.flags&flagNegative != 0 }

// IsZero reports whether d == 0.
func (d Dec128) IsZero() bool { return d.words.IsZero() }

// NullDec64 is a pointer-free nullable Dec64.
type NullDec64 struct {
	Dec64 Dec64
	Valid bool
}

// NullDec128 is a pointer-free nullable Dec128.
type NullDec128 struct {
	Dec128 Dec128
	Valid  bool
}
