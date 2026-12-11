// SPDX-License-Identifier: Apache-2.0

//go:build purego

package decimal

import "math/bits"

// slowHolderBytes is the extra heap object size of slowBacking under purego.
const slowHolderBytes = 3 * (bits.UintSize / 8)

// slowBacking wraps the base-10^18 limb slice under -tags purego so Decimal
// keeps sizeof == 32 and PtrBytes == 8 without using package unsafe.
type slowBacking struct {
	limbs []uint64
}

// Decimal is a finite, immutable decimal coefficient and base-ten exponent.
// Its zero value is zero at exponent zero. It is deliberately non-comparable;
// numeric equality is defined by the Equal method.
type Decimal struct {
	_     [0]func()
	slow  *slowBacking
	words uint128
	meta  signExponent
}

func makeSlowDecimal(s []uint64, exponent int32, negative bool) Decimal {
	return Decimal{
		slow: &slowBacking{limbs: s},
		meta: packSlowMeta(exponent, len(s), negative),
	}
}

func (d Decimal) slowLimbs() []uint64 {
	if d.slow == nil {
		return nil
	}
	return d.slow.limbs
}
