# Changelog

All notable changes to this project are documented here. The format is
based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the
project follows [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [1.1.1] - 2026-12-11

Documentation-only patch release; no Go code, API, or behavior changes from
[v1.1.0](https://github.com/0xCarbon/decimal/releases/tag/v1.1.0).

### Fixed

- Documented `v1.1.0` and restored prior `v1.0.0`–`v1.0.2` history in
  `CHANGELOG.md` so the release workflow extracts release notes cleanly.

## [1.1.0] - 2026-12-11

Major architecture and performance release. Pure Go 1.27.5+, `CGO_ENABLED=0`,
zero assembly, and zero external dependencies.

### Added

- **Value representation (`Decimal`)**: immutable, finite decimal values with
  an arbitrary-size coefficient and an `int32` base-ten exponent (no NaN,
  infinity, or negative zero). Values below 2¹²⁸ are stored inline (32-byte
  value, zero allocations); larger coefficients use a single `noscan` slice of
  immutable base-10¹⁸ `uint64` limbs (`PtrBytes == 8` on 64-bit targets, with a
  zero-`unsafe` `-tags purego` layout). Values retain their cohort (scale);
  `Equal`, `Compare`, `Hasher`, and comparable `Decimal.Key()` (for native
  `map[decimal.Key]T` lookups) compare numerically, and `Reduce` normalizes
  explicitly.
- **Exact and context arithmetic**:
  - Exact methods on `Decimal`: `Add`, `Sub`, `Mul`, `Div` (exact terminating
    quotient or refused with remedy), `Quo`, `Rem`, `RemNear`, `Sqrt`, `Pow`,
    `Neg`, `Abs`, `Sign`, `IsPositive`, `IsNegative`, `IsInteger`, `Min`,
    `Max`, `Clamp`, `Reduce`, `Quantize`, and `Round`.
  - Compact (24-byte), immutable `Context` (`ExactContext`, `BudgetContext`,
    `Decimal32`, `Decimal64`, `Decimal128`, `NewContext`, `MustNewContext`)
    with precision, seven rounding modes (`TiesToEven`, `TiesAwayFromZero`,
    `TiesTowardZero`, `TowardZero`, `AwayFromZero`, `TowardPositiveInfinity`,
    `TowardNegativeInfinity`) plus `Exact`, exponent guards, traps, and a
    unified resource `Budget`. Every rounding operation rounds once and returns
    `Conditions` including rounding direction (`Increased`/`Decreased`).
  - Instructed rounding and fused operations: `Quantize`, `Round`,
    `Context.RoundToPrecision`, `Context.RoundToIntegral`,
    `Context.RoundToMultiple`, `Context.DivToExponent`, `ParseToExponent`,
    `Context.FromRat`, `Context.FromRatToExponent`, `Context.FMA`,
    `Context.Sum`, and `Context.Dot`.
  - Goroutine-local `Session` (`Context.NewSession`, sticky conditions, latched
    error, reusable scratch and ball workspace) and streaming `Accumulator`
    (`NewAccumulator`, `Context.NewAccumulator`, `Add`, `AddMul`, `AddSeq`)
    with zero inline allocations and at most one rounding on `Result`.
- **Correctly rounded algebraic and transcendental functions**
  ([docs/reference/correct-rounding.md](docs/reference/correct-rounding.md)):
  `Sqrt`, `Pow`, `Exp`, `Ln`, `Log10`, `PowDecimal`, `Sin`, `Cos`, `Tan`,
  `Asin`, `Acos`, `Atan`, `Atan2`, `Sinh`, `Cosh`, `Tanh`, `Asinh`, `Acosh`,
  and `Atanh` backed by certified binary-radix midpoint-radius balls
  (`core/ball`) with stack-only zero-allocation Tier-1 evaluation for `p ≤ 34`
  and subquadratic Tier-2 AGM / Paterson–Stockmeyer / binary-splitting
  Chudnovsky π evaluation for arbitrary precision.
- **Resource budgets and errors**:
  - `Budget` caps `MaxInputBytes`, `MaxInputDigits`, `MaxDigits`,
    `MaxOutputBytes`, `MaxAllocBytes`, and `MaxWork` before allocating; a
    budget never alters a result.
  - Pre-allocation cost estimators (`core/cost`: 32 `Estimate*` functions,
    `ShapeOf`, `ShapeOfSum`, `Cost.Budget`, and `BoundEvaluation`).
  - Single error type `*Error` with `ErrorCode` causes for `errors.Is`,
    condition, remedy, budget axis/limit, and DoS-safe input snippets capped at
    64 bytes. Only `MustParse` and `MustNewContext` panic.
- **Text, JSON, binary, SQL, and numeric codecs**:
  - Generic in-place parser over `~string | ~[]byte` (`Parse`, `ParseContext`,
    `ParseToExponent`), canonical round-tripping `Text`/`String`/`AppendText`,
    `Fixed`/`Scientific`/`Engineering` (and `Append*` forms), and zero-alloc
    inline `fmt.Formatter` (`%v %+v %#v %s %f %e`).
  - `encoding.TextMarshaler`/`TextUnmarshaler`/`TextAppender` and compact
    self-delimiting linear-time `encoding.BinaryMarshaler`/`BinaryUnmarshaler`/
    `BinaryAppender` on `Decimal` and `NullDecimal` (with budgeted
    `Context.UnmarshalBinary` / `Context.UnmarshalBinaryNull`).
  - `encoding/json` v1 (`MarshalJSON`, `UnmarshalJSON`, `QuotedDecimal`,
    `NullQuotedDecimal`, `AppendJSON`, `AppendJSONString`, budgeted
    `Context.ParseJSON`) and native Go 1.27 `encoding/json/v2`
    (`MarshalJSONTo`/`UnmarshalJSONFrom` honoring `json:",string"` and
    `json.StringifyNumbers`, zero allocs inline).
  - `database/sql` (`driver.Valuer`, `sql.Scanner`, `Context.Scan`,
    `NullDecimal`, `NullOf`, inline `SQLDecimal` decompose/compose).
  - Exact integer (`FromInt`, `FromUint`, `FromInt64`, `FromUint64`, `Int64`,
    `Uint64`, `FromBigInt`, `BigInt`), rational (`FromRat`, `Rat`), 128-bit and
    two's-complement Parquet/Arrow coefficient interchange (`NewInt128`,
    `CoefficientInt128`, `NewTwosComplement`, `AppendTwosComplement`),
    Dragonbox `FromFloat64`, `FromFloat64Exact`, `Float64`, `Float64Approx`,
    and `CompareFloat64`.
- **3-tier architecture and power-user `core/` packages**: strict acyclic DAG
  (`root -> core/* -> internal/*`) exposing six reusable packages:
  - `core/fixed`: pointer-free `noscan` `Dec64` (16B), `Dec128` (24B),
    `NullDec64`, and `NullDec128` with inline arithmetic, SQL/JSON/text codecs,
    SIMD batch operations, and zero-alloc root bridges (`ToFixed64`,
    `FromFixed64`, `ToFixed128`, `FromFixed128`).
  - `core/arith`: `RoundingMode`, `HalfClass`, `ContextSpec`, `Uint128`,
    `Uint256`, and Möller–Granlund power-of-ten reciprocal division.
  - `core/limbs`: base-10¹⁸ `[]uint64` Comba/Karatsuba/Toom-3 multiply,
    symmetric squaring, Mulders' `MulTop`, reciprocal Knuth-D / Burnikel–Ziegler
    division, Karatsuba `SqrtRem`, Barrett/Toom-32 Schönhage radix conversions,
    and base-10⁴ PostgreSQL `pgx` bridge.
  - `core/ball`: binary-radix certified midpoint-radius ball arithmetic and
    reusable `Workspace`.
  - `core/text`: generic `ScanDecimal`, streaming `ParsePrefix`, multi-ISA
    digit/zero scanning, and wide-scale SWAR/SIMD formatters.
  - `core/cost`: pre-allocation estimators, `Budget`, `Shape`, `Cost`, and
    `BoundEvaluation`.
- **Multi-ISA SIMD dispatch and portable verification**:
  - Single-binary `simd/archsimd` runtime dispatch under `GOEXPERIMENT=simd`
    (`AVX-512` → `AVX2` → `AVX-128` on `amd64`, baseline `NEON` on `arm64`)
    for scanning, parsing, formatting, and same-/mixed-scale batch `Sum`, with
    bit-identical SWAR/scalar (`GOEXPERIMENT=`) and zero-`unsafe`
    (`-tags purego`) twins.
  - Verified bit-for-bit across all three build profiles via
    `TestPortableResultDigest` (56,195 operations, SHA-256
    `1d01804d5f62564fa15c61bfecdbbd06fd03f8d7abb677108a84767f22cbaaa6`) in live
    runs on AMD EPYC 9354 Genoa (`linux/amd64`, AVX-512 & AVX2), NVIDIA GB10
    (`linux/arm64`, NEON), `linux/386`, and `js/wasm`, plus cross-target
    verification for `darwin/arm64` and `windows/amd64`, General Decimal
    Arithmetic `decTest` conformance, a 20-target fuzz suite, and quiet
    10-round F1–F12 incumbent and SIMD-tier benchmarks.

## [1.0.2] - 2026-12-07

Performance release; no changes to the exported API, semantics, cohorts,
conditions, error identities, budget charges or serializations.

### Changed

- Display, canonical text, and JSON: fused one-word `TiesToEven` rounding and
  packed 64-bit digit formatting (`alignPackedInt`, `alignPackedFrac7`,
  `alignPackedFrac8`) in `Fixed`, `Text`, `String`, `MarshalText`,
  `MarshalJSON`, `AppendText`, and `AppendFixed`; inline 1- and 2-digit
  exponents and packed 8-digit mantissas in `Scientific` and `Engineering`;
  direct inline `UnmarshalJSON` dispatch; smaller hot stack frames via
  out-of-line slow fallbacks.
- Arithmetic, equality, SQL, and conversions: specialized 1- and 2-digit
  inline `Quantize` rounding with direct zero return, single-division
  `inlineDivWord` when `x.hi < y` and fused negative-shift `inlineDivTrunc`,
  reciprocal `divPow10Wide` in `splitWide`, `inlineReduceWide`, and
  `inlineStripWide`, inlineable odd-value `Reduce` and `reduceEven`,
  smaller `Hasher.Hash` and `Compare` frames, unbudgeted inline `Scan`
  fast paths (`string`, `[]byte`, `SQLDecimal`, `int64`), direct
  `NullDecimal.Value` text call, out-of-line slow encoders for magnitude
  and two's complement, direct `Float64()` small-decimal path, one-word
  `sqrtWords`, and `PowWithContext` truncation/squaring improvements.
- Refreshed incumbent benchmark table in `README.md`, tightened in-code and
  repository documentation, and clarified internal and test symbol names.

## [1.0.1] - 2026-12-07

Performance release; no changes to the exported API, semantics, cohorts,
conditions, error identities, budget charges or serializations.

### Changed

- Inline and reciprocal arithmetic: precomputed power-of-ten reciprocals
  (`divPow10Word`, single-step `divPow10Wide`, `wide256.divPow10`),
  odd-factor modular-inverse `Reduce`, loop-free inline scaling, inlined
  digit-width/comparison/cursor helpers, and exponent-0 fast paths in
  `Int64` and `Uint64`.
- Rounding, division and square root: direct slow-to-inline rounding in
  `RoundToPrecision` / `RoundToPrecisionWithContext`, power-of-two exact
  division fast path, single-squaring inline `Sqrt` remainder, and
  single-pass wide context rounding.
- Parsing, SIMD scanning, JSON, SQL, `Sum` and `FMAWithContext`: balanced
  SIMD digit-span reduction tree with hoisted lane storage and vector
  tails, direct inline rounding in `ParseWithContext`, fused single-pass
  bare JSON number decoding, branchless single-pass 256-bit `Sum`, and
  fused exact `FMAWithContext`.
- Multi-limb arithmetic, `float64` and binary interchange: stack-only
  base-10^18 Comba and recursive Karatsuba multiplication (zero heap
  scratch), constant-division limb shifting across arithmetic, division,
  quantize, power and context streams, register-only `float64` enclosure
  bounds, tabulated `expandDyadicPoint` across `float64` ingress and
  estimators, direct `FromFloat64` parsing, and tiered base-10^18 paired
  binary/`big.Int` conversion.
- Refreshed incumbent benchmark measurements against `shopspring/decimal`
  v1.6.0.

## [1.0.0] - 2026-11-10

Initial public release.

### Added

- `Decimal`: immutable, finite decimal values with an arbitrary-size
  coefficient and an int32 exponent, stored inline below 2^128. Values keep
  their scale (cohort); `Equal`, `Compare` and `Hasher` compare numerically.
- Exact arithmetic: `Add`, `Sub`, `Mul`, `Sum`, `Div` (exact or refused),
  `Quo`, `Rem`, `RemNear`, `Neg`, `Abs`, `Min`, `Max`, `Reduce`.
- Contexts with precision, seven rounding modes plus `Exact`, exponent
  guards, traps and a resource budget; `Decimal32Context`,
  `Decimal64Context` and `Decimal128Context`. Every rounding operation has
  a `…WithContext` form that rounds once and returns `Conditions`
  including the rounding direction.
- Instructed rounding: `Quantize`, `RoundToPrecision`, `RoundToIntegral`,
  `RoundToMultiple`, `DivToExponent`, `ParseToExponent`,
  `FromRatToExponent`, `FromFloat64ToExponent`; `FMAWithContext`.
- Correctly rounded `Sqrt`, `Pow`, `Exp`, `Ln`, `Log10`, `PowDecimal` and
  the trigonometric and hyperbolic functions, by certified enclosures.
- Resource budgets (`Budget`) for every input-size-dependent operation,
  checked before allocating, with `Shape`, `Cost` and `Estimate…`
  functions and `BoundEvaluation`.
- Text: one parse grammar for `string` and `[]byte`, canonical text that
  round-trips, `Fixed`, `Scientific`, `Engineering` and `fmt` verbs.
- Interoperation: `encoding.TextMarshaler`/`TextUnmarshaler`/
  `TextAppender`, JSON, `database/sql` (`Value`, `Scan`, `NullDecimal`,
  `SQLDecimal`), `int64`/`uint64`, `big.Int`, `big.Rat`, 128-bit and
  two's-complement coefficients, and exact `float64` conversion and
  comparison.
- One error type, `*Error`, with `ErrorCode` causes for `errors.Is`.

[Unreleased]: https://github.com/0xCarbon/decimal/compare/v1.1.1...HEAD
[1.1.1]: https://github.com/0xCarbon/decimal/compare/v1.1.0...v1.1.1
[1.1.0]: https://github.com/0xCarbon/decimal/compare/3b33fb00...v1.1.0
[1.0.2]: https://github.com/0xCarbon/decimal/compare/13d93846...3b33fb00
[1.0.1]: https://github.com/0xCarbon/decimal/compare/23340b08...13d93846
[1.0.0]: https://github.com/0xCarbon/decimal/commit/23340b08
