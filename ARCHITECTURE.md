# Architecture

How the repository is laid out, what may import what, and how the library
is verified. The [design rationale](docs/rationale.md) explains why the
library is built this way; the [semantics reference](docs/reference/semantics.md)
states what it promises; the [power-user `core/` guide](docs/core-guide.md)
documents the six lower-level packages for driver, codec and analytics authors.

## 3-tier layout

One Go module, `github.com/0xCarbon/decimal`, pure Go 1.27.5+,
`CGO_ENABLED=0` for all non-race targets. The repository is organized as a
strict 3-tier acyclic DAG:

```text
root (github.com/0xCarbon/decimal)
  └── core/{arith, ball, cost, fixed, limbs, text}
        └── internal/{codec, simd, tables, tariff, testutil, unsafeutil}
```

The Makefile and CI build with `GOEXPERIMENT=simd` by default; the scalar
profile (`GOEXPERIMENT=`) and `-tags purego` (zero `unsafe`) build and
pass the same suite with bit-identical results.

### Root package (`github.com/0xCarbon/decimal`)

| Path | Role |
| --- | --- |
| `doc.go`, `doc_test.go`, `policy_test.go` | package overview, interface conformance assertions, documentation and policy tests |
| `decimal.go`, `decimal_layout_unsafe.go`, `decimal_layout_purego.go` | 32-byte `Decimal` (`PtrBytes == 8`): inline `uint128` below 2¹²⁸, single-alloc `noscan` base-10¹⁸ `*uint64` limbs beyond (with a zero-`unsafe` `purego` twin) |
| `errors.go`, `context.go`, `session.go`, `accumulator.go` | `Conditions`, `ErrorCode`, DoS-safe `*Error`; compact 24-byte `Context`; goroutine-local `Session` (sticky conditions, latched error, reusable scratch & `ball.Workspace`) and streaming `Accumulator` (`Add`, `AddMul`, `AddSeq`, `Context.Dot`) |
| `parse.go`, `scan.go`, `digits.go` | budgeted parser generic over `~string \| ~[]byte`; unified 128-bit single-pass inline parser backed by `core/text` and `internal/simd` |
| `text.go`, `display.go` | canonical `Text`/`String`/`AppendText`; `Fixed`, `Scientific`, `Engineering` and `Append*`; zero-alloc inline `fmt.Formatter` (`%v %+v %#v %s %f %e`) |
| `equality.go`, `selection.go`, `key.go` | `Compare`, `Equal`, `Reduce`, zero-division `Hasher`, comparable `Decimal.Key()`; `Neg`, `Abs`, `Sign`, `IsPositive`, `IsNegative`, `IsInteger`, `Min`, `Max`, `Clamp` |
| `arithmetic.go`, `inline.go`, `multiply.go`, `sum.go`, `context_arithmetic.go`, `context_arithmetic_stream.go`, `fma.go` | exact and context `Add`, `Sub`, `Mul`, `Sum`, `FMA`; 128-bit inline leaves, 256-bit intermediates, far-gap sticky shortcuts, Mulders' short-product and base-10¹⁸ `core/limbs` kernels |
| `quantize.go`, `rounding.go`, `division.go`, `integer_division.go` | `Quantize`, `Round`, `RoundToIntegral`, `RoundToPrecision`, `RoundToMultiple`; `Div`, `DivToExponent`, `Quo`, `Rem`, `RemNear` |
| `sqrt.go`, `pow.go`, `pow_decimal.go`, `pow_decimal_exact.go` | exact and rounded square root (Karatsuba `SqrtRem`), integer powers (directed enclosure + exact fallback) and `PowDecimal` |
| `elementary.go`, `exp.go`, `log.go`, `trigonometric.go`, `hyperbolic.go`, `evaluation_budget.go` | per-function certifying transcendental drivers backed by `core/ball` (replacing the retired `enclosure.go`) and call-local evaluation budgets |
| `cost.go`, `fixed.go` | `Budget`, `Shape`, `SumShape`, `Cost` re-exports (`ShapeOf`, `ShapeOfSum`); zero-alloc `ToFixed64`/`FromFixed64`/`ToFixed128`/`FromFixed128` bridges |
| `encoding.go`, `json.go`, `binary.go`, `sql.go` | `encoding.Text*`; `encoding/json` v1 and Go 1.27 `encoding/json/v2` (`MarshalerTo`/`UnmarshalerFrom`, `StringifyNumbers`), `QuotedDecimal`, `NullQuotedDecimal`, `AppendJSON`/`AppendJSONString`; compact self-delimiting `Binary*` wire format on `Decimal` & `NullDecimal`; `database/sql` (`Valuer`, `Scanner`, `NullDecimal`, `SQLDecimal`, `Compose`) |
| `integer.go`, `rational.go`, `coefficient.go`, `float64.go` | `int`/`uint`/`math/big` and two's-complement interchange; Dragonbox `FromFloat64`, Eisel–Lemire / `Float64Approx`, exact `Float64` and `CompareFloat64` |
| `api_test.go`, `example_test.go`, `fuzz_test.go`, `<source>_test.go` | public-API tests, runnable examples, fuzz targets, per-subsystem unit and differential tests |

### Exported `core/` packages

| Path | Role |
| --- | --- |
| `core/fixed` | pointer-free `noscan` `Dec64` (16B), `Dec128` (24B), `NullDec64` (24B) and `NullDec128` (32B) with inline arithmetic, SQL/JSON/text codecs and SIMD batch ops (`SumDec64`, `AddSliceDec64`, `SubSliceDec64`, `CmpSliceDec64`) |
| `core/arith` | `RoundingMode`, `HalfClass`, `ContextSpec`, `Uint128`, `Uint256`, Möller–Granlund power-of-ten reciprocal division and digit-count leaf helpers |
| `core/limbs` | native base-10¹⁸ `[]uint64` Comba/Karatsuba/Toom-3 multiply, symmetric squaring, Mulders' `MulTop`, reciprocal Knuth-D / Burnikel–Ziegler division, Karatsuba `SqrtRem`, divide-and-conquer binary radix conversions and base-10⁴ PostgreSQL `pgx` bridge |
| `core/ball` | binary-radix (`base 2^64`) midpoint-radius certified ball engine: stack-only Tier-1 (`Ball128` / `Ball256` with Tang/Gal tables) and Tier-2 (`Ball` + reusable `Workspace`, Paterson–Stockmeyer, AGM, binary-splitting Chudnovsky π) |
| `core/text` | generic zero-alloc `ScanDecimal`, streaming `ParsePrefix`, multi-ISA `DigitSpan`/`ZeroSpan` and wide-scale SWAR/SIMD formatters (`FormatPlain16`, `AppendPlain16`, `PutSixteenDigits`, `PutEighteenDigits`) |
| `core/cost` | 32 pre-allocation `Estimate*` functions, `BoundEvaluation`, `Budget`, `BudgetAxis`, `Shape`, `SumShape`, `Cost` and bare `ErrorCode` |

### Internal packages, benchmarks and tools

| Path | Role |
| --- | --- |
| `internal/simd` | allowlisted direct `simd/archsimd` multi-ISA vector kernels (`AVX-512` → `AVX2` → `AVX-128` on `amd64`, `NEON` on `arm64`) for scanning, parsing, formatting and batch/limb arithmetic, plus bit-identical SWAR/scalar twins; zero-`init()` branch-predicted dispatch via `archsimd.X86.*()` |
| `internal/unsafeutil` | allowlisted narrow `unsafe` helpers (`Slice`, `Sizeof`) with a zero-`unsafe` `//go:build purego` twin |
| `internal/tables` | generated uncompressed base-10¹⁸ `float64_table.go` (`tools/float64table`) and generous Tang/Gal & 4096-bit transcendental constant tables |
| `internal/tariff` | portable addressability, page-rounding and cost-tariff constants |
| `internal/codec` | RFC 8259 JSON whitespace/string helpers and shared formatting helpers |
| `internal/testutil` | stdlib-only shared test oracles and vector helpers |
| `benchmarks/`, `benchmarks/workloads/` | F1–F12 benchmark portfolio and shared oracle-verified datasets |
| `benchmarks/incumbents/` | separate module comparing F1–F12 against third-party Go decimal libraries |
| `testdata/fuzz/`, `testdata/dectest/`, `testdata/boundaries/` | committed fuzz seeds, decTest adoption manifest and rounding-boundary inventory |
| `tools/{benchcmp,checkdeps,checkstate,dectestconv,float64table,oracle}` | stdlib-only statistics, dependency/DAG auditor, state/panic auditor, decTest harness, table generator and `math/big` differential suite |

## Import and safety rules

- **Standard library only.** Every package in the main module (`root`,
  `core/...`, `internal/...`, `tools/...`, `benchmarks/...`) imports only
  the Go standard library; `go.mod` has no `require` directive. Third-party
  decimal libraries appear only in the isolated `benchmarks/incumbents`
  module.
- **Strict 3-tier acyclic DAG.** `root` may import `core/*` and
  `internal/*`; `core/*` may import other `core/*` (without cycles) and
  `internal/*`, never `root`; `internal/*` may import only other
  `internal/*` (without cycles), never `root` or `core/*`. `make checkdeps`
  verifies the DAG across all targets (`linux/amd64`, `linux/arm64`,
  `linux/386`, `js/wasm`) and all three build profiles (`simd`, scalar,
  `purego`).
- **Narrow allowlists, zero assembly.** Repository code contains no
  assembly or object files (`.s`, `.S`, `.sx`, `.syso`). `unsafe` is
  prohibited outside `internal/unsafeutil` and completely absent under
  `-tags purego`. `simd/archsimd` is prohibited outside `internal/simd`,
  and the portable `simd` package is prohibited everywhere.
- **No mutable package state, no `init()`, no surprise panics.**
  `make checkstate` audits `./...` to guarantee zero package-level writes,
  zero `init()` functions, and panics restricted exclusively to `Must*`
  constructors (`MustParse`, `MustNewContext`).

## Verification

- **Independent oracles.** Results are checked against `math/big`,
  `strconv`, `encoding/json` or hand-derived vectors, never against the
  code under test. `make oracle` (`tools/oracle`) runs a seeded rational
  differential of every rounding operation in every mode, plus property
  laws with negative controls.
- **Fast paths never own semantics.** An optimized or SIMD path returns
  only when its result is provably what the general scalar path returns,
  and otherwise defers to it. Per-ISA differential tests pin `AVX-512`,
  `AVX2`, `AVX-128` and `NEON` to the scalar twin, and budgeted fast paths
  never alter a result or refusal.
- **Conformance corpus.** `make conformance` downloads the General Decimal
  Arithmetic decTest suites, verifies SHA-256 checksums, classifies every
  case through `testdata/dectest/manifest.json` and executes every adopted
  case.
- **Fuzzing.** Committed fuzz corpora run on every `go test`;
  `make fuzz-smoke` runs parallel fuzzing across all targets, and crashers
  are promoted to committed seeds with named regression tests.
- **Correct-rounding claims.** Every claim in documentation cites
  [docs/reference/correct-rounding.md](docs/reference/correct-rounding.md),
  whose rows name the checker test and oracle cases;
  `TestCorrectRoundingClaimsCiteReference` keeps claims and table in sync.
- **Build profiles and platforms.** CI runs `GOEXPERIMENT=simd`, scalar
  (`GOEXPERIMENT=`), `-tags purego` and `-race` across `linux/amd64`,
  `linux/arm64`, `darwin/arm64`, `windows/amd64`, `linux/386` and `js/wasm`.
  `testdata/portable-results.sha256` pins a digest that must be
  bit-identical everywhere.
- **Benchmarks.** Every F1–F12 row checks results against an oracle before
  timing. Performance changes are evaluated with interleaved A/B or
  layout-randomized runs (`make bench-ab`, `make bench-layouts`,
  `make bench-simd-tiers`, `make bench-incumbents`) compared via
  `tools/benchcmp`.

## Resources and concurrency

Allocation, copying and growth follow the representation directly:

- Inline `Decimal` values (coefficients below 2¹²⁸, up to 38 full digits)
  allocate nothing.
- Larger `Decimal` coefficients allocate a single `noscan` `[]uint64`
  backing array of base-10¹⁸ limbs under the default layout (zero GC
  pointer scanning inside the limb array; `PtrBytes(Decimal) == 8`).
- `core/fixed.Dec64` (16B) and `core/fixed.Dec128` (24B) contain zero
  pointers (`noscan`) for zero-scan multi-million-element slices.
- Every operation whose work depends on input size honors a `Budget` on
  `Context` and refuses before allocating.
- `Decimal` and `Context` are immutable and safe for concurrent sharing;
  `Session`, `Accumulator` and `ball.Workspace` are explicitly mutable,
  goroutine-local helpers.
