// SPDX-License-Identifier: Apache-2.0

package decimal

import "github.com/0xCarbon/decimal/core/limbs"

// fillMultiply writes the base-10^18 product of a and b into zeroed out.
// It returns false if a nonzero limb falls past len(out).
func fillMultiply(out []uint64, a, b *coefficientView) bool {
	return limbs.Mul(out, a.limbs(), b.limbs())
}

// fillMultiplyScalar is single-buffer base-10^18 schoolbook multiplication,
// retained as the differential reference kernel for tests.
func fillMultiplyScalar(out []uint64, a, b *coefficientView) bool {
	return limbs.MulScalar(out, a.limbs(), b.limbs())
}
