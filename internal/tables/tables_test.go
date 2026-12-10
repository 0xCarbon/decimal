// SPDX-License-Identifier: Apache-2.0

package tables

import (
	"math/big"
	"testing"
)

func TestFloat64PowersTable(t *testing.T) {
	t.Parallel()
	five := big.NewInt(5)
	for q := int64(Float64TableMin); q <= Float64TableMax; q++ {
		entry := Float64Power(int(q - Float64TableMin))
		m := new(big.Int).Lsh(new(big.Int).SetUint64(entry[0]), 64)
		m.Or(m, new(big.Int).SetUint64(entry[1]))
		if m.BitLen() != 128 || entry[0] == ^uint64(0) && entry[1] == ^uint64(0) {
			t.Fatalf("5^%d: M = %x is not a wrap-free 128-bit value", q, m)
		}
		// Compute s = floor(q * log2(5)) - 127 cleanly via bit lengths.
		var s int64
		if q >= 0 {
			p := new(big.Int).Exp(five, big.NewInt(q), nil)
			s = int64(p.BitLen()) - 128
		} else {
			d := new(big.Int).Exp(five, big.NewInt(-q), nil)
			k := d.BitLen() + 127
			n := new(big.Int).Lsh(big.NewInt(1), uint(k))
			quo := new(big.Int).Quo(n, d)
			if quo.BitLen() < 128 {
				k++
			}
			s = -int64(k)
		}

		left := big.NewInt(1)
		lowSide := new(big.Int).Set(m)
		highSide := new(big.Int).Add(m, big.NewInt(1))
		if q >= 0 {
			left.Exp(five, big.NewInt(q), nil)
		} else {
			p := new(big.Int).Exp(five, big.NewInt(-q), nil)
			lowSide.Mul(lowSide, p)
			highSide.Mul(highSide, p)
		}
		if s >= 0 {
			lowSide.Lsh(lowSide, uint(s))
			highSide.Lsh(highSide, uint(s))
		} else {
			left.Lsh(left, uint(-s))
		}
		if left.Cmp(lowSide) < 0 || left.Cmp(highSide) >= 0 {
			t.Fatalf("5^%d outside [M, M+1)*2^%d", q, s)
		}
	}
}

func TestFloat64DyadicLimbsTable(t *testing.T) {
	t.Parallel()
	billion := big.NewInt(1_000_000_000)
	checkPower := func(powerIdx int, base, exp int64) {
		start, end := Float64DyadicRange(powerIdx)
		if start != int(Float64DyadicOffset(powerIdx)) || end != int(Float64DyadicOffset(powerIdx+1)) {
			t.Fatalf("power=%d: range (%d,%d) disagrees with offsets", powerIdx, start, end)
		}
		if start >= end {
			t.Fatalf("power=%d: empty range [%d,%d)", powerIdx, start, end)
		}
		got := new(big.Int)
		for i := end - 1; i >= start; i-- {
			got.Mul(got, billion)
			got.Add(got, new(big.Int).SetUint64(uint64(Float64DyadicLimb(i))))
		}
		want := new(big.Int).Exp(big.NewInt(base), big.NewInt(exp), nil)
		if got.Cmp(want) != 0 {
			t.Fatalf("power=%d (%d^%d): got %s, want %s", powerIdx, base, exp, got, want)
		}
	}
	for j := int64(0); j < Float64TwoPowers; j++ {
		checkPower(int(j), 5, 13*j)
	}
	for j := int64(0); j < Float64DyadicOffsetsLen-1-Float64TwoPowers; j++ {
		checkPower(Float64TwoPowers+int(j), 2, 29*j)
	}
}
