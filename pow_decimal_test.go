// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"slices"
	"testing"
)

// oraclePow encloses |x|^y = exp(y·ln|x|) from the oracle's ln and exp.
func oraclePow(x, y Decimal, prec uint) (lo, hi *big.Rat) {
	l, h := oracleLn(x.Abs(), prec+64)
	yr := oracleRat(y)
	a, b := new(big.Rat).Mul(yr, l), new(big.Rat).Mul(yr, h)
	if a.Cmp(b) > 0 {
		a, b = b, a
	}
	lo, _ = oracleExp(a, prec+64)
	_, hi = oracleExp(b, prec+64)
	return lo, hi
}

// TestPowDecimalMatchesOracleInEveryMode checks that every mode certifies
// nontrivial values for noninteger PowDecimal.
func TestPowDecimalMatchesOracleInEveryMode(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(66, 4))
	checked := 0
	for i := range 400 {
		x := randomElementaryInput(rng, false)
		y := randomElementaryInput(rng, rng.IntN(2) == 0)
		if y.Reduce().Exponent() >= 0 {
			continue // integral: covered by the Pow differential
		}
		lx := oracleRat(x)
		if lx.Cmp(big.NewRat(1, 1000)) < 0 || oracleRat(y.Abs()).Cmp(big.NewRat(40, 1)) > 0 {
			continue
		}
		p := uint32(1 + rng.IntN(40))
		mode := inexactModes[i%len(inexactModes)]
		got, c, err := mustContext(t, p, mode).PowDecimal(x, y)
		if err == nil && c&Inexact == 0 {
			continue // an exact power; the exact controls cover those
		}
		want := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) { return oraclePow(x, y, prec) }, int64(p), mode)
		oracleMatch(t, fmt.Sprintf("%s^%s p=%d %v", x, y, p, mode), got, c, err, want)
		checked++
	}
	if checked < 150 {
		t.Fatalf("only %d cases checked", checked)
	}
}

// TestPowDecimalExactCohortsAndTies covers rational power midpoints
// and directions and the exact cohorts of noninteger powers.
func TestPowDecimalExactCohortsAndTies(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ x, y, want string }{
		{"4", "0.5", "2"}, {"4.00", "0.5", "2"}, {"32", "0.2", "2"}, {"1024", "0.1", "2"},
		{"0.25", "0.5", "0.5"}, {"100", "0.5", "1E+1"}, {"4", "1.5", "8"}, {"4", "-1.5", "0.125"},
		{"5.0625", "0.5", "2.25"}, {"1E+10", "0.5", "1E+5"}, {"1", "0.123", "1"}, {"-1", "1E+10", "1"},
		{"-1", "10000000001", "-1"}, {"1", "-1E+300", "1"}, {"0", "0.5", "0"}, {"0.0", "12.5", "0"},
		{"1E-100", "0.25", "1E-25"}, {"16", "0.25", "2"}, {"6.25", "-0.5", "0.4"},
	} {
		x, _ := Parse(tc.x)
		y, _ := Parse(tc.y)
		got, _, err := ExactContext().PowDecimal(x, y)
		if err != nil || got.String() != tc.want {
			t.Fatalf("%s^%s = %s %v, want %s", tc.x, tc.y, got, err, tc.want)
		}
	}
	// (81/16)^0.5 = 2.25 is an exact midpoint at two digits.
	x, _ := Parse("5.0625")
	y, _ := Parse("0.5")
	for _, tc := range []struct {
		mode RoundingMode
		want string
		c    Conditions
	}{
		{TiesToEven, "2.2", Inexact | Rounded | Decreased},
		{TiesAwayFromZero, "2.3", Inexact | Rounded | Increased},
		{TiesTowardZero, "2.2", Inexact | Rounded | Decreased},
		{TowardZero, "2.2", Inexact | Rounded | Decreased},
		{AwayFromZero, "2.3", Inexact | Rounded | Increased},
		{TowardPositiveInfinity, "2.3", Inexact | Rounded | Increased},
		{TowardNegativeInfinity, "2.2", Inexact | Rounded | Decreased},
	} {
		// A finite quota turns a skipped exact filter into a refusal
		// instead of endless refinement around the midpoint.
		got, c, err := mustContext(t, 2, tc.mode).WithBudget(Budget{MaxWork: 1 << 24}).PowDecimal(x, y)
		if err != nil || got.String() != tc.want || c != tc.c {
			t.Fatalf("2.25 %v = %s %v %v", tc.mode, got, c, err)
		}
	}
	if _, _, err := mustContext(t, 2, Exact).PowDecimal(x, y); !errors.Is(err, ErrInexact) {
		t.Fatalf("Exact tie: %v", err)
	}
	got, c, err := mustContext(t, 3, Exact).PowDecimal(x, y)
	if err != nil || got.String() != "2.25" || c != 0 {
		t.Fatalf("Exact fit: %s %v %v", got, c, err)
	}
	// 4^0.5 at precision 5 is exactly 2, without GDA's forced Inexact.
	got, c, err = mustContext(t, 5, TiesToEven).PowDecimal(New(4, 0), y)
	if err != nil || got.String() != "2" || c != 0 {
		t.Fatalf("4^0.5 context: %s %v %v", got, c, err)
	}
	// (9/4)^−0.5 = 2/3: rational, not a finite decimal.
	x, _ = Parse("2.25")
	y, _ = Parse("-0.5")
	var ce *Error
	if _, _, err := ExactContext().PowDecimal(x, y); !errors.As(err, &ce) || ce.Code != 0 || ce.Condition != Inexact || ce.Remedy != powDecimalRemedy {
		t.Fatalf("2/3 bare: %v", err)
	}
	if _, _, err := mustContext(t, 9, Exact).PowDecimal(x, y); !errors.Is(err, ErrInexact) {
		t.Fatalf("2/3 Exact: %v", err)
	}
	got, c, err = mustContext(t, 5, TiesToEven).PowDecimal(x, y)
	if err != nil || got.String() != "0.66667" || c != Inexact|Rounded|Increased {
		t.Fatalf("2/3 context: %s %v %v", got, c, err)
	}
	// Cohort zeros restore toward an integral cohort only as far as fit.
	got, c, err = mustContext(t, 4, TiesToEven).PowDecimal(New(1, 0), New(1, 12))
	if err != nil || got.String() != "1" || c != 0 {
		t.Fatalf("1^1E12: %s %v %v", got, c, err)
	}
	one, _ := Parse("1.0")
	got, c, err = mustContext(t, 4, TiesToEven).PowDecimal(one, New(1, 12))
	if err != nil || got.String() != "1.000" || c != Rounded {
		t.Fatalf("1.0^1E12: %s %v %v", got, c, err)
	}
}

// TestPowDecimalDomains covers domains and full exponent parity.
func TestPowDecimalDomains(t *testing.T) {
	t.Parallel()
	half, _ := Parse("0.5")
	for _, tc := range []struct {
		x, y Decimal
		err  error
	}{
		{New(-4, 0), half, ErrInvalidOperation},
		{New(-8, 0), New(333333, -6), ErrInvalidOperation},
		{New(0, 0), half.Neg(), ErrDivisionByZero},
		{New(0, 3), New(-1, 12), ErrDivisionByZero},
		{New(0, 3), New(1, 12), ErrExponentRange},
	} {
		_, _, err := mustContext(t, 5, TiesToEven).WithBudget(Budget{}).PowDecimal(tc.x, tc.y)
		if !errors.Is(err, tc.err) {
			t.Fatalf("%s^%s: %v, want %v", tc.x, tc.y, err, tc.err)
		}
	}
	// Parity comes from the full exponent, never an int32 truncation.
	for _, tc := range []struct {
		y    string
		want string
	}{{"4294967297", "-2"}, {"4294967296", "2"}, {"1E+10", "2"}, {"12345678901234567891", "-2"}} {
		y, _ := Parse(tc.y)
		got, c, err := Decimal64().PowDecimal(New(-2, 0), y)
		if err != nil || c&Overflow == 0 || got.negative() != (tc.want[0] == '-') {
			t.Fatalf("(-2)^%s: %s %v %v", tc.y, got, c, err)
		}
	}
}

// TestPowDecimalCompactExtremes covers compact extreme-scale
// evaluation: huge and tiny exponents, bases 1, −1, 10 and near one.
func TestPowDecimalCompactExtremes(t *testing.T) {
	t.Parallel()
	huge := New(1, 2147483647)
	tiny := New(1, -2147483648)
	near, _ := Parse("1.0000001")
	ctx := mustContext(t, 16, TiesToEven)
	for _, tc := range []struct {
		x, y Decimal
		want string
		c    Conditions
		err  error
	}{
		{New(1, 0), huge, "1", 0, nil},
		{New(-1, 0), huge, "1", 0, nil},
		{New(10, 0), huge, "", 0, ErrExponentRange},
		{near, huge, "", 0, ErrExponentRange},
		{near.Neg(), huge, "", 0, ErrExponentRange},
		{New(1, 2147483647), tiny, "1.000000000000000", Inexact | Rounded | Decreased, nil},
		{New(1, -2147483648), tiny, "1.000000000000000", Inexact | Rounded | Increased, nil},
		{near, New(1, 10), "1.969972612930461E+434", Inexact | Rounded | Increased, nil},
	} {
		got, c, err := ctx.PowDecimal(tc.x, tc.y)
		if tc.err != nil {
			if !errors.Is(err, tc.err) {
				t.Fatalf("%s^%s: %s %v %v, want %v", tc.x, tc.y, got, c, err, tc.err)
			}
			continue
		}
		if err != nil || got.String() != tc.want || c != tc.c {
			t.Fatalf("%s^%s = %s %v %v, want %s %v", tc.x, tc.y, got, c, err, tc.want, tc.c)
		}
	}
	d64 := Decimal64()
	got, c, err := d64.PowDecimal(New(10, 0), huge)
	if err != nil || got.String() != "9.999999999999999E+384" || c != Overflow|Inexact|Rounded|Decreased {
		t.Fatalf("10^huge guarded: %s %v %v", got, c, err)
	}
	got, c, err = d64.PowDecimal(New(10, 0), huge.Neg())
	if err != nil || !got.isZero() || c != Subnormal|Underflow|Inexact|Rounded|Decreased {
		t.Fatalf("10^-huge guarded: %s %v %v", got, c, err)
	}
}

// TestPowDecimalMatchesPowOnInt32 covers the adaptive public forms on
// the integer subdomain: value, cohort, conditions and refusals equal Pow.
func TestPowDecimalMatchesPowOnInt32(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(66, 5))
	ctxs := []Context{{}, mustContext(t, 5, TiesToEven), mustContext(t, 3, Exact), mustContext(t, 12, TowardPositiveInfinity), Decimal32()}
	for i := range 2000 {
		x := New(rng.Int64N(2001)-1000, int32(rng.IntN(9)-4))
		n := int32(rng.IntN(25) - 12)
		if i%50 == 0 {
			n = int32(rng.IntN(3) - 1)
		}
		ctx := ctxs[i%len(ctxs)]
		// The exponent as a Decimal with random trailing-zero cohorts.
		yz := rng.IntN(3)
		y := New(int64(n)*[]int64{1, 10, 100}[yz], -int32(yz))
		want, wc, werr := ctx.Pow(x, n)
		got, gc, gerr := ctx.PowDecimal(x, y)
		if (werr == nil) != (gerr == nil) || werr != nil && werr.Error() != "" && !sameErrorIdentity(werr, gerr) {
			t.Fatalf("%s^%d %v: error %v, want %v", x, n, ctx, gerr, werr)
		}
		if werr == nil && (got.String() != want.String() || gc != wc) {
			t.Fatalf("%s^%d %v: %s %v, want %s %v", x, n, ctx, got, gc, want, wc)
		}
	}
}

func sameErrorIdentity(want, got error) bool {
	var wc, gc *Error
	if errors.As(want, &wc) {
		return errors.As(got, &gc) && gc.Condition == wc.Condition
	}
	var wo, gop *Error
	return errors.As(want, &wo) && errors.As(got, &gop) && errors.Is(got, wo.Code)
}

// TestAdaptiveExactShortcutsFinalize checks that exact shortcuts obey
// finalization: an exact result still meets guards, precision and digit
// admission, and a noninteger power whose shortest exponent exceeds
// MaxInt32 keeps only the coefficient zeros it needs.
func TestAdaptiveExactShortcutsFinalize(t *testing.T) {
	t.Parallel()
	below, err := NewContext(ContextConfig{Precision: 3, Rounding: TiesToEven, Guards: &ExponentGuards{Emin: -10, Emax: -1}, Traps: 0})
	if err != nil {
		t.Fatal(err)
	}
	got, c, err := below.Exp(Zero())
	if err != nil || got.String() != "0.999" || c != Overflow|Inexact|Rounded|Decreased {
		t.Fatalf("Exp(0) under Emax −1: %s %v %v", got, c, err)
	}
	got, c, err = mustContext(t, 3, TiesToEven).Log10(New(1, 123456))
	if err != nil || got.String() != "1.23E+5" || c != Inexact|Rounded|Decreased {
		t.Fatalf("Log10 beyond precision: %s %v %v", got, c, err)
	}
	// (10^1431655766)^1.5 = 10^2147483649 = 100E+2147483647.
	x, y := New(1, 1431655766), New(15, -1)
	got, _, err = ExactContext().PowDecimal(x, y)
	if err != nil || got.String() != "1.00E+2147483649" || got.Exponent() != 2147483647 {
		t.Fatalf("bare padded cohort: %s %v", got, err)
	}
	got, c, err = mustContext(t, 3, Exact).PowDecimal(x, y)
	if err != nil || got.String() != "1.00E+2147483649" || c != 0 {
		t.Fatalf("p=3 padded cohort: %s %v %v", got, c, err)
	}
	if _, _, err = mustContext(t, 2, TiesToEven).PowDecimal(x, y); !errors.Is(err, ErrExponentRange) {
		t.Fatalf("p=2 unrepresentable: %v", err)
	}
	var limit *Error
	if _, _, err = (Context{}.WithBudget(Budget{MaxDigits: 2})).PowDecimal(x, y); !errors.As(err, &limit) || limit.Resource == 0 || limit.Resource != AxisDigits {
		t.Fatalf("cohort zeros bypassed the digit cap: %v", err)
	}
}

// TestPowDecimalDigitCapAndCohortRefusals pins digit-cap edge cases: the
// digit cap counts cohort zeros and refuses before allocating on both the
// int32 and the general path; the digit lower bound saturates honestly;
// bare ten-power and other cohorts at exponent 0 share one refusal.
func TestPowDecimalDigitCapAndCohortRefusals(t *testing.T) {
	var limit *Error
	for _, tc := range []struct{ x, y Decimal }{
		{New(10, 0), New(2147483648, 0)}, // S = 1 followed by 2^31 cohort zeros
		{New(10, 0), New(100000000, 0)},  // int32 exponent through Pow
	} {
		var err error
		used := coldAllocatedWithin(func() { _, _, err = (Context{}.WithBudget(Budget{MaxDigits: 5})).PowDecimal(tc.x, tc.y) }, 1024)
		if !errors.As(err, &limit) || limit.Resource == 0 || limit.Resource != AxisDigits || used > 1024 {
			t.Fatalf("%s^%s cap 5: %v after %d bytes", tc.x, tc.y, err, used)
		}
	}
	three := powBase{c: []uint32{3}}
	r := powValue{m: 1_000_000_000_000, n: 1}
	if r.longer(&three, 1_000_000_000_000) || !r.longer(&three, 100_000_000_000) {
		t.Fatal("3^1E12 has 4.77E11 digits")
	}
	for _, x := range []Decimal{New(10, 0), New(20, 0)} {
		if _, _, err := ExactContext().PowDecimal(x, New(1, 19)); !errors.Is(err, ErrInsufficientStorage) {
			t.Fatalf("%s^1E19: %v", x, err)
		}
	}
}

// TestPowDecimalMinInt32Cohort checks the one exponent above MaxInt32 whose
// cohort product is a stored exponent: y = 2^31 at a base exponent of −1
// gives y·e = MinInt32, in every spelling of y and for a zero base.
func TestPowDecimalMinInt32Cohort(t *testing.T) {
	t.Parallel()
	const want = "1E-2147483648"
	for _, y := range []string{"2147483648", "2147483648.000", "2.147483648E+9"} {
		exponent := MustParse(y)
		got, _, err := ExactContext().PowDecimal(MustParse("0.1"), exponent)
		if err != nil || got.String() != want {
			t.Fatalf("PowDecimal(0.1, %s) = %v, %v; want %s", y, got, err, want)
		}
		for _, p := range []uint32{1, 7, 16, 34} {
			got, conditions, err := mustContext(t, p, TiesToEven).PowDecimal(MustParse("0.1"), exponent)
			if err != nil || got.String() != want || conditions != 0 {
				t.Fatalf("Context.PowDecimal(0.1, %s) at precision %d = %v %v, %v; want %s", y, p, got, conditions, err, want)
			}
		}
		if got, _, err := ExactContext().PowDecimal(MustParse("-0.1"), exponent); err != nil || got.String() != want {
			t.Fatalf("PowDecimal(-0.1, %s) = %v, %v; want %s", y, got, err, want)
		}
		zero, _, err := ExactContext().PowDecimal(MustParse("0E-1"), exponent)
		if err != nil || !zero.IsZero() || zero.Exponent() != math.MinInt32 {
			t.Fatalf("PowDecimal(0E-1, %s) = %v, %v; want 0E-2147483648", y, zero, err)
		}
	}
	// The same value through an int32 exponent, and the neighbors that do leave the range.
	for _, c := range [][2]string{{"10", "-2147483648"}, {"0.01", "1073741824"}, {"1E-1073741824", "2"}} {
		if got, _, err := ExactContext().PowDecimal(MustParse(c[0]), MustParse(c[1])); err != nil || got.String() != want {
			t.Fatalf("PowDecimal(%s, %s) = %v, %v; want %s", c[0], c[1], got, err, want)
		}
	}
	for _, c := range [][2]string{{"0.1", "2147483649"}, {"0.01", "2147483648"}, {"1E+1", "2147483648"}, {"0E-1", "2147483649"}, {"0E+1", "2147483648"}} {
		if got, _, err := ExactContext().PowDecimal(MustParse(c[0]), MustParse(c[1])); !errors.Is(err, ErrExponentRange) {
			t.Fatalf("PowDecimal(%s, %s) = %v, %v; want the exponent-range refusal", c[0], c[1], got, err)
		}
	}
	if zero, _, err := ExactContext().PowDecimal(MustParse("0E-1"), MustParse("2147483647")); err != nil || zero.Exponent() != -2147483647 {
		t.Fatalf("PowDecimal(0E-1, 2147483647) = %v, %v", zero, err)
	}
}

// TestPowDecimalHalfAllModesAndCohorts thoroughly checks y = ±0.5 across
// cohorts (0.5, 0.500, 5E-1, 50E-2, 38-digit trailing-zero cohort, 39-digit
// slow cohort), exact squares, irrational roots, exact ties, TMD near-ties,
// guards, traps, extreme exponents, and all 8 rounding modes against the oracle.
func TestPowDecimalHalfAllModesAndCohorts(t *testing.T) {
	t.Parallel()

	// 1. All cohorts of +0.5 and -0.5 agree identically.
	posHalves := []string{
		"0.5", "0.50", "0.500", "5E-1", "50E-2",
		"0.50000000000000000000000000000000000000",  // e=-38 (max inline)
		"0.500000000000000000000000000000000000000", // e=-39 (slow)
	}
	negHalves := []string{
		"-0.5", "-0.50", "-0.500", "-5E-1", "-50E-2",
		"-0.50000000000000000000000000000000000000",
		"-0.500000000000000000000000000000000000000",
	}
	bases := []string{"4", "4.00", "100", "0.25", "5.0625", "6.25", "2.25", "2", "3.14159265358979", "0.00012345678901234567890123456789"}
	ctxs := []Context{
		ExactContext(),
		mustContext(t, 1, TiesToEven),
		mustContext(t, 2, TiesAwayFromZero),
		mustContext(t, 16, TiesToEven),
		mustContext(t, 34, TowardPositiveInfinity),
		mustContext(t, 50, TowardNegativeInfinity),
		mustContext(t, 16, Exact),
		Decimal64(),
	}
	for _, bx := range bases {
		x := MustParse(bx)
		for _, ctx := range ctxs {
			refP, refPC, refPE := ctx.PowDecimal(x, MustParse(posHalves[0]))
			for _, ys := range posHalves[1:] {
				got, gc, ge := ctx.PowDecimal(x, MustParse(ys))
				if (ge == nil) != (refPE == nil) || (ge == nil && (got.String() != refP.String() || gc != refPC)) {
					t.Fatalf("(%s)^(%s) %v = (%s, %v, %v), want (%s, %v, %v)", bx, ys, ctx, got, gc, ge, refP, refPC, refPE)
				}
			}
			refN, refNC, refNE := ctx.PowDecimal(x, MustParse(negHalves[0]))
			for _, ys := range negHalves[1:] {
				got, gc, ge := ctx.PowDecimal(x, MustParse(ys))
				if (ge == nil) != (refNE == nil) || (ge == nil && (got.String() != refN.String() || gc != refNC)) {
					t.Fatalf("(%s)^(%s) %v = (%s, %v, %v), want (%s, %v, %v)", bx, ys, ctx, got, gc, ge, refN, refNC, refNE)
				}
			}
		}
	}

	// 2. Exact cohort check: 100^0.5 at p=1 is 1E+1 with Conditions == 0 (no Rounded).
	if got, c, err := mustContext(t, 1, TiesToEven).PowDecimal(New(100, 0), MustParse("0.5")); err != nil || got.String() != "1E+1" || c != 0 {
		t.Fatalf("100^0.5 at p=1 = %s %v %v, want 1E+1 0 nil", got, c, err)
	}
	// Extreme exponent corner cases.
	if got, c, err := ExactContext().PowDecimal(New(10, math.MaxInt32), MustParse("0.5")); err != nil || got.String() != "1E+1073741824" || c != 0 {
		t.Fatalf("(10E+MaxInt32)^0.5 = %s %v %v", got, c, err)
	}
	if got, c, err := ExactContext().PowDecimal(New(1, math.MinInt32), MustParse("0.5")); err != nil || got.String() != "1E-1073741824" || c != 0 {
		t.Fatalf("(1E-MinInt32)^0.5 = %s %v %v", got, c, err)
	}
	if got, c, err := ExactContext().PowDecimal(New(1, math.MinInt32), MustParse("-0.5")); err != nil || got.String() != "1E+1073741824" || c != 0 {
		t.Fatalf("(1E-MinInt32)^-0.5 = %s %v %v", got, c, err)
	}
	// Exact root at huge precision allocates nothing.
	hugeCtx := mustContext(t, math.MaxUint32, TiesToEven)
	for _, tc := range []struct{ x, y, want string }{
		{"4", "0.5", "2"},
		{"4", "-0.5", "0.5"},
		{"6.25", "-0.5", "0.4"},
	} {
		got, c, err := hugeCtx.PowDecimal(MustParse(tc.x), MustParse(tc.y))
		if err != nil || got.String() != tc.want || c != 0 {
			t.Fatalf("%s^%s at MaxUint32 = %s %v %v, want %s", tc.x, tc.y, got, c, err, tc.want)
		}
	}

	// 3. Exact ties for y = -0.5 across all 8 rounding modes: 16^-0.5 = 0.25 at p=1.
	allModes := append(slices.Clone(inexactModes), Exact)
	for _, tc := range []struct {
		mode RoundingMode
		want string
		c    Conditions
		err  error
	}{
		{TiesToEven, "0.2", Inexact | Rounded | Decreased, nil},
		{TiesAwayFromZero, "0.3", Inexact | Rounded | Increased, nil},
		{TiesTowardZero, "0.2", Inexact | Rounded | Decreased, nil},
		{TowardZero, "0.2", Inexact | Rounded | Decreased, nil},
		{AwayFromZero, "0.3", Inexact | Rounded | Increased, nil},
		{TowardPositiveInfinity, "0.3", Inexact | Rounded | Increased, nil},
		{TowardNegativeInfinity, "0.2", Inexact | Rounded | Decreased, nil},
		{Exact, "", 0, ErrInexact},
	} {
		got, c, err := mustContext(t, 1, tc.mode).PowDecimal(New(16, 0), MustParse("-0.5"))
		if tc.err != nil {
			if !errors.Is(err, tc.err) {
				t.Fatalf("16^-0.5 %v: err=%v, want %v", tc.mode, err, tc.err)
			}
			continue
		}
		if err != nil || got.String() != tc.want || c != tc.c {
			t.Fatalf("16^-0.5 %v = %s %v %v, want %s %v", tc.mode, got, c, err, tc.want, tc.c)
		}
	}

	// 4. TMD near-ties and near-integers for y = -0.5 verified against math/big oracle in all 8 modes.
	tmdInputs := []string{
		"1.77777777",                // just below 16/9 => 1/sqrt(x) just above 0.75
		"1.77777778",                // just above 16/9 => 1/sqrt(x) just below 0.75
		"1.77777777777777777777777", // 24 digits, TMD fallback triggers at p=1
		"1.77777777777777777777778",
		"4.000000000000000000001", // 1/sqrt(x) just below 0.5
		"3.999999999999999999999", // 1/sqrt(x) just above 0.5
		"2", "3", "7", "0.1234567890123456789012345678901234",
	}
	negHalf := MustParse("-0.5")
	posHalf := MustParse("0.5")
	for _, xs := range tmdInputs {
		x := MustParse(xs)
		for _, p := range []uint32{1, 2, 7, 16, 34} {
			for _, mode := range allModes {
				ctx := mustContext(t, p, mode)
				if mode == Exact {
					if _, _, err := ctx.PowDecimal(x, negHalf); !errors.Is(err, ErrInexact) {
						t.Fatalf("%s^-0.5 p=%d Exact: err=%v", xs, p, err)
					}
					if _, _, err := ctx.PowDecimal(x, posHalf); !errors.Is(err, ErrInexact) {
						t.Fatalf("%s^0.5 p=%d Exact: err=%v", xs, p, err)
					}
					continue
				}
				got, c, err := ctx.PowDecimal(x, negHalf)
				want := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) { return oraclePow(x, negHalf, prec) }, int64(p), mode)
				oracleMatch(t, fmt.Sprintf("%s^-0.5 p=%d %v", xs, p, mode), got, c, err, want)

				gotP, cP, errP := ctx.PowDecimal(x, posHalf)
				wantP := oracleDecide(t, func(prec uint) (*big.Rat, *big.Rat) { return oraclePow(x, posHalf, prec) }, int64(p), mode)
				oracleMatch(t, fmt.Sprintf("%s^0.5 p=%d %v", xs, p, mode), gotP, cP, errP, wantP)
			}
		}
	}

	// 5. Guarded subnormal, underflow, overflow, and carry-out overflow for y = ±0.5.
	gctx := MustNewContext(ContextConfig{
		Precision: 3,
		Rounding:  TiesToEven,
		Guards:    &ExponentGuards{Emin: -5, Emax: 5},
	})
	for _, tc := range []struct {
		x, y string
		mode RoundingMode
		want string
		c    Conditions
	}{
		{"2E+20", "-0.5", TiesToEven, "0E-7", Subnormal | Underflow | Inexact | Rounded | Decreased},
		{"2E+20", "-0.5", AwayFromZero, "1E-7", Subnormal | Underflow | Inexact | Rounded | Increased},
		{"2E+14", "-0.5", TiesToEven, "1E-7", Subnormal | Underflow | Inexact | Rounded | Increased},
		{"2E+14", "-0.5", TowardZero, "0E-7", Subnormal | Underflow | Inexact | Rounded | Decreased},
		{"2E-20", "-0.5", TiesToEven, "9.99E+5", Overflow | Inexact | Rounded | Decreased},
		{"1.0000000001E-12", "-0.5", TiesToEven, "9.99E+5", Overflow | Inexact | Rounded | Decreased},
		{"2E-20", "0.5", TiesToEven, "0E-7", Subnormal | Underflow | Inexact | Rounded | Decreased},
		{"2E+20", "0.5", TiesToEven, "9.99E+5", Overflow | Inexact | Rounded | Decreased},
	} {
		ctx := MustNewContext(ContextConfig{
			Precision: 3,
			Rounding:  tc.mode,
			Guards:    &ExponentGuards{Emin: -5, Emax: 5},
		})
		got, c, err := ctx.PowDecimal(MustParse(tc.x), MustParse(tc.y))
		if err != nil || got.String() != tc.want || c != tc.c {
			t.Fatalf("guarded %s^%s %v = %s %v %v, want %s %v", tc.x, tc.y, tc.mode, got, c, err, tc.want, tc.c)
		}
	}
	_ = gctx
}

// TestPowDecimalResidueMasksExhaustive proves every modular power-residue
// bitmask constant in pow_decimal.go is exact against x^k mod m.
func TestPowDecimalResidueMasksExhaustive(t *testing.T) {
	t.Parallel()
	check := func(name string, m, k uint64, got uint64) {
		var want uint64
		for x := range m {
			r := uint64(1)
			for range k {
				r = (r * x) % m
			}
			want |= 1 << r
		}
		if got != want {
			t.Fatalf("%s (k=%d, mod %d): mask = %#x, want %#x", name, k, m, got, want)
		}
	}
	check("sqMask64", 64, 2, sqMask64)
	check("sqMask5", 5, 2, sqMask5)
	check("sqMask9", 9, 2, sqMask9)
	check("sqMask7", 7, 2, sqMask7)
	check("sqMask11", 11, 2, sqMask11)
	check("sqMask13", 13, 2, sqMask13)
	check("sqMask19", 19, 2, sqMask19)
	check("sqMask37", 37, 2, sqMask37)
	check("fifthMask25", 25, 5, fifthMask25)
	check("fifthMask11", 11, 5, fifthMask11)
	check("fifthMask31", 31, 5, fifthMask31)
	check("fifthMask41", 41, 5, fifthMask41)
	check("fifthMask61", 61, 5, fifthMask61)
}

// TestPowDecimalIntRootAndValuationLadder checks intRoot (prefilter, small
// fast paths, math.Pow seed) and valuationLadder across wide exact and
// non-exact powers and arbitrary limits.
func TestPowDecimalIntRootAndValuationLadder(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(77, 9))

	// Exact and perturbed roots across sizes from 1 to 120 digits.
	for _, k := range []uint64{2, 5} {
		for _, rootDigits := range []int{1, 3, 8, 12, 18, 25, 40, 80} {
			// Build a random odd coprime-to-5 root of rootDigits digits.
			digits := make([]byte, rootDigits)
			digits[0] = byte('1' + rng.IntN(9))
			for i := 1; i < rootDigits-1; i++ {
				digits[i] = byte('0' + rng.IntN(10))
			}
			last := []byte{'1', '3', '7', '9'}[rng.IntN(4)]
			digits[rootDigits-1] = last
			rootBig, _ := new(big.Int).SetString(string(digits), 10)
			powBig := new(big.Int).Exp(rootBig, big.NewInt(int64(k)), nil)

			// Exact power must succeed and recover rootBig.
			limbsIn := bigIntToEvalLimbs(powBig)
			ev := newEvaluator(Budget{})
			gotLimbs, ok := ev.intRoot(limbsIn, k)
			if !ok {
				t.Fatalf("intRoot(%d-digit^%d, %d) returned false", rootDigits, k, k)
			}
			gotBig := evalLimbsToBigInt(gotLimbs)
			if gotBig.Cmp(rootBig) != 0 {
				t.Fatalf("intRoot(%d-digit^%d, %d) = %s, want %s", rootDigits, k, k, gotBig, rootBig)
			}

			// Perturbed neighbors (±1, ±2, +40) must all be rejected.
			for _, delta := range []int64{-2, -1, 1, 2, 40} {
				bad := new(big.Int).Add(powBig, big.NewInt(delta))
				if bad.Sign() <= 0 {
					continue
				}
				badLimbs := bigIntToEvalLimbs(bad)
				ev2 := newEvaluator(Budget{})
				if _, ok := ev2.intRoot(badLimbs, k); ok {
					t.Fatalf("intRoot(root^%d + %d, %d) falsely reported exact", k, delta, k)
				}
			}
		}
	}

	// Valuation ladder across p ∈ {2, 5}, exact powers, mixed cofactors, and caps.
	for _, p := range []uint64{2, 5} {
		for _, exp := range []uint64{0, 1, 5, 9, 14, 18, 25, 34, 68, 120, 500, 2000, 4096} {
			for _, cof := range []uint64{1, 3, 7, 987654321} {
				nBig := new(big.Int).Mul(
					new(big.Int).SetUint64(cof),
					new(big.Int).Exp(big.NewInt(int64(p)), big.NewInt(int64(exp)), nil),
				)
				for _, limit := range []uint64{math.MaxUint64, 0, 1, 8, 20, 100, exp / 2, exp} {
					wantV := min(exp, limit)
					wantQ := new(big.Int).Mul(
						new(big.Int).SetUint64(cof),
						new(big.Int).Exp(big.NewInt(int64(p)), big.NewInt(int64(exp-wantV)), nil),
					)
					src := bigIntToEvalLimbs(nBig)
					buf := make([]uint32, len(src)+1)
					copy(buf, src)
					tmp := make([]uint32, len(src)+1)
					ev := newEvaluator(Budget{})
					qLimbs, gotV := ev.valuation(buf[:len(src)], tmp, p, limit)
					if gotV != wantV {
						t.Fatalf("valuation(%d*%d^%d, p=%d, lim=%d) = %d, want %d", cof, p, exp, p, limit, gotV, wantV)
					}
					if gotQ := evalLimbsToBigInt(qLimbs); gotQ.Cmp(wantQ) != 0 {
						t.Fatalf("valuation quotient(%d*%d^%d, p=%d, lim=%d) = %s, want %s", cof, p, exp, p, limit, gotQ, wantQ)
					}
				}
			}
		}
	}
}

func evalLimbsToBigInt(s []uint32) *big.Int {
	base := big.NewInt(1_000_000_000)
	out := new(big.Int)
	for i := len(s) - 1; i >= 0; i-- {
		out.Mul(out, base)
		out.Add(out, big.NewInt(int64(s[i])))
	}
	return out
}

// TestPowDecimalExponentNumeratorInline checks register exponentNumerator
// against exact values including 3-word products and int64 overflow boundaries.
func TestPowDecimalExponentNumeratorInline(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		y      string
		n      uint64
		want   int64
		wantOK bool
	}{
		{"0.5", 2, 1, true},
		{"-1.5", 2, -3, true},
		{"0.7125", 80, 57, true},
		{"0.50000000000000000000000000000000000000", 2, 1, true},
		{"9223372036854775807", 1, math.MaxInt64, true},
		{"-9223372036854775807", 1, -math.MaxInt64, true},
		{"-9223372036854775808", 1, 0, false},
		{"9223372036854775807.5", 2, 0, false},
		{"6710886400000000000E-37", 1490116119384765625, 1, true}, // 5^-26 with 11 trailing zeros -> p2 != 0
		{"10000000000005E-1", 2, 2000000000001, true},
	} {
		y := MustParse(tc.y)
		ev := newEvaluator(Budget{})
		got, ok := ev.exponentNumerator(y, tc.n)
		if ok != tc.wantOK || (ok && got != tc.want) {
			t.Fatalf("exponentNumerator(%s, %d) = (%d, %v), want (%d, %v)", tc.y, tc.n, got, ok, tc.want, tc.wantOK)
		}
	}
}

// TestPowDecimalHalfZeroAllocs confirms PowDecimal(x, ±0.5) allocates 0 bytes
// on inline inputs at p=16, p=34, and exact bare.
func TestPowDecimalHalfZeroAllocs(t *testing.T) {
	ctx16 := MustNewContext(ContextConfig{Precision: 16, Rounding: TiesToEven})
	ctx34 := MustNewContext(ContextConfig{Precision: 34, Rounding: TiesToEven})
	xIrr := MustParse("3.14159265358979")
	xExact := MustParse("5.0625")
	half := MustParse("0.5")
	negHalf := MustParse("-0.5")
	for _, tc := range []struct {
		name string
		fn   func()
	}{
		{"pos0.5/p16", func() { _, _, _ = ctx16.PowDecimal(xIrr, half) }},
		{"pos0.5/p34", func() { _, _, _ = ctx34.PowDecimal(xIrr, half) }},
		{"pos0.5/exact", func() { _, _, _ = ExactContext().PowDecimal(xExact, half) }},
		{"neg0.5/p16", func() { _, _, _ = ctx16.PowDecimal(xIrr, negHalf) }},
		{"neg0.5/p34", func() { _, _, _ = ctx34.PowDecimal(xIrr, negHalf) }},
		{"neg0.5/exact", func() { _, _, _ = ExactContext().PowDecimal(MustParse("6.25"), negHalf) }},
	} {
		if n := testing.AllocsPerRun(50, tc.fn); n != 0 {
			t.Fatalf("%s: got %v allocs/op, want 0", tc.name, n)
		}
	}
}

func BenchmarkPowDecimalHalf(b *testing.B) {
	ctx16 := MustNewContext(ContextConfig{Precision: 16, Rounding: TiesToEven})
	ctx34 := MustNewContext(ContextConfig{Precision: 34, Rounding: TiesToEven})
	xIrr := MustParse("3.14159265358979")
	xExact := MustParse("5.0625")
	xNegExact := MustParse("6.25")
	half := MustParse("0.5")
	halfCohort := MustParse("0.500")
	negHalf := MustParse("-0.5")
	var sink Decimal

	b.Run("pos0.5/irr/p16", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d, _, err := ctx16.PowDecimal(xIrr, half)
			if err != nil {
				b.Fatal(err)
			}
			sink = d
		}
	})
	b.Run("pos0.500/irr/p16", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d, _, err := ctx16.PowDecimal(xIrr, halfCohort)
			if err != nil {
				b.Fatal(err)
			}
			sink = d
		}
	})
	b.Run("pos0.5/irr/p34", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d, _, err := ctx34.PowDecimal(xIrr, half)
			if err != nil {
				b.Fatal(err)
			}
			sink = d
		}
	})
	b.Run("pos0.5/exact/p16", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d, _, err := ctx16.PowDecimal(xExact, half)
			if err != nil {
				b.Fatal(err)
			}
			sink = d
		}
	})
	b.Run("pos0.5/exact/bare", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d, _, err := ExactContext().PowDecimal(xExact, half)
			if err != nil {
				b.Fatal(err)
			}
			sink = d
		}
	})
	b.Run("neg0.5/irr/p16", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d, _, err := ctx16.PowDecimal(xIrr, negHalf)
			if err != nil {
				b.Fatal(err)
			}
			sink = d
		}
	})
	b.Run("neg0.5/irr/p34", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d, _, err := ctx34.PowDecimal(xIrr, negHalf)
			if err != nil {
				b.Fatal(err)
			}
			sink = d
		}
	})
	b.Run("neg0.5/exact/p16", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			d, _, err := ctx16.PowDecimal(xNegExact, negHalf)
			if err != nil {
				b.Fatal(err)
			}
			sink = d
		}
	})
	_ = sink
}

func bigIntToEvalLimbs(n *big.Int) []uint32 {
	base := big.NewInt(1_000_000_000)
	cur := new(big.Int).Set(n)
	rem := new(big.Int)
	var out []uint32
	for cur.Sign() > 0 {
		cur.QuoRem(cur, base, rem)
		out = append(out, uint32(rem.Uint64()))
	}
	return out
}

func BenchmarkPowDecimalIntRoot(b *testing.B) {
	// 200-digit exact square and non-square (odd, coprime to 5).
	rootSq, _ := new(big.Int).SetString("1234567890123456789012345678901234567890123456789012345678901234567890123456789012345678901234567893", 10)
	exactSqBig := new(big.Int).Mul(rootSq, rootSq)
	nonSqBig := new(big.Int).Add(exactSqBig, big.NewInt(2)) // ends in 1 (odd, coprime to 5), non-square mod 8 (3 mod 8)
	// Non-square passing mod 8 & mod 5 (e.g., +40 => still 1 mod 8 and 9 mod 10, fails mod 7/9/11/13)
	nonSqModBig := new(big.Int).Add(exactSqBig, big.NewInt(40))

	// 200-digit exact 5th power and non-5th-power.
	root5, _ := new(big.Int).SetString("1234567890123456789012345678901234567893", 10)
	exact5Big := new(big.Int).Exp(root5, big.NewInt(5), nil)
	non5Big := new(big.Int).Add(exact5Big, big.NewInt(4))

	exactSq := bigIntToEvalLimbs(exactSqBig)
	nonSq := bigIntToEvalLimbs(nonSqBig)
	nonSqMod := bigIntToEvalLimbs(nonSqModBig)
	exact5 := bigIntToEvalLimbs(exact5Big)
	non5 := bigIntToEvalLimbs(non5Big)

	b.Run("reject/k=2/mod8", func(b *testing.B) {
		b.ReportAllocs()
		buf := make([]uint32, len(nonSq))
		for b.Loop() {
			copy(buf, nonSq)
			ev := newEvaluator(Budget{})
			_, ok := ev.intRoot(buf, 2)
			if ok {
				b.Fatal("unexpected exact square")
			}
		}
	})
	b.Run("reject/k=2/multiPrime", func(b *testing.B) {
		b.ReportAllocs()
		buf := make([]uint32, len(nonSqMod))
		for b.Loop() {
			copy(buf, nonSqMod)
			ev := newEvaluator(Budget{})
			_, ok := ev.intRoot(buf, 2)
			if ok {
				b.Fatal("unexpected exact square")
			}
		}
	})
	b.Run("reject/k=5", func(b *testing.B) {
		b.ReportAllocs()
		buf := make([]uint32, len(non5))
		for b.Loop() {
			copy(buf, non5)
			ev := newEvaluator(Budget{})
			_, ok := ev.intRoot(buf, 5)
			if ok {
				b.Fatal("unexpected exact 5th power")
			}
		}
	})
	b.Run("exact/k=2/200d", func(b *testing.B) {
		b.ReportAllocs()
		buf := make([]uint32, len(exactSq))
		for b.Loop() {
			copy(buf, exactSq)
			ev := newEvaluator(Budget{})
			_, ok := ev.intRoot(buf, 2)
			if !ok {
				b.Fatal("expected exact square")
			}
		}
	})
	b.Run("exact/k=5/200d", func(b *testing.B) {
		b.ReportAllocs()
		buf := make([]uint32, len(exact5))
		for b.Loop() {
			copy(buf, exact5)
			ev := newEvaluator(Budget{})
			_, ok := ev.intRoot(buf, 5)
			if !ok {
				b.Fatal("expected exact 5th power")
			}
		}
	})
}

func BenchmarkPowDecimalValuation(b *testing.B) {
	pow2Big := new(big.Int).Lsh(big.NewInt(3), 4000)
	pow5Big := new(big.Int).Mul(big.NewInt(3), new(big.Int).Exp(big.NewInt(5), big.NewInt(2000), nil))
	pow2Limbs := bigIntToEvalLimbs(pow2Big)
	pow5Limbs := bigIntToEvalLimbs(pow5Big)

	b.Run("pow2_4000", func(b *testing.B) {
		b.ReportAllocs()
		buf := make([]uint32, len(pow2Limbs)+1)
		tmp := make([]uint32, len(pow2Limbs)+1)
		for b.Loop() {
			copy(buf, pow2Limbs)
			ev := newEvaluator(Budget{})
			_, v := ev.valuation(buf[:len(pow2Limbs)], tmp, 2, math.MaxUint64)
			if v != 4000 {
				b.Fatalf("got %d, want 4000", v)
			}
		}
	})
	b.Run("pow5_2000", func(b *testing.B) {
		b.ReportAllocs()
		buf := make([]uint32, len(pow5Limbs)+1)
		tmp := make([]uint32, len(pow5Limbs)+1)
		for b.Loop() {
			copy(buf, pow5Limbs)
			ev := newEvaluator(Budget{})
			_, v := ev.valuation(buf[:len(pow5Limbs)], tmp, 5, math.MaxUint64)
			if v != 2000 {
				b.Fatalf("got %d, want 2000", v)
			}
		}
	})
}

func BenchmarkPowDecimalExponentNumerator(b *testing.B) {
	y := MustParse("0.7125")
	b.ReportAllocs()
	for b.Loop() {
		ev := newEvaluator(Budget{})
		m, ok := ev.exponentNumerator(y, 80)
		if !ok || m != 57 {
			b.Fatalf("got %d %v", m, ok)
		}
	}
}
