// SPDX-License-Identifier: Apache-2.0

package arith_test

import (
	"math"
	"math/big"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
)

func TestRoundingModeStringAndValid(t *testing.T) {
	t.Parallel()
	names := []struct {
		mode arith.RoundingMode
		want string
	}{
		{arith.TiesToEven, "TiesToEven"},
		{arith.TiesAwayFromZero, "TiesAwayFromZero"},
		{arith.TiesTowardZero, "TiesTowardZero"},
		{arith.TowardZero, "TowardZero"},
		{arith.AwayFromZero, "AwayFromZero"},
		{arith.TowardPositiveInfinity, "TowardPositiveInfinity"},
		{arith.TowardNegativeInfinity, "TowardNegativeInfinity"},
		{arith.Exact, "Exact"},
	}
	for _, tc := range names {
		if !tc.mode.Valid() {
			t.Fatalf("mode %d expected valid", tc.mode)
		}
		if got := tc.mode.String(); got != tc.want {
			t.Fatalf("mode %d String() = %q, want %q", tc.mode, got, tc.want)
		}
	}
	bad := arith.RoundingMode(99)
	if bad.Valid() {
		t.Fatal("mode 99 should be invalid")
	}
	if got := bad.String(); got != "RoundingMode(99)" {
		t.Fatalf("bad mode String() = %q, want RoundingMode(99)", got)
	}
}

func TestRoundingModeIncrement(t *testing.T) {
	t.Parallel()
	type expect struct {
		mode arith.RoundingMode
		neg  bool
		odd  bool
		half arith.HalfClass
		want bool
	}
	cases := []expect{
		// Exact never rounds up regardless of mode.
		{arith.AwayFromZero, false, true, arith.HalfExact, false},
		{arith.TowardPositiveInfinity, false, false, arith.HalfExact, false},
		// TiesToEven
		{arith.TiesToEven, false, false, arith.HalfBelow, false},
		{arith.TiesToEven, false, false, arith.HalfEqual, false},
		{arith.TiesToEven, false, true, arith.HalfEqual, true},
		{arith.TiesToEven, false, false, arith.HalfAbove, true},
		{arith.TiesToEven, true, true, arith.HalfEqual, true},
		// TiesAwayFromZero
		{arith.TiesAwayFromZero, false, false, arith.HalfBelow, false},
		{arith.TiesAwayFromZero, false, false, arith.HalfEqual, true},
		{arith.TiesAwayFromZero, true, false, arith.HalfEqual, true},
		{arith.TiesAwayFromZero, false, false, arith.HalfAbove, true},
		// TiesTowardZero
		{arith.TiesTowardZero, false, true, arith.HalfEqual, false},
		{arith.TiesTowardZero, false, false, arith.HalfAbove, true},
		// Directed modes
		{arith.TowardZero, false, true, arith.HalfAbove, false},
		{arith.TowardZero, true, true, arith.HalfAbove, false},
		{arith.AwayFromZero, false, false, arith.HalfBelow, true},
		{arith.AwayFromZero, true, false, arith.HalfBelow, true},
		{arith.TowardPositiveInfinity, false, false, arith.HalfBelow, true},
		{arith.TowardPositiveInfinity, true, true, arith.HalfAbove, false},
		{arith.TowardNegativeInfinity, false, true, arith.HalfAbove, false},
		{arith.TowardNegativeInfinity, true, false, arith.HalfBelow, true},
		// Exact mode
		{arith.Exact, false, true, arith.HalfAbove, false},
		// Invalid mode
		{arith.RoundingMode(42), false, true, arith.HalfAbove, false},
	}
	for _, tc := range cases {
		if got := tc.mode.RoundIncrement(tc.neg, tc.odd, tc.half); got != tc.want {
			t.Errorf("%v.RoundIncrement(neg=%v, odd=%v, half=%v) = %v, want %v",
				tc.mode, tc.neg, tc.odd, tc.half, got, tc.want)
		}
		g, s := tc.half.GuardSticky()
		if got := arith.RoundUpGuardSticky(tc.mode, tc.neg, g, s, tc.odd); got != tc.want {
			t.Errorf("RoundUpGuardSticky(%v, %v, %d, %v, %v) = %v, want %v",
				tc.mode, tc.neg, g, s, tc.odd, got, tc.want)
		}
	}
}

func TestContextSpecValid(t *testing.T) {
	t.Parallel()
	if !(arith.ContextSpec{}).Valid() {
		t.Fatal("zero ContextSpec should be valid")
	}
	d128 := arith.ContextSpec{Precision: 34, Rounding: arith.TiesToEven, Emin: -6143, Emax: 6144, Guarded: true}
	if !d128.Valid() || d128.Etiny() != -6176 {
		t.Fatalf("d128 invalid or bad Etiny: %+v etiny=%d", d128, d128.Etiny())
	}
	badCases := []arith.ContextSpec{
		{Rounding: arith.RoundingMode(8)},
		{Precision: 0, Guarded: true},
		{Precision: 7, Emin: 10, Emax: 9, Guarded: true},
		{Precision: 10, Emin: math.MinInt32, Emax: 0, Guarded: true},
	}
	for _, c := range badCases {
		if c.Valid() {
			t.Errorf("expected invalid ContextSpec: %+v", c)
		}
	}
}

func bigFromUint128(u arith.Uint128) *big.Int {
	b := new(big.Int).SetUint64(u.Hi)
	b.Lsh(b, 64)
	return b.Or(b, new(big.Int).SetUint64(u.Lo))
}

func bigFromUint256(z arith.Uint256) *big.Int {
	b := new(big.Int)
	for i := 3; i >= 0; i-- {
		b.Lsh(b, 64)
		b.Or(b, new(big.Int).SetUint64(z[i]))
	}
	return b
}

func TestPow10AndDigits10(t *testing.T) {
	t.Parallel()
	ten := big.NewInt(10)
	p := big.NewInt(1)
	for k := 0; k <= arith.MaxPow10Uint256; k++ {
		if k <= arith.MaxPow10Word {
			got := arith.Pow10Word(k)
			if got != p.Uint64() {
				t.Fatalf("Pow10Word(%d) = %d, want %s", k, got, p)
			}
			if arith.Digits10Word(got) != k+1 {
				t.Fatalf("Digits10Word(10^%d) = %d, want %d", k, arith.Digits10Word(got), k+1)
			}
			if k > 0 && arith.Digits10Word(got-1) != k {
				t.Fatalf("Digits10Word(10^%d-1) = %d, want %d", k, arith.Digits10Word(got-1), k)
			}
		}
		if k <= arith.MaxPow10Uint128 {
			u := arith.Pow10Uint128(k)
			if bigFromUint128(u).Cmp(p) != 0 {
				t.Fatalf("Pow10Uint128(%d) mismatch", k)
			}
			if u.Digits10() != k+1 {
				t.Fatalf("Uint128(10^%d).Digits10() = %d, want %d", k, u.Digits10(), k+1)
			}
			if k > 0 {
				prev, _ := u.Sub64(1)
				if prev.Digits10() != k {
					t.Fatalf("Uint128(10^%d-1).Digits10() = %d, want %d", k, prev.Digits10(), k)
				}
			}
		}
		z := arith.Pow10Uint256(k)
		if bigFromUint256(z).Cmp(p) != 0 {
			t.Fatalf("Pow10Uint256(%d) mismatch", k)
		}
		if z.Digits10() != k+1 {
			t.Fatalf("Uint256(10^%d).Digits10() = %d, want %d", k, z.Digits10(), k+1)
		}
		if k > 0 {
			prev, _ := z.Sub(arith.Uint256{1})
			if prev.Digits10() != k {
				t.Fatalf("Uint256(10^%d-1).Digits10() = %d, want %d", k, prev.Digits10(), k)
			}
		}
		p.Mul(p, ten)
	}
	if arith.Digits10Word(0) != 1 || arith.Digits10Word(math.MaxUint64) != 20 {
		t.Fatal("Digits10Word edge cases failed")
	}
	if (arith.Uint128{}).Digits10() != 1 || (arith.Uint128{Lo: math.MaxUint64, Hi: math.MaxUint64}).Digits10() != 39 {
		t.Fatal("Uint128.Digits10 edge cases failed")
	}
	if (arith.Uint256{}).Digits10() != 1 || (arith.Uint256{math.MaxUint64, math.MaxUint64, math.MaxUint64, math.MaxUint64}).Digits10() != 78 {
		t.Fatal("Uint256.Digits10 edge cases failed")
	}
	if arith.Pow10Word(-1) != 0 || arith.Pow10Word(20) != 0 {
		t.Fatal("Pow10Word out-of-range should return 0")
	}
	if !arith.Pow10Uint128(-1).IsZero() || !arith.Pow10Uint128(39).IsZero() {
		t.Fatal("Pow10Uint128 out-of-range should return 0")
	}
	if !arith.Pow10Uint256(-1).IsZero() || !arith.Pow10Uint256(78).IsZero() {
		t.Fatal("Pow10Uint256 out-of-range should return 0")
	}
}

func TestDivPow10(t *testing.T) {
	t.Parallel()
	words := []uint64{
		0, 1, 9, 10, 99, 100, 999999999, 1000000000,
		1<<63 - 1, 1 << 63, math.MaxUint64 - 1, math.MaxUint64,
		0x123456789abcdef0, 10_000_000_000_000_000_000,
	}
	for k := 0; k <= arith.MaxPow10Word; k++ {
		d := arith.Pow10Word(k)
		for _, x := range words {
			q, r := arith.DivPow10Word(x, k)
			if q != x/d || r != x%d {
				t.Fatalf("DivPow10Word(%d, %d) = (%d, %d), want (%d, %d)", x, k, q, r, x/d, x%d)
			}
		}
	}

	u128s := []arith.Uint128{
		{0, 0}, {1, 0}, {math.MaxUint64, 0}, {0, 1}, {1, 1},
		{math.MaxUint64, 1}, {0, math.MaxUint64}, {math.MaxUint64, math.MaxUint64},
		{0xfedcba9876543210, 0x0123456789abcdef},
		arith.Pow10Uint128(38),
	}
	for k := 0; k <= arith.MaxPow10Word; k++ {
		db := new(big.Int).SetUint64(arith.Pow10Word(k))
		for _, x := range u128s {
			q, r := arith.DivPow10Uint128(x, k)
			wantQ, wantR := new(big.Int).QuoRem(bigFromUint128(x), db, new(big.Int))
			if bigFromUint128(q).Cmp(wantQ) != 0 || r != wantR.Uint64() {
				t.Fatalf("DivPow10Uint128(%+v, %d) = (%+v, %d), want (%s, %s)", x, k, q, r, wantQ, wantR)
			}
		}
	}

	u256s := []arith.Uint256{
		{0, 0, 0, 0},
		{1, 0, 0, 0},
		{math.MaxUint64, math.MaxUint64, 0, 0},
		{0, 0, 1, 0},
		{0, 0, 0, 1},
		{0x1111111111111111, 0x2222222222222222, 0x3333333333333333, 0x9999999999999999},
		{math.MaxUint64, math.MaxUint64, math.MaxUint64, math.MaxUint64},
	}
	for k := 1; k <= arith.MaxPow10Word; k++ {
		db := new(big.Int).SetUint64(arith.Pow10Word(k))
		for _, orig := range u256s {
			z := orig
			r := z.DivPow10(k)
			wantQ, wantR := new(big.Int).QuoRem(bigFromUint256(orig), db, new(big.Int))
			if bigFromUint256(z).Cmp(wantQ) != 0 || r != wantR.Uint64() {
				t.Fatalf("Uint256.DivPow10(%+v, %d) = (%+v, %d), want (%s, %s)", orig, k, z, r, wantQ, wantR)
			}
		}
	}
}

func TestTrailingZeros10Word(t *testing.T) {
	t.Parallel()
	if arith.TrailingZeros10Word(0) != 0 || arith.TrailingZeros10Word(1) != 0 || arith.TrailingZeros10Word(math.MaxUint64) != 0 {
		t.Fatal("edge cases failed")
	}
	for k := 0; k <= arith.MaxPow10Word; k++ {
		p := arith.Pow10Word(k)
		if got := arith.TrailingZeros10Word(p); got != k {
			t.Fatalf("TrailingZeros10Word(10^%d) = %d, want %d", k, got, k)
		}
		if k <= 18 {
			v := 7 * p
			if got := arith.TrailingZeros10Word(v); got != k {
				t.Fatalf("TrailingZeros10Word(7*10^%d) = %d, want %d", k, got, k)
			}
			red, stripped := arith.StripTrailingZeros10Word(v, 5)
			wantStrip := min(k, 5)
			if stripped != wantStrip || red != 7*arith.Pow10Word(k-wantStrip) {
				t.Fatalf("StripTrailingZeros10Word(7*10^%d, 5) = (%d, %d)", k, red, stripped)
			}
		}
	}
}

func TestUint128AndUint256Ops(t *testing.T) {
	t.Parallel()
	a := arith.Uint128{Lo: 0xfedcba9876543210, Hi: 0x0123456789abcdef}
	b := arith.Uint128{Lo: 0x1111222233334444, Hi: 0x5555666677778888}

	sum, carry := a.Add(b)
	wantSum := new(big.Int).Add(bigFromUint128(a), bigFromUint128(b))
	if carry != 0 || bigFromUint128(sum).Cmp(wantSum) != 0 {
		t.Fatalf("Uint128.Add mismatch")
	}

	diff, borrow := b.Sub(a)
	wantDiff := new(big.Int).Sub(bigFromUint128(b), bigFromUint128(a))
	if borrow != 0 || bigFromUint128(diff).Cmp(wantDiff) != 0 {
		t.Fatalf("Uint128.Sub mismatch")
	}

	if a.Cmp(b) != -1 || b.Cmp(a) != 1 || a.Cmp(a) != 0 {
		t.Fatalf("Uint128.Cmp mismatch")
	}

	m10, c10 := a.Mul10()
	wantM10 := new(big.Int).Mul(bigFromUint128(a), big.NewInt(10))
	gotM10 := bigFromUint128(m10)
	gotM10.Add(gotM10, new(big.Int).Lsh(new(big.Int).SetUint64(c10), 128))
	if gotM10.Cmp(wantM10) != 0 {
		t.Fatalf("Uint128.Mul10 mismatch")
	}

	prod := arith.Mul128(a, b)
	wantProd := new(big.Int).Mul(bigFromUint128(a), bigFromUint128(b))
	if bigFromUint256(prod).Cmp(wantProd) != 0 {
		t.Fatalf("Mul128 mismatch")
	}

	sq := arith.Sqr128(a)
	wantSq := new(big.Int).Mul(bigFromUint128(a), bigFromUint128(a))
	if bigFromUint256(sq).Cmp(wantSq) != 0 {
		t.Fatalf("Sqr128 mismatch")
	}

	// Test ScalePow10
	scaled, ok := arith.Uint128From64(12345).ScalePow10(30)
	if !ok {
		t.Fatal("ScalePow10(12345, 30) should fit")
	}
	wantScaled := new(big.Int).Mul(big.NewInt(12345), new(big.Int).Exp(big.NewInt(10), big.NewInt(30), nil))
	if bigFromUint128(scaled).Cmp(wantScaled) != 0 {
		t.Fatal("ScalePow10 mismatch")
	}
	if _, ok := arith.Uint128From64(12345).ScalePow10(35); ok {
		t.Fatal("ScalePow10(12345, 35) should overflow")
	}
}
