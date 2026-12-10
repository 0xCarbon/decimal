// SPDX-License-Identifier: Apache-2.0

package cost_test

import (
	"errors"
	"math"
	"math/big"
	"reflect"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/cost"
)

func TestErrorCodeAndEnums(t *testing.T) {
	t.Parallel()
	codes := []cost.ErrorCode{
		cost.ErrConversionSyntax,
		cost.ErrExponentRange,
		cost.ErrInsufficientStorage,
		cost.ErrInvalidContext,
		cost.ErrInexact,
		cost.ErrRounded,
		cost.ErrSubnormal,
		cost.ErrOverflow,
		cost.ErrUnderflow,
		cost.ErrInvalidOperation,
		cost.ErrNonIntegral,
		cost.ErrIntegerRange,
		cost.ErrDivisionByZero,
		cost.ErrDivisionUndefined,
		cost.ErrDivisionImpossible,
		cost.ErrEvaluationBudgetRequired,
		cost.ErrEvaluationBoundOverflow,
	}
	for _, c := range codes {
		if c.Message() == "" || c.Message() == "unknown error code" {
			t.Fatalf("unexpected empty/unknown message for ErrorCode(%d)", c)
		}
		if got := c.Error(); got != "decimal: "+c.Message() {
			t.Fatalf("ErrorCode(%d).Error() = %q", c, got)
		}
	}
	if cost.ErrorCode(255).Message() != "unknown error code" {
		t.Fatal("unknown ErrorCode message mismatch")
	}

	if cost.EvaluationUnits.String() != "EvaluationUnits" ||
		cost.EvaluationCoefficientDigits.String() != "EvaluationCoefficientDigits" ||
		cost.EvaluationResource(9).String() != "EvaluationResource(9)" {
		t.Fatal("EvaluationResource.String mismatch")
	}

	if cost.AxisNone.String() != "None" ||
		cost.AxisInputBytes.String() != "MaxInputBytes" ||
		cost.AxisWork.String() != "MaxWork" ||
		cost.BudgetAxis(99).String() != "BudgetAxis(99)" {
		t.Fatal("BudgetAxis.String mismatch")
	}
}

func TestStructSizeInvariants(t *testing.T) {
	t.Parallel()
	// SumShape must be packed to 32 bytes on 64-bit platforms.
	if sz := reflect.TypeFor[cost.SumShape]().Size(); sz > 32 {
		t.Fatalf("sizeof(SumShape) = %d, want <= 32", sz)
	}
}

func TestBoundEvaluation(t *testing.T) {
	t.Parallel()
	if _, err := cost.BoundEvaluation(cost.Budget{}); !errors.Is(err, cost.ErrEvaluationBudgetRequired) {
		t.Fatalf("expected ErrEvaluationBudgetRequired, got %v", err)
	}
	if _, err := cost.BoundEvaluation(cost.Budget{MaxWork: math.MaxUint64}); !errors.Is(err, cost.ErrEvaluationBoundOverflow) {
		t.Fatalf("expected ErrEvaluationBoundOverflow, got %v", err)
	}
	b, err := cost.BoundEvaluation(cost.Budget{MaxWork: 10_000})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if b.Units != 10_000 || b.HeapBytes <= 10_000 {
		t.Fatalf("unexpected EvaluationBound: %+v", b)
	}
}

func TestBoundEvaluationZeroAllocs(t *testing.T) {
	allocs := testing.AllocsPerRun(100, func() {
		_, _ = cost.BoundEvaluation(cost.Budget{MaxWork: 1000})
		_, _ = cost.BoundEvaluation(cost.Budget{})
	})
	if allocs != 0 {
		t.Fatalf("BoundEvaluation allocated %.1f allocs/run, want 0", allocs)
	}
}

func TestAll32EstimatorsSmokeAndRefusals(t *testing.T) {
	t.Parallel()
	d64 := arith.ContextSpec{Precision: 16, Rounding: arith.TiesToEven, Emin: -383, Emax: 384, Guarded: true}
	exact := arith.ContextSpec{}
	a := cost.Shape{Digits: 12, Exponent: -2}
	b := cost.Shape{Digits: 8, Exponent: -4, Negative: true}
	z := cost.Shape{Exponent: 0}

	// 1-3: Add, Sub, Mul
	cAdd, err := cost.EstimateAdd(a, b, d64)
	if err != nil || cAdd.Digits == 0 || cAdd.WorkUnits == 0 {
		t.Fatalf("EstimateAdd failed: %+v %v", cAdd, err)
	}
	cSub, err := cost.EstimateSub(a, b, exact)
	if err != nil || cSub.Digits == 0 || cSub.WorkUnits == 0 {
		t.Fatalf("EstimateSub failed: %+v %v", cSub, err)
	}
	if _, err := cost.EstimateMul(cost.Shape{Digits: 1, Exponent: math.MaxInt32}, cost.Shape{Digits: 1, Exponent: 1}, exact); !errors.Is(err, cost.ErrExponentRange) {
		t.Fatalf("EstimateMul expected ErrExponentRange, got %v", err)
	}
	if c, err := cost.EstimateMul(a, b, d64); err != nil || c.Digits != 16 {
		t.Fatalf("EstimateMul(d64) = %+v, %v", c, err)
	}

	// 4-5: Quantize, RoundToIntegral
	if c, err := cost.EstimateQuantize(a, -4, d64); err != nil || c.Digits != 14 {
		t.Fatalf("EstimateQuantize = %+v, %v", c, err)
	}
	if _, err := cost.EstimateQuantize(a, 500, d64); !errors.Is(err, cost.ErrInvalidOperation) {
		t.Fatalf("EstimateQuantize out of guards expected ErrInvalidOperation, got %v", err)
	}
	if c, err := cost.EstimateRoundToIntegral(a, d64); err != nil || c.Digits == 0 {
		t.Fatalf("EstimateRoundToIntegral = %+v, %v", c, err)
	}

	// 6-7: DivToExponent, Div
	if _, err := cost.EstimateDiv(z, z, d64); !errors.Is(err, cost.ErrDivisionUndefined) {
		t.Fatalf("EstimateDiv(0,0) expected ErrDivisionUndefined, got %v", err)
	}
	if _, err := cost.EstimateDiv(a, z, d64); !errors.Is(err, cost.ErrDivisionByZero) {
		t.Fatalf("EstimateDiv(a,0) expected ErrDivisionByZero, got %v", err)
	}
	if c, err := cost.EstimateDiv(a, b, d64); err != nil || c.Digits != 16 {
		t.Fatalf("EstimateDiv(d64) = %+v, %v", c, err)
	}
	if c, err := cost.EstimateDivToExponent(a, b, -4); err != nil || c.WorkUnits == 0 {
		t.Fatalf("EstimateDivToExponent = %+v, %v", c, err)
	}

	// 8-9: FromRatToExponent, FromRat
	if _, err := cost.EstimateFromRat(10, 0, exact); !errors.Is(err, cost.ErrConversionSyntax) {
		t.Fatalf("EstimateFromRat den=0 expected ErrConversionSyntax, got %v", err)
	}
	if c, err := cost.EstimateFromRat(64, 32, d64); err != nil || c.Digits != 16 {
		t.Fatalf("EstimateFromRat = %+v, %v", c, err)
	}
	if c, err := cost.EstimateFromRatToExponent(64, 32, -6); err != nil || c.WorkUnits == 0 {
		t.Fatalf("EstimateFromRatToExponent = %+v, %v", c, err)
	}

	// 10-11: FromFloat64ToExponent, FromFloat64
	if _, err := cost.EstimateFromFloat64(math.NaN(), d64); !errors.Is(err, cost.ErrConversionSyntax) {
		t.Fatalf("EstimateFromFloat64(NaN) expected ErrConversionSyntax, got %v", err)
	}
	if c, err := cost.EstimateFromFloat64(math.SmallestNonzeroFloat64, exact); err != nil || c.Digits != 751 {
		t.Fatalf("EstimateFromFloat64(SmallestNonzeroFloat64) = %+v, %v (want Digits=751)", c, err)
	}
	if c, err := cost.EstimateFromFloat64(math.Float64frombits(0x001fffffffffffff), exact); err != nil || c.Digits != 767 {
		t.Fatalf("EstimateFromFloat64(0x001fffffffffffff) = %+v, %v (want Digits=767)", c, err)
	}
	if c, err := cost.EstimateFromFloat64ToExponent(0.1, -2); err != nil || c.WorkUnits == 0 {
		t.Fatalf("EstimateFromFloat64ToExponent = %+v, %v", c, err)
	}

	// 12-16: FromBigInt, BigInt, Rat, Compose, NewTwosComplement
	if c, err := cost.EstimateFromBigInt(256); err != nil || c.Digits == 0 {
		t.Fatalf("EstimateFromBigInt = %+v, %v", c, err)
	}
	if _, err := cost.EstimateBigInt(cost.Shape{Digits: 2, Exponent: -3}); !errors.Is(err, cost.ErrNonIntegral) {
		t.Fatalf("EstimateBigInt non-integral expected ErrNonIntegral, got %v", err)
	}
	if c, err := cost.EstimateBigInt(cost.Shape{Digits: 10, Exponent: 5}); err != nil || c.Digits != 15 {
		t.Fatalf("EstimateBigInt = %+v, %v", c, err)
	}
	if c, err := cost.EstimateRat(a); err != nil || c.WorkUnits == 0 {
		t.Fatalf("EstimateRat = %+v, %v", c, err)
	}
	if c, err := cost.EstimateCompose(0); err != nil || c != (cost.Cost{}) {
		t.Fatalf("EstimateCompose(0) = %+v, %v", c, err)
	}
	if _, err := cost.EstimateNewTwosComplement(0); !errors.Is(err, cost.ErrConversionSyntax) {
		t.Fatalf("EstimateNewTwosComplement(0) expected ErrConversionSyntax, got %v", err)
	}
	if c, err := cost.EstimateNewTwosComplement(32); err != nil || c.Digits == 0 {
		t.Fatalf("EstimateNewTwosComplement(32) = %+v, %v", c, err)
	}

	// 17-19: Fixed, Scientific, Engineering
	if _, err := cost.EstimateScientific(a, 0, arith.TiesToEven); !errors.Is(err, cost.ErrInvalidContext) {
		t.Fatalf("EstimateScientific(0) expected ErrInvalidContext, got %v", err)
	}
	if c, err := cost.EstimateFixed(a, 2, arith.TiesAwayFromZero); err != nil || c.OutputBytes == 0 {
		t.Fatalf("EstimateFixed = %+v, %v", c, err)
	}
	if c, err := cost.EstimateScientific(a, 5, arith.TiesToEven); err != nil || c.OutputBytes == 0 {
		t.Fatalf("EstimateScientific = %+v, %v", c, err)
	}
	if c, err := cost.EstimateEngineering(a); err != nil || c.OutputBytes == 0 {
		t.Fatalf("EstimateEngineering = %+v, %v", c, err)
	}

	// 20-23: ParseToExponent, Parse, ParseJSON, Scan
	if c, err := cost.EstimateParseToExponent(20, -2, cost.Budget{MaxDigits: 50}); err != nil || c.InputBytes != 20 {
		t.Fatalf("EstimateParseToExponent = %+v, %v", c, err)
	}
	if c, err := cost.EstimateParse(100, d64, cost.Budget{}); err != nil || c.Digits != 16 {
		t.Fatalf("EstimateParse = %+v, %v", c, err)
	}
	if c, err := cost.EstimateParseJSON(32, cost.Budget{}); err != nil || c.InputBytes != 32 {
		t.Fatalf("EstimateParseJSON = %+v, %v", c, err)
	}
	if c, err := cost.EstimateScan("123.45", cost.Budget{}); err != nil || c.WorkUnits != 6 {
		t.Fatalf("EstimateScan(string) = %+v, %v", c, err)
	}
	if c, err := cost.EstimateScan(big.NewInt(123456), cost.Budget{}); err != nil || c.Digits == 0 {
		t.Fatalf("EstimateScan(*big.Int) = %+v, %v", c, err)
	}
	if c, err := cost.EstimateScan(big.NewRat(3, 8), cost.Budget{}); err != nil || c.Digits == 0 {
		t.Fatalf("EstimateScan(*big.Rat) = %+v, %v", c, err)
	}
	if _, err := cost.EstimateScan(big.NewFloat(1.5), cost.Budget{}); !errors.Is(err, cost.ErrConversionSyntax) {
		t.Fatalf("EstimateScan(*big.Float) expected ErrConversionSyntax, got %v", err)
	}
	if c, err := cost.EstimateScan(int64(-42), cost.Budget{}); err != nil || c.Digits != 2 || c.WorkUnits != 1 {
		t.Fatalf("EstimateScan(int64) = %+v, %v", c, err)
	}

	// 24-26: RoundToPrecision, RoundToMultiple, Sum
	if c, err := cost.EstimateRoundToPrecision(a, d64); err != nil || c.Digits != 12 {
		t.Fatalf("EstimateRoundToPrecision = %+v, %v", c, err)
	}
	if _, err := cost.EstimateRoundToMultiple(a, b); !errors.Is(err, cost.ErrInvalidOperation) {
		t.Fatalf("EstimateRoundToMultiple negative m expected ErrInvalidOperation, got %v", err)
	}
	if c, err := cost.EstimateRoundToMultiple(a, cost.Shape{Digits: 2, Exponent: -2}); err != nil || c.WorkUnits == 0 {
		t.Fatalf("EstimateRoundToMultiple = %+v, %v", c, err)
	}
	if c, err := cost.EstimateSum(cost.SumShape{Count: 100, Digits: 500, MinExponent: -2, MaxAdjusted: 6, Nonzero: true}); err != nil || c.Digits == 0 {
		t.Fatalf("EstimateSum = %+v, %v", c, err)
	}

	// 27-28: Sqrt, Pow
	if _, err := cost.EstimateSqrt(b, d64); !errors.Is(err, cost.ErrInvalidOperation) {
		t.Fatalf("EstimateSqrt negative expected ErrInvalidOperation, got %v", err)
	}
	if c, err := cost.EstimateSqrt(a, d64); err != nil || c.Digits != 16 {
		t.Fatalf("EstimateSqrt = %+v, %v", c, err)
	}
	if c, err := cost.EstimatePow(a, 10, d64); err != nil || c.Digits != 16 {
		t.Fatalf("EstimatePow = %+v, %v", c, err)
	}
	if c, err := cost.EstimatePow(a, -5, d64); err != nil || c.Digits != 16 {
		t.Fatalf("EstimatePow(-5) = %+v, %v", c, err)
	}

	// 29-32: Quo, Rem, RemNear, FMA
	if c, err := cost.EstimateQuo(a, b, d64); err != nil || c.WorkUnits == 0 {
		t.Fatalf("EstimateQuo = %+v, %v", c, err)
	}
	if c, err := cost.EstimateRem(a, b, d64); err != nil || c.WorkUnits == 0 {
		t.Fatalf("EstimateRem = %+v, %v", c, err)
	}
	if c, err := cost.EstimateRemNear(a, b, d64); err != nil || c.WorkUnits == 0 {
		t.Fatalf("EstimateRemNear = %+v, %v", c, err)
	}
	if c, err := cost.EstimateFMA(a, b, cost.Shape{Digits: 5, Exponent: -1}, d64); err != nil || c.WorkUnits == 0 {
		t.Fatalf("EstimateFMA = %+v, %v", c, err)
	}

	// Cost.Max and Cost.Budget
	m := cAdd.Max(cSub)
	mb := m.Budget()
	if mb.MaxWork != max(cAdd.WorkUnits, cSub.WorkUnits) || mb.MaxDigits != max(cAdd.Digits, cSub.Digits) {
		t.Fatalf("Cost.Max/Budget mismatch: %+v", mb)
	}
}
