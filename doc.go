// SPDX-License-Identifier: Apache-2.0

// Package decimal provides exact, immutable, finite decimal numbers with
// arbitrary-size coefficients and int32 base-ten exponents, implemented in
// pure Go with no dependencies outside the standard library.
//
// A [Decimal] is a coefficient and an exponent: 1.10 is 110×10⁻² and stays
// distinct from 1.1 (11×10⁻¹) in text and accessors, while [Decimal.Equal],
// [Decimal.Compare] and [Hasher] use numeric equality across such cohorts.
// Values below 2¹²⁸ are stored inline without allocation; larger
// coefficients use a single noscan slice of immutable base-10¹⁸ uint64 limbs
// that copies share safely (32 bytes per Decimal, PtrBytes == 8 on 64-bit
// targets; a zero-unsafe -tags purego layout is also supported). An
// operation whose operands and result are inline allocates nothing, and
// larger results allocate their single limb slice once. The zero value is 0.
// The value space is finite: there are no NaNs, infinities or negative zero.
//
// # Construction and text
//
// [Parse], [MustParse], [New], [FromInt], [FromUint], [FromInt64],
// [FromUint64] and [FromBigInt] preserve the constructed coefficient and
// exponent. [Decimal.Text] and [Decimal.String] emit canonical text for that
// cohort, [Decimal.AppendText] appends it without allocating, and
// [Decimal.Reduce] makes normalization explicit. [Decimal.Exponent] and
// [Decimal.CoefficientDigits] report the stored scale.
//
// # Arithmetic and Context
//
// Everyday exact operations live on [Decimal]: [Decimal.Add], [Decimal.Sub],
// [Decimal.Mul], [Decimal.Div], [Decimal.Quo], [Decimal.Rem],
// [Decimal.RemNear], [Decimal.Sqrt], [Decimal.Pow], [Decimal.Quantize] and
// [Decimal.Round]. They never round implicitly; [Decimal.Div], [Decimal.Sqrt]
// and [Decimal.Pow] return exact results or refuse with a remedy pointing to
// the corresponding [Context] method.
//
// Rounding, precision, exponent guards, traps, transcendental functions, and
// resource budgets are configured on a compact (24-byte), immutable [Context]
// built via [NewContext], [MustNewContext], [BudgetContext], or the presets
// [ExactContext], [Decimal32], [Decimal64] and [Decimal128]. Every [Context]
// operation reports the GDA [Conditions] it raised; trapped conditions return
// an [*Error]. Every inexact rounding also reports [Increased] or [Decreased],
// the side of the exact value its result lies on ([Conditions.Direction]);
// these two are never trappable. The zero RoundingMode is [TiesToEven], and
// [Exact] refuses any value-changing round. Monetary code should name its
// mode, usually [TiesAwayFromZero]; the [RoundingMode] documentation has a
// worked table of every mode, and docs/cookbook.md collects the recipes.
//
// [TowardNegativeInfinity] never reports Increased and
// [TowardPositiveInfinity] never reports Decreased, so the two bracket the
// exact value, unless Overflow is also reported: a guarded overflow
// substitutes the finite largest value in every mode (for example
// TowardPositiveInfinity can return it with Decreased|Overflow), and such a
// result is no finite bound.
//
// [Decimal.Div] returns a terminating quotient exactly (1/4 is 0.25) and
// refuses a non-terminating one such as 1/3 with a remedy instead of
// choosing a scale. [Context.Div] rounds the quotient once to the context
// precision; [Context.DivToExponent] rounds it once to a fixed exponent, the
// shape of SQL DECIMAL division and AVG. A zero divisor returns
// [ErrDivisionByZero], or [ErrDivisionUndefined] for 0/0.
//
// [Decimal.Quo] returns the truncated integer quotient at exponent 0, and
// [Decimal.Rem] and [Decimal.RemNear] the exact remainders x − q·y and
// x − n·y (n nearest, ties to even) at the smaller operand exponent: 10.5
// Rem 3 is 1.5 and 3 Rem 0.29 is 0.10. They never round; a finite context
// precision ([Context.Quo], [Context.Rem], [Context.RemNear]) refuses a
// quotient longer than p with [ErrDivisionImpossible]. A remainder never
// materializes the quotient, so 1E+2147483647 Rem 7 costs a few hundred limb
// operations.
//
// Rationals follow the same policy. [FromRat] converts a terminating
// *big.Rat exactly (3/40 is 0.075) and refuses 1/3 with the same remedy;
// [Context.FromRat] and [Context.FromRatToExponent] round it once, and
// [Decimal.Rat] and [Context.Rat] return the value as an exact *big.Rat in
// lowest terms.
//
// Doubles are exact binary rationals. [FromFloat64Exact] expands one exactly
// (0.1 is 0.1000000000000000055511151231257827021181583404541015625), while
// [FromFloat64] uses Dragonbox to produce the shortest round-trip digits
// (0.1, matching strconv) with zero heap allocation.
// [Context.FromFloat64ToExponent] and [Context.FromFloat64] round the exact
// value once from a stack expansion, without heap allocation.
// [Decimal.Float64] and [Context.Float64] return the double selected by a
// mode, together with Conditions that report exactness, direction, and IEEE
// 754 overflow and underflow, so the floor and ceiling bracket the decimal.
// [Decimal.Float64Approx] returns the nearest binary64 value (ties to even)
// without computing Conditions. [CompareFloat64] orders a decimal against a
// double without converting either one. Their work does not grow with the
// exponent: at most one exact comparison, and only when a rounding boundary
// lies within 2^−59 of the value, relative to it.
//
// Rounding has explicit targets and never happens implicitly.
// [Decimal.Quantize] and [Context.Quantize] round to a stored exponent,
// [Decimal.Round] and [Context.Round] round to a number of fractional decimal
// places, [Context.RoundToPrecision] rounds to a number of significant digits,
// and [Context.RoundToIntegral] rounds to exponent 0.
// [Context.RoundToMultiple] rounds to a multiple such as a cash increment
// (2.525 to 0.05 is 2.50 under TiesToEven), deciding on the exact quotient so
// it never double-rounds.
//
// [Context.FMA] rounds the exact x·y + z once, so it can differ from
// [Context.Mul] then [Context.Add], which round twice; with [ExactContext] it
// returns the exact sum, as Mul then Add would. [Context.Sum] and
// [Context.Dot] accumulate exactly and round at most once.
//
// # Sessions and streaming accumulation
//
// [Context.NewSession] creates a goroutine-local [Session] that accumulates
// sticky [Conditions], latches the first error, and short-circuits subsequent
// operations so multi-step formulas require only one [Session.Err] check.
// [NewAccumulator] and [Context.NewAccumulator] create a streaming
// [Accumulator] supporting [Accumulator.Add], [Accumulator.AddMul], and
// [Accumulator.AddSeq] with zero allocations on inline streams and at most
// one rounding on [Accumulator.Result].
//
// # Algebraic and transcendental functions
//
// [Decimal.Sqrt] returns an exact root or refuses, as Div does for a
// non-terminating quotient; [Context.Sqrt] rounds the root once, correctly in
// every mode, deciding ties from the exact remainder
// (docs/reference/correct-rounding.md).
//
// [Decimal.Pow] takes an int32 exponent and returns the exact power, the
// repeated-multiplication cohort (1.10² is 1.2100), or refuses a
// non-terminating reciprocal; [Context.Pow] rounds x^n once, correctly in
// every mode (docs/reference/correct-rounding.md). 0⁰ is 1, the empty
// product, where GDA's power gives NaN (a documented deviation).
//
// [Context.Exp], [Context.Ln], [Context.Log10] and [Context.PowDecimal] (a
// Decimal exponent) are correctly rounded in every mode
// (docs/reference/correct-rounding.md): backed by certified binary-radix
// midpoint-radius balls in package core/ball (stack-only Tier-1 for p ≤ 34
// and Tier-2 doubling working precision with Paterson–Stockmeyer, AGM and
// binary-splitting Chudnovsky π), working precision grows until the bounds
// prove the rounding, with no guard-digit guess or iteration cap.
// Mathematical exactness alone decides Inexact: Exp(0) is 1, Ln(1) is 0,
// Log10(1000) is 3 and 4^0.5 is exactly 2, and an exact tie such as
// 2.25 = (81/16)^0.5 at two digits rounds as a tie. Under [ExactContext],
// they return exact values or refuse as Div does. A negative Ln or Log10
// operand, and a negative base with a noninteger exponent, are invalid; zero
// is ErrDivisionByZero. Their [Budget] bounds a whole attempt, success or
// refusal, and [github.com/0xCarbon/decimal/core/cost.BoundEvaluation] turns
// it into a heap bound.
//
// The trigonometric and hyperbolic functions ([Context.Sin], [Context.Cos],
// [Context.Tan], [Context.Asin], [Context.Acos], [Context.Atan],
// [Context.Atan2], [Context.Sinh], [Context.Cosh], [Context.Tanh],
// [Context.Asinh], [Context.Acosh], [Context.Atanh]) use the same machinery,
// in radians: exact at their zero or one arguments, correctly rounded in
// every mode otherwise (docs/reference/correct-rounding.md). Reducing a huge
// argument modulo π/2 needs π to about as many digits as the argument's
// exponent; that work is charged, so a finite budget refuses it first.
//
// Each correctly rounded operation's argument, the test that checks its
// reduction or enclosure, and its validating named cases are listed in
// docs/reference/correct-rounding.md.
//
// [ParseToExponent] and [ParseContext] round a literal once while parsing
// it, the shape of SQL CAST(text AS DECIMAL(p,s)): only the result's digits
// are stored, so a long literal rounded to a short result allocates nothing,
// and an exponent far below int32 rounds by value (1e-99999999999 at exponent
// −2 is 0.00). The parse family is generic, so a string or a []byte is parsed
// in place.
//
// # Resource budgets
//
// Decimal coefficients can grow without bound, so every operation whose cost
// depends on its inputs obeys a [Budget] attached to its [Context] via
// [Context.WithBudget] or [BudgetContext]. A budget only refuses work before
// allocating; it never changes a result. Zero fields mean no caller limit.
//
// To charge its own meter before calling, a caller asks an estimator in
// package core/cost: EstimateMul, EstimateDiv, EstimateFromRat,
// EstimateParse and their peers take operand [Shape] values (from [ShapeOf])
// or sizes and return a [Cost]: the work units, digits, bytes and heap
// allocation the call can consume, without allocating. A budget built from a
// Cost (for example [Cost.Budget]) always admits the call, and within a
// family time is affine in charged units, so a work cap bounds latency. The
// adaptive functions have no completion estimate: their Budget caps
// evaluation units shared by every phase of one attempt, and
// core/cost.BoundEvaluation bounds its cumulative heap.
//
// # Display and interoperation
//
// [Decimal.Fixed], [Decimal.Scientific] and [Decimal.Engineering] (and their
// [Context] counterparts [Context.Fixed], [Context.Scientific],
// [Context.Engineering], [Context.AppendFixed], [Context.AppendScientific]
// and [Context.AppendEngineering]) render with explicit digits and rounding;
// [Decimal.Format] supports the %v, %s, %f and %e verbs with zero heap
// allocations on inline values; %+v is %v and %#v is
// decimal.MustParse("text"). Both [Decimal] and [NullDecimal] implement
// [encoding.TextMarshaler], [encoding.TextUnmarshaler],
// [encoding.TextAppender], [encoding.BinaryMarshaler],
// [encoding.BinaryUnmarshaler], [encoding.BinaryAppender], [json.Marshaler],
// [json.Unmarshaler], Go 1.27 encoding/json/v2 MarshalerTo and
// UnmarshalerFrom (honoring json.StringifyNumbers and struct tag
// `json:",string"`), [driver.Valuer] and [sql.Scanner]. The compact
// self-delimiting binary wire format preserves cohorts and encodes SQL NULL
// as one byte ([Context.UnmarshalBinary] and [Context.UnmarshalBinaryNull]
// enforce budgets). [QuotedDecimal], [NullQuotedDecimal],
// [Decimal.AppendJSON] and [Decimal.AppendJSONString] provide explicit
// quoted JSON output for JavaScript and TypeScript consumers without global
// state. [NewInt128], [CoefficientInt128], [NewTwosComplement],
// [Context.NewTwosComplement] and [AppendTwosComplement] exchange the exact
// coefficient with 128-bit storage lanes and Parquet or Arrow
// two's-complement bytes, the exponent carried separately. [ToFixed64],
// [FromFixed64], [ToFixed128] and [FromFixed128] bridge to pointer-free
// core/fixed columnar types with zero allocations. With database/sql, a
// Decimal binds as canonical text and [Decimal.Scan] and [Context.Scan] read
// text, every int and uint type, float64 and float32 (as their exact binary
// value) and any engine's exact decimal through the decompose convention;
// they also accept big.Int/*big.Int and terminating big.Rat/*big.Rat values.
// [NullDecimal] and [NullOf] carry SQL NULL. [SQLDecimal] opts a value into
// decompose binding for drivers that type parameters by value. JSON emits
// bare numbers by default and accepts numbers or strings ([Context.ParseJSON]
// applies a budget). [Decimal.Int64], [Decimal.Uint64], [Decimal.BigInt] and
// [Context.BigInt] convert exactly or fail.
//
// # Equality and keys
//
// Decimal is deliberately not comparable: == and map[Decimal]V do not
// compile, because two cohorts of one number would otherwise differ. Use
// [Decimal.Equal], [Decimal.Key] for native comparable map[Key]V lookups
// (zero allocations for inline values), a text key from d.Reduce().Text(),
// or [Hasher] with a caller-owned [maphash.Hash] for hash tables.
//
// # Errors
//
// Only the Must* constructors ([MustParse], [MustNewContext]) panic; every
// other operation failure returns an [*Error]: [errors.Is] matches its
// [ErrorCode], or for a trapped condition set the code of each trapped
// condition; the core/cost Estimate functions and BoundEvaluation return a
// bare ErrorCode. An Error's Op names the exported function, Condition the
// GDA condition, Input a bounded snippet (at most 64 bytes) of a parse
// failure, Remedy the instruction that avoids a refusal, and Resource
// ([BudgetAxis]) and Limit the exhausted budget axis.
// Values are immutable and safe for concurrent use.
//
// # Documentation
//
// The repository's docs directory holds the rest of the documentation set:
// docs/reference/semantics.md (the value model, cohorts, contexts,
// conditions, errors and budgets),
// docs/api-guide.md (how the API is organized and which call fits a task),
// docs/cookbook.md (recipes, including map keys that span Decimal and
// float64), docs/interop.md (database/sql, SQL DECIMAL(p,s) columns, JSON
// v1/v2, compact binary wire format and binary lanes),
// docs/core-guide.md (the six power-user core/ packages),
// docs/migration.md (migration recipes from shopspring/decimal,
// cockroachdb/apd and govalues/decimal),
// docs/reference/correct-rounding.md (the correctly rounded operations and
// how each is verified) and docs/rationale.md (why the design is what it
// is). Their Go examples are the runnable examples of this package.
package decimal
