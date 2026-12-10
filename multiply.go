// SPDX-License-Identifier: Apache-2.0

package decimal

import "github.com/0xCarbon/decimal/core/limbs"

// fillMultiply writes the base-10^18 product of a and b into zeroed out.
// It returns false if a nonzero limb falls past len(out).
func fillMultiply(out []uint64, a, b *coefficientView) bool {
	as, bs := a.limbs(), b.limbs()
	if a == b || (len(as) == len(bs) && len(as) > 0 && &as[0] == &bs[0]) {
		return limbs.FillSquare(out, as)
	}
	return limbs.Mul(out, as, bs)
}

// fillMultiplyWithScratch is fillMultiply with an optional caller-supplied
// scratch buffer to avoid heap allocations for large subquadratic products.
func fillMultiplyWithScratch(out []uint64, a, b *coefficientView, scratch []uint64) bool {
	as, bs := a.limbs(), b.limbs()
	if a == b || (len(as) == len(bs) && len(as) > 0 && &as[0] == &bs[0]) {
		return limbs.Sqr(out, as, scratch)
	}
	return limbs.MulWithScratch(out, as, bs, scratch)
}

// fillMultiplyScalar is single-buffer base-10^18 schoolbook multiplication,
// retained as the differential reference kernel for tests.
func fillMultiplyScalar(out []uint64, a, b *coefficientView) bool {
	return limbs.MulScalar(out, a.limbs(), b.limbs())
}
