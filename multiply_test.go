// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"fmt"
	"math/big"
	randv2 "math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// bigFromLimbs is the math/big value of base-10^18 limbs.
func bigFromLimbs(limbs []uint64) *big.Int {
	var sb strings.Builder
	sb.WriteString("0")
	for _, limb := range slices.Backward(limbs) {
		fmt.Fprintf(&sb, "%018d", limb)
	}
	v, _ := new(big.Int).SetString(sb.String(), 10)
	return v
}

// limbsFromBig returns exactly n base-10^18 limbs of v, or false when v
// needs more.
func limbsFromBig(v *big.Int, n int) ([]uint64, bool) {
	s := v.String()
	out := make([]uint64, n)
	for i := 0; len(s) > 0; i++ {
		cut := max(0, len(s)-18)
		var limb uint64
		for _, ch := range s[cut:] {
			limb = limb*10 + uint64(ch-'0')
		}
		if i >= n {
			if limb != 0 {
				return nil, false
			}
		} else {
			out[i] = limb
		}
		s = s[:cut]
	}
	return out, true
}

// limbView builds the view a multiply caller passes: inline for at most
// three base-10^18 limbs when inline is set, slow otherwise.
func limbView(limbs []uint64, inline bool) coefficientView {
	if inline && len(limbs) <= 3 {
		v := coefficientView{count: len(limbs)}
		copy(v.inline[:], limbs)
		return v
	}
	return coefficientView{slow: limbs, count: len(limbs)}
}

// TestFillMultiplyMatchesScalarAndBig pins fillMultiply (Comba, Karatsuba,
// wide Karatsuba, and streaming) to fillMultiplyScalar and math/big across
// small, rectangular, all-nines, sparse, random, and >2^128-column shapes.
func TestFillMultiplyMatchesScalarAndBig(t *testing.T) {
	t.Parallel()
	r := randv2.New(randv2.NewPCG(60, 3))
	nines := func(n int) []uint64 {
		s := make([]uint64, n)
		for i := range s {
			s[i] = decimalLimbBase - 1
		}
		return s
	}
	random := func(n int) []uint64 {
		s := make([]uint64, n)
		for i := range s {
			s[i] = r.Uint64N(decimalLimbBase)
		}
		if s[n-1] == 0 {
			s[n-1] = 1
		}
		return s
	}
	sparse := func(n int) []uint64 {
		s := make([]uint64, n)
		s[n-1] = 1 + r.Uint64N(decimalLimbBase-1)
		if r.IntN(2) == 0 {
			s[0] = decimalLimbBase - 1
		}
		return s
	}
	patterns := []func(int) []uint64{nines, random, sparse}
	compared, wide := 0, 0
	run := func(as, bs []uint64, inline, useBig bool) {
		t.Helper()
		a, b := limbView(as, inline), limbView(bs, inline)
		n := len(as) + len(bs)
		got, scalar := make([]uint64, n), make([]uint64, n)
		okG, okS := fillMultiply(got, &a, &b), fillMultiplyScalar(scalar, &a, &b)
		if !okG || !okS || !slices.Equal(got, scalar) {
			t.Fatalf("%d×%d limbs: mul %v %v, scalar %v %v", len(as), len(bs), okG, got[max(0, n-4):], okS, scalar[max(0, n-4):])
		}
		if useBig {
			want, _ := limbsFromBig(new(big.Int).Mul(bigFromLimbs(as), bigFromLimbs(bs)), n)
			if !slices.Equal(got, want) {
				t.Fatalf("%d×%d limbs: mul differs from math/big", len(as), len(bs))
			}
		}
		// One limb short: both kernels agree on whether the product fits.
		shortG, shortS := make([]uint64, n-1), make([]uint64, n-1)
		okG, okS = fillMultiply(shortG, &a, &b), fillMultiplyScalar(shortS, &a, &b)
		fits := got[n-1] == 0
		if okG != fits || okS != fits || (fits && !slices.Equal(shortG, got[:n-1])) {
			t.Fatalf("%d×%d limbs, short out: mul %v scalar %v, product fits %v", len(as), len(bs), okG, okS, fits)
		}
		compared++
		if min(len(as), len(bs)) >= 340 && as[0] == decimalLimbBase-1 && bs[0] == decimalLimbBase-1 {
			wide++ // ≥ 340 limb products near 10^36: column sum passes 2^128
		}
	}
	for na := 1; na <= 9; na++ {
		for nb := 1; nb <= 9; nb++ {
			for _, pa := range patterns {
				for _, pb := range patterns {
					run(pa(na), pb(nb), true, true)
					run(pa(na), pb(nb), false, false)
				}
			}
		}
	}
	for range 120 {
		na, nb := 1+r.IntN(40), 1+r.IntN(40)
		run(random(na), random(nb), false, true)
	}
	for _, shape := range [][2]int{
		{18, 18}, {19, 19}, {32, 32}, {33, 33}, {64, 64}, {65, 65},
		{100, 100}, {128, 128}, {256, 256}, {350, 350}, {512, 512}, {513, 513},
		{513, 50}, {1000, 1000}, {1, 600},
	} {
		run(nines(shape[0]), nines(shape[1]), false, shape[0] <= 200)
		run(random(shape[0]), random(shape[1]), false, shape[0] <= 200)
	}
	if compared < 1500 || wide < 2 {
		t.Fatalf("vacuous: %d comparisons, %d with columns past 2^128", compared, wide)
	}
}

// BenchmarkMultiplyKernels times fillMultiply vs fillMultiplyScalar across
// square and unbalanced base-10^18 shapes.
func BenchmarkMultiplyKernels(b *testing.B) {
	r := randv2.New(randv2.NewPCG(60, 5))
	random := func(n int) []uint64 {
		s := make([]uint64, n)
		for i := range s {
			s[i] = r.Uint64N(decimalLimbBase)
		}
		return s
	}
	shapes := [][2]int{{3, 3}, {6, 6}, {17, 17}, {56, 56}, {56, 2}, {500, 500}}
	for _, shape := range shapes {
		a, v := limbView(random(shape[0]), true), limbView(random(shape[1]), true)
		out := make([]uint64, shape[0]+shape[1])
		for _, kernel := range []struct {
			name string
			fill func([]uint64, *coefficientView, *coefficientView) bool
		}{{"scalar", fillMultiplyScalar}, {"mul", fillMultiply}} {
			b.Run(fmt.Sprintf("%dx%d/%s", shape[0], shape[1], kernel.name), func(b *testing.B) {
				for b.Loop() {
					clear(out)
					kernel.fill(out, &a, &v)
				}
			})
		}
	}
}
