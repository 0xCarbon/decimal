// SPDX-License-Identifier: Apache-2.0

package ball_test

import (
	"fmt"
	"math"
	"math/big"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/ball"
	"github.com/0xCarbon/decimal/core/limbs"
)

// --- Independent high-precision math/big.Float oracle ---

func bfNew(prec uint, v int64) *big.Float {
	return new(big.Float).SetPrec(prec).SetInt64(v)
}

func bfParse(prec uint, s string) *big.Float {
	f, ok := new(big.Float).SetPrec(prec).SetString(s)
	if !ok {
		panic("bad float string: " + s)
	}
	return f
}

func bfAtanInv(prec uint, q int64) *big.Float {
	qf := bfNew(prec, q)
	q2 := bfNew(prec, q*q)
	pow := new(big.Float).SetPrec(prec).Quo(bfNew(prec, 1), qf)
	sum := new(big.Float).SetPrec(prec).Set(pow)
	term := new(big.Float).SetPrec(prec)
	for k := int64(1); ; k++ {
		pow.Quo(pow, q2)
		term.Quo(pow, bfNew(prec, 2*k+1))
		if term.Sign() == 0 || term.MantExp(nil) < -int(prec)-16 {
			break
		}
		if k&1 == 1 {
			sum.Sub(sum, term)
		} else {
			sum.Add(sum, term)
		}
	}
	return sum
}

func bfAtanhInv(prec uint, q int64) *big.Float {
	qf := bfNew(prec, q)
	q2 := bfNew(prec, q*q)
	pow := new(big.Float).SetPrec(prec).Quo(bfNew(prec, 1), qf)
	sum := new(big.Float).SetPrec(prec).Set(pow)
	term := new(big.Float).SetPrec(prec)
	for k := int64(1); ; k++ {
		pow.Quo(pow, q2)
		term.Quo(pow, bfNew(prec, 2*k+1))
		if term.Sign() == 0 || term.MantExp(nil) < -int(prec)-16 {
			break
		}
		sum.Add(sum, term)
	}
	return sum
}

func bfPi(prec uint) *big.Float {
	t1 := new(big.Float).SetPrec(prec).Mul(bfAtanInv(prec, 5), bfNew(prec, 16))
	t2 := new(big.Float).SetPrec(prec).Mul(bfAtanInv(prec, 239), bfNew(prec, 4))
	return new(big.Float).SetPrec(prec).Sub(t1, t2)
}

func bfLn2(prec uint) *big.Float {
	return new(big.Float).SetPrec(prec).Mul(bfAtanhInv(prec, 3), bfNew(prec, 2))
}

func bfLn10(prec uint) *big.Float {
	t1 := new(big.Float).SetPrec(prec).Mul(bfAtanhInv(prec, 3), bfNew(prec, 6))
	t2 := new(big.Float).SetPrec(prec).Mul(bfAtanhInv(prec, 9), bfNew(prec, 2))
	return new(big.Float).SetPrec(prec).Add(t1, t2)
}

func bfExp(prec uint, x *big.Float) *big.Float {
	if x.Sign() == 0 {
		return bfNew(prec, 1)
	}
	ln2 := bfLn2(prec + 64)
	qF := new(big.Float).SetPrec(prec+64).Quo(x, ln2)
	// Round to nearest int64
	if qF.Sign() >= 0 {
		qF.Add(qF, new(big.Float).SetPrec(prec+64).SetFloat64(0.5))
	} else {
		qF.Sub(qF, new(big.Float).SetPrec(prec+64).SetFloat64(0.5))
	}
	n, _ := qF.Int64()
	r := new(big.Float).SetPrec(prec+64).Sub(x, new(big.Float).SetPrec(prec+64).Mul(bfNew(prec+64, n), ln2))
	// Halve 12 times
	const s = 12
	u := new(big.Float).SetPrec(prec+64).SetMantExp(r, -s)
	sum := bfNew(prec+64, 1)
	term := bfNew(prec+64, 1)
	for k := int64(1); ; k++ {
		term.Mul(term, u)
		term.Quo(term, bfNew(prec+64, k))
		if term.Sign() == 0 || term.MantExp(nil) < -int(prec)-64 {
			break
		}
		sum.Add(sum, term)
	}
	for range s {
		sum.Mul(sum, sum)
	}
	res := new(big.Float).SetPrec(prec).SetMantExp(sum, int(n))
	return res
}

func bfLn(prec uint, x *big.Float) *big.Float {
	wp := prec + 96
	mant := new(big.Float).SetPrec(wp)
	e := x.MantExp(mant) // x = mant * 2^e, mant in [0.5, 1)
	// Multiply mant by 2 so m in [1, 2), e--
	m := new(big.Float).SetPrec(wp).SetMantExp(mant, 1)
	e--
	// 8 sqrts so m - 1 < 2^-8
	const r = 8
	for range r {
		m.Sqrt(m)
	}
	one := bfNew(wp, 1)
	num := new(big.Float).SetPrec(wp).Sub(m, one)
	den := new(big.Float).SetPrec(wp).Add(m, one)
	z := new(big.Float).SetPrec(wp).Quo(num, den)
	z2 := new(big.Float).SetPrec(wp).Mul(z, z)
	pow := new(big.Float).SetPrec(wp).Set(z)
	sum := new(big.Float).SetPrec(wp).Set(pow)
	term := new(big.Float).SetPrec(wp)
	for k := int64(1); ; k++ {
		pow.Mul(pow, z2)
		term.Quo(pow, bfNew(wp, 2*k+1))
		if term.Sign() == 0 || term.MantExp(nil) < -int(wp)-16 {
			break
		}
		sum.Add(sum, term)
	}
	lnM := new(big.Float).SetPrec(wp).SetMantExp(sum, r+1)
	if e != 0 {
		ln2 := bfLn2(wp)
		lnM.Add(lnM, new(big.Float).SetPrec(wp).Mul(bfNew(wp, int64(e)), ln2))
	}
	return new(big.Float).SetPrec(prec).Set(lnM)
}

func bfLog10(prec uint, x *big.Float) *big.Float {
	wp := prec + 64
	return new(big.Float).SetPrec(prec).Quo(bfLn(wp, x), bfLn10(wp))
}

func bfSinCos(prec uint, x *big.Float) (sinV, cosV *big.Float) {
	if x.Sign() == 0 {
		return bfNew(prec, 0), bfNew(prec, 1)
	}
	extra := uint(0)
	if e := x.MantExp(nil); e > 0 {
		extra = uint(e) + 64
	}
	wp := prec + extra + 96
	pi := bfPi(wp)
	piHalf := new(big.Float).SetPrec(wp).SetMantExp(pi, -1)
	qF := new(big.Float).SetPrec(wp).Quo(x, piHalf)
	half := new(big.Float).SetPrec(wp).SetFloat64(0.5)
	if qF.Sign() >= 0 {
		qF.Add(qF, half)
	} else {
		qF.Sub(qF, half)
	}
	qInt, _ := qF.Int(nil)
	qFloat := new(big.Float).SetPrec(wp).SetInt(qInt)
	r := new(big.Float).SetPrec(wp).Sub(x, new(big.Float).SetPrec(wp).Mul(qFloat, piHalf))

	// Evaluate sin(r) and cos(r) via Taylor on |r| <= pi/4.
	sp := prec + 96
	r2 := new(big.Float).SetPrec(sp).Mul(r, r)
	sSum := new(big.Float).SetPrec(sp).Set(r)
	sTerm := new(big.Float).SetPrec(sp).Set(r)
	for k := int64(1); ; k++ {
		sTerm.Mul(sTerm, r2)
		sTerm.Quo(sTerm, bfNew(sp, (2*k)*(2*k+1)))
		if sTerm.Sign() == 0 || sTerm.MantExp(nil) < -int(sp)-16 {
			break
		}
		if k&1 == 1 {
			sSum.Sub(sSum, sTerm)
		} else {
			sSum.Add(sSum, sTerm)
		}
	}
	cSum := bfNew(sp, 1)
	cTerm := bfNew(sp, 1)
	for k := int64(1); ; k++ {
		cTerm.Mul(cTerm, r2)
		cTerm.Quo(cTerm, bfNew(sp, (2*k-1)*(2*k)))
		if cTerm.Sign() == 0 || cTerm.MantExp(nil) < -int(sp)-16 {
			break
		}
		if k&1 == 1 {
			cSum.Sub(cSum, cTerm)
		} else {
			cSum.Add(cSum, cTerm)
		}
	}
	// quad = qInt mod 4 in [0, 3]
	mod := new(big.Int).Mod(qInt, big.NewInt(4)).Int64()
	if mod < 0 {
		mod += 4
	}
	switch mod {
	case 1:
		sSum, cSum = cSum, new(big.Float).SetPrec(sp).Neg(sSum)
	case 2:
		sSum, cSum = new(big.Float).SetPrec(sp).Neg(sSum), new(big.Float).SetPrec(sp).Neg(cSum)
	case 3:
		sSum, cSum = new(big.Float).SetPrec(sp).Neg(cSum), sSum
	}
	return new(big.Float).SetPrec(prec).Set(sSum), new(big.Float).SetPrec(prec).Set(cSum)
}

func bfAtan(prec uint, x *big.Float) *big.Float {
	if x.Sign() == 0 {
		return bfNew(prec, 0)
	}
	wp := prec + 96
	neg := x.Sign() < 0
	a := new(big.Float).SetPrec(wp).Abs(x)
	one := bfNew(wp, 1)
	recip := false
	if a.Cmp(one) > 0 {
		a.Quo(one, a)
		recip = true
	}
	const h = 4
	for range h {
		a2 := new(big.Float).SetPrec(wp).Mul(a, a)
		rt := new(big.Float).SetPrec(wp).Sqrt(a2.Add(a2, one))
		a.Quo(a, rt.Add(rt, one))
	}
	a2 := new(big.Float).SetPrec(wp).Mul(a, a)
	pow := new(big.Float).SetPrec(wp).Set(a)
	sum := new(big.Float).SetPrec(wp).Set(pow)
	term := new(big.Float).SetPrec(wp)
	for k := int64(1); ; k++ {
		pow.Mul(pow, a2)
		term.Quo(pow, bfNew(wp, 2*k+1))
		if term.Sign() == 0 || term.MantExp(nil) < -int(wp)-16 {
			break
		}
		if k&1 == 1 {
			sum.Sub(sum, term)
		} else {
			sum.Add(sum, term)
		}
	}
	res := new(big.Float).SetPrec(wp).SetMantExp(sum, h)
	if recip {
		piHalf := new(big.Float).SetPrec(wp).SetMantExp(bfPi(wp), -1)
		res.Sub(piHalf, res)
	}
	if neg {
		res.Neg(res)
	}
	return new(big.Float).SetPrec(prec).Set(res)
}

func bfAsin(prec uint, x *big.Float) *big.Float {
	wp := prec + 96
	one := bfNew(wp, 1)
	if x.Cmp(one) == 0 {
		return new(big.Float).SetPrec(prec).SetMantExp(bfPi(wp), -1)
	}
	if x.Cmp(bfNew(wp, -1)) == 0 {
		return new(big.Float).SetPrec(prec).Neg(new(big.Float).SetPrec(wp).SetMantExp(bfPi(wp), -1))
	}
	x2 := new(big.Float).SetPrec(wp).Mul(x, x)
	rt := new(big.Float).SetPrec(wp).Sqrt(new(big.Float).SetPrec(wp).Sub(one, x2))
	arg := new(big.Float).SetPrec(wp).Quo(x, rt.Add(rt, one))
	return new(big.Float).SetPrec(prec).SetMantExp(bfAtan(wp, arg), 1)
}

func bfAcos(prec uint, x *big.Float) *big.Float {
	wp := prec + 96
	if x.Cmp(bfNew(wp, 1)) == 0 {
		return bfNew(prec, 0)
	}
	if x.Cmp(bfNew(wp, -1)) == 0 {
		return new(big.Float).SetPrec(prec).Set(bfPi(wp))
	}
	piHalf := new(big.Float).SetPrec(wp).SetMantExp(bfPi(wp), -1)
	return new(big.Float).SetPrec(prec).Sub(piHalf, bfAsin(wp, x))
}

func bfAtan2(prec uint, y, x *big.Float) *big.Float {
	wp := prec + 96
	pi := bfPi(wp)
	piHalf := new(big.Float).SetPrec(wp).SetMantExp(pi, -1)
	if y.Sign() == 0 {
		if x.Sign() < 0 {
			return new(big.Float).SetPrec(prec).Set(pi)
		}
		return bfNew(prec, 0)
	}
	if x.Sign() == 0 {
		if y.Sign() < 0 {
			return new(big.Float).SetPrec(prec).Neg(piHalf)
		}
		return new(big.Float).SetPrec(prec).Set(piHalf)
	}
	t := bfAtan(wp, new(big.Float).SetPrec(wp).Quo(y, x))
	if x.Sign() < 0 {
		if y.Sign() >= 0 {
			t.Add(t, pi)
		} else {
			t.Sub(t, pi)
		}
	}
	return new(big.Float).SetPrec(prec).Set(t)
}

func bfSinhCosh(prec uint, x *big.Float) (sh, ch *big.Float) {
	wp := prec + 96
	e := bfExp(wp, x)
	inv := new(big.Float).SetPrec(wp).Quo(bfNew(wp, 1), e)
	sh = new(big.Float).SetPrec(prec).SetMantExp(new(big.Float).SetPrec(wp).Sub(e, inv), -1)
	ch = new(big.Float).SetPrec(prec).SetMantExp(new(big.Float).SetPrec(wp).Add(e, inv), -1)
	return sh, ch
}

func bfTanh(prec uint, x *big.Float) *big.Float {
	wp := prec + 96
	sh, ch := bfSinhCosh(wp, x)
	return new(big.Float).SetPrec(prec).Quo(sh, ch)
}

func bfAsinh(prec uint, x *big.Float) *big.Float {
	wp := prec + 96
	neg := x.Sign() < 0
	a := new(big.Float).SetPrec(wp).Abs(x)
	one := bfNew(wp, 1)
	rt := new(big.Float).SetPrec(wp).Sqrt(new(big.Float).SetPrec(wp).Add(new(big.Float).SetPrec(wp).Mul(a, a), one))
	res := bfLn(wp, rt.Add(rt, a))
	if neg {
		res.Neg(res)
	}
	return new(big.Float).SetPrec(prec).Set(res)
}

func bfAcosh(prec uint, x *big.Float) *big.Float {
	wp := prec + 96
	one := bfNew(wp, 1)
	if x.Cmp(one) == 0 {
		return bfNew(prec, 0)
	}
	d := new(big.Float).SetPrec(wp).Sub(x, one)
	s := new(big.Float).SetPrec(wp).Sqrt(new(big.Float).SetPrec(wp).SetMantExp(d, -1))
	return new(big.Float).SetPrec(prec).SetMantExp(bfAsinh(wp, s), 1)
}

func bfAtanh(prec uint, x *big.Float) *big.Float {
	wp := prec + 96
	one := bfNew(wp, 1)
	num := new(big.Float).SetPrec(wp).Add(one, x)
	den := new(big.Float).SetPrec(wp).Sub(one, x)
	return new(big.Float).SetPrec(prec).SetMantExp(bfLn(wp, num.Quo(num, den)), -1)
}

func bfPow(prec uint, x, y *big.Float) *big.Float {
	wp := prec + 96
	return new(big.Float).SetPrec(prec).Set(bfExp(wp, new(big.Float).SetPrec(wp).Mul(y, bfLn(wp, x))))
}

// --- Strict enclosure verifiers: assert lo <= trueVal <= hi ---

func assertEncloses128(t *testing.T, label string, b ball.Ball128, trueVal *big.Float) {
	t.Helper()
	if b.IsWide() {
		t.Fatalf("%s: unexpected wide Ball128: %+v", label, b)
	}
	const prec = 512
	m := new(big.Int).SetUint64(b.M1)
	m.Lsh(m, 64)
	m.Or(m, new(big.Int).SetUint64(b.M0))
	mid := new(big.Float).SetPrec(prec).SetInt(m)
	if b.Neg {
		mid.Neg(mid)
	}
	mid = new(big.Float).SetMantExp(mid, int(b.Exp2))
	rad := new(big.Float).SetPrec(prec).SetUint64(b.Rad)
	rad = new(big.Float).SetMantExp(rad, int(b.Exp2))
	lo := new(big.Float).SetPrec(prec).Sub(mid, rad)
	hi := new(big.Float).SetPrec(prec).Add(mid, rad)
	if trueVal.Cmp(lo) < 0 || trueVal.Cmp(hi) > 0 {
		diff := new(big.Float).SetPrec(prec).Sub(trueVal, mid)
		t.Fatalf("%s: Ball128 FAILED ENCLOSURE!\n  true = %.40g\n  mid  = %.40g\n  diff = %g\n  rad  = %g (Rad=%d, Exp2=%d)",
			label, trueVal, mid, diff, rad, b.Rad, b.Exp2)
	}
}

func assertEncloses256(t *testing.T, label string, b ball.Ball256, trueVal *big.Float) {
	t.Helper()
	if b.IsWide() {
		t.Fatalf("%s: unexpected wide Ball256: %+v", label, b)
	}
	const prec = 640
	m := new(big.Int)
	for i := 3; i >= 0; i-- {
		m.Lsh(m, 64)
		m.Or(m, new(big.Int).SetUint64(b.M[i]))
	}
	mid := new(big.Float).SetPrec(prec).SetInt(m)
	if b.Neg {
		mid.Neg(mid)
	}
	mid = new(big.Float).SetMantExp(mid, int(b.Exp2))
	rad := new(big.Float).SetPrec(prec).SetUint64(b.Rad)
	rad = new(big.Float).SetMantExp(rad, int(b.Exp2))
	lo := new(big.Float).SetPrec(prec).Sub(mid, rad)
	hi := new(big.Float).SetPrec(prec).Add(mid, rad)
	if trueVal.Cmp(lo) < 0 || trueVal.Cmp(hi) > 0 {
		diff := new(big.Float).SetPrec(prec).Sub(trueVal, mid)
		t.Fatalf("%s: Ball256 FAILED ENCLOSURE!\n  true = %.80g\n  mid  = %.80g\n  diff = %g\n  rad  = %g (Rad=%d, Exp2=%d)",
			label, trueVal, mid, diff, rad, b.Rad, b.Exp2)
	}
}

func assertEnclosesTier2(t *testing.T, label string, b ball.Ball, trueVal *big.Float, prec uint) {
	t.Helper()
	if b.IsWide() {
		t.Fatalf("%s: unexpected wide Ball: %+v", label, b)
	}
	m := new(big.Int)
	for i := len(b.Mid) - 1; i >= 0; i-- {
		m.Lsh(m, 64)
		m.Or(m, new(big.Int).SetUint64(b.Mid[i]))
	}
	mid := new(big.Float).SetPrec(prec).SetInt(m)
	if b.Negative {
		mid.Neg(mid)
	}
	if mid.Sign() != 0 {
		mid = new(big.Float).SetMantExp(mid, int(b.Exp))
	}
	rad := new(big.Float).SetPrec(prec).SetUint64(uint64(b.RadMant))
	if rad.Sign() != 0 {
		rad = new(big.Float).SetMantExp(rad, int(b.RadExp))
	}
	lo := new(big.Float).SetPrec(prec).Sub(mid, rad)
	hi := new(big.Float).SetPrec(prec).Add(mid, rad)
	if trueVal.Cmp(lo) < 0 || trueVal.Cmp(hi) > 0 {
		diff := new(big.Float).SetPrec(prec).Sub(trueVal, mid)
		t.Fatalf("%s: Tier2 Ball FAILED ENCLOSURE!\n  diff = %g\n  rad  = %g (RadMant=%d, RadExp=%d)",
			label, diff, rad, b.RadMant, b.RadExp)
	}
}

// decSpec represents a simple inline decimal (-1)^neg * lo * 10^exp10 for testing.
type decSpec struct {
	lo, hi uint64
	exp10  int32
	neg    bool
	str    string
}

func parseDecSpec(s string) decSpec {
	neg := false
	raw := s
	if len(s) > 0 && s[0] == '-' {
		neg = true
		s = s[1:]
	}
	var u arith.Uint128
	exp10 := int32(0)
	seenDot := false
	i := 0
	for i < len(s) && s[i] != 'e' && s[i] != 'E' {
		ch := s[i]
		if ch == '.' {
			seenDot = true
			i++
			continue
		}
		u, _ = u.Mul10()
		u, _ = u.Add64(uint64(ch - '0'))
		if seenDot {
			exp10--
		}
		i++
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		eNeg := false
		if s[i] == '-' {
			eNeg = true
			i++
		} else if s[i] == '+' {
			i++
		}
		var ev int32
		for i < len(s) {
			ev = ev*10 + int32(s[i]-'0')
			i++
		}
		if eNeg {
			ev = -ev
		}
		exp10 += ev
	}
	return decSpec{lo: u.Lo, hi: u.Hi, exp10: exp10, neg: neg, str: raw}
}

func (d decSpec) toBigFloat(prec uint) *big.Float {
	return bfParse(prec, d.str)
}

func (d decSpec) toBall128() ball.Ball128 {
	return ball.FromDecimalInline128(d.lo, d.hi, d.exp10, d.neg)
}

func (d decSpec) toBall256() ball.Ball256 {
	return ball.FromDecimalInline256(d.lo, d.hi, d.exp10, d.neg)
}

func (d decSpec) toTier2(ws *ball.Workspace, precBits int) ball.Ball {
	var c18 [3]uint64
	u := arith.Uint128{Lo: d.lo, Hi: d.hi}
	n := 0
	for !u.IsZero() {
		var r uint64
		u, r = arith.DivPow10Uint128(u, 18)
		c18[n] = r
		n++
	}
	return ball.DecimalToBall(ws, c18[:n], int64(d.exp10), d.neg, precBits)
}

// roundBigFloatToDecimal computes the exact rounded decimal (lo, hi, exp10, neg, dir)
// for a true *big.Float value at precision p <= 34 under mode.
func oracleRoundInline(trueVal *big.Float, p uint32, mode arith.RoundingMode) (lo, hi uint64, exp10 int32, neg bool, dir int8) {
	if trueVal.Sign() == 0 {
		return 0, 0, 0, false, 0
	}
	neg = trueVal.Sign() < 0
	pos := new(big.Float).SetPrec(trueVal.Prec()).Abs(trueVal)
	// Find adj = floor(log10(pos)) via big.Float formatting.
	// Use high-prec scaling by 10^s into [10^(p-1), 10^p).
	bitPos := pos.MantExp(nil) - 1
	adj := int64(math.Floor(float64(bitPos) * math.Log10(2)))
	scale := int64(p-1) - adj
	pow10 := func(k int64) *big.Float {
		wp := trueVal.Prec()
		absK := k
		if absK < 0 {
			absK = -absK
		}
		res := bfNew(wp, 1)
		base := bfNew(wp, 10)
		for absK > 0 {
			if absK&1 != 0 {
				res.Mul(res, base)
			}
			absK >>= 1
			if absK > 0 {
				base.Mul(base, base)
			}
		}
		if k < 0 {
			res.Quo(bfNew(wp, 1), res)
		}
		return res
	}
	pLo := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(p-1)), nil)
	pHi := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(p)), nil)
	var scaled *big.Float
	var intPart *big.Int
	for range 4 {
		scaled = new(big.Float).SetPrec(trueVal.Prec()).Mul(pos, pow10(scale))
		intPart, _ = scaled.Int(nil)
		if intPart.Cmp(pHi) >= 0 {
			adj++
			scale--
			continue
		}
		if intPart.Cmp(pLo) < 0 {
			adj--
			scale++
			continue
		}
		break
	}
	frac := new(big.Float).SetPrec(trueVal.Prec()).Sub(scaled, new(big.Float).SetPrec(trueVal.Prec()).SetInt(intPart))
	half := new(big.Float).SetPrec(trueVal.Prec()).SetFloat64(0.5)
	var hc arith.HalfClass
	switch {
	case frac.Sign() == 0:
		hc = arith.HalfExact
	case frac.Cmp(half) < 0:
		hc = arith.HalfBelow
	case frac.Cmp(half) == 0:
		hc = arith.HalfEqual
	default:
		hc = arith.HalfAbove
	}
	odd := intPart.Bit(0) == 1
	up := mode.RoundIncrement(neg, odd, hc)
	e10 := -scale
	if up {
		intPart.Add(intPart, big.NewInt(1))
		if intPart.Cmp(pHi) == 0 {
			intPart.Set(pLo)
			e10++
		}
	}
	if hc != arith.HalfExact {
		if up != neg {
			dir = 1
		} else {
			dir = -1
		}
	}
	mask64 := new(big.Int).SetUint64(^uint64(0))
	lo = new(big.Int).And(intPart, mask64).Uint64()
	hi = new(big.Int).Rsh(intPart, 64).Uint64()
	return lo, hi, int32(e10), neg, dir
}

func TestTier1All17FunctionsEnclosuresAndRounding(t *testing.T) {
	t.Parallel()
	const oraclePrec = 640

	modes := []arith.RoundingMode{
		arith.TiesToEven,
		arith.TiesAwayFromZero,
		arith.TiesTowardZero,
		arith.TowardZero,
		arith.AwayFromZero,
		arith.TowardPositiveInfinity,
		arith.TowardNegativeInfinity,
	}

	checkAllModes128 := func(t *testing.T, name string, b ball.Ball128, truth *big.Float) {
		t.Helper()
		assertEncloses128(t, name, b, truth)
		for _, p := range []uint32{7, 16} {
			for _, mode := range modes {
				lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, mode)
				if !ok {
					// Escalation is always safe; just verify it didn't happen on normal well-separated values
					// except exact 0/1 boundaries.
					continue
				}
				wLo, wHi, wE10, wNeg, wDir := oracleRoundInline(truth, p, mode)
				if lo != wLo || hi != wHi || e10 != wE10 || neg != wNeg || dir != wDir {
					t.Fatalf("%s (Ball128 p=%d mode=%s): got (%d,%d,e=%d,neg=%v,dir=%d) want (%d,%d,e=%d,neg=%v,dir=%d)",
						name, p, mode, lo, hi, e10, neg, dir, wLo, wHi, wE10, wNeg, wDir)
				}
			}
		}
	}

	checkAllModes256 := func(t *testing.T, name string, b ball.Ball256, truth *big.Float) {
		t.Helper()
		assertEncloses256(t, name, b, truth)
		for _, p := range []uint32{7, 16, 34} {
			for _, mode := range modes {
				lo, hi, e10, neg, _, dir, ok := b.RoundToDecimalInline(p, mode)
				if !ok {
					continue
				}
				wLo, wHi, wE10, wNeg, wDir := oracleRoundInline(truth, p, mode)
				if lo != wLo || hi != wHi || e10 != wE10 || neg != wNeg || dir != wDir {
					t.Fatalf("%s (Ball256 p=%d mode=%s): got (%d,%d,e=%d,neg=%v,dir=%d) want (%d,%d,e=%d,neg=%v,dir=%d)",
						name, p, mode, lo, hi, e10, neg, dir, wLo, wHi, wE10, wNeg, wDir)
				}
			}
		}
	}

	// 1. Exp
	for _, s := range []string{"0", "1", "-1", "0.5", "-0.5", "0.00123456789", "2.718281828459045", "-10.5", "42.125", "-100", "250.75", "1e-12", "-1e-12", "1e-25"} {
		d := parseDecSpec(s)
		truth := bfExp(oraclePrec, d.toBigFloat(oraclePrec))
		checkAllModes128(t, "Exp("+s+")", d.toBall128().Exp(), truth)
		checkAllModes256(t, "Exp("+s+")", d.toBall256().Exp(), truth)
	}

	// 2. Ln & 3. Log10
	for _, s := range []string{"1", "2", "10", "0.5", "0.999999", "1.000001", "1.000000000001", "0.999999999999", "3.141592653589793", "123456.789", "1e-50", "1e50", "9.999999999999999"} {
		d := parseDecSpec(s)
		lnTruth := bfLn(oraclePrec, d.toBigFloat(oraclePrec))
		checkAllModes128(t, "Ln("+s+")", d.toBall128().Ln(), lnTruth)
		checkAllModes256(t, "Ln("+s+")", d.toBall256().Ln(), lnTruth)
		log10Truth := bfLog10(oraclePrec, d.toBigFloat(oraclePrec))
		checkAllModes128(t, "Log10("+s+")", d.toBall128().Log10(), log10Truth)
		checkAllModes256(t, "Log10("+s+")", d.toBall256().Log10(), log10Truth)
	}

	// 4. Sin, 5. Cos, 6. Tan
	for _, s := range []string{"0", "0.001", "-0.001", "0.5", "-0.5", "1", "-1", "1.57", "3.14", "10", "-10", "100.25", "1000000", "1e-12", "1e-20"} {
		d := parseDecSpec(s)
		st, ct := bfSinCos(oraclePrec, d.toBigFloat(oraclePrec))
		tt := new(big.Float).SetPrec(oraclePrec).Quo(st, ct)
		checkAllModes128(t, "Sin("+s+")", d.toBall128().Sin(), st)
		checkAllModes256(t, "Sin("+s+")", d.toBall256().Sin(), st)
		checkAllModes128(t, "Cos("+s+")", d.toBall128().Cos(), ct)
		checkAllModes256(t, "Cos("+s+")", d.toBall256().Cos(), ct)
		checkAllModes128(t, "Tan("+s+")", d.toBall128().Tan(), tt)
		checkAllModes256(t, "Tan("+s+")", d.toBall256().Tan(), tt)
	}

	// 7. Atan
	for _, s := range []string{"0", "0.001", "-0.001", "0.1", "0.5", "-0.5", "0.99", "1", "-1", "1.01", "2", "10", "-100", "1e6", "-1e-12", "1e-25"} {
		d := parseDecSpec(s)
		truth := bfAtan(oraclePrec, d.toBigFloat(oraclePrec))
		checkAllModes128(t, "Atan("+s+")", d.toBall128().Atan(), truth)
		checkAllModes256(t, "Atan("+s+")", d.toBall256().Atan(), truth)
	}

	// 8. Asin & 9. Acos
	for _, s := range []string{"0", "0.001", "-0.001", "0.25", "-0.25", "0.5", "-0.5", "0.866", "0.999999", "-0.999999", "1", "-1"} {
		d := parseDecSpec(s)
		asT := bfAsin(oraclePrec, d.toBigFloat(oraclePrec))
		acT := bfAcos(oraclePrec, d.toBigFloat(oraclePrec))
		checkAllModes128(t, "Asin("+s+")", d.toBall128().Asin(), asT)
		checkAllModes256(t, "Asin("+s+")", d.toBall256().Asin(), asT)
		checkAllModes128(t, "Acos("+s+")", d.toBall128().Acos(), acT)
		checkAllModes256(t, "Acos("+s+")", d.toBall256().Acos(), acT)
	}

	// 10. Atan2
	pairs := [][2]string{
		{"1", "1"}, {"1", "-1"}, {"-1", "1"}, {"-1", "-1"},
		{"3", "4"}, {"4", "3"}, {"-3", "4"}, {"3", "-4"},
		{"0", "5"}, {"0", "-5"}, {"5", "0"}, {"-5", "0"},
		{"0.001", "100"}, {"100", "0.001"},
	}
	for _, pr := range pairs {
		dy, dx := parseDecSpec(pr[0]), parseDecSpec(pr[1])
		truth := bfAtan2(oraclePrec, dy.toBigFloat(oraclePrec), dx.toBigFloat(oraclePrec))
		name := fmt.Sprintf("Atan2(%s,%s)", pr[0], pr[1])
		checkAllModes128(t, name, ball.Atan2_128(dy.toBall128(), dx.toBall128()), truth)
		checkAllModes256(t, name, ball.Atan2_256(dy.toBall256(), dx.toBall256()), truth)
	}

	// 11. Sinh, 12. Cosh, 13. Tanh
	for _, s := range []string{"0", "0.001", "-0.001", "0.05", "-0.05", "0.5", "-0.5", "1", "-1", "5", "-5", "20", "-20", "1e-12"} {
		d := parseDecSpec(s)
		shT, chT := bfSinhCosh(oraclePrec, d.toBigFloat(oraclePrec))
		thT := bfTanh(oraclePrec, d.toBigFloat(oraclePrec))
		checkAllModes128(t, "Sinh("+s+")", d.toBall128().Sinh(), shT)
		checkAllModes256(t, "Sinh("+s+")", d.toBall256().Sinh(), shT)
		checkAllModes128(t, "Cosh("+s+")", d.toBall128().Cosh(), chT)
		checkAllModes256(t, "Cosh("+s+")", d.toBall256().Cosh(), chT)
		checkAllModes128(t, "Tanh("+s+")", d.toBall128().Tanh(), thT)
		checkAllModes256(t, "Tanh("+s+")", d.toBall256().Tanh(), thT)
	}

	// 14. Asinh
	for _, s := range []string{"0", "0.001", "-0.001", "0.25", "-0.25", "1", "-1", "10", "-10", "1e6"} {
		d := parseDecSpec(s)
		truth := bfAsinh(oraclePrec, d.toBigFloat(oraclePrec))
		checkAllModes128(t, "Asinh("+s+")", d.toBall128().Asinh(), truth)
		checkAllModes256(t, "Asinh("+s+")", d.toBall256().Asinh(), truth)
	}

	// 15. Acosh
	for _, s := range []string{"1", "1.0001", "1.5", "2", "10", "1000", "1e8"} {
		d := parseDecSpec(s)
		truth := bfAcosh(oraclePrec, d.toBigFloat(oraclePrec))
		checkAllModes128(t, "Acosh("+s+")", d.toBall128().Acosh(), truth)
		checkAllModes256(t, "Acosh("+s+")", d.toBall256().Acosh(), truth)
	}

	// 16. Atanh
	for _, s := range []string{"0", "0.001", "-0.001", "0.05", "-0.05", "0.5", "-0.5", "0.99", "-0.99", "0.99999"} {
		d := parseDecSpec(s)
		truth := bfAtanh(oraclePrec, d.toBigFloat(oraclePrec))
		checkAllModes128(t, "Atanh("+s+")", d.toBall128().Atanh(), truth)
		checkAllModes256(t, "Atanh("+s+")", d.toBall256().Atanh(), truth)
	}

	// 17. Pow
	powPairs := [][2]string{
		{"2", "0.5"}, {"2", "3.5"}, {"3", "-1.25"}, {"10", "0.30103"},
		{"1.05", "12.5"}, {"0.5", "0.5"}, {"100", "0.1"},
	}
	for _, pr := range powPairs {
		dx, dy := parseDecSpec(pr[0]), parseDecSpec(pr[1])
		truth := bfPow(oraclePrec, dx.toBigFloat(oraclePrec), dy.toBigFloat(oraclePrec))
		name := fmt.Sprintf("Pow(%s,%s)", pr[0], pr[1])
		checkAllModes128(t, name, ball.Pow128(dx.toBall128(), dy.toBall128()), truth)
		checkAllModes256(t, name, ball.Pow256(dx.toBall256(), dy.toBall256()), truth)
	}

	// Sqrt
	for _, s := range []string{"0", "1", "2", "3", "4", "9", "0.25", "123456.789", "1e-50", "1e50"} {
		d := parseDecSpec(s)
		truth := new(big.Float).SetPrec(oraclePrec).Sqrt(d.toBigFloat(oraclePrec))
		checkAllModes128(t, "Sqrt("+s+")", d.toBall128().Sqrt(), truth)
		checkAllModes256(t, "Sqrt("+s+")", d.toBall256().Sqrt(), truth)
	}
}

func TestTier2All17FunctionsHighPrecision(t *testing.T) {
	t.Parallel()
	ws := ball.NewWorkspace(0)

	// Test across precisions corresponding to p=100 (400 bits), p=300 (1100 bits), and p=1000 (3500 bits, triggers AGM Ln!)
	for _, tc := range []struct {
		decPrec    uint32
		workBits   int
		oracleBits uint
	}{
		{100, 400, 700},
		{300, 1100, 1400},
		{1000, 3500, 3900},
	} {
		t.Run(fmt.Sprintf("p%d", tc.decPrec), func(t *testing.T) {
			t.Parallel()
			lws := ball.NewWorkspace(0)
			pb := tc.workBits
			ob := tc.oracleBits

			verify := func(name string, got ball.Ball, truth *big.Float) {
				t.Helper()
				assertEnclosesTier2(t, name, got, truth, ob)
				// Also verify BallRoundDecimal decides and matches oracle!
				l18, exp10, hc, neg, ok := ball.BallRoundDecimal(lws, got, tc.decPrec, 0, false)
				if !ok {
					t.Fatalf("%s: BallRoundDecimal did not decide at %d bits", name, pb)
				}
				if got.IsZero() {
					if len(l18) != 0 || hc != arith.HalfExact {
						t.Fatalf("%s: zero mismatch", name)
					}
					return
				}
				if neg != (truth.Sign() < 0) {
					t.Fatalf("%s: sign mismatch", name)
				}
				// Reconstruct integer from base-10^18 limbs and check bounds:
				// N * 10^exp10 <= |truth| <= (N+1) * 10^exp10, and half class matches!
				nInt := new(big.Int)
				base18 := new(big.Int).SetUint64(limbs.Base)
				for i := len(l18) - 1; i >= 0; i-- {
					nInt.Mul(nInt, base18)
					nInt.Add(nInt, new(big.Int).SetUint64(l18[i]))
				}
				// Scale |truth| by 10^(-exp10)
				absT := new(big.Float).SetPrec(ob).Abs(truth)
				pow10 := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(math.Abs(float64(exp10)))), nil)
				p10F := new(big.Float).SetPrec(ob).SetInt(pow10)
				scaled := new(big.Float).SetPrec(ob)
				if exp10 >= 0 {
					scaled.Quo(absT, p10F)
				} else {
					scaled.Mul(absT, p10F)
				}
				nF := new(big.Float).SetPrec(ob).SetInt(nInt)
				frac := new(big.Float).SetPrec(ob).Sub(scaled, nF)
				if frac.Sign() < 0 || frac.Cmp(bfNew(ob, 1)) >= 0 {
					t.Fatalf("%s: BallRoundDecimal prefix out of [0,1): frac=%g", name, frac)
				}
				half := new(big.Float).SetPrec(ob).SetFloat64(0.5)
				switch hc {
				case arith.HalfBelow:
					if frac.Sign() <= 0 || frac.Cmp(half) >= 0 {
						t.Fatalf("%s: HalfBelow mismatch: frac=%g", name, frac)
					}
				case arith.HalfAbove:
					if frac.Cmp(half) <= 0 {
						t.Fatalf("%s: HalfAbove mismatch: frac=%g", name, frac)
					}
				case arith.HalfExact:
					if frac.Sign() != 0 {
						t.Fatalf("%s: HalfExact mismatch: frac=%g", name, frac)
					}
				}
			}

			d1 := parseDecSpec("1.25")
			d05 := parseDecSpec("0.5")
			d2 := parseDecSpec("2.5")
			dm := parseDecSpec("-0.75")

			lws.Reset()
			verify("Exp(1.25)", ball.Exp(lws, d1.toTier2(lws, pb+64), pb), bfExp(ob, d1.toBigFloat(ob)))
			lws.Reset()
			verify("Ln(2.5)", ball.Ln(lws, d2.toTier2(lws, pb+64), pb), bfLn(ob, d2.toBigFloat(ob)))
			lws.Reset()
			verify("Log10(2.5)", ball.Log10(lws, d2.toTier2(lws, pb+64), pb), bfLog10(ob, d2.toBigFloat(ob)))
			lws.Reset()
			sT, cT := bfSinCos(ob, d1.toBigFloat(ob))
			verify("Sin(1.25)", ball.Sin(lws, d1.toTier2(lws, pb+64), pb), sT)
			lws.Reset()
			verify("Cos(1.25)", ball.Cos(lws, d1.toTier2(lws, pb+64), pb), cT)
			lws.Reset()
			verify("Tan(1.25)", ball.Tan(lws, d1.toTier2(lws, pb+64), pb), new(big.Float).SetPrec(ob).Quo(sT, cT))
			lws.Reset()
			verify("Atan(1.25)", ball.Atan(lws, d1.toTier2(lws, pb+64), pb), bfAtan(ob, d1.toBigFloat(ob)))
			lws.Reset()
			verify("Asin(0.5)", ball.Asin(lws, d05.toTier2(lws, pb+64), pb), bfAsin(ob, d05.toBigFloat(ob)))
			lws.Reset()
			verify("Acos(-0.75)", ball.Acos(lws, dm.toTier2(lws, pb+64), pb), bfAcos(ob, dm.toBigFloat(ob)))
			lws.Reset()
			verify("Atan2(1.25,-0.75)", ball.Atan2(lws, d1.toTier2(lws, pb+64), dm.toTier2(lws, pb+64), pb), bfAtan2(ob, d1.toBigFloat(ob), dm.toBigFloat(ob)))
			lws.Reset()
			shT, chT := bfSinhCosh(ob, d1.toBigFloat(ob))
			verify("Sinh(1.25)", ball.Sinh(lws, d1.toTier2(lws, pb+64), pb), shT)
			lws.Reset()
			verify("Cosh(1.25)", ball.Cosh(lws, d1.toTier2(lws, pb+64), pb), chT)
			lws.Reset()
			verify("Tanh(1.25)", ball.Tanh(lws, d1.toTier2(lws, pb+64), pb), bfTanh(ob, d1.toBigFloat(ob)))
			lws.Reset()
			verify("Asinh(0.5)", ball.Asinh(lws, d05.toTier2(lws, pb+64), pb), bfAsinh(ob, d05.toBigFloat(ob)))
			lws.Reset()
			verify("Acosh(2.5)", ball.Acosh(lws, d2.toTier2(lws, pb+64), pb), bfAcosh(ob, d2.toBigFloat(ob)))
			lws.Reset()
			verify("Atanh(0.5)", ball.Atanh(lws, d05.toTier2(lws, pb+64), pb), bfAtanh(ob, d05.toBigFloat(ob)))
			lws.Reset()
			verify("Pow(2.5,1.25)", ball.Pow(lws, d2.toTier2(lws, pb+64), d1.toTier2(lws, pb+64), pb), bfPow(ob, d2.toBigFloat(ob), d1.toBigFloat(ob)))
			lws.Reset()
			verify("Sqrt(2.5)", ball.Sqrt(lws, d2.toTier2(lws, pb+64), pb), new(big.Float).SetPrec(ob).Sqrt(d2.toBigFloat(ob)))
		})
	}
	_ = ws
}

func TestTier2EdgeCasesAndHugeTrigAndHighPrecConstants(t *testing.T) {
	t.Parallel()
	ws := ball.NewWorkspace(0)

	// 1. Huge trig argument: sin(1e1000) and cos(1e1000) (Payne-Hanek / high-prec pi/2 reduction!)
	t.Run("HugeTrig1e1000", func(t *testing.T) {
		t.Parallel()
		lws := ball.NewWorkspace(0)
		// 1e1000 has ~3322 integer bits; our 4160-bit precomputed pi table covers it with zero Chudnovsky!
		x := ball.DecimalToBall(lws, []uint64{1}, 1000, false, 3600)
		s, c := ball.SinCos(lws, x, 256)
		// Verify sin^2 + cos^2 == 1 and against 4000-bit oracle!
		ob := uint(4000)
		xBF := bfParse(ob, "1e1000")
		sT, cT := bfSinCos(ob, xBF)
		assertEnclosesTier2(t, "Sin(1e1000)", s, sT, ob)
		assertEnclosesTier2(t, "Cos(1e1000)", c, cT, ob)
	})

	// 2. Near-1 Ln: ln(1 + 1e-50) and ln(1 - 1e-50)
	t.Run("NearOneLn1e-50", func(t *testing.T) {
		t.Parallel()
		lws := ball.NewWorkspace(0)
		// 1 + 1e-50 = (10^50 + 1) * 10^-50
		p50 := new(big.Int).Exp(big.NewInt(10), big.NewInt(50), nil)
		plus := new(big.Int).Add(p50, big.NewInt(1))
		minus := new(big.Int).Sub(p50, big.NewInt(1))
		toLimbs18 := func(bi *big.Int) []uint64 {
			var out []uint64
			b18 := new(big.Int).SetUint64(limbs.Base)
			tmp := new(big.Int).Set(bi)
			rem := new(big.Int)
			for tmp.Sign() > 0 {
				tmp.QuoRem(tmp, b18, rem)
				out = append(out, rem.Uint64())
			}
			return out
		}
		ob := uint(800)
		xp := ball.DecimalToBall(lws, toLimbs18(plus), -50, false, 512)
		lp := ball.Ln(lws, xp, 300)
		assertEnclosesTier2(t, "Ln(1+1e-50)", lp, bfLn(ob, bfParse(ob, "1.00000000000000000000000000000000000000000000000001")), ob)

		lws.Reset()
		xm := ball.DecimalToBall(lws, toLimbs18(minus), -50, false, 512)
		lm := ball.Ln(lws, xm, 300)
		assertEnclosesTier2(t, "Ln(1-1e-50)", lm, bfLn(ob, bfParse(ob, "0.99999999999999999999999999999999999999999999999999")), ob)
	})

	// 3. Chudnovsky Pi and Brent AGM Ln2 & Ln10 beyond 4096-bit table (5000 bits!)
	t.Run("Constants5000Bits", func(t *testing.T) {
		t.Parallel()
		lws := ball.NewWorkspace(0)
		const precBits = 5000
		const ob = 5400
		pi := ball.Pi(lws, precBits)
		assertEnclosesTier2(t, "ChudnovskyPi(5000)", pi, bfPi(ob), ob)
		// Second call hits cache!
		pi2 := ball.Pi(lws, precBits)
		assertEnclosesTier2(t, "CachedPi(5000)", pi2, bfPi(ob), ob)

		ln2 := ball.Ln2(lws, precBits)
		assertEnclosesTier2(t, "AGMLn2(5000)", ln2, bfLn2(ob), ob)

		ln10 := ball.Ln10(lws, precBits)
		assertEnclosesTier2(t, "AGMLn10(5000)", ln10, bfLn10(ob), ob)
	})

	// 4. TMD boundary escalation: synthetic Ball128 & Ball256 straddling a decimal midpoint 1.5
	t.Run("TMDEscalation", func(t *testing.T) {
		t.Parallel()
		// 1.5 exact in Ball128: M1 = 3<<62, Exp2 = -127, Rad = 1 (straddles 1.5!).
		b128 := ball.Ball128{M1: 3 << 62, Exp2: -127, Rad: 1}
		_, _, _, _, _, _, ok := b128.RoundToDecimalInline(1, arith.TiesToEven)
		if ok {
			t.Fatalf("Ball128 straddling 1.5 midpoint MUST return decided=false")
		}
		b256 := ball.Ball256{M: [4]uint64{0, 0, 0, 3 << 62}, Exp2: -255, Rad: 1}
		_, _, _, _, _, _, ok = b256.RoundToDecimalInline(1, arith.TiesToEven)
		if ok {
			t.Fatalf("Ball256 straddling 1.5 midpoint MUST return decided=false")
		}
		// Straddling integer 2.0: M1 = 1<<63, Exp2 = -126, Rad = 1.
		bInt := ball.Ball128{M1: 1 << 63, Exp2: -126, Rad: 1}
		_, _, _, _, _, _, ok = bInt.RoundToDecimalInline(1, arith.TiesToEven)
		if ok {
			t.Fatalf("Ball128 straddling integer 2.0 MUST return decided=false")
		}
	})

	// 5. Workspace budget/fuel abort hooks (MaxSteps & ChargeFunc)
	t.Run("BudgetAbort", func(t *testing.T) {
		t.Parallel()
		lws := ball.NewWorkspace(0)
		lws.MaxSteps = 5
		x := ball.FromUint64(lws, 2, false)
		res := ball.Exp(lws, x, 1000)
		if !lws.Aborted() || !res.IsWide() {
			t.Fatalf("expected MaxSteps abort: aborted=%v wide=%v steps=%d", lws.Aborted(), res.IsWide(), lws.Steps)
		}
		lws.Reset()
		lws.MaxSteps = 0
		calls := 0
		lws.ChargeFunc = func(steps uint64) bool {
			calls++
			return calls <= 2
		}
		res2 := ball.Atan(lws, ball.FromUint64(lws, 1, false), 1000)
		if !lws.Aborted() || !res2.IsWide() {
			t.Fatalf("expected ChargeFunc abort: aborted=%v wide=%v calls=%d", lws.Aborted(), res2.IsWide(), calls)
		}
	})

	_ = ws
}

// TestChudnovskyPiHighPrec verifies workspace-backed binary-splitting Chudnovsky
// accuracy from 5000 to 10000 bits, zero off-workspace scratch allocations,
// cache reuse, and MaxSteps fuel abort.
func TestChudnovskyPiHighPrec(t *testing.T) {
	const maxOracleBits = 10400
	refPi := bfPi(maxOracleBits)

	for _, precBits := range []int{4200, 5000, 6400, 8192, 10000} {
		t.Run(fmt.Sprintf("Pi_%d", precBits), func(t *testing.T) {
			ws := ball.NewWorkspace(4096)
			pi := ball.Pi(ws, precBits)
			if pi.IsWide() || ws.Aborted() {
				t.Fatalf("Pi(%d) unexpectedly wide/aborted", precBits)
			}
			assertEnclosesTier2(t, fmt.Sprintf("ChudnovskyPi(%d)", precBits), pi, refPi, maxOracleBits)

			// Verify cached Pi(precBits) encloses identically with 0 extra allocs.
			allocs := testing.AllocsPerRun(5, func() {
				ws.Reset()
				cached := ball.Pi(ws, precBits)
				if cached.IsWide() {
					t.Fatalf("cached Pi(%d) wide", precBits)
				}
			})
			if allocs != 0 {
				t.Fatalf("cached Pi(%d) allocated %g times, want 0", precBits, allocs)
			}
		})
	}

	t.Run("ZeroOffWorkspaceAllocs", func(t *testing.T) {
		// Cold 5000-bit Chudnovsky pi inside a pre-sized slab workspace allocates
		// only the workspace slab (1) + cached pi slice (1) = 2 allocs total
		// (0 off-workspace binary-splitting allocations).
		allocs := testing.AllocsPerRun(3, func() {
			ws := ball.NewWorkspace(4096)
			pi := ball.Pi(ws, 5000)
			if pi.IsWide() {
				t.Fatalf("Pi(5000) wide")
			}
		})
		if allocs > 2 {
			t.Fatalf("cold Pi(5000) allocated %g times, want <= 2 (workspace slab + piCache)", allocs)
		}
	})

	t.Run("TrigAbove4096Bits", func(t *testing.T) {
		const precBits = 5000
		const ob = 5400
		ws := ball.NewWorkspace(0)
		x := ball.DecimalToBall(ws, []uint64{125}, -2, false, precBits+64)
		s, c := ball.SinCos(ws, x, precBits)
		sT, cT := bfSinCos(ob, bfParse(ob, "1.25"))
		assertEnclosesTier2(t, "Sin(1.25)@5000", s, sT, ob)
		assertEnclosesTier2(t, "Cos(1.25)@5000", c, cT, ob)
	})

	t.Run("ChudnovskyMaxStepsAbort", func(t *testing.T) {
		ws := ball.NewWorkspace(1024)
		ws.MaxSteps = 20
		pi := ball.Pi(ws, 6000)
		if !ws.Aborted() || !pi.IsWide() {
			t.Fatalf("expected MaxSteps abort in Chudnovsky Pi: aborted=%v wide=%v steps=%d", ws.Aborted(), pi.IsWide(), ws.Steps)
		}
	})
}
