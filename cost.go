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
// returns the Cost whose Budget admits it. Attach a Budget to any Context with
// Context.WithBudget or BudgetContext(b). Zero on an axis means no caller
// limit on that axis:
//
//   - MaxInputBytes caps the source bytes of text, JSON and Scan input.
//   - MaxInputDigits caps the source digits of an integer conversion.
//   - MaxDigits caps the result coefficient digits.
//   - MaxOutputBytes caps rendered text.
//   - MaxAllocBytes caps heap allocation bytes.
//   - MaxWork caps operation work units.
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
	// AxisAllocBytes identifies Budget.MaxAllocBytes.
	AxisAllocBytes = cost.AxisAllocBytes
	// AxisWork identifies Budget.MaxWork.
	AxisWork = cost.AxisWork
)

// ShapeOf returns d's shape in O(1) without allocating.
func ShapeOf(d Decimal) Shape {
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

// limits is the arithmetic families' view of a Budget: result digits,
// heap allocation bytes, and work units.
type limits struct {
	MaxDigits     uint64
	MaxAllocBytes uint64
	MaxWork       uint64
}

// admits reports whether l admits a call that needs at most digits result
// digits and at most work work units (and 0 heap bytes).
func (l limits) admits(digits, work uint64) bool {
	return (l.MaxDigits == 0 || l.MaxDigits >= digits) && (l.MaxWork == 0 || l.MaxWork >= work)
}

// checkAlloc verifies that an allocation of rawBytes fits within l.MaxAllocBytes
// (rounded via tariff.AllocBound).
func (l limits) checkAlloc(op string, rawBytes uint64) error {
	if l.MaxAllocBytes == 0 || rawBytes == 0 {
		return nil
	}
	var tally tariff.Tally
	bound := tariff.AllocBound(&tally, rawBytes)
	if tally.Overflow || bound > l.MaxAllocBytes {
		return budgetError(op, AxisAllocBytes, l.MaxAllocBytes)
	}
	return nil
}

// checkAllocBound verifies that an already-bounded heap byte count fits
// within l.MaxAllocBytes.
func (l limits) checkAllocBound(op string, bound uint64) error {
	if l.MaxAllocBytes != 0 && bound > l.MaxAllocBytes {
		return budgetError(op, AxisAllocBytes, l.MaxAllocBytes)
	}
	return nil
}

// checkDigits verifies that a result of digits fits within l.MaxDigits.
func (l limits) checkDigits(op string, digits uint64, ok bool) error {
	if l.MaxDigits != 0 && (!ok || digits > l.MaxDigits) {
		return budgetError(op, AxisDigits, l.MaxDigits)
	}
	return nil
}

// checkWork verifies that work fits within l.MaxWork.
func (l limits) checkWork(op string, work uint64, ok bool) error {
	if l.MaxWork != 0 && (!ok || work > l.MaxWork) {
		return budgetError(op, AxisWork, l.MaxWork)
	}
	return nil
}

// budgetCheckAlloc checks rawBytes against b.MaxAllocBytes.
func budgetCheckAlloc(b Budget, op string, rawBytes uint64) error {
	if b.MaxAllocBytes == 0 || rawBytes == 0 {
		return nil
	}
	var tally tariff.Tally
	bound := tariff.AllocBound(&tally, rawBytes)
	if tally.Overflow || bound > b.MaxAllocBytes {
		return budgetError(op, AxisAllocBytes, b.MaxAllocBytes)
	}
	return nil
}

// publishAllocCheck verifies that publishing a result of digits/count limbs
// fits within budget.MaxAllocBytes before allocating.
func publishAllocCheck(budget limits, digits, count uint64, op string) error {
	if budget.MaxAllocBytes == 0 || digits <= 38 {
		return nil
	}
	var tally tariff.Tally
	bound := publishBytes(&tally, digits, count)
	if tally.Overflow || bound > budget.MaxAllocBytes {
		return budgetError(op, AxisAllocBytes, budget.MaxAllocBytes)
	}
	return nil
}

// budgetArith returns b's arithmetic axes.
func budgetArith(b Budget) limits {
	return limits{MaxDigits: b.MaxDigits, MaxAllocBytes: b.MaxAllocBytes, MaxWork: b.MaxWork}
}

// textLimits is the parse family's view of a Budget: input bytes, result
// digits, and heap allocation bytes.
type textLimits struct {
	MaxInputBytes uint64
	MaxDigits     uint64
	MaxAllocBytes uint64
}

// budgetText returns b's parse axes.
func budgetText(b Budget) textLimits {
	return textLimits{MaxInputBytes: b.MaxInputBytes, MaxDigits: b.MaxDigits, MaxAllocBytes: b.MaxAllocBytes}
}
