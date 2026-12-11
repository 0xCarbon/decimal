# Contributing to Decimal

Thank you for helping. Decimal v1 is feature-complete: contributions are
bug fixes, conformance fixes, performance improvements, documentation and
tests. A change to the exported API or to observable behavior (values,
cohorts, conditions, error identities, budget charges, serializations)
needs an issue first; see [Compatibility](docs/rationale.md#scope-and-compatibility).

## Setup

You need **Go 1.27.5 or newer**. Every non-race Makefile target sets
`CGO_ENABLED=0` and defaults to `GOEXPERIMENT=simd`. The scalar profile
(`GOEXPERIMENT=`) and `-tags purego` must build and pass the same suite.

```sh
make check             # vet, fmt-check, checkdeps, checkstate, test (simd + scalar), test-purego
make test-short        # fast parallel inner loop (default GOEXPERIMENT=simd)
make test-scalar       # full suite with GOEXPERIMENT= (scalar)
make test-purego       # short suite with GOEXPERIMENT= and -tags purego (zero unsafe)
make test-race         # race detector with CGO_ENABLED=1 (default GOEXPERIMENT=simd)
make lint              # vet, fmt-check and 'go fix -diff' modernizations
make checkdeps         # 3-tier DAG, stdlib-only, unsafe/archsimd/assembly allowlists
make checkstate        # no mutable package state, no init(), panics only in Must*
make conformance       # download the decTest corpus (once) and run it
make oracle            # seeded math/big differential and property-law suite
make fuzz-smoke        # parallel fuzz smoke across all targets (FUZZ_TIME=20s, FUZZ_JOBS=4)
```

Benchmark targets:

```sh
make bench             # run F1-F12 portfolio and summarize
make bench-simd-tiers  # interleaved GOEXPERIMENT=simd vs GOEXPERIMENT= (scalar) via benchcmp
make bench-incumbents  # interleaved F1-F12 portfolio against third-party Go decimal libraries
make bench-ab          # interleaved A/B run from compiled binaries (OLD_BIN=... [NEW_BIN=...])
make bench-layouts     # layout-randomized A/B via tools/benchcmp -layouts
```

CI runs the full check suite on Linux (`amd64`, `arm64`, `386`, plus `-race`),
macOS (`arm64`), Windows (`amd64`) and `js/wasm`, so a pull request should
pass `make check` locally first. For a change that touches only Markdown
files or `LICENSE`, CI runs the test suite once (Linux, `simd`), which runs
the documentation tests.

## Rules

- **Standard library only and 3-tier DAG.** The library (`root`, `core/...`,
  `internal/...`) and its `tools/` and `benchmarks/` packages import nothing
  outside the Go standard library, and must obey the strict acyclic DAG
  `root -> core/* -> internal/*` (`make checkdeps`). Third-party decimal
  libraries appear only in the isolated `benchmarks/incumbents` module.
- **Narrow allowlists, no assembly or cgo.** Repository code has no cgo and
  no assembly or object files (`.s`, `.S`, `.sx`, `.syso`).
  - `unsafe` is allowlisted strictly inside `internal/unsafeutil`, with a
    zero-`unsafe` `//go:build purego` twin.
  - `simd/archsimd` is allowlisted strictly inside `internal/simd`, with
    bit-identical SWAR/scalar twins; the portable `simd` package is
    prohibited everywhere.
- **All three build profiles.** `GOEXPERIMENT=simd` (the Makefile default),
  scalar (`GOEXPERIMENT=`) and `-tags purego` must build and pass the same
  suite with bit-identical results.
- **No surprise panics, no package state, no `init()`.** Operations return
  errors; only `Must*` constructors (`MustParse`, `MustNewContext`) panic.
  Package-level variables are never mutated and no `init()` functions are
  permitted (`make checkstate`).
- **Budgets refuse before allocating.** Every operation whose work depends
  on input size has a budgeted form on `Context`, and the budget is checked
  before any allocation. Finite-precision operations must not do work
  proportional to quantities the result does not need, such as an exponent
  gap.
- **Fast paths and SIMD tiers never own semantics.** An optimized or SIMD
  path returns only when its result is provably what the general scalar
  path returns, and otherwise defers to it. Add a differential test that
  pins each fast path and SIMD tier (`AVX-512`, `AVX2`, `AVX-128`, `NEON`)
  to the general scalar path over randomized and boundary inputs.
- **Independent oracles.** Tests check results against `math/big`,
  `strconv`, `encoding/json` or hand-derived vectors, never against the
  code under test.

## Tests

- A bug fix starts with a test that fails on the current code for the
  intended reason (a wrong value, cohort, condition, error identity or
  allocation count).
- Pure unit tests call `t.Parallel()` (skipping `testing.AllocsPerRun`
  tests).
- Tests of `foo.go` go in `foo_test.go`. Public-API tests go in
  `api_test.go`, documentation checks in `doc_test.go`, policy checks in
  `policy_test.go`, runnable examples in `example_test.go`, and fuzz
  targets in `fuzz_test.go` (or beside their subject). Every fuzz target is
  listed in the Makefile's `FUZZ_TARGETS`, which a test enforces.
- Every ` ```go ` code block in `docs/` is the verbatim body of a runnable
  example with checked `// Output:` in `example_test.go`, preceded by a
  `<!-- example: ExampleName -->` marker; `TestDocumentationCodeBlocksAreExamples`
  keeps them equal.
- A fuzz crasher is committed under `testdata/fuzz/<Target>/` with a named
  regression test; see [testdata/fuzz/README.md](testdata/fuzz/README.md).
- Every documentation claim that an operation is correctly rounded cites
  [docs/reference/correct-rounding.md](docs/reference/correct-rounding.md),
  which names its checker test and oracle cases;
  `TestCorrectRoundingClaimsCiteReference` keeps them in sync.

## Conformance corpus

`make conformance` downloads the General Decimal Arithmetic decTest suites
into `.cache/dectest` (gitignored; the corpus is not redistributed),
verifies each file's SHA-256 against `testdata/dectest/downloads.txt`, and
runs every adopted case. `testdata/dectest/manifest.json` classifies every
case (adopted, excluded with a reason, or re-derived with provenance), and
`testdata/dectest/classification.txt` lists the per-case result. Any drift
between corpus, rules and manifest fails the check.

## Benchmarks

`benchmarks/` holds the F1–F12 portfolio (sharing datasets and oracles in
`benchmarks/workloads`); every timed row verifies its results against an
oracle before timing. Evaluate performance changes with interleaved A/B or
layout-randomized runs on a quiet machine:

```sh
git stash; go test -c -o dist/old.test ./benchmarks; git stash pop
make bench-ab OLD_BIN=dist/old.test BENCH_COUNT=10
```

Use at least 10 rounds per side; `tools/benchcmp` reports a change only at
p ≤ 0.05 (Mann-Whitney U). To measure SIMD tiers against scalar, run
`make bench-simd-tiers`; to compare against other Go decimal libraries, run
`make bench-incumbents` (see [benchmarks/incumbents](benchmarks/incumbents/README.md)).
Include the command, Go version, CPU, OS and raw output in the pull request.

## Generated files

`make generate` rewrites `internal/tables/float64_table.go` (from
`tools/float64table`); CI fails when generated files are stale.

## Pull requests

Keep a pull request to one concern, describe the behavior it changes,
and add an entry under "Unreleased" in [CHANGELOG.md](CHANGELOG.md) for
anything users can observe. By contributing you agree that your
contribution is licensed under the [Apache License 2.0](LICENSE).
Participation is governed by the [code of conduct](CODE_OF_CONDUCT.md).
