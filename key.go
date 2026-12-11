// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"encoding/binary"
	"math"

	"github.com/0xCarbon/decimal/core/arith"
)

// Key is a comparable canonical value representing a Decimal's exact numeric
// value independent of cohort scale. Two Decimals are numerically equal if and
// only if their Keys are equal:
//
//	a.Equal(b)  <=>  a.Key() == b.Key()
//
// Key is natively comparable with == and != and usable directly as a Go map
// key (map[decimal.Key]V) with zero heap allocations for all inline values
// (up to 38 significant digits), while Decimal itself remains non-comparable
// to prevent accidental cohort-sensitive == comparisons.
type Key struct {
	words uint128
	meta  signExponent
	slow  string
}

// Key returns the canonical comparable map key for d.
// All zeros (0, -0, 0.00, 0E+100) map to the zero Key{}.
// Inline values produce a Key with zero heap allocations.
func (d Decimal) Key() Key {
	if d.slow == nil {
		if d.words.hi == 0 {
			w := d.words.lo
			if w == 0 {
				return Key{}
			}
			exp := d.exponent()
			if w&1 == 0 && exp != math.MaxInt32 {
				if q := (w >> 1) * inv5Pow1; q <= maxDiv10 {
					w, exp = q, exp+1
					if w&1 == 0 && exp != math.MaxInt32 {
						if q2 := (w >> 1) * inv5Pow1; q2 <= maxDiv10 {
							w, exp = q2, exp+1
							if w&1 == 0 && exp != math.MaxInt32 {
								budget := int(min(int64(math.MaxInt32)-int64(exp), 19))
								var stripped int
								w, stripped = arith.StripTrailingZeros10Word(w, budget)
								exp += int32(stripped)
							}
						}
					}
				}
			}
			return Key{words: uint128{lo: w}, meta: packSignExponent(exp, d.negative())}
		}
		w, exp, neg := inlineCanonical(d)
		return Key{words: w, meta: packSignExponent(exp, neg)}
	}
	return keySlow(d)
}

//go:noinline
func keySlow(d Decimal) Key {
	v := coefficientViewOf(d)
	k := removableZeros(&v, d.exponent())
	q, r := int(k/decimalLimbDigits), int(k%decimalLimbDigits)
	count := reducedLimbCount(&v, q, r)
	exp := int32(int64(d.exponent()) + int64(k))
	neg := d.negative()
	if count <= 3 {
		var scratch [3]uint64
		reducedFill(scratch[:count], &v, q, r)
		if inline, ok := publishInline(scratch[:count], exp, neg); ok {
			return Key{words: inline.words, meta: packSignExponent(exp, neg)}
		}
	}
	buf := make([]byte, count*8)
	cursor := newReducedCursor(&v, q, r)
	for i := range count {
		limb, _ := cursor.next()
		binary.BigEndian.PutUint64(buf[i*8:], limb)
	}
	return Key{meta: packSignExponent(exp, neg), slow: string(buf)}
}
