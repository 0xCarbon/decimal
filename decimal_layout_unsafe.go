// SPDX-License-Identifier: Apache-2.0

//go:build !purego

package decimal

import "github.com/0xCarbon/decimal/internal/unsafeutil"

// Decimal is a finite, immutable decimal coefficient and base-ten exponent.
// Its zero value is zero at exponent zero. It is deliberately non-comparable;
// numeric equality is defined by the Equal method.
//
// Layout (32 bytes, PtrBytes == 8 on 64-bit targets):
//   - slow *uint64 (offset 0..7): points to element 0 of a noscan []uint64
//     slice of little-endian base-10^18 limbs when non-nil.
//   - words uint128 (offset 8..23): inline magnitude below 2^128 when slow == nil.
//   - meta signExponent (offset 24..31): int32 exponent in bits 0..31,
//     29-bit slow limb count in bits 32..60, reduced hint in bit 61,
//     and sign bit in bit 63.
type Decimal struct {
	_     [0]func()
	slow  *uint64
	words uint128
	meta  signExponent
}

// slowHolderBytes is the extra heap object size per slow Decimal beyond its
// noscan []uint64 backing slice (zero under the default unsafe layout).
const slowHolderBytes = 0

func makeSlowDecimal(s []uint64, exponent int32, negative bool) Decimal {
	return Decimal{
		slow: &s[0],
		meta: packSlowMeta(exponent, len(s), negative),
	}
}

func (d Decimal) slowLimbs() []uint64 {
	return unsafeutil.Slice(d.slow, d.meta.slowLen())
}
