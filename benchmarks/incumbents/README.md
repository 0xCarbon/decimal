# Incumbent comparison

This module runs the decimal benchmark portfolio (families F1–F12) against
four other Go decimal libraries in the same test binary:

| Library | Version |
| --- | --- |
| [github.com/shopspring/decimal](https://github.com/shopspring/decimal) | v1.6.0 |
| [github.com/cockroachdb/apd/v3](https://github.com/cockroachdb/apd) | v3.2.3 |
| [github.com/ericlagergren/decimal](https://github.com/ericlagergren/decimal) | v0.0.0-20240411145413-00de7ca16731 |
| [github.com/govalues/decimal](https://github.com/govalues/decimal) | v0.1.36 |

It is a separate module (`replace github.com/0xCarbon/decimal => ../..`)
so that the library and its own benchmarks keep no third-party
dependencies. Nothing imports it. Both `benchmarks/` and
`benchmarks/incumbents/` import shared datasets, fixtures, `math/big`
oracles, and `decimal` benchmark runners directly from
`github.com/0xCarbon/decimal/benchmarks/workloads`.

## Running

```sh
cd benchmarks/incumbents
go test -run . -bench . -benchtime 1x ./...           # smoke: every check and one iteration of every row
go test -v -run TestIncumbentMatchedAccuracy ./...    # the matched-accuracy table
go test -run '^$' -bench . -benchmem -count 10 . > run.txt
go run ../../tools/benchcmp -dominance -ref decimal run.txt
```

`make bench-incumbents` from the repository root runs the last two
commands (`BENCH_COUNT`, `BENCH_TIME` and `BENCH` adjust them) and writes
`dist/incumbents.txt`.

Sub-benchmarks are named `Family/library/variant`, for example
`BenchmarkF6TightArith/apd/mul19` or `BenchmarkF9Transcendentals/ericlagergren/atan-p16`.
The `decimal` rows of each family run first, then each incumbent's matching rows.

## Matched accuracy

Every row runs on the portfolio's committed-seed corpus and must produce
the same result as an independent `math/big` oracle before it is timed:

- F1–F8, F10–F12: every value equals the oracle's value;
- F4 display rows: the text equals the oracle's text byte for byte;
- F7 JSON and F8 database rows: the value round-trips exactly; an
  emitter that differs only in presentation (quoted JSON numbers, dropped
  trailing zeros) is timed and labeled "value-matched";
- F9 transcendentals: `decimal` is verified for exact 0.5-ULP correct
  rounding against a 1400-bit `math/big.Float` oracle; incumbents are
  checked within 1 ULP at the target precision and labeled accordingly.

A row whose check fails, or whose library has no API for the variant, is
never timed; `TestIncumbentMatchedAccuracy` prints it as `EXCLUDED` with
the first mismatch or the missing capability. Every timed loop calls the
library's methods directly and does the same class of work as the
matching `decimal` row; conversions to text and accuracy checks run
before timing.

## Families

| Family | Variants | Measures |
| --- | --- | --- |
| F1Parse | money6, int19, big40, expform | parsing text: 6-digit money values, 19-digit integers, 40-digit values, exponent form |
| F2Aggregate | mixed1000 | 1000 exact additions of mixed-scale operands |
| F3MoneyLoop | price-qty-round-fee | price × quantity, round to cents with ties away from zero, accumulate, apply a fee rate, net |
| F4Format | plain, fixed2dp, scientific | canonical text, two-decimal fixed display, scientific display with a digit count |
| F5MapKey | string1024, hasher1024 | inserting and looking up 1024 numerically equal keys of differing scale, through a canonical string key or a hashing recipe |
| F6TightArith | add19, mul19, mulsmall, div2dp, divby4, cmp19 | 19-digit add, multiply, multiply by a small integer, divide rounding to two decimals, exact division by 4, compare |
| F7JSON | plain, quoted | JSON encode and decode of a bare and of a quoted number |
| F8Database | valuer-scan, sqldecimal-compose, null-roundtrip | a `database/sql` round trip through an in-memory fake driver: `Value`/`Scan`, the decompose convention, and a nullable wrapper |
| F9Transcendentals | 19 ops × p16, p34, p100, p300 | Exp, Ln, Log10, Pow, PowDecimal, Sin, Cos, Tan, Asin, Acos, Atan, Atan2, Sinh, Cosh, Tanh, Asinh, Acosh, Atanh, Sqrt |
| F10WideArith | div-p16/34/100, quorem, addgap, mulctx-200d/1500d, frombigint/bigint, fromrat/rat | wide division, integer division/remainder, zero-gap context add, >128-limb context multiply, big.Int & big.Rat conversions |
| F11IOSIMD | parse/json/scan 22d/34d, appendtext financial scales, slow Fixed/Scientific, fmt.Fprintf, FromFloat64WithContext, 6B–64KB scan sweep | 20–38 digit inline I/O, financial formatting, float64 ingress, and SIMD/SWAR digit-scan throughput |
| F12GCBatch | gc-slice-1m, sum-samescale-1k, sum-mixedscale-1k | live 1M-element slice GC mark/scan pause and batch Sum throughput |

## Comparing

`benchcmp -dominance -ref decimal` groups rows by family and variant and
compares `decimal` with every incumbent that ran the same variant, unit
by unit (ns/op, B/op, allocs/op). A row is reported as dominated only when
`decimal`'s raw samples lie wholly below every incumbent's; an incumbent
whose samples lie wholly below `decimal`'s is printed as a SHORTFALL; any
overlap is "unseparated", and fewer than `-min-samples` (default 10)
observations per side is "insufficient".
