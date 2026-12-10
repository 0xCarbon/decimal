// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"errors"
	"math/big"
	"testing"
)

func TestSessionChainingAndStickyConditions(t *testing.T) {
	t.Parallel()

	ctx := Decimal64()
	s := ctx.NewSession()
	if s.Context() != ctx {
		t.Fatalf("Session.Context() mismatch")
	}
	if s.Conditions() != 0 || s.Err() != nil {
		t.Fatalf("fresh session not clean: cond=%v err=%v", s.Conditions(), s.Err())
	}

	// Exact step leaves Conditions == 0.
	p := s.Mul(MustParse("12.50"), MustParse("4"))
	if s.Err() != nil || s.Conditions() != 0 || p.String() != "50.00" {
		t.Fatalf("exact step: p=%v cond=%v err=%v", p, s.Conditions(), s.Err())
	}

	// Inexact division sets Inexact|Rounded sticky; subsequent exact Add keeps them.
	q := s.Div(One(), MustParse("3"))
	r := s.Add(q, One())
	if s.Err() != nil {
		t.Fatalf("unexpected error: %v", s.Err())
	}
	if !s.Conditions().Has(Inexact | Rounded) {
		t.Fatalf("expected sticky Inexact|Rounded, got %v", s.Conditions())
	}
	wantQ, _, _ := ctx.Div(One(), MustParse("3"))
	wantR, _, _ := ctx.Add(wantQ, One())
	if !sameRepresentation(r, wantR) {
		t.Fatalf("chained result %v != direct %v", r, wantR)
	}

	// ClearConditions clears flags without affecting Err.
	s.ClearConditions()
	if s.Conditions() != 0 || s.Err() != nil {
		t.Fatalf("after ClearConditions: cond=%v err=%v", s.Conditions(), s.Err())
	}

	// Reset clears both conditions and latched error.
	_ = s.Div(One(), Zero())
	if !errors.Is(s.Err(), ErrDivisionByZero) {
		t.Fatalf("expected ErrDivisionByZero, got %v", s.Err())
	}
	s.Reset()
	if s.Err() != nil || s.Conditions() != 0 {
		t.Fatalf("after Reset: cond=%v err=%v", s.Conditions(), s.Err())
	}
	if got := s.Add(One(), One()); s.Err() != nil || !got.Equal(New(2, 0)) {
		t.Fatalf("post-reset Add = (%v, %v), want 2", got, s.Err())
	}
}

func TestSessionShortCircuitOnError(t *testing.T) {
	t.Parallel()

	s := Decimal64().NewSession()
	_ = s.Div(One(), Zero())
	firstErr := s.Err()
	if !errors.Is(firstErr, ErrDivisionByZero) {
		t.Fatalf("expected ErrDivisionByZero, got %v", firstErr)
	}

	// Subsequent operations must return Decimal{} and preserve the FIRST latched error.
	calls := []Decimal{
		s.Add(One(), One()),
		s.Sub(One(), One()),
		s.Mul(One(), One()),
		s.Div(Zero(), Zero()), // would be ErrDivisionUndefined if not short-circuited
		s.DivToExponent(One(), Zero(), -2),
		s.Quo(One(), Zero()),
		s.Rem(One(), Zero()),
		s.RemNear(One(), Zero()),
		s.FMA(One(), One(), One()),
		s.Sum(One(), One()),
		s.Dot([]Decimal{One()}, []Decimal{One(), One()}), // mismatched lengths
		s.Quantize(One(), -2),
		s.Round(One(), 2),
		s.RoundToPrecision(One()),
		s.RoundToIntegral(One()),
		s.RoundToMultiple(One(), Zero()),
		s.Sqrt(New(-1, 0)),
		s.Pow(Zero(), -1),
		s.PowDecimal(New(-2, 0), MustParse("0.5")),
		s.Exp(One()),
		s.Ln(Zero()),
		s.Log10(Zero()),
		s.Sin(One()),
		s.Cos(One()),
		s.Tan(One()),
		s.Asin(New(2, 0)),
		s.Acos(New(2, 0)),
		s.Atan(One()),
		s.Atan2(Zero(), Zero()),
		s.Sinh(One()),
		s.Cosh(One()),
		s.Tanh(One()),
		s.Asinh(One()),
		s.Acosh(Zero()),
		s.Atanh(One()),
		s.FromRat(big.NewRat(1, 3)),
		s.FromFloat64(1.5),
		s.Parse("not-a-number"),
	}
	for i, got := range calls {
		if !sameRepresentation(got, Decimal{}) {
			t.Fatalf("short-circuited call %d returned %v, want zero Decimal", i, got)
		}
	}
	if s.Err() != firstErr {
		t.Fatalf("latched error overwritten: got %v, want %v", s.Err(), firstErr)
	}
}

func TestSessionMatchesContextAllOperations(t *testing.T) {
	t.Parallel()

	ctx := MustNewContext(ContextConfig{Precision: 20, Rounding: TiesToEven})
	s := ctx.NewSession()

	check := func(name string, got Decimal, want Decimal, wantCond Conditions, wantErr error) {
		t.Helper()
		if wantErr != nil {
			t.Fatalf("%s direct call failed: %v", name, wantErr)
		}
		if s.Err() != nil {
			t.Fatalf("%s session failed: %v", name, s.Err())
		}
		if !sameRepresentation(got, want) {
			t.Fatalf("%s: session %v != context %v", name, got, want)
		}
		if wantCond != 0 && !s.Conditions().Has(wantCond) {
			t.Fatalf("%s: session conditions %v missing %v", name, s.Conditions(), wantCond)
		}
	}

	a, b, c := MustParse("12.345"), MustParse("6.789"), MustParse("-0.42")
	half := MustParse("0.5")
	two := New(2, 0)

	w, wc, we := ctx.Add(a, b)
	check("Add", s.Add(a, b), w, wc, we)
	w, wc, we = ctx.Sub(a, b)
	check("Sub", s.Sub(a, b), w, wc, we)
	w, wc, we = ctx.Mul(a, b)
	check("Mul", s.Mul(a, b), w, wc, we)
	w, wc, we = ctx.Div(a, b)
	check("Div", s.Div(a, b), w, wc, we)
	w, wc, we = ctx.DivToExponent(a, b, -4)
	check("DivToExponent", s.DivToExponent(a, b, -4), w, wc, we)
	w, wc, we = ctx.Quo(a, b)
	check("Quo", s.Quo(a, b), w, wc, we)
	w, wc, we = ctx.Rem(a, b)
	check("Rem", s.Rem(a, b), w, wc, we)
	w, wc, we = ctx.RemNear(a, b)
	check("RemNear", s.RemNear(a, b), w, wc, we)
	w, wc, we = ctx.FMA(a, b, c)
	check("FMA", s.FMA(a, b, c), w, wc, we)
	w, wc, we = ctx.Sum(a, b, c)
	check("Sum", s.Sum(a, b, c), w, wc, we)
	w, wc, we = ctx.Dot([]Decimal{a, b}, []Decimal{c, two})
	check("Dot", s.Dot([]Decimal{a, b}, []Decimal{c, two}), w, wc, we)
	w, wc, we = ctx.Quantize(a, -2)
	check("Quantize", s.Quantize(a, -2), w, wc, we)
	w, wc, we = ctx.Round(a, 2)
	check("Round", s.Round(a, 2), w, wc, we)
	w, wc, we = ctx.RoundToPrecision(MustParse("1234567890123456789012345"))
	check("RoundToPrecision", s.RoundToPrecision(MustParse("1234567890123456789012345")), w, wc, we)
	w, wc, we = ctx.RoundToIntegral(a)
	check("RoundToIntegral", s.RoundToIntegral(a), w, wc, we)
	w, wc, we = ctx.RoundToMultiple(a, MustParse("0.25"))
	check("RoundToMultiple", s.RoundToMultiple(a, MustParse("0.25")), w, wc, we)

	// All 19 algebraic & transcendental ops.
	w, wc, we = ctx.Sqrt(two)
	check("Sqrt", s.Sqrt(two), w, wc, we)
	w, wc, we = ctx.Pow(a, 3)
	check("Pow", s.Pow(a, 3), w, wc, we)
	w, wc, we = ctx.PowDecimal(two, half)
	check("PowDecimal", s.PowDecimal(two, half), w, wc, we)
	w, wc, we = ctx.Exp(half)
	check("Exp", s.Exp(half), w, wc, we)
	w, wc, we = ctx.Ln(two)
	check("Ln", s.Ln(two), w, wc, we)
	w, wc, we = ctx.Log10(two)
	check("Log10", s.Log10(two), w, wc, we)
	w, wc, we = ctx.Sin(half)
	check("Sin", s.Sin(half), w, wc, we)
	w, wc, we = ctx.Cos(half)
	check("Cos", s.Cos(half), w, wc, we)
	w, wc, we = ctx.Tan(half)
	check("Tan", s.Tan(half), w, wc, we)
	w, wc, we = ctx.Asin(half)
	check("Asin", s.Asin(half), w, wc, we)
	w, wc, we = ctx.Acos(half)
	check("Acos", s.Acos(half), w, wc, we)
	w, wc, we = ctx.Atan(half)
	check("Atan", s.Atan(half), w, wc, we)
	w, wc, we = ctx.Atan2(half, two)
	check("Atan2", s.Atan2(half, two), w, wc, we)
	w, wc, we = ctx.Sinh(half)
	check("Sinh", s.Sinh(half), w, wc, we)
	w, wc, we = ctx.Cosh(half)
	check("Cosh", s.Cosh(half), w, wc, we)
	w, wc, we = ctx.Tanh(half)
	check("Tanh", s.Tanh(half), w, wc, we)
	w, wc, we = ctx.Asinh(half)
	check("Asinh", s.Asinh(half), w, wc, we)
	w, wc, we = ctx.Acosh(two)
	check("Acosh", s.Acosh(two), w, wc, we)
	w, wc, we = ctx.Atanh(half)
	check("Atanh", s.Atanh(half), w, wc, we)

	// Constructors/conversions on Session.
	w, wc, we = ctx.FromRat(big.NewRat(1, 7))
	check("FromRat", s.FromRat(big.NewRat(1, 7)), w, wc, we)
	w, wc, we = ctx.FromFloat64(0.1)
	check("FromFloat64", s.FromFloat64(0.1), w, wc, we)
	w, wc, we = ParseContext(ctx, "1234567890123456789012345")
	check("Parse", s.Parse("1234567890123456789012345"), w, wc, we)
}

func TestSessionTrappedConditionLatchesError(t *testing.T) {
	t.Parallel()

	ctx, err := Decimal64().WithTraps(Inexact)
	if err != nil {
		t.Fatal(err)
	}
	s := ctx.NewSession()
	got := s.Div(One(), MustParse("3"))
	if !errors.Is(s.Err(), ErrInexact) {
		t.Fatalf("expected trapped ErrInexact, got %v", s.Err())
	}
	if !sameRepresentation(got, Decimal{}) {
		t.Fatalf("session returned %v on latched trap, want Decimal{}", got)
	}
}
