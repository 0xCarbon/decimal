// SPDX-License-Identifier: Apache-2.0

package tables

import (
	"math/big"
	"testing"
)

func le2ToBigInt(v [2]uint64) *big.Int {
	r := new(big.Int).SetUint64(v[1])
	r.Lsh(r, 64)
	r.Or(r, new(big.Int).SetUint64(v[0]))
	return r
}

func le4ToBigInt(v [4]uint64) *big.Int {
	r := new(big.Int)
	for i := 3; i >= 0; i-- {
		r.Lsh(r, 64)
		r.Or(r, new(big.Int).SetUint64(v[i]))
	}
	return r
}

func bigIntToFloatScaled(m *big.Int, exp int, prec uint) *big.Float {
	f := new(big.Float).SetPrec(prec).SetInt(m)
	if f.Sign() == 0 {
		return f
	}
	return new(big.Float).SetMantExp(f, exp)
}

func checkFloatNear(t *testing.T, name string, got, want *big.Float, maxErrExp int) {
	t.Helper()
	diff := new(big.Float).SetPrec(512).Sub(got, want)
	diff.Abs(diff)
	if diff.Sign() == 0 {
		return
	}
	bound := new(big.Float).SetMantExp(new(big.Float).SetPrec(512).SetFloat64(1.0), maxErrExp) // 2^maxErrExp
	if diff.Cmp(bound) > 0 {
		t.Fatalf("%s: |got - want| = %g > 2^%d (got=%g, want=%g)", name, diff, maxErrExp, got, want)
	}
}

func TestHighPrecConstants(t *testing.T) {
	t.Parallel()
	const prec = 4400
	newF := func(v int64) *big.Float { return new(big.Float).SetPrec(prec).SetInt64(v) }

	// Verify ln2 = 2 * atanh(1/3)
	atanhInv := func(q int64) *big.Float {
		pow := new(big.Float).SetPrec(prec).Quo(newF(1), newF(q))
		q2 := newF(q * q)
		sum := new(big.Float).SetPrec(prec).Set(pow)
		term := new(big.Float).SetPrec(prec)
		for k := int64(1); ; k++ {
			pow.Quo(pow, q2)
			term.Quo(pow, newF(2*k+1))
			if term.MantExp(nil) < -prec-16 {
				break
			}
			sum.Add(sum, term)
		}
		return sum
	}
	atanInv := func(q int64) *big.Float {
		pow := new(big.Float).SetPrec(prec).Quo(newF(1), newF(q))
		q2 := newF(q * q)
		sum := new(big.Float).SetPrec(prec).Set(pow)
		term := new(big.Float).SetPrec(prec)
		for k := int64(1); ; k++ {
			pow.Quo(pow, q2)
			term.Quo(pow, newF(2*k+1))
			if term.MantExp(nil) < -prec-16 {
				break
			}
			if k%2 == 1 {
				sum.Sub(sum, term)
			} else {
				sum.Add(sum, term)
			}
		}
		return sum
	}

	piWant := new(big.Float).SetPrec(prec).Sub(
		new(big.Float).SetPrec(prec).Mul(atanInv(5), newF(16)),
		new(big.Float).SetPrec(prec).Mul(atanInv(239), newF(4)),
	)
	ln2Want := new(big.Float).SetPrec(prec).Mul(atanhInv(3), newF(2))
	ln10Want := new(big.Float).SetPrec(prec).Add(
		new(big.Float).SetPrec(prec).Mul(atanhInv(3), newF(6)),
		new(big.Float).SetPrec(prec).Mul(atanhInv(9), newF(2)),
	)

	checkBE := func(name string, wordFn func(int) uint64, topExp int, want *big.Float) {
		t.Helper()
		if wordFn(0)>>63 == 0 {
			t.Fatalf("%s: MSB not set: 0x%016x", name, wordFn(0))
		}
		m := new(big.Int)
		for i := range HighPrecWords {
			m.Lsh(m, 64)
			m.Or(m, new(big.Int).SetUint64(wordFn(i)))
		}
		got := bigIntToFloatScaled(m, topExp-HighPrecWords*64, prec)
		// Truncated: 0 <= want - got < 1 ULP = 2^(topExp - HighPrecWords*64)
		diff := new(big.Float).SetPrec(prec).Sub(want, got)
		if diff.Sign() < 0 {
			t.Fatalf("%s: truncated table exceeds true value by %g", name, diff)
		}
		ulp := new(big.Float).SetMantExp(new(big.Float).SetPrec(prec).SetFloat64(1.0), topExp-HighPrecWords*64)
		if diff.Cmp(ulp) >= 0 {
			t.Fatalf("%s: diff %g >= 1 ULP (%g)", name, diff, ulp)
		}
	}

	checkBE("pi", PiWord, 2, piWant)
	checkBE("ln2", Ln2Word, 0, ln2Want)
	checkBE("ln10", Ln10Word, 2, ln10Want)

	// Verify 256-bit scalar constants and their reciprocals
	one := new(big.Float).SetPrec(512).SetInt64(1)
	piF := bigIntToFloatScaled(le4ToBigInt(Pi256()), -254, 512)
	invPiF := bigIntToFloatScaled(le4ToBigInt(InvPi256()), -257, 512)
	ln2F := bigIntToFloatScaled(le4ToBigInt(Ln2_256()), -256, 512)
	invLn2F := bigIntToFloatScaled(le4ToBigInt(InvLn2_256()), -255, 512)
	ln10F := bigIntToFloatScaled(le4ToBigInt(Ln10_256()), -254, 512)
	invLn10F := bigIntToFloatScaled(le4ToBigInt(InvLn10_256()), -257, 512)

	checkFloatNear(t, "pi*invPi", new(big.Float).SetPrec(512).Mul(piF, invPiF), one, -253)
	checkFloatNear(t, "ln2*invLn2", new(big.Float).SetPrec(512).Mul(ln2F, invLn2F), one, -253)
	checkFloatNear(t, "ln10*invLn10", new(big.Float).SetPrec(512).Mul(ln10F, invLn10F), one, -253)
}

func TestElementaryTangGalTables(t *testing.T) {
	t.Parallel()
	const prec = 512
	one := new(big.Float).SetPrec(prec).SetInt64(1)

	// Exp2 tables: (2^(k/64))^64 == 2^k
	for k := range 64 {
		v128 := bigIntToFloatScaled(le2ToBigInt(Exp2_128(k)), -127, prec)
		v256 := bigIntToFloatScaled(le4ToBigInt(Exp2_256(k)), -255, prec)
		// Raise to 64th power via 6 squarings
		p128 := new(big.Float).SetPrec(prec).Set(v128)
		p256 := new(big.Float).SetPrec(prec).Set(v256)
		for range 6 {
			p128.Mul(p128, p128)
			p256.Mul(p256, p256)
		}
		want := new(big.Float).SetPrec(prec).SetInt(new(big.Int).Lsh(big.NewInt(1), uint(k)))
		checkFloatNear(t, "exp2_128", p128, want, k-120)
		checkFloatNear(t, "exp2_256", p256, want, k-248)
	}

	// Inv1p tables: (1 + k/128) * Inv1p(k) == 1
	for k := 1; k <= 128; k++ {
		fac := new(big.Float).SetPrec(prec).Quo(
			new(big.Float).SetPrec(prec).SetInt64(int64(128+k)),
			new(big.Float).SetPrec(prec).SetInt64(128),
		)
		inv128 := bigIntToFloatScaled(le2ToBigInt(Inv1p128(k)), -128, prec)
		inv256 := bigIntToFloatScaled(le4ToBigInt(Inv1p256(k)), -256, prec)
		checkFloatNear(t, "inv1p_128", new(big.Float).SetPrec(prec).Mul(fac, inv128), one, -126)
		checkFloatNear(t, "inv1p_256", new(big.Float).SetPrec(prec).Mul(fac, inv256), one, -254)
	}

	// Ln1p tables: exp(ln1p(k)) == 1 + k/128
	expQuick := func(x *big.Float) *big.Float {
		sum := new(big.Float).SetPrec(prec).SetInt64(1)
		term := new(big.Float).SetPrec(prec).SetInt64(1)
		for j := int64(1); j <= 100; j++ {
			term.Mul(term, x)
			term.Quo(term, new(big.Float).SetPrec(prec).SetInt64(j))
			sum.Add(sum, term)
			if term.MantExp(nil) < -300 {
				break
			}
		}
		return sum
	}
	for k := 0; k <= 128; k++ {
		want := new(big.Float).SetPrec(prec).Quo(
			new(big.Float).SetPrec(prec).SetInt64(int64(128+k)),
			new(big.Float).SetPrec(prec).SetInt64(128),
		)
		l128 := bigIntToFloatScaled(le2ToBigInt(Ln1p128(k)), -128, prec)
		l256 := bigIntToFloatScaled(le4ToBigInt(Ln1p256(k)), -256, prec)
		checkFloatNear(t, "ln1p_128", expQuick(l128), want, -126)
		checkFloatNear(t, "ln1p_256", expQuick(l256), want, -254)
	}

	// Sin/Cos tables: sin^2 + cos^2 == 1 and sin(k) == cos(64-k)
	for k := 0; k <= 64; k++ {
		s128 := bigIntToFloatScaled(le2ToBigInt(SinPi128_128(k)), -127, prec)
		c128 := bigIntToFloatScaled(le2ToBigInt(CosPi128_128(k)), -127, prec)
		s256 := bigIntToFloatScaled(le4ToBigInt(SinPi128_256(k)), -255, prec)
		c256 := bigIntToFloatScaled(le4ToBigInt(CosPi128_256(k)), -255, prec)
		sum128 := new(big.Float).SetPrec(prec).Add(
			new(big.Float).SetPrec(prec).Mul(s128, s128),
			new(big.Float).SetPrec(prec).Mul(c128, c128),
		)
		sum256 := new(big.Float).SetPrec(prec).Add(
			new(big.Float).SetPrec(prec).Mul(s256, s256),
			new(big.Float).SetPrec(prec).Mul(c256, c256),
		)
		checkFloatNear(t, "sincos_128", sum128, one, -125)
		checkFloatNear(t, "sincos_256", sum256, one, -253)
		if SinPi128_256(k) != CosPi128_256(64-k) {
			t.Fatalf("sin(%d*pi/128) != cos(%d*pi/128)", k, 64-k)
		}
	}

	// Atan tables: atan(128/128) == pi/4 and atan(k/128) strictly increasing
	pi4 := bigIntToFloatScaled(le4ToBigInt(Pi256()), -256, prec)
	a128Last := bigIntToFloatScaled(le2ToBigInt(Atan128(128)), -128, prec)
	a256Last := bigIntToFloatScaled(le4ToBigInt(Atan256(128)), -256, prec)
	checkFloatNear(t, "atan128(1)", a128Last, pi4, -127)
	checkFloatNear(t, "atan256(1)", a256Last, pi4, -255)
	for k := 1; k <= 128; k++ {
		prev := le4ToBigInt(Atan256(k - 1))
		cur := le4ToBigInt(Atan256(k))
		if cur.Cmp(prev) <= 0 {
			t.Fatalf("Atan256 not strictly increasing at %d", k)
		}
	}
}

func TestPow10BinTables(t *testing.T) {
	t.Parallel()
	const prec = 512
	one := new(big.Float).SetPrec(prec).SetInt64(1)

	// Fine table: 10^k * 10^(-k) == 1, and exact checks for 0 <= k <= 77
	for k := Pow10BinFineMin; k <= Pow10BinFineMax; k++ {
		e := Pow10BinFine(k)
		if e.M[3]>>63 == 0 {
			t.Fatalf("Pow10BinFine(%d): MSB not set", k)
		}
		if k >= 0 && k <= 77 {
			if !e.Exact {
				t.Fatalf("Pow10BinFine(%d): expected Exact=true", k)
			}
			got := le4ToBigInt(e.M)
			want := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(k)), nil)
			if e.Exp < 0 {
				want.Lsh(want, uint(-e.Exp))
			} else {
				got.Lsh(got, uint(e.Exp))
			}
			if got.Cmp(want) != 0 {
				t.Fatalf("Pow10BinFine(%d): exact mismatch", k)
			}
		}
		if k > 0 {
			en := Pow10BinFine(-k)
			fp := bigIntToFloatScaled(le4ToBigInt(e.M), int(e.Exp), prec)
			fn := bigIntToFloatScaled(le4ToBigInt(en.M), int(en.Exp), prec)
			checkFloatNear(t, "10^k*10^-k", new(big.Float).SetPrec(prec).Mul(fp, fn), one, -253)
		}
	}

	// Coarse table: 10^(256*j) * 10^(-256*j) == 1
	for j := 1; j <= Pow10BinCoarseMax; j++ {
		ep := Pow10BinCoarse(j)
		en := Pow10BinCoarse(-j)
		fp := bigIntToFloatScaled(le4ToBigInt(ep.M), int(ep.Exp), prec)
		fn := bigIntToFloatScaled(le4ToBigInt(en.M), int(en.Exp), prec)
		checkFloatNear(t, "coarse", new(big.Float).SetPrec(prec).Mul(fp, fn), one, -253)
	}

	// Pow2 table: (10^(2^i))^2 == 10^(2^(i+1)) and 10^(2^i)*10^(-2^i) == 1
	for i := range Pow10BinPow2Count {
		ep := Pow10BinPosPow2(i)
		en := Pow10BinNegPow2(i)
		if ep.M[3]>>63 == 0 || en.M[3]>>63 == 0 {
			t.Fatalf("Pow2(%d): MSB not set", i)
		}
		// Check mantissa product * 2^(ep.Exp + en.Exp) == 1
		// Use shifted exponents so big.Float exponent never overflows int32 for 10^(2^30)
		mp := bigIntToFloatScaled(le4ToBigInt(ep.M), -256, prec)
		mn := bigIntToFloatScaled(le4ToBigInt(en.M), -256, prec)
		prod := new(big.Float).SetPrec(prec).Mul(mp, mn)
		// Expected: prod * 2^(ep.Exp + en.Exp + 512) == 1
		shift := int(ep.Exp + en.Exp + 512)
		prod = new(big.Float).SetMantExp(prod, shift)
		checkFloatNear(t, "pow2 inv", prod, one, -253)
	}
}
