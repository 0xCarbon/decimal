# Design rationale

Why Decimal is built the way it is. Each section states a choice and the
alternatives it beat. What the library promises is in the
[semantics reference](reference/semantics.md); how to call it is in the
[API guide](api-guide.md).

## A finite value space

Every value is a sign, an unbounded integer coefficient and an int32
exponent. There is no NaN, no infinity and no negative zero: division by
zero, 0/0 and non-finite text are errors, never values.

- **Why not the GDA/IEEE specials.** They need a second exceptional channel
  beside error returns, and a NaN that flows onward hides the failure that
  made it. They also cannot be checked by the `math/big` rational oracle
  that anchors the test suite.
- **Why not a fixed-width decimal128.** A 34-digit ceiling is a semantic
  wall, and dropping the cohort would lose the scale that money and SQL
  columns carry.
- **Scale is part of the value's state.** `1.10` keeps exponent −2; nothing
  normalizes silently, and `Reduce` is the explicit way to drop trailing
  zeros.
- **Guards stay finite.** A context may set exponent guards; a result
  above the upper guard is the largest finite value of the context, and a
  result below the lower guard is rounded once at the Etiny quantum. Both
  are ordinary finite values.

## Representation: two bands, one value

`Decimal` (32 bytes, `PtrBytes == 8` on 64-bit targets) holds the
coefficient inline in two 64-bit words when it is below 2¹²⁸ (up to 38 full
digits), and otherwise points directly to a single `noscan` slice of
immutable base-10¹⁸ `uint64` limbs (with a zero-`unsafe` `-tags purego`
twin). The boundary is invisible: every operation has one meaning on both
sides.

- **Why not a `math/big` carrier.** It allocates per operation, and
  pointer `==` splits equal values into different map keys. `math/big` is
  used at the boundaries (`big.Int`, `big.Rat`) and as the test oracle.
- **Why not a fixed 96-bit decimal (.NET, rust_decimal).** A hard
  coefficient wall of 28–29 digits turns ordinary growth into an error.
  For GC-sensitive columnar storage that explicitly wants fixed width with
  zero pointers, `core/fixed` provides `noscan` `Dec64` (16B, 19 digits)
  and `Dec128` (24B, 38 digits) with zero-alloc conversions to `Decimal`.
- **Why not DPD or BID.** The IEEE interchange encodings are a separable
  codec layer, not a carrier.
- **Non-comparable by construction, with explicit `Key()`.** `Decimal`
  cannot be used with `==` or as a map key: two members of one cohort would
  otherwise be different keys. Equality, ordering and hashing are methods
  (`Equal`, `Compare`, `Hasher`), `Decimal.Key()` produces a comparable
  canonical `Key` for native `map[decimal.Key]V` (zero allocations for
  inline values), and the [cookbook](cookbook.md#keys-for-maps) shows every
  key recipe.
- **Allocation follows size.** An operation on inline operands with an
  inline result allocates nothing; a larger result allocates a single
  `noscan` `[]uint64` limb slice under the default layout. The benchmark
  suite pins every allocation class, including the operand-bound and
  `math/big`-bound ones.
- **Pure Go with narrow, audited allowlists.** No assembly, no cgo, and no
  third-party dependencies. Narrow `unsafe` slice reconstruction lives
  strictly in `internal/unsafeutil` with a zero-`unsafe` `//go:build purego`
  twin. Multi-ISA vector kernels (`AVX-512` → `AVX2` → `AVX-128` on `amd64`,
  `NEON` on `arm64`) use `simd/archsimd` strictly inside `internal/simd`
  with bit-identical SWAR/scalar twins; `GOEXPERIMENT=simd`, scalar
  (`GOEXPERIMENT=`) and `-tags purego` all pass the same suite with
  bit-identical results.

## Precision model: exact until told otherwise

Arithmetic is exact by default. `Add`, `Sub` and `Mul` return the exact
result; `Div` returns it when the quotient terminates and refuses
otherwise. A result that needs rounding needs an instruction: a target
exponent, a number of significant digits, or a `Context`.

- **Why not precision by default (GDA, decNumber, libmpdec, apd).** A
  default precision rounds silently, and callers inherit defaults they
  never chose, which differ between implementations of the same model.
- **Why not per-value SQL precision and scale.** The engines disagree, so
  there is no single SQL decimal semantics to adopt; SQL `DECIMAL(p,s)` is
  composed from a `Context` and `Quantize` instead (see the
  [interop guide](interop.md)).
- **Contexts are explicit, immutable values.** A context carries
  precision, rounding mode, optional exponent guards, traps and a budget.
  There is no package-level context and no global state that changes a
  result. The zero `Context{}` is exact.
- **The scale of an exact result is predictable.** Each operation has an
  ideal exponent: the smaller one for addition, the sum for
  multiplication, the difference for division. Addition and
  multiplication return the exact result at it; exact division returns
  the quotient at the exponent closest to it that holds the exact value,
  so 1/4 is 0.25. Trailing zeros are neither padded nor stripped past the
  ideal.

## A named rounding catalog

Seven rounding modes plus `Exact`: `TiesToEven` (the zero value and the
default), `TiesAwayFromZero`, `TiesTowardZero`, `TowardZero`,
`AwayFromZero`, `TowardPositiveInfinity` and `TowardNegativeInfinity`.
`Exact` refuses any rounding that would change the value; dropping only
zeros is allowed and reported as `Rounded`.

- **Names say what happens at a tie.** The two traditional names that
  pair "half" with "up" or "down" are ambiguous, notably for negative
  operands, so no identifier uses them and no document uses them
  unqualified. Money that must round ties away from zero selects
  `TiesAwayFromZero` explicitly; the cookbook shows it.
- **Two targets, no third.** A rounding names either an exponent or a
  number of significant digits. Rounding to a multiple, such as a cash
  increment, is an operation (`RoundToMultiple`), not a mode.
- **Placement is the application's.** Whether to round per line or per
  invoice is policy; the library has no placement API.
- **Every rounding reports its direction.** The returned `Conditions`
  carry `Inexact` and `Rounded`, and say whether the result is above or
  below the exact value.

## Errors and conditions

No library operation panics on any input; only the `Must*` constructors
(`MustParse`, `MustNewContext`) panic. Failures are typed errors that wrap
an `ErrorCode` for `errors.Is`. Events that do not abort, such as `Inexact`
and `Rounded`, are returned with the result; nothing accumulates in a flag
register or in package state. A context's traps turn a chosen condition
into an error, and domain violations are never silent.

- **Why not panics.** One missed input class crashes a service. Several
  existing Go decimal libraries panic on inputs such as a zero divisor or
  an oversized exponent.
- **Why not GDA status flags.** Sticky flags need mutable shared state,
  which contradicts immutable values and concurrent use. Callers who want
  sticky conditions and a single end-of-formula error check opt into a
  goroutine-local `Session` via `ctx.NewSession()`.

## Budgets: refuse before allocating

Operations whose result or working storage can outgrow their inputs
obey a `Budget` attached to a `Context` (`Context.WithBudget` or
`BudgetContext`). A budget caps input bytes, input digits, result digits,
output bytes, heap allocation bytes and work units; size arithmetic,
addressability and the budget are checked before anything is allocated,
and a refusal returns `ErrInsufficientStorage` with the exhausted axis in
`Error.Resource`. A zero budget field means no caller quota, not a global
cap.

- **Why budgets are per call on `Context`.** A global cap would be hidden
  state, and proliferating parallel `…WithBudget` variants would double
  the API surface. Every configurable or budgeted operation runs on
  `Context`, where `ExactContext()` (the zero `Context{}`) is exact and
  `BudgetContext(b)` adds a budget without changing numeric results.
- **One budget type.** `Budget` names the six axes of `Cost`
  (`MaxInputBytes`, `MaxInputDigits`, `MaxDigits`, `MaxOutputBytes`,
  `MaxAllocBytes`, `MaxWork`); each family reads its own axes and ignores
  the rest, and `Cost.Budget()` builds one that admits the estimated call.
- **Why the budget is predictable.** `ShapeOf` and the `core/cost`
  `Estimate` functions compute a call's `Cost` from operand shapes and
  `ctx.Spec()` before the call, and a budget built from that cost always
  admits it.
- **Why finite-precision calls stay bounded.** Their work does not grow
  with quantities the result does not need: context `Add` and `Sub`
  reduce an operand that lies wholly below the rounding position to one
  sticky digit, so neither the work nor the budget charge depends on the
  exponent gap.
- **Adaptive evaluation charges its own units.** The adaptive functions
  (`Exp`, `Ln`, `Log10`, `PowDecimal` and the trigonometric and hyperbolic
  functions) read `MaxDigits`, `MaxAllocBytes` and `MaxWork` from the
  context's `Budget` in evaluation units charged before each stage.

## Correct rounding through certified enclosures

`Decimal.Sqrt`, `Decimal.Pow`, `Context.Sqrt`, `Context.Pow`,
`Context.Exp`, `Context.Ln`, `Context.Log10`, `Context.PowDecimal` and
the trigonometric and hyperbolic functions on `Context` are correctly
rounded in every mode under a finite context: the exact result, rounded
once. A square root is decided exactly from the integer root and its
remainder. An integer power is bracketed between powers truncated down and
up at a working width that doubles until the bracket decides the rounding;
at the bracket's bound the exact path decides. The transcendental functions
run on certified binary-radix midpoint-radius balls in `core/ball`
(stack-only Tier-1 `Ball128`/`Ball256` with Tang/Gal tables for `p ≤ 34`,
escalating automatically to Tier-2 Paterson–Stockmeyer, AGM and
binary-splitting Chudnovsky π with doubling working precision until the
ball proves the rounding), deciding exact results separately. Each claim,
with its argument, checker test and named oracle cases, is listed in the
[correct-rounding reference](reference/correct-rounding.md).

- **Why not an error bound.** A result that may be off by a unit in the
  last place makes the rounding mode meaningless, so no function takes
  that license.
- **Why not a maximum working precision.** It bounds neither the
  preparatory work nor the constants, reductions and retries. A separate
  quota, the evaluation budget, bounds the attempt honestly: the call
  succeeds or refuses within it.
- **Why exact forms refuse.** Without a finite precision there is no
  precision to round to, so `Decimal.Sqrt`, `Decimal.Pow` and the
  transcendental methods under `ExactContext` return the exact value or an
  error.

## API shape

- **Immutable values with value receivers.** Every arithmetic method
  returns a new value, and `Decimal` and `Context` values are safe to share
  between goroutines. The decoding methods (`Scan`, `Compose`,
  `UnmarshalText`, `UnmarshalJSON`, `UnmarshalJSONFrom`, `UnmarshalBinary`)
  replace their receiver only on success.
- **The signature tells you whether a call can round.** Operations fall
  into four families: selections that cannot grow or fail (`Neg`, `Max`,
  `Clamp`), exact-or-error operations on `Decimal` that return
  `(Decimal, error)` (`Add`, `Div`), instructed rounding on `Decimal`
  (`Quantize`, `Round`), and `Context` operations that return
  `(Decimal, Conditions, error)` (`ctx.Add`, `ctx.Div`, `ctx.Exp`, …). No
  bare form rounds silently: bare arithmetic is exact or returns an error,
  and the bare display and float conversions that must round (`Float64`,
  `Fixed`, `Scientific`) document the rounding, with `Float64` also
  returning `Conditions`.
- **Context-first configuration and budgets.** Precision, rounding mode,
  exponent guards, traps and `Budget` all travel together on a compact
  (24-byte) `Context`, keeping `Decimal` slim and avoiding combinatorial
  `…WithContext` / `…WithBudget` / `…WithOptions` explosions.
- **A usable zero value.** `var d decimal.Decimal` is 0, and
  `var ctx decimal.Context` is `ExactContext()`.
- **Why not a pointer carrier with a separate context (apd) or `math/big`
  style receivers.** Mutable receivers bring aliasing hazards back.
- **Streaming accumulation via `Accumulator`.** `Sum` and `Context.Sum`
  take slices so `ShapeOfSum` and `core/cost.EstimateSum` can check budgets
  before allocation. For streaming inputs (`iter.Seq[Decimal]`),
  `Accumulator` (`Add`, `AddMul`, `AddSeq`) keeps inline sums in a
  zero-allocation 256-bit register and enforces `Context.Budget`
  incrementally before growing slow-path buffers.

## Interoperation at the boundary

`Value` sends canonical text to `database/sql`; `Scan` accepts text,
integers, the exact value of a `float64` and exact `math/big` sources; JSON
is a bare number on output by default and a number or string on input,
never through a `float64`, with per-field `QuotedDecimal` /
`NullQuotedDecimal` and Go 1.27 `encoding/json/v2` `json:",string"` /
`StringifyNumbers` for JS/TS consumers; compact self-delimiting binary wire
encoding (`AppendBinary`/`MarshalBinary`/`UnmarshalBinary`) preserves
cohorts in 3–5 bytes for typical money values. Engine-specific rules
(division scale, assignment rounding) stay with the caller, composed from
`Context` and `Quantize`; there are no engine profiles. The
[interop guide](interop.md) has the driver matrix.

## Scope and compatibility

One module, `github.com/0xCarbon/decimal`, with the root `decimal` package
and six exported power-user `core/` packages (`core/arith`, `core/ball`,
`core/cost`, `core/fixed`, `core/limbs`, `core/text`; see the
[power-user `core/` guide](core-guide.md)), importing only the standard
library and building with `CGO_ENABLED=0` on every target. Money policy,
rational or symbolic computation, binary floating-point emulation, locale
services and GPU work are non-goals.

Version 1 is feature-complete: later releases fix bugs and improve
performance. Patch releases keep the observable contract (values,
cohorts, conditions, error identities, budget charges and the
serializations) except for security fixes, conformance bug fixes,
clarifications of the specification and previously unspecified behavior,
each with a failing test and a labeled entry in the
[changelog](../CHANGELOG.md). A fix that needs a new exported identifier
ships as a minor release, and a fix that would need an incompatible API
is declined and documented.

Teams porting from `shopspring/decimal`, `cockroachdb/apd/v3` or
`govalues/decimal` can use the side-by-side recipes in the
[migration guide](migration.md).

## How the claims are checked

Correctness comes from sources independent of the code under test: a
`math/big` rational differential (`tools/oracle`), the General Decimal
Arithmetic decTest corpus with a manifest that classifies every excluded
case (`make conformance`), property laws, fuzz targets with committed
seed corpora, and hand-derived vectors. Performance changes are measured
with interleaved A/B runs at public entry points, compared with
`tools/benchcmp`; CI timings are not used. See
[CONTRIBUTING.md](../CONTRIBUTING.md).
