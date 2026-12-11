# Changelog

All notable changes to this project are documented here. The format is
based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the
project follows [Semantic Versioning](https://semver.org/).

## [Unreleased]

## [1.0.0] - 2026-12-11

Initial public release. Pure Go 1.27.5+, `CGO_ENABLED=0`, zero assembly, and
zero external dependencies.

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

[Unreleased]: https://github.com/0xCarbon/decimal/compare/v1.0.0...HEAD
[1.0.0]: https://github.com/0xCarbon/decimal/releases/tag/v1.0.0
