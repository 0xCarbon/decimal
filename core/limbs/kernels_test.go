// SPDX-License-Identifier: Apache-2.0

package limbs_test

import (
	"bytes"
	"encoding/binary"
	"math/big"
	"math/bits"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/limbs"
)

func limbsToBigFast(s []uint64) *big.Int {
	s = limbs.Trim(s)
	if len(s) == 0 {
		return new(big.Int)
	}
	b := limbs.AppendBigEndianBytes(nil, s)
	return new(big.Int).SetBytes(b)
}

func maxLimbs(n int) []uint64 {
	s := make([]uint64, n)
	for i := range s {
		s[i] = limbs.Base - 1
	}
	return s
}

func powBaseLimbs(n int) []uint64 {
	s := make([]uint64, n)
	if n > 0 {
		s[n-1] = 1
	}
	return s
}

func TestDivBase128ExhaustiveBoundaries(t *testing.T) {
	t.Parallel()
	baseBig := new(big.Int).SetUint64(limbs.Base)
	rng := rand.New(rand.NewPCG(11, 22))
	his := []uint64{
		0, 1, 2, 17, 18, 19,
		(1 << 59) - 2, (1 << 59) - 1, 1 << 59, (1 << 59) + 1,
		limbs.Base/2 - 1, limbs.Base / 2, limbs.Base/2 + 1,
		limbs.Base - 2, limbs.Base - 1,
	}
	los := []uint64{
		0, 1, limbs.Base - 1, limbs.Base, limbs.Base + 1,
		(1 << 59) - 1, 1 << 59, (1 << 60) - 1, 1 << 60,
		^uint64(0) - 1, ^uint64(0),
	}
	check := func(hi, lo uint64) {
		q, r := limbs.DivBase128(hi, lo)
		x := new(big.Int).Lsh(new(big.Int).SetUint64(hi), 64)
		x.Or(x, new(big.Int).SetUint64(lo))
		wantQ, wantR := new(big.Int).QuoRem(x, baseBig, new(big.Int))
		if q != wantQ.Uint64() || r != wantR.Uint64() {
			t.Fatalf("DivBase128(%#x, %#x) = (%d, %d), want (%s, %s)", hi, lo, q, r, wantQ, wantR)
		}
	}
	for _, hi := range his {
		for _, lo := range los {
			check(hi, lo)
		}
	}
	for range 2000 {
		check(rng.Uint64N(limbs.Base), rng.Uint64())
	}
}

func TestMulAndSqrDifferentialTo1000(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(101, 202))
	sizes := []int{
		1, 2, 3, 6, 17, 18, 19, 20, 35, 36, 64, 65,
		128, 239, 240, 241, 242, 243, 300, 301, 302, 500, 750, 1000,
	}
	for _, n := range sizes {
		cases := [][]uint64{
			randLimbs(rng, n),
			maxLimbs(n),
			powBaseLimbs(n),
		}
		for ci, a := range cases {
			ba := limbsToBig(a)
			wantSqr := new(big.Int).Mul(ba, ba)

			// Sqr with scratch
			sqrScratch := make([]uint64, limbs.SqrScratch(n))
			gotSqr := make([]uint64, 2*n)
			for i := range gotSqr {
				gotSqr[i] = 12345 // ensure Sqr does not require pre-zeroed dst
			}
			if !limbs.Sqr(gotSqr, a, sqrScratch) {
				t.Fatalf("Sqr returned false for n=%d case=%d", n, ci)
			}
			if limbsToBig(gotSqr).Cmp(wantSqr) != 0 {
				t.Fatalf("Sqr mismatch for n=%d case=%d", n, ci)
			}

			// FillSquare (nil scratch)
			gotFill := make([]uint64, 2*n)
			if !limbs.FillSquare(gotFill, a) {
				t.Fatalf("FillSquare returned false for n=%d case=%d", n, ci)
			}
			if !slices.Equal(gotFill, gotSqr) {
				t.Fatalf("FillSquare != Sqr for n=%d case=%d", n, ci)
			}

			// Mul(a, b) with distinct b
			b := randLimbs(rng, n)
			if ci == 1 {
				b = maxLimbs(n)
			} else if ci == 2 {
				b = powBaseLimbs(n)
			}
			wantMul := new(big.Int).Mul(ba, limbsToBig(b))
			mulScratch := make([]uint64, limbs.MulScratch(n, n))
			gotMul := make([]uint64, 2*n)
			if !limbs.MulWithScratch(gotMul, a, b, mulScratch) {
				t.Fatalf("MulWithScratch returned false for n=%d case=%d", n, ci)
			}
			if limbsToBig(gotMul).Cmp(wantMul) != 0 {
				t.Fatalf("MulWithScratch mismatch for n=%d case=%d", n, ci)
			}

			// Verify Mul(nil scratch) matches
			gotMulNil := make([]uint64, 2*n)
			if !limbs.Mul(gotMulNil, a, b) {
				t.Fatalf("Mul returned false for n=%d case=%d", n, ci)
			}
			if !slices.Equal(gotMulNil, gotMul) {
				t.Fatalf("Mul != MulWithScratch for n=%d case=%d", n, ci)
			}
		}
	}

	// Rectangular cases including Toom-3 sizes.
	rectPairs := [][2]int{
		{19, 300}, {65, 400}, {240, 500}, {300, 750}, {500, 1000}, {1000, 260},
	}
	for _, p := range rectPairs {
		a := randLimbs(rng, p[0])
		b := randLimbs(rng, p[1])
		want := new(big.Int).Mul(limbsToBig(a), limbsToBig(b))
		got := make([]uint64, p[0]+p[1])
		scratch := make([]uint64, limbs.MulScratch(p[0], p[1]))
		if !limbs.MulWithScratch(got, a, b, scratch) {
			t.Fatalf("MulWithScratch rect (%d,%d) returned false", p[0], p[1])
		}
		if limbsToBig(got).Cmp(want) != 0 {
			t.Fatalf("MulWithScratch rect (%d,%d) mismatch", p[0], p[1])
		}
	}

	// Tight output length (len(out) == 2*n-1): must succeed when top limb is 0 and fail when > 0.
	for _, n := range []int{6, 25, 260} {
		aSmall := powBaseLimbs(n)
		outTight := make([]uint64, 2*n-1)
		if !limbs.Sqr(outTight, aSmall, nil) {
			t.Fatalf("Sqr tight fit failed for n=%d", n)
		}
		if !limbs.Mul(make([]uint64, 2*n-1), aSmall, aSmall) {
			t.Fatalf("Mul tight fit failed for n=%d", n)
		}
		aBig := maxLimbs(n)
		if limbs.Sqr(make([]uint64, 2*n-1), aBig, nil) {
			t.Fatalf("Sqr tight overflow should have returned false for n=%d", n)
		}
		if limbs.Mul(make([]uint64, 2*n-1), aBig, aBig) {
			t.Fatalf("Mul tight overflow should have returned false for n=%d", n)
		}
	}
}

func TestMulTopDifferential(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(303, 404))
	baseBig := new(big.Int).SetUint64(limbs.Base)
	pairs := [][2]int{
		{1, 1}, {2, 2}, {6, 6}, {10, 20}, {18, 18}, {22, 22}, {25, 25},
		{40, 40}, {64, 64}, {100, 100}, {200, 80}, {80, 200}, {300, 300}, {500, 500},
	}
	for _, pair := range pairs {
		na, nb := pair[0], pair[1]
		for mode := range 2 {
			var a, b []uint64
			if mode == 0 {
				a, b = randLimbs(rng, na), randLimbs(rng, nb)
			} else {
				a, b = maxLimbs(na), maxLimbs(nb)
			}
			full := new(big.Int).Mul(limbsToBig(a), limbsToBig(b))
			ks := []int{1, 2, 5, 10, 18, 22, 23, 35, 64, min(na, nb), max(na, nb), na + nb - 1, na + nb, na + nb + 3}
			for _, k := range ks {
				if k <= 0 {
					continue
				}
				dst := make([]uint64, k)
				scratch := make([]uint64, limbs.MulTopScratch(na, nb, k))
				maxErr := limbs.MulTop(dst, a, b, scratch)
				if maxErr > 2 {
					t.Fatalf("MulTop(%d,%d,k=%d) returned maxErr=%d > 2", na, nb, k, maxErr)
				}
				got := limbsToBig(dst)
				var exact *big.Int
				if k >= na+nb {
					exact = full
				} else {
					shift := new(big.Int).Exp(baseBig, big.NewInt(int64(na+nb-k)), nil)
					exact = new(big.Int).Quo(full, shift)
				}
				diff := new(big.Int).Sub(exact, got)
				if diff.Sign() < 0 || diff.Cmp(new(big.Int).SetUint64(maxErr)) > 0 {
					t.Fatalf("MulTop(%d,%d,k=%d,mode=%d) error out of [0,%d]: diff=%s", na, nb, k, mode, maxErr, diff)
				}
			}
		}
	}
}

func TestDivModDifferentialTo1000(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(505, 606))
	type divCase struct{ un, vn int }
	cases := []divCase{
		{1, 1}, {2, 1}, {6, 1}, {12, 1},
		{2, 2}, {3, 2}, {6, 2}, {12, 6}, {18, 9}, {23, 12}, {24, 23},
		{24, 24}, {36, 24}, {48, 24}, {49, 24}, {50, 25}, {60, 24},
		{64, 32}, {100, 37}, {100, 50}, {120, 48}, {150, 64},
		{200, 100}, {300, 127}, {500, 200}, {750, 300}, {1000, 350}, {1000, 500},
	}
	for _, tc := range cases {
		for variant := range 4 {
			var uOrig, vOrig []uint64
			switch variant {
			case 0:
				uOrig = randLimbs(rng, tc.un)
				vOrig = randLimbs(rng, tc.vn)
			case 1:
				// Small top limb of v (triggers vHi == 0 in Knuth, large shift s in BZ).
				uOrig = randLimbs(rng, tc.un)
				vOrig = randLimbs(rng, tc.vn)
				vOrig[tc.vn-1] = 1 + rng.Uint64N(17)
			case 2:
				// All-max divisor and near-max dividend (adversarial carry/add-back).
				uOrig = maxLimbs(tc.un)
				vOrig = maxLimbs(tc.vn)
			case 3:
				// Divisor with top limb = 1, lower limbs = Base-1 (worst normalization overflow case!).
				uOrig = maxLimbs(tc.un)
				vOrig = maxLimbs(tc.vn)
				vOrig[tc.vn-1] = 1
			}
			bu, bv := limbsToBig(uOrig), limbsToBig(vOrig)
			wantQ, wantR := new(big.Int).QuoRem(bu, bv, new(big.Int))

			u := make([]uint64, max(tc.un, tc.vn)+1)
			copy(u, uOrig)
			v := append([]uint64(nil), vOrig...)
			q := make([]uint64, max(tc.un-tc.vn+1, 1))
			scratch := make([]uint64, limbs.DivModScratch(tc.un, tc.vn))

			gotQ, remZero := limbs.DivModWithScratch(u, tc.un, v, q, scratch)
			if limbsToBig(gotQ).Cmp(wantQ) != 0 {
				t.Fatalf("DivMod(%d/%d, v=%d) quot mismatch", tc.un, tc.vn, variant)
			}
			if limbsToBig(u[:tc.vn]).Cmp(wantR) != 0 {
				t.Fatalf("DivMod(%d/%d, v=%d) rem mismatch", tc.un, tc.vn, variant)
			}
			if remZero != (wantR.Sign() == 0) {
				t.Fatalf("DivMod(%d/%d, v=%d) remZero=%v want=%v", tc.un, tc.vn, variant, remZero, wantR.Sign() == 0)
			}
			if !slices.Equal(v, vOrig) {
				t.Fatalf("DivMod(%d/%d, v=%d) mutated divisor v", tc.un, tc.vn, variant)
			}
			for i := tc.vn; i < len(u); i++ {
				if u[i] != 0 {
					t.Fatalf("DivMod(%d/%d, v=%d) left non-zero high limb u[%d]=%d", tc.un, tc.vn, variant, i, u[i])
				}
			}
		}
	}

	// Exact multiples and ±1 around exact multiples across Knuth and BZ sizes.
	for _, vn := range []int{2, 6, 24, 48, 100} {
		qTrue := randLimbs(rng, vn)
		v := randLimbs(rng, vn)
		v[vn-1] = 1 // test small top limb too
		prod := make([]uint64, 2*vn)
		limbs.Mul(prod, qTrue, v)
		prodBig := limbsToBig(prod)
		vBig := limbsToBig(v)
		for _, delta := range []int64{-1, 0, 1} {
			uBig := new(big.Int).Add(prodBig, big.NewInt(delta))
			uOrig := bigToLimbs(uBig)
			wantQ, wantR := new(big.Int).QuoRem(uBig, vBig, new(big.Int))
			u := make([]uint64, max(len(uOrig), vn)+1)
			copy(u, uOrig)
			q := make([]uint64, max(len(uOrig)-vn+1, 1))
			gotQ, remZero := limbs.DivMod(u, len(uOrig), v, q)
			if limbsToBig(gotQ).Cmp(wantQ) != 0 || limbsToBig(u[:vn]).Cmp(wantR) != 0 || remZero != (wantR.Sign() == 0) {
				t.Fatalf("DivMod exact%+d (vn=%d) mismatch", delta, vn)
			}
		}
	}
}

func TestSqrtRemDifferentialTo500(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(707, 808))

	checkSqrt := func(label string, n []uint64) {
		bn := limbsToBig(n)
		wantRoot := new(big.Int).Sqrt(bn)
		wantRem := new(big.Int).Sub(bn, new(big.Int).Mul(wantRoot, wantRoot))

		k := (len(limbs.Trim(n)) + 1) / 2
		dstRoot := make([]uint64, max(k, 1))
		dstRem := make([]uint64, k+1)
		scratch := make([]uint64, limbs.SqrtRemScratch(len(n)))

		gotRoot, gotRem := limbs.SqrtRem(dstRoot, dstRem, n, scratch)
		if limbsToBig(gotRoot).Cmp(wantRoot) != 0 {
			t.Fatalf("SqrtRem(%s) root mismatch: got %s, want %s", label, limbsToBig(gotRoot), wantRoot)
		}
		if limbsToBig(gotRem).Cmp(wantRem) != 0 {
			t.Fatalf("SqrtRem(%s) rem mismatch: got %s, want %s", label, limbsToBig(gotRem), wantRem)
		}
		// Verify invariant: root^2 + rem == n and 0 <= rem <= 2*root.
		twoRoot := new(big.Int).Lsh(wantRoot, 1)
		if limbsToBig(gotRem).Cmp(twoRoot) > 0 {
			t.Fatalf("SqrtRem(%s) rem > 2*root", label)
		}
	}

	// Edge values.
	checkSqrt("zero", nil)
	checkSqrt("zero-limb", []uint64{0, 0})
	for _, v := range []uint64{1, 2, 3, 4, 9, 15, 16, 1000000000, limbs.Base - 1} {
		checkSqrt("1-limb", []uint64{v})
	}
	checkSqrt("2-limb-min", []uint64{0, 1})
	checkSqrt("2-limb-max", []uint64{limbs.Base - 1, limbs.Base - 1})

	sizes := []int{
		2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 17, 18, 24, 33, 34, 35,
		48, 64, 65, 100, 128, 200, 300, 499, 500,
	}
	for _, sz := range sizes {
		// Random
		checkSqrt("rand", randLimbs(rng, sz))
		// Max (all Base-1: triggers q == B^l / sCarry == 1!)
		checkSqrt("max", maxLimbs(sz))
		// Min (1 at top limb: triggers maximum normalization shift s!)
		checkSqrt("min", powBaseLimbs(sz))
		// Small top limb + max lower limbs (triggers normalization carry c == 1!)
		adv := maxLimbs(sz)
		adv[sz-1] = 1
		checkSqrt("adv-carry", adv)
		adv2 := maxLimbs(sz)
		adv2[sz-1] = limbs.Base/4 - 1
		checkSqrt("adv-quarter", adv2)
	}

	// Exact squares and x^2 ± 1 across sizes.
	for _, rk := range []int{1, 2, 3, 6, 17, 30, 100, 250} {
		x := randLimbs(rng, rk)
		bx := limbsToBig(x)
		sq := new(big.Int).Mul(bx, bx)
		for _, delta := range []int64{-1, 0, 1} {
			nBig := new(big.Int).Add(sq, big.NewInt(delta))
			checkSqrt("square-delta", bigToLimbs(nBig))
		}
		// Check Sqrt helper reports exact == true for sq and false for sq+1.
		nSq := bigToLimbs(sq)
		rootBuf := make([]uint64, (len(nSq)+1)/2)
		gotR, exact := limbs.Sqrt(rootBuf, nSq, nil)
		if !exact || limbsToBig(gotR).Cmp(bx) != 0 {
			t.Fatalf("Sqrt exact failed for rk=%d", rk)
		}
		nPlus1 := bigToLimbs(new(big.Int).Add(sq, big.NewInt(1)))
		_, exact = limbs.Sqrt(make([]uint64, (len(nPlus1)+1)/2), nPlus1, nil)
		if exact {
			t.Fatalf("Sqrt should report exact=false for x^2+1 (rk=%d)", rk)
		}
	}
}

func TestRadixDifferentialTo1000(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(909, 1010))

	// Zero & tiny edge cases.
	if got := limbs.FromWords64(make([]uint64, 4), nil); len(got) != 0 {
		t.Fatalf("FromWords64(nil) = %v", got)
	}
	if got := limbs.ToWords64(make([]uint64, 4), nil); len(got) != 0 {
		t.Fatalf("ToWords64(nil) = %v", got)
	}
	if got := limbs.AppendBigEndianBytes(nil, nil); len(got) != 0 {
		t.Fatalf("AppendBigEndianBytes(nil) = %v", got)
	}
	if got := limbs.FromBigEndianBytes(make([]uint64, 4), []byte{0, 0, 0}); len(got) != 0 {
		t.Fatalf("FromBigEndianBytes(zeros) = %v", got)
	}

	sizes := []int{
		1, 2, 3, 8, 15, 16, 17, 31, 32, 33, 48, 63, 64, 65,
		100, 128, 200, 278, 300, 500, 750, 1000,
	}
	for _, n := range sizes {
		for variant := range 3 {
			var srcLimbs []uint64
			switch variant {
			case 0:
				srcLimbs = randLimbs(rng, n)
			case 1:
				srcLimbs = maxLimbs(n)
			case 2:
				srcLimbs = powBaseLimbs(n)
			}
			wantBig := limbsToBig(srcLimbs)
			wantBE := wantBig.Bytes()

			// ToWords64
			wBuf := make([]uint64, limbs.LimbsToWords64Len(n))
			gotWords := limbs.ToWords64(wBuf, srcLimbs)
			// Convert gotWords to big.Int via big-endian bytes.
			var gotBEFromWords []byte
			for i := len(gotWords) - 1; i >= 0; i-- {
				gotBEFromWords = binary.BigEndian.AppendUint64(gotBEFromWords, gotWords[i])
			}
			if new(big.Int).SetBytes(gotBEFromWords).Cmp(wantBig) != 0 {
				t.Fatalf("ToWords64 mismatch for n=%d variant=%d", n, variant)
			}

			// AppendBigEndianBytes
			gotBE := limbs.AppendBigEndianBytes(nil, srcLimbs)
			if !bytes.Equal(gotBE, wantBE) {
				t.Fatalf("AppendBigEndianBytes mismatch for n=%d variant=%d", n, variant)
			}

			// AppendLittleEndianBytes
			gotLE := limbs.AppendLittleEndianBytes(nil, srcLimbs)
			rev := make([]byte, len(gotLE))
			for i := range gotLE {
				rev[len(gotLE)-1-i] = gotLE[i]
			}
			if !bytes.Equal(rev, wantBE) {
				t.Fatalf("AppendLittleEndianBytes mismatch for n=%d variant=%d", n, variant)
			}

			// FromWords64 round-trip
			decBuf := make([]uint64, limbs.Words64ToLimbsLen(len(gotWords)))
			gotLimbs := limbs.FromWords64(decBuf, gotWords)
			if !slices.Equal(gotLimbs, srcLimbs) {
				t.Fatalf("FromWords64 roundtrip mismatch for n=%d variant=%d", n, variant)
			}

			// FromBigEndianBytes round-trip (including leading zero bytes)
			beWithLead := append([]byte{0, 0, 0}, wantBE...)
			decBuf2 := make([]uint64, limbs.Words64ToLimbsLen((len(wantBE)+7)/8))
			gotLimbs2 := limbs.FromBigEndianBytes(decBuf2, beWithLead)
			if !slices.Equal(gotLimbs2, srcLimbs) {
				t.Fatalf("FromBigEndianBytes roundtrip mismatch for n=%d variant=%d", n, variant)
			}
		}
	}

	// Adversarial binary word patterns: all 0xFFFF..., powers of 2^64.
	for _, nw := range []int{1, 14, 15, 32, 33, 64, 65, 260, 500, 1000} {
		wMax := make([]uint64, nw)
		for i := range wMax {
			wMax[i] = ^uint64(0)
		}
		decBuf := make([]uint64, limbs.Words64ToLimbsLen(nw))
		gotLimbs := limbs.FromWords64(decBuf, wMax)
		wantBig := new(big.Int).Lsh(big.NewInt(1), uint(nw*64))
		wantBig.Sub(wantBig, big.NewInt(1))
		if limbsToBig(gotLimbs).Cmp(wantBig) != 0 {
			t.Fatalf("FromWords64(all-1s, nw=%d) mismatch", nw)
		}
		backBuf := make([]uint64, limbs.LimbsToWords64Len(len(gotLimbs)))
		back := limbs.ToWords64(backBuf, gotLimbs)
		if !slices.Equal(back, wMax) {
			t.Fatalf("ToWords64(all-1s, nw=%d) mismatch", nw)
		}
	}
}

func TestRadixNewtonExtensionAndArenaBounds(t *testing.T) {
	rng := rand.New(rand.NewPCG(1337, 4242))

	// Poisoned destination buffers and large sizes exercising Newton reciprocal
	// extension (s = 512, 1024) as well as sparse/boundary limb counts.
	poison := func(s []uint64) {
		for i := range s {
			s[i] = 0xdeadbeefcafebabe
		}
	}
	sizes := []int{
		1, 2, 3, 7, 8, 9, 15, 16, 17, 23, 24, 25, 31, 32, 33,
		47, 48, 49, 63, 64, 65, 127, 128, 129, 255, 256, 257, 278,
		512, 513, 600, 1024, 1025, 1500, 2000,
	}
	for _, n := range sizes {
		for variant := range 4 {
			var src []uint64
			switch variant {
			case 0:
				src = randLimbs(rng, n)
			case 1:
				src = maxLimbs(n)
			case 2:
				src = powBaseLimbs(n)
			case 3:
				// Sparse: top limb + bottom limb only (stresses interior zero-fill).
				src = make([]uint64, n)
				src[0] = 1 + rng.Uint64N(limbs.Base-1)
				src[n-1] = 1 + rng.Uint64N(limbs.Base-1)
			}

			wBuf := make([]uint64, limbs.LimbsToWords64Len(n))
			poison(wBuf)
			gotWords := limbs.ToWords64(wBuf, src)

			// Verify round-trip back through FromWords64 into a poisoned dst.
			decBuf := make([]uint64, limbs.Words64ToLimbsLen(len(gotWords)))
			poison(decBuf)
			gotLimbs := limbs.FromWords64(decBuf, gotWords)
			if !slices.Equal(gotLimbs, src) {
				t.Fatalf("radix roundtrip mismatch for n=%d variant=%d (len got=%d want=%d)", n, variant, len(gotLimbs), len(src))
			}

			// Cross-check against math/big on key sizes including Newton extension (>512).
			if n == 33 || n == 257 || n == 513 || n == 1025 || n == 1500 {
				wantBig := limbsToBig(src)
				var be []byte
				for i := len(gotWords) - 1; i >= 0; i-- {
					be = binary.BigEndian.AppendUint64(be, gotWords[i])
				}
				if new(big.Int).SetBytes(be).Cmp(wantBig) != 0 {
					t.Fatalf("ToWords64 big.Int mismatch for n=%d variant=%d", n, variant)
				}
			}
		}
	}

	// Verify arena bounds & allocation counts:
	// - <= 32 words/limbs must allocate 0 bytes on heap (stack-only).
	// - > 32 words/limbs (including Newton extension sizes) must make <= 1 heap alloc.
	for _, nw := range []int{8, 16, 24, 32} {
		if got := limbs.FromWords64ArenaLimbs(nw); got != 0 {
			t.Fatalf("FromWords64ArenaLimbs(%d) = %d, want 0", nw, got)
		}
		w := make([]uint64, nw)
		for i := range w {
			w[i] = ^uint64(0)
		}
		dst := make([]uint64, limbs.Words64ToLimbsLen(nw))
		if allocs := testing.AllocsPerRun(20, func() {
			limbs.FromWords64(dst, w)
		}); allocs != 0 {
			t.Fatalf("FromWords64(nw=%d) allocs = %v, want 0", nw, allocs)
		}
	}
	for _, nl := range []int{8, 16, 24, 32} {
		if got := limbs.ToWords64ArenaLimbs(nl); got != 0 {
			t.Fatalf("ToWords64ArenaLimbs(%d) = %d, want 0", nl, got)
		}
		s := maxLimbs(nl)
		dst := make([]uint64, limbs.LimbsToWords64Len(nl))
		if allocs := testing.AllocsPerRun(20, func() {
			limbs.ToWords64(dst, s)
		}); allocs != 0 {
			t.Fatalf("ToWords64(nl=%d) allocs = %v, want 0", nl, allocs)
		}
	}
	for _, nw := range []int{64, 260, 600, 1200} {
		w := make([]uint64, nw)
		for i := range w {
			w[i] = rng.Uint64()
		}
		w[nw-1] |= 1
		dst := make([]uint64, limbs.Words64ToLimbsLen(nw))
		if allocs := testing.AllocsPerRun(10, func() {
			limbs.FromWords64(dst, w)
		}); allocs > 1 {
			t.Fatalf("FromWords64(nw=%d) allocs = %v, want <= 1", nw, allocs)
		}
	}
	for _, nl := range []int{64, 278, 600, 1200} {
		s := randLimbs(rng, nl)
		dst := make([]uint64, limbs.LimbsToWords64Len(nl))
		if allocs := testing.AllocsPerRun(10, func() {
			limbs.ToWords64(dst, s)
		}); allocs > 1 {
			t.Fatalf("ToWords64(nl=%d) allocs = %v, want <= 1", nl, allocs)
		}
	}
}

func TestZeroAllocWithCallerScratch(t *testing.T) {
	rng := rand.New(rand.NewPCG(42, 43))

	// MulWithScratch (500 limbs — Toom-3)
	a500, b500 := randLimbs(rng, 500), randLimbs(rng, 500)
	out1000 := make([]uint64, 1000)
	mulScratch := make([]uint64, limbs.MulScratch(500, 500))
	if allocs := testing.AllocsPerRun(20, func() {
		limbs.MulWithScratch(out1000, a500, b500, mulScratch)
	}); allocs != 0 {
		t.Fatalf("MulWithScratch(500) allocs = %v, want 0", allocs)
	}

	// Sqr (500 limbs — Toom-3)
	sqrScratch := make([]uint64, limbs.SqrScratch(500))
	if allocs := testing.AllocsPerRun(20, func() {
		limbs.Sqr(out1000, a500, sqrScratch)
	}); allocs != 0 {
		t.Fatalf("Sqr(500) allocs = %v, want 0", allocs)
	}

	// MulTop (500x500, k=30)
	topDst := make([]uint64, 30)
	topScratch := make([]uint64, limbs.MulTopScratch(500, 500, 30))
	if allocs := testing.AllocsPerRun(20, func() {
		limbs.MulTop(topDst, a500, b500, topScratch)
	}); allocs != 0 {
		t.Fatalf("MulTop(500,500,30) allocs = %v, want 0", allocs)
	}

	// DivModWithScratch (6-limb Knuth AND 100-limb Burnikel–Ziegler)
	u12Orig := randLimbs(rng, 12)
	v6 := randLimbs(rng, 6)
	u12 := make([]uint64, 13)
	q7 := make([]uint64, 7)
	if allocs := testing.AllocsPerRun(50, func() {
		copy(u12, u12Orig)
		limbs.DivMod(u12, 12, v6, q7)
	}); allocs != 0 {
		t.Fatalf("DivMod(12/6) allocs = %v, want 0", allocs)
	}

	u200Orig := randLimbs(rng, 200)
	v100 := randLimbs(rng, 100)
	u200 := make([]uint64, 201)
	q101 := make([]uint64, 101)
	divScratch := make([]uint64, limbs.DivModScratch(200, 100))
	if allocs := testing.AllocsPerRun(20, func() {
		copy(u200, u200Orig)
		limbs.DivModWithScratch(u200, 200, v100, q101, divScratch)
	}); allocs != 0 {
		t.Fatalf("DivModWithScratch(200/100) allocs = %v, want 0", allocs)
	}

	// SqrtRem (34-limb & 200-limb)
	n200 := randLimbs(rng, 200)
	r100 := make([]uint64, 100)
	rem101 := make([]uint64, 101)
	sqrtScratch := make([]uint64, limbs.SqrtRemScratch(200))
	if allocs := testing.AllocsPerRun(20, func() {
		limbs.SqrtRem(r100, rem101, n200, sqrtScratch)
	}); allocs != 0 {
		t.Fatalf("SqrtRem(200) allocs = %v, want 0", allocs)
	}
}

// --- Microbenchmarks ---

func BenchmarkDivMod6Limb(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 2))
	uOrig := randLimbs(rng, 12)
	v := randLimbs(rng, 6)
	u := make([]uint64, 13)
	q := make([]uint64, 7)
	b.ResetTimer()
	for range b.N {
		copy(u, uOrig)
		limbs.DivMod(u, 12, v, q)
	}
}

func BenchmarkDivMod12Limb(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 3))
	uOrig := randLimbs(rng, 24)
	v := randLimbs(rng, 12)
	u := make([]uint64, 25)
	q := make([]uint64, 13)
	b.ResetTimer()
	for range b.N {
		copy(u, uOrig)
		limbs.DivMod(u, 24, v, q)
	}
}

func BenchmarkDivModBZ100Limb(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 4))
	uOrig := randLimbs(rng, 200)
	v := randLimbs(rng, 100)
	u := make([]uint64, 201)
	q := make([]uint64, 101)
	scratch := make([]uint64, limbs.DivModScratch(200, 100))
	b.ResetTimer()
	for range b.N {
		copy(u, uOrig)
		limbs.DivModWithScratch(u, 200, v, q, scratch)
	}
}

func BenchmarkDivModBZ500Limb(b *testing.B) {
	rng := rand.New(rand.NewPCG(1, 5))
	uOrig := randLimbs(rng, 1000)
	v := randLimbs(rng, 500)
	u := make([]uint64, 1001)
	q := make([]uint64, 501)
	scratch := make([]uint64, limbs.DivModScratch(1000, 500))
	b.ResetTimer()
	for range b.N {
		copy(u, uOrig)
		limbs.DivModWithScratch(u, 1000, v, q, scratch)
	}
}

func BenchmarkSqrtRem6Limb(b *testing.B) {
	rng := rand.New(rand.NewPCG(2, 1))
	n := randLimbs(rng, 6)
	r := make([]uint64, 3)
	rem := make([]uint64, 4)
	scratch := make([]uint64, limbs.SqrtRemScratch(6))
	b.ResetTimer()
	for range b.N {
		limbs.SqrtRem(r, rem, n, scratch)
	}
}

func BenchmarkSqrtRem12Limb(b *testing.B) {
	rng := rand.New(rand.NewPCG(2, 2))
	n := randLimbs(rng, 12)
	r := make([]uint64, 6)
	rem := make([]uint64, 7)
	scratch := make([]uint64, limbs.SqrtRemScratch(12))
	b.ResetTimer()
	for range b.N {
		limbs.SqrtRem(r, rem, n, scratch)
	}
}

func BenchmarkSqrtRem34Limb(b *testing.B) {
	rng := rand.New(rand.NewPCG(2, 3))
	n := randLimbs(rng, 34)
	r := make([]uint64, 17)
	rem := make([]uint64, 18)
	scratch := make([]uint64, limbs.SqrtRemScratch(34))
	b.ResetTimer()
	for range b.N {
		limbs.SqrtRem(r, rem, n, scratch)
	}
}

func BenchmarkMulVsSqr(b *testing.B) {
	rng := rand.New(rand.NewPCG(3, 1))
	for _, n := range []int{6, 18, 64, 240, 300, 500, 1000} {
		a := randLimbs(rng, n)
		x := randLimbs(rng, n)
		dst := make([]uint64, 2*n)
		mScratch := make([]uint64, limbs.MulScratch(n, n))
		sScratch := make([]uint64, limbs.SqrScratch(n))
		b.Run("Mul/"+itoa(n), func(b *testing.B) {
			for range b.N {
				limbs.MulWithScratch(dst, a, x, mScratch)
			}
		})
		b.Run("Sqr/"+itoa(n), func(b *testing.B) {
			for range b.N {
				limbs.Sqr(dst, a, sScratch)
			}
		})
	}
}

func BenchmarkMulTop500x500(b *testing.B) {
	rng := rand.New(rand.NewPCG(4, 1))
	a := randLimbs(rng, 500)
	x := randLimbs(rng, 500)
	for _, k := range []int{10, 30, 100, 250} {
		dst := make([]uint64, k)
		scratch := make([]uint64, limbs.MulTopScratch(500, 500, k))
		b.Run("k="+itoa(k), func(b *testing.B) {
			for range b.N {
				limbs.MulTop(dst, a, x, scratch)
			}
		})
	}
}

func BenchmarkRadix5000Digits(b *testing.B) {
	rng := rand.New(rand.NewPCG(5, 1))
	// 5,000 decimal digits ≈ 278 base-10^18 limbs ≈ 260 uint64 words.
	dec := randLimbs(rng, 278)
	words := make([]uint64, limbs.LimbsToWords64Len(len(dec)))
	words = limbs.ToWords64(words, dec)
	decOut := make([]uint64, limbs.Words64ToLimbsLen(len(words)))
	wordsOut := make([]uint64, limbs.LimbsToWords64Len(len(dec)))

	b.Run("FromWords64/5000d", func(b *testing.B) {
		for range b.N {
			limbs.FromWords64(decOut, words)
		}
	})
	b.Run("FromWords64HornerRef/5000d", func(b *testing.B) {
		for range b.N {
			hornerFromWordsRef(decOut, words)
		}
	})
	b.Run("ToWords64/5000d", func(b *testing.B) {
		for range b.N {
			limbs.ToWords64(wordsOut, dec)
		}
	})
	b.Run("ToWords64HornerRef/5000d", func(b *testing.B) {
		for range b.N {
			hornerToWordsRef(wordsOut, dec)
		}
	})
}

func hornerFromWordsRef(dst, words []uint64) []uint64 {
	used := 0
	for i := len(words) - 1; i >= 0; i-- {
		carry := words[i]
		for j := range used {
			q, rem := limbs.DivBase128(dst[j], carry)
			dst[j] = rem
			carry = q
		}
		for carry != 0 {
			if carry < limbs.Base {
				dst[used] = carry
				used++
				break
			}
			q, r := arith.DivPow10Word(carry, limbs.DigitsPerLimb)
			dst[used] = r
			carry = q
			used++
		}
	}
	return limbs.Trim(dst[:used])
}

func hornerToWordsRef(dst, s []uint64) []uint64 {
	used := 0
	for i := len(s) - 1; i >= 0; i-- {
		carry := s[i]
		for j := range used {
			hi, lo := bits.Mul64(dst[j], limbs.Base)
			var c uint64
			dst[j], c = bits.Add64(lo, carry, 0)
			carry = hi + c
		}
		if carry != 0 {
			dst[used] = carry
			used++
		}
	}
	return limbs.Trim(dst[:used])
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
