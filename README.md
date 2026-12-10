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
  `MustParse` and `MustNewContext` panic.
- **Resource-bounded.** Coefficients are unbounded, so every operation
  whose work depends on input size obeys a `Budget` attached to a `Context`
  and refuses before allocating. Untrusted text, JSON and database values
  cannot make a call do unbounded work.
- **Allocation-disciplined.** Values below 2^128 are stored inline:
  arithmetic, parsing and formatting into a caller's buffer (`AppendText`,
  `AppendFixed`, …) allocate nothing on them; the string-returning forms
  allocate only their result.
- **Portable.** `CGO_ENABLED=0`, no `unsafe`, no assembly. Building with
  `GOEXPERIMENT=simd` adds a portable-SIMD digit scanner for `[]byte`
  input; both builds pass the same suite, and results are bit-identical on
  every platform, including 386, arm64 and js/wasm.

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

	"github.com/0xCarbon/decimal"
)

func main() {
	price := decimal.MustParse("19.99")
	quantity := decimal.FromInt64(3)
	subtotal, err := price.Mul(quantity) // exact: 59.97
	if err != nil {
		panic(err)
	}
	rate := decimal.MustParse("0.0825")
	tax, err := subtotal.Mul(rate) // exact: 4.947525
	if err != nil {
		panic(err)
	}
	tax, _, err = tax.Quantize(-2, decimal.TiesAwayFromZero) // round to cents
	if err != nil {
		panic(err)
	}
	total, err := subtotal.Add(tax)
	if err != nil {
		panic(err)
	}
	fmt.Println(subtotal, tax, total) // 59.97 4.95 64.92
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
  `Hasher`) but keep their own text and `Exponent()`. `Reduce` normalizes
  explicitly. `Decimal` is deliberately not comparable with `==`, so two
  spellings of one number can never become two map keys by accident.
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
  `TextAppender`; JSON as a bare number out and a number or string in,
  never through `float64`; `database/sql` `Valuer` and `Scanner`,
  `NullDecimal` (`NullOf`) and the decompose-based `SQLDecimal`; exact
  conversion to and from Go integers (`FromInt`, `FromUint`, `FromInt64`,
  `FromUint64`, `Int64`, `Uint64`), `big.Int`, `big.Rat` and 128-bit or
  two's-complement coefficients (Parquet, Arrow); `float64` conversion
  that treats a double as the exact binary rational it is, with
  `FromFloat64` for shortest digits and `CompareFloat64` for ordering
  without conversion.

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
- [Cookbook](docs/cookbook.md): money rounding and map keys
- [Interop guide](docs/interop.md): `database/sql` and a driver matrix, SQL
  `DECIMAL(p,s)` columns, JSON, binary coefficients and `float64`
- [Correct rounding](docs/reference/correct-rounding.md): the argument and
  tests behind each correctly rounded operation
- [Design rationale](docs/rationale.md): why the value space, precision
  model, rounding catalog, budgets and API are what they are
- [Architecture](ARCHITECTURE.md): repository layout and verification
- The package documentation: `go doc -all github.com/0xCarbon/decimal`

## Performance

The benchmark portfolio (families F1–F8: parsing, aggregation, a money
loop, formatting, map keys, tight 19-digit arithmetic, JSON and
`database/sql`) runs the same workloads through `decimal` and four other
Go decimal libraries (the incumbents): [shopspring/decimal](https://github.com/shopspring/decimal)
v1.6.0, [cockroachdb/apd](https://github.com/cockroachdb/apd) v3.2.3,
[ericlagergren/decimal](https://github.com/ericlagergren/decimal) and
[govalues/decimal](https://github.com/govalues/decimal) v0.1.36. Every row
first checks its results against a `math/big` oracle; a library that
cannot produce the oracle's result for a workload is excluded from that
row rather than timed.

The table gives medians of 10 interleaved rounds (AMD Ryzen 9 5900XT, two
pinned cores of a shared host, Go 1.27.1 linux/amd64, built with
`GOEXPERIMENT=simd`, 2026-12-07). Speedup is the fastest incumbent's time
divided by `decimal`'s time, using the medians shown (above 1.00x is
faster).

| family | workload | fastest incumbent | `decimal` time | incumbent time | speedup |
| --- | --- | --- | ---: | ---: | ---: |
| F1 parse | `"1234.56"` | govalues | 10.5 ns | 22.6 ns | 2.15x |
|  | 19-digit integer | govalues | 12.0 ns | 50.8 ns | 4.23x |
|  | 40 digits | shopspring | 64.0 ns | 363 ns | 5.67x |
|  | exponent form | ericlagergren | 11.7 ns | 60.0 ns | 5.13x |
| F2 aggregate | 1000 exact mixed-scale additions | govalues | 4.90 µs | 8.13 µs | 1.66x |
| F3 money loop | price × qty, round to cents, fee (256 lines) | ericlagergren | 3.24 µs | 13.6 µs | 4.20x |
| F4 format | plain | govalues | 15.9 ns | 20.3 ns | 1.28x |
|  | fixed, 2 places | govalues | 20.0 ns | 24.9 ns | 1.25x |
|  | scientific | apd | 25.7 ns | 128 ns | 4.98x |
| F5 map key | 1024 string keys | govalues | 114 µs | 149 µs | 1.31x |
| F6 tight arithmetic | add, 19 digits | ericlagergren | 4.84 ns | 22.2 ns | 4.59x |
|  | multiply, 19 digits | ericlagergren | 4.19 ns | 23.4 ns | 5.58x |
|  | divide to 2 places | shopspring | 12.3 ns | 160 ns | 13.01x |
|  | divide by 4 | shopspring | 9.49 ns | 105 ns | 11.06x |
|  | compare | shopspring | 2.87 ns | 6.18 ns | 2.15x |
| F7 JSON | encode + decode, bare number | govalues | 32.3 ns | 53.3 ns | 1.65x |
|  | encode + decode, quoted number | govalues | 32.4 ns | 53.7 ns | 1.66x |
| F8 `database/sql` | Valuer + Scan | govalues | 741 ns | 794 ns | 1.07x |
|  | `SQLDecimal` compose | apd | 614 ns | 679 ns | 1.11x |
|  | `NullDecimal` round trip | govalues | 728 ns | 745 ns | 1.02x |

The speedups of F1 to F7 are significant (Mann–Whitney, p < 0.001), and in
every F1–F7 row `decimal` allocates no more than the best incumbent,
usually nothing. In F8 the medians are slightly ahead of the fastest
incumbent, but the samples overlap under `benchcmp -dominance`: treat those
rows as ties. F8 is the one family where `decimal` uses more memory: a
`Decimal` is 32 bytes, so the `driver.Value` round trip and the
value-shaped `SQLDecimal`/`NullDecimal` wrappers move 28–48 more bytes per
row (and one more allocation in compose), which the database round trip
itself dwarfs.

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
