# Decimal

[![CI](https://github.com/0xCarbon/decimal/actions/workflows/ci.yml/badge.svg)](https://github.com/0xCarbon/decimal/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/0xCarbon/decimal.svg)](https://pkg.go.dev/github.com/0xCarbon/decimal)

Exact, arbitrary-precision decimal arithmetic for Go, in pure Go with no
dependencies outside the standard library.

Go has no decimal type. Binary floating point cannot represent `0.1`, and
the systems Go programs talk to (SQL `DECIMAL` columns, JSON, financial
protocols) are decimal. `decimal` provides immutable, finite decimal values
whose semantics follow the General Decimal Arithmetic model and IEEE 754
decimal rounding:

- **Exact by default.** `Add`, `Sub` and `Mul` never round; `Div` returns a
  terminating quotient exactly and otherwise refuses. Rounding happens
  only where the code asks for it, once, under a named mode, and every
  rounding reports what it did.
- **No panics on input.** Every failure is a returned `*Error`; only
  `Must*` constructors (`MustParse`, `MustNewContext`) panic.
- **Resource-bounded.** Coefficients are unbounded, so every operation
  whose work depends on input size obeys a `Budget` attached to a `Context`
  and refuses before allocating. Untrusted text, JSON, binary and database
  values cannot make a call do unbounded work.
- **Allocation-disciplined.** Values below 2^128 are stored inline (32-byte
  value, single-alloc `noscan` base-10^18 limbs beyond it): arithmetic,
  parsing, formatting into a caller's buffer (`AppendText`, `AppendFixed`,
  `AppendBinary`, `AppendJSON`, …), inline `fmt.Fprintf`, Go 1.27
  `encoding/json/v2` and all 19 algebraic/transcendental functions at
  `p ≤ 34` allocate nothing on them.
- **Portable and hardware-accelerated.** `CGO_ENABLED=0`, zero assembly,
  and zero external dependencies (`unsafe` is confined strictly to
  `internal/unsafeutil` and eliminated completely under `-tags purego`).
  Building with `GOEXPERIMENT=simd` (the default `Makefile` profile)
  enables single-binary multi-ISA `simd/archsimd` runtime dispatch
  (`AVX-512` → `AVX2` → `AVX-128` on `amd64`, baseline `NEON` on `arm64`,
  with automatic SWAR/scalar fallback); plain `go build` (`GOEXPERIMENT=`)
  and `-tags purego` pass the same suite with bit-identical results across
  `linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`,
  `linux/386` and `js/wasm`.

## Install

```sh
go get github.com/0xCarbon/decimal
```

Requires Go 1.27.5 or newer.

## Quick start

```go
package main

import (
	"fmt"
	"log"

	"github.com/0xCarbon/decimal"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	price := decimal.MustParse("19.99")
	quantity := decimal.FromInt64(3)
	rate := decimal.MustParse("0.0825")

	// Chain multi-step exact + rounded workflows with a single Err() check.
	s := decimal.ExactContext().NewSession()
	subtotal := s.Mul(price, quantity)                           // exact: 59.97
	tax := s.Quantize(s.Mul(subtotal, rate), -2, decimal.TiesAwayFromZero) // 4.95
	total := s.Add(subtotal, tax)                                // exact: 64.92
	if err := s.Err(); err != nil {
		return err
	}
	fmt.Println(subtotal, tax, total) // 59.97 4.95 64.92

	// Stream exact sums and weighted totals with zero inline allocations.
	var acc decimal.Accumulator
	acc.AddMul(price, quantity)
	acc.Add(tax)
	streamed, _, err := acc.Result()
	if err != nil {
		return err
	}
	fmt.Println(streamed) // 64.92
	return nil
}
```

Rounding with a context, and reading what the rounding did:

```go
ctx := decimal.Decimal64() // 16 digits, TiesToEven
q, conditions, err := ctx.Div(decimal.MustParse("1"), decimal.MustParse("3"))
fmt.Println(q, conditions, err) // 0.3333333333333333 Inexact|Rounded|Decreased <nil>

_, err = decimal.MustParse("1").Div(decimal.MustParse("3"))
fmt.Println(errors.Is(err, decimal.ErrInexact)) // true: 1/3 does not terminate
```

More runnable examples are in [example_test.go](example_test.go) and on
[pkg.go.dev](https://pkg.go.dev/github.com/0xCarbon/decimal).

## Features

- **Values keep their scale.** A `Decimal` is a coefficient and an int32
  exponent. `1.10` and `1.1` are equal numbers (`Equal`, `Compare`,
  `Hasher`, `Decimal.Key()`) but keep their own text and `Exponent()`.
  `Reduce` normalizes explicitly. `Decimal` is deliberately not comparable
  with `==`, so two spellings of one number can never become two map keys
  by accident; `d.Key()` returns a comparable canonical `Key` for native
  `map[decimal.Key]T` lookups.
- **Seven rounding modes plus `Exact`.** `TiesToEven` (the zero value),
  `TiesAwayFromZero`, `TiesTowardZero`, `TowardZero`, `AwayFromZero`,
  `TowardPositiveInfinity` and `TowardNegativeInfinity`; `Exact` refuses
  any rounding that changes the value. Each rounding returns `Conditions`
  (`Inexact`, `Rounded`, guard events) and its direction.
- **Contexts, sessions and streaming sums.** A `Context` is a compact
  (24-byte), immutable value carrying precision, rounding mode, optional
  exponent guards, traps and a resource `Budget`; there is no global state.
  `Decimal32`, `Decimal64` and `Decimal128` give the IEEE 754 precisions,
  `ExactContext` gives unlimited exact arithmetic, and `BudgetContext`
  attaches a budget to it. `Context.NewSession` creates a goroutine-local
  `Session` that chains operations with sticky conditions and a single
  `Err()` check; `NewAccumulator` and `Context.NewAccumulator` accumulate
  exact sums and products (`Add`, `AddMul`, `AddSeq`) with zero allocations
  on inline streams and at most one rounding on `Result`.
- **Rounding to a target.** `Quantize`, `Round`, `Context.RoundToPrecision`,
  `Context.RoundToIntegral`, `Context.RoundToMultiple` (cash increments),
  `Context.DivToExponent` and `ParseToExponent` (SQL
  `CAST(text AS DECIMAL(p,s))`) round exactly once.
- **Integer division, fused multiply-add and dot products.** `Quo`, `Rem`
  and `RemNear` are exact; `Context.FMA` rounds x·y + z once; `Context.Sum`
  and `Context.Dot` accumulate exactly and round at most once.
- **Correctly rounded functions.** `Sqrt`, `Pow`, `Exp`, `Ln`, `Log10`,
  `PowDecimal`, `Sin`, `Cos`, `Tan`, `Asin`, `Acos`, `Atan`, `Atan2`,
  `Sinh`, `Cosh`, `Tanh`, `Asinh`, `Acosh` and `Atanh` are correctly
  rounded in every mode under a `Context`: the exact result, rounded once.
  `Decimal.Sqrt`, `Decimal.Pow` and the transcendental methods under
  `ExactContext` return the exact value or refuse. The argument and the
  tests behind each claim are in
  [docs/reference/correct-rounding.md](docs/reference/correct-rounding.md).
- **Display.** `Text`/`String` (canonical, round-trips), `Fixed`,
  `Scientific`, `Engineering`, `Append…` forms (`Decimal.AppendText`,
  `Context.AppendFixed`, …) and the `fmt` verbs `%v %s %f %e` with width
  and precision.
- **Interoperation.** `encoding.TextMarshaler`/`TextUnmarshaler`/
  `TextAppender` and compact linear-time `encoding.BinaryMarshaler`/
  `BinaryUnmarshaler`/`BinaryAppender` (3–5 bytes for typical money,
  `NullDecimal` supported, plus budgeted `Context.UnmarshalBinary`); JSON
  v1 (`MarshalJSON`/`UnmarshalJSON`, `QuotedDecimal`/`NullQuotedDecimal`,
  `AppendJSON`/`AppendJSONString`) and native Go 1.27 `encoding/json/v2`
  (`MarshalJSONTo`/`UnmarshalJSONFrom` honoring `json:",string"` and
  `json.StringifyNumbers`, 0 allocs inline); `database/sql` `Valuer` and
  `Scanner`, `NullDecimal` (`NullOf`), `SQLDecimal`, and pointer-free
  `core/fixed.Dec64`/`NullDec64` for zero-GC columnar storage; exact
  conversion to and from Go integers (`FromInt`, `FromUint`, `FromInt64`,
  `FromUint64`, `Int64`, `Uint64`), `big.Int`, `big.Rat` and 128-bit or
  two's-complement coefficients (Parquet, Arrow); direct Dragonbox
  `FromFloat64`, `Float64Approx`, exact binary64 conversions and
  `CompareFloat64`.

## API overview

Operations come in two forms:

| Form | Returns | Meaning |
| --- | --- | --- |
| `x.Add(y)` | `(Decimal, error)` | exact arithmetic on `Decimal`, or an error |
| `ctx.Add(x, y)` | `(Decimal, Conditions, error)` | rounded once under `ctx`, with the conditions it raised and `ctx`'s `Budget` |

`ExactContext()` (the zero `Context{}`) is exact, and `BudgetContext(b)`
attaches a resource `Budget` to it, so `BudgetContext(b).Add(x, y)`,
`BudgetContext(b).Sum(xs...)`, `BudgetContext(b).ParseJSON(raw)` and
`BudgetContext(b).Scan(src)` are the budgeted exact forms.

- **`Budget`** caps input bytes (`MaxInputBytes`), input digits
  (`MaxInputDigits`), result digits (`MaxDigits`), output bytes
  (`MaxOutputBytes`), heap allocation bytes (`MaxAllocBytes`) and work
  units (`MaxWork`). A zero field means no limit on that axis; a refusal is
  an error matching `ErrInsufficientStorage`, raised before anything is
  allocated. A budget never changes a result.
- **Estimators.** Package `core/cost` (`EstimateAdd`, `EstimateParse`,
  `EstimateFixed` and their peers) computes a call's `Cost` from operand
  `Shape`s (`ShapeOf(d)`) and `ctx.Spec()` before the call; `Cost.Budget()`
  builds a budget that admits it. `core/cost.BoundEvaluation` turns the
  budget of an adaptive function (`Exp`, `Ln`, `Log10`, `PowDecimal` and
  the trigonometric and hyperbolic functions, whose working precision grows
  until the rounding is proved) into a heap bound.
- **`Error`.** Every operation failure is an `*Error` with the operation,
  an `ErrorCode` cause for `errors.Is` (`ErrInexact`, `ErrDivisionByZero`,
  `ErrConversionSyntax`, `ErrInsufficientStorage`, …), and the condition,
  remedy, bounded input snippet (capped at 64 bytes) or exhausted
  `Resource`/`Limit` where they apply.

For untrusted input, parse with a budgeted context:

```go
ctx := decimal.BudgetContext(decimal.Budget{MaxInputBytes: 64, MaxDigits: 40})
d, _, err := decimal.ParseContext(ctx, input)
```

## Documentation

- [Semantics reference](docs/reference/semantics.md): value model, cohorts,
  contexts, conditions, errors and budgets
- [API guide](docs/api-guide.md): naming, choosing a call, handling results
- [Cookbook](docs/cookbook.md): money rounding, invoice allocation,
  untrusted HTTP/JSON/binary budgets, JS/TS JSON v1/v2, `Session` /
  `Accumulator` / `iter.Seq`, `core/fixed` columnar storage and map keys
- [Core packages guide](docs/core-guide.md): power-user `core/{fixed,arith,limbs,ball,text,cost}` APIs and 3-tier DAG guarantees
- [Migration guide](docs/migration.md): side-by-side recipes from
  `shopspring/decimal`, `cockroachdb/apd` and `govalues/decimal`
- [Interop guide](docs/interop.md): `database/sql` and a driver matrix, SQL
  `DECIMAL(p,s)` columns, JSON v1/v2, binary wire format, binary
  coefficients and `float64`
- [Correct rounding](docs/reference/correct-rounding.md): the argument and
  tests behind each correctly rounded operation
- [Design rationale](docs/rationale.md): why the value space, precision
  model, rounding catalog, budgets and API are what they are
- [Architecture](ARCHITECTURE.md): 3-tier repository layout, SIMD dispatch and verification
- The package documentation: `go doc -all github.com/0xCarbon/decimal`

## Performance

The benchmark portfolio (families F1–F12: parsing, aggregation, a money
loop, formatting, map keys, tight 19-digit arithmetic, JSON,
`database/sql`, transcendentals, wide arithmetic, I/O SIMD, and GC/batch)
runs the same workloads through `decimal` and four other Go decimal
libraries (the incumbents): [shopspring/decimal](https://github.com/shopspring/decimal)
v1.6.0, [cockroachdb/apd](https://github.com/cockroachdb/apd) v3.2.3,
[ericlagergren/decimal](https://github.com/ericlagergren/decimal) and
[govalues/decimal](https://github.com/govalues/decimal) v0.1.36. Every row
first checks its results against a `math/big` oracle; a library that
cannot produce the oracle's result for a workload is excluded from that
row rather than timed.

The table gives medians of 10 interleaved quiet rounds on **AMD EPYC 9354
Genoa** (`linux/amd64`, Go 1.27.5, `GOEXPERIMENT=simd`, active tier `avx512`,
2026-12-11). Speedup is the fastest incumbent's median divided by `decimal`'s
median (above `1.00x` is faster); across all 102 F1–F12 variants (306 metric
rows), `decimal` records 270 dominates, 15 matches, 8 unseparated, and 13
structural shortfalls (with Mann–Whitney `p < 0.001` on every dominant row).

| family | workload | fastest incumbent | `decimal` time | incumbent time | speedup |
| --- | --- | --- | ---: | ---: | ---: |
| F1 parse | `"1234.56"` | govalues | 15.0 ns | 30.8 ns | 2.05x |
|  | 19-digit integer | govalues | 15.2 ns | 71.5 ns | 4.70x |
|  | 40 digits | shopspring | 160 ns | 946 ns | 5.91x |
|  | exponent form | ericlagergren | 19.3 ns | 152 ns | 7.88x |
| F2 aggregate | 1000 exact mixed-scale additions | govalues | 7.39 µs | 9.55 µs | 1.29x |
| F3 money loop | price × qty, round to cents, fee (256 lines) | ericlagergren | 3.47 µs | 17.4 µs | 5.00x |
| F4 format | plain | govalues | 40.8 ns | 44.2 ns | 1.08x |
|  | fixed, 2 places | govalues | 50.1 ns | 53.8 ns | 1.07x |
|  | scientific | apd | 51.2 ns | 140 ns | 2.73x |
| F5 map key | 1024 string keys | govalues | 215 µs | 239 µs | 1.11x |
| F6 tight arithmetic | add, 19 digits | ericlagergren | 4.43 ns | 31.9 ns | 7.20x |
|  | multiply, 19 digits | ericlagergren | 4.98 ns | 31.0 ns | 6.22x |
|  | divide to 2 places | shopspring | 20.4 ns | 406 ns | 19.9x |
|  | divide by 4 | shopspring | 11.8 ns | 270 ns | 22.9x |
|  | compare | shopspring | 3.15 ns | 7.70 ns | 2.44x |
| F7 JSON | encode + decode, bare number | govalues | 79.3 ns | 144 ns | 1.82x |
|  | encode + decode, quoted number | govalues | 80.3 ns | 140 ns | 1.74x |
| F8 `database/sql` | Valuer + Scan | govalues | 1.87 µs | 1.90 µs | 1.02x |
|  | `SQLDecimal` compose | apd | 1.40 µs | 1.49 µs | 1.06x |
|  | `NullDecimal` round trip | govalues | 1.85 µs | 1.87 µs | 1.01x |
| F9 transcendentals | `Exp` (`p=16` / `p=34`, 0 allocs) | apd / ericlagergren | 285 ns / 1.30 µs | 11.3 µs / 39.6 µs | **39.7x / 30.6x** |
|  | `Ln` (`p=16` / `p=34`, 0 allocs) | ericlagergren | 538 ns / 1.33 µs | 62.0 µs / 121 µs | **115x / 90.5x** |
|  | `Sin` (`p=16` / `p=34`, 0 allocs) | ericlagergren | 499 ns / 1.57 µs | 115 µs / 157 µs | **231x / 99.9x** |
|  | `Atan` (`p=16` / `p=34`, 0 allocs) | ericlagergren | 514 ns / 1.55 µs | 58.1 µs / 114 µs | **113x / 73.7x** |
|  | `PowDecimal` (`p=16` / `p=34`, 0 allocs) | govalues / ericlagergren | 758 ns / 2.07 µs | 99.6 µs / 200 µs | **131x / 96.5x** |
| F10 wide arithmetic | `QuoRem` wide | ericlagergren | 528 ns | 1.22 µs | **2.32x** |
|  | `Context.Mul` 1500 digits | ericlagergren | 289 ns | 8.34 µs | **28.8x** |
|  | `FromRat` (`Decimal128`) | ericlagergren | 23.6 ns | 381 ns | **16.1x** |
| F11 I/O & SIMD | `Parse` 22d / 34d (0 allocs) | shopspring | 14.4 ns / 20.9 ns | 661 ns / 865 ns | **45.9x / 41.4x** |
|  | `UnmarshalJSON` 22d / 34d (0 allocs) | shopspring | 14.7 ns / 20.9 ns | 734 ns / 915 ns | **49.9x / 43.8x** |
|  | `AppendText` `$1M+` / `e=-4` / `e=-8` (0 allocs) | govalues | 14.5 ns / 15.1 ns / 14.8 ns | 20.3 ns / 22.2 ns / 25.0 ns | **1.40x–1.69x** |
| F12 GC & batch | `Sum` 1000 same-scale values (AVX-512) | govalues | 445 ns | 1.64 µs | **3.68x** |
|  | `Sum` 1000 mixed-scale values (AVX-512) | govalues | 879 ns | 3.65 µs | **4.16x** |

Across F1–F7 and F9–F12, `decimal` leads the fastest incumbent while
allocating zero bytes on inline paths (including all 19 transcendental
functions at `p ≤ 34`—and winning all 48 F9 `p=16..300` variants on both time
and memory—22d–38d parsing/JSON, wide-scale `AppendText`, Dragonbox
`FromFloat64`, and 3–5 byte `AppendBinary` round-trips). Remaining shortfalls
are architectural trade-offs: 500d/5000d `FromBigInt`/`BigInt` (base-10^18
radix conversion vs `math/big`-backed wrappers) and F8 `database/sql` / F12
`gc-slice-1m` (32-byte arbitrary-precision `Decimal` with one `noscan` slow
pointer vs fixed-19-digit 16-byte `govalues`); workloads that need
pointer-free 16-byte storage for zero GC scanning and SQL/columnar density
can use `core/fixed.Dec64` and `core/fixed.NullDec64`.

### `arm64` NEON summary, SIMD scaling, and portability verification

- **NVIDIA GB10 (`linux/arm64`, 10× ARM Cortex-X925 @ 3.90 GHz, Go 1.27.5,
  `GOEXPERIMENT=simd`, active tier `neon`, 10 quiet interleaved rounds):**
  271 dominates, 15 matches, 6 unseparated, and 14 shortfalls across 306
  F1–F12 rows (91/102 `ns/op` wins, `p < 0.001`). Representative medians vs
  the fastest incumbent: F1 `Parse` `"1234.56"` `9.46 ns` (`1.85x`) and
  19-digit `9.99 ns` (`4.04x`); F3 money loop `2.39 µs` (`4.92x`); F6 tight
  arithmetic `2.12–14.8 ns` (`2.17x–14.0x`, 0 allocs); F7 JSON `35.9 ns`
  (`1.24x`); F9 transcendentals `184–382 ns` at `p=16` (`31.2x–199x`, 0
  allocs) and `684 ns–1.11 µs` at `p=34` (`25.3x–81.5x`, 0 allocs); F10
  `QuoRem` wide `244 ns` (`2.09x`) and `Mul` 1500d `208 ns` (`19.9x`); F11
  `Parse` 22d/34d `7.53 ns / 12.8 ns` (`37.6x / 28.9x`, 0 allocs); F12
  1000-element `Sum` `570 ns` same-scale (`1.75x`) and `1.37 µs` mixed-scale
  (`1.19x`).
- **SIMD tier scaling (`make bench-simd-tiers BENCH_COUNT=10`, `GOEXPERIMENT=simd` vs scalar/SWAR, `p < 0.001`):**
  - **AMD EPYC 9354 (`avx512`):** 0% regression on short 6B–34B inputs;
    `F11` `scan-bytes` `-53.4%` at 1 KB (`1255 MB/s`) and `-61.2%` at 64 KB
    (`1654 MB/s`, `+157.4%` throughput); `scan-string` `-18.9%` at 34 B and
    `-57.7%` at 64 KB (`1458 MB/s`); `F12` 1000-element batch `Sum`
    `-72.5%` (`3.64x`, `1596 → 438 ns`) same-scale `Decimal`, `-79.6%`
    (`4.91x`, `1322 → 269 ns`) same-scale `fixed.Dec64`, `-77.6%` (`4.48x`,
    `3214 → 718 ns`) mixed-scale `Decimal`, and `-86.4%` (`7.36x`,
    `2832 → 385 ns`) mixed-scale `fixed.Dec64`.
  - **NVIDIA GB10 (`neon`):** `F11` `scan-bytes` `-16.5%` at 34 B, `-33.1%`
    at 1 KB (`2600 MB/s`), and `-42.7%` at 64 KB (`3579 MB/s`, `+74.5%`
    throughput); `scan-string` `-18.5%` at 34 B and `-40.9%` at 64 KB
    (`3430 MB/s`); `F12` 1000-element batch `Sum` `-44.4%` (`1.80x`,
    `1022 → 568 ns`) same-scale `Decimal`, `-32.3%` (`1.48x`) same-scale
    `fixed.Dec64`, `-26.6%` (`1.36x`) mixed-scale `Decimal`, and `-29.4%`
    (`1.42x`) mixed-scale `fixed.Dec64`.
- **Live portability verification ([testdata/portable-results.sha256](testdata/portable-results.sha256)):**
  `TestPortableResultDigest` (56,195 operations, SHA-256
  `1d01804d5f62564fa15c61bfecdbbd06fd03f8d7abb677108a84767f22cbaaa6`) passes
  bit-for-bit across `GOEXPERIMENT=simd`, scalar (`GOEXPERIMENT=`), and
  `-tags purego` in live runs on `linux/amd64` (AVX-512 on EPYC 9354 and
  AVX2), `linux/arm64` (NEON on GB10), `linux/386`, and `js/wasm`, alongside
  clean cross-target verification for `darwin/arm64` and `windows/amd64`
  (covering all 6 target platforms).

To reproduce a quick run:

```sh
make bench-incumbents BENCH_COUNT=10   # writes dist/incumbents.txt
go run ./tools/benchcmp -dominance -ref decimal dist/incumbents.txt
```

See [benchmarks/incumbents/README.md](benchmarks/incumbents/README.md) for
the full interleaved procedure (`go test -c` + looped `-test.count 1`) used
for the table above and the complete variant list. Absolute times vary with
the host; compare libraries only within one interleaved run on one machine.

## Development

```sh
make check        # vet, gofmt, checkdeps, checkstate, tests in both profiles
make conformance  # download the decTest corpus and run it
make fuzz-smoke   # 20 s per fuzz target
make bench        # benchmark portfolio
```

See [CONTRIBUTING.md](CONTRIBUTING.md) for the workflow and rules.

## Support and security

Questions and bug reports go to
[GitHub issues](https://github.com/0xCarbon/decimal/issues). Report
vulnerabilities privately as described in [SECURITY.md](SECURITY.md).
Participation is governed by the [code of conduct](CODE_OF_CONDUCT.md).
Release notes are in [CHANGELOG.md](CHANGELOG.md).

## License

Copyright 2026 0xCarbon. Licensed under Apache-2.0; see [LICENSE](LICENSE).
