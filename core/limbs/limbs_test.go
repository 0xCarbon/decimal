// SPDX-License-Identifier: Apache-2.0

package limbs_test

import (
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/limbs"
)

func bigToLimbs(x *big.Int) []uint64 {
	if x.Sign() == 0 {
		return nil
	}
	base := new(big.Int).SetUint64(limbs.Base)
	tmp := new(big.Int).Set(x)
	rem := new(big.Int)
	var out []uint64
	for tmp.Sign() > 0 {
		tmp.QuoRem(tmp, base, rem)
		out = append(out, rem.Uint64())
	}
	return out
}

func limbsToBig(s []uint64) *big.Int {
	base := new(big.Int).SetUint64(limbs.Base)
	out := new(big.Int)
	for i := len(s) - 1; i >= 0; i-- {
		out.Mul(out, base)
		out.Add(out, new(big.Int).SetUint64(s[i]))
	}
	return out
}

func randLimbs(rng *rand.Rand, n int) []uint64 {
	s := make([]uint64, n)
	for i := range n {
		s[i] = rng.Uint64N(limbs.Base)
	}
	if n > 0 && s[n-1] == 0 {
		s[n-1] = 1 + rng.Uint64N(limbs.Base-1)
	}
	return s
}

func TestAddSubMulSmallIncrement(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))
	for _, na := range []int{0, 1, 2, 5, 17, 40} {
		for _, nb := range []int{0, 1, 3, 17, 35} {
			a := randLimbs(rng, na)
			b := randLimbs(rng, nb)
			ba, bb := limbsToBig(a), limbsToBig(b)

			sumBuf := make([]uint64, max(na, nb)+1)
			sum := limbs.Add(sumBuf, a, b)
			if limbsToBig(sum).Cmp(new(big.Int).Add(ba, bb)) != 0 {
				t.Fatalf("Add mismatch for (%d, %d)", na, nb)
			}

			cmp := limbs.Compare(a, b)
			if cmp != ba.Cmp(bb) {
				t.Fatalf("Compare mismatch: got %d want %d", cmp, ba.Cmp(bb))
			}
			if cmp >= 0 {
				subBuf := make([]uint64, len(a))
				diff := limbs.Sub(subBuf, a, b)
				if limbsToBig(diff).Cmp(new(big.Int).Sub(ba, bb)) != 0 {
					t.Fatalf("Sub mismatch for (%d, %d)", na, nb)
				}
			}

			m := rng.Uint64N(limbs.Base)
			msBuf := make([]uint64, len(a)+1)
			ms := limbs.MulSmall(msBuf, a, m)
			if limbsToBig(ms).Cmp(new(big.Int).Mul(ba, new(big.Int).SetUint64(m))) != 0 {
				t.Fatalf("MulSmall mismatch")
			}

			incBuf := make([]uint64, len(a), len(a)+1)
			copy(incBuf, a)
			inc := limbs.Increment(incBuf)
			if limbsToBig(inc).Cmp(new(big.Int).Add(ba, big.NewInt(1))) != 0 {
				t.Fatalf("Increment mismatch")
			}
		}
	}
}

func TestMulScalarCombaAndKaratsuba(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(3, 4))
	sizes := []int{1, 2, 4, 8, 17, 18, 19, 36, 37, 64, 65, 130}
	for _, na := range sizes {
		for _, nb := range []int{1, 4, 17, 18, 19, 36, 65} {
			a := randLimbs(rng, na)
			b := randLimbs(rng, nb)
			want := new(big.Int).Mul(limbsToBig(a), limbsToBig(b))

			sOut := make([]uint64, na+nb)
			if !limbs.MulScalar(sOut, a, b) {
				t.Fatalf("MulScalar returned false for (%d, %d)", na, nb)
			}
			cOut := make([]uint64, na+nb)
			if !limbs.Comba(cOut, a, b) {
				t.Fatalf("Comba returned false for (%d, %d)", na, nb)
			}
			mOut := make([]uint64, na+nb)
			if !limbs.Mul(mOut, a, b) {
				t.Fatalf("Mul returned false for (%d, %d)", na, nb)
			}
			if limbsToBig(sOut).Cmp(want) != 0 {
				t.Fatalf("MulScalar mismatch for (%d, %d)", na, nb)
			}
			if limbsToBig(cOut).Cmp(want) != 0 {
				t.Fatalf("Comba mismatch for (%d, %d)", na, nb)
			}
			if limbsToBig(mOut).Cmp(want) != 0 {
				t.Fatalf("Mul mismatch for (%d, %d)", na, nb)
			}
		}
	}
}

func TestDivModAndDoubleCompare(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(5, 6))
	for _, un := range []int{1, 2, 3, 5, 12, 30} {
		for _, vn := range []int{1, 2, 3, 7, 15} {
			uOrig := randLimbs(rng, un)
			vOrig := randLimbs(rng, vn)
			bu, bv := limbsToBig(uOrig), limbsToBig(vOrig)
			wantQ, wantR := new(big.Int).QuoRem(bu, bv, new(big.Int))

			u := make([]uint64, max(un, vn)+1)
			copy(u, uOrig)
			v := append([]uint64(nil), vOrig...)
			q := make([]uint64, max(un-vn+1, 1))

			gotQ, remZero := limbs.DivMod(u, un, v, q)
			if limbsToBig(gotQ).Cmp(wantQ) != 0 {
				t.Fatalf("DivMod quotient mismatch (%d/%d)", un, vn)
			}
			if limbsToBig(u[:vn]).Cmp(wantR) != 0 {
				t.Fatalf("DivMod remainder mismatch (%d/%d)", un, vn)
			}
			if remZero != (wantR.Sign() == 0) {
				t.Fatalf("DivMod remZero mismatch")
			}
			if limbs.Compare(v, vOrig) != 0 {
				t.Fatalf("DivMod mutated divisor v")
			}

			hc := limbs.DoubleCompare(u, vn, v, remZero)
			twoR := new(big.Int).Lsh(wantR, 1)
			var wantHC arith.HalfClass
			switch {
			case wantR.Sign() == 0:
				wantHC = arith.HalfExact
			case twoR.Cmp(bv) < 0:
				wantHC = arith.HalfBelow
			case twoR.Cmp(bv) == 0:
				wantHC = arith.HalfEqual
			default:
				wantHC = arith.HalfAbove
			}
			if hc != wantHC {
				t.Fatalf("DoubleCompare = %v, want %v", hc, wantHC)
			}
		}
	}
	// Edge case: u[j+vn] == top in Knuth D (divisor top limb max, dividend matches)
	vMax := []uint64{limbs.Base - 1, limbs.Base - 1}
	uEdge := []uint64{0, limbs.Base - 2, limbs.Base - 1, 0}
	bu, bv := limbsToBig(uEdge[:3]), limbsToBig(vMax)
	wantQ, wantR := new(big.Int).QuoRem(bu, bv, new(big.Int))
	vCopy := append([]uint64(nil), vMax...)
	q := make([]uint64, 2)
	gotQ, remZero := limbs.DivMod(uEdge, 3, vCopy, q)
	if limbsToBig(gotQ).Cmp(wantQ) != 0 || limbsToBig(uEdge[:2]).Cmp(wantR) != 0 || remZero != (wantR.Sign() == 0) {
		t.Fatalf("DivMod edge case failed")
	}
}

func TestShiftsDigitsTrailingZerosAndRadix(t *testing.T) {
	t.Parallel()
	ten := big.NewInt(10)
	x := new(big.Int)
	x.SetString("1234567890123456789012345678900000000000", 10)
	xl := bigToLimbs(x)
	if got := limbs.Digits(xl); got != 40 {
		t.Fatalf("Digits = %d, want 40", got)
	}
	if got := limbs.TrailingZeros(xl); got != 11 {
		t.Fatalf("TrailingZeros = %d, want 11", got)
	}

	for _, shift := range []uint64{0, 1, 5, 9, 10, 17, 18, 19, 25, 36, 40} {
		dst := make([]uint64, len(xl)+int(shift/18)+2)
		sl := limbs.ShiftLeftDigits(dst, xl, shift)
		wantL := new(big.Int).Mul(x, new(big.Int).Exp(ten, new(big.Int).SetUint64(shift), nil))
		if limbsToBig(sl).Cmp(wantL) != 0 {
			t.Fatalf("ShiftLeftDigits(%d) mismatch", shift)
		}

		sr := append([]uint64(nil), sl...)
		limbs.ShiftRightDigits(sr, shift)
		if limbsToBig(limbs.Trim(sr)).Cmp(x) != 0 {
			t.Fatalf("ShiftRightDigits(%d) roundtrip mismatch", shift)
		}
	}

	// Uint128 round-trip
	for _, u := range []arith.Uint128{
		{},
		{Lo: 1},
		{Lo: limbs.Base - 1},
		{Lo: limbs.Base},
		{Lo: ^uint64(0)},
		{Lo: 0xfedcba9876543210, Hi: 0x0123456789abcdef},
		{Lo: ^uint64(0), Hi: ^uint64(0)},
	} {
		var buf [3]uint64
		ul := limbs.FromUint128(buf[:], u)
		gotU, ok := limbs.ToUint128(ul)
		if !ok || gotU != u {
			t.Fatalf("Uint128 roundtrip failed: got (%+v, %v), want %+v", gotU, ok, u)
		}
	}
	if _, ok := limbs.ToUint128(xl); ok {
		t.Fatal("ToUint128 should fail for 40-digit number")
	}

	// Binary bytes round-trip
	be := x.Bytes()
	decBuf := make([]uint64, 5)
	dec := limbs.FromBigEndianBytes(decBuf, be)
	if limbsToBig(dec).Cmp(x) != 0 {
		t.Fatal("FromBigEndianBytes mismatch")
	}
	le := limbs.AppendLittleEndianBytes(nil, dec)
	rev := make([]byte, len(le))
	for i := range le {
		rev[len(le)-1-i] = le[i]
	}
	if new(big.Int).SetBytes(rev).Cmp(x) != 0 {
		t.Fatal("AppendLittleEndianBytes mismatch")
	}
}

func TestBase10000Bridge(t *testing.T) {
	t.Parallel()
	// Invalid digit rejected.
	var dst [4]uint64
	if _, ok := limbs.FromBase10000(dst[:], []uint16{1, 10000}); ok {
		t.Fatal("FromBase10000 accepted digit 10000")
	}
	// Zero / leading zeros.
	if got, ok := limbs.FromBase10000(dst[:], nil); !ok || len(got) != 0 {
		t.Fatalf("FromBase10000(nil) = (%v, %v)", got, ok)
	}
	if got, ok := limbs.FromBase10000(dst[:], []uint16{0, 0, 0}); !ok || len(got) != 0 {
		t.Fatalf("FromBase10000(zeros) = (%v, %v)", got, ok)
	}
	if got := limbs.AppendBase10000(nil, nil); len(got) != 0 {
		t.Fatalf("AppendBase10000(nil) = %v", got)
	}

	// Round-trip across all lengths 1..30 (covering every remainder mod 9).
	rng := rand.New(rand.NewPCG(7, 8))
	base10k := big.NewInt(10_000)
	for n := 1; n <= 30; n++ {
		for trial := range 5 {
			digits := make([]uint16, n)
			for i := range n {
				switch trial {
				case 0:
					digits[i] = 9999
				case 1:
					if i == 0 {
						digits[i] = 1
					}
				default:
					digits[i] = uint16(rng.UintN(10_000))
				}
			}
			if digits[0] == 0 {
				digits[0] = uint16(1 + rng.UintN(9999))
			}
			want := new(big.Int)
			for _, d := range digits {
				want.Mul(want, base10k)
				want.Add(want, big.NewInt(int64(d)))
			}
			buf := make([]uint64, limbs.Base10000LimbCount(n))
			gotLimbs, ok := limbs.FromBase10000(buf, digits)
			if !ok {
				t.Fatalf("FromBase10000 failed for n=%d", n)
			}
			if limbsToBig(gotLimbs).Cmp(want) != 0 {
				t.Fatalf("FromBase10000 mismatch for n=%d: got %v, want %v", n, limbsToBig(gotLimbs), want)
			}
			round := limbs.AppendBase10000(nil, gotLimbs)
			if !slices.Equal(round, digits) {
				t.Fatalf("AppendBase10000 mismatch for n=%d: got %v, want %v", n, round, digits)
			}
		}
	}
}

func TestMulRectangularKaratsubaCombaTail(t *testing.T) {
	t.Parallel()
	// Regression test for rectangular Karatsuba with remainder >= 18 limbs
	// (e.g. na=24, nb=44 => rem=20 >= 18), ensuring Comba clears stale tail limbs.
	rng := rand.New(rand.NewPCG(99, 100))
	for _, tc := range []struct{ na, nb int }{
		{18, 36}, {19, 37}, {20, 40}, {24, 44}, {30, 55}, {44, 24}, {65, 90},
	} {
		a := make([]uint64, tc.na)
		b := make([]uint64, tc.nb)
		for i := range a {
			a[i] = rng.Uint64N(limbs.Base)
		}
		for i := range b {
			b[i] = rng.Uint64N(limbs.Base)
		}
		// Force small top limbs so carry does not reach out[na+nb-1].
		a[tc.na-1] = 1
		b[tc.nb-1] = 1
		got := make([]uint64, tc.na+tc.nb)
		want := make([]uint64, tc.na+tc.nb)
		if !limbs.Mul(got, a, b) {
			t.Fatalf("Mul(%d, %d) returned false", tc.na, tc.nb)
		}
		if !limbs.MulScalar(want, a, b) {
			t.Fatalf("MulScalar(%d, %d) returned false", tc.na, tc.nb)
		}
		if !slices.Equal(limbs.Trim(got), limbs.Trim(want)) {
			t.Fatalf("Mul(%d, %d) mismatch against MulScalar", tc.na, tc.nb)
		}
	}
}
