// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"sync"
	"testing"

	"github.com/0xCarbon/decimal/core/ball"
	"github.com/0xCarbon/decimal/core/cost"
)

// The independent evaluation oracle. It shares no code
// with the production evaluator: Exp reduces by powers of three and bounds
// exp(−u) by alternating partial sums; Ln takes eight directed square roots
// of the normalized mantissa and bounds log(1+t) by alternating partial
// sums; every binary rounding is outward and the final rounding compares
// exact rationals with the decimal grid. An ambiguous oracle interval
// refines; agreement at two precisions is never used as a certificate.

// oracleRat is d as an exact rational.
func oracleRat(d Decimal) *big.Rat {
	r, ok := new(big.Rat).SetString(d.String())
	if !ok {
		panic("oracle: unparsable " + d.String())
	}
	return r
}

func oracleFloat(prec uint, mode big.RoundingMode) *big.Float {
	return new(big.Float).SetPrec(prec).SetMode(mode)
}

func oracleFloatRat(f *big.Float) *big.Rat {
	r, _ := f.Rat(nil)
	return r
}

// oracleExp encloses e^x for |x| ≤ 10^4 at about prec bits.
func oracleExp(x *big.Rat, prec uint) (lo, hi *big.Rat) {
	if x.Sign() == 0 {
		return big.NewRat(1, 1), big.NewRat(1, 1)
	}
	u := new(big.Rat).Abs(x)
	half := big.NewRat(1, 2)
	s := 0
	for u.Cmp(half) > 0 {
		u.Quo(u, big.NewRat(3, 1))
		s++
	}
	// exp(−u) for 0 < u ≤ 1/2 in big.Float at w bits: its alternating terms
	// decrease, so the first omitted term (below the last added one) bounds
	// the tail; trigOracleSeriesError bounds every rounding, and u's own
	// rounding moves exp(−u) by at most 2^−w.
	w := prec + uint(4*s) + 64
	eps := new(big.Float).SetMantExp(big.NewFloat(1), -int(prec)-4*s-16)
	uf := new(big.Float).SetPrec(w).SetRat(u)
	term := new(big.Float).SetPrec(w).SetInt64(1)
	sum := new(big.Float).SetPrec(w).SetInt64(1)
	var n int64
	for n = 1; ; n++ {
		term = new(big.Float).SetPrec(w).Quo(new(big.Float).SetPrec(w).Mul(term, uf), big.NewFloat(float64(n)))
		term.Neg(term)
		sum.Add(sum, term)
		if new(big.Float).Abs(term).Cmp(eps) < 0 {
			break
		}
	}
	t, _ := new(big.Float).Abs(term).Rat(nil)
	bound := new(big.Rat).Add(t, trigOracleSeriesError(3*n+2, w))
	c, _ := sum.Rat(nil)
	below, above := new(big.Rat).Sub(c, bound), new(big.Rat).Add(c, bound)
	work := prec + uint(4*s) + 64
	l := oracleFloat(work, big.ToNegativeInf).SetRat(below)
	h := oracleFloat(work, big.ToPositiveInf).SetRat(above)
	for range s {
		l2 := oracleFloat(work, big.ToNegativeInf).Mul(l, l)
		l = oracleFloat(work, big.ToNegativeInf).Mul(l2, l)
		h2 := oracleFloat(work, big.ToPositiveInf).Mul(h, h)
		h = oracleFloat(work, big.ToPositiveInf).Mul(h2, h)
	}
	if x.Sign() < 0 {
		return oracleFloatRat(l), oracleFloatRat(h)
	}
	one := big.NewFloat(1)
	return oracleFloatRat(oracleFloat(work, big.ToNegativeInf).Quo(one, h)),
		oracleFloatRat(oracleFloat(work, big.ToPositiveInf).Quo(one, l))
}

// oracleSqrt returns a directed square root, verified by exact squaring.
func oracleSqrt(x *big.Float, prec uint, up bool) *big.Float {
	s := oracleFloat(prec, big.ToNearestEven).Sqrt(x)
	ulp := new(big.Float).SetMantExp(big.NewFloat(1), s.MantExp(nil)-int(prec)+1)
	for {
		sq := new(big.Float).SetPrec(2*prec+8).Mul(s, s)
		if c := sq.Cmp(x); up && c >= 0 || !up && c <= 0 {
			return s
		}
		if up {
			s = new(big.Float).SetPrec(prec+8).Add(s, ulp)
		} else {
			s = new(big.Float).SetPrec(prec+8).Sub(s, ulp)
		}
	}
}

// oracleLnMantissa encloses ln m for a rational m in [1, 10] from
// ln m = 256·ln(m^(1/256)) and the alternating series of log(1+t).
func oracleLnMantissa(m *big.Rat, prec uint) (lo, hi *big.Rat) {
	work := prec + 96
	l := oracleFloat(work, big.ToNegativeInf).SetRat(m)
	h := oracleFloat(work, big.ToPositiveInf).SetRat(m)
	for range 8 {
		l = oracleSqrt(l, work, false)
		h = oracleSqrt(h, work, true)
	}
	k := big.NewFloat(256)
	lo = oracleFloatRat(oracleFloat(work, big.ToNegativeInf).Mul(oracleLog1p(l, work, false), k))
	hi = oracleFloatRat(oracleFloat(work, big.ToPositiveInf).Mul(oracleLog1p(h, work, true), k))
	return lo, hi
}

// oracleLog1p bounds log r for r in [1, 2) by the alternating series of
// log(1+t), t = r−1: even partial sums lie below, odd ones above. Each
// term's magnitude is rounded against the bound's direction.
func oracleLog1p(r *big.Float, work uint, upper bool) *big.Float {
	down, up := big.ToNegativeInf, big.ToPositiveInf
	sumMode := down
	if upper {
		sumMode = up
	}
	t := oracleFloat(work, sumMode).Sub(r, big.NewFloat(1))
	sum := oracleFloat(work, sumMode)
	if t.Sign() <= 0 {
		return sum
	}
	eps := new(big.Float).SetMantExp(big.NewFloat(1), -int(work)-16)
	powLo, powHi := oracleFloat(work, down).Set(t), oracleFloat(work, up).Set(t)
	for n := int64(1); ; n++ {
		if n > 1 {
			powLo = oracleFloat(work, down).Mul(powLo, t)
			powHi = oracleFloat(work, up).Mul(powHi, t)
		}
		positive := n%2 == 1
		// A term added to a lower bound, or subtracted from an upper one,
		// is rounded down; the others are rounded up.
		var term *big.Float
		if positive != upper {
			term = oracleFloat(work, up).Quo(powHi, big.NewFloat(float64(n)))
		} else {
			term = oracleFloat(work, down).Quo(powLo, big.NewFloat(float64(n)))
		}
		if positive {
			sum = oracleFloat(work, sumMode).Add(sum, term)
		} else {
			sum = oracleFloat(work, sumMode).Sub(sum, term)
		}
		if term.Cmp(eps) < 0 && positive == upper {
			return sum
		}
	}
}

// oracleLn10 caches ln 10's enclosure per precision within the test run.
var (
	oracleLn10Mu sync.RWMutex
	oracleLn10   = map[uint][2]*big.Rat{}
)

func oracleLnTen(prec uint) (lo, hi *big.Rat) {
	oracleLn10Mu.RLock()
	c, ok := oracleLn10[prec]
	oracleLn10Mu.RUnlock()
	if ok {
		return c[0], c[1]
	}
	lo, hi = oracleLnMantissa(big.NewRat(10, 1), prec)
	oracleLn10Mu.Lock()
	if existing, ok := oracleLn10[prec]; ok {
		oracleLn10Mu.Unlock()
		return existing[0], existing[1]
	}
	oracleLn10[prec] = [2]*big.Rat{lo, hi}
	oracleLn10Mu.Unlock()
	return lo, hi
}

// oracleLn encloses ln x for x > 0 with the power of ten kept symbolic.
func oracleLn(x Decimal, prec uint) (lo, hi *big.Rat) {
	v := coefficientViewOf(x)
	digits, _ := arithmeticDigits(&v)
	k := int64(x.exponent()) + int64(digits) - 1
	m := new(big.Rat).SetFrac(oracleCoefficient(x), new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)-1), nil))
	lo, hi = oracleLnMantissa(m, prec+uint(4*digits))
	if k != 0 {
		tl, th := oracleLnTen(prec + 64)
		kr := big.NewRat(k, 1)
		if k > 0 {
			lo.Add(lo, new(big.Rat).Mul(kr, tl))
			hi.Add(hi, new(big.Rat).Mul(kr, th))
		} else {
			lo.Add(lo, new(big.Rat).Mul(kr, th))
			hi.Add(hi, new(big.Rat).Mul(kr, tl))
		}
	}
	return lo, hi
}

// oracleCoefficient is x's coefficient as a big.Int magnitude.
func oracleCoefficient(x Decimal) *big.Int {
	v := coefficientViewOf(x)
	c := new(big.Int)
	base := new(big.Int).SetUint64(decimalLimbBase)
	for i := v.count - 1; i >= 0; i-- {
		c.Mul(c, base).Add(c, new(big.Int).SetUint64(v.limb(i)))
	}
	return c
}

// oracleLog10 encloses log10 x as ln x / ln 10.
func oracleLog10(x Decimal, prec uint) (lo, hi *big.Rat) {
	l, h := oracleLn(x, prec)
	tl, th := oracleLnTen(prec + 64)
	if l.Sign() >= 0 {
		lo = new(big.Rat).Quo(l, th)
	} else {
		lo = new(big.Rat).Quo(l, tl)
	}
	if h.Sign() >= 0 {
		hi = new(big.Rat).Quo(h, tl)
	} else {
		hi = new(big.Rat).Quo(h, th)
	}
	return lo, hi
}

// oracleRounded is a correctly rounded unguarded result: sign, coefficient
// and exponent, with the direction relative to the value.
type oracleRounded struct {
	coefficient *big.Int
	exponent    int64
	negative    bool
	increased   bool
}

func (o oracleRounded) String() string {
	s := "+"
	if o.negative {
		s = "-"
	}
	return fmt.Sprintf("%s%sE%d", s, o.coefficient, o.exponent)
}

// enclosureRound rounds a value v in [lo, hi], v different from every decimal
// grid point and midpoint, to p digits in mode; false while the interval
// does not decide it.
func enclosureRound(lo, hi *big.Rat, p int64, mode RoundingMode) (oracleRounded, bool) {
	if lo.Sign() != hi.Sign() || lo.Sign() == 0 {
		return oracleRounded{}, false
	}
	negative := lo.Sign() < 0
	a, b := new(big.Rat).Abs(lo), new(big.Rat).Abs(hi)
	if negative {
		a, b = b, a
	}
	e := oracleAdjusted(a)
	if oracleAdjusted(b) != e {
		return oracleRounded{}, false
	}
	q := oraclePow10(e - p + 1)
	na, fa := oracleFloorFrac(a, q)
	nb, fb := oracleFloorFrac(b, q)
	half := big.NewRat(1, 2)
	if na.Cmp(nb) != 0 || (fa.Cmp(half) < 0) != (fb.Cmp(half) < 0) || fa.Cmp(half) == 0 || fb.Cmp(half) == 0 || fa.Sign() == 0 {
		return oracleRounded{}, false
	}
	above := fa.Cmp(half) > 0
	var away bool
	switch mode {
	case TowardZero:
	case AwayFromZero:
		away = true
	case TowardPositiveInfinity:
		away = !negative
	case TowardNegativeInfinity:
		away = negative
	default: // nearest modes: no ties for these values
		away = above
	}
	n := na
	if away {
		n = new(big.Int).Add(na, big.NewInt(1))
	}
	exponent := e - p + 1
	if n.Cmp(new(big.Int).Exp(big.NewInt(10), big.NewInt(p), nil)) == 0 {
		n.Quo(n, big.NewInt(10))
		exponent++
	}
	return oracleRounded{coefficient: n, exponent: exponent, negative: negative, increased: away != negative}, true
}

// oracleAdjusted is ⌊log10 a⌋ for a > 0.
func oracleAdjusted(a *big.Rat) int64 {
	num, den := a.Num(), a.Denom()
	e := int64(len(num.String())) - int64(len(den.String()))
	for oraclePow10(e).Cmp(a) > 0 {
		e--
	}
	for oraclePow10(e+1).Cmp(a) <= 0 {
		e++
	}
	return e
}

func oraclePow10(e int64) *big.Rat {
	if e >= 0 {
		return new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(e), nil))
	}
	return new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Exp(big.NewInt(10), big.NewInt(-e), nil))
}

// oracleFloorFrac is ⌊a/q⌋ and the fraction a/q − ⌊a/q⌋.
func oracleFloorFrac(a, q *big.Rat) (*big.Int, *big.Rat) {
	r := new(big.Rat).Quo(a, q)
	n := new(big.Int).Quo(r.Num(), r.Denom())
	return n, r.Sub(r, new(big.Rat).SetInt(n))
}

// oracleDecide refines an enclosure until it rounds.
func oracleDecide(t *testing.T, enclose func(prec uint) (lo, hi *big.Rat), p int64, mode RoundingMode) oracleRounded {
	t.Helper()
	for prec := uint(4*p + 64); prec < 1<<16; prec *= 2 {
		lo, hi := enclose(prec)
		if lo.Cmp(hi) > 0 {
			t.Fatalf("oracle: inverted enclosure")
		}
		if r, ok := enclosureRound(lo, hi, p, mode); ok {
			return r
		}
	}
	t.Fatalf("oracle: undecided")
	return oracleRounded{}
}

// oracleMatch checks a library result against the oracle's rounding.
func oracleMatch(t *testing.T, name string, got Decimal, conditions Conditions, err error, want oracleRounded) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: error %v, want %v", name, err, want)
	}
	coefficient := oracleCoefficient(got)
	stripped := new(big.Int).Set(want.coefficient)
	if got.negative() != want.negative || coefficient.Cmp(stripped) != 0 || int64(got.exponent()) != want.exponent {
		t.Fatalf("%s: got %s (coefficient %s E%d), want %s", name, got, coefficient, got.exponent(), want)
	}
	direction := Decreased
	if want.increased {
		direction = Increased
	}
	if conditions != Inexact|Rounded|direction {
		t.Fatalf("%s: conditions %v, want %v", name, conditions, Inexact|Rounded|direction)
	}
}

// TestOracleSelfChecks pins the oracle itself on hand-derived values, so a
// wrong oracle cannot vacuously agree with the evaluator.
func TestOracleSelfChecks(t *testing.T) {
	t.Parallel()
	check := func(name string, lo, hi *big.Rat, want string) {
		t.Helper()
		r, ok := enclosureRound(lo, hi, 20, TowardZero)
		if !ok || r.String() != want {
			t.Fatalf("%s: %v %v, want %s", name, r, ok, want)
		}
	}
	lo, hi := oracleExp(big.NewRat(1, 1), 200)
	check("e", lo, hi, "+27182818284590452353E-19")
	lo, hi = oracleExp(big.NewRat(-1, 1), 200)
	check("1/e", lo, hi, "+36787944117144232159E-20")
	lo, hi = oracleLn(New(2, 0), 200)
	check("ln2", lo, hi, "+69314718055994530941E-20")
	lo, hi = oracleLn(New(1, -3), 200)
	check("ln 0.001", lo, hi, "-69077552789821370520E-19")
	lo, hi = oracleLog10(New(2, 0), 200)
	check("log10 2", lo, hi, "+30102999566398119521E-20")
}

// TestBallConstantsEncloseOracle certifies core/ball's Pi, Ln2 and Ln10
// enclosures (both precomputed tables and high-precision AGM/Chudnovsky
// computations) against the independent oracle.
func TestBallConstantsEncloseOracle(t *testing.T) {
	t.Parallel()
	c10lo, c10hi := oracleLnTen(4400)
	c2lo, c2hi := oracleLnMantissa(big.NewRat(2, 1), 4400)
	pilo, pihi := trigOraclePi(4400)
	ballToRatBounds := func(b ball.Ball) (lo, hi *big.Rat) {
		midInt := new(big.Int)
		for i := len(b.Mid) - 1; i >= 0; i-- {
			midInt.Lsh(midInt, 64).Or(midInt, new(big.Int).SetUint64(b.Mid[i]))
		}
		if b.Negative {
			midInt.Neg(midInt)
		}
		scale := func(v *big.Int, e int64) *big.Rat {
			r := new(big.Rat).SetInt(v)
			if e >= 0 {
				return r.Mul(r, new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), uint(e))))
			}
			return r.Quo(r, new(big.Rat).SetInt(new(big.Int).Lsh(big.NewInt(1), uint(-e))))
		}
		mid := scale(midInt, b.Exp)
		rad := scale(new(big.Int).SetUint64(uint64(b.RadMant)), b.RadExp)
		return new(big.Rat).Sub(mid, rad), new(big.Rat).Add(mid, rad)
	}
	ws := ball.NewWorkspace(0)
	for _, precBits := range []int{128, 256, 1024, 4200} {
		ws.Reset()
		for _, tc := range []struct {
			name   string
			got    ball.Ball
			lo, hi *big.Rat
		}{
			{"ln10", ball.Ln10(ws, precBits), c10lo, c10hi},
			{"ln2", ball.Ln2(ws, precBits), c2lo, c2hi},
			{"pi", ball.Pi(ws, precBits), pilo, pihi},
		} {
			glo, ghi := ballToRatBounds(tc.got)
			if glo.Cmp(tc.lo) > 0 || ghi.Cmp(tc.hi) < 0 {
				t.Fatalf("%s precBits=%d excludes the oracle value", tc.name, precBits)
			}
		}
	}
}

// TestEvaluationRefinesAmbiguousStages checks that TMD boundary inputs refine
// without a hidden cap: e^x within 10^-60 of 2.5 (and 2.5E-398 subnormal under
// Decimal64) must certify in the exact direction proved by the oracle.
func TestEvaluationRefinesAmbiguousStages(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		x    string
		want string
		c    Conditions
	}{
		{"-915.5125762797560271739770717526089435537882912543433819934725367031", "3E-398", Subnormal | Underflow | Inexact | Rounded | Increased},
		{"-915.5125762797560271739770717526089435537882912543433819934725367032", "2E-398", Subnormal | Underflow | Inexact | Rounded | Decreased},
	} {
		x, _ := Parse(tc.x)
		got, c, err := Decimal64().WithBudget(Budget{MaxWork: 1 << 26}).Exp(x)
		if err != nil || got.String() != tc.want || c != tc.c {
			t.Fatalf("exp(%s) = %s %v %v, want %s %v", tc.x, got, c, err, tc.want, tc.c)
		}
	}
	for _, tc := range []struct {
		x    string
		want string
	}{
		{"0.916290731874155065183527211768011071450101219908262467791967881981", "3"},
		{"0.916290731874155065183527211768011071450101219908262467791967881980", "2"},
	} {
		x, _ := Parse(tc.x)
		got, c, err := mustContext(t, 1, TiesToEven).Exp(x)
		if err != nil || got.String() != tc.want || c&Inexact == 0 {
			t.Fatalf("exp(%s) = %s %v %v, want %s", tc.x, got, c, err, tc.want)
		}
	}
}

// TestEvaluationBudgetBoundsWholeCall checks the bounded attempt:
// with finite units W every call either succeeds or refuses with
// *Error, and its cumulative allocation stays within BoundEvaluation(W).HeapBytes.
func TestEvaluationBudgetBoundsWholeCall(t *testing.T) {
	two, _ := Parse("2")
	half, _ := Parse("0.5")
	tie, _ := Parse("5.0625")
	near, _ := Parse("1.000000000000000000000000000001")
	refined, _ := Parse("0.916290731874155065183527211768011071450101219908262467791967881981")
	calls := []struct {
		name string
		run  func(Budget) (Decimal, error)
	}{
		{"Exp p16", func(b Budget) (Decimal, error) {
			r, _, err := mustContext(t, 16, TiesToEven).WithBudget(b).Exp(New(15, -1))
			return r, err
		}},
		{"Exp p120", func(b Budget) (Decimal, error) {
			r, _, err := mustContext(t, 120, TowardZero).WithBudget(b).Exp(New(-37, -1))
			return r, err
		}},
		{"Exp 0", func(b Budget) (Decimal, error) {
			res, _, resErr := (Context{}.WithBudget(b)).Exp(Zero())
			return res, resErr
		}},
		{"Ln near one", func(b Budget) (Decimal, error) {
			r, _, err := mustContext(t, 30, TiesToEven).WithBudget(b).Ln(near)
			return r, err
		}},
		{"Log10", func(b Budget) (Decimal, error) {
			r, _, err := mustContext(t, 25, AwayFromZero).WithBudget(b).Log10(New(3, 0))
			return r, err
		}},
		{"Log10 exact", func(b Budget) (Decimal, error) {
			res, _, resErr := (Context{}.WithBudget(b)).Log10(New(1, 40))
			return res, resErr
		}},
		{"Pow irrational", func(b Budget) (Decimal, error) {
			r, _, err := mustContext(t, 20, TiesToEven).WithBudget(b).PowDecimal(two, half)
			return r, err
		}},
		{"Pow tie", func(b Budget) (Decimal, error) {
			r, _, err := mustContext(t, 2, TiesToEven).WithBudget(b).PowDecimal(tie, half)
			return r, err
		}},
		{"Pow exact bare", func(b Budget) (Decimal, error) {
			res, _, resErr := (Context{}.WithBudget(b)).PowDecimal(tie, half)
			return res, resErr
		}},
		{"Pow int32", func(b Budget) (Decimal, error) {
			res, _, resErr := (Context{}.WithBudget(b)).PowDecimal(New(123, -2), New(7, 0))
			return res, resErr
		}},
		{"Exp refined", func(b Budget) (Decimal, error) {
			r, _, err := mustContext(t, 1, TiesToEven).WithBudget(b).Exp(refined)
			return r, err
		}},
	}
	for _, call := range calls {
		minimal := uint64(1)
		for hi := uint64(1); ; hi *= 2 {
			if _, err := call.run(Budget{MaxWork: hi}); err == nil {
				lo := hi / 2
				for lo+1 < hi {
					mid := lo + (hi-lo)/2
					if _, err := call.run(Budget{MaxWork: mid}); err == nil {
						hi = mid
					} else {
						lo = mid
					}
				}
				minimal = hi
				break
			}
			if hi > 1<<28 {
				t.Fatalf("%s: no finite budget succeeds", call.name)
			}
		}
		for _, w := range []uint64{minimal, minimal - 1, minimal / 2, minimal / 7, 1} {
			if w == 0 {
				continue
			}
			bound, err := cost.BoundEvaluation(Budget{MaxWork: w})
			if err != nil {
				t.Fatal(err)
			}
			var got error
			used := coldAllocatedWithin(func() { _, got = call.run(Budget{MaxWork: w}) }, bound.HeapBytes)
			if used > bound.HeapBytes {
				t.Fatalf("%s W=%d: allocated %d > bound %d", call.name, w, used, bound.HeapBytes)
			}
			var limit *Error
			if w < minimal && (!errors.As(got, &limit) || limit.Resource == 0 || limit.Resource != AxisWork || limit.Limit != w || !errors.Is(got, ErrInsufficientStorage)) {
				t.Fatalf("%s W=%d: %v, want a unit refusal", call.name, w, got)
			}
			if w == minimal && got != nil {
				t.Fatalf("%s W=%d: %v", call.name, w, got)
			}
		}
	}
}

// TestEvaluationDigitCapRefusal checks the result digit axis: the cap
// counts stored digits and refuses with its own resource identity.
func TestEvaluationDigitCapRefusal(t *testing.T) {
	t.Parallel()
	ctx := mustContext(t, 20, TiesToEven)
	for _, run := range []func(Budget) error{
		func(b Budget) error { _, _, err := ctx.WithBudget(b).Exp(New(2, 0)); return err },
		func(b Budget) error { _, _, err := ctx.WithBudget(b).Ln(New(2, 0)); return err },
		func(b Budget) error { _, _, err := (Context{}.WithBudget(b)).Log10(New(1, 25)); return err },
		func(b Budget) error {
			_, _, err := (Context{}.WithBudget(b)).PowDecimal(New(4, 0), New(25, 0))
			return err
		},
		func(b Budget) error {
			_, _, err := (Context{}.WithBudget(b)).PowDecimal(New(4, 0), New(10000000000005, -1))
			return err
		},
	} {
		var limit *Error
		if err := run(Budget{MaxDigits: 1}); !errors.As(err, &limit) || limit.Resource == 0 || limit.Resource != AxisDigits || limit.Limit != 1 {
			t.Fatalf("digit cap: %v", err)
		}
		err := run(Budget{MaxDigits: 1 << 20})
		if err != nil && !errors.Is(err, ErrInexact) && !(errors.As(err, &limit) && limit.Limit == 1<<20) {
			t.Fatalf("admitted cap: %v", err)
		}
	}
}

// TestEvaluationFailureIdentities checks physical versus quota refusal.
func TestEvaluationFailureIdentities(t *testing.T) {
	t.Parallel()
	ev := newEvaluator(Budget{})
	_ = ev.arena(math.MaxUint64 / 4)
	_, _, err := ev.failure("Context.Exp")
	var op *Error
	if !errors.As(err, &op) || op.Resource != 0 || !errors.Is(err, ErrInsufficientStorage) || op.Op != "Context.Exp" {
		t.Fatalf("physical refusal: %v", err)
	}
	var limit *Error
	for i, s := range []string{"Exp", "Ln", "Log10", "PowDecimal"} {
		var err error
		b := Budget{MaxWork: 1}
		switch i {
		case 0:
			_, _, err = mustContext(t, 9, TiesToEven).WithBudget(b).Exp(New(2, 0))
		case 1:
			_, _, err = mustContext(t, 9, TiesToEven).WithBudget(b).Ln(New(2, 0))
		case 2:
			_, _, err = mustContext(t, 9, TiesToEven).WithBudget(b).Log10(New(2, 0))
		default:
			_, _, err = mustContext(t, 9, TiesToEven).WithBudget(b).PowDecimal(New(2, 0), New(5, -1))
		}
		if !errors.As(err, &limit) || limit.Resource == 0 || limit.Op != fmt.Sprintf("Context.%s", s) {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

// TestEvaluationFinalizationOrder checks the evaluation domain and finalization order.
func TestEvaluationFinalizationOrder(t *testing.T) {
	tiny := Budget{MaxWork: 1}
	half, _ := Parse("0.5")
	ctx := mustContext(t, 9, TiesToEven)
	if _, _, err := ctx.WithBudget(tiny).Ln(New(-1, 0)); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("Ln(-1): %v", err)
	}
	if _, _, err := ctx.WithBudget(tiny).PowDecimal(Zero(), half.Neg()); !errors.Is(err, ErrDivisionByZero) {
		t.Fatalf("0^-0.5: %v", err)
	}
	var limit *Error
	if _, _, err := ctx.WithBudget(tiny).PowDecimal(New(-4, 0), half); !errors.As(err, &limit) || limit.Resource == 0 {
		t.Fatalf("(-4)^0.5 at W=1: %v", err)
	}
	if _, _, err := ctx.WithBudget(Budget{MaxWork: 1 << 20}).PowDecimal(New(-4, 0), half); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("(-4)^0.5: %v", err)
	}
	exact := mustContext(t, 9, Exact)
	if _, _, err := exact.WithBudget(tiny).Exp(New(2, 0)); !errors.Is(err, ErrInexact) {
		t.Fatalf("Exp(2) Exact: %v", err)
	}
	trap, err := ctx.WithTraps(Inexact)
	if err != nil {
		t.Fatal(err)
	}
	w := uint64(1 << 20)
	bound, _ := cost.BoundEvaluation(Budget{MaxWork: w})
	var got Decimal
	var c Conditions
	used := coldAllocatedWithin(func() { got, c, err = trap.WithBudget(Budget{MaxWork: w}).Ln(New(2, 0)) }, bound.HeapBytes)
	var ce *Error
	if !errors.As(err, &ce) || ce.Code != 0 || ce.Condition != Inexact || got.String() != "0.693147181" || c != Rounded|Increased || used > bound.HeapBytes {
		t.Fatalf("trapped Ln(2): %s %v %v, %d > %d", got, c, err, used, bound.HeapBytes)
	}
}

// TestEvaluationEasyExactAtHugePrecision checks exact results at precision 2^32-1.
func TestEvaluationEasyExactAtHugePrecision(t *testing.T) {
	ctx := mustContext(t, math.MaxUint32, TiesToEven)
	half, _ := Parse("0.5")
	for _, tc := range []struct {
		name string
		run  func() (Decimal, Conditions, error)
		want string
	}{
		{"Exp(0)", func() (Decimal, Conditions, error) { return ctx.Exp(Zero()) }, "1"},
		{"Ln(1)", func() (Decimal, Conditions, error) { return ctx.Ln(One()) }, "0"},
		{"Log10(1E+5)", func() (Decimal, Conditions, error) { return ctx.Log10(New(1, 5)) }, "5"},
		{"4^0.5", func() (Decimal, Conditions, error) { return ctx.PowDecimal(New(4, 0), half) }, "2"},
		{"1^1E+300", func() (Decimal, Conditions, error) { return ctx.PowDecimal(One(), New(1, 300)) }, "1"},
	} {
		var got Decimal
		var c Conditions
		var err error
		used := coldAllocatedWithin(func() { got, c, err = tc.run() }, 4096)
		if err != nil || got.String() != tc.want || c != 0 || used > 4096 {
			t.Fatalf("%s: %s %v %v after %d bytes", tc.name, got, c, err, used)
		}
	}
}

// TestEvaluationLongScanExhaustsUnits checks that scanning a near-1 operand
// charges its digit scan and settles accurately without giant precision.
func TestEvaluationLongScanExhaustsUnits(t *testing.T) {
	x, err := Parse("1." + fmt.Sprintf("%0100000d", 0) + "123456789")
	if err != nil {
		t.Fatal(err)
	}
	ctx := mustContext(t, 5, TiesToEven)
	w := uint64(20000)
	bound, _ := cost.BoundEvaluation(Budget{MaxWork: w})
	var limit *Error
	used := coldAllocatedWithin(func() { _, _, err = ctx.WithBudget(Budget{MaxWork: w}).Ln(x) }, bound.HeapBytes)
	if !errors.As(err, &limit) || limit.Resource == 0 || used > bound.HeapBytes {
		t.Fatalf("long scan: %v after %d > %d bytes", err, used, bound.HeapBytes)
	}
	got, c, err := ctx.Ln(x)
	if err != nil || got.String() != "1.2346E-100001" || c != Inexact|Rounded|Increased {
		t.Fatalf("Ln(1+1.23456789E-100001) = %s %v %v", got, c, err)
	}
}

// TestEvaluationScanIsCharged checks that exact Log10(10^100000) charges its scan.
func TestEvaluationScanIsCharged(t *testing.T) {
	t.Parallel()
	x, err := Parse("1" + fmt.Sprintf("%0100000d", 0))
	if err != nil {
		t.Fatal(err)
	}
	var limit *Error
	if _, _, err := (Context{}.WithBudget(Budget{MaxWork: 90000})).Log10(x); !errors.As(err, &limit) || limit.Resource == 0 {
		t.Fatalf("scan below quota: %v", err)
	}
	got, _, err := (Context{}.WithBudget(Budget{MaxWork: 200000})).Log10(x)
	if err != nil || got.String() != "100000" {
		t.Fatalf("Log10(1E+100000) = %s %v", got, err)
	}
}

// TestTranscendentalTier1ZeroAllocs verifies that all 17 transcendental
// operations run with 0 heap allocations at both p=16 (Ball128) and p=34 (Ball256).
func TestTranscendentalTier1ZeroAllocs(t *testing.T) {
	x := MustParse("1.234567890123456")
	u := MustParse("0.543210987654321")
	y := MustParse("2.345678901234567")
	for _, tc := range []struct {
		name string
		ctx  Context
	}{
		{"p16", Decimal64()},
		{"p34", Decimal128()},
	} {
		ctx := tc.ctx
		ops := []struct {
			name string
			fn   func() error
		}{
			{"Exp", func() error { _, _, err := ctx.Exp(x); return err }},
			{"Ln", func() error { _, _, err := ctx.Ln(y); return err }},
			{"Log10", func() error { _, _, err := ctx.Log10(y); return err }},
			{"Sin", func() error { _, _, err := ctx.Sin(x); return err }},
			{"Cos", func() error { _, _, err := ctx.Cos(x); return err }},
			{"Tan", func() error { _, _, err := ctx.Tan(x); return err }},
			{"Asin", func() error { _, _, err := ctx.Asin(u); return err }},
			{"Acos", func() error { _, _, err := ctx.Acos(u); return err }},
			{"Atan", func() error { _, _, err := ctx.Atan(x); return err }},
			{"Atan2", func() error { _, _, err := ctx.Atan2(x, y); return err }},
			{"Sinh", func() error { _, _, err := ctx.Sinh(x); return err }},
			{"Cosh", func() error { _, _, err := ctx.Cosh(x); return err }},
			{"Tanh", func() error { _, _, err := ctx.Tanh(x); return err }},
			{"Asinh", func() error { _, _, err := ctx.Asinh(x); return err }},
			{"Acosh", func() error { _, _, err := ctx.Acosh(y); return err }},
			{"Atanh", func() error { _, _, err := ctx.Atanh(u); return err }},
			{"PowDecimal", func() error { _, _, err := ctx.PowDecimal(y, x); return err }},
		}
		for _, op := range ops {
			allocs := testing.AllocsPerRun(50, func() {
				if err := op.fn(); err != nil {
					t.Fatal(err)
				}
			})
			if allocs != 0 {
				t.Errorf("%s/%s allocated %g times, want 0", op.name, tc.name, allocs)
			}
		}
	}
}

// TestSessionTranscendentalReuse verifies that Session reuses its internal
// ball.Workspace across repeated high-precision calls.
func TestSessionTranscendentalReuse(t *testing.T) {
	ctx := mustContext(t, 100, TiesToEven)
	s := ctx.NewSession()
	x := MustParse("1.23456789")
	// Warm up workspace capacity.
	_ = s.Exp(x)
	_ = s.Atan(x)
	if s.Err() != nil {
		t.Fatal(s.Err())
	}
	wantHolders := 1.0
	if slowHolderBytes != 0 {
		wantHolders = 2.0
	}
	allocs := testing.AllocsPerRun(20, func() {
		s.Reset()
		_ = s.Exp(x)
		if s.Err() != nil {
			t.Fatal(s.Err())
		}
	})
	if allocs > wantHolders {
		t.Fatalf("Session.Exp p=100 allocated %g times after warmup, want <= %g (published holder only)", allocs, wantHolders)
	}
}

// TestChudnovskyPiBudgeted verifies that >4096-bit Pi, Sin, and Cos calls
// (which invoke workspace-backed chudnovskyPi) strictly obey BoundEvaluation
// under MaxWork and enforce MaxAllocBytes without off-workspace heap leaks.
func TestChudnovskyPiBudgeted(t *testing.T) {
	ctx1300 := mustContext(t, 1300, TiesToEven)
	ctx100 := mustContext(t, 100, TiesToEven)
	x := New(125, -2) // 1.25
	huge := New(1, 1500)
	negOne := New(-1, 0)

	calls := []struct {
		name string
		run  func(Budget) (Decimal, error)
	}{
		{"Pi p1300", func(b Budget) (Decimal, error) {
			r, _, err := ctx1300.WithBudget(b).Acos(negOne)
			return r, err
		}},
		{"Sin p1300", func(b Budget) (Decimal, error) {
			r, _, err := ctx1300.WithBudget(b).Sin(x)
			return r, err
		}},
		{"Cos p1300", func(b Budget) (Decimal, error) {
			r, _, err := ctx1300.WithBudget(b).Cos(x)
			return r, err
		}},
		{"Sin 1e1500 p100", func(b Budget) (Decimal, error) {
			r, _, err := ctx100.WithBudget(b).Sin(huge)
			return r, err
		}},
		{"Cos 1e1500 p100", func(b Budget) (Decimal, error) {
			r, _, err := ctx100.WithBudget(b).Cos(huge)
			return r, err
		}},
	}

	for _, call := range calls {
		minimal := uint64(1)
		for hi := uint64(1024); ; hi *= 2 {
			if _, err := call.run(Budget{MaxWork: hi}); err == nil {
				lo := hi / 2
				for lo+1 < hi {
					mid := lo + (hi-lo)/2
					if _, err := call.run(Budget{MaxWork: mid}); err == nil {
						hi = mid
					} else {
						lo = mid
					}
				}
				minimal = hi
				break
			}
			if hi > 1<<28 {
				t.Fatalf("%s: no finite MaxWork succeeds", call.name)
			}
		}

		for _, w := range []uint64{minimal, minimal - 1, minimal / 2, minimal / 7, 1} {
			if w == 0 {
				continue
			}
			bound, err := cost.BoundEvaluation(Budget{MaxWork: w})
			if err != nil {
				t.Fatal(err)
			}
			var got error
			used := coldAllocatedWithin(func() { _, got = call.run(Budget{MaxWork: w}) }, bound.HeapBytes)
			if used > bound.HeapBytes {
				t.Fatalf("%s W=%d: allocated %d > bound %d", call.name, w, used, bound.HeapBytes)
			}
			var limit *Error
			if w < minimal && (!errors.As(got, &limit) || limit.Resource != AxisWork || limit.Limit != w || !errors.Is(got, ErrInsufficientStorage)) {
				t.Fatalf("%s W=%d: %v, want AxisWork refusal", call.name, w, got)
			}
			if w == minimal && got != nil {
				t.Fatalf("%s W=%d: unexpected error %v", call.name, w, got)
			}
		}

		// Verify strict MaxAllocBytes refusal on tight cap and compliance on admitted cap.
		for _, capBytes := range []uint64{1024, 16384} {
			var got error
			used := coldAllocatedWithin(func() { _, got = call.run(Budget{MaxAllocBytes: capBytes}) }, capBytes)
			var limit *Error
			if !errors.As(got, &limit) || limit.Resource != AxisAllocBytes || limit.Limit != capBytes || !errors.Is(got, ErrInsufficientStorage) {
				t.Fatalf("%s MaxAllocBytes=%d: got %v, want AxisAllocBytes refusal", call.name, capBytes, got)
			}
			if used > capBytes {
				t.Fatalf("%s MaxAllocBytes=%d: refused call allocated %d > %d", call.name, capBytes, used, capBytes)
			}
		}

		// Binary search minimal MaxAllocBytes and verify actual allocation stays within cap.
		minAlloc := uint64(0)
		for hi := uint64(32 << 10); ; hi *= 2 {
			if _, err := call.run(Budget{MaxAllocBytes: hi}); err == nil {
				lo := hi / 2
				for lo+1 < hi {
					mid := lo + (hi-lo)/2
					if _, err := call.run(Budget{MaxAllocBytes: mid}); err == nil {
						hi = mid
					} else {
						lo = mid
					}
				}
				minAlloc = hi
				break
			}
			if hi > 1<<28 {
				t.Fatalf("%s: no finite MaxAllocBytes succeeds", call.name)
			}
		}
		var got error
		used := coldAllocatedWithin(func() { _, got = call.run(Budget{MaxAllocBytes: minAlloc}) }, minAlloc)
		if got != nil {
			t.Fatalf("%s MaxAllocBytes=%d: unexpected error %v", call.name, minAlloc, got)
		}
		if used > minAlloc {
			t.Fatalf("%s MaxAllocBytes=%d: allocated %d > cap %d", call.name, minAlloc, used, minAlloc)
		}
	}
}
