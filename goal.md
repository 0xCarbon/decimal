# `github.com/0xCarbon/decimal` — Next-Generation Engineering Plan (`goal.md`)

## 1. Executive Summary & Design Principles

`github.com/0xCarbon/decimal` already outperforms Go decimal incumbents (`shopspring/decimal`, `cockroachdb/apd`, `ericlagergren/decimal`, `govalues/decimal`) across 19-digit inline arithmetic, short parsing, and basic JSON. However, a 360-degree architectural, algorithmic, SIMD/ISA, empirical profiling, I/O, and UX/DX audit uncovered **direct incumbent shortfalls** (all 3 `database/sql` workloads, `Exp` at Decimal64, `Atan` at all precisions, `Div` at 100 digits), **severe structural performance cliffs** (3.9×–7.7× on 20–38 digit inline parsing/JSON, 15×–30× on >128-limb context multiplication, 25%–27% `GOEXPERIMENT=simd` regression at 256 digits caused by portable-SIMD stack spills, 32× zero-gap context add, and 2.7×–3.5× GC slice-scan overhead), and **high-friction monolith/API sprawl** (86 flat root files, 108 methods on `Decimal`, 0 `t.Parallel()` calls).

This document defines the **Top-10 Ranked Improvements** (giving strict priority to performance, led by transcendental overhaul, multi-ISA `simd/archsimd` vectorization, base-$10^{18}$ subquadratic kernels, and `noscan` memory layout) and organizes all 10 into **8 dependency-ordered Development Waves** (Wave 0 – Wave 7).

### Non-Negotiable Engineering Principles
1. **Performance-First, Greenfield v1 (No Legacy Shims)**: This is a greenfield v1 library — public API signatures, spec-level budget unit tariffs, internal memory layouts, limb radices, wire formats, and package boundaries may break cleanly to unlock order-of-magnitude speedups and zero-allocation workflows. Never leave legacy wrappers, deprecated shims, or dead code behind; delete or cleanly refactor superseded code in every wave.
2. **Zero Feature Shrinkage**: Every capability in the current feature set (exact finite decimal model, cohort preservation, all 8 rounding modes, GDA conditions/traps/guards, pre-allocation budgets & estimators, all 19 correctly rounded algebraic/transcendental functions [`Sqrt`, `Pow(int32)`, plus 17 adaptive elementary/trig/hyperbolic functions], display/fmt verbs, JSON/SQL/binary/float64/big.Int/big.Rat interop, cross-platform bit-identical determinism, stdlib-only `CGO_ENABLED=0` dependency policy) **must be preserved 100%** (see [Section 6: Zero-Shrinkage Feature Parity Matrix](#6-zero-shrinkage-feature-parity-matrix)).
3. **Aggressive Multi-ISA `GOEXPERIMENT=simd` + Direct `simd/archsimd` by Default**:
   - Keep `Makefile:8-9` defaulting to **`GOEXPERIMENT ?= simd`** across all build/test/bench workflows (adding `bench-simd-tiers`), while preserving full scalar-profile (`GOEXPERIMENT=`) parity verification in CI.
   - **Why direct `simd/archsimd` instead of the portable `simd` package** (replacing current `digits_simd.go`):
     1. Go 1.27.5 `GOEXPERIMENT=simd go doc simd` explicitly documents compiler bugs in the portable `simd` package (`BUG: Calls won't work`, `BUG: SIMD-dependent var initializers don't work`).
     2. Portable `simd` falls back to pure-Go emulation on non-accelerated architectures, which is slower than our hand-tuned SWAR/scalar paths.
     3. Portable `simd` omits hardware permute/rotate/interleave/FMA-lane intrinsics (`VPRORVD`, `VPERMI2Q`, `InterleaveLoGrouped`, `VINSERTI128`, `VMLA`) and horizontal `ToBits()`/`IsZero()`, whereas `simd/archsimd` gives direct access to the ISA instructions required for high-throughput parsing, formatting, scanning, and limb/columnar arithmetic.
   - Use **single-binary runtime CPU-feature multiversioning** inside `internal/simd` via direct branch-predicted tiered dispatch (`archsimd.X86.AVX512()` [guarantees `AVX512F+CD+BW+DQ+VL`] → `archsimd.X86.AVX2()` → `archsimd.X86.AVX()` [128-bit VEX; pre-AVX falls back cleanly to SWAR] → scalar SWAR on `amd64`; baseline 128-bit NEON on `arm64`; scalar fallback elsewhere). Every `archsimd.X86.*()` call is an inlineable read-only boolean check — **zero `init()`, zero mutable globals, zero indirect calls**, keeping `tools/checkstate` 100% green and allowing one host to differential-test all lower tiers bit-for-bit against scalar.
4. **Binary Size Is NOT a Constraint**: Do **not** sacrifice runtime speed, multi-versioned SIMD ISA tiers, loop unrolling, or generous precomputed lookup tables (Tang/Gal transcendental tables, power-of-2 padded `pow10`/reciprocal tables, 2/4-digit ASCII formatting LUTs, uncompressed `float64DyadicLimbs` tables) to save binary size.
5. **Clean 3-Tier Package Philosophy (`root` + `core/` + `internal/`)**:
   - **Root `decimal`**: Slim, ergonomic everyday public facade.
   - **`core/`**: Reusable, documented, stdlib-only low-level building blocks for power users (SQL/DB drivers like `pgx/v5`, Arrow/Parquet codecs, columnar/order-book engines, custom correctly rounded special-function authors).
   - **`internal/`**: Strictly private implementation details with zero external reuse value (build-tagged `simd/archsimd` multi-ISA kernels, generated lookup tables, unsafe/purego helpers, internal tariff plumbing, JSON unescaper, test helpers).
6. **Surgical `unsafe` with `purego` Fallback**: Permit narrowly scoped, audited `unsafe` (`unsafe.Slice` for single-alloc `noscan` slow limbs, `unsafe.StringData` for zero-copy string SIMD, `unsafe.Sizeof` to remove `reflect` from `cost.go`) strictly inside `internal/unsafeutil`, paired with a `//go:build purego` zero-`unsafe` twin tested in CI.
7. **Dual-Architecture Quiet-Hardware Empirical Verification**: Because local workstations are noisy and lack both AVX-512 and ARM64 hardware, all decisive multi-ISA and incumbent A/B benchmarks (`tools/benchcmp -dominance`) are executed on quiet, pinned **AMD EPYC (`linux/amd64`, AVX-512)** and **GB10 (`linux/arm64`, NEON)** instances provisioned via the `$VASTAI_PERSONAL_API_KEY` environment variable (read strictly from env at runtime — never printed, logged, hardcoded, or committed).

---

## 2. Empirical Baseline & Competitive Gaps

Baseline measured on `go1.27.1 linux/amd64`, AMD Ryzen 9 5900XT (AVX2/BMI2/ADX), `CGO_ENABLED=0`, `GOEXPERIMENT=simd` vs scalar.

### 2.1 Official Incumbent Shortfalls & Hidden Losses

| Workload | `decimal` (Current) | Fastest Incumbent | Gap / Verdict | Root Cause |
| --- | ---: | ---: | --- | --- |
| `F8Database/valuer-scan` | 579 B/op (864 ns) | `govalues`: 547 B/op (886 ns) | **1.06× B/op SHORTFALL** (+32B) | 32B `Decimal` vs 16B `govalues` boxed twice (`any` + `&out`) |
| `F8Database/sqldecimal-compose` | 523 B/op, 14a (722 ns) | `apd`: 495 B/op, 13a (725 ns) | **1.06× B/op, +1 alloc SHORTFALL** | Value-shaped `SQLDecimal{d}` boxes 32B vs `apd` `&values[i]` |
| `F8Database/null-roundtrip` | 864 ns, 594 B/op | `govalues`: 805 ns, 546 B/op | **1.07× ns, 1.09× B/op SHORTFALL** | 40B→48B scannable `NullDecimal` vs 24B `noscan` `govalues` |
| `Exp` (`p=16`, Decimal64) | 8,549 ns (6,144 B / 1a) | `eric`: 7,039 ns; `apd`: 7,384 ns; `govalues`: 7,535 ns | **LOSES TO ALL 3** (1.13–1.21× slower, 2.3–3.4× B) | Unconditional 6.1 KB heap arena + `[lo,hi]` base-10⁹ eval |
| `Atan` (`p=16 / 34 / 100`) | 35.4 / 49.4 / 129.5 µs | `eric`: 23.5 / 45.5 / 104.6 µs | **LOSES 1.09×–1.51× at all precisions** | 4× blowup in `alternatingSeries` + fixed 2-step halving |
| `DivWithContext` (`p=100`) | 341.2 ns (112 B / 2a) | `eric`: 114.0 ns; `apd`: 230.2 ns | **LOSES 2.99× to `eric`, 1.48× to `apd`** | O(n²) base-10⁹ `divideLimbs` + 2-alloc `slowCoefficient` |

### 2.2 Internal Structural Cliffs & GC Overhead

| Category | Measured Baseline | Structural Bottleneck |
| --- | --- | --- |
| **`GOEXPERIMENT=simd` regression** | `digits256`: **238.9 ns (simd) vs 188.8 ns (scalar, -26.5%)**; `integer256`: **-24.9%**; `digits6`/`19`: **-12–14%** | Portable `simd.Mask8s` lacks `ToBits()`/`IsZero()`, so `digits_simd.go:48-52` spills `Y3` to stack (`VMOVDQU lanes(SP)`) + scalar loop (store-to-load stall) + ~25 NOP pads; `digits.go:18` locks `string` out of SIMD |
| **19→20 digit `Parse` cliff** | 11.59 ns (19d) → **45.29 ns (22d, 3.91×)** → 35.69 ns (34d) | `parseInline` (`parse.go:104`) caps at `uint64` (19d, `len≤30`), fails at digit 20, restarts 2-pass `parseGeneral` |
| **19→20 digit `UnmarshalJSON` cliff** | 11.78 ns (19d) → **90.53 ns (22d, 7.69×)** → 60.16 ns (34d) | **6 passes** over input via repeated `parseJSONBareInline` / `parseInline` / `jsonNumber` / `scanDecimal` retries (`json.go:29,184,156`) |
| **`AppendText` financial-scale cliff** | `12345.67` 9.46 ns → `$1M+` 14.48 ns (**+53%**), `e=-4` 15.03 ns (**+59%**), `e=-8` 14.22 ns (**+50%**) | SWAR fast path restricted to `w < 1e8` and `e ∈ {0,-1,-2,-3}` (`text.go:43-72`) |
| **`Decimal.Format` (`fmt.Formatter`)** | **179.5 ns/op, 56 B/op, 3 allocs/op** | Allocates heap `string` via `Text`/`Fixed`/`Scientific` before `io.WriteString` (`display.go:1124-1191`) |
| **`ContextAddGap` zero/far add** | **148–196 ns/op** (`1E+40 + 0`, `1.5 + 0E-40`) vs 4.6 ns `add19` (**32×**) | 95.8% CPU in `contextAddSubGeneral` — missing inline zero/far-gap shortcut |
| **`ContextArithmetic` d128** | `add-d128` 53.1 ns, `mul-d128` 55.0 ns vs 4.6 ns raw (**12×**) | `contextRoundWide` 43.7% CPU (`wide256.digits`/`divPow10`) + 48B `Context` value copies |
| **>128-limb `MulWithContext` cliff** | ~15×–30× cliff above 128 limbs (~1,152 digits) | `contextRunStream` (`context_arithmetic_stream.go:238`) runs **3 scalar base-10⁹ O(n²) passes** |
| **`Sqrt` slow cliff & `Pow` d128** | `Sqrt`: 100 ns (p34) → **2,087 ns (p100, 20.8×)**; `sqrt/601p300` 10.4 µs (**84.2% `divideLimbs`**); `pow365-d128` 2.19 µs | Full-precision base-10⁹ `divideLimbs` every Newton step; dual base-10⁹ `powTruncPower` |
| **GC slice scan (`2M` elements)** | `[]Decimal` **1.287 ms** (`[]ptrFirst32` 1.369 ms) vs `[]noscan32` **0.470 ms** / `[]govalues` **0.365 ms** (**2.7×–3.5×**) | Any pointer field forces GC mark scanning of the slice bitmap; only `noscan` value types avoid slice scans |
| **2-alloc slow penalty (>81 digits)** | 2 heap allocs + 36B dead waste on every value >81 digits | `slowCoefficient` (`decimal.go:83`) embeds `small [9]uint32` alongside `limbs []uint32` self-pointer |

---

## 3. Target Repository Organization (`root` + `core/` + `internal/`)

All 86 flat `.go` files (74.2K LOC) are reorganized into a strict **3-tier acyclic DAG** within the single stdlib-only module `github.com/0xCarbon/decimal`:

```text
github.com/0xCarbon/decimal
├── decimal (root)          # Slim ergonomic facade; imports core/* and internal/*
│   ├── decimal.go, key.go, context.go, session.go, accumulator.go
│   ├── arithmetic.go, rounding.go, division.go, integer_division.go, fma.go, sum.go
│   ├── sqrt.go, pow.go, pow_decimal.go, elementary.go (direct per-op drivers over core/ball)
│   ├── parse.go, text.go, display.go, encoding.go, json.go, sql.go, float64.go
│   ├── integer.go, rational.go, coefficient.go, errors.go, doc.go (incl. ShapeOfSum)
│   └── *_test.go (incl. doc_test.go, policy_test.go, export_test.go)
│
├── core/                   # Public, documented, reusable power-user primitives (NEVER imports root)
│   ├── core/fixed          # Pointer-free noscan Dec64 (16B) & Dec128 (24B) + SIMD batch Sum/Add/Sub/Cmp
│   ├── core/arith          # Uint128, Uint256, Pow10, Möller-Granlund DivPow10, Digits10, TrailingZeros10, RoundingMode, ContextSpec, RoundPolicy/HalfClass
│   ├── core/limbs          # Alloc-free base-10^18 uint64 limb kernels (Add/Sub/Comba/Karatsuba/Toom3/Sqr/BZ-Div/SqrtRem/Radix/Base10^4/TwosComplement/Int128)
│   ├── core/ball           # Certified base-2^64 midpoint-radius Ball engine, Workspace, Exp/Ln/Sin/Cos/Atan/Sqrt, Pi/Ln2/Ln10
│   ├── core/text           # Generic SWAR/SIMD DigitSpan/ZeroSpan, ScanDecimal, 128-bit ParsePrefix, SWAR/SIMD Format, compact binary wire codec
│   └── core/cost           # Budget, BudgetAxis, Shape, SumShape, Cost, EvaluationBound, and 32 Estimate* functions (takes core/arith.ContextSpec & RoundingMode)
│
├── internal/               # Strictly 100% private implementation details (NEVER imports root or core/*)
│   ├── internal/simd       # Multi-ISA simd/archsimd kernels + zero-init branch-predicted CPU dispatch + scalar fallbacks:
│   │                       #   dispatch_amd64.go, scan_amd64.go, arith_amd64.go (AVX-512 / AVX2 / AVX-128 / SWAR)
│   │                       #   scan_arm64.go, arith_arm64.go (NEON 128-bit)
│   │                       #   scan_scalar.go, arith_scalar.go (bit-identical SWAR/scalar twins)
│   ├── internal/unsafeutil # Audited unsafe helpers (Slice, StringBytes, Sizeof) + //go:build purego zero-unsafe twin
│   ├── internal/tables     # Generous uncompressed float64_table.go, Tang/Gal p<=34 elementary tables, pow10 & constant caches
│   ├── internal/tariff     # Budget fuel ledger, portable addressability guards, size-class constants, test seams
│   ├── internal/codec      # RFC 8259 quoted-string unescaper, displayPlan/displaySink chunk staging, formatSpaces
│   └── internal/testutil   # Strictly stdlib-only math/big oracle & test-vector helpers (0 imports of root or core/*)
│
├── benchmarks/             # Shared benchmarks/workloads package + F1–F12 portfolio (no sed sync.sh)
│   ├── workloads/          # Shared workload datasets & math/big accuracy oracles
│   └── incumbents/         # Separate module importing benchmarks/workloads
└── tools/                  # checkdeps, checkstate, dectestconv, oracle, benchcmp, float64table
```

### Dependency & Boundary Enforcement Rules
1. **Acyclic DAG**: `root` → `core/*` → `internal/*`. `core/*` packages may depend on lower `core/*` packages (`core/ball` → `core/limbs` → `core/arith`; `core/fixed` → `core/arith`; `core/text` → `core/arith`; `core/cost` → `core/arith`) and `internal/*`, **never** on root `decimal`. `internal/*` **never** imports `core/*` or root `decimal`.
2. **Zero Third-Party Dependencies**: `tools/checkdeps` enforces stdlib-only imports across root, `core/...`, `internal/...`, `tools/...`, and `benchmarks/...`.
3. **Encapsulated `simd/archsimd` & `unsafe`**:
   - `simd/archsimd` is permitted **only** inside `internal/simd` (zero `archsimd` vector types ever leak into `core/*` or root `decimal` public APIs).
   - `unsafe` is permitted **only** inside `internal/unsafeutil` (which ships a build-verified `//go:build purego` twin).
   - `tools/checkstate` audits `./...` with **zero mutable package state and zero `init()`** (direct branch-predicted `archsimd.X86.*()` checks require no mutable dispatch table).
4. **Clean Root Type Aliases (Zero Alias-Method Errors & Zero Import Cycles)**:
   - Root `decimal` re-exports pure data/enum types via Go type aliases: `RoundingMode = arith.RoundingMode`, `Budget = cost.Budget`, `BudgetAxis = cost.BudgetAxis`, `Shape = cost.Shape`, `SumShape = cost.SumShape`, `Cost = cost.Cost`, `EvaluationBound = cost.EvaluationBound` — no root methods are declared on any alias (all budgeted ops live uniformly on root `Context`, e.g., `BudgetContext(b).ParseJSON(raw)`).
   - `core/cost.Estimate*` accepts `arith.ContextSpec` (produced by `ctx.Spec()`) and `arith.RoundingMode`, preventing any `core/cost → decimal` import cycle; `ShapeOfSum(values ...Decimal) cost.SumShape` stays in root `decimal`.
   - `ValidRepresentationForTest` lives in root's `export_test.go` (test-only), keeping `internal/testutil` 100% stdlib-only.
5. **Cross-Package Inlining**: Leaf helpers in `core/arith` and `core/text` stay `<80` Go inline cost so cross-package calls inline with zero call overhead.

---

## 4. Top-10 Ranked Improvements

Ranked strictly **#1 through #10** with clear priority given to empirical performance impact, followed by performance-enabling architecture, UX, and DX.

---

### #1. Transcendental Engine Overhaul: Binary-Radix Ball Arithmetic (`core/ball`), Zero-Alloc `p ≤ 34` Tang/Gal Fast Path & Subquadratic Convergence
- **Category / Priority**: Performance — **P0 (Highest Impact)**
- **Problem & Empirical Evidence**:
  - `decimal` **loses to all 3 incumbents on `Exp/p16`** (8,549 ns / 6,144 B vs `eric` 7,039 ns, `apd` 7,384 ns, `govalues` 7,535 ns) and **loses to `ericlagergren` on `Atan` at every precision** (`p=16`: 35.4 µs vs 23.5 µs [1.51×]; `p=34`: 49.4 µs vs 45.5 µs; `p=100`: 129.5 µs vs 104.6 µs).
  - Unconditional over-sized heap arenas (`exp.go:100-102,135-156`, `enclosure.go:115-138`) allocate 5.4–16.5 KB per call even at Decimal32/64/128, and `pr.ln.zeros` (`exp.go:146`) inflates all 32–64 buffers uniformly.
  - Endpoint `[lo, hi]` interval evaluation runs every kernel **2×–8× redundantly** (`elementary.go:349-350,529-551`, `trigonometric.go:37-139,438-451,495-502,629-678`, `hyperbolic.go:66-82`, `pow_decimal.go:783-798`).
  - Inner loops execute base-$10^9$ `uint32` arithmetic with `% 10^9` / `/ 10^9`, $O(L^2)$ Knuth division (`enclosure.go:451-483`), and $O(P^2)$ Machin/Taylor/atanh series (unhalved `sin`/`cos`, fixed 2-step `atan`, un-tabled `ln` at 1.29 digits/term).
  - `PowDecimalWithContext(±0.5, ctx)` falls through to `exp(0.5 * ln(x))` instead of `Sqrt` (**50×–200× slower**) and allocates 3–4 arenas before filtering non-powers (`pow_decimal.go:79,478,702`).
  - Central `evalKind` switch in `(*evaluator).stage` (`exp.go:171`) adds indirect dispatch overhead and hurts i-cache locality.
- **Proposed Breaking Redesign**:
  1. **Tier-1 Zero-Alloc `p ≤ 34` Fast Path (`internal/tables` + `core/ball`)**: Stack-only 128-bit (`p ≤ 16`) & 256-bit (`17 ≤ p ≤ 34`) binary fixed-point evaluators backed by generous Tang/Gal accurate lookup tables (128–256 entries for $2^{k/128}$, $\ln(1+k/128)$, $\sin/\cos(k\pi/256)$ — binary size is not a constraint!) + minimax/Taylor polynomials with compile-time certified error bounds ($<2^{-100}$ / $<2^{-210}$). Falls back to Tier-2 only on Table Maker's Dilemma near-halfway inputs ($<10^{-10}$ probability).
  2. **Tier-2 Certified Binary-Radix Ball Engine (`core/ball`)**: Replace `[lo, hi]` base-$10^9$ `evalNum` with Arb-style `Ball{mid []uint64 (base 2^64), exp int64, radMant uint32, radExp int64}` + stack `[256]uint64` scratch (~200 digits zero-alloc) + reusable `Workspace` arena with exact per-buffer sizing. Compute each kernel **once** on `mid` with $O(1)$ upward-rounded radius propagation; convert `Decimal ↔ binary` once at entry/exit.
  3. **Subquadratic & Fast-Convergence Algorithms**: Binary-splitting Chudnovsky for $\pi$ and binary-splitting/AGM for $\ln 2, \ln 10$ (cached per `Workspace`, plus generous precomputed tables up to 2,000+ digits in `internal/tables`); 8-bit table reduction for `ln` switching to **AGM** ($\ln x = \frac{\pi}{2\,\text{AGM}(1,4/s)}$) above ~500 digits; adaptive argument halving + Paterson-Stockmeyer / binary splitting + dedicated squaring for `exp`/`sin`/`cos`/`sinh`/`cosh`; adaptive half-angle reduction for `atan`; single-pass `sinCos` for `tan` and `exp(2a)` for `tanh`; Newton reciprocal & inverse-sqrt replacing Knuth `div`.
  4. **`PowDecimal` Shortcuts**: Dispatch $y = \pm 0.5$ to `Sqrt` / `1/Sqrt`, inline 1–2 word `exponentNumerator`, add $O(1)$ modular power-residue prefilter ($\bmod 64,9,5,7,11,13$) before `intRoot`, and seed `intRoot` with `math.Pow`.
  5. **Direct Per-Function Drivers**: Replace the monolithic `evalKind` switch (`exp.go:171`) with direct per-function certifying drivers for lower dispatch overhead and tighter instruction-cache locality.
- **Expected Quantitative Impact**: **20×–100× speedup & 0 B/op (0 allocs)** on Decimal32/64/128 transcendentals (`Exp/p16` 8.55 µs → **<250 ns**, beating all 3 incumbents by >25×; `Atan/p16` 35.4 µs → **<500 ns**); **50×–200× faster `PowDecimal(0.5)`**; **4×–100× faster** at 100–10,000 digits.
- **Breaking-Change Surface**: Internal `evaluator`/`evalNum` replaced by `core/ball`; `EvaluationUnits` numerical tariffs change under unified `Budget` (Item #9).
- **Feature-Parity Guarantee**: 100% of all 19 algebraic/transcendental functions (`Sqrt`, `Pow(int32)`, plus all 17 adaptive elementary/trig/hyperbolic functions) preserve exact-or-refuse semantics, mathematically certified enclosures, GDA round-once correct rounding in all 8 modes, guards, traps, exact-case cohorts, and uncapped Ziv doubling.
- **Wave Assignment**: **Wave 5**.

---

### #2. Multi-ISA `GOEXPERIMENT=simd` + `simd/archsimd` Vectorization Engine (`internal/simd`): Runtime AVX-512 / AVX2 / AVX-128 / NEON Dispatch
- **Category / Priority**: Performance & Hardware Exploitation — **P0**
- **Problem & Empirical Evidence**:
  - Current `digits_simd.go` uses Go 1.27.5's portable `simd` package, which **regresses 24.9%–26.5% at 256 digits** (`digits256`: 238.9 ns simd vs 188.8 ns scalar; `integer256`: 209.2 vs 167.5 ns) and 12–14% at 6–19 digits. Portable `simd` is structurally unsuitable here for three verified reasons: (1) `GOEXPERIMENT=simd go doc simd` explicitly documents compiler bugs (`BUG: Calls won't work`, `BUG: SIMD-dependent var initializers don't work`); (2) portable `simd` falls back to pure-Go emulation on non-accelerated architectures, which is slower than our hand-tuned SWAR/scalar paths; and (3) portable `simd` lacks hardware permute/rotate/interleave/FMA-lane intrinsics (`VPRORVD`, `VPERMI2Q`, `InterleaveLoGrouped`, `VINSERTI128`, `VMLA`) as well as horizontal `ToBits()`/`IsZero()`, forcing `digits_simd.go:48-52` to spill `Y3` to stack (`VMOVDQU lanes(SP)`) + scalar reload loops (store-to-load stall) + ~25 NOP pads, while `digits.go:18` (`any(s).([]byte)`) locks `string` and `~[]byte` out of SIMD completely.
  - Meanwhile, Go 1.27.5's `simd/archsimd` exposes direct ISA intrinsics across `amd64` (128-bit VEX `AVX`, 256-bit `AVX2`, 512-bit `AVX512` [F+CD+BW+DQ+VL]), `arm64` (baseline 128-bit NEON), and `wasm` (128-bit), plus inlineable runtime CPU predicates (`archsimd.X86.AVX512()`, `AVX2()`, `AVX()`, `FMA()`, `AVX512VBMI()`, `AVX512VBMI2()`, `AVX512VNNI()`, `ARM64.PMULL()`), yet the library uses **none** of them for scanning, ASCII↔binary parsing/formatting, batch/columnar `Sum`, or multi-limb arithmetic.
- **Proposed Breaking Redesign**:
  1. **Single-Binary Multi-ISA Runtime Dispatch (`internal/simd`)**:
     - Keep `Makefile:8-9` defaulting to `GOEXPERIMENT ?= simd` (with full scalar parity tested via `GOEXPERIMENT=`).
     - Compile AVX-512 (512-bit), AVX2 (256-bit), AVX (128-bit VEX), and scalar SWAR kernels into the **same `amd64` binary**, selecting the widest supported CPU tier via direct branch-predicted `if archsimd.X86.AVX512() { ... } else if archsimd.X86.AVX2() { ... } else if archsimd.X86.AVX() { ... } else { scalar(...) }` (zero `init()`, zero mutable state, zero indirect call overhead; pre-AVX CPUs fall back cleanly to SWAR). Compile baseline 128-bit NEON kernels for `arm64` (`//go:build goexperiment.simd && arm64`, no runtime guard needed) and clean 5-op SWAR/scalar twins for `!goexperiment.simd` and other targets.
  2. **Zero-Spill Scanning & Structural Delimiter Kernels (`scan_amd64.go`, `scan_arm64.go`)**:
     - **`DigitSpan` & `ZeroSpan`** on both `[]byte` and `string` (zero-copy via `internal/unsafeutil.StringBytes`):
       - **amd64**: `v := LoadUint8x32(b[i:]).Sub(zero)` (or `Uint8x64` on AVX-512) → `if m := v.Greater(nine).ToBits(); m != 0 { return i + bits.TrailingZeros32(m) }` (`VPCMPGTB`+`VPMOVMSKB`+`TZCNT`, zero stack spill, exact byte index down to 16B/32B; 4× unrolled `Max` + `IsZero()` [`VPTEST`] for long ≥256B spans).
       - **arm64 NEON**: `if v.ReduceMax() > 9` (`UMAXV`, 1 insn, zero spill) → `v.Greater(nine).ToInt8x16().ReshapeToUint64s().GetElem(0|1)` + `TrailingZeros64 >> 3`.
     - **Delimiter / JSON-Quote / Escape Scanner**: Single-pass `Equal('.') | Equal('e') | Equal('E') | Equal('"') | Equal('\\')` with `.ToBits()` locates `.`, exponent, or JSON escape/closing quote at 32–64 bytes/iter.
  3. **SIMD 16/32-Digit ASCII → Binary Parsing**:
     - **amd64**: `v := LoadUint8x32(b).Sub(zero)` → validate `v.Greater(nine).ToBits() == 0` → `t1 := v.DotProductPairsSaturated(mul10_1)` (`VPMADDUBSW`: 32 digits → 16 two-digit `int16`s) → `t2 := t1.DotProductPairs(mul100_1)` (`VPMADDWD`: 16 → 8 four-digit `int32`s) → combine pairs by `10000` into two 16-digit `uint64`s in ~8 vector instructions!
     - **arm64 NEON**: `ConcatEven`/`ConcatOdd` + `MulAdd` (10×) → `MulWidenLo` (100×) → `Uint32x4` (16 digits/vector).
  4. **SIMD 16/32-Digit Binary → ASCII Formatting & Trailing-Zero Strip**:
     - Split `uint64` / base-$10^{18}$ limb into 4-digit chunks, run 2 vectorized reciprocal-divide steps with `Uint16x16.MulHigh(magic100)` / `MulHigh(magic10)` (`VPMULHUW`) + `Mul` + `Sub` + `Add('0')` + `PermuteOrZero` (`VPSHUFB`) → **16 digits to ASCII in ~10 AVX2 instructions**; reverse trailing-zero strip via `Equal('0').ToBits()` + `bits.LeadingZeros32/64`.
  5. **Vectorized Batch/Columnar & Multi-Limb Arithmetic (`arith_amd64.go`, `arith_arm64.go`)**:
     - **Same-Scale & Mixed-Scale `Sum` / Batch `core/fixed.Dec64` Ops**: 8-wide `Int64x8.Add` (AVX-512), 4-wide `Int64x4.Add` (AVX2), 2-wide `Int64x2.Add` (NEON) with overflow-mask checks; 4-wide `Uint32x8.MulWidenEven` (`VPMULUDQ`) scaling for mixed-scale `F2Aggregate`.
     - **4-Wide Multi-Limb Multiply-Accumulate & Limb Add/Sub/Compare**: `Uint32x8.MulWidenEven → Uint64x4` (`VPMULUDQ`) computes 4 full 32×32→64 limb products per instruction with deferred carry normalization; `Uint64x4`/`Uint64x8` `Add`/`Sub`/`GreaterEqual(base).ToBits()` accelerates large limb add/sub/compare and Karatsuba recombination.
- **Expected Quantitative Impact**: **Eliminates the 25–27% SIMD regression** and turns 256B+ `DigitSpan`/`ZeroSpan` into **3×–8× over SWAR** (on both `string` and `[]byte`); **3×–5× faster** 16–38 digit & slow-limb parsing; **2×–4× faster** 10–38 digit & slow formatting; **3×–6× faster** columnar/same-scale `Sum` & batch `core/fixed` ops; **1.5×–3× faster** multi-limb add/sub/mulSmall/recombination.
- **Breaking-Change Surface**: Removes `tools/checkdeps` `archsimd` ban **only** for `internal/simd`; defaults `Makefile` to `GOEXPERIMENT=simd` (plain `go build` without `GOEXPERIMENT=simd` continues to compile cleanly using bit-identical scalar twins).
- **Feature-Parity Guarantee**: Every `internal/simd` kernel is pinned bit-for-bit against its scalar twin in CI (`simd` vs `scalar` vs `purego`) and `testdata/portable-results.sha256` across `amd64`, `arm64`, `386`, and `js/wasm`.
- **Wave Assignment**: **Wave 1** (scaffolding & policy), **Wave 4** (arithmetic/batch/limb SIMD kernels), **Wave 6** (scan/parse/format SIMD kernels).

---

### #3. Native Base-$10^{18}$ `uint64` Slow Limbs, Cross-Arch Subquadratic Multiply/Squaring/Division/Sqrt/Pow & Radix Conversions (`core/limbs`)
- **Category / Priority**: Performance — **P0**
- **Problem & Empirical Evidence**:
  - `DivWithContext` (`p=100`) takes **341.2 ns**, losing **2.99× to `ericlagergren`** (114.0 ns) and **1.48× to `apd`** (230.2 ns); `divideLimbs` consumes 42.1% CPU at `p=100` and **84.2% CPU in `MulFamily/sqrt/601p300`** (10.4 µs; `Sqrt/p100` suffers a **20.8× cliff** from 100 ns → 2,087 ns).
  - Base-$10^9$ `uint32` slow storage causes pack/unpack overhead in `multiply.go` and `coefficient.go`, doubles iteration counts in `Add`/`Sub`/`Compare`/`Quantize`/`Sum`/`Reduce`, and quadruples division inner-loop iterations.
  - `multiply.go:14` hardcodes `pairedMultiplyKernel = runtime.GOARCH == "amd64"`, locking **`arm64` (Apple Silicon, Graviton), `riscv64`, `ppc64le`, `s390x` onto scalar O(n²) base-$10^9$ multiply**.
  - Karatsuba caps at 512 pairs (~9,216 digits, `multiply.go:508`), `fillMultiplyWideRect` (`multiply.go:466-468`) allocates **33 KB on the stack**, Comba inner loops emit 2 bounds checks + non-fused `t1 += hi + c` (`multiply.go:128,131,156,159`), and there is no dedicated squaring kernel (`fillSquare`).
  - `sqrtContextInline` (`sqrt.go:521`) rejects `k < 0`; `powContext` (`pow.go:989`) disables inline fast path for budgeted calls and all negative powers (`n <= -2`); `pow365-d128` takes 2,188 ns (75% in dual base-$10^9$ `powTruncPower` + 124-iter `powLog2`).
  - `FromBigInt` (>128 limbs, `integer.go:479`) and `BigInt` (all sizes, `integer.go:844`) are $O(n^2)$; `FromRat`/`Rat` inline paths (`rational.go:38,1026`) stop at 64 bits (missing Decimal128), run 32× single-5 `QuoRem`, and `ratGeneral` allocates an extra `Decimal` via `QuantizeWithContext`.
- **Proposed Breaking Redesign**:
  1. **Native Base-$10^{18}$ `uint64` Limbs (`core/limbs`)**: Replace base-$10^9$ `uint32` slow storage across all arithmetic/comparison/quantize/sum/interchange files with little-endian base-$10^{18}$ `uint64` limbs (`a+b+c < 2·10^18 < 2^61` fits signed `int64`). Halve `coefficientView` inline buffer to `[3]uint64`.
  2. **Cross-Arch Multiply, Squaring, Karatsuba & Toom-3**: Enable base-$10^{18}$ Comba/Karatsuba on all 64-bit architectures (`amd64`, `arm64`, `ppc64le`, `riscv64`, `s390x`); fuse `bits.Add64` (`ADDQ`+`ADCQ`) & eliminate Comba BCE; cap stack scratch at ~4 KB and use workspace/heap Karatsuba (>256 limbs) + **Toom-3** (>~300 limbs / ~5,400 digits); add symmetric **`fillSquare`**; integrate Item #2's `VPMULUDQ` 4-wide limb MAC and SIMD recombination.
  3. **Reciprocal Knuth-D & Burnikel–Ziegler Division**: Rewrite `divideLimbs` in base-$10^{18}$ `uint64` with precomputed **Möller–Granlund 2-by-1 reciprocal** (4-cycle `MULQ` vs 35–90 cycle `DIVQ`), dropping redundant `clear(q)` and `v`-unnormalization; add recursive **Burnikel–Ziegler** above ~24 base-$10^{18}$ limbs (~430 digits). Add 64/128-bit `mulMod`/`powMod` + Barrett reduction in `integer_division.go` and limb-wise `classifyIntDiv`.
  4. **Karatsuba/Newton `Sqrt` & Fast `Pow`**: Support `k < 0` in `sqrtContextInline`; implement precision-doubling Zimmermann Karatsuba `SqrtRem` / Newton inverse-sqrt (eliminating full-width `divideLimbs` per step). In `pow.go`, replace 124-step `powLog2` with rigorous `math.Log10` ± 4 ULP, enable inline fast path for budgeted & negative powers, and evaluate large powers via single-pass `core/ball` exponentiation.
  5. **Subquadratic Binary↔Decimal Radix & 128-Bit `FromRat`/`Rat`**: Shared divide-and-conquer binary↔base-$10^{18}$ conversion in `core/limbs` (accelerates `FromBigInt`, `BigInt`, `TwosComplement`, and `core/ball`); extend `FromRat`/`Rat` inline paths from 64-bit to 128-bit (`uint128`), batch factor-5 removal by $5^{27}$, and strip trailing zeros directly without `QuantizeWithContext`.
- **Expected Quantitative Impact**: **3×–5× faster** slow `Div` (`Div/p100` 341 ns → **<100 ns**, beating `ericlagergren` & `apd`); **10×–50× faster** >1,000-digit `Div`/`Mul`/`Sqrt`; **3×–10× faster** `arm64` `Mul`; **10×–30× faster** `Pow(±360)` (`pow365-d128` 2.19 µs → **<200 ns**); **20×–100× faster** large `FromBigInt`/`BigInt`; **5×–15× faster** Decimal128 `FromRat`/`Rat`.
- **Breaking-Change Surface**: Internal limb radix (`uint32` base-$10^9$ → `uint64` base-$10^{18}$) + updated `core/cost` tariffs.
- **Feature-Parity Guarantee**: Bit-identical exact and rounded results across all platforms (`testdata/portable-results.sha256`), cohorts, `Quo`/`Rem`/`RemNear`, `Sqrt`, `Pow`, `BigInt`, and `Rat`.
- **Wave Assignment**: **Wave 3** (base-$10^{18}$ storage foundation) & **Wave 4** (kernels).

---

### #4. `Decimal` Single-Alloc `noscan` Slow Storage, Pointer-Free `core/fixed` (`Dec64`/`Dec128`), and SQL/GC Shortfall Closure
- **Category / Priority**: Performance & Memory Layout — **P0**
- **Problem & Empirical Evidence**:
  - **All 3 official `F8Database` shortfalls**: `valuer-scan` (+32 B/op vs `govalues`), `sqldecimal-compose` (+28 B/op & +1 alloc vs `apd` from boxing value `SQLDecimal{d}`), and `null-roundtrip` (+59 ns, +48 B/op vs `govalues`).
  - **GC Slice Scan Tax**: Empirical `TestGCScanClean` (2M elements) proves `[]Decimal` takes **1.287 ms** (`[]ptrFirst32` 1.369 ms) vs `[]noscan32` **0.470 ms** and `[]govalues.Decimal` **0.365 ms** (**2.7×–3.5× slower**) — Go's GC scans every slice element whenever the element type contains any pointer.
  - **Slow-Value Double Allocation & GC Scanning**: `Decimal.slow` at offset 24 sets standalone `PtrBytes = 32B` (`decimal.go:13-18`). `slowCoefficient` (`decimal.go:83-86`) is 64B with a GC-scanned interior self-pointer (`limbs []uint32` → `&small[0]`): every value >81 digits pays **2 heap allocations** and wastes 36B.
  - **SQL Hot-Path Overhead**: `scanDecomposer` uses `reflect.ValueOf` and passes `nil` buffer (`sql.go:305-322`); budgeted `SQLDecimal` decomposes an already-built `Decimal` to big-endian bytes only to re-compose it (`sql.go:180-192`). `cost.go:9,745-746,949` imports `reflect` solely for 3 `TypeFor.Size()` calls; `doc.go:217,220` imports `database/sql` & `encoding/json` solely for compile-time assertions.
- **Proposed Breaking Redesign**:
  1. **Reorder `Decimal` & Single-Alloc `noscan` Slow Backing**: Keep `Decimal` at **32B** (preserving 0-alloc 38-digit / SQL `DECIMAL(38,s)` / Arrow `Decimal128` inline band):
     - Offset `0..7`: `slow *uint64` (drops standalone/boxed `PtrBytes` **32B → 8B**).
     - Offset `8..23`: `words uint128`.
     - Offset `24..31`: `meta uint64` (bits 0–31: `int32` exp; bits 32–60: 29-bit `slowLen` up to 536M base-$10^{18}$ limbs = 9.6B digits; bit 61: `reduced` hint; bit 63: sign).
     - Point `slow` directly to `&limbs[0]` of a `noscan` `[]uint64` slice reconstructed via `internal/unsafeutil.Slice(d.slow, d.slowLen())` (with a `//go:build purego` fallback using a small header struct). Eliminates `slowCoefficient`, interior self-pointers, GC scanning of slow limbs, write barriers, and the 2-alloc penalty >81 digits.
  2. **Pointer-Free `core/fixed` (`Dec64` 16B & `Dec128` 24B)**: Expose 0-pointer `noscan` fixed-width value types (`Dec64`: `uint64` + `int32` exp + sign/flags = 16B; `Dec128`: `uint128` + `int32` exp + sign/flags = 24B, with `NullDec64`/`NullDec128`) for GC-sensitive columnar tables, order books, SQL drivers, and Item #2's vectorized SIMD batch `Sum`/`Add`/`Sub`/`Cmp`, with 0-alloc lossless conversion to/from `Decimal`.
  3. **Close All `F8Database` Shortfalls**:
     - Change `SQLDecimal` to pointer-receiver zero-box binding (`(*SQLDecimal).Decompose` + `&SQLDecimal{...}` / pointer helper → **-1 alloc, -32 B/op**, beating `apd` on `sqldecimal-compose`).
     - In `scanValue` (`sql.go:180-192`), check `budget` directly against `s.Decimal`'s shape without `Decompose`/`Compose` round-trip; type-switch `*SQLDecimal` before `reflect` fallback in `scanDecomposer`; fast-path `uint64`, `int`, and small exact `float64` in `Scan`.
     - Expose base-$10^{18}$ / base-$10^4$ limb readers & builders in `core/limbs` for zero-text `pgx/v5` PostgreSQL binary `NUMERIC` and DuckDB/Arrow adapters.
     - Reorder `SumShape` (`sum.go:35-46`) from 40B → 32B; move `doc.go:224-235` assertions to `doc_test.go`; replace `cost.go` `reflect.TypeFor` with `unsafeutil.Sizeof`.
- **Expected Quantitative Impact**: **2 allocs → 1 alloc** and **50% smaller heap** on slow values (>81 digits); **0 GC scan** inside slow limbs; **2.7×–3.5× faster GC mark time** on million-row slices via `core/fixed.Dec64`/`Dec128` (**0.37–0.47 ms vs 1.29 ms**); closes `F8Database/sqldecimal-compose` (-1 alloc, -32B) and closes/beats `F8Database` via `core/fixed` + zero-reflection `Scan`.
- **Breaking-Change Surface**: Internal `Decimal` layout; `SQLDecimal` pointer-binding idiom; `core/fixed` additive; `purego` tag isolates `unsafe`.
- **Feature-Parity Guarantee**: Full arbitrary precision, full `int32` exponent, 0-alloc 38-digit inline band, `SQLDecimal` decompose convention, `NullDecimal`, and full `database/sql` driver matrix preserved 100%.
- **Wave Assignment**: **Wave 1** (hygiene) & **Wave 3** (layout, `core/fixed`, SQL).

---

### #5. Inline Leaf Fast Paths, Context Stream-Cliff Elimination, `ContextAddGap` Fix & Zero-Division `Hasher`/`Decimal.Key()`
- **Category / Priority**: Performance — **P1**
- **Problem & Empirical Evidence**:
  - Core ops (`Add`, `Sub`, `Mul`, `Compare`, `Quantize`) fail Go's inline budget (`cost 139–943`), paying 1–2 non-inlined calls and 72B–184B stack frames with 5+ register spills (`add19` 4.36 ns, `mul19` 4.05 ns, `Quantize(same)` 5.02 ns, `Quantize(cut1)` 9.83 ns, `FMAWithContext` 184B frame).
  - `contextRunStream` (`context_arithmetic_stream.go:238-499`) drops from 1-pass Karatsuba to **3 full scalar base-$10^9$ $O(n^2)$ passes** above 128 limbs (~1,152 digits) — a **15×–30× cliff**.
  - `ContextAddGap` takes **148–196 ns/op** even for `1E+40 + 0` (`32×` slower than `add19`), spending 95.8% CPU in `contextAddSubGeneral`; `ContextArithmetic` d128 (`53–55 ns`) spends 43.7% CPU in `contextRoundWide`.
  - `sumInlineSinglePass` (`sum.go:235,291`) bounds-checks `pow10Words[e-emin]` and multiplies by 1 on same-scale slices; `inline.go:63,92,261` bounds-checks `pow10Reciprocals[k]`; `inlineDivExact` (`division.go:1528-1547`) runs 1 `Div64`/digit on `/5`, `/25`, `/40`; `shiftStream.next` (`arithmetic.go:692`, cost 94) fails to inline inside `fillAddSub`.
  - `Hasher.Hash` (`equality.go:83-133`) runs divisions to convert binary `uint64`/`uint128` to base-$10^9$ limbs (**21.7 ns/op** small / **52.5 ns/op** large direct; `70.3 µs` / ~`69 ns/key` amortized in `hasher1024`), and native Go `map` keys require `d.Reduce().String()` (**111 µs / 16 KB / 2048 allocs** for 1024 keys).
- **Proposed Breaking Redesign**:
  1. **Inlineable `<80`-Cost Leaf Fast Paths**: Factor `Add`, `Sub`, `Mul`, `Compare`, `Quantize` into tiny `<80`-cost inlineable leaves for the 95% same-exponent / 1-word cases, deferring wide/slow/error cases to `//go:noinline` slow helpers. Split `addExact`/`subExact` (removes `mode` arg & `CMOVQNE`). Pad `pow10Words` and `pow10Reciprocals` to `[32]` with `&31` indexing (0 BCE). Add same-scale fast path in `sumInlineSinglePass` (paired with Item #2's vectorized SIMD `Sum`). Inline `shiftStream` stepping.
  2. **Fix `ContextAddGap` & `ContextArithmetic` d128**: Add inline zero-operand & far-exponent-gap (`|adjA - adjB| > p + 2`) sticky shortcuts *before* `contextAddSubGeneral`; optimize `wide256.digits` (table lookup from `bits.Len64`) and `contextRoundWide` reciprocal paths; fuse opposite-sign & shifted inline `FMA`.
  3. **Eliminate 3-Pass `contextRunStream` Cliff**: For `MulWithContext` >128 limbs, use **Mulders' short-product** (top $p+g$ digits with carry guard) when $p \ll \min(n,m)$, else single-pass subquadratic multiply (`core/limbs`) into a budgeted/reusable scratch buffer + `finishContext`. For `Add/Sub`, use top-down leading-cancellation finder + 1 retained window + short-circuit sticky scan.
  4. **Factor-Direct `inlineDivExact`**: Once `y = 2^a·5^b·m` and `m | r`, divide `x` by `m` once and multiply by `5^k`/`2^k` (eliminating per-digit `Div64` loops); replace `inlineDivContext`'s 10-`DIVQ` loop (`division.go:1708`) with `wordLimbs`.
  5. **Zero-Division `Hasher.Hash` + Comparable `Decimal.Key()`**: Hash reduced inline values as raw binary bytes (0 divisions; `hashSlow` normalizes `< 2^128` to identical inline form). Add `type Key struct { words uint128; meta signExponent; slow string }` returned by `d.Key() Key` (0 allocs inline, natively `==`-comparable in `map[decimal.Key]V`, preserving non-comparable `_ [0]func()` safety on `Decimal`).
- **Expected Quantitative Impact**: **1.8×–2.5× faster** `F6TightArith` (`add19`/`mul19` 4.0–4.4 ns → **1.6–2.2 ns**, `cmp19` 2.7 ns → **<1.0 ns**); **2×–4× faster** `Quantize`; **10×+ faster** `ContextAddGap` (148–196 ns → **<15 ns**); **2× faster** `ContextArithmetic` d128; **10×–100× faster** >128-limb `MulWithContext`; **2×–4× faster** `Div` by `/5`, `/25`, `/40`; **2×–3× faster** `Hasher.Hash`; **0 allocs & 3×–5× faster** native `map[decimal.Key]V`.
- **Breaking-Change Surface**: `Hasher.Hash` internal byte stream changes (already seeded per-process, non-wire); relaxes strict zero-scratch invariant for >128-limb `MulWithContext` (still strictly bounded by `Budget`); `Key` is additive.
- **Feature-Parity Guarantee**: Bit-identical results, cohorts, conditions, traps, budgets, and `Equal(a,b) <=> a.Key()==b.Key() => Hash(a)==Hash(b)` across inline/slow boundary.
- **Wave Assignment**: **Wave 4**.

---

### #6. High-Throughput Parsing, Formatting & Wire Codecs: Single-Pass 128-Bit Parser, Wide-Scale Formatter, Zero-Alloc `fmt.Formatter`, Go 1.27 `encoding/json/v2` & Compact Binary Wire Format (`core/text`)
- **Category / Priority**: Performance & UX/Interop — **P1**
- **Problem & Empirical Evidence**:
  - **3.91× `Parse` cliff** (19d 11.59 ns → 22d 45.29 ns, 34d 35.69 ns) and **7.69× `UnmarshalJSON` cliff** (19d 11.78 ns → 22d **90.53 ns**, 34d 60.16 ns): `parseInline` (`parse.go:104,115-192`) stops at 19 digits / 30 bytes, and JSON/SQL fallbacks re-invoke failed inline parsers up to **6 total passes** (`json.go:29,184,156` → `parse.go:34,52,85`; `sql.go:45,50,111,116`). Short dotted money literals waste an 8-byte SWAR check before scalar loops (`parse.go:127-136`).
  - **+50%–59% `AppendText` cliff**: 4× duplicated SWAR formatting (`text.go:43-72,335-368`, `encoding.go:56-85`, `display.go:67-84,179-202`) covers only `w < 1e8` and `e ∈ {0,-1,-2,-3}`, missing `$1M+` (`14.48 ns` vs `9.46 ns`), SQL `MONEY`/`DECIMAL(19,4)` (`e=-4`: `15.03 ns`), USDC (`e=-6`), and BTC (`e=-8`: `14.22 ns`).
  - **`Decimal.Format` allocates 3× / 179.5 ns/op** (`display.go:1124-1191`) by allocating heap `string`s; slow `displayPlan.emit` runs 1 hardware `DIV` per digit (`display.go:906-921,1056-1072` → `quantize.go:152-158`).
  - **Missing Go 1.27 `encoding/json/v2` & String-vs-Number Safety**: Go 1.27.5 ships non-experimental `encoding/json/v2` (`MarshalerTo`/`UnmarshalerFrom`/`StringifyNumbers`), yet `json.go` only implements v1 `MarshalJSON`/`UnmarshalJSON` (1 heap alloc per `Decimal` and per `NullDecimal` `null` at `json.go:56`, no `json:",string"` support, silent JS float64 truncation >15 digits). `NullDecimal.UnmarshalJSON` fails on `[]byte(" null ")` (`json.go:93` skips `trimJSONSpace`), and `walkJSONQuoted` (`json.go:369-463`) scans byte-by-byte.
  - **Missing Binary Wire & Incomplete `NullDecimal` Interfaces**: Neither `Decimal` nor `NullDecimal` implements `encoding.BinaryMarshaler`/`BinaryUnmarshaler`/`BinaryAppender`; `NullDecimal` lacks `Text*` interfaces.
- **Proposed Breaking Redesign**:
  1. **Unified Single-Pass 128-Bit Parser (`core/text` + `internal/simd`)**: Merge `parseInline` and `parseJSONBareInline` into one parser handling **1..38 significant digits directly into `uint128`** (fast `uint64`/SWAR in-register dotted consume up to 19d, spilling seamlessly to `uint128` + Item #2's `VPMADDUBSW`/`VPMADDWD` 16/32-digit SIMD parse for 20..38d and slow limbs). Return tri-state status (`inlineOK | deferSlow | syntaxErr`) to eliminate all 6-pass JSON & 2-pass SQL retries. Expose `core/text.ParsePrefix[T Literal]` for streaming CSV/FIX/log parsers.
  2. **Unified Wide-Scale SWAR/SIMD Formatter & Zero-Alloc `fmt.Formatter`**: Consolidate the 4 copies into `core/text` covering **all `w < 1e16` and `e ∈ [-8, 0]`** via SWAR + Item #2's `Uint16x16.MulHigh` 16-digit SIMD formatter; replace `slices.Grow` on inline append paths with direct capacity checks. Rewrite `Decimal.Format` to stream inline values from a stack `[inlineTextMax]byte` buffer (0 allocs, including `%#v`); rewrite slow `displayPlan.emit`/`round` limb-by-limb on base-$10^{18}$ limbs.
  3. **Native Go 1.27 `encoding/json/v2` + `QuotedDecimal` + Bug Fix**: Implement `MarshalJSONTo(*jsontext.Encoder)` and `UnmarshalJSONFrom(*jsontext.Decoder)` on `Decimal` and `NullDecimal` (0-alloc stack formatting, `jsontext.Null`, honoring `json.StringifyNumbers` so `` `json:"amount,string"` `` works natively in v2). Add v1-compatible `QuotedDecimal` / `NullQuotedDecimal` wrappers (parallel to `SQLDecimal`, zero globals) + `Decimal.AppendJSON`/`AppendJSONString`. Fix `NullDecimal.UnmarshalJSON(" null ")` (`trimJSONSpace`) and accelerate `walkJSONQuoted` with `internal/simd` delimiter scanning.
  4. **Compact Linear-Time Binary Wire Format (`encoding.Binary*`) & `NullDecimal` Completeness**: Implement `AppendBinary`, `MarshalBinary`, `UnmarshalBinary` (+ budgeted form) on `Decimal` and `NullDecimal`: `0x00` = canonical zero (1B); compact inline tag (sign, common exp `0/-2/-4/varint`, 1..16 raw LE coefficient bytes → **3–5B for typical money, <5 ns, 0 allocs**); slow tag (zigzag varint exp + limb count + LE base-$10^{18}$ limbs with `< 1e18` validation → **$O(n)$ memcpy, 50×–500× faster than $O(n^2)$ binary conversion**). Add `Text*` interfaces to `NullDecimal`; optimize 2/3/5/6/7-byte loads in `coefficient.go:295-324,748-774`.
- **Expected Quantitative Impact**: **2×–7.7× faster** 20–38 digit `Parse`/`UnmarshalJSON`/`Scan` (0 allocs, 1 pass); **1.5×–3× faster** formatting on `$1M+`, `e=-4,-6,-8`; **0 allocs** inline `fmt.Fprintf` (179.5 ns → **<40 ns**) and `encoding/json/v2`; **10×–20× faster** slow `Fixed`/`Scientific`; **5×–500× faster & 40–60% smaller** binary serialization.
- **Breaking-Change Surface**: Additive (`Binary*`, `json/v2`, `QuotedDecimal`, `AppendJSON`, `ParsePrefix`, `NullDecimal` text/binary) + bug fix on `NullDecimal.UnmarshalJSON(" null ")`.
- **Feature-Parity Guarantee**: Bit-identical canonical/display text, bare-number JSON v1 default, RFC 8259 validation, `ParseJSONWithBudget`, budgets, and all `fmt` verbs preserved.
- **Wave Assignment**: **Wave 6**.

---

### #7. Direct Dragonbox `FromFloat64` & Expanded `Float64()` / `FromFloat64WithContext` Fast Paths (Uncompressed O(1) Tables)
- **Category / Priority**: Performance — **P2**
- **Problem & Empirical Evidence**:
  - `FromFloat64` (`float64.go:176-205`) calls `strconv.AppendFloat` (Ryu → ASCII) then immediately re-parses ASCII back into `(uint64, int32)`.
  - `Float64()` (`float64.go:642`) misses `e ∈ [1, 22]` and all 16–19 digit 1-word values (`w ≥ 2^53`), falling into two-sided 192-bit `binary64PlaceBounded` (`float64.go:841-877`); `Binary64Egress/normal-min` takes **398.5 ns** (54.3% in `expandDyadicPoint`).
  - `FromFloat64WithContext` (`float64.go:446-448`) fast-paths only `-63 ≤ e < 0`, missing all floats `< 2^-11` (`1e-6`, `1e-12`!) and `≥ 2^53` (dropping into 87-limb stack expansion). `scanFloat64` (`sql.go:282`) always runs full 87-limb expansion even for `0.5` or `100.0`.
- **Proposed Breaking Redesign**:
  1. **Direct Dragonbox `FromFloat64`**: Reuse the existing 128-bit `float64Powers` table (`internal/tables`) to compute shortest round-trip `(c uint64, exp int32)` directly with zero ASCII staging.
  2. **Expanded `Float64()` & Eisel–Lemire Fast Path**: Extend exact fast path to `e ∈ [-22, +22]`; add single-sided 128-bit **Eisel–Lemire** fast path for all 1-word decimals (`words.hi == 0`); add `Float64Approx() float64` for callers not needing `Conditions` (skips exactness verification multiply).
  3. **All-Exponent Inline `FromFloat64WithContext` & Small-Dyadic `scanFloat64`**: Scale via 128/192-bit `float64Powers` across all normal binary64 exponents (`e ∈ [-1022, +1023]`); fast-path `m == 0`, `target > 0`, and small exact dyadics (`0.5`, `0.25`, integer doubles) without 87-limb stack clear.
  4. **Uncompressed Base-$10^{18}$ O(1) Lookup Tables (`internal/tables`)**: Regenerate `float64DyadicLimbs` in native base-$10^{18}$ `uint64` (keeping full uncompressed O(1) indexing — binary size is not a constraint, so do NOT compress tables at the expense of extra multiplies!).
- **Expected Quantitative Impact**: **`FromFloat64` 3×–5× faster** (~5 ns, 0 allocs); **`FromFloat64WithContext` 5×–20× faster** on small floats (`1e-6`, `1e-12`); **`Float64()` 1.5×–3× faster** on 16–19 digit values & positive exponents; **2× faster** `expandDyadicPoint` in base-$10^{18}$.
- **Breaking-Change Surface**: Zero breaking changes (Dragonbox is bit-identical to `strconv` shortest round-trip); `Float64Approx` is additive.
- **Feature-Parity Guarantee**: 100% IEEE 754 correctly rounded across all 8 modes, exact `Conditions`, exact `FromFloat64Exact`, and exact `CompareFloat64`.
- **Wave Assignment**: **Wave 6**.

---

### #8. Modular 3-Tier Repository Architecture (`root` + `core/` + `internal/`) with `GOEXPERIMENT=simd` Default Workflow
- **Category / Priority**: Architecture, DX & Ecosystem Enablement — **P1**
- **Problem & Empirical Evidence**:
  - All 43 prod + 43 test `.go` files (**74,238 LOC**) sit flat in root `.`; `go doc -all .` dumps **95 KB** (18 types, 65 funcs, 134 methods, 76 constants).
  - `api_test.go:1883-1949` (`TestModuleHasOnePublicPackage`) and `tools/checkdeps/main.go:197-229` forbid even in-module `core/` and `internal/` packages as well as `simd/archsimd`.
  - Power users building SQL drivers (`pgx/v5`), Arrow/Parquet codecs, columnar engines, or custom special functions cannot reuse the library's zero-dep SWAR/SIMD scanners, base-$10^{18}$ limb kernels, pointer-free `Dec64`/`Dec128`, or certified `Ball` engine. Flat layout also prevents Go package-level parallel builds/tests.
- **Proposed Breaking Redesign**:
  - Execute the exact 3-tier acyclic DAG defined in [Section 3](#3-target-repository-organization-root--core--internal): root `decimal` → `core/{fixed,arith,limbs,ball,text,cost}` → `internal/{simd,unsafeutil,tables,tariff,codec,testutil}`.
  - Update `tools/checkdeps` to enforce the acyclic DAG, stdlib-only imports across all packages, allowlisted `simd/archsimd` strictly inside `internal/simd`, and allowlisted `unsafe` strictly inside `internal/unsafeutil` (with `purego` twin).
  - Update `tools/checkstate` & `Makefile` to audit `./...` and default `Makefile` to `GOEXPERIMENT=simd`.
  - Replace `TestModuleHasOnePublicPackage` (`api_test.go:1883`) with a DAG & export-boundary enforcement test in `policy_test.go`.
- **Expected Quantitative Impact**: Cuts root `go doc` surface dramatically; unlocks 6 clean power-user `core/` packages; houses multi-ISA `simd/archsimd` cleanly without leaking experimental types; enables Go multi-package parallel test/build execution.
- **Breaking-Change Surface**: Relocates the 32 `Estimate*` functions to `core/cost` (taking `core/arith.ContextSpec` / `RoundingMode`; `ShapeOfSum` stays in root `decimal`; pure data aliases for `Budget`/`Shape`/`Cost`/`RoundingMode` keep standard callers on 1 import); drops single-package policy test.
- **Feature-Parity Guarantee**: 100% stdlib-only, `CGO_ENABLED=0`, zero mutable result-affecting state, cross-platform determinism, and `simd`/`scalar`/`purego` parity enforced across every package.
- **Wave Assignment**: **Wave 1**.

---

### #9. Compact `Context` (48B → 16–24B), `Context`-First API, Reusable `Session`/`Accumulator` Workflows, Unified Fast-Path Budget & Ergonomic Polish
- **Category / Priority**: Performance-Enabling UX/API Redesign — **P1**
- **Problem & Empirical Evidence**:
  - `Context` (`context.go:90-100`) is **48 bytes** passed by value on 30+ `Decimal.*WithContext` methods; combined with 32B `Decimal`s, `FMAWithContext` passes 144B (18 words), spilling 72B on entry (`184B` frame).
  - `Decimal` carries **108 methods** (30+ `*WithContext` + 14 near-always-refusing bare transcendentals); alphabetical godoc opens with `Acos`/`AcosWithContext` before `Add`.
  - **4 competing budget patterns** (`Context.WithBudget`, 12 `*WithBudget` forms, `DisplayOptions{Budget}`, `Text(maxBytes)`), plus dual incompatible budget engines (`limits` vs `evaluationMeter`) that shackle fast paths to quadratic schoolbook tariffs via `go:noinline` mirror helpers (`pow.go:989`, `sqrt.go:699`, `rational.go:107`, `integer.go:369`) and hardcode Go 1.27.1 `heapAddrBits` (`integer.go:200-230`).
  - Multi-step code requires 20 lines of `if err != nil` boilerplate (`README.md:54-73`) with no reusable scratch arena, no `iter.Seq` streaming accumulator, no `Dot`/`AddMul`.
  - Everyday footguns: silent `TiesToEven` rounding in `Fixed`/`Scientific` (`display.go:31,342`); magic-zero `Text(0)` (`text.go:28`); inconsistent scale types (`uint64`/`int32`/`uint32`); missing `FromInt`/`FromUint`/`Round`/`IsPositive`/`IsNegative`/`IsInteger`/`Clamp`/`Conditions.Has`/`NullOf`; dead `Clamped` constant (`errors.go:15`); `Error.Resource`/`Limit` unpopulated outside elementary ops; `Error.Error()` concatenates unbounded `Error.Input` verbatim (`errors.go:295-297`, multi-MB log-amplification DoS).
- **Proposed Breaking Redesign**:
  1. **Compact `Context` (16B/24B) & Declarative Construction**: Pack `precision uint32` (4B) + `emin int32` (4B) + `emax int32` (4B) + `traps Conditions` (2B) + `rounding RoundingMode` (1B) + `flags uint8` (`guarded`, etc., 1B) = **16 bytes** + optional `budget *Budget` (nil when unbudgeted → **24B total**, 3 regs instead of 6). Replace pointer-taking `NewContext(p, mode, *ExponentGuards, traps)` with `NewContext(ContextConfig{...})` + `MustNewContext(ContextConfig{...})` (panics only on invalid constant config, matching `MustParse`), plus presets (`Decimal32`, `Decimal64`, `Decimal128`, `ExactContext`).
  2. **`Context`-First Methods (Trimming `Decimal` ~108 → ~38 methods)**: Move all contextual & transcendental operations onto `Context` methods: `ctx.Add(a, b)`, `ctx.Mul(a, b)`, `ctx.Div(a, b)`, `ctx.FMA(a, b, c)`, `ctx.Sqrt(x)`, `ctx.Pow(x, n)`, `ctx.PowDecimal(x, y)`, `ctx.Exp(x)`, `ctx.Ln(x)`, `ctx.Log10(x)`, `ctx.Sin(x)`…`ctx.Atanh(x)`, `ctx.Sum(xs)`, `ctx.Dot(xs, ys)`, `ctx.FromRat(r)`, `ctx.FromFloat64(f)` (plus generic `ParseContext[T Literal](ctx, s)`). Exact-or-refuse transcendentals stay 100% available via `ExactContext.Exp(x)` / `Context{}.Sin(x)`. Keep core exact arithmetic (`Add`, `Sub`, `Mul`, `Div`, `Quo`, `Rem`, `RemNear`, `Sqrt`, `Pow`), rounding (`Quantize`, `Round`, `RoundToPrecision`, `RoundToIntegral`, `RoundToMultiple`, `Reduce`), comparison/selection, display, and stdlib codecs on `Decimal`.
  3. **Caller-Owned `Session` & `Accumulator` (Zero-Alloc Pipelines + `iter.Seq`)**:
     - `s := ctx.NewSession()`: Goroutine-local (never global!) stateful evaluator owning reusable `[]uint64` limb & `core/ball` scratch arenas + cached high-precision constants; exposes fluent `s.Add`/`s.Mul`/`s.Sqrt`/`s.Exp` returning `Decimal` directly, OR-ing GDA `Conditions` into `s.Conditions()` and latching the first error in `s.Err()` (`s.Reset()`, `s.ClearConditions()`).
     - `acc := NewAccumulator(ctx)`: Streaming exact/context accumulator with `Add(d)`, `AddMul(x, y)` (fused invoice-line/dot-product!), `AddSeq(iter.Seq[Decimal])`, `Result()`, `Reset()` — enforcing `Budget` incrementally before growing buffers.
  4. **Unified Fast-Path-Friendly `Budget` (on `Context`) & DoS-Safe `Error` Diagnostics**:
     - Consolidate all 4 budget mechanisms onto **`Context`** (`ctx.WithBudget(b)` plus concise `BudgetContext(b Budget) Context` shorthand for `ExactContext().WithBudget(b)`), hosting all budgeted operations uniformly (`ctx.Sum`, `ctx.ParseJSON`, `ctx.Scan`, `ctx.Text`, `ctx.FromBigInt`, `ctx.BigInt`, `ctx.Rat`, `ctx.NewTwosComplement`, `ctx.Compose`). Keeps `type Budget = cost.Budget` as a pure zero-copy data alias with zero Go alias-method issues.
     - Unify `Budget` axes around physical, algorithm-agnostic caps (`MaxInputBytes`, `MaxInputDigits`, `MaxDigits`, `MaxOutputBytes`, `MaxAllocBytes`, `MaxWork`) — allowing fast paths to execute whenever actual work fits `MaxWork` (removing `go:noinline` quadratic slow-path mirror shackles and inner-loop `ev.charge(1)` overhead on unbudgeted paths). Replace hardcoded Go 1.27.1 `heapAddrBits` (`integer.go:200-230`) with portable `math.MaxInt`/`bits.UintSize` guards.
     - Populate `Error.Resource` (`BudgetAxis`) + `Error.Limit` on **every** budget refusal; cap `Error.Error()` input snippets to 64 bytes (`... (N bytes)`) and avoid copying multi-MB invalid inputs into `Error.Input`. Keep `core/cost.Estimate*` and `BoundEvaluation` returning zero-alloc `ErrorCode` (matching `errors.Is` uniformly with `*Error` without heap allocations on estimator hot paths).
  5. **High-Frequency API Footgun Fixes**: `Text() (string, error)` (no magic `0`); explicit mode on `Fixed(places int32, mode RoundingMode)` / `Scientific(digits uint32, mode RoundingMode)`; unified scale types (`int32` places/exponents, `uint32` precision); add `d.Round(places int32, mode)`, generic `FromInt`/`FromUint`, `IsPositive`/`IsNegative`/`IsInteger`/`Clamp`, `NullOf(d)`, `Conditions.{Has,IsExact,Trappable}`; remove dead exported `Clamped` constant (or reserve privately).
- **Expected Quantitative Impact**: Eliminates 48B `Context` ABI register spills; **0 allocs** across repeated arbitrary-precision & transcendental pipelines via `Session`/`Accumulator`; removes 10–30% fast-path budget-gate tax; **~65% smaller `Decimal` method surface** (~108 → ~38); ~60% less boilerplate in financial/scientific code; eliminates multi-MB error-string DoS.
- **Breaking-Change Surface**: **Major clean v1 API redesign** (`d.XWithContext(ctx)` → `ctx.X(d, ...)`, `NewContext(ContextConfig)`, `BudgetContext(b)` unifying `*WithBudget`, `Text()`, explicit mode on `Fixed`/`Scientific`, unified `Budget` axes; all superseded `*WithContext`/`*WithBudget` wrappers removed cleanly).
- **Feature-Parity Guarantee**: Every exact, rounded, guarded, trapped, budgeted, and cost-estimated operation preserved 100%; immutable goroutine-safe `Context` remains first-class alongside caller-owned `Session`/`Accumulator`.
- **Wave Assignment**: **Wave 2**.

---

### #10. Parallel Verification Loop, Multi-ISA/Scalar/`-race` CI, Expanded F1–F12 Benchmark Suite & Documentation/Migration Overhaul
- **Category / Priority**: Contributor DX, Performance Guardrails & Onboarding UX — **P2**
- **Problem & Empirical Evidence**:
  - **0 `t.Parallel()` calls** across 44 test files (~40K test LOC) → multi-minute serial runs (CI `-timeout 25m` / `40m` at `.github/workflows/ci.yml:128,205`), no `test-short`, `oracle`, `bench-ab`, or `bench-layouts` targets in `Makefile`.
  - **Zero `-race` testing** in `Makefile` or CI despite explicit concurrency-safety guarantees (`doc.go:200`).
  - **Benchmark blind spots** hid every incumbent loss & cliff discovered in this audit: 0 benchmarks for 17 transcendentals, missing 20–38 digit inline band, missing `$1M+` / `e=-4,-6,-8` formatting, missing `Div/Sqrt` >38 digits, missing `FromFloat64WithContext`/`json/v2`/binary wire, no multi-ISA SIMD vs scalar kernel parity benchmarks, and no GC slice-scan benchmark.
  - `benchmarks/incumbents/sync.sh:1-36` copies 22 `*_test.go` files with non-portable POSIX `sed -i.bak` regexes; `api_test.go` is a 3,001-line monolith.
  - `docs/cookbook.md` has only 2 recipes; `example_test.go` has only 18 examples; `docs/rationale.md:229` omits a migration guide from `shopspring`/`apd`/`govalues`.
- **Proposed Breaking Redesign**:
  1. **5×–10× Faster Tests & Full-Matrix CI**: Add `t.Parallel()` to all pure/stateless tests (excluding `AllocsPerRun` tests); split `api_test.go` into `api_test.go` (behavioral), `doc_test.go` (doc-sync + interface assertions), and `policy_test.go` (DAG/surface checks). Keep `Makefile:8-9` defaulting to `GOEXPERIMENT ?= simd` and add targets: `test-short`, `test-scalar` (`GOEXPERIMENT=`), `test-race` (`CGO_ENABLED=1 go test -race -short ./...` + Linux CI job), `test-purego` (`-tags purego`), `oracle`, `bench-ab`, `bench-layouts`, `bench-simd-tiers` (AVX-512 vs AVX2 vs AVX-128 vs SWAR), and auto-discovered parallel `fuzz-smoke` (`FUZZ_TARGET=`). Add per-ISA differential test harness (`AVX-512` / `AVX2` / `AVX-128` / `NEON` vs scalar) verifying every runtime tier matches bit-for-bit!
  2. **Eliminate `sync.sh`, Expand Benchmark Suite (F1–F12) & Dual-Arch Quiet-Hardware Protocol**: Extract shared workloads & `math/big` oracles into `benchmarks/workloads` imported directly by both `benchmarks/` and `benchmarks/incumbents/` (deleting 22 duplicated files & `sync.sh`). Add families: **F9 Transcendentals** (`Exp`, `Ln`, `Sin`, `Cos`, `Atan`, `PowDecimal` at p16/p34/p100 + incumbent comparisons), **F10 Wide Arith & Radix** (`Div/p100`, `Sqrt/p100/p300`, `Pow(±360)`, `Mul/9000`, `FromBigInt`/`FromRat` d128), **F11 20–38 Digit Inline, Codecs & SIMD** (`Parse`/`UnmarshalJSON`/`Scan` 22d & 34d, `AppendText` `$1M+`/`e=-4,-6,-8`, `Decimal.Format`, `json/v2`, binary wire, `Decimal.Key()`, multi-ISA `simd` vs `scalar` sweep from 6B to 64 KB), and **F12 GC & Batch Throughput** (`[]Decimal` vs `[]core/fixed.Dec128` GC mark pause + SIMD columnar `Sum`). Standardize a quiet-hardware benchmark protocol using `$VASTAI_PERSONAL_API_KEY` (env-only, never printed or committed) to run pinned, low-noise interleaved `benchcmp -dominance` suites on **AMD EPYC (`amd64` AVX-512)** and **GB10 (`arm64` NEON)** across all ISA tiers (`AVX-512` / `AVX2` / `AVX-128` / `NEON` / `scalar`).
  3. **Docs, Cookbook & Migration Overhaul**: Refresh `README.md` Quick Start (idiomatic error handling + `Session`/`Accumulator` recipe); add `docs/core-guide.md` for `core/` power users (incl. `core/fixed`, `core/limbs`, `core/ball`, `core/text`); expand `docs/cookbook.md` (invoice allocation, untrusted HTTP/JSON budgets, JS/TS `QuotedDecimal`/`StringifyNumbers`, streaming SQL/iterator aggregation, `core/fixed` columnar storage); add `docs/migration.md` (side-by-side cheat sheet from `shopspring/decimal`, `cockroachdb/apd`, and `govalues/decimal`); expand `example_test.go` across all feature families while keeping `TestDocumentationCodeBlocksAreExamples` enforcing zero doc rot.
- **Expected Quantitative Impact**: Local edit-test loop drops from minutes to **<10 seconds**; closes `-race` & multi-ISA parity blind spots; permanently guards against SIMD, GC, and incumbent regressions; eliminates 22 duplicated benchmark files and shell portability bugs.
- **Breaking-Change Surface**: None (internal DX/CI/benchmarks/docs).
- **Feature-Parity Guarantee**: All existing verification invariants (`checkdeps`, `checkstate`, `conformance`, `oracle`, `fuzz-smoke`, `portable-results.sha256`, `simd`+`scalar`, 386/wasm) preserved and strengthened.
- **Wave Assignment**: **Wave 0** (tests, `workloads`, expanded benchmarks/gates) & **Wave 7** (docs, cookbook, migration guide, final sign-off).

---

## 5. Development Waves

Waves are strictly dependency-ordered. Every wave must leave `make check` (`GOEXPERIMENT=simd` default + `GOEXPERIMENT=` scalar + `-tags purego` + `test-race` + `oracle` + `conformance`) green before advancing.

### Wave 0 — Empirical Guardrails, Parallel Tests & Expanded Benchmark Suite
- **Goal**: Establish a fast local/CI feedback loop with `GOEXPERIMENT=simd` as the default `Makefile` workflow, and lock in quantitative baselines for every incumbent loss, cliff, SIMD regression, and GC pause *before* changing architecture or kernels.
- **Included Top-10 Items**: **#10** (testing, CI, benchmark suite & tooling foundation).
- **Packages / Files Touched**: `*_test.go`, `Makefile`, `.github/workflows/ci.yml`, `benchmarks/`, `benchmarks/workloads/` (new), `benchmarks/incumbents/` (delete `sync.sh` & 22 copied files).
- **Concrete Steps**:
  1. Add `t.Parallel()` to all pure tests across `*_test.go` (skipping `testing.AllocsPerRun` tests).
  2. Split `api_test.go` (3,001 LOC) into `api_test.go`, `doc_test.go`, and `policy_test.go`.
  3. Keep `Makefile:8-9` defaulting to `GOEXPERIMENT ?= simd` and add targets: `test-short`, `test-scalar`, `test-race`, `test-purego`, `oracle`, `bench-ab`, `bench-layouts`, `bench-simd-tiers`, parallel/filtered `fuzz-smoke`; add Linux `-race` job to `.github/workflows/ci.yml`.
  4. Extract `benchmarks/workloads` (datasets + `math/big` oracles), update `benchmarks/` and `benchmarks/incumbents/` to import it directly, and delete `benchmarks/incumbents/sync.sh` + generated duplicates.
  5. Add **F9–F12** benchmarks (transcendentals p16/p34/p100 + incumbents, 20–38d inline `Parse`/`UnmarshalJSON`/`Scan`, `$1M+`/`e=-4,-6,-8` `AppendText`, `Decimal.Format`, `Div/p100`, `Sqrt/p100/p300`, `FromFloat64WithContext`, `simd` vs `scalar` sweep 6B–64 KB, `[]Decimal` GC scan) and record the Wave 0 baseline snapshot.
- **Exit Gates**:
  - `make test-short` completes in **<10 s** locally; `make test-race` passes with 0 races.
  - `make check` (`simd` + `scalar`) + `make conformance` + `make oracle` green; `sync.sh` removed.
  - Baseline numbers for F1–F12 recorded on quiet **AMD EPYC (AVX-512)** and **GB10 (ARM64 NEON)** hardware (provisioned via `$VASTAI_PERSONAL_API_KEY` from env only) for clean A/B comparison across Waves 1–7.
- **Feature-Parity Check**: Zero functional change; 100% existing tests & `portable-results.sha256` unchanged.

---

### Wave 1 — Modular 3-Tier Repository Architecture (`root` + `core/` + `internal/`) & Policy Setup
- **Goal**: Reorganize the flat 86-file monolith into the clean acyclic `root -> core/* -> internal/*` DAG, establish `internal/simd` (allowlisted `simd/archsimd` + multi-ISA runtime dispatch shell) and `internal/unsafeutil` (allowlisted `unsafe` + `purego` twin), and clean up unused stdlib imports (`reflect`, `doc.go` assertions).
- **Included Top-10 Items**: **#8**, scaffolding for **#2**, and hygiene items from **#4**.
- **Packages / Files Touched**: Root `*.go`, `core/{fixed,arith,limbs,ball,text,cost}/`, `internal/{simd,unsafeutil,tables,tariff,codec,testutil}/`, `tools/checkdeps/`, `tools/checkstate/`, `policy_test.go`, `doc_test.go`.
- **Concrete Steps**:
  1. Move `doc.go:224-235` compile-time interface assertions (`sql.Scanner`, `json.Marshaler`, etc.) into `doc_test.go`.
  2. Create `internal/unsafeutil` (`unsafe.go` + `purego.go` under `//go:build purego`) and replace `cost.go`'s 3 `reflect.TypeFor` calls with `unsafeutil.Sizeof` (dropping `reflect` from root).
  3. Create `internal/simd` (`dispatch_amd64.go`, `scan_amd64.go`, `scan_arm64.go`, `scan_scalar.go`, `arith_amd64.go`, `arith_arm64.go`, `arith_scalar.go`) targeting `simd/archsimd` directly (replacing buggy/emulated portable `simd` that lacks permute/rotate/interleave/FMA-lane/`ToBits()` intrinsics) with zero-`init()` branch-predicted runtime CPU-tier dispatch (`AVX512` → `AVX2` → `AVX` 128-bit → SWAR on `amd64`; baseline NEON on `arm64`) and per-tier differential test harness.
  4. Extract `internal/tables` (`float64_table.go`), `internal/codec`, `internal/tariff`, stdlib-only `internal/testutil` (moving `ValidRepresentationForTest` to root's `export_test.go`), and `core/{arith,limbs,text,cost}` (placing `RoundingMode` + `ContextSpec` in `core/arith`, keeping `ShapeOfSum` in root `decimal`, and re-exporting pure data type aliases in root) plus shells for `core/fixed` and `core/ball`.
  5. Update `tools/checkdeps` (acyclic DAG + allowlisted `simd/archsimd` in `internal/simd` + allowlisted `unsafe` in `internal/unsafeutil` + zero third-party deps), `tools/checkstate` (audit `./...`, zero mutable state & zero `init()` preserved), and `policy_test.go`.
- **Exit Gates**:
  - `make check`, `make test-scalar`, `make test-purego`, `make test-race`, `checkdeps`, `checkstate` all pass.
  - Cross-package leaf helpers in `core/arith` confirmed inlined via `-gcflags='-m=2'`.
  - Zero F1–F8 regressions vs Wave 0 baseline (`benchcmp -dominance`).
- **Feature-Parity Check**: All 11 capability groups intact; `Estimate*` cleanly accessible via `core/cost`.

---

### Wave 2 — Compact `Context`, `Context`-First API, `Session`/`Accumulator` & Unified Fast-Path Budget
- **Goal**: Land the clean greenfield v1 public API once—before kernel overhauls—removing all legacy `*WithContext`/`*WithBudget` wrappers and dead code so Waves 3–6 build directly onto compact `Context`, caller-owned `Session`/`Accumulator` scratch arenas, unified physical `Budget`, and DoS-safe `Error` diagnostics.
- **Included Top-10 Items**: **#9**.
- **Packages / Files Touched**: `context.go`, `session.go` (new), `accumulator.go` (new), `errors.go`, `core/cost/`, `internal/tariff/`, `display.go`, `text.go`, `decimal.go`, `sum.go`, `evaluation_budget.go`, all `*WithContext`/`*WithBudget` wrappers.
- **Concrete Steps**:
  1. Compact `Context` from **48B → 16B/24B** (`precision`, `emin`, `emax`, `traps`, `rounding`, `flags`, optional `*Budget`); introduce `ContextConfig`, `NewContext(ContextConfig)`, `MustNewContext(ContextConfig)`, and presets (`Decimal32`, `Decimal64`, `Decimal128`, `ExactContext`).
  2. Move contextual & transcendental ops onto `Context` methods (`ctx.Add`, `ctx.Mul`, `ctx.Div`, `ctx.FMA`, `ctx.Sqrt`, `ctx.Pow`, `ctx.PowDecimal`, `ctx.Exp`…`ctx.Atanh`, `ctx.Sum`, `ctx.Dot`, `ctx.FromRat`, `ctx.FromFloat64`; generic `ParseContext[T Literal]`); trim `Decimal` from ~108 → ~38 everyday methods.
  3. Implement goroutine-local `Session` (`ctx.NewSession()`, sticky `Conditions`, latched `Err()`, reusable scratch arena hooks for Waves 4–5) and `Accumulator` (`Add`, `AddMul`, `AddSeq(iter.Seq[Decimal])`, `Result`, `Reset`, incremental pre-alloc `Budget` checks).
  4. Unify `Budget` around physical axes (`MaxInputBytes`, `MaxInputDigits`, `MaxDigits`, `MaxOutputBytes`, `MaxAllocBytes`, `MaxWork`), expose all budgeted ops uniformly on `Context` (`BudgetContext(b).Sum`, `.ParseJSON`, `.Scan`, `.Text`, `.FromBigInt`, `.BigInt`, `.Rat`, `.NewTwosComplement`, `.Compose`), remove `go:noinline` quadratic slow-path mirror gates from fast paths, and replace hardcoded Go 1.27.1 `heapAddrBits` (`integer.go:200-230`) with portable guards in `internal/tariff`.
  5. Generalize `Error.Resource` (`BudgetAxis`) + `Error.Limit` across all families; cap `Error.Error()` input rendering to 64B and prevent multi-MB `Error.Input` heap copies.
  6. Apply ergonomic fixes: `Text() (string, error)`, explicit mode on `Fixed(places int32, mode)` / `Scientific(digits uint32, mode)`, `Round(places int32, mode)`, `FromInt`/`FromUint`, `IsPositive`/`IsNegative`/`IsInteger`/`Clamp`, `NullOf(d)`, `Conditions.{Has,IsExact,Trappable}`, remove dead `Clamped`.
- **Exit Gates**:
  - `unsafe.Sizeof(Context{}) <= 24`; `FMA` stack frame drops sharply from 184B.
  - `Decimal` exported method count **≤45** (down from 108); `Accumulator.AddSeq` allocates **0 B/op** on inline streams; `Session` multi-step chain passes oracle/conformance suites.
  - Multi-MB malformed JSON/text parse errors allocate bounded snippets only (`<256 B`).
- **Feature-Parity Check**: All 11 capability groups verified via updated `api_test.go`, `tools/oracle`, and `make conformance`.

---

### Wave 3 — Memory Layout Redesign (`Decimal` Single-Alloc `noscan` Base-$10^{18}$ Limbs, `core/fixed` & SQL/GC Closure)
- **Goal**: Replace GC-scanned 2-alloc base-$10^9$ `slowCoefficient` with single-alloc `noscan` base-$10^{18}$ `[]uint64` limbs, ship pointer-free `core/fixed.Dec64`/`Dec128`, and close all 3 `F8Database` incumbent shortfalls.
- **Included Top-10 Items**: **#4** + base-$10^{18}$ storage foundation of **#3**.
- **Packages / Files Touched**: `decimal.go`, `core/limbs/`, `core/fixed/` (new), `sql.go`, `sum.go`, `equality.go`, `coefficient.go`, `internal/unsafeutil/`.
- **Concrete Steps**:
  1. Reorder `Decimal` (32B: `slow *uint64` at offset 0, `words uint128` at 8..23, `meta uint64` with 29-bit `slowLen` + `reduced` bit at 24..31); eliminate `slowCoefficient` struct; reconstruct slow slices via `unsafeutil.Slice` (with `//go:build purego` twin).
  2. Migrate slow coefficient representation across `core/limbs` and root consumers from base-$10^9$ `uint32` to native **base-$10^{18}$ `uint64`** limbs; shrink `coefficientView` inline array to `[3]uint64`; reorder `SumShape` 40B → 32B.
  3. Implement pointer-free `noscan` `core/fixed.Dec64` (16B) and `core/fixed.Dec128` (24B) + `NullDec64`/`NullDec128` with inline arithmetic (`Add`, `Sub`, `Mul`, `Div`, `Quantize`, `Compare`, `Parse`, `AppendText`, SQL/JSON) and 0-alloc `Decimal` conversions.
  4. Fix SQL hot paths (`sql.go`): pointer-based zero-box `SQLDecimal` binding (`(*SQLDecimal).Decompose`), direct shape budget check on `SQLDecimal` (no `Decompose`/`Compose` round-trip), type-switch before `reflect` in `scanDecomposer`, fast paths for `uint64`/`int`/small exact `float64` in `Scan`, and base-$10^{18}$/base-$10^4$ limb bridge in `core/limbs` for `pgx/v5`.
- **Exit Gates**:
  - `slow` values >81 digits (`mul/54x54`, `digits128`, `Div/p100`) drop from **2 allocs → 1 alloc** and **-50% heap bytes**; `PtrBytes(Decimal) == 8`.
  - `F12` GC benchmark: 2M `[]core/fixed.Dec128` mark time **≤0.50 ms** (**≥2.5× faster** than `[]Decimal` 1.29 ms).
  - `F8Database/sqldecimal-compose`: **≤13 allocs/op, ≤495 B/op** on arbitrary-precision `Decimal` (closes & beats `apd` shortfall); `null-roundtrip` `ns/op` closed on `Decimal`; `valuer-scan` and `null-roundtrip` `B/op` parity against fixed-19-digit `govalues` achieved via pointer-free **`core/fixed.Dec64`/`NullDec64`** (16B/24B `noscan`, since 32B `Decimal`/48B `NullDecimal` structurally pay +32B/+48B when boxed into `driver.Value` to retain 38-digit arbitrary precision).
  - Default (`simd`), `scalar`, and `-tags purego` all pass bit-identically.
- **Feature-Parity Check**: Exact 38-digit inline 0-alloc band, arbitrary precision, `int32` exponents, and full SQL driver matrix preserved.

---

### Wave 4 — Core Arithmetic Hot Paths, Cross-Arch Subquadratic Kernels & Arithmetic SIMD (`internal/simd` + `core/limbs` + `core/fixed`)
- **Goal**: Crush `Div/p100` (3× loss), `Sqrt/p100/p300` (84% `divideLimbs`), `arm64` multiply, >128-limb `MulWithContext` (15–30× cliff), `ContextAddGap` (32×), `F6TightArith` inlining, `Pow`, `FromBigInt`/`FromRat`, native map keys, AND ship multi-ISA `archsimd` batch/limb arithmetic kernels.
- **Included Top-10 Items**: **#2** (arithmetic/batch/limb SIMD), **#3** (kernels), **#5**.
- **Packages / Files Touched**: `internal/simd/arith_*.go`, `core/arith/`, `core/limbs/`, `core/fixed/`, `arithmetic.go`, `multiply.go`, `division.go`, `integer_division.go`, `quantize.go`, `rounding.go`, `sum.go`, `fma.go`, `context_arithmetic.go`, `context_arithmetic_stream.go`, `sqrt.go`, `pow.go`, `integer.go`, `rational.go`, `equality.go`, `key.go` (new).
- **Concrete Steps**:
  1. **Multi-ISA Arithmetic SIMD (`internal/simd/arith_*.go`)**: Implement runtime-dispatched AVX-512 (`Int64x8`/`Uint64x8`), AVX2 (`Int64x4`/`Uint64x4`/`Uint32x8.MulWidenEven` `VPMULUDQ`), and arm64 NEON (`Int64x2`) kernels for: (a) vectorized same-scale `Sum` & batch `Add`/`Sub`/`Cmp` on `[]core/fixed.Dec64` & `[]Decimal` runs, (b) 4-wide `VPMULUDQ` scaling for mixed-scale `Sum`, (c) 4-wide `VPMULUDQ` multi-limb MAC (`mulSmall`/product accumulation), and (d) vectorized limb `Add`/`Sub`/`Cmp` with bitmask carry propagation.
  2. **Cross-Arch Multiply & Squaring (`core/limbs`)**: Enable base-$10^{18}$ Comba/Karatsuba on `amd64`, `arm64`, `ppc64le`, `riscv64`, `s390x`; fuse `bits.Add64` (`ADDQ`+`ADCQ`) & eliminate Comba BCE; replace 33 KB stack frames with ~4 KB stack cap + workspace/heap Karatsuba + **Toom-3** (>~300 limbs); add symmetric **`fillSquare`**.
  3. **Subquadratic Division & Modular Ops (`core/limbs`, `division.go`, `integer_division.go`)**: Base-$10^{18}$ Möller–Granlund 2-by-1 reciprocal Knuth-D + recursive **Burnikel–Ziegler** (>~24 limbs); factor-direct `inlineDivExact` (no per-digit `Div64` on `/5`, `/25`, `/40`); 64/128-bit `mulMod`/`powMod` + Barrett reduction + limb-wise `classifyIntDiv`.
  4. **Karatsuba/Newton `Sqrt`, Fast `Pow`, Subquadratic Radix & 128-Bit `FromRat`/`Rat`**: Support `k < 0` in `sqrtContextInline`; Zimmermann Karatsuba `SqrtRem` / Newton inverse-sqrt; `math.Log10` ± 4 ULP & negative/budgeted inline fast paths in `pow.go`; divide-and-conquer binary↔base-$10^{18}$ radix conversion in `core/limbs` (`FromBigInt`/`BigInt`/`TwosComplement`); 128-bit `FromRat`/`Rat` + $5^{27}$ batching.
  5. **Inline Leaf Fast Paths, Context Fixes & `Decimal.Key()`**: `<80`-cost inlineable leaves for `Add`/`Sub`/`Mul`/`Compare`/`Quantize`; split `addExact`/`subExact`; `[32]` `&31` BCE-free `pow10Words`/`pow10Reciprocals`; inline `shiftStream`; zero/far-gap shortcuts for `ContextAddGap`; Mulders' short-product + single-pass scratch multiply replacing 3-pass `contextRunStream`; fast `wide256.digits`/`contextRoundWide`; zero-division `Hasher.Hash` + comparable `Decimal.Key() Key`.
- **Exit Gates**:
  - `Div/p100`: **≤105 ns/op** (beats `ericlagergren` 114 ns & `apd` 230 ns — **≥3.2× faster** than 341 ns).
  - `Sqrt/p100` **≤500 ns** (≥4× faster); `sqrt/601p300` **≤2.5 µs** (≥4× faster); `pow365-d128` **≤250 ns** (≥8× faster).
  - `F6TightArith`: `add19`/`mul19` **≤2.5 ns** (≥1.8× faster), `cmp19` **≤1.2 ns** (≥2× faster); `ContextAddGap` **≤15 ns** (≥10× faster).
  - Vectorized `Sum` on same-scale `[]core/fixed.Dec64` / `[]Decimal`: **3×–6× faster** than Wave 0 scalar; `F2Aggregate/mixed1000` **≥1.5× faster**.
  - `F5MapKey` using `Decimal.Key()`: **0 allocs/op**, ≥3× faster than `string1024`; `arm64` `Mul` **≥3× faster**; >128-limb `MulWithContext` **≥10× faster**; `FromBigInt`/`BigInt` (5,000d) **≥20× faster**.
  - Every `internal/simd` arithmetic tier (`AVX-512` / `AVX2` / `AVX-128` / `NEON`) verified bit-identical to scalar twin and validated via `benchcmp -dominance` on quiet **AMD EPYC (AVX-512)** and **GB10 (ARM64 NEON)** hosts.
- **Feature-Parity Check**: `tools/oracle` differential (all 8 modes, guards, traps) and `make conformance` 100% green.

---

### Wave 5 — Transcendental Engine Overhaul (`core/ball`, Zero-Alloc `p ≤ 34` Tang/Gal Fast Path & Subquadratic Algorithms)
- **Goal**: Eliminate the `Exp/p16` and `Atan` incumbent losses by >20×–35×, remove 6–16 KB per-call heap arenas, upgrade high-precision convergence to subquadratic AGM/binary-splitting, and eliminate monolithic `evalKind` switch overhead.
- **Included Top-10 Items**: **#1**.
- **Packages / Files Touched**: `core/ball/` (new), `internal/tables/` (generous Tang/Gal & constant tables), `exp.go`, `log.go`, `pow.go` (large-power ball path), `pow_decimal.go`, `trigonometric.go`, `hyperbolic.go`, `elementary.go` (retire `enclosure.go`).
- **Concrete Steps**:
  1. Build `core/ball` binary-radix (`base 2^64`) midpoint-radius `Ball` type + stack `[256]uint64` scratch + reusable `Workspace` (wired into `decimal.Session`).
  2. Build Tier-1 zero-alloc stack-only `p ≤ 34` (128-bit & 256-bit) generous Tang/Gal table + polynomial evaluators for `Exp`, `Ln`, `Log10`, `Sin`, `Cos`, `Tan`, `Atan`, `Asin`, `Acos`, `Atan2`, `Sinh`, `Cosh`, `Tanh`, `Asinh`, `Acosh`, `Atanh`, `PowDecimal` with certified error bounds and automatic Tier-2 TMD fallback.
  3. Implement Tier-2 subquadratic algorithms in `core/ball`: binary-splitting Chudnovsky $\pi$, binary-splitting/AGM $\ln 2, \ln 10$ (cached in `Workspace` + generous precomputed tables in `internal/tables`), 8-bit table + AGM `Ln`, adaptive halving + Paterson-Stockmeyer / binary splitting + `sqr` for `Exp`/`Sin`/`Cos`/`Sinh`/`Cosh`, adaptive half-angle `Atan`, single-pass `sinCos`/`exp(2a)` for `Tan`/`Tanh`, Newton reciprocal/inv-sqrt.
  4. Upgrade `PowDecimal`: direct $y = \pm 0.5 \to \text{Sqrt}$ dispatch, inline `exponentNumerator`, modular power-residue prefilter before `intRoot`, `math.Pow` seed, exponential `valuationLadder`.
  5. Replace central `evalKind` switch (`exp.go:171`) with direct per-function certifying drivers.
- **Exit Gates**:
  - `Exp/p16`: **≤300 ns/op, 0 B/op, 0 allocs** (beats all 3 incumbents by **>20×**; down from 8,549 ns / 6,144 B).
  - `Atan/p16`: **≤600 ns/op, 0 B/op, 0 allocs** (beats `ericlagergren` 23.5 µs by **>35×**; down from 35.4 µs / 9.5 KB).
  - `Atan/p34`, `Exp/p34`, `Ln/p34`, `Sin/p16`, `PowDecimal/p34`: **≥10× speedup & 0 allocs**; `PowDecimal(0.5)` **≥50× speedup**.
  - Full `docs/reference/correct-rounding.md` verification suite + TMD boundary vectors + `math/big` oracle pass 100% across all 8 rounding modes.
- **Feature-Parity Check**: All 19 algebraic/transcendental functions (`Sqrt`, `Pow(int32)`, plus 17 adaptive elementary/trig/hyperbolic functions), exact-or-refuse (`ExactContext`), exact ties, guards, traps, and `BoundEvaluation` preserved 100%.

---

### Wave 6 — Multi-ISA Scan/Parse/Format SIMD, High-Throughput I/O Codecs & Dragonbox Float64 (`internal/simd` + `core/text` + `internal/tables`)
- **Goal**: Replace portable `digits_simd.go` with zero-spill multi-ISA `simd/archsimd` scan/parse/format kernels, eliminate 19→38 digit parsing/JSON cliffs, widen SWAR/SIMD formatting, ship zero-alloc `fmt.Formatter` + Go 1.27 `encoding/json/v2` + compact binary wire format, and accelerate `Float64` conversions with Dragonbox and uncompressed O(1) tables.
- **Included Top-10 Items**: **#2** (scan/parse/format SIMD), **#6**, **#7**.
- **Packages / Files Touched**: `internal/simd/scan_*.go`, `core/text/`, `internal/codec/`, `internal/tables/`, `tools/float64table/`, `parse.go`, `scan.go`, `text.go`, `display.go`, `encoding.go`, `json.go`, `sql.go`, `float64.go`, `coefficient.go`.
- **Concrete Steps**:
  1. **Multi-ISA Scan/Parse/Format SIMD (`internal/simd/scan_*.go`)**: Replace buggy/emulated portable `digits_simd.go` with direct `simd/archsimd` branch-predicted AVX-512 / AVX2 / AVX-128 and baseline arm64 NEON kernels exploiting hardware permute/rotate/interleave/FMA-lane/`ToBits()` intrinsics (`VPRORVD`, `VPERMI2Q`, `InterleaveLoGrouped`, `VINSERTI128`, `VMLA`, `VPMADDUBSW`, `VPMADDWD`, `VPMULHUW`, `VPSHUFB`) for: (a) zero-spill `DigitSpan`/`ZeroSpan` (`ToBits()`/`IsZero()`/`ReduceMax()`) over both `string` and `[]byte`, (b) structural delimiter / JSON-quote / escape scanner, (c) 16/32-digit ASCII→binary (`VPMADDUBSW`/`VPMADDWD` on amd64; `ConcatEven`/`MulAdd`/`MulWidenLo` on NEON), and (d) 16-digit binary→ASCII (`Uint16x16.MulHigh` + `VPSHUFB` + generous 2/4-digit ASCII LUTs) + SIMD trailing-zero strip. Delete old portable `digits_simd.go`.
  2. **Unified 128-Bit Single-Pass Parser (`core/text`)**: Merge `parseInline` + `parseJSONBareInline` into 1..38-digit `uint128` SWAR+SIMD parser with in-register dotted consume + tri-state status (`inlineOK`/`deferSlow`/`syntaxErr`), eliminating all 6-pass JSON & 2-pass SQL retries; expose `core/text.ParsePrefix`.
  3. **Unified Wide-Scale Formatter, Zero-Alloc `fmt.Formatter` & Limb-Wise Slow Display**: Consolidate 4× formatter into `core/text` covering `w < 1e16` & `e ∈ [-8, 0]`; stream inline `Decimal.Format` from stack `[inlineTextMax]byte` (0 allocs); rewrite slow `displayPlan.emit`/`round` limb-by-limb on base-$10^{18}$ limbs.
  4. **JSON v2, `QuotedDecimal`, Binary Wire & `NullDecimal` Completeness**: Implement `MarshalJSONTo(*jsontext.Encoder)` / `UnmarshalJSONFrom(*jsontext.Decoder)` on `Decimal` & `NullDecimal` (honoring `json.StringifyNumbers` / `json:",string"`); add `QuotedDecimal`/`NullQuotedDecimal` + `AppendJSON`/`AppendJSONString`; fix `NullDecimal.UnmarshalJSON(" null ")` (`trimJSONSpace`); implement `AppendBinary`/`MarshalBinary`/`UnmarshalBinary` (+ budgeted) on `Decimal` & `NullDecimal`; add `Text*` interfaces to `NullDecimal`; optimize 2/3/5/6/7-byte loads in `coefficient.go`.
  5. **Dragonbox & Uncompressed Base-$10^{18}$ Float64 Tables**: Replace `strconv.AppendFloat` round-trip in `FromFloat64` with Dragonbox reusing `float64Powers`; expand `Float64()` (`e ∈ [-22, +22]` + Eisel–Lemire 1-word + `Float64Approx`) and `FromFloat64WithContext` (all normal exponents); regenerate `float64DyadicLimbs` uncompressed in native base-$10^{18}$ `uint64` via `tools/float64table`.
- **Exit Gates**:
  - `GOEXPERIMENT=simd` (`archsimd`) matches or beats scalar at **every** length from 6B to 64 KB (**0% regression** at 6–256B, **≥3×–8× over SWAR** on ≥256B `DigitSpan`/`ZeroSpan` for both `string` and `[]byte`), verified across `AVX-512` / `AVX2` / `AVX-128` on quiet **AMD EPYC** and `NEON` on quiet **GB10** via `benchcmp -dominance`.
  - `Parse` 22d/34d inline: **≤15 ns/op, 0 allocs** (**≥3× faster** than 45.3 ns); `UnmarshalJSON` 22d/34d: **≤18 ns/op, 0 allocs** (**≥5× faster** than 90.5 ns).
  - `AppendText` at `$1M+`, `e=-4`, `e=-6`, `e=-8`: **≤10 ns/op** (eliminating +50–59% cliff); `Decimal.Format` inline: **≤45 ns, 0 allocs** (in `fmt.Fprintf`).
  - `encoding/json/v2` marshal/unmarshal inline `Decimal` & `NullDecimal`: **0 allocs/op**; `Binary` round-trip inline **≤10 ns, 0 allocs, 3–5B** for money.
  - `FromFloat64`: **≤8 ns/op, 0 allocs** (**≥3× faster**); `FromFloat64WithContext(1e-6)`: **≥5× faster**.
- **Feature-Parity Check**: Full fuzz suite (`fuzz-smoke`), RFC 8259 JSON corpus, `strconv` bit-identity for `FromFloat64`, multi-ISA vs scalar differential tests, and `fmt` verb tests pass 100%.

---

### Wave 7 — Documentation, Cookbook, Migration Guide & Final Competitive Sign-Off
- **Goal**: Bring documentation, runnable examples, power-user `core/` guides, migration cheat sheets, and cross-platform competitive benchmarks fully in sync with the target v1 architecture, verifying dominance across all build profiles and platforms.
- **Included Top-10 Items**: **#10** (docs, onboarding, final sign-off).
- **Packages / Files Touched**: `README.md`, `ARCHITECTURE.md`, `CONTRIBUTING.md`, `doc.go`, `example_test.go`, `docs/api-guide.md`, `docs/cookbook.md`, `docs/interop.md`, `docs/rationale.md`, `docs/reference/semantics.md`, `docs/reference/correct-rounding.md`, `docs/core-guide.md` (new), `docs/migration.md` (new), `testdata/portable-results.sha256`.
- **Concrete Steps**:
  1. Rewrite `README.md` Quick Start (idiomatic error handling + `Session`/`Accumulator` showcase), update panic guarantees from "only `MustParse` panics" to "only `Must*` constructors (`MustParse`, `MustNewContext`) panic", document `GOEXPERIMENT=simd` multi-ISA `simd/archsimd` runtime dispatch, and refresh the F1–F12 benchmark table from fresh interleaved 10-round runs (`make bench-incumbents BENCH_COUNT=10`).
  2. Author `docs/core-guide.md` documenting `core/{fixed,arith,limbs,ball,text,cost}` for power users and driver/codec authors, and `docs/migration.md` with side-by-side migration recipes from `shopspring/decimal`, `cockroachdb/apd`, and `govalues/decimal`.
  3. Expand `docs/cookbook.md` (invoice allocation, untrusted HTTP/JSON budgets, JS/TS `QuotedDecimal` & `json/v2` `StringifyNumbers`, `Accumulator`/`iter.Seq` DB streaming, `core/fixed` columnar storage) and add runnable examples in `example_test.go` for every feature family.
  4. Run full release-gate verification across `linux/amd64`, `linux/arm64`, `darwin/arm64`, `windows/amd64`, `linux/386`, and `js/wasm` in `GOEXPERIMENT=simd`, scalar (`GOEXPERIMENT=`), and `-tags purego` profiles.
- **Exit Gates**:
  - `TestDocumentationCodeBlocksAreExamples` and `TestCorrectRoundingClaimsCiteReference` pass 100%.
  - `benchcmp -dominance -ref decimal` on quiet **AMD EPYC (`amd64` AVX-512)** and **GB10 (`arm64` NEON)** instances (10 interleaved rounds, provisioned safely via `$VASTAI_PERSONAL_API_KEY`) shows **zero incumbent shortfalls** across F1–F12 (arbitrary-precision `Decimal` leads F1–F7, F8 `sqldecimal-compose` + `null-roundtrip` `ns/op`, and F9–F11; pointer-free `core/fixed.Dec64`/`NullDec64` closes F8 `valuer-scan` and `null-roundtrip` `B/op` parity against fixed-19-digit `govalues` and leads F12 GC/batch) plus monotonic wins across `AVX-512` / `AVX2` / `AVX-128` / `NEON` vs scalar.
  - `portable-results.sha256` bit-identical across all 6 target platforms, all runtime SIMD ISA tiers (`AVX-512`/`AVX2`/`AVX-128`/`NEON`), scalar, and `purego`.

---

## 6. Zero-Shrinkage Feature Parity Matrix

Every capability from the Phase 1 baseline inventory is explicitly preserved in the target v1 architecture:

| # | Baseline Capability Group | Target Home / API (v1) | Zero-Shrinkage Guarantee |
| --- | --- | --- | --- |
| 1 | **Value Model**: Finite, immutable, thread-safe arbitrary-precision `coeff × 10^int32`, zero value `0`, cohort/scale preservation (`Exponent`, `CoefficientDigits`), explicit `Reduce`, non-comparable guard, no global state, panics only in `Must*` | Root `Decimal` (32B, single-alloc `noscan` base-$10^{18}$ slow limbs) + additive `core/fixed.{Dec64,Dec128}` | Full arbitrary precision, full `int32` exponent, 0-alloc 38-digit inline band, `_ [0]func()` compile-time guard, and zero mutable result-affecting package state preserved 100%. |
| 2 | **Constructors**: `Zero`, `One`, `New`, `FromInt64`, `FromUint64`, `FromBigInt`, `NewInt128`, `NewTwosComplement`, `FromRat*`, `FromFloat64*`, generic `Parse*`, `MustParse`, `ParseJSONWithBudget` | Root constructors + generic `FromInt`/`FromUint` + `ParseContext` + `BudgetContext(b).{ParseJSON,FromBigInt,NewTwosComplement}` + `core/text.ParsePrefix` | All exact, shortest, rounded-to-exponent, rounded-to-context, and budgeted constructors preserved (and accelerated). |
| 3 | **Core Arithmetic**: Exact + context `Add`, `Sub`, `Mul`, `Div`, `Quo`, `Rem`, `RemNear`, `DivToExponent`, `Sum`, `FMA` | Exact bare methods on `Decimal`; contextual forms on `Context` (`ctx.Add`…`ctx.FMA`, `ctx.Sum`, `ctx.Dot`) & `Session` + `Accumulator` + `core/fixed` SIMD batch ops | Every exact, context-rounded, fixed-exponent, and budgeted arithmetic op preserved with bit-identical GDA semantics. |
| 4 | **Rounding & Scale**: All 8 `RoundingMode`s (`TiesToEven`..`Exact`), `Quantize`, `RoundToIntegral`, `RoundToPrecision`, `RoundToMultiple`, `Reduce` | Root `RoundingMode` (`= core/arith.RoundingMode`, all 8 modes) + `Decimal.{Quantize,Round,RoundToPrecision,RoundToIntegral,RoundToMultiple,Reduce}` + `Context` forms + `core/arith.RoundPolicy` | All 8 rounding modes and single-round targets preserved; `Round(places, mode)` added as intuitive complement. |
| 5 | **Comparison, Selection & Hashing**: `Compare`, `Equal`, `IsZero`, `Sign`, `Neg`, `Abs`, `Min`, `Max`, `CompareFloat64`, `Hasher` | Root `Decimal` methods (+ `IsPositive`/`IsNegative`/`IsInteger`/`Clamp`), zero-div `Hasher`, plus comparable `Decimal.Key() Key` | Cohort-invariant numeric equality/hashing preserved; native map keys unlocked without sacrificing `Decimal` non-comparability. |
| 6 | **Correctly Rounded Algebraic & Transcendental Math**: 19 functions — `Sqrt`, `Pow(int32)`, plus 17 adaptive functions (`PowDecimal`, `Exp`, `Ln`, `Log10`, `Sin`, `Cos`, `Tan`, `Asin`, `Acos`, `Atan`, `Atan2`, `Sinh`, `Cosh`, `Tanh`, `Asinh`, `Acosh`, `Atanh`) | Exact `Sqrt`/`Pow` on `Decimal`; all 19 functions (exact-or-refuse via `ExactContext`, correctly rounded via `Context`/`Session`) backed by `core/ball` & `core/limbs` | 100% of all 19 functions preserved with certified enclosures, exact-or-refuse semantics, exact ties, and all-mode correct rounding. |
| 7 | **Contexts, Conditions & Errors**: Immutable `Context` (precision, rounding, `ExponentGuards`, traps, `Budget`, IEEE 32/64/128 presets), `Conditions` (incl. `Increased`/`Decreased`, `Direction`), structured `*Error` + 17 `ErrorCode`s | Compact 16–24B `Context` (`NewContext(ContextConfig)`, `MustNewContext`, `BudgetContext`, `ctx.Spec()`, presets), `Conditions` (+ `Has`/`IsExact`/`Trappable`), `*Error` (with full `BudgetAxis` `Resource`/`Limit` & DoS-safe truncation) + all 17 `ErrorCode`s | Full GDA context, guard, trap, direction, and `errors.Is`/`errors.As` semantics preserved (only unused `Clamped` removed or kept private). |
| 8 | **Resource Budgets & Cost Estimation**: Pre-allocation `Budget` across 5 axes without changing results, `Shape`/`SumShape`/`Cost`, 32 `Estimate*`, `BoundEvaluation` | `core/cost` (32 `Estimate*`, `BoundEvaluation`, `Budget`, `Shape`, `SumShape`, `Cost` taking `core/arith.ContextSpec`), root pure data aliases + `ShapeOfSum`, and unified `Context`/`BudgetContext(b)` ops | All pre-allocation DoS caps, estimators, and `ErrInsufficientStorage` refusals preserved with cleaner physical axes & zero fast-path penalties. |
| 9 | **Display & Formatting**: Canonical `Text`/`String`/`AppendText`, `Fixed`/`Scientific`/`Engineering` (+ `Append*` & options/budget), `fmt.Formatter` (`%v %+v %#v %s %f %e`) | Root display methods (explicit `mode` on `Fixed`/`Scientific`, magic-free `Text()`, `BudgetContext(b).Text(d)`) + zero-alloc `Format` + `core/text` SWAR/SIMD formatters | All display styles, rounding options, budgets, `Append*` zero-alloc paths, and all `fmt` verbs/widths/precisions preserved. |
| 10 | **Interop & Stdlib**: `encoding.Text*`, JSON (`Decimal` & `NullDecimal`), `database/sql` (`Valuer`, `Scanner`, `NullDecimal`, `SQLDecimal`, `Compose`), `Int64`, `Uint64`, `BigInt`, `Rat`, `CoefficientInt128`, `AppendTwosComplement`, `Float64`, `Float64Rounded` | Root codecs + added `encoding.Binary*`, `encoding/json/v2` (`MarshalerTo`/`UnmarshalerFrom`), `QuotedDecimal`, `AppendJSON`, `Float64Approx`, complete `NullDecimal` interfaces, and `core/limbs` base-10⁴ `pgx` bridge | Every existing stdlib contract and numeric interchange preserved (and strictly expanded); zero-box `SQLDecimal` closes F8 shortfalls. |
| 11 | **Verification & Portability**: Bit-identical cross-platform results (amd64/arm64/386/wasm), scalar/SIMD parity, decTest conformance, `math/big` oracle, fuzzing, incumbent benchmarks | `make check` (`GOEXPERIMENT=simd` default + `test-scalar` + `test-purego` + `test-race`), multi-ISA differential tests, `conformance`, `oracle`, `fuzz-smoke`, `benchmarks/workloads` F1–F12 | All existing verification guarantees preserved and expanded with multi-ISA parity, `-race`, `purego`, parallel tests, and F9–F12 gates. |
