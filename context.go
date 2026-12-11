// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"

	"github.com/0xCarbon/decimal/core/arith"
)

// RoundingMode selects a decimal rounding rule for instructed operations.
// The zero value is TiesToEven, so Context{} and every preset round ties to
// even unless a mode is chosen. Monetary rounding should name its mode
// explicitly, usually TiesAwayFromZero, the commercial rounding of prices
// and invoices. Exact refuses a value-changing round.
//
// Worked table: each operand rounded to one decimal place, as
// d.Quantize(-1, mode) returns it. The ties are 2.35, 2.45, −2.35 and
// −2.45; "refused" is Exact's *Error.
//
//	mode                      2.30   2.34   2.35   2.45   2.36  -2.34  -2.35  -2.45  -2.36
//	TiesToEven                 2.3    2.3    2.4    2.4    2.4   -2.3   -2.4   -2.4   -2.4
//	TiesAwayFromZero           2.3    2.3    2.4    2.5    2.4   -2.3   -2.4   -2.5   -2.4
//	TiesTowardZero             2.3    2.3    2.3    2.4    2.4   -2.3   -2.3   -2.4   -2.4
//	TowardZero                 2.3    2.3    2.3    2.4    2.3   -2.3   -2.3   -2.4   -2.3
//	AwayFromZero               2.3    2.4    2.4    2.5    2.4   -2.4   -2.4   -2.5   -2.4
//	TowardPositiveInfinity     2.3    2.4    2.4    2.5    2.4   -2.3   -2.3   -2.4   -2.3
//	TowardNegativeInfinity     2.3    2.3    2.3    2.4    2.3   -2.4   -2.4   -2.5   -2.4
//	Exact                      2.3 refused refused refused refused refused refused refused refused
type RoundingMode = arith.RoundingMode

const (
	// TiesToEven rounds to the nearest value and a tie to the even digit
	// (banker's rounding is TiesToEven): 2.35 → 2.4, 2.45 → 2.4,
	// −2.35 → −2.4. It is the zero value and the default of every context.
	TiesToEven RoundingMode = arith.TiesToEven
	// TiesAwayFromZero rounds to the nearest value and a tie away from zero
	// (commercial rounding is TiesAwayFromZero): 2.45 → 2.5, −2.35 → −2.4,
	// −2.45 → −2.5. Select it explicitly for monetary rounding.
	TiesAwayFromZero = arith.TiesAwayFromZero
	// TiesTowardZero rounds to the nearest value and a tie toward zero:
	// 2.35 → 2.3, 2.36 → 2.4, −2.35 → −2.3.
	TiesTowardZero = arith.TiesTowardZero
	// TowardZero truncates: 2.36 → 2.3, −2.35 → −2.3, −2.36 → −2.3.
	TowardZero = arith.TowardZero
	// AwayFromZero rounds any discarded nonzero digit away from zero:
	// 2.34 → 2.4, −2.34 → −2.4, −2.35 → −2.4.
	AwayFromZero = arith.AwayFromZero
	// TowardPositiveInfinity rounds up (ceiling): 2.34 → 2.4, −2.35 → −2.3,
	// −2.36 → −2.3.
	TowardPositiveInfinity = arith.TowardPositiveInfinity
	// TowardNegativeInfinity rounds down (floor): 2.36 → 2.3, −2.34 → −2.4,
	// −2.35 → −2.4.
	TowardNegativeInfinity = arith.TowardNegativeInfinity
	// Exact refuses a value-changing round with a *Error trapping
	// Inexact: 2.30 → 2.3, while 2.35 and −2.35 are refused.
	Exact = arith.Exact
)

// ExponentGuards gives optional adjusted-exponent bounds to NewContext.
// Emin and Emax are inclusive bounds on adjusted exponents; a nonnil pointer
// selects guards even when both endpoints are zero. NewContext copies the pair.
type ExponentGuards struct {
	// Emin is the smallest normal adjusted exponent.
	Emin int32
	// Emax is the largest adjusted exponent; a larger result overflows.
	Emax int32
}

// ContextConfig configures a Context for NewContext and MustNewContext.
// The zero value configures ExactContext (unlimited precision, TiesToEven,
// no exponent guards, no traps, and no resource budget).
type ContextConfig struct {
	// Precision is the working significant-digit precision. Zero selects
	// unlimited exact precision and requires Guards == nil.
	Precision uint32
	// Rounding selects the rounding rule (default TiesToEven).
	Rounding RoundingMode
	// Guards optionally bounds adjusted exponents; copied by NewContext.
	Guards *ExponentGuards
	// Traps selects the exceptional GDA conditions that return an error.
	Traps Conditions
	// Budget optionally caps input, output, digit, allocation, and work
	// resources on operations run under the resulting Context.
	Budget Budget
}

const contextGuarded uint8 = 1 << 0

// Context is a compact (24-byte on 64-bit), immutable, goroutine-safe decimal
// arithmetic configuration: a working precision, rounding mode, optional
// exponent guards, traps, and an optional resource Budget. Its zero value
// (also returned by ExactContext) has unlimited precision, TiesToEven, no
// exponent guards, no traps, and no budget (zero heap allocations).
type Context struct {
	budget    *Budget // immutable copy when any budget axis is nonzero; nil when unbudgeted
	precision uint32
	emin      int32
	emax      int32
	traps     Conditions
	rounding  RoundingMode
	flags     uint8
}

// trappableConditions is the GDA exceptional-condition inventory that
// contexts may trap; declaredConditions adds the result-direction attributes,
// which are reported but never trappable.
const (
	trappableConditions Conditions = (Underflow << 1) - 1
	declaredConditions  Conditions = (Decreased << 1) - 1
)

func invalidContext(op string) (Context, error) {
	return Context{}, newError(op, ErrInvalidContext)
}

// NewContext constructs an explicit decimal context from cfg. Precision zero
// means exact, unlimited working precision and requires absent guards. A nonnil
// guard pair must have Emin <= Emax and Etiny = Emin-(Precision-1) within the
// int32 stored-exponent domain. Unknown modes or trap bits are invalid.
// Failure returns Context{} and *Error with ErrInvalidContext identity.
func NewContext(cfg ContextConfig) (Context, error) {
	c, err := newContext(cfg.Precision, cfg.Rounding, cfg.Guards, cfg.Traps, "NewContext")
	if err != nil {
		return Context{}, err
	}
	return c.WithBudget(cfg.Budget), nil
}

// MustNewContext is for trusted constant configurations. It panics with the
// *Error returned by NewContext if cfg is invalid.
func MustNewContext(cfg ContextConfig) Context {
	c, err := NewContext(cfg)
	if err != nil {
		panic(err)
	}
	return c
}

// BudgetContext returns an ExactContext with the resource budget b attached.
// It is shorthand for ExactContext().WithBudget(b).
func BudgetContext(b Budget) Context {
	return ExactContext().WithBudget(b)
}

func newContext(precision uint32, rounding RoundingMode, guards *ExponentGuards, traps Conditions, op string) (Context, error) {
	if rounding > Exact || traps&^trappableConditions != 0 {
		return invalidContext(op)
	}
	c := Context{precision: precision, rounding: rounding, traps: traps}
	if guards == nil {
		return c, nil
	}
	if precision == 0 || guards.Emin > guards.Emax {
		return invalidContext(op)
	}
	etiny := int64(guards.Emin) - (int64(precision) - 1)
	if etiny < math.MinInt32 || etiny > math.MaxInt32 {
		return invalidContext(op)
	}
	c.emin = guards.Emin
	c.emax = guards.Emax
	c.flags |= contextGuarded
	return c, nil
}

func (c Context) guarded() bool { return c.flags&contextGuarded != 0 }

func (c Context) guards() ExponentGuards { return ExponentGuards{Emin: c.emin, Emax: c.emax} }

// Precision returns the working significant-digit precision.
func (c Context) Precision() uint32 { return c.precision }

// Rounding returns the context's rounding mode.
func (c Context) Rounding() RoundingMode { return c.rounding }

// ExponentGuards returns the copied guard pair and whether it is present.
func (c Context) ExponentGuards() (ExponentGuards, bool) {
	if !c.guarded() {
		return ExponentGuards{}, false
	}
	return ExponentGuards{Emin: c.emin, Emax: c.emax}, true
}

// Traps returns the selected condition trap set.
func (c Context) Traps() Conditions { return c.traps }

// Budget returns the context's resource budget. The zero Budget is unlimited.
func (c Context) Budget() Budget {
	if c.budget == nil {
		return Budget{}
	}
	return *c.budget
}

// limits returns the arithmetic budget axes of c without allocating.
func (c Context) limits() limits {
	if c.budget == nil {
		return limits{}
	}
	return budgetArith(*c.budget)
}

// textLimits returns the parse/text budget axes of c without allocating.
func (c Context) textLimits() textLimits {
	if c.budget == nil {
		return textLimits{}
	}
	return budgetText(*c.budget)
}

// displayLimits returns the display budget axes of c without allocating.
func (c Context) displayLimits() displayLimits {
	if c.budget == nil {
		return displayLimits{}
	}
	return budgetDisplay(*c.budget)
}

// Spec returns the pure numerical specification of c (working precision,
// rounding mode, and optional adjusted-exponent guards) for lower-level
// packages such as core/cost.
func (c Context) Spec() arith.ContextSpec {
	return arith.ContextSpec{
		Precision: c.precision,
		Rounding:  c.rounding,
		Emin:      c.emin,
		Emax:      c.emax,
		Guarded:   c.guarded(),
	}
}

// guardsOf is the context's guard pair as newContext takes it.
func (c Context) guardsOf() *ExponentGuards {
	if !c.guarded() {
		return nil
	}
	g := ExponentGuards{Emin: c.emin, Emax: c.emax}
	return &g
}

// WithPrecision derives a context with precision p, validated as NewContext
// validates it against the guards; 0 is unlimited and needs no guards. The
// receiver is not mutated; failure returns Context{} and an
// ErrInvalidContext error.
func (c Context) WithPrecision(p uint32) (Context, error) {
	return c.derived(newContext(p, c.rounding, c.guardsOf(), c.traps, "Context.WithPrecision"))
}

// WithRounding derives a context with rounding mode m. An unknown mode
// returns Context{} and an ErrInvalidContext error.
func (c Context) WithRounding(m RoundingMode) (Context, error) {
	return c.derived(newContext(c.precision, m, c.guardsOf(), c.traps, "Context.WithRounding"))
}

// WithGuards derives a context with the adjusted-exponent guards g,
// validated as NewContext validates them.
func (c Context) WithGuards(g ExponentGuards) (Context, error) {
	return c.derived(newContext(c.precision, c.rounding, &g, c.traps, "Context.WithGuards"))
}

// derived carries c's immutable budget pointer onto a successfully rebuilt
// context.
func (c Context) derived(out Context, err error) (Context, error) {
	if err != nil {
		return Context{}, err
	}
	out.budget = c.budget
	return out, nil
}

// withLimits returns c with arithmetic budget axes l, for internal kernels
// that charge a derived budget.
func (c Context) withLimits(l limits) Context {
	if l == (limits{}) {
		if c.budget == nil {
			return c
		}
		b := *c.budget
		b.MaxDigits, b.MaxAllocBytes, b.MaxWork = 0, 0, 0
		return c.WithBudget(b)
	}
	b := c.Budget()
	b.MaxDigits, b.MaxAllocBytes, b.MaxWork = l.MaxDigits, l.MaxAllocBytes, l.MaxWork
	return c.WithBudget(b)
}

// WithoutGuards derives a context with no exponent guards; it cannot fail.
func (c Context) WithoutGuards() Context {
	c.emin, c.emax = 0, 0
	c.flags &^= contextGuarded
	return c
}

// WithBudget derives a context whose operations refuse, with
// ErrInsufficientStorage and before allocating, any call the budget does
// not admit. A zero Budget clears any attached budget without allocating.
// Every budget is valid; the receiver is not mutated.
func (c Context) WithBudget(b Budget) Context {
	if b == (Budget{}) {
		c.budget = nil
		return c
	}
	cp := b
	c.budget = &cp
	return c
}

// WithTraps derives a context with an independently selected trap set. It
// never mutates the receiver. Unknown condition bits return Context{} and a
// typed InvalidContext error; any GDA exceptional condition bit is permitted,
// but the result-direction attributes Increased and Decreased are not.
func (c Context) WithTraps(traps Conditions) (Context, error) {
	if traps&^trappableConditions != 0 {
		return invalidContext("Context.WithTraps")
	}
	c.traps = traps
	return c, nil
}

// ExactContext returns the zero Context: unlimited exact precision, TiesToEven,
// no exponent guards, no traps, and no resource budget (0 allocations).
func ExactContext() Context { return Context{} }

// Decimal32 returns a 7-digit numerical context with Emin -95 and Emax 96,
// TiesToEven, and no traps. It does not impose an IEEE encoding or clamping.
func Decimal32() Context {
	return Context{precision: 7, emin: -95, emax: 96, flags: contextGuarded}
}

// Decimal64 returns a 16-digit numerical context with Emin -383 and Emax 384,
// TiesToEven, and no traps. It adds no encoding or clamping.
func Decimal64() Context {
	return Context{precision: 16, emin: -383, emax: 384, flags: contextGuarded}
}

// Decimal128 returns a 34-digit numerical context with Emin -6143 and Emax 6144,
// TiesToEven, and no traps. It adds no encoding or clamping.
func Decimal128() Context {
	return Context{precision: 34, emin: -6143, emax: 6144, flags: contextGuarded}
}
