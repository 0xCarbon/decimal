// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestAccumulatorExactAndSingleRounding(t *testing.T) {
	t.Parallel()

	// Zero value is ready for exact unbudgeted use.
	var zeroAcc Accumulator
	got, err := zeroAcc.Result()
	if err != nil || !sameRepresentation(got, Decimal{}) {
		t.Fatalf("empty zero-value Accumulator = (%v, %v), want 0", got, err)
	}

	// Exact stream with mixed scales and signs.
	acc := NewAccumulator()
	inputs := []Decimal{
		MustParse("100.25"),
		MustParse("-0.005"),
		MustParse("1E+6"),
		MustParse("-1E+6"),
		MustParse("0.755"),
	}
	for _, d := range inputs {
		if err := acc.Add(d); err != nil {
			t.Fatalf("Add(%v): %v", d, err)
		}
	}
	got, err = acc.Result()
	if err != nil || got.String() != "101.000" {
		t.Fatalf("exact sum = (%v, %v), want 101.000", got, err)
	}
	// Result is idempotent and does not reset the accumulator.
	got2, err := acc.Result()
	if err != nil || !sameRepresentation(got, got2) {
		t.Fatalf("second Result = (%v, %v), want %v", got2, err, got)
	}
	// Adding after Result continues accumulating.
	if err := acc.Add(MustParse("0.5")); err != nil {
		t.Fatal(err)
	}
	got3, err := acc.Result()
	if err != nil || got3.String() != "101.500" {
		t.Fatalf("continued Result = (%v, %v), want 101.500", got3, err)
	}

	// Catastrophic cancellation under finite-precision Context:
	// (1e30 + 1.23456 - 1e30) rounds ONCE on Result, preserving 1.23456 exactly!
	ctx := MustNewContext(ContextConfig{Precision: 6, Rounding: TiesToEven})
	cacc := ctx.NewAccumulator()
	for _, lit := range []string{"1E+30", "1.23456", "-1E+30"} {
		if err := cacc.Add(MustParse(lit)); err != nil {
			t.Fatalf("Add(%s): %v", lit, err)
		}
	}
	res, err := cacc.Result()
	if err != nil || res.String() != "1.23456" {
		t.Fatalf("single-rounding cancellation = (%v, %v), want 1.23456", res, err)
	}
	if !cacc.Conditions().IsExact() {
		t.Fatalf("expected exact conditions, got %v", cacc.Conditions())
	}

	// Reset reuses scratch and starts fresh.
	cacc.Reset()
	if err := cacc.Add(MustParse("1.234567")); err != nil {
		t.Fatal(err)
	}
	res, err = cacc.Result()
	if err != nil || res.String() != "1.23457" {
		t.Fatalf("post-reset Result = (%v, %v), want 1.23457", res, err)
	}
	if !cacc.Conditions().Has(Inexact | Rounded | Increased) {
		t.Fatalf("expected Inexact|Rounded|Increased, got %v", cacc.Conditions())
	}
}

func TestAccumulatorAddSeqAndSlowSpill(t *testing.T) {
	t.Parallel()

	// Span > 19 triggers spill from inline 256-bit register into slow limbs,
	// including decreasing slowEmin and negative totals.
	seqVals := []Decimal{
		MustParse("1E+25"),
		MustParse("0.00001"),
		MustParse("-1E+25"),
		MustParse("-0.000000000000000000001"), // forces decreasing slowEmin
		MustParse(strings.Repeat("9", 50)),    // slow-band operand
		MustParse("-" + strings.Repeat("9", 50)),
	}
	acc := NewAccumulator()
	if err := acc.AddSeq(slices.Values(seqVals)); err != nil {
		t.Fatalf("AddSeq: %v", err)
	}
	got, err := acc.Result()
	if err != nil {
		t.Fatalf("Result: %v", err)
	}
	want, err := Sum(seqVals...)
	if err != nil {
		t.Fatalf("Sum: %v", err)
	}
	if !sameRepresentation(got, want) {
		t.Fatalf("AddSeq Result = %v (exp %d), want %v (exp %d)", got, got.Exponent(), want, want.Exponent())
	}

	// Pure-zero stream with huge exponent jumps should stay clean.
	acc.Reset()
	for _, e := range []int32{1000, -1000, 50000, -50000} {
		if err := acc.Add(New(0, e)); err != nil {
			t.Fatalf("Add(0E%d): %v", e, err)
		}
	}
	z, err := acc.Result()
	if err != nil || !z.IsZero() || z.Exponent() != -50000 {
		t.Fatalf("zero stream = (%v, exp %d, %v), want 0E-50000", z, z.Exponent(), err)
	}
}

func TestAccumulatorAddMulAndDot(t *testing.T) {
	t.Parallel()

	xs := []Decimal{MustParse("1E+20"), MustParse("1.5"), MustParse("-1E+20")}
	ys := []Decimal{MustParse("2"), MustParse("3.25"), MustParse("2")}

	acc := NewAccumulator()
	for i := range xs {
		if err := acc.AddMul(xs[i], ys[i]); err != nil {
			t.Fatalf("AddMul[%d]: %v", i, err)
		}
	}
	got, err := acc.Result()
	if err != nil || got.String() != "4.875" {
		t.Fatalf("AddMul Result = (%v, %v), want 4.875", got, err)
	}

	// Context.Dot matches exact accumulation + single final rounding.
	ctx := MustNewContext(ContextConfig{Precision: 3, Rounding: TiesToEven})
	dot, cond, err := ctx.Dot(xs, ys)
	if err != nil || dot.String() != "4.88" || !cond.Has(Inexact|Rounded|Increased) {
		t.Fatalf("Context.Dot = (%v, %v, %v), want 4.88 Inexact|Rounded|Increased", dot, cond, err)
	}

	// Empty slices return 0; mismatched lengths return ErrInvalidOperation.
	if empty, c, err := ctx.Dot(nil, nil); err != nil || c != 0 || !empty.IsZero() {
		t.Fatalf("empty Dot = (%v, %v, %v)", empty, c, err)
	}
	if _, _, err := ctx.Dot([]Decimal{One()}, []Decimal{One(), One()}); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("mismatched Dot err = %v, want ErrInvalidOperation", err)
	}

	// Slow-band products inside AddMul.
	bigA := MustParse(strings.Repeat("7", 45))
	bigB := MustParse(strings.Repeat("3", 45))
	acc.Reset()
	if err := acc.AddMul(bigA, bigB); err != nil {
		t.Fatalf("slow AddMul: %v", err)
	}
	if err := acc.AddMul(bigA.Neg(), bigB); err != nil {
		t.Fatalf("slow neg AddMul: %v", err)
	}
	if z, err := acc.Result(); err != nil || !z.IsZero() {
		t.Fatalf("slow AddMul cancel = (%v, %v), want 0", z, err)
	}

	// Exponent overflow in AddMul returns ErrExponentRange without mutating state.
	acc.Reset()
	_ = acc.Add(New(5, 0))
	if err := acc.AddMul(New(1, math.MaxInt32), New(1, 1)); !errors.Is(err, ErrExponentRange) {
		t.Fatalf("AddMul exponent overflow err = %v, want ErrExponentRange", err)
	}
	if kept, err := acc.Result(); err != nil || !kept.Equal(New(5, 0)) {
		t.Fatalf("state mutated after failed AddMul: (%v, %v)", kept, err)
	}
}

func TestAccumulatorBudgetEnforcement(t *testing.T) {
	t.Parallel()

	// MaxWork refusal on inline stream without mutating accumulator.
	acc := BudgetContext(Budget{MaxWork: 2}).NewAccumulator()
	if err := acc.Add(New(1, 0)); err != nil {
		t.Fatal(err)
	}
	if err := acc.Add(New(2, 0)); err != nil {
		t.Fatal(err)
	}
	err := acc.Add(New(3, 0))
	var decErr *Error
	if !errors.Is(err, ErrInsufficientStorage) || !errors.As(err, &decErr) || decErr.Resource != AxisWork || decErr.Limit != 2 {
		t.Fatalf("MaxWork refusal = %#v, want AxisWork limit 2", err)
	}
	if got, rerr := acc.Result(); rerr != nil || !got.Equal(New(3, 0)) {
		t.Fatalf("accumulator mutated on MaxWork refusal: (%v, %v)", got, rerr)
	}

	// MaxDigits refusal on inline stream.
	acc = BudgetContext(Budget{MaxDigits: 3}).NewAccumulator()
	if err := acc.Add(New(999, 0)); err != nil {
		t.Fatal(err)
	}
	err = acc.Add(New(1, 0))
	if !errors.Is(err, ErrInsufficientStorage) || !errors.As(err, &decErr) || decErr.Resource != AxisDigits || decErr.Limit != 3 {
		t.Fatalf("MaxDigits refusal = %#v, want AxisDigits limit 3", err)
	}

	// MaxDigits refusal on slow spill (huge exponent gap before allocating).
	acc = BudgetContext(Budget{MaxDigits: 100}).NewAccumulator()
	if err := acc.Add(MustParse("1E+500")); err != nil {
		t.Fatal(err)
	}
	err = acc.Add(One())
	if !errors.Is(err, ErrInsufficientStorage) || !errors.As(err, &decErr) || decErr.Resource != AxisDigits || decErr.Limit != 100 {
		t.Fatalf("slow MaxDigits refusal = %#v, want AxisDigits limit 100", err)
	}

	// MaxAllocBytes refusal before allocating slow limb buffers.
	acc = BudgetContext(Budget{MaxAllocBytes: 64}).NewAccumulator()
	if err := acc.Add(MustParse("1E+1000")); err != nil {
		t.Fatal(err)
	}
	err = acc.Add(One())
	if !errors.Is(err, ErrInsufficientStorage) || !errors.As(err, &decErr) || decErr.Resource != AxisAllocBytes || decErr.Limit != 64 {
		t.Fatalf("MaxAllocBytes refusal = %#v, want AxisAllocBytes limit 64", err)
	}
}

// TestAccumulatorInlineZeroAllocs verifies 0 B/op, 0 allocs/op for inline
// Accumulator.Add, AddMul, AddSeq, Result, and Context.Dot streams.
// Not parallel because testing.AllocsPerRun measures global heap allocations.
func TestAccumulatorInlineZeroAllocs(t *testing.T) {
	terms := []Decimal{
		MustParse("12.34"),
		MustParse("-5.678"),
		MustParse("999.001"),
		MustParse("-100.5"),
		MustParse("42.125"),
	}
	weights := []Decimal{
		MustParse("0.25"),
		MustParse("1.5"),
		MustParse("0.1"),
		MustParse("-2.0"),
		MustParse("3.0"),
	}

	var acc Accumulator
	var sink Decimal
	addAllocs := testing.AllocsPerRun(200, func() {
		acc.Reset()
		for _, d := range terms {
			if err := acc.Add(d); err != nil {
				t.Fatal(err)
			}
		}
		var err error
		sink, err = acc.Result()
		if err != nil {
			t.Fatal(err)
		}
	})
	if addAllocs != 0 {
		t.Fatalf("inline Accumulator Add+Result allocated %v times, want 0", addAllocs)
	}

	addMulAllocs := testing.AllocsPerRun(200, func() {
		acc.Reset()
		for i := range terms {
			if err := acc.AddMul(terms[i], weights[i]); err != nil {
				t.Fatal(err)
			}
		}
		var err error
		sink, err = acc.Result()
		if err != nil {
			t.Fatal(err)
		}
	})
	if addMulAllocs != 0 {
		t.Fatalf("inline Accumulator AddMul+Result allocated %v times, want 0", addMulAllocs)
	}

	seqAllocs := testing.AllocsPerRun(200, func() {
		acc.Reset()
		if err := acc.AddSeq(slices.Values(terms)); err != nil {
			t.Fatal(err)
		}
		var err error
		sink, err = acc.Result()
		if err != nil {
			t.Fatal(err)
		}
	})
	if seqAllocs != 0 {
		t.Fatalf("inline Accumulator AddSeq+Result allocated %v times, want 0", seqAllocs)
	}

	ctx := Decimal64()
	dotAllocs := testing.AllocsPerRun(200, func() {
		var err error
		sink, _, err = ctx.Dot(terms, weights)
		if err != nil {
			t.Fatal(err)
		}
	})
	if dotAllocs != 0 {
		t.Fatalf("inline Context.Dot allocated %v times, want 0", dotAllocs)
	}
	_ = sink
}
