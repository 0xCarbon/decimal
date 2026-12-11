# Power-user `core/` guide

The root package `github.com/0xCarbon/decimal` covers everyday decimal
arithmetic, contexts, budgets, formatting and interoperation. Beneath it,
six exported `core/` packages expose the low-level building blocks used by
the root package itself, intended for database driver authors, binary/wire
codec authors, columnar analytics engines and custom numerical pipelines.

Every `core/` package shares the module's core guarantees:

- **Strict 3-tier acyclic DAG.** `root -> core/* -> internal/*`. Packages
  in `core/` depend only on the Go standard library, lower `core/` packages
  and `internal/*`; none of them imports the root `decimal` package.
  `make checkdeps` enforces the DAG on every build configuration.
- **Zero third-party dependencies.** The entire library module is
  standard-library-only and builds with `CGO_ENABLED=0`.
- **Zero mutable package state and zero `init()` functions.** Checked across
  `./...` by `make checkstate`. Every value type is immutable or explicitly
  caller-owned (`ball.Workspace`), so concurrent callers never contend on
  package globals.
- **Bit-identical across build profiles.** Default `GOEXPERIMENT=simd`
  (multi-ISA `simd/archsimd` in `internal/simd`), scalar (`GOEXPERIMENT=`),
  and `-tags purego` (zero `unsafe`) produce identical results.

Every Go code block on this page is the body of a runnable example in
[example_test.go](../example_test.go) whose output `go test` checks.

## Package overview

| Package | Primary types and entry points | Typical user |
| --- | --- | --- |
| `core/fixed` | `Dec64`, `Dec128`, `NullDec64`, `NullDec128`, `SumDec64`, `AddSliceDec64`, `SubSliceDec64`, `CmpSliceDec64` | GC-sensitive columnar storage, order books, SQL drivers |
| `core/arith` | `RoundingMode`, `HalfClass`, `ContextSpec`, `Uint128`, `Uint256`, `DivPow10Word`, `DivPow10Uint128`, `DivMod2By1` | Custom rounding kernels, fixed-width arithmetic, zero-alloc decoders |
| `core/limbs` | Base-10¹⁸ `[]uint64` `Add`/`Sub`/`Mul`/`Sqr`/`DivMod`/`SqrtRem`, `MulTop`, `FromBase10000`/`AppendBase10000`, `FromWords64`/`ToWords64` | Arbitrary-precision engines, `pgx/v5` NUMERIC codecs, radix bridges |
| `core/ball` | `Ball128`, `Ball256`, `Ball`, `Workspace`, `Exp`/`Ln`/`Sin`/`Cos`/`Atan`/`AGM`, `BallRoundDecimal` | Certified interval/ball arithmetic and transcendental evaluators |
| `core/text` | `ScanDecimal`, `ParsePrefix`, `DigitSpan`, `ZeroSpan`, `FormatPlain16`, `AppendPlain16`, `PutEighteenDigits` | Streaming CSV/FIX/JSON parsers and zero-alloc wire formatters |
| `core/cost` | 32 `Estimate*` functions, `BoundEvaluation`, `Budget`, `BudgetAxis`, `Shape`, `SumShape`, `Cost`, `ErrorCode` | Admission control, query planners, untrusted-input metering |

## `core/fixed`: pointer-free columnar decimals

`core/fixed` provides `noscan` (zero-pointer) fixed-width decimals so
multi-million-element slices incur zero Go GC pointer scanning:

- **`Dec64`** (16 bytes, `noscan`): unsigned 64-bit magnitude (up to 19
  full decimal digits, `2^64 - 1`) and a signed `int32` exponent.
- **`Dec128`** (24 bytes, `noscan`): unsigned `arith.Uint128` magnitude
  (up to 38 full decimal digits, `2^128 - 1`) and a signed `int32` exponent.
- **`NullDec64`** (24 bytes, `noscan`) and **`NullDec128`** (32 bytes,
  `noscan`): pointer-free nullable carriers implementing `sql.Scanner`,
  `driver.Valuer`, `encoding.TextMarshaler`, `encoding.TextAppender`,
  `encoding.TextUnmarshaler`, `json.Marshaler` and `json.Unmarshaler`.

Batch helpers (`SumDec64`, `SumDec128`, `AddSliceDec64`, `SubSliceDec64`,
`CmpSliceDec64`) execute with zero heap allocations and accelerate
same-scale runs through `internal/simd` (`AVX-512`, `AVX2`, `AVX-128` on
`amd64`, `NEON` on `arm64`, and scalar fallback elsewhere). The root
package bridges back and forth with zero allocations via `decimal.ToFixed64`,
`decimal.FromFixed64`, `decimal.ToFixed128` and `decimal.FromFixed128`:

<!-- example: ExampleToFixed64 -->
```go
colA := []fixed.Dec64{fixed.New64(1050, -2), fixed.New64(2500, -2), fixed.New64(450, -2), fixed.New64(1000, -2)}
colB := []fixed.Dec64{fixed.New64(50, -2), fixed.New64(100, -2), fixed.New64(50, -2), fixed.New64(200, -2)}
sum, err := fixed.SumDec64(colA)
if err != nil {
	panic(err)
}
out := make([]fixed.Dec64, len(colA))
if err := fixed.AddSliceDec64(out, colA, colB); err != nil {
	panic(err)
}
asDec := decimal.FromFixed64(sum)
back, ok := decimal.ToFixed64(asDec)
fmt.Println(sum, out[0], asDec, back, ok)
// Output: 50.00 11.00 50.00 50.00 true
```

## `core/arith`: rounding, context specs and fixed-width words

`core/arith` holds the pure numerical types shared across all tiers without
pulling in the root package:

- **Rounding decisions:** `RoundingMode` (aliased as `decimal.RoundingMode`),
  `HalfClass` (`HalfExact`, `HalfBelow`, `HalfEqual`, `HalfAbove`),
  `HalfClassFromGuardSticky`, `HalfClassFromRemainder`,
  `RoundingMode.RoundIncrement`, and `RoundUpGuardSticky`.
- **Context specifications:** `ContextSpec` carries `Precision`, `Rounding`,
  `Emin`, `Emax` and `Guarded` (returned by `ctx.Spec()` in the root
  package) so lower packages such as `core/cost` can inspect context rules.
- **Register-friendly integers and division:** `Uint128`, `Uint256`,
  `Mul64x64`, `Mul128`, `Sqr128`, power-of-ten tables (`Pow10Word`,
  `Pow10Uint128`, `Pow10Uint256`), branch-minimal Möller–Granlund
  reciprocal division (`DivPow10Word`, `DivPow10Uint128`, `DivMod2By1`),
  and digit-count / trailing-zero helpers (`Digits10Word`,
  `TrailingZeros10Word`, `StripTrailingZeros10Word`).

Hot leaf helpers are kept within Go's cross-package inlining budget.

<!-- example: Example_coreArith -->
```go
q, r := arith.DivPow10Word(12250, 2)
half := arith.HalfClassFromRemainder(r, 50, false)
odd := q&1 != 0
evenUp := arith.TiesToEven.RoundIncrement(false, odd, half)
awayUp := arith.TiesAwayFromZero.RoundIncrement(false, odd, half)
fmt.Println(q, r, evenUp, awayUp)
// Output: 122 50 false true
```

## `core/limbs`: base-10¹⁸ limb kernels and `pgx` bridge

`core/limbs` operates directly on caller-supplied little-endian slices of
native base-10¹⁸ `uint64` limbs (each in `[0, 10^18)`):

- **Multiplication and squaring:** cross-architecture Comba, Karatsuba,
  and Toom-3 (`Mul`, `MulWithScratch`, `MulScratch`, `Karatsuba`, `Comba`),
  symmetric squaring (`Sqr`, `FillSquare`, `SqrScratch`), and Mulders'
  short-product (`MulTop`, `MulHigh`, `MulTopScratch`).
- **Division and square root:** Möller–Granlund 2-by-1 reciprocal Knuth
  Algorithm D and recursive Burnikel–Ziegler (`DivMod`, `DivModWithScratch`,
  `DivModScratch`, `DoubleCompare`), plus Zimmermann Karatsuba `SqrtRem`
  and `Sqrt`.
- **Radix and driver bridges:** divide-and-conquer binary ↔ base-10¹⁸
  conversions (`FromWords64`, `ToWords64`, `FromBigEndianBytes`,
  `AppendBigEndianBytes`, `AppendLittleEndianBytes`), plus linear-time
  PostgreSQL `NUMERIC` base-10⁴ conversions (`FromBase10000`,
  `AppendBase10000`, `Base10000LimbCount`) for `pgx/v5` and custom wire
  drivers.

<!-- example: Example_coreLimbs -->
```go
a := []uint64{123_456_789_000_000_000, 1} // 1_123_456_789_000_000_000
var pgDigits []uint16
pgDigits = limbs.AppendBase10000(pgDigits, a)
back, ok := limbs.FromBase10000(make([]uint64, len(a)+1), pgDigits)
fmt.Println(ok, len(pgDigits), back)
// Output: true 5 [123456789000000000 1]
```

## `core/ball`: certified binary-radix balls and workspaces

`core/ball` is the certified midpoint-radius engine backing the root
package's transcendental functions. Every ball represents a proven real
interval `[mid - rad, mid + rad]` in binary radix (`base 2^64`), with
explicit outward error propagation:

- **Tier-1 stack-only balls (`Ball128` for `p <= 16`, `Ball256` for
  `p <= 34`):** fixed-width midpoint, binary exponent and certified ULP
  radius backed by Tang/Gal lookup tables in `internal/tables` and inline
  decimal bridges (`FromDecimalInline128`, `FromDecimalInline256`,
  `RoundToDecimalInline`). When an interval straddles a rounding boundary
  (Table Maker's Dilemma), `RoundToDecimalInline` returns `decided = false`
  so callers escalate cleanly to Tier-2.
- **Tier-2 arbitrary-precision `Ball` and reusable `Workspace`:**
  base-2⁶⁴ midpoint-radius arithmetic with Karatsuba multiply/square,
  Newton reciprocal and inverse square root, precomputed 4096-bit constants
  plus binary-splitting Chudnovsky π and Brent AGM `ln(2)`/`ln(10)` cached
  per goroutine-local `Workspace`, Paterson–Stockmeyer series evaluation,
  AGM logarithm, Payne–Hanek range reduction, and phase-boundary fuel hooks
  (`Workspace.MaxSteps`, `Workspace.ChargeFunc`). `decimal.Session` embeds
  a `ball.Workspace` so repeated transcendental calls reuse scratch memory
  and cached constants.

<!-- example: Example_coreBall -->
```go
one := ball.FromDecimalInline128(1, 0, 0, false)
e := one.Exp()
lo, _, exp10, neg, inexact, _, decided := e.RoundToDecimalInline(16, arith.TiesToEven)
fmt.Println(decided, neg, inexact, lo, exp10)
// Output: true false true 2718281828459045 -15
```

## `core/text`: lexical scanning and wide-scale formatting

`core/text` exposes the zero-allocation lexical scanner and SWAR/SIMD digit
primitives generic over `Literal` (`~string | ~[]byte`):

- **Scanning:** `ScanDecimal` validates a complete literal into a
  zero-copy `ScannedParts[T]` view (`Integral`, `Fraction`, saturated
  `Exponent`, `Negative`) and `ScanStatus` (`ScanOK`, `ScanSyntax`,
  `ScanRange`). `ParsePrefix` consumes the longest valid leading decimal
  prefix from a stream and returns bytes consumed—built for CSV, FIX, and
  structured log parsers. `DigitSpan`, `ZeroSpan` and `ValidDigits` dispatch
  to multi-ISA SIMD (`AVX-512` / `AVX2` / `AVX-128` / `NEON`) when built
  with `GOEXPERIMENT=simd`, and 5-op SWAR otherwise.
- **Formatting:** `FormatPlain16`, `PutPlain16`, `AppendPlain16`, and
  `AppendPlain16Budget` format scaled 64-bit values (`w < 10^16`, common
  fractional scales) directly into stack or caller buffers using SIMD/SWAR
  digit packing (`PutEightDigits`, `PutSixteenDigits`, `PutEighteenDigits`,
  `AppendWord`, `AppendUint128`).

<!-- example: Example_coreText -->
```go
parts, status := text.ScanDecimal("-123.45e+2")
var buf [24]byte
n := text.FormatPlain16(&buf, 12345, 2, true)
fmt.Println(status == text.ScanOK, parts.Negative, parts.Integral, parts.Fraction, parts.Exponent, string(buf[:n]))
// Output: true true 123 45 0 -123.45
```

## `core/cost`: pre-allocation metering and evaluation bounds

`core/cost` separates resource admission control from execution so servers,
query planners and HTTP/RPC gateways can bound latency and heap allocation
before allocating a single byte:

- **32 `Estimate*` functions:** `EstimateAdd`, `EstimateSub`, `EstimateMul`,
  `EstimateDiv`, `EstimateDivToExponent`, `EstimateQuo`, `EstimateRem`,
  `EstimateRemNear`, `EstimateFMA`, `EstimateSum`, `EstimateSqrt`,
  `EstimatePow`, `EstimateQuantize`, `EstimateRoundToIntegral`,
  `EstimateRoundToPrecision`, `EstimateRoundToMultiple`, `EstimateParse`,
  `EstimateParseToExponent`, `EstimateParseJSON`, `EstimateScan`,
  `EstimateFixed`, `EstimateScientific`, `EstimateEngineering`,
  `EstimateFromBigInt`, `EstimateBigInt`, `EstimateFromRat`,
  `EstimateFromRatToExponent`, `EstimateRat`, `EstimateFromFloat64`,
  `EstimateFromFloat64ToExponent`, `EstimateCompose`, and
  `EstimateNewTwosComplement`.
- **Shapes and budgets:** each estimator takes `Shape` (from
  `decimal.ShapeOf`), `SumShape` (from `decimal.ShapeOfSum`) or byte/bit
  lengths plus `arith.ContextSpec` (from `ctx.Spec()`) and returns a `Cost`
  or a bare `ErrorCode` with zero allocations. Calling `c.Budget()` builds a
  `Budget` guaranteed to admit the estimated call.
- **Adaptive evaluation bounds:** `BoundEvaluation(budget)` converts a
  finite positive `Budget.MaxWork` quota for transcendental operations into
  an `EvaluationBound` giving the cumulative `HeapBytes` upper bound of one
  attempt.

<!-- example: Example_coreCost -->
```go
x, y := decimal.MustParse("12345.67"), decimal.MustParse("89.0123")
ctx := decimal.Decimal128()
c, err := cost.EstimateMul(decimal.ShapeOf(x), decimal.ShapeOf(y), ctx.Spec())
if err != nil {
	panic(err)
}
prod, _, err := ctx.WithBudget(c.Budget()).Mul(x, y)
if err != nil {
	panic(err)
}
bound, err := cost.BoundEvaluation(decimal.Budget{MaxWork: 100_000})
if err != nil {
	panic(err)
}
fmt.Println(prod, c.Digits, bound.HeapBytes > 0)
// Output: 1098916.481741 13 true
```

## Further reading

- [Architecture](../ARCHITECTURE.md) for the full 3-tier layout, `internal/`
  allowlists and verification pipeline.
- [API guide](api-guide.md) and [cookbook](cookbook.md) for root package
  recipes.
- [Semantics reference](reference/semantics.md) for exact cohort, error and
  budget contracts.
