# Changelog

All notable changes to this project are documented here. The format is
based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and the
project follows [Semantic Versioning](https://semver.org/).

## [Unreleased]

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

[Unreleased]: https://github.com/0xCarbon/decimal/compare/v1.0.2...HEAD
[1.0.2]: https://github.com/0xCarbon/decimal/compare/v1.0.1...v1.0.2
[1.0.1]: https://github.com/0xCarbon/decimal/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/0xCarbon/decimal/releases/tag/v1.0.0
