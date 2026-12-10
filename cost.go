// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"github.com/0xCarbon/decimal/core/cost"
	"github.com/0xCarbon/decimal/internal/tariff"
	"github.com/0xCarbon/decimal/internal/unsafeutil"
)

// Pure data type aliases re-exported from core/cost. Cost estimators
// (Estimate*) and BoundEvaluation live in package core/cost.
type (
	// Shape is what a cost estimator needs of a Decimal operand: its
	// coefficient digit count, exponent and sign. Digits is 0 exactly for zero.
	Shape = cost.Shape
	// SumShape describes a Sum's operands for core/cost.EstimateSum without the
	// values. ShapeOfSum builds it.
	SumShape = cost.SumShape
	// Cost bounds one budgeted call before it is made.
	Cost = cost.Cost
	// BudgetAxis identifies a resource cap axis in a Budget.
	BudgetAxis = cost.BudgetAxis
	// EvaluationBound bounds one adaptive attempt under a supplied finite unit
	// quota; see core/cost.BoundEvaluation.
	EvaluationBound = cost.EvaluationBound
)

// Budget caps the resources of one call; each core/cost.Estimate* function
// returns the Cost whose Budget admits it. Operations that round to a precision
// read it from their Context (Context.WithBudget); operations with an explicit
// target exponent or no rounding take it as a parameter. Zero on an axis means
// no caller limit on that axis:
//
//   - Context arithmetic, FromRat, FromFloat64, Sum and the target forms
//     DivToExponent, RoundToMultiple, FromRatToExponent and
//     FromFloat64ToExponent read MaxDigits and MaxWork.
//   - Parse, ParseToExponent and ParseJSON read MaxInputBytes and MaxDigits.
//   - Scan reads MaxInputBytes, MaxDigits and MaxWork.
//   - Display (Fixed, Scientific, Engineering and their Append forms,
//     AppendEngineering among them) reads MaxOutputBytes and MaxWork.
//   - Integer conversion (FromBigInt, BigInt, Rat, Compose,
//     NewTwosComplement) reads MaxInputDigits, MaxDigits and MaxWork.
//   - The elementary functions read MaxDigits and MaxWork in evaluation
//     units; see core/cost.BoundEvaluation.
type Budget = cost.Budget

const (
	// AxisNone means no specific budget axis was exhausted.
	AxisNone BudgetAxis = cost.AxisNone
	// AxisInputBytes identifies Budget.MaxInputBytes.
	AxisInputBytes = cost.AxisInputBytes
	// AxisInputDigits identifies Budget.MaxInputDigits.
	AxisInputDigits = cost.AxisInputDigits
	// AxisDigits identifies Budget.MaxDigits.
	AxisDigits = cost.AxisDigits
	// AxisOutputBytes identifies Budget.MaxOutputBytes.
	AxisOutputBytes = cost.AxisOutputBytes
	// AxisAllocBytes identifies a heap-allocation byte cap.
	AxisAllocBytes = cost.AxisAllocBytes
	// AxisWork identifies Budget.MaxWork.
	AxisWork = cost.AxisWork
)

// Shape returns d's shape in O(1) without allocating.
func (d Decimal) Shape() Shape {
	if d.isZero() {
		return Shape{Exponent: d.exponent()}
	}
	return Shape{Digits: d.CoefficientDigits(), Exponent: d.exponent(), Negative: d.negative()}
}

// holderBytes is the size of a slowCoefficient header + inline 9-limb array.
var holderBytes = uint64(unsafeutil.Sizeof[slowCoefficient]())

// publishBytes bounds the allocation of publishing a result of at most
// count limbs: nothing inline (digits ≤ 38), one fused holder up to
// slowSmallLimbs limbs, and otherwise a holder plus one limb slice.
func publishBytes(t *tariff.Tally, digits, count uint64) uint64 {
	if digits <= 38 {
		return 0
	}
	bytes := tariff.AllocBound(t, holderBytes)
	if count > slowSmallLimbs {
		bytes = t.Add2(bytes, tariff.AllocBound(t, t.Mul(4, count)))
	}
	return bytes
}

// limits is the arithmetic families' view of a Budget: the result-digit and
// work axes, small enough to travel in registers through the hot kernels.
type limits struct {
	MaxDigits uint64
	MaxWork   uint64
}

// admits reports whether l certainly admits a call that the general path
// charges at most work units and at most digits digits at every admission:
// no cap, or a cap at or above the bound, on each axis.
func (l limits) admits(digits, work uint64) bool {
	return (l.MaxDigits == 0 || l.MaxDigits >= digits) && (l.MaxWork == 0 || l.MaxWork >= work)
}

// budgetAdmitsConversion is admits for the integer conversions, which also cap
// the input digits: b certainly admits a conversion whose input and result
// have at most digits digits and whose tariff is at most work.
func budgetAdmitsConversion(b *Budget, digits, work uint64) bool {
	return (b.MaxInputDigits == 0 || b.MaxInputDigits >= digits) && (b.MaxDigits == 0 || b.MaxDigits >= digits) && (b.MaxWork == 0 || b.MaxWork >= work)
}

// Bounds of the general charges for operands that fit two machine words, at
// most 39 digits each, which the machine-word paths pass to admits and
// budgetAdmitsConversion.
const (
	// Exact Add/Sub served by inlineAddSub: the aligned span L has at most
	// 39 digits, so a sum plans at most L+1 digits, and the dearest charge
	// is the opposite-sign 2(d1+d2)+L.
	inlineAddSubDigits = 39 + 1
	inlineAddSubWork   = 2*(39+39) + 39

	// A rounded or quantized result, or a quotient, held in two words.
	inlineResultDigits = 39

	// Context Add/Sub: the exponent gap is at most 38, so L is at most 77;
	// the dearest charge is the opposite-sign base 2(d1+d2)+L plus the
	// finisher's 2N+1 for a result of N digits.
	inlineContextAddSubWork = 2*(39+39) + 77 + 2*inlineResultDigits + 1

	// Quantize: growing charges the result length; shrinking by fewer
	// digits than the coefficient's d charges d plus a length of at most d.
	inlineQuantizeWork = 39 + 39

	// Division: the numerator has at most 39+38 digits in tn ≤ 9 limbs and
	// the divisor at most 39 digits in n ≤ 5 limbs.
	inlineDivWork = 60 + 30 + (77 + 39 + 5) + 2*inlineResultDigits + 1

	// Exact division by a one-word divisor: the divisor has at most 20
	// digits in n ≤ 3 limbs, dividing at ⌈3.322·20⌉ = 67 fraction digits.
	inlineDivExactWork = 80 + 32 + (106 + 20 + 3) + 2*inlineResultDigits + 1

	// Integer division of operands that align in two words.
	inlineIntDivWork = (38 + 39 + 1) + (4*(38+39) + 38) + 2*inlineResultDigits + 1

	// FromRatToExponent of a one-word numerator over a one-word denominator
	// at up to 38 fraction digits.
	inlineRatWork = (6 + 2) + 2 + 16 + 58*7 + (3 + 1) + 2*inlineResultDigits + 1

	// BigInt of an inline coefficient whose integer stays inline.
	inlineBigIntWork = (5+5)*(5+5) + (5 + 5)

	// A binary coefficient of at most 16 bytes.
	inlineBinaryDigits = 39
	inlineBinaryWork   = (2*5)*(2*5) + 2*5

	// Rat of a one-word coefficient of at most 20 digits at −19 ≤ e < 0.
	inlineRatEgressDigits = 20
	inlineRatEgressWork   = (6*6 + 6) + 20*2 + (2 + 1) + 1
)

// budgetArith returns b's arithmetic axes.
func budgetArith(b Budget) limits { return limits{MaxDigits: b.MaxDigits, MaxWork: b.MaxWork} }

// textLimits is the parse family's view of a Budget: input bytes and
// result digits.
type textLimits struct {
	MaxInputBytes uint64
	MaxDigits     uint64
}

// budgetText returns b's parse axes.
func budgetText(b Budget) textLimits {
	return textLimits{MaxInputBytes: b.MaxInputBytes, MaxDigits: b.MaxDigits}
}
