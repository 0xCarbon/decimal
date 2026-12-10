// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math/big"
	"math/rand"
	"slices"
	"testing"
)

// TestContextMulStreamCarrySplitMatchesBigOracle pins the product stream's
// 192-bit carry split to math/big base-10^18 product limbs over random
// coefficients and all-(10^18-1) limbs whose columns exceed 2^128.
func TestContextMulStreamCarrySplitMatchesBigOracle(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(20261032))
	base := new(big.Int).SetUint64(decimalLimbBase)
	two128 := new(big.Int).Lsh(big.NewInt(1), 128)
	toBig := func(limbs []uint64) *big.Int {
		x := new(big.Int)
		for _, limb := range slices.Backward(limbs) {
			x.Mul(x, base)
			x.Add(x, new(big.Int).SetUint64(limb))
		}
		return x
	}
	var twoWord, threeWord int
	for i := range 1500 {
		na, nb := 1+rng.Intn(40), 1+rng.Intn(40)
		if i%30 == 0 {
			na, nb = 360, 360
		}
		a, b := make([]uint64, na), make([]uint64, nb)
		for j := range a {
			a[j] = uint64(rng.Int63n(int64(decimalLimbBase)))
			if i%3 == 0 {
				a[j] = decimalLimbBase - 1
			}
		}
		for j := range b {
			b[j] = uint64(rng.Int63n(int64(decimalLimbBase)))
			if i%3 == 0 {
				b[j] = decimalLimbBase - 1
			}
		}
		a[na-1] = max(a[na-1], 1)
		b[nb-1] = max(b[nb-1], 1)
		p := contextPlan{mul: true}
		p.a.slow, p.a.count = a, na
		p.b.slow, p.b.count = b, nb
		product := new(big.Int).Mul(toBig(a), toBig(b))
		stream := contextGroupStream{plan: &p}
		for index := range na + nb {
			got, ok := stream.next()
			if !ok {
				t.Fatalf("stream refused %dx%d limbs at group %d", na, nb, index)
			}
			digit := new(big.Int)
			product.QuoRem(product, base, digit)
			if got != digit.Uint64() {
				t.Fatalf("group %d of %dx%d product = %d, oracle %d", index, na, nb, got, digit)
			}
			if na >= 360 && i%3 == 0 {
				threeWord++
			} else {
				twoWord++
			}
		}
		if product.Sign() != 0 || stream.carryHi != 0 || stream.carryLo != 0 {
			t.Fatalf("%dx%d product stream left carry %d:%d", na, nb, stream.carryHi, stream.carryLo)
		}
	}
	_ = two128
	if twoWord < 20_000 || threeWord < 1_000 {
		t.Fatalf("vacuous column coverage: two-word %d, three-word %d", twoWord, threeWord)
	}
}
