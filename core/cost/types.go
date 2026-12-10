// SPDX-License-Identifier: Apache-2.0

package cost

import (
	"math"
	"math/bits"
	"runtime"
	"strconv"
)

// ErrorCode identifies a decimal refusal without mutable package sentinels.
// Estimators and BoundEvaluation return bare ErrorCode values directly so
// callers can check them with errors.Is without allocating.
type ErrorCode uint8

const (
	// ErrConversionSyntax: input that is not a decimal literal, or a source
	// that cannot be converted.
	ErrConversionSyntax ErrorCode = iota + 1
	// ErrExponentRange: a result or literal whose exponent does not fit int32.
	ErrExponentRange
	// ErrInsufficientStorage: work refused by a budget or by an addressability
	// limit, before allocating.
	ErrInsufficientStorage
	// ErrInvalidContext: an invalid Context configuration.
	ErrInvalidContext
	// ErrInexact: a trapped Inexact condition, an Exact-mode or
	// non-terminating refusal, or a display or conversion that cannot be exact.
	ErrInexact
	// ErrRounded: a trapped Rounded condition.
	ErrRounded
	// ErrSubnormal: a trapped Subnormal condition.
	ErrSubnormal
	// ErrOverflow: a trapped Overflow condition.
	ErrOverflow
	// ErrUnderflow: a trapped Underflow condition.
	ErrUnderflow
	// ErrInvalidOperation: an operand or argument outside the operation's domain.
	ErrInvalidOperation
	// ErrNonIntegral: an integer conversion of a value with a nonzero fraction.
	ErrNonIntegral
	// ErrIntegerRange: an integer conversion whose value does not fit the
	// target type or width.
	ErrIntegerRange
	// ErrDivisionByZero: a nonzero value divided by zero, or the logarithm of zero.
	ErrDivisionByZero
	// ErrDivisionUndefined: zero divided by zero.
	ErrDivisionUndefined
	// ErrDivisionImpossible: an integer quotient longer than a finite context precision.
	ErrDivisionImpossible
	// ErrEvaluationBudgetRequired: BoundEvaluation received no finite positive
	// unit quota.
	ErrEvaluationBudgetRequired
	// ErrEvaluationBoundOverflow: the permitted-attempt bound cannot fit uint64.
	ErrEvaluationBoundOverflow
)

// Error returns the code's message, prefixed "decimal: ".
func (c ErrorCode) Error() string {
	return "decimal: " + c.Message()
}

// Message returns the unprefixed human-readable description of c.
func (c ErrorCode) Message() string {
	switch c {
	case ErrConversionSyntax:
		return "conversion syntax"
	case ErrExponentRange:
		return "exponent out of range"
	case ErrInsufficientStorage:
		return "insufficient storage"
	case ErrInvalidContext:
		return "invalid context"
	case ErrInexact:
		return "inexact"
	case ErrRounded:
		return "rounded"
	case ErrSubnormal:
		return "subnormal"
	case ErrOverflow:
		return "overflow"
	case ErrUnderflow:
		return "underflow"
	case ErrInvalidOperation:
		return "invalid operation"
	case ErrNonIntegral:
		return "nonintegral value"
	case ErrIntegerRange:
		return "integer out of range"
	case ErrDivisionByZero:
		return "division by zero"
	case ErrDivisionUndefined:
		return "division undefined"
	case ErrDivisionImpossible:
		return "division impossible"
	case ErrEvaluationBudgetRequired:
		return "evaluation bound requires a finite positive unit budget"
	case ErrEvaluationBoundOverflow:
		return "evaluation bound overflows uint64"
	default:
		return "unknown error code"
	}
}

// EvaluationResource identifies the supplied quota exhausted by an adaptive
// call. It is not a numerical condition or a physical addressability limit.
type EvaluationResource uint8

const (
	// EvaluationUnits is the evaluation-unit quota, Budget.MaxWork.
	EvaluationUnits EvaluationResource = iota + 1
	// EvaluationCoefficientDigits is the result-digit quota, Budget.MaxDigits.
	EvaluationCoefficientDigits
)

// String returns the identifier of r.
func (r EvaluationResource) String() string {
	switch r {
	case EvaluationUnits:
		return "EvaluationUnits"
	case EvaluationCoefficientDigits:
		return "EvaluationCoefficientDigits"
	default:
		return "EvaluationResource(" + strconv.Itoa(int(r)) + ")"
	}
}

// BudgetAxis identifies a resource cap axis in a Budget.
type BudgetAxis uint8

const (
	// AxisNone means no specific budget axis was exhausted.
	AxisNone BudgetAxis = iota
	// AxisInputBytes identifies Budget.MaxInputBytes.
	AxisInputBytes
	// AxisInputDigits identifies Budget.MaxInputDigits.
	AxisInputDigits
	// AxisDigits identifies Budget.MaxDigits.
	AxisDigits
	// AxisOutputBytes identifies Budget.MaxOutputBytes.
	AxisOutputBytes
	// AxisAllocBytes identifies a heap-allocation byte cap.
	AxisAllocBytes
	// AxisWork identifies Budget.MaxWork.
	AxisWork
)

var budgetAxisNames = [...]string{
	"None",
	"MaxInputBytes",
	"MaxInputDigits",
	"MaxDigits",
	"MaxOutputBytes",
	"MaxAllocBytes",
	"MaxWork",
}

// String returns the name of the budget axis.
func (a BudgetAxis) String() string {
	if int(a) < len(budgetAxisNames) {
		return budgetAxisNames[a]
	}
	return "BudgetAxis(" + strconv.Itoa(int(a)) + ")"
}

// Shape is what a cost estimator needs of a decimal operand: its coefficient
// digit count, stored exponent, and sign. Digits is 0 exactly for zero.
type Shape struct {
	// Digits is the coefficient digit count, 0 exactly for zero.
	Digits uint64
	// Exponent is the stored exponent.
	Exponent int32
	// Negative is the sign.
	Negative bool
}

// SumShape describes a Sum's operands for EstimateSum without the values:
// their count, their total coefficient digits, the largest adjusted exponent
// of a nonzero operand, the smallest exponent, and whether any operand is
// nonzero.
type SumShape struct {
	// Count is the number of operands.
	Count int
	// Digits is the total of their coefficient digits.
	Digits uint64
	// MaxAdjusted is the largest adjusted exponent of a nonzero operand.
	MaxAdjusted int64
	// MinExponent is the smallest operand exponent.
	MinExponent int32
	// Nonzero reports whether any operand is nonzero.
	Nonzero bool
}

// Cost bounds one budgeted call before it is made. Each field is an upper
// bound on what the call can need of the matching budget axis for every input
// of the estimated shape. HeapBytes bounds the cumulative bytes the call
// allocates, garbage included, as the Go allocator rounds them.
type Cost struct {
	WorkUnits   uint64 // Budget.MaxWork
	Digits      uint64 // Budget.MaxDigits
	InputDigits uint64 // Budget.MaxInputDigits
	InputBytes  uint64 // Budget.MaxInputBytes
	OutputBytes uint64 // Budget.MaxOutputBytes
	HeapBytes   uint64 // cumulative allocated bytes, allocator-rounded
}

// Budget returns the Budget that always admits the estimated call.
func (c Cost) Budget() Budget {
	return Budget{
		MaxInputBytes:  c.InputBytes,
		MaxInputDigits: c.InputDigits,
		MaxDigits:      c.Digits,
		MaxOutputBytes: c.OutputBytes,
		MaxWork:        c.WorkUnits,
	}
}

// Max returns the per-axis maximum of two estimates.
func (c Cost) Max(o Cost) Cost {
	return Cost{
		WorkUnits:   max(c.WorkUnits, o.WorkUnits),
		Digits:      max(c.Digits, o.Digits),
		InputDigits: max(c.InputDigits, o.InputDigits),
		InputBytes:  max(c.InputBytes, o.InputBytes),
		OutputBytes: max(c.OutputBytes, o.OutputBytes),
		HeapBytes:   max(c.HeapBytes, o.HeapBytes),
	}
}

// Budget caps the resources of one call; each Estimate function returns the
// Cost whose Budget admits it. Zero on an axis means no caller limit on that
// axis.
type Budget struct {
	// MaxInputBytes caps the source bytes of text, JSON and Scan input.
	MaxInputBytes uint64
	// MaxInputDigits caps the source digits of an integer conversion.
	MaxInputDigits uint64
	// MaxDigits caps the result coefficient digits.
	MaxDigits uint64
	// MaxOutputBytes caps rendered text.
	MaxOutputBytes uint64
	// MaxWork caps the family's work units.
	MaxWork uint64
}

// EvaluationBound bounds one adaptive attempt under a supplied finite unit
// quota.
type EvaluationBound struct {
	// Units bounds the evaluation units the attempt can charge.
	Units uint64
	// HeapBytes bounds the attempt's cumulative library allocation.
	HeapBytes uint64
}

// BoundEvaluation bounds one attempt of any adaptive function (Exp, Ln, Log10,
// PowDecimal, trigonometric, hyperbolic) under budget.
// For positive W = budget.MaxWork it returns Units W and HeapBytes W + E,
// where E bounds the one *Error a refusal allocates on this target/toolchain.
func BoundEvaluation(budget Budget) (EvaluationBound, error) {
	if budget.MaxWork == 0 {
		return EvaluationBound{}, ErrEvaluationBudgetRequired
	}
	var tally costTally
	e := allocBound(&tally, errorBytes)
	heap := tally.add(budget.MaxWork, e)
	if tally.overflow {
		return EvaluationBound{}, ErrEvaluationBoundOverflow
	}
	return EvaluationBound{Units: budget.MaxWork, HeapBytes: heap}, nil
}

// --- Internal checked arithmetic, sizing, and addressability helpers ---

const (
	wordBytes      = uint64(bits.UintSize / 8)
	slowSmallLimbs = 9
	// holderBytes is the size of a slowCoefficient payload (slice header + 9 uint32).
	holderBytes = 3*wordBytes + 4*slowSmallLimbs
	// slowCoefficientSize is the padded struct size of slowCoefficient.
	slowCoefficientSize = (holderBytes + wordBytes - 1) &^ (wordBytes - 1)
	// bigIntBytes is sizeof(big.Int) = {neg bool, abs []Word} = 4 words.
	bigIntBytes = 4 * wordBytes
	// bigRatBytes is sizeof(big.Rat) = {a, b big.Int} = 8 words.
	bigRatBytes = 8 * wordBytes
	// errorBytes is sizeof(decimal.Error) = 3 strings + uint64 + uint8 + uint8 + uint16 (+ pad).
	errorBytes = 6*wordBytes + 8 + max(4, wordBytes)

	bigIntPage        = uint64(1 << 13)
	bigIntObjectBytes = uint64(64)
	divStackLimbs     = 48
	sqrtStackLimbs    = 64
	powStackLimbs     = 160
	fmaStackLimbs     = 48
	sumStackLimbs     = 32
	binary64Limbs     = 87
)

type costTally struct{ overflow bool }

func (t *costTally) add(values ...uint64) uint64 {
	var sum uint64
	for _, v := range values {
		var carry uint64
		sum, carry = bits.Add64(sum, v, 0)
		if carry != 0 {
			t.overflow = true
		}
	}
	return sum
}

func (t *costTally) mul(x, y uint64) uint64 {
	hi, lo := bits.Mul64(x, y)
	if hi != 0 {
		t.overflow = true
	}
	return lo
}

// allocBound bounds the bytes the Go allocator charges TotalAlloc for one
// n-byte object.
func allocBound(t *costTally, n uint64) uint64 {
	switch {
	case n == 0:
		return 0
	case n <= 32<<10:
		return (n + n/4 + 16 + 15) &^ 15
	default:
		return t.add(n, 8191) &^ 8191
	}
}

func publishBytes(t *costTally, digits, count uint64) uint64 {
	if digits <= 38 {
		return 0
	}
	bytes := allocBound(t, holderBytes)
	if count > slowSmallLimbs {
		bytes = t.add(bytes, allocBound(t, t.mul(4, count)))
	}
	return bytes
}

func estimateError(code ErrorCode) (Cost, error) {
	return Cost{}, code
}

func finishCost(t *costTally, c Cost) (Cost, error) {
	if t.overflow {
		return estimateError(ErrInsufficientStorage)
	}
	return c, nil
}

func checkedAdd(a, b uint64) (uint64, bool) {
	s, carry := bits.Add64(a, b, 0)
	return s, carry == 0
}

func checkedMul(a, b uint64) (uint64, bool) {
	hi, lo := bits.Mul64(a, b)
	return lo, hi == 0
}

func checkedSum(values ...uint64) (uint64, bool) {
	var total uint64
	for _, v := range values {
		var ok bool
		if total, ok = checkedAdd(total, v); !ok {
			return 0, false
		}
	}
	return total, true
}

func subInt64(a, b int64) (int64, bool) {
	r := a - b
	if (b > 0 && r > a) || (b < 0 && r < a) {
		return 0, false
	}
	return r, true
}

func admitted(limit, amount uint64, ok bool) bool {
	return limit == 0 || ok && amount <= limit
}

func digitLimbs(d uint64) uint64 {
	return 1 + (d-1)/9
}

func physicalLimbCountOK(limbs uint64) bool {
	return limbs != 0 && limbs <= uint64(math.MaxInt)/4
}

func limbCountOK(digits uint64) bool {
	return digits != 0 && physicalLimbCountOK(1+(digits-1)/9)
}

func contextFinalCharge(base, n uint64) (uint64, bool) {
	twice, ok1 := checkedMul(n, 2)
	increment, ok2 := checkedAdd(twice, 1)
	work, ok3 := checkedAdd(base, increment)
	return work, ok1 && ok2 && ok3
}

type targetLimits struct {
	wordBits, maxInt, maxAddressBytes, maxObjectBytes uint64
}

func runtimeTargetFor(goos, goarch string, wordBits uint64) targetLimits {
	var heapBits uint
	switch wordBits {
	case 32:
		heapBits = 32
		if goarch == "mips" || goarch == "mipsle" {
			heapBits = 31
		}
	case 64:
		heapBits = 48
		if goarch == "wasm" {
			heapBits = 32
		} else if goos == "ios" && goarch == "arm64" {
			heapBits = 40
		}
	default:
		return targetLimits{}
	}
	addressSpace := uint64(1) << heapBits
	maxObject := addressSpace
	maxAddress := addressSpace - 1
	if wordBits == 32 {
		maxObject--
		maxAddress = 1<<31 - 1
	}
	return targetLimits{
		wordBits:        wordBits,
		maxInt:          1<<(wordBits-1) - 1,
		maxAddressBytes: maxAddress,
		maxObjectBytes:  maxObject,
	}
}

var currentTarget = runtimeTargetFor(runtime.GOOS, runtime.GOARCH, uint64(bits.UintSize))

func roundObject(size uint64) (uint64, bool) {
	withRemainder, ok := checkedAdd(size, bigIntPage-1)
	return withRemainder &^ (bigIntPage - 1), ok
}

func divScratchHeap(limbs, stackLimit uint64) (uint64, bool) {
	if limbs <= stackLimit {
		return 0, true
	}
	maxObject := currentTarget.maxObjectBytes
	if maxObject == 0 || limbs > uint64(math.MaxInt)/4 {
		return 0, false
	}
	bytes, ok := roundObject(limbs * 4)
	return bytes, ok && bytes <= maxObject
}

func divAdmitted(scratchLimbs, resultDigits uint64) bool {
	maxObject := currentTarget.maxObjectBytes
	maxAddress := currentTarget.maxAddressBytes
	if maxObject == 0 {
		return false
	}
	scratchBytes, ok := divScratchHeap(scratchLimbs, divStackLimbs)
	if !ok {
		return false
	}
	var resultBytes uint64
	if resultDigits > 38 {
		limbs := 1 + (resultDigits-1)/9
		if limbs > uint64(math.MaxInt)/4 {
			return false
		}
		resultBytes, ok = roundObject(limbs*4 + 64)
		if !ok || resultBytes > maxObject {
			return false
		}
	}
	total, ok := checkedSum(scratchBytes, resultBytes)
	return ok && total <= maxAddress
}
