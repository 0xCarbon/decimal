// SPDX-License-Identifier: Apache-2.0

package limbs_test

import (
	"math/big"
	"math/rand/v2"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/limbs"
)

func bigToLimbs(x *big.Int) []uint32 {
	if x.Sign() == 0 {
		return nil
	}
	base := big.NewInt(int64(limbs.Base))
	tmp := new(big.Int).Set(x)
	rem := new(big.Int)
	var out []uint32
	for tmp.Sign() > 0 {
		tmp.QuoRem(tmp, base, rem)
		out = append(out, uint32(rem.Uint64()))
	}
	return out
}

func limbsToBig(s []uint32) *big.Int {
	base := big.NewInt(int64(limbs.Base))
	out := new(big.Int)
	for i := len(s) - 1; i >= 0; i-- {
		out.Mul(out, base)
		out.Add(out, big.NewInt(int64(s[i])))
	}
	return out
}

func randLimbs(rng *rand.Rand, n int) []uint32 {
	s := make([]uint32, n)
	for i := range n {
		s[i] = rng.Uint32N(uint32(limbs.Base))
	}
	if n > 0 && s[n-1] == 0 {
		s[n-1] = 1 + rng.Uint32N(uint32(limbs.Base)-1)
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

			sumBuf := make([]uint32, max(na, nb)+1)
			sum := limbs.Add(sumBuf, a, b)
			if limbsToBig(sum).Cmp(new(big.Int).Add(ba, bb)) != 0 {
				t.Fatalf("Add mismatch for (%d, %d)", na, nb)
			}

			cmp := limbs.Compare(a, b)
			if cmp != ba.Cmp(bb) {
				t.Fatalf("Compare mismatch: got %d want %d", cmp, ba.Cmp(bb))
			}
			if cmp >= 0 {
				subBuf := make([]uint32, len(a))
				diff := limbs.Sub(subBuf, a, b)
				if limbsToBig(diff).Cmp(new(big.Int).Sub(ba, bb)) != 0 {
					t.Fatalf("Sub mismatch for (%d, %d)", na, nb)
				}
			}

			m := rng.Uint32N(uint32(limbs.Base))
			msBuf := make([]uint32, len(a)+1)
			ms := limbs.MulSmall(msBuf, a, m)
			if limbsToBig(ms).Cmp(new(big.Int).Mul(ba, big.NewInt(int64(m)))) != 0 {
				t.Fatalf("MulSmall mismatch")
			}

			incBuf := make([]uint32, len(a), len(a)+1)
			copy(incBuf, a)
			inc := limbs.Increment(incBuf)
			if limbsToBig(inc).Cmp(new(big.Int).Add(ba, big.NewInt(1))) != 0 {
				t.Fatalf("Increment mismatch")
			}
		}
	}
}

func TestMulScalarAndPaired(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(3, 4))
	sizes := []int{1, 2, 4, 8, 9, 16, 19, 36, 37, 64, 130}
	for _, na := range sizes {
		for _, nb := range []int{1, 4, 9, 19, 36, 65} {
			a := randLimbs(rng, na)
			b := randLimbs(rng, nb)
			want := new(big.Int).Mul(limbsToBig(a), limbsToBig(b))

			sOut := make([]uint32, na+nb)
			if !limbs.MulScalar(sOut, a, b) {
				t.Fatalf("MulScalar returned false for (%d, %d)", na, nb)
			}
			pOut := make([]uint32, na+nb)
			if !limbs.MulPaired(pOut, a, b) {
				t.Fatalf("MulPaired returned false for (%d, %d)", na, nb)
			}
			mOut := make([]uint32, na+nb)
			if !limbs.Mul(mOut, a, b) {
				t.Fatalf("Mul returned false for (%d, %d)", na, nb)
			}
			if limbsToBig(sOut).Cmp(want) != 0 {
				t.Fatalf("MulScalar mismatch for (%d, %d)", na, nb)
			}
			if limbsToBig(pOut).Cmp(want) != 0 {
				t.Fatalf("MulPaired mismatch for (%d, %d)", na, nb)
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

			u := make([]uint32, max(un, vn)+1)
			copy(u, uOrig)
			v := append([]uint32(nil), vOrig...)
			q := make([]uint32, max(un-vn+1, 1))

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

	for _, shift := range []uint64{0, 1, 5, 9, 10, 18, 25} {
		dst := make([]uint32, len(xl)+int(shift/9)+2)
		sl := limbs.ShiftLeftDigits(dst, xl, shift)
		wantL := new(big.Int).Mul(x, new(big.Int).Exp(ten, new(big.Int).SetUint64(shift), nil))
		if limbsToBig(sl).Cmp(wantL) != 0 {
			t.Fatalf("ShiftLeftDigits(%d) mismatch", shift)
		}

		sr := append([]uint32(nil), sl...)
		limbs.ShiftRightDigits(sr, shift)
		if limbsToBig(limbs.Trim(sr)).Cmp(x) != 0 {
			t.Fatalf("ShiftRightDigits(%d) roundtrip mismatch", shift)
		}
	}

	// Uint128 round-trip
	u := arith.Uint128{Lo: 0xfedcba9876543210, Hi: 0x0123456789abcdef}
	var buf [5]uint32
	ul := limbs.FromUint128(buf[:], u)
	gotU, ok := limbs.ToUint128(ul)
	if !ok || gotU != u {
		t.Fatalf("Uint128 roundtrip failed: got (%+v, %v), want %+v", gotU, ok, u)
	}
	if _, ok := limbs.ToUint128(xl); ok {
		t.Fatal("ToUint128 should fail for 40-digit number")
	}

	// Binary bytes round-trip
	be := x.Bytes()
	decBuf := make([]uint32, 10)
	dec := limbs.FromBigEndianBytes(decBuf, be)
	if limbsToBig(dec).Cmp(x) != 0 {
		t.Fatal("FromBigEndianBytes mismatch")
	}
	le := limbs.AppendLittleEndianBytes(nil, dec)
	// Reverse le to big-endian and compare with x.Bytes()
	rev := make([]byte, len(le))
	for i := range le {
		rev[len(le)-1-i] = le[i]
	}
	if new(big.Int).SetBytes(rev).Cmp(x) != 0 {
		t.Fatal("AppendLittleEndianBytes mismatch")
	}
}
