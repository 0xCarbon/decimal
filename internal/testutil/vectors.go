// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"math/rand/v2"
	"strconv"
	"strings"
)

// BoundaryDecimalStrings returns a fresh slice of boundary decimal literals
// spanning zero cohorts, 1-word (19d), 2-word (38d), 39d slow transition,
// 82d multi-limb transition, and extreme exponents.
func BoundaryDecimalStrings() []string {
	return []string{
		"0",
		"-0",
		"0.00",
		"0E+10",
		"0E-10",
		"1",
		"-1",
		"0.5",
		"-0.5",
		"12345.67",
		"9999999999999999999",                    // 19 nines (1-word max ~uint64)
		"18446744073709551615",                   // MaxUint64
		"18446744073709551616",                   // MaxUint64 + 1 (2-word inline)
		"99999999999999999999999999999999999999", // 38 nines (Decimal128/inline boundary)
		"340282366920938463463374607431768211455", // MaxUint128
		"340282366920938463463374607431768211456", // MaxUint128 + 1 (slow transition)
		strings.Repeat("9", 82) + ".01",           // > 81 digits slow-limbs
		"1E+1000",
		"1E-1000",
		"-9.999999999999999999999999999999999E+6144",
	}
}

// RandomDecimalStrings deterministically generates count valid decimal literals
// with 1..maxDigits significant digits using a PCG generator seeded by seed.
func RandomDecimalStrings(seed uint64, count, maxDigits int) []string {
	if count <= 0 {
		return nil
	}
	if maxDigits < 1 {
		maxDigits = 1
	}
	rng := rand.New(rand.NewPCG(seed, seed^0x9E3779B97F4A7C15))
	out := make([]string, count)
	var b strings.Builder
	for i := range count {
		b.Reset()
		if rng.IntN(2) == 1 {
			b.WriteByte('-')
		}
		n := 1 + rng.IntN(maxDigits)
		for j := range n {
			if j == 0 && n > 1 {
				b.WriteByte(byte('1' + rng.IntN(9)))
			} else {
				b.WriteByte(byte('0' + rng.IntN(10)))
			}
		}
		exp := rng.IntN(41) - 20
		if exp != 0 {
			b.WriteByte('E')
			b.WriteString(strconv.Itoa(exp))
		}
		out[i] = b.String()
	}
	return out
}
