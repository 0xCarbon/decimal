# `github.com/0xCarbon/decimal` — Cycle 2 Optimization, Hardening & Multi-ISA Sign-Off Plan

> **Status**: Cycle 1 (Waves 0–7) is complete and committed on `main` (`8896ab06` → `cfce2035`).
> **Scope of Cycle 2**: Close every remaining correctness/verification gap and every remaining non-structural performance shortfall surfaced by Cycle 1's audits and Wave 7's `make bench-incumbents` results, culminating in live multi-ISA (`AVX-512`, `AVX2`, `AVX-128`, `NEON`) and 6-platform portability sign-off.
> **Baseline Commit**: `cfce2035` (`main`, Go `1.27.5`, `CGO_ENABLED=0`, default `GOEXPERIMENT=simd`).

---

## 1. Non-Negotiable Engineering Principles (Carried Forward)

1. **Zero Feature Shrinkage & Bit-Identical Semantics**: Every existing API, GDA rounding contract (all 8 modes, guards, traps, `Conditions`), cohort preservation, pre-allocation `Budget` enforcement, and `testdata/portable-results.sha256` digest stays bit-identical across `GOEXPERIMENT=simd`, scalar (`GOEXPERIMENT=`), `-tags purego`, and all 6 target platforms (`linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`, `linux/386`, `js/wasm`).
2. **Strict Dependency & State Hygiene**: Zero external runtime dependencies, zero assembly, zero mutable package-level state, zero `init()`, `unsafe` strictly inside `internal/unsafeutil`, `simd/archsimd` strictly inside `internal/simd`, panics only in `Must*` constructors. Every wave must pass `make check` (`vet`, `fmt-check`, `checkdeps`, `checkstate`, `test-simd`, `test-scalar`, `test-purego`) and `make test-race`.
3. **Empirical Discipline**: Every performance claim is verified with interleaved `tools/benchcmp` runs (`make bench-ab`, `make bench-simd-tiers`, `make bench-incumbents`) and oracle/differential tests; no speculative optimizations without measured wins.

---

## 2. Remaining Gaps & Opportunities (Empirical Baseline at `cfce2035`)

### 2.1 Correctness & Verification Gaps
| # | Area | Current State at `cfce2035` | Risk / Gap |
| --- | --- | --- | --- |
| C1 | **IBM GDA `decTest` conformance & full fuzz smoke** | `make check`, `make test-race`, `make oracle`, and float64 fuzzing passed; full `make conformance` and 16-target `make fuzz-smoke` have not been run since Waves 5–6 landed. | Post-Wave 5/6 regression check across the full decTest corpus and all 16 fuzz targets is still pending. |
| C2 | **Fuzz coverage for new Wave 5/6 codecs & parsers** | `binary.go`, Go 1.27 `encoding/json/v2`, `QuotedDecimal`, `core/text.ParsePrefix`, and `core/ball` Tier-1/Tier-2 parity have unit/randomized tests, but are not registered in `fuzz_test.go` / `Makefile` `FUZZ_TARGETS`. | New wire decoders and parsers should be continuously fuzzed by `make fuzz-smoke`. |
| C3 | **Live execution on AVX-512, `arm64` NEON, `386`, `js/wasm`** | All 6 platforms passed `go vet`; AVX2/AVX/SWAR/scalar/purego were tested live on Zen 3 (`5900XT`), but AVX-512 and NEON kernels have not yet executed on real AVX-512 / `arm64` hardware, nor `portable-results.sha256` live on `386` / `js/wasm`. | Subtle ISA-specific lane/mask bugs in AVX-512 or NEON can only be caught by executing the test suite on real hardware. |
| C4 | **Off-workspace `*big.Int` allocations in `chudnovskyPi`** | [core/ball/tier2_const.go](core/ball/tier2_const.go) (`chudnovskyPi`, used when `precBits > 4096`) allocates `*big.Int` binary-splitting nodes outside `Workspace.scratch`. | Tight `Budget{MaxAllocBytes}` / `BoundEvaluation` caps on >1,200-digit trig/$\pi$ calls do not pre-admit those `*big.Int` nodes. |

### 2.2 Remaining Performance Opportunities
| # | Benchmark / Workload | Current `decimal` (`cfce2035`) | Best Incumbent | Ratio / Gap | Root Cause & Actionable Fix |
| --- | --- | ---: | ---: | ---: | --- |
| P1 | `F9Transcendentals/{sin,cos,tan}-p300` (`B/op`, `allocs/op`) | `129,424 B` / `7 allocs` | `ericlagergren` `64–82 KB` | `1.58×–2.01×` `B/op` (while 1.5×–2.4× faster in `ns/op`) | `ballCertify` allocates a fresh `Workspace` per call and `reserveRaw` doubles capacity (`256 → 512 → ...` words) repeatedly instead of pre-sizing once from `precBits`. |
| P2 | `F10WideArith/quorem-wide` (`ns/op`) | `578 ns` | `ericlagergren` `510 ns` | `1.13×` | Only remaining arithmetic `ns/op` shortfall (excluding structural `BigInt` radix conversion); `intDivide` / `classifyIntDiv` / Burnikel–Ziegler threshold overhead in [integer_division.go](integer_division.go). |
| P3 | `F8Database/sqldecimal-compose` (`ns/op`) | `611 ns` | `apd` `576 ns` | `1.06×` | Minor ~35 ns gap in `SQLDecimal.Decompose` / `Decimal.Compose` / `scanDecomposer` ([sql.go](sql.go), [coefficient.go](coefficient.go)). |
| P4 | `F11IOSIMD/parse-34d` & `unmarshaljson-34d` (`ns/op`) | `17.7 ns` / `16.7 ns` | `shopspring` `311 ns` / `336 ns` | `0.06×` / `0.05×` (slightly over Cycle 1's ≤15 ns stretch target under load) | Can shave ~3–5 ns by dispatching unbroken ≥32-digit runs straight to `simd.Parse32Digits` and tightening the 20..38d dotted exit in [parse.go](parse.go) / [json.go](json.go). |
| P5 | `F2Aggregate/mixed1000` & `F12/sum-mixedscale-1k` (`ns/op`) | `5.10 µs` / `2.09 µs` | `govalues` `7.95 µs` / `2.34 µs` | Already winning (`0.64×` / `0.89×`), but 5.6× slower than same-scale SIMD (`371 ns`) | Mixed-scale `Sum` falls back to scalar alignment per element; a 4/8-wide SIMD small-delta scaling pass (`\|Δe\| ≤ 4`) using `VPMULUDQ` / NEON `MulWidenLo` closes the gap. |
| P6 | `F10WideArith/{frombigint,bigint}-{500d,5000d}` (`ns/op`) | `903 ns` / `64.0 µs` (`FromBigInt`); `420 ns` / `33.0 µs` (`BigInt`) | `ericlagergren`/`shopspring` (O(1) `*big.Int` wrappers) | Structural base-$10^{18}$ vs base-$2^{64}$ radix conversion | O(1) parity is impossible without abandoning base-$10^{18}$ limbs, but tuning Schönhage split cutoffs and reusing power-of-$10^{18}$/$2^{64}$ trees in [core/limbs/radix.go](core/limbs/radix.go) can yield ~1.5×–2× speedup. |
| P7 | Quiet 10-round multi-ISA dominance table | 3 rounds on loaded Zen 3 (`p` marked `insufficient <10 samples`) | — | Statistical confidence & multi-ISA coverage | Run 10 interleaved rounds on quiet AMD EPYC (AVX-512) and GB10 (`arm64` NEON) and refresh [README.md](README.md). |

> **Explicitly Structural (Not Targeted)**: `F8Database/valuer-scan` (+32 B), `F8Database/null-roundtrip` (+48 B), `F11IOSIMD/format-fprintf` (+20 ns from 32 B value boxing vs 16 B), and `F12GCBatch/gc-slice-1m` (1.20 ms vs 0.72 ms) are inherent to a 32-byte arbitrary-precision `Decimal` with one `noscan` slow pointer compared to fixed-19-digit pointer-free 16-byte `govalues`. Workloads requiring 16-byte pointer-free density use `core/fixed.Dec64` / `core/fixed.NullDec64`.

---

## 3. Development Waves (Cycle 2)

### Wave 1 — Conformance, Expanded Fuzz Suite & `core/ball` Workspace/Chudnovsky Tightening
- **Goal**: Verify full post-Wave-7 conformance and fuzz robustness, register fuzz targets for all new Wave 5/6 codecs/parsers, eliminate off-workspace `*big.Int` allocations in `chudnovskyPi`, and halve high-precision `core/ball` memory allocations.
- **Included Items**: **C1**, **C2**, **C4**, **P1**.
- **Packages / Files Touched**: `core/ball/tier2_const.go`, `core/ball/ball.go`, `core/ball/oracle_test.go`, `elementary.go`, `elementary_test.go`, `fuzz_test.go`, `Makefile`.
- **Concrete Steps**:
  1. **Run & Fix `make conformance` + `make fuzz-smoke`**: Execute full IBM GDA `decTest` conformance (`make conformance`) and all 16 existing fuzz targets (`make fuzz-smoke FUZZ_TIME=20s`), fixing any edge case discovered.
  2. **Register Wave 5/6 Fuzz Targets**: Add `FuzzBinaryRoundtrip` (`Decimal` + `NullDecimal` + arbitrary corrupt bytes + budgeted `Context.UnmarshalBinary`), `FuzzJSONv2` (`MarshalJSONTo`/`UnmarshalJSONFrom`/`QuotedDecimal`/`NullQuotedDecimal`/whitespace), `FuzzParsePrefix` (`core/text.ParsePrefix` vs `ScanDecimal`), and `FuzzBallTranscendentals` (Tier-1 vs Tier-2 vs `math/big` oracle) to `fuzz_test.go` and `Makefile` `FUZZ_TARGETS` (keeping `TestFuzzCorpusPromotion` green).
  3. **Workspace-Backed `chudnovskyPi` (`core/ball/tier2_const.go`)**: Replace `*big.Int` binary-splitting nodes in `chudnovskyPi` with signed binary limbs allocated from `Workspace` (using `core/ball`'s existing `binMul` Karatsuba kernel and `ws.Charge` / `ws.Mark` / `ws.Release`), removing the `math/big` import from `core/ball/tier2_const.go` and ensuring `precBits > 4096` trig/$\pi$ calls obey `BoundEvaluation` and `MaxAllocBytes` strictly. Add a `TestChudnovskyPiBudgeted` test verifying `BoundEvaluation` holds past `4096` bits.
  4. **Exact Stage-1 `Workspace` Pre-Sizing (`elementary.go`)**: Compute tight stage-1 peak word capacity from `precBits` (and `extraBits` for trig reduction) in `ballCertify` and allocate `ball.NewWorkspace(initWords)` once (paying via `meter.admitObject` when budgeted) instead of growing `256 → 512 → 1024 → ...` repeatedly across 5–7 allocations.
- **Exit Gates**:
  - `make conformance` passes 100% of the IBM GDA `decTest` corpus.
  - `make fuzz-smoke FUZZ_TIME=20s` passes across all 20 fuzz targets (16 existing + 4 new) with 0 crashes/failures.
  - `core/ball` has **zero** `math/big` imports in non-test files (verify via `tools/checkdeps` / grep).
  - `BenchmarkF9Transcendentals/decimal/{sin,cos,tan}-p300`: **≤64 KB/op, ≤2 allocs/op** (down from `129 KB / 7 allocs`, beating `ericlagergren` on both `ns/op` AND `B/op`), and `exp/ln/atan-p100`: **≤2 allocs/op**.
  - `make check` and `make test-race` pass 100%.

---

### Wave 2 — Closing Final Arithmetic, SQL Compose & 34-Digit Parse Shortfalls
- **Goal**: Close the final two non-structural incumbent shortfalls (`quorem-wide`, `sqldecimal-compose`) and push 34-digit `Parse`/`UnmarshalJSON` comfortably below 15 ns/op.
- **Included Items**: **P2**, **P3**, **P4**.
- **Packages / Files Touched**: `integer_division.go`, `integer_division_test.go`, `sql.go`, `coefficient.go`, `parse.go`, `json.go`, `benchmarks/workloads/` (if adding `core/fixed` SQL rows).
- **Concrete Steps**:
  1. **Optimize `quorem-wide` (`integer_division.go`)**: CPU-profile `BenchmarkF10WideArith/decimal/quorem-wide`. Eliminate avoidable work in `classifyIntDiv`, `classifyCompareSignificands`, `intDivide`, and `pow10Mod` (e.g., stack-only fast path for ≤8-limb base-$10^{18}$ quotients/remainders, direct Knuth / Burnikel–Ziegler cutoff tuning, avoiding redundant digit-count or allocation checks on unbudgeted calls).
  2. **Optimize `sqldecimal-compose` (`sql.go`, `coefficient.go`)**: CPU/alloc-profile `BenchmarkF8Database/decimal/sqldecimal-compose`. Trim overhead in `SQLDecimal.Decompose` (fast 1-word/2-word big-endian emit without redundant checks), `Decimal.Compose` (inline 1..16B fast path), and `scanDecomposer` (minimize scratch/branch overhead).
  3. **Tighten 34-Digit `Parse` & `UnmarshalJSON` (`parse.go`, `json.go`)**: Profile `BenchmarkF11IOSIMD/decimal/parse-34d` and `unmarshaljson-34d`. Dispatch unbroken ≥32-digit runs straight into `simd.Parse32Digits` / `Parse32DigitsString`, trim branch/bounds-check overhead in `parseInlineWide`'s 20..38d dotted leaf, and verify zero regression on `F1Parse` (`money6`, `int19`, `big40`, `expform`).
- **Exit Gates**:
  - `BenchmarkF10WideArith/quorem-wide`: **≤450 ns/op** (beats `ericlagergren` `510 ns` by **≥1.13×**; down from `578 ns`).
  - `BenchmarkF8Database/sqldecimal-compose`: **≤540 ns/op** (beats `apd` `576 ns`; down from `611 ns`).
  - `BenchmarkF11IOSIMD/parse-34d`: **≤14.5 ns/op, 0 allocs**; `unmarshaljson-34d`: **≤15.5 ns/op, 0 allocs**.
  - `make oracle`, `make check`, and `make test-race` pass 100% with 0 mismatches.

---

### Wave 3 — Mixed-Scale SIMD Aggregation & Large Radix Conversion Tuning
- **Goal**: Vectorize common mixed-scale `Sum` workloads (`|Δe| ≤ 4`) across AVX-512/AVX2/AVX-128/NEON and accelerate large 500d–5,000d binary↔decimal radix conversions in `core/limbs`.
- **Included Items**: **P5**, **P6**.
- **Packages / Files Touched**: `internal/simd/arith_amd64.go`, `internal/simd/arith_arm64.go`, `internal/simd/arith_generic.go`, `internal/simd/arith_scalar.go`, `internal/simd/arith_test.go`, `sum.go`, `core/fixed/arith64.go`, `core/limbs/radix.go`, `core/limbs/limbs_test.go`.
- **Concrete Steps**:
  1. **Mixed-Scale Small-Delta SIMD `Sum` (`internal/simd` + `sum.go` + `core/fixed`)**:
     - Add `SumDecimalQuadsMixed(quads []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool)` and `SumDec64PairsMixed(pairs []uint64) (magLo, magHi uint64, minExp int32, neg bool, ok bool)` handling inputs whose exponents lie within a small window `minExp..minExp+4` (the dominant financial mixed-scale pattern: `0`, `-2`, `-4`) and whose scaled magnitudes stay within signed 63-bit/64-bit lanes.
     - Implement across AVX-512 (`Int64x8`/`Uint32x16`), AVX2 (`Int64x4`/`Uint32x8.MulWidenEven`), AVX-128, baseline arm64 NEON (`MulWidenLo`/`Int64x2`), and bit-identical scalar fallback; bail cleanly (`ok=false`) to the exact general path on any wider scale gap or lane overflow.
     - Wire into `Sum` (`sum.go`), `Context.Sum`, and `core/fixed.SumDec64`.
  2. **Accelerate Schönhage `FromWords64` / `ToWords64` (`core/limbs/radix.go`)**:
     - Profile `BenchmarkF10WideArith/decimal/{frombigint,bigint}-{500d,5000d}`.
     - Eliminate redundant power-of-$10^{18}$ / $2^{64}$ recomputation across recursive sibling splits by building a single bottom-up power ladder inside the pre-allocated arena (zero extra allocations), tune base-case schoolbook-vs-divide-and-conquer cutoffs for base-$10^{18}$ `uint64` limbs, and verify `FromWords64ArenaLimbs`/`ToWords64ArenaLimbs` cost bounds in `core/cost/interop.go` remain 100% sound.
- **Exit Gates**:
  - `BenchmarkF2Aggregate/mixed1000`: **≤3.0 µs/op, 0 allocs** (≥1.7× faster than 5.10 µs, ≥2.6× faster than `govalues`).
  - `BenchmarkF12GCBatch/sum-mixedscale-1k`: **≤1.1 µs/op, 0 allocs** (≥1.9× faster than 2.09 µs, ≥2.1× faster than `govalues`).
  - `BenchmarkF10WideArith/frombigint-5000d` & `bigint-5000d`: **≥1.5× speedup** over `64.0 µs` / `33.0 µs` with zero additional allocations and `TestEstimateIntegerConversionBound` passing 100%.
  - Differential parity tests across AVX-512/AVX2/AVX/NEON/scalar/`purego`, `make check`, `make test-race`, and `GOARCH=arm64 GOEXPERIMENT=simd go vet ./...` pass 100%.

---

### Wave 4 — Live Multi-ISA & 6-Platform Verification + Quiet 10-Round Competitive Sign-Off
- **Goal**: Execute every ISA tier (`AVX-512`, `AVX2`, `AVX-128`, `NEON`, `SWAR`, `purego`) and portability digest on real target hardware, run 10 interleaved quiet rounds against all 4 incumbents, and lock final verified benchmark numbers into `README.md`.
- **Included Items**: **C3**, **P7**.
- **Packages / Files Touched**: `README.md`, `CHANGELOG.md` (optional release notes), any ISA-specific bug fixes uncovered on live AVX-512 / NEON / `386` / `js/wasm`.
- **Concrete Steps**:
  1. **Live AVX-512 Verification & Benchmarks (Quiet AMD EPYC)**:
     - Provision a quiet AVX-512 `amd64` instance (e.g. AMD EPYC Zen 4/5 via `$VASTAI_PERSONAL_API_KEY`).
     - Run `make check`, `make test-race`, `make conformance`, `make oracle`, and `TestPortableResultDigest` (verifying AVX-512 active tier + AVX-512 vs AVX2 vs AVX vs SWAR differential tests pass 100% live).
     - Run `make bench-simd-tiers BENCH_COUNT=10` and `make bench-incumbents BENCH_COUNT=10`; confirm monotonic scaling `AVX-512 ≥ AVX2 ≥ AVX-128 ≥ SWAR` (0% regression at 6B..256B, ≥3×–8× over SWAR ≥256B) and statistically significant (`p < 0.001`) dominance across F1–F12.
  2. **Live `arm64` NEON Verification & Benchmarks (Quiet GB10 / `arm64`)**:
     - Run `make check`, `make test-race`, `TestPortableResultDigest`, `make bench-simd-tiers BENCH_COUNT=10`, and `make bench-incumbents BENCH_COUNT=10` on a quiet `linux/arm64` NEON host (GB10 or equivalent), confirming NEON beats or matches scalar at every length and leads incumbents across F1–F12.
  3. **Live 32-Bit (`linux/386`) & `js/wasm` Digest Execution**:
     - Execute `TestPortableResultDigest` live on `linux/386` (`GOARCH=386 GOEXPERIMENT=`) and `js/wasm` (`GOOS=js GOARCH=wasm GOEXPERIMENT=` with `go_js_wasm_exec` / Node) and confirm the SHA-256 matches `testdata/portable-results.sha256` bit-for-bit.
  4. **Final Documentation Lock-In**:
     - Update the F1–F12 benchmark table and multi-ISA summary in [README.md](README.md) with the quiet 10-round `amd64` (AVX-512) and `arm64` (NEON) medians and Mann–Whitney `p < 0.001` verdicts.
     - Re-run `make check` and `TestDocumentationCodeBlocksAreExamples` / `TestCorrectRoundingClaimsCiteReference` locally and clean `dist/`.
- **Exit Gates**:
  - Live tests pass 100% on `amd64` (AVX-512 + AVX2), `arm64` (NEON), `386`, and `js/wasm`, with bit-identical `testdata/portable-results.sha256` across all 6 targets and all build profiles (`simd`, scalar, `purego`).
  - `tools/benchcmp -dominance -ref decimal` on quiet 10-round EPYC (AVX-512) and GB10 (NEON) runs shows **zero non-structural shortfalls** across F1–F12 (`p < 0.001`), plus monotonic SIMD tier wins with 0% regression at short lengths.
  - `README.md` reflects the final quiet 10-round benchmark numbers and `make check` passes 100%.

---

## 4. Quick Wave Summary

| Wave | Focus | Key Exit Gates |
| --- | --- | --- |
| **Wave 1** | Conformance, expanded fuzzing, Workspace `chudnovskyPi`, `ballCertify` pre-sizing | `make conformance` + 20-target `fuzz-smoke` green; 0 `math/big` in `core/ball`; `sin/cos/tan-p300` ≤64 KB / ≤2 allocs |
| **Wave 2** | `quorem-wide`, `sqldecimal-compose`, 34-digit `Parse`/`UnmarshalJSON` | `quorem-wide` ≤450 ns; `sqldecimal-compose` ≤540 ns; `parse-34d` ≤14.5 ns / `unmarshaljson-34d` ≤15.5 ns (0 allocs) |
| **Wave 3** | Mixed-scale SIMD `Sum` & Schönhage `FromWords64`/`ToWords64` tuning | `F2/mixed1000` ≤3.0 µs; `F12/sum-mixedscale-1k` ≤1.1 µs; `frombigint/bigint-5000d` ≥1.5× faster |
| **Wave 4** | Live AVX-512 / NEON / `386` / `js/wasm` runs & 10-round quiet `README.md` sign-off | Bit-identical `portable-results.sha256` live across targets; 10-round `p < 0.001` dominance with 0 non-structural shortfalls |
