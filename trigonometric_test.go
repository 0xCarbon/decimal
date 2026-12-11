// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"testing"

	"github.com/0xCarbon/decimal/core/cost"
)

// The independent trigonometric oracle. It shares no code with production: π
// from Euler's π/4 = atan(1/2) + atan(1/3); sin and cos from the Taylor
// polynomial of e^{ir} in exact rationals with remainder 3·|r|^{N+1}/(N+1)!;
// atan by the π/4 split; asin and acos by bisection on the oracle's sine; the
// hyperbolic functions from the Exp oracle, and their inverses by bisection on
// it. Final rounding reuses the exact big.Rat rounding of the exponential
// oracle.

// trigOracleSeriesError bounds the accumulated rounding of n operations
// on values of magnitude at most 4 at w bits of nearest rounding.
func trigOracleSeriesError(n int64, w uint) *big.Rat {
	return new(big.Rat).SetFrac(big.NewInt(16*(n+2)), new(big.Int).Lsh(big.NewInt(1), w))
}

// trigOracleAtanRat encloses atan u for a rational 0 ≤ u ≤ 1/2 by its
// alternating series at w = prec+64 bits: the first omitted term bounds the
// tail and trigOracleSeriesError every rounding, including u's.
func trigOracleAtanRat(u *big.Rat, prec uint) (lo, hi *big.Rat) {
	w := prec + 64
	eps := new(big.Float).SetMantExp(big.NewFloat(1), -int(prec)-8)
	uf := new(big.Float).SetPrec(w).SetRat(u)
	u2 := new(big.Float).SetPrec(w).Mul(uf, uf)
	pow := new(big.Float).SetPrec(w).Set(uf)
	sum := new(big.Float).SetPrec(w)
	for n := int64(0); ; n++ {
		term := new(big.Float).SetPrec(w).Quo(pow, big.NewFloat(float64(2*n+1)))
		if term.Cmp(eps) < 0 {
			t, _ := term.Rat(nil)
			bound := new(big.Rat).Add(t, trigOracleSeriesError(3*n, w))
			c, _ := sum.Rat(nil)
			return new(big.Rat).Sub(c, bound), new(big.Rat).Add(c, bound)
		}
		if n%2 == 0 {
			sum.Add(sum, term)
		} else {
			sum.Sub(sum, term)
		}
		pow.Mul(pow, u2)
	}
}

// trigOraclePi encloses π = 4·(atan(1/2) + atan(1/3)).
func trigOraclePi(prec uint) (lo, hi *big.Rat) {
	l2, h2 := trigOracleAtanRat(big.NewRat(1, 2), prec+4)
	l3, h3 := trigOracleAtanRat(big.NewRat(1, 3), prec+4)
	four := big.NewRat(4, 1)
	return new(big.Rat).Mul(four, new(big.Rat).Add(l2, l3)), new(big.Rat).Mul(four, new(big.Rat).Add(h2, h3))
}

// trigOracleCis encloses (cos r, sin r) for a rational |r| ≤ 1 from the
// real and imaginary parts of Σ (ir)^n/n! at w = prec+64 bits, with the
// common remainder 3·|r|^{N+1}/(N+1)! (e < 3) plus the rounding bound.
func trigOracleCis(r *big.Rat, prec uint) (cl, ch, sl, sh *big.Rat) {
	w := prec + 64
	eps := new(big.Float).SetMantExp(big.NewFloat(1), -int(prec)-8)
	rf := new(big.Float).SetPrec(w).SetRat(r)
	re, im := new(big.Float).SetPrec(w), new(big.Float).SetPrec(w)
	term := new(big.Float).SetPrec(w).SetInt64(1) // r^n/n!
	for n := int64(0); ; n++ {
		switch n % 4 {
		case 0:
			re.Add(re, term)
		case 1:
			im.Add(im, term)
		case 2:
			re.Sub(re, term)
		case 3:
			im.Sub(im, term)
		}
		term = new(big.Float).SetPrec(w).Quo(new(big.Float).SetPrec(w).Mul(term, rf), big.NewFloat(float64(n+1)))
		if new(big.Float).Abs(term).Cmp(eps) < 0 {
			t, _ := new(big.Float).Abs(term).Rat(nil)
			bound := new(big.Rat).Add(new(big.Rat).Mul(big.NewRat(3, 1), t), trigOracleSeriesError(3*n, w))
			c, _ := re.Rat(nil)
			s, _ := im.Rat(nil)
			return new(big.Rat).Sub(c, bound), new(big.Rat).Add(c, bound), new(big.Rat).Sub(s, bound), new(big.Rat).Add(s, bound)
		}
	}
}

// trigOracleSinCos encloses sin x and cos x for a rational x after reducing
// by the oracle's π with an exact rational quotient: x = r + q·π/2.
func trigOracleSinCos(x *big.Rat, prec uint) (sl, sh, cl, ch *big.Rat) {
	extra := uint(new(big.Int).Abs(new(big.Int).Quo(x.Num(), x.Denom())).BitLen())
	pl, ph := trigOraclePi(prec + extra + 16)
	mid := new(big.Rat).Quo(new(big.Rat).Mul(x, big.NewRat(4, 1)), new(big.Rat).Add(pl, ph))
	q := new(big.Int).Quo(new(big.Int).Add(new(big.Int).Mul(mid.Num(), big.NewInt(2)), mid.Denom()), new(big.Int).Mul(mid.Denom(), big.NewInt(2)))
	if mid.Sign() < 0 {
		q.Sub(q, big.NewInt(1))
	}
	qr := new(big.Rat).SetInt(q)
	// r ∈ [x − q·π_hi/2, x − q·π_lo/2] for q ≥ 0 (and swapped for q < 0).
	a := new(big.Rat).Sub(x, new(big.Rat).Mul(qr, new(big.Rat).Quo(ph, big.NewRat(2, 1))))
	b := new(big.Rat).Sub(x, new(big.Rat).Mul(qr, new(big.Rat).Quo(pl, big.NewRat(2, 1))))
	if a.Cmp(b) > 0 {
		a, b = b, a
	}
	ca, _, sa, _ := trigOracleCis(a, prec+8)
	_, cbh, _, sbh := trigOracleCis(b, prec+8)
	_, cah, _, _ := trigOracleCis(a, prec+8)
	cbl, _, _, _ := trigOracleCis(b, prec+8)
	// sin rises on |r| ≤ 1; cos peaks at zero.
	sl, sh = sa, sbh
	cl, ch = minRat(ca, cbl), maxRat(cah, cbh)
	if a.Sign() <= 0 && b.Sign() >= 0 {
		ch = big.NewRat(1, 1)
	}
	switch new(big.Int).And(q, big.NewInt(3)).Int64() {
	case 1:
		sl, sh, cl, ch = cl, ch, neg(sh), neg(sl)
	case 2:
		sl, sh, cl, ch = neg(sh), neg(sl), neg(ch), neg(cl)
	case 3:
		sl, sh, cl, ch = neg(ch), neg(cl), sl, sh
	}
	return sl, sh, cl, ch
}

func neg(r *big.Rat) *big.Rat { return new(big.Rat).Neg(r) }

func minRat(a, b *big.Rat) *big.Rat {
	if a.Cmp(b) < 0 {
		return a
	}
	return b
}

func maxRat(a, b *big.Rat) *big.Rat {
	if a.Cmp(b) > 0 {
		return a
	}
	return b
}

// trigOracleAtan encloses atan u for any rational u by the π/4 split:
// |u| ≤ 1/2 directly; 1/2 < u ≤ 1 as π/4 + atan((u−1)/(u+1)); u > 1 as
// π/2 − atan(1/u).
func trigOracleAtan(u *big.Rat, prec uint) (lo, hi *big.Rat) {
	if u.Sign() < 0 {
		l, h := trigOracleAtan(neg(u), prec)
		return neg(h), neg(l)
	}
	one := big.NewRat(1, 1)
	pl, ph := trigOraclePi(prec + 8)
	switch {
	case u.Cmp(big.NewRat(1, 2)) <= 0:
		return trigOracleAtanRat(u, prec)
	case u.Cmp(one) <= 0:
		v := new(big.Rat).Quo(new(big.Rat).Sub(u, one), new(big.Rat).Add(u, one))
		l, h := trigOracleAtan(v, prec)
		return new(big.Rat).Add(new(big.Rat).Quo(pl, big.NewRat(4, 1)), l), new(big.Rat).Add(new(big.Rat).Quo(ph, big.NewRat(4, 1)), h)
	default:
		l, h := trigOracleAtan(new(big.Rat).Inv(u), prec)
		return new(big.Rat).Sub(new(big.Rat).Quo(pl, big.NewRat(2, 1)), h), new(big.Rat).Sub(new(big.Rat).Quo(ph, big.NewRat(2, 1)), l)
	}
}

// trigOracleInvert brackets the θ in [lo, hi] with f(θ) = target for an
// increasing f enclosed by fenc, by bisection at rational points until the
// bracket is narrower than 2^−prec.
func trigOracleInvert(fenc func(*big.Rat) (*big.Rat, *big.Rat), target, lo, hi *big.Rat, prec uint) (*big.Rat, *big.Rat) {
	width := new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Lsh(big.NewInt(1), prec))
	lo, hi = new(big.Rat).Set(lo), new(big.Rat).Set(hi)
	for new(big.Rat).Sub(hi, lo).Cmp(width) > 0 {
		mid := new(big.Rat).Quo(new(big.Rat).Add(lo, hi), big.NewRat(2, 1))
		fl, fh := fenc(mid)
		switch {
		case fh.Cmp(target) < 0:
			lo = mid
		case fl.Cmp(target) > 0:
			hi = mid
		default:
			return nil, nil // undecided at this precision
		}
	}
	return lo, hi
}

type trigTestKind uint8

const (
	evalSin trigTestKind = iota
	evalCos
	evalTan
	evalAsin
	evalAcos
	evalAtan
	evalAtan2
	evalSinh
	evalCosh
	evalTanh
	evalAsinh
	evalAcosh
	evalAtanh
)

func trigTestRemedy(kind trigTestKind) string {
	switch kind {
	case evalSin:
		return sinRemedy
	case evalCos:
		return cosRemedy
	case evalTan:
		return tanRemedy
	case evalAsin:
		return asinRemedy
	case evalAcos:
		return acosRemedy
	case evalAtan:
		return atanRemedy
	case evalAtan2:
		return atan2Remedy
	case evalSinh:
		return sinhRemedy
	case evalCosh:
		return coshRemedy
	case evalTanh:
		return tanhRemedy
	case evalAsinh:
		return asinhRemedy
	case evalAcosh:
		return acoshRemedy
	case evalAtanh:
		return atanhRemedy
	}
	return ""
}

// trigOracleHyper encloses sinh, cosh or tanh of a rational from the Exp
// oracle.
func trigOracleHyper(kind trigTestKind, a *big.Rat, prec uint) (lo, hi *big.Rat) {
	el, eh := oracleExp(a, prec+64)
	il, ih := oracleExp(neg(a), prec+64)
	two := big.NewRat(2, 1)
	switch kind {
	case evalSinh:
		return new(big.Rat).Quo(new(big.Rat).Sub(el, ih), two), new(big.Rat).Quo(new(big.Rat).Sub(eh, il), two)
	case evalCosh:
		return new(big.Rat).Quo(new(big.Rat).Add(el, il), two), new(big.Rat).Quo(new(big.Rat).Add(eh, ih), two)
	}
	// tanh = (e^a − e^−a)/(e^a + e^−a), rising in e^a for a ≥ 0.
	if a.Sign() < 0 {
		l, h := trigOracleHyper(kind, neg(a), prec)
		return neg(h), neg(l)
	}
	return new(big.Rat).Quo(new(big.Rat).Sub(el, ih), new(big.Rat).Add(el, ih)),
		new(big.Rat).Quo(new(big.Rat).Sub(eh, il), new(big.Rat).Add(eh, il))
}

// trigOracle encloses kind at x (and y for Atan2) or reports that the
// bracket is still undecided.
func trigOracle(kind trigTestKind, x, y *big.Rat, prec uint) (lo, hi *big.Rat) {
	pl, ph := trigOraclePi(prec + 8)
	switch kind {
	case evalSin, evalCos, evalTan:
		sl, sh, cl, ch := trigOracleSinCos(x, prec)
		switch kind {
		case evalSin:
			return sl, sh
		case evalCos:
			return cl, ch
		}
		if cl.Sign() != ch.Sign() {
			return nil, nil
		}
		qs := []*big.Rat{new(big.Rat).Quo(sl, cl), new(big.Rat).Quo(sl, ch), new(big.Rat).Quo(sh, cl), new(big.Rat).Quo(sh, ch)}
		lo, hi = qs[0], qs[0]
		for _, q := range qs[1:] {
			lo, hi = minRat(lo, q), maxRat(hi, q)
		}
		return lo, hi
	case evalAtan:
		return trigOracleAtan(x, prec)
	case evalAtan2:
		// Quadrant from the signs, angle from the ratio.
		if x.Sign() == 0 {
			l, h := new(big.Rat).Quo(pl, big.NewRat(2, 1)), new(big.Rat).Quo(ph, big.NewRat(2, 1))
			if y.Sign() < 0 {
				return neg(h), neg(l)
			}
			return l, h
		}
		l, h := trigOracleAtan(new(big.Rat).Quo(y, x), prec)
		if x.Sign() < 0 {
			if y.Sign() >= 0 {
				return new(big.Rat).Add(l, pl), new(big.Rat).Add(h, ph)
			}
			return new(big.Rat).Sub(l, ph), new(big.Rat).Sub(h, pl)
		}
		return l, h
	case evalAsin, evalAcos:
		sin := func(t *big.Rat) (*big.Rat, *big.Rat) {
			l, h, _, _ := trigOracleSinCos(t, prec+16)
			return l, h
		}
		a := new(big.Rat).Abs(x)
		l, h := trigOracleInvert(sin, a, new(big.Rat), big.NewRat(16, 10), prec)
		if l == nil {
			return nil, nil
		}
		if kind == evalAsin {
			if x.Sign() < 0 {
				return neg(h), neg(l)
			}
			return l, h
		}
		// acos x = π/2 − asin x.
		if x.Sign() < 0 {
			l, h = neg(h), neg(l)
		}
		return new(big.Rat).Sub(new(big.Rat).Quo(pl, big.NewRat(2, 1)), h), new(big.Rat).Sub(new(big.Rat).Quo(ph, big.NewRat(2, 1)), l)
	case evalSinh, evalCosh, evalTanh:
		return trigOracleHyper(kind, x, prec)
	}
	// Inverse hyperbolic functions from the root-reduced logarithm
	// oracle and directed big.Float square roots: asinh a = ln(a+√(a²+1)),
	// acosh a = ln(a+√(a²−1)), atanh a = ½·ln((1+a)/(1−a)), each rising in
	// its inner expression.
	a := new(big.Rat).Abs(x)
	one := big.NewRat(1, 1)
	var innerLo, innerHi *big.Rat
	if kind == evalAtanh {
		r := new(big.Rat).Quo(new(big.Rat).Add(one, a), new(big.Rat).Sub(one, a))
		innerLo, innerHi = r, r
	} else {
		w := prec + 64
		sq := new(big.Rat).Mul(a, a)
		if kind == evalAsinh {
			sq.Add(sq, one)
		} else {
			sq.Sub(sq, one)
		}
		sl := oracleSqrt(oracleFloat(w, big.ToNegativeInf).SetRat(sq), w, false)
		sh := oracleSqrt(oracleFloat(w, big.ToPositiveInf).SetRat(sq), w, true)
		innerLo = new(big.Rat).Add(a, oracleFloatRat(sl))
		innerHi = new(big.Rat).Add(a, oracleFloatRat(sh))
	}
	l, _ := trigOracleLnRat(innerLo, prec)
	_, h := trigOracleLnRat(innerHi, prec)
	if kind == evalAtanh {
		l.Quo(l, big.NewRat(2, 1))
		h.Quo(h, big.NewRat(2, 1))
	}
	if x.Sign() < 0 {
		return neg(h), neg(l)
	}
	return l, h
}

// trigOracleLnRat encloses ln r for a rational r ≥ 1 with the power of ten
// kept symbolic.
func trigOracleLnRat(r *big.Rat, prec uint) (lo, hi *big.Rat) {
	k := int64(0)
	m := new(big.Rat).Set(r)
	ten := big.NewRat(10, 1)
	for m.Cmp(ten) >= 0 {
		m.Quo(m, ten)
		k++
	}
	lo, hi = oracleLnMantissa(m, prec+64)
	if k > 0 {
		tl, th := oracleLnTen(prec + 64)
		kr := big.NewRat(k, 1)
		lo.Add(lo, new(big.Rat).Mul(kr, tl))
		hi.Add(hi, new(big.Rat).Mul(kr, th))
	}
	return lo, hi
}

// trigCall runs one public context form.
func trigCall(kind trigTestKind, x, y Decimal, ctx Context) (Decimal, Conditions, error) {
	switch kind {
	case evalSin:
		return ctx.Sin(x)
	case evalCos:
		return ctx.Cos(x)
	case evalTan:
		return ctx.Tan(x)
	case evalAsin:
		return ctx.Asin(x)
	case evalAcos:
		return ctx.Acos(x)
	case evalAtan:
		return ctx.Atan(x)
	case evalAtan2:
		return ctx.Atan2(y, x)
	case evalSinh:
		return ctx.Sinh(x)
	case evalCosh:
		return ctx.Cosh(x)
	case evalTanh:
		return ctx.Tanh(x)
	case evalAsinh:
		return ctx.Asinh(x)
	case evalAcosh:
		return ctx.Acosh(x)
	default:
		return ctx.Atanh(x)
	}
}

var trigKinds = []trigTestKind{evalSin, evalCos, evalTan, evalAsin, evalAcos, evalAtan, evalAtan2, evalSinh, evalCosh, evalTanh, evalAsinh, evalAcosh, evalAtanh}

// trigRandomInput draws an operand of 1–12 digits in the kind's domain.
func trigRandomInput(rng *rand.Rand, kind trigTestKind) Decimal {
	digits := 1 + rng.IntN(12)
	c := int64(1)
	for range digits - 1 {
		c = 10*c + rng.Int64N(10)
	}
	var adj int
	switch kind {
	case evalAsin, evalAcos, evalAtanh:
		adj = -1 - rng.IntN(4)
	case evalAcosh:
		adj = rng.IntN(4)
	case evalSinh, evalCosh, evalTanh:
		adj = rng.IntN(5) - 3
	default:
		adj = rng.IntN(9) - 4
	}
	d := New(c, int32(adj-digits+1))
	if kind != evalAcosh && rng.IntN(2) == 0 {
		d = d.Neg()
	}
	return d
}

// TestTrigonometricMatchesOracleInEveryMode checks that all rounding modes
// certify the thirteen functions against the independent oracle.
func TestTrigonometricMatchesOracleInEveryMode(t *testing.T) {
	t.Parallel()
	for idx, kind := range trigKinds {
		t.Run(fmt.Sprint(kind), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewPCG(67, uint64(idx+1)))
			trigDifferential(t, rng, kind)
		})
	}
}

func trigDifferential(t *testing.T, rng *rand.Rand, kind trigTestKind) {
	{
		checked := 0
		for i := range 24 {
			x := trigRandomInput(rng, kind)
			y := trigRandomInput(rng, evalAtan)
			if kind == evalAcosh && x.Equal(One()) {
				x = New(2, 0) // Acosh(1) is the exact case, tested separately
			}
			p := uint32(1 + rng.IntN(24))
			mode := inexactModes[i%len(inexactModes)]
			xr, yr := oracleRat(x), oracleRat(y)
			want := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) {
				lo, hi := trigOracle(kind, xr, yr, prec)
				if lo == nil {
					return big.NewRat(-1, 1), big.NewRat(1, 1) // undecided: refine
				}
				return lo, hi
			}, int64(p), mode)
			got, c, err := trigCall(kind, x, y, mustContext(t, p, mode))
			oracleMatch(t, fmt.Sprintf("kind %d (%s, %s) p=%d %v", kind, x, y, p, mode), got, c, err, want)
			checked++
		}
		if checked < 24 {
			t.Fatalf("kind %d: only %d cases", kind, checked)
		}
	}
}

// TestTrigonometricOracleSelfChecks pins the oracle on published values.
func TestTrigonometricOracleSelfChecks(t *testing.T) {
	t.Parallel()
	check := func(name string, lo, hi *big.Rat, want string) {
		t.Helper()
		r, ok := enclosureRound(lo, hi, 20, TowardZero)
		if !ok || r.String() != want {
			t.Fatalf("%s: %v %v, want %s", name, r, ok, want)
		}
	}
	pl, ph := trigOraclePi(200)
	check("π", pl, ph, "+31415926535897932384E-19")
	sl, sh, cl, ch := trigOracleSinCos(big.NewRat(1, 1), 200)
	check("sin 1", sl, sh, "+84147098480789650665E-20")
	check("cos 1", cl, ch, "+54030230586813971740E-20")
	lo, hi := trigOracleAtan(big.NewRat(1, 2), 200)
	check("atan 1/2", lo, hi, "+46364760900080611621E-20")
	lo, hi = trigOracleHyper(evalSinh, big.NewRat(1, 1), 200)
	check("sinh 1", lo, hi, "+11752011936438014568E-19")
}

// TestTrigonometricExactCasesAndDomains covers exact cases, domains
// and exact-context refusals.
func TestTrigonometricExactCasesAndDomains(t *testing.T) {
	t.Parallel()
	zero, one := Zero(), One()
	for _, tc := range []struct {
		kind trigTestKind
		x, y Decimal
		want string
	}{
		{evalSin, zero, zero, "0"}, {evalCos, zero, zero, "1"}, {evalTan, New(0, -5), zero, "0"},
		{evalAsin, zero, zero, "0"}, {evalAcos, one, zero, "0"}, {evalAcos, New(100, -2), zero, "0"},
		{evalAtan, zero, zero, "0"}, {evalAtan2, New(5, 0), zero, "0"}, {evalSinh, zero, zero, "0"},
		{evalCosh, zero, zero, "1"}, {evalTanh, zero, zero, "0"}, {evalAsinh, zero, zero, "0"},
		{evalAcosh, one, zero, "0"}, {evalAtanh, zero, zero, "0"},
	} {
		for _, ctx := range []Context{{}, mustContext(t, 3, Exact), Decimal64()} {
			got, c, err := trigCall(tc.kind, tc.x, tc.y, ctx)
			if err != nil || got.String() != tc.want || got.Exponent() != 0 || c != 0 {
				t.Fatalf("kind %d exact: %s E%d %v %v", tc.kind, got, got.Exponent(), c, err)
			}
		}
	}
	for _, tc := range []struct {
		kind trigTestKind
		x, y Decimal
		err  error
	}{
		{evalAsin, New(11, -1), zero, ErrInvalidOperation}, {evalAcos, New(-2, 0), zero, ErrInvalidOperation},
		{evalAtanh, one, zero, ErrDivisionByZero}, {evalAtanh, one.Neg(), zero, ErrDivisionByZero},
		{evalAtanh, New(2, 0), zero, ErrInvalidOperation}, {evalAcosh, New(9, -1), zero, ErrInvalidOperation},
		{evalAcosh, New(-5, 0), zero, ErrInvalidOperation}, {evalAtan2, zero, zero, ErrInvalidOperation},
	} {
		_, c, err := trigCall(tc.kind, tc.x, tc.y, mustContext(t, 9, TiesToEven))
		var oe *Error
		if !errors.Is(err, tc.err) || !errors.As(err, &oe) || c != 0 {
			t.Fatalf("kind %d domain: %v", tc.kind, err)
		}
	}
	var ce *Error
	for _, kind := range trigKinds {
		x := New(5, -1)
		if kind == evalAcosh {
			x = New(2, 0)
		}
		_, _, err := trigCall(kind, x, One(), Context{})
		if !errors.As(err, &ce) || ce.Code != 0 || ce.Condition != Inexact || ce.Remedy != trigTestRemedy(kind) || ce.Remedy == "" {
			t.Fatalf("kind %d bare refusal: %v", kind, err)
		}
		if _, _, err := trigCall(kind, x, One(), mustContext(t, 9, Exact)); !errors.Is(err, ErrInexact) {
			t.Fatalf("kind %d Exact: %v", kind, err)
		}
	}
	// Domain edges are valid and inexact: Asin(±1) = ±π/2, Acos(−1) = π.
	for _, tc := range []struct {
		kind trigTestKind
		x    Decimal
		want string
	}{{evalAsin, One(), "1.570796326794897"}, {evalAsin, One().Neg(), "-1.570796326794897"}, {evalAcos, One().Neg(), "3.141592653589793"}} {
		got, c, err := trigCall(tc.kind, tc.x, Zero(), mustContext(t, 16, TiesToEven))
		if err != nil || got.String() != tc.want || c&Inexact == 0 {
			t.Fatalf("kind %d at %s = %s %v %v", tc.kind, tc.x, got, c, err)
		}
	}
	// The negative x-axis is +π, the vertical axis ±π/2.
	for _, tc := range []struct {
		y, x Decimal
		want string
	}{
		{zero, New(-5, 0), "3.141592653589793"}, {New(3, 0), zero, "1.570796326794897"}, {New(-3, 0), zero, "-1.570796326794897"},
	} {
		got, c, err := mustContext(t, 16, TiesToEven).Atan2(tc.y, tc.x)
		if err != nil || got.String() != tc.want || c&Inexact == 0 {
			t.Fatalf("atan2(%s, %s) = %s %v %v", tc.y, tc.x, got, c, err)
		}
	}
}

// TestTrigonometricTinyArguments covers tiny arguments: every odd
// function and Cos/Cosh settle a tiny operand in one stage through the
// one-sided filters, with the displacement's direction.
func TestTrigonometricTinyArguments(t *testing.T) {
	t.Parallel()
	ctx := mustContext(t, 16, TowardZero)
	for _, s := range []string{"1E-1000000", "-3E-2147483000", "1.25E-400"} {
		x, _ := Parse(s)
		for _, kind := range trigKinds {
			if kind == evalAcos || kind == evalAcosh || kind == evalAtan2 {
				continue
			}
			got, c, err := trigCall(kind, x, Zero(), ctx.WithBudget(Budget{MaxWork: 1 << 24}))
			if err != nil {
				t.Fatalf("kind %d at %s: %v", kind, s, err)
			}
			// Toward zero: functions above their center keep it, below drop one unit.
			var above bool
			switch kind {
			case evalTan, evalSinh, evalAsin, evalAtanh, evalCosh:
				above = true
			}
			center := x.Abs()
			if kind == evalCos || kind == evalCosh {
				center = One()
			}
			mag := got.Abs()
			if above {
				if mag.Compare(center) != 0 || c != Inexact|Rounded|roundingDirection(false, got.negative()) {
					t.Fatalf("kind %d at %s = %s %v", kind, s, got, c)
				}
			} else if mag.Compare(center) >= 0 || c&Inexact == 0 {
				t.Fatalf("kind %d at %s = %s %v", kind, s, got, c)
			}
		}
	}
	// Acos near zero is π/2 − x: no filter, but 1 ± x must stay admitted.
	for _, tc := range []struct {
		x   string
		ctx Context
	}{{"1E-200", Decimal64()}, {"-1E-500", mustContext(t, 16, TiesToEven)}, {"1E-6000", Decimal128()}, {"1E-2147483648", mustContext(t, 16, TowardZero)}} {
		x, _ := Parse(tc.x)
		got, c, err := tc.ctx.Acos(x)
		p := int64(tc.ctx.Precision())
		want := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) {
			pl, ph := trigOraclePi(prec + 16)
			half := big.NewRat(1, 2)
			// |acos x − π/2| = |asin x| ≤ |x| + |x|³ < 10^−199 for these
			// |x| ≤ 10^−200 (1E−2147483648 has no big.Rat form).
			slack := new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Exp(big.NewInt(10), big.NewInt(199), nil))
			return new(big.Rat).Sub(new(big.Rat).Mul(pl, half), slack), new(big.Rat).Add(new(big.Rat).Mul(ph, half), slack)
		}, p, tc.ctx.Rounding())
		oracleMatch(t, "Acos("+tc.x+")", got, c, err, want)
	}
	// Unguarded, a p-digit result below 1E−2147483648 has no stored exponent.
	if _, _, err := mustContext(t, 16, TiesToEven).Sin(New(1, -2147483648)); !errors.Is(err, ErrExponentRange) {
		t.Fatalf("Sin(1E-2147483648): %v", err)
	}
	got, c, err := Decimal64().Sin(New(1, -2147483648))
	if err != nil || !got.isZero() || c != Subnormal|Underflow|Inexact|Rounded|Decreased {
		t.Fatalf("guarded tiny: %s %v %v", got, c, err)
	}
}

// TestTrigonometricLargeArgumentsAndSaturation covers huge
// reduction and saturation: reductions of hundreds of digits certify
// against the oracle; a finite quota refuses 1E+2000000000 before its π
// arena exists; Tanh saturates below one; huge Asinh and Acosh are small
// computations.
func TestTrigonometricLargeArgumentsAndSaturation(t *testing.T) {
	// π/2, π and 2π to 70 digits put the reduced interval next to zero, where
	// cos peaks (its enclosure must not assume monotonicity).
	for _, s := range []string{"1E+300", "-7.25E+120", "1.5707963267948966192313216916397514420985846996875529104874722962",
		"3.141592653589793238462643383279502884197169399375105820974944592307816",
		"6.283185307179586476925286766559005768394338798750211641949889184615633",
		// (10^20+1)·π/2 and (10^40+3)·π/2 to about 80 fractional digits.
		"157079632679489661924.70296549077004082908979166039504249084581431507837322479792222755564947",
		"15707963267948966192313216916397514420990.5593858559137947324169266140012857573407472392367854420477567992"} {
		x, _ := Parse(s)
		for _, kind := range []trigTestKind{evalSin, evalCos, evalTan} {
			want := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) {
				lo, hi := trigOracle(kind, oracleRat(x), nil, prec)
				if lo == nil {
					return big.NewRat(-1, 1), big.NewRat(1, 1)
				}
				return lo, hi
			}, 16, TiesToEven)
			got, c, err := trigCall(kind, x, Zero(), mustContext(t, 16, TiesToEven))
			oracleMatch(t, fmt.Sprintf("kind %d at %s", kind, s), got, c, err, want)
		}
	}
	// 300-digit reduction certifies cleanly.
	if _, _, err := mustContext(t, 16, TiesToEven).Sin(New(1, 300)); err != nil {
		t.Fatalf("Sin(1E+300): %v", err)
	}
	huge := New(1, 2000000000)
	w := uint64(1 << 22)
	bound, _ := cost.BoundEvaluation(Budget{MaxWork: w})
	var err error
	used := coldAllocatedWithin(func() {
		_, _, err = mustContext(t, 16, TiesToEven).WithBudget(Budget{MaxWork: w}).Sin(huge)
	}, bound.HeapBytes)
	var limit *Error
	if !errors.As(err, &limit) || limit.Resource == 0 || used > 1<<20 {
		t.Fatalf("Sin(1E+2000000000) at W=%d: %v after %d bytes", w, err, used)
	}
	for _, tc := range []struct {
		mode RoundingMode
		want string
		c    Conditions
	}{{TiesToEven, "1.000000000000000", Inexact | Rounded | Increased}, {TowardZero, "0.9999999999999999", Inexact | Rounded | Decreased}} {
		// 1E+9 stays in exp's range; 1E+11 and beyond saturate from the
		// range filter.
		for _, x := range []Decimal{New(1, 9), New(1, 11), New(1, 2147483647)} {
			got, c, err := mustContext(t, 16, tc.mode).Tanh(x)
			if err != nil || got.String() != tc.want || c != tc.c {
				t.Fatalf("Tanh(%s) %v = %s %v %v", x, tc.mode, got, c, err)
			}
		}
	}
	// asinh a ∈ (ln 2a, ln 2a + 1/(4a²)] and acosh a ∈ (ln 2a − 1/a², ln 2a).
	a := New(1, 2000)
	for _, kind := range []trigTestKind{evalAsinh, evalAcosh} {
		want := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) {
			lo, hi := oracleLn(New(2, 2000), prec)
			slack := new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Exp(big.NewInt(10), big.NewInt(3999), nil))
			if kind == evalAsinh {
				return lo, hi.Add(hi, slack)
			}
			return lo.Sub(lo, slack), hi
		}, 16, TiesToEven)
		got, c, err := trigCall(kind, a, Zero(), mustContext(t, 16, TiesToEven))
		oracleMatch(t, fmt.Sprintf("kind %d at 1E+2000", kind), got, c, err, want)
	}
	// Sinh and Cosh beyond the range filter overflow under guards.
	for _, kind := range []trigTestKind{evalSinh, evalCosh} {
		got, c, err := trigCall(kind, New(-1, 12), Zero(), Decimal64())
		wantSign := kind == evalSinh
		if err != nil || c&Overflow == 0 || got.negative() != wantSign {
			t.Fatalf("kind %d at -1E+12: %s %v %v", kind, got, c, err)
		}
	}
}

// TestTrigonometricSharedLedgerAndInventory covers the budget and zero-alloc
// Tier-1 behavior of the trigonometric functions.
func TestTrigonometricSharedLedgerAndInventory(t *testing.T) {
	x := New(12345, -2)
	for _, kind := range []trigTestKind{evalSin, evalAsin, evalAsinh, evalAtan2, evalAcosh} {
		arg := x
		switch kind {
		case evalAsin:
			arg = New(7, -1)
		case evalAcosh:
			arg = New(3, 0)
		}
		b := Budget{MaxWork: 1 << 22}
		if _, _, err := trigCall(kind, arg, New(-2, 0), mustContext(t, 30, TiesToEven).WithBudget(b)); err != nil {
			t.Fatalf("kind %d budgeted: %v", kind, err)
		}
		n := testing.AllocsPerRun(20, func() {
			if _, _, err := trigCall(kind, arg, New(-2, 0), mustContext(t, 16, TiesToEven)); err != nil {
				t.Fatal(err)
			}
		})
		if n != 0 {
			t.Fatalf("kind %d: %v allocations at p=16, want 0", kind, n)
		}
	}
}

// TestCosineEnclosesWideReducedIntervals covers arguments near multiples of
// pi at 46 digits: x = 10^45 + k + 1/2 puts the reduced angle near 0 where cos
// peaks, testing high-precision range reduction across all rounding modes.
func TestCosineEnclosesWideReducedIntervals(t *testing.T) {
	t.Parallel()
	for _, k := range []int64{331, 686, 57464, 57819} {
		x := MustParse(fmt.Sprintf("1%045d.5", k))
		xr := oracleRat(x)
		for p := uint32(1); p <= 4; p++ {
			for _, mode := range inexactModes {
				want := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) {
					return trigOracle(evalCos, xr, nil, prec)
				}, int64(p), mode)
				got, c, err := mustContext(t, p, mode).Cos(x)
				oracleMatch(t, fmt.Sprintf("Cos(%s) p=%d %v", x, p, mode), got, c, err, want)
			}
		}
	}
}

// TestTrigonometricBesideRoundingBoundaries checks Sin, Cos, and Atan on
// arguments constructed right next to decimal rounding boundaries across both
// Tier-1 (p=9, 16, 34) and Tier-2 (p=40) in all 7 inexact rounding modes.
func TestTrigonometricBesideRoundingBoundaries(t *testing.T) {
	t.Parallel()
	kernels := []struct {
		name    string
		kind    trigTestKind
		seed    func(float64) float64
		rising  bool
		targets []float64
	}{
		{"sin", evalSin, math.Asin, true, []float64{0.0731, 0.6953}},
		{"cos", evalCos, math.Acos, false, []float64{0.7288, 0.9819}},
		{"atan", evalAtan, math.Tan, true, []float64{0.1437, 0.3162, 0.7071, 1.2345}},
	}
	for _, p := range []uint32{9, 16, 34, 40} {
		t.Run(fmt.Sprintf("p=%d", p), func(t *testing.T) {
			t.Parallel()
			prec := uint(4*p + 128)
			for _, k := range kernels {
				for _, target := range k.targets {
					// Find a decimal neighbor whose output lies right beside a p-digit grid point.
					exp := -int64(p) - 2
					unit := oraclePow10(exp)
					gExp := -int64(p)
					if target >= 1 {
						gExp = 1 - int64(p)
					}
					unitG := oraclePow10(gExp)
					tr := new(big.Rat).Quo(new(big.Rat).SetFloat64(target), unitG)
					g := new(big.Rat).Mul(new(big.Rat).SetInt(new(big.Int).Quo(tr.Num(), tr.Denom())), unitG)
					gf, _ := g.Float64()
					side := func(n *big.Int) int {
						lo, hi := trigOracle(k.kind, new(big.Rat).Mul(new(big.Rat).SetInt(n), unit), nil, prec)
						if lo.Cmp(g) > 0 {
							return 1
						}
						if hi.Cmp(g) < 0 {
							return -1
						}
						lo, hi = trigOracle(k.kind, new(big.Rat).Mul(new(big.Rat).SetInt(n), unit), nil, prec*2)
						if lo.Cmp(g) > 0 {
							return 1
						}
						return -1
					}
					n0, _ := new(big.Rat).Quo(new(big.Rat).SetFloat64(k.seed(gf)), unit).Float64()
					sr := new(big.Rat).Quo(big.NewRat(1, 1e12), unit)
					span := new(big.Int).Add(new(big.Int).Quo(sr.Num(), sr.Denom()), big.NewInt(2))
					nb, _ := new(big.Float).SetFloat64(n0).Int(nil)
					lo, hi := new(big.Int).Sub(nb, span), new(big.Int).Add(nb, span)
					dir := 1
					if !k.rising {
						dir = -1
					}
					for new(big.Int).Sub(hi, lo).Cmp(big.NewInt(1)) > 0 {
						mid := new(big.Int).Rsh(new(big.Int).Add(lo, hi), 1)
						if side(mid) == dir {
							hi = mid
						} else {
							lo = mid
						}
					}
					for _, n := range []*big.Int{lo, hi} {
						x, err := Parse(fmt.Sprintf("%sE%d", n.String(), exp))
						if err != nil {
							t.Fatal(err)
						}
						xr := oracleRat(x)
						for _, mode := range inexactModes {
							want := oracleDecide(t, func(pr uint) (*big.Rat, *big.Rat) {
								return trigOracle(k.kind, xr, nil, pr)
							}, int64(p), mode)
							got, c, err := trigCall(k.kind, x, Zero(), mustContext(t, p, mode))
							oracleMatch(t, fmt.Sprintf("%s(%s) p=%d %v", k.name, x, p, mode), got, c, err, want)
						}
					}
				}
			}
		})
	}
}
