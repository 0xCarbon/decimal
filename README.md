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

The table gives medians of interleaved rounds (AMD Ryzen 9 5900XT,
Go 1.27.5 `linux/amd64`, built with `GOEXPERIMENT=simd`, 2026-12-10).
Speedup is the fastest incumbent's time divided by `decimal`'s time,
using the medians shown (above `1.00x` is faster).

| family | workload | fastest incumbent | `decimal` time | incumbent time | speedup |
| --- | --- | --- | ---: | ---: | ---: |
| F1 parse | `"1234.56"` | govalues | 10.6 ns | 21.9 ns | 2.07x |
|  | 19-digit integer | govalues | 10.2 ns | 50.1 ns | 4.91x |
|  | 40 digits | shopspring | 77.5 ns | 343 ns | 4.43x |
|  | exponent form | shopspring | 12.4 ns | 53.9 ns | 4.35x |
| F2 aggregate | 1000 exact mixed-scale additions | govalues | 5.10 µs | 7.95 µs | 1.56x |
| F3 money loop | price × qty, round to cents, fee (256 lines) | ericlagergren | 2.59 µs | 13.0 µs | 5.02x |
| F4 format | plain | govalues | 16.6 ns | 21.3 ns | 1.28x |
|  | fixed, 2 places | govalues | 20.0 ns | 26.4 ns | 1.32x |
|  | scientific | apd | 26.2 ns | 122 ns | 4.66x |
| F5 map key | 1024 string keys | govalues | 118 µs | 158 µs | 1.34x |
| F6 tight arithmetic | add, 19 digits | ericlagergren | 3.35 ns | 22.4 ns | 6.69x |
|  | multiply, 19 digits | ericlagergren | 3.46 ns | 23.6 ns | 6.82x |
|  | divide to 2 places | shopspring | 16.0 ns | 149 ns | 9.31x |
|  | divide by 4 | shopspring | 10.6 ns | 101 ns | 9.53x |
|  | compare | shopspring | 2.21 ns | 6.53 ns | 2.95x |
| F7 JSON | encode + decode, bare number | govalues | 37.1 ns | 60.8 ns | 1.64x |
|  | encode + decode, quoted number | govalues | 34.5 ns | 65.8 ns | 1.91x |
| F8 `database/sql` | Valuer + Scan | govalues | 754 ns | 756 ns | 1.00x |
|  | `SQLDecimal` compose | apd | 611 ns | 576 ns | 0.94x |
|  | `NullDecimal` round trip | govalues | 685 ns | 724 ns | 1.06x |
| F9 transcendentals | `Exp` (`p=16` / `p=34`, 0 allocs) | ericlagergren | 214 ns / 770 ns | 6.50 µs / 18.3 µs | **30.4x / 23.8x** |
|  | `Ln` (`p=16` / `p=34`, 0 allocs) | ericlagergren | 344 ns / 825 ns | 26.2 µs / 49.3 µs | **76.0x / 59.8x** |
|  | `Sin` (`p=16` / `p=34`, 0 allocs) | ericlagergren | 312 ns / 968 ns | 55.4 µs / 70.6 µs | **177x / 73.0x** |
|  | `Atan` (`p=16` / `p=34`, 0 allocs) | ericlagergren | 328 ns / 943 ns | 26.8 µs / 47.8 µs | **81.8x / 50.7x** |
|  | `PowDecimal` (`p=16` / `p=34`, 0 allocs) | govalues / ericlagergren | 490 ns / 1.29 µs | 53.6 µs / 81.5 µs | **109x / 63.2x** |
| F10 wide arithmetic | `Context.Mul` 1500 digits | ericlagergren | 192 ns | 3.59 µs | **18.7x** |
|  | `FromRat` (`Decimal128`) | ericlagergren | 20.9 ns | 155 ns | **7.42x** |
| F11 I/O & SIMD | `Parse` 22d / 34d (0 allocs) | shopspring | 9.89 ns / 17.7 ns | 258 ns / 311 ns | **26.1x / 17.6x** |
|  | `UnmarshalJSON` 22d / 34d (0 allocs) | shopspring | 11.5 ns / 16.7 ns | 267 ns / 336 ns | **23.2x / 20.1x** |
|  | `AppendText` `$1M+` / `e=-4` / `e=-8` (0 allocs) | govalues | 9.32 ns / 9.39 ns / 9.72 ns | 14.4 ns / 14.4 ns / 17.3 ns | **1.55x–1.78x** |
| F12 GC & batch | `Sum` 1000 same-scale values (SIMD) | govalues | 371 ns | 1.17 µs | **3.15x** |

Across F1–F7 and F9–F12, `decimal` leads the fastest incumbent while
allocating zero bytes on inline paths (including all 19 transcendental
functions at `p ≤ 34`, 22d–38d parsing/JSON, wide-scale `AppendText`,
Dragonbox `FromFloat64` at ~8 ns, and 3–5 byte `AppendBinary` round-trips
at ~8 ns). In F8 (`database/sql`) and F12 `gc-slice-1m`, arbitrary-precision
`Decimal` (32 bytes with one `noscan` slow pointer) ties fixed-19-digit
`govalues` on throughput; workloads that need pointer-free 16-byte
storage for zero GC scanning and SQL/columnar density can use
`core/fixed.Dec64` and `core/fixed.NullDec64`.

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
