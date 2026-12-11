// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/fixed"
)

// ToFixed64 converts d to a pointer-free fixed.Dec64 preserving its exact
// cohort (magnitude, exponent, and sign) when d's stored coefficient fits in
// uint64. Otherwise it returns (fixed.Dec64{}, false). It performs zero
// allocations.
func ToFixed64(d Decimal) (fixed.Dec64, bool) {
	if d.slow != nil || d.words.hi != 0 {
		return fixed.Dec64{}, false
	}
	return fixed.FromParts64(d.words.lo, int32(d.meta), int64(d.meta) < 0), true
}

// ToFixed128 converts d to a pointer-free fixed.Dec128 preserving its exact
// cohort (magnitude, exponent, and sign) when d's stored coefficient fits in
// uint128. Otherwise it returns (fixed.Dec128{}, false). It performs zero
// allocations.
func ToFixed128(d Decimal) (fixed.Dec128, bool) {
	if d.slow != nil {
		return fixed.Dec128{}, false
	}
	return fixed.FromUint128(arith.Uint128{Lo: d.words.lo, Hi: d.words.hi}, int32(d.meta), int64(d.meta) < 0), true
}

// FromFixed64 converts a fixed.Dec64 losslessly into a Decimal, preserving its
// exact magnitude, exponent, and sign with zero allocations.
func FromFixed64(v fixed.Dec64) Decimal {
	mag, exp, neg := v.Parts()
	return inlineDecimal(uint128{lo: mag}, exp, neg)
}

// FromFixed128 converts a fixed.Dec128 losslessly into a Decimal, preserving
// its exact magnitude, exponent, and sign with zero allocations.
func FromFixed128(v fixed.Dec128) Decimal {
	w, exp, neg := v.Parts()
	return inlineDecimal(uint128{lo: w.Lo, hi: w.Hi}, exp, neg)
}
