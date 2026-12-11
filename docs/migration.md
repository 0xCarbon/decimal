# Migration guide

Side-by-side migration recipes for teams moving to
`github.com/0xCarbon/decimal` from `shopspring/decimal`,
`cockroachdb/apd/v3` or `govalues/decimal`.

Before porting, note three library-wide invariants that eliminate common
classes of production bugs:

1. **No implicit rounding and no global state.** Exact arithmetic lives on
   `Decimal` and never rounds silently. Any rounding or precision cap is
   explicit on a method argument or an immutable `Context`. There are no
   package-level mutable globals (`DivisionPrecision`, `MarshalJSONWithoutQuotes`,
   etc.).
2. **No panics on runtime input.** Every operation returns a typed `*Error`
   wrapping an `ErrorCode` (`errors.Is`). Only the two `Must*` constructors
   (`MustParse`, `MustNewContext`) panic.
3. **Unambiguous rounding names.** The zero `RoundingMode` is `TiesToEven`
   (banker's rounding is TiesToEven). Monetary code that rounds ties away
   from zero selects `TiesAwayFromZero` (commercial rounding is
   TiesAwayFromZero) explicitly.

Every `0xCarbon/decimal` Go block on this page is the body of a runnable
example in [example_test.go](../example_test.go) whose output `go test`
checks.

---

## Migrating from `shopspring/decimal`

### Conceptual differences

- **Errors instead of panics.** `shopspring`'s `Div` panics on division by
  zero and `RequireFromString` panics on bad input; `0xCarbon/decimal`
  returns `ErrDivisionByZero` / `ErrConversionSyntax` (only `MustParse` and
  `MustNewContext` panic).
- **No global `DivisionPrecision`.** `shopspring`'s `a.Div(b)` reads a
  package-level variable and silently rounds to 16 decimal places. Here,
  `a.Div(b)` returns an exact terminating quotient (`1 / 4 == 0.25`) and
  refuses non-terminating quotients (`1 / 3`) with a remedy pointing to
  `ctx.Div(a, b)` (significant digits) or `ctx.DivToExponent(a, b, exp)`
  (fixed decimal places).
- **No global `MarshalJSONWithoutQuotes`.** `Decimal.MarshalJSON` emits a
  bare canonical JSON number; `QuotedDecimal` / `NullQuotedDecimal` (for
  `encoding/json` v1) and `json:",string"` / `jsonv2.StringifyNumbers(true)`
  (for Go 1.27 `encoding/json/v2`) emit quoted strings per field or per call
  with zero global state.
- **Explicit scale preservation.** `Parse("1.10")` keeps scale `-2` and
  formats as `"1.10"`. Use `Equal` / `Compare` / `Key()` for numeric
  equality across cohorts, and `Reduce()` to strip trailing zeros.

### API mapping

| `shopspring/decimal` | `github.com/0xCarbon/decimal` | Notes |
| --- | --- | --- |
| `decimal.NewFromString(s)` | `decimal.Parse(s)` | Generic over `string` and `[]byte` |
| `decimal.RequireFromString(s)` | `decimal.MustParse(s)` | One of the only two panicking helpers |
| `decimal.New(val, exp)` | `decimal.New(val, exp)` | Exact same signature; 0 allocs |
| `decimal.NewFromInt(n)` | `decimal.FromInt64(n)` / `decimal.FromInt(n)` | Zero-alloc inline |
| `decimal.NewFromFloat(f)` | `decimal.FromFloat64(f)` | Shortest round-trip digits (Dragonbox); use `FromFloat64Exact(f)` for exact binary value |
| `a.Add(b)`, `a.Sub(b)`, `a.Mul(b)` | `a.Add(b)`, `a.Sub(b)`, `a.Mul(b)` | Return `(Decimal, error)` — never panic on exponent overflow |
| `a.Div(b)` (uses global `DivisionPrecision`) | `a.Div(b)` (exact) or `ctx.DivToExponent(a, b, -places)` | Explicit scale and `RoundingMode` |
| `a.DivRound(b, places)` | `ctx.DivToExponent(a, b, -places)` | Single rounding, no global state |
| `a.Round(places)` (ties away from zero) | `a.Round(places, decimal.TiesAwayFromZero)` or `a.Quantize(-places, decimal.TiesAwayFromZero)` | Name `TiesAwayFromZero` explicitly |
| `a.RoundBank(places)` | `a.Round(places, decimal.TiesToEven)` | `TiesToEven` (banker's rounding is TiesToEven) |
| `a.Truncate(places)` | `a.Round(places, decimal.TowardZero)` | Truncates toward zero |
| `a.StringFixed(places)` | `a.Fixed(places, decimal.TiesAwayFromZero)` | Explicit mode; returns `(string, error)` |
| `decimal.MarshalJSONWithoutQuotes = false` | `decimal.QuotedDecimal{Decimal: d}` or `encoding/json/v2` `json:",string"` | Safe per-field/per-call quoting without globals |
| `decimal.NullDecimal` | `decimal.NullDecimal` / `decimal.NullOf(d)` | Full `sql`, `Text*`, `Binary*`, `JSON` v1 & v2 support |
| `a.Equal(b)`, `a.Cmp(b)` | `a.Equal(b)`, `a.Compare(b)` | Cohort-invariant numeric comparison |

### Side-by-side recipe

Before (`shopspring/decimal`):

```text
decimal.MarshalJSONWithoutQuotes = false // mutates package global
price := decimal.RequireFromString("19.99")
subtotal := price.Mul(decimal.NewFromInt(3))
perUnit := subtotal.DivRound(decimal.NewFromInt(7), 2)
raw, err := json.Marshal(perUnit)
```

After (`github.com/0xCarbon/decimal`):

<!-- example: Example_migrateShopspring -->
```go
price, err := decimal.Parse("19.99")
if err != nil {
	panic(err)
}
subtotal, err := price.Mul(decimal.FromInt64(3))
if err != nil {
	panic(err)
}
// Explicit rounding mode (never implicit 16-digit division).
ctx := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesAwayFromZero})
perUnit, _, err := ctx.DivToExponent(subtotal, decimal.FromInt64(7), -2)
if err != nil {
	panic(err)
}
// Quoted JSON for JS/TS without mutating global variables.
raw, err := json.Marshal(decimal.QuotedDecimal{Decimal: perUnit})
if err != nil {
	panic(err)
}
fmt.Println(subtotal, perUnit, string(raw))
// Output: 59.97 8.57 "8.57"
```

---

## Migrating from `cockroachdb/apd/v3`

### Conceptual differences

- **Immutable values instead of mutable `*apd.Decimal` pointers.** `Decimal`
  (32 bytes) and `Context` (24 bytes) are immutable values passed by value.
  There are no destination-pointer aliasing bugs (`c.Add(d, d, x)`) and no
  shared-pointer data races.
- **No NaN, ±Infinity, or negative zero.** `0xCarbon/decimal` is strictly
  finite. Domain errors (`0/0`, `x/0`, `Ln(-1)`) always return typed
  `*Error` values rather than propagating NaN.
- **`Session` replaces repeated `(Condition, error)` plumbing and reuses
  scratch.** Call `ctx.NewSession()` for multi-step formulas: `Session`
  accumulates sticky `Conditions`, latches the first error, short-circuits
  subsequent operations, and reuses internal limb scratch and a
  `core/ball.Workspace` across calls.
- **Correctly rounded transcendentals.** `Context.Sqrt`, `Context.Pow`,
  `Context.Exp`, `Context.Ln`, `Context.Log10`, `Context.PowDecimal` and
  all trigonometric/hyperbolic functions are correctly rounded in every
  rounding mode ([correct-rounding.md](reference/correct-rounding.md)),
  with no fixed guard-digit guess.

### API mapping

| `cockroachdb/apd/v3` | `github.com/0xCarbon/decimal` | Notes |
| --- | --- | --- |
| `apd.New(coeff, exp)` | `decimal.New(coeff, exp)` | Value, not pointer; zero allocs |
| `apd.NewFromString(s)` | `decimal.Parse(s)` | Rejects `NaN`/`Inf` with `ErrConversionSyntax` |
| `apd.BaseContext.WithPrecision(16)` | `decimal.NewContext(decimal.ContextConfig{Precision: 16, Rounding: ...})` | Presets: `ExactContext()`, `Decimal32()`, `Decimal64()`, `Decimal128()` |
| `apd.Context{MinExponent, MaxExponent}` | `ContextConfig{Guards: &ExponentGuards{Emin: ..., Emax: ...}}` | Guards require finite `Precision > 0` |
| `apd.RoundHalfEven` (= ties to even) | `decimal.TiesToEven` | Zero `RoundingMode` default |
| (= ties away from zero: `apd.RoundHalfUp`) | `decimal.TiesAwayFromZero` | Explicit ties-away-from-zero rule |
| (= ties toward zero: `apd.RoundHalfDown`) | `decimal.TiesTowardZero` | Explicit ties-toward-zero rule |
| `apd.RoundDown` / `apd.RoundUp` | `decimal.TowardZero` / `decimal.AwayFromZero` | Direction relative to zero |
| `apd.RoundFloor` / `apd.RoundCeiling` | `decimal.TowardNegativeInfinity` / `decimal.TowardPositiveInfinity` | Direction relative to ±∞ |
| `cond, err := c.Add(d, x, y)` | `d, cond, err := ctx.Add(x, y)` | Immutable return value + `Conditions` |
| `c.Quantize(d, x, exp)` | `d, cond, err := ctx.Quantize(x, exp)` | Precision overflow returns `ErrInvalidOperation` |
| `c.Quo(d, x, y)` | `d, cond, err := ctx.Div(x, y)` | `Quo` in `0xCarbon/decimal` is GDA integer quotient (`divide-integer`) |
| `c.QuoInteger(d, x, y)` / `c.Rem(d, x, y)` | `ctx.Quo(x, y)` / `ctx.Rem(x, y)` | Plus `ctx.RemNear(x, y)` |
| `c.Sqrt` / `c.Pow` / `c.Exp` / `c.Ln` / `c.Log10` | `ctx.Sqrt` / `ctx.PowDecimal` / `ctx.Exp` / `ctx.Ln` / `ctx.Log10` | Plus `ctx.Pow(x, int32)` and full trig/hyperbolic suite |
| `apd.Condition` bitmask | `decimal.Conditions` (`Has`, `IsExact`, `Direction`, `Trappable`) | Includes `Increased`/`Decreased` rounding direction |
| `apd.NullDecimal` | `decimal.NullDecimal` / `decimal.NullOf(d)` | Full `sql`, `Text*`, `Binary*`, `JSON` v1 & v2 |

### Side-by-side recipe

Before (`cockroachdb/apd/v3`):

```text
c := apd.BaseContext.WithPrecision(16)
// Configure ties away from zero (= ties away from zero: c.Rounding = apd.RoundHalfUp)
x, y, out := new(apd.Decimal), new(apd.Decimal), new(apd.Decimal)
if _, err := c.Add(x, a, b); err != nil {
	return err
}
if _, err := c.Exp(y, x); err != nil {
	return err
}
if _, err := c.Quantize(out, y, -4); err != nil {
	return err
}
```

After (`github.com/0xCarbon/decimal`):

<!-- example: Example_migrateAPD -->
```go
ctx := decimal.MustNewContext(decimal.ContextConfig{
	Precision: 16,
	Rounding:  decimal.TiesAwayFromZero,
	Guards:    &decimal.ExponentGuards{Emin: -383, Emax: 384},
})
s := ctx.NewSession()
x := s.Add(decimal.MustParse("1.5"), decimal.MustParse("2.25"))
y := s.Exp(x)
rounded := s.Quantize(y, -4)
if err := s.Err(); err != nil {
	panic(err)
}
fmt.Println(x, rounded, s.Conditions().Has(decimal.Inexact))
// Output: 3.75 42.5211 true
```

---

## Migrating from `govalues/decimal`

### Conceptual differences

- **Arbitrary precision in root `Decimal` + pointer-free fixed-width in
  `core/fixed`.** `govalues/decimal` caps coefficients at 19 digits and
  scales at `0..19` to keep its struct 16 bytes and pointer-free.
  `0xCarbon/decimal` gives you both worlds:
  - Use root **`decimal.Decimal`** (32 bytes, 0-alloc up to 38 digits,
    arbitrary precision beyond, full `int32` exponent, GDA `Context`,
    transcendentals, `Budget`) for domain logic that must never hit a
    19-digit overflow wall.
  - Use **`core/fixed.Dec64`** (16 bytes, `noscan`, 19 digits) and
    **`core/fixed.NullDec64`** (24 bytes, `noscan`)—or 38-digit `Dec128` /
    `NullDec128`—for GC-free columnar slices, order books, SIMD batch
    summation, and zero-pointer SQL scanning, converting to and from
    `decimal.Decimal` with zero allocations via `FromFixed64` / `ToFixed64`.
- **Signed exponent vs positive scale.** `govalues`'s `New(1999, 2)` takes
  a non-negative scale (`2` decimal places). `0xCarbon/decimal` uses a
  signed base-ten exponent (`New(1999, -2)` and `fixed.New64(1999, -2)`).
- **Non-comparable `Decimal` vs comparable `Key()`.** `govalues` allows
  `==` on its struct, which treats `1.1` and `1.10` as unequal. Root
  `Decimal` forbids `==` at compile time and provides `d.Equal(other)` plus
  zero-alloc `d.Key()` for `map[decimal.Key]V`.

### API mapping

| `govalues/decimal` | `github.com/0xCarbon/decimal` | Notes |
| --- | --- | --- |
| `decimal.Parse(s)` | `decimal.Parse(s)` or `fixed.Parse64(s)` | Generic over `string` and `[]byte` |
| `decimal.New(1999, 2)` (scale `+2`) | `decimal.New(1999, -2)` or `fixed.New64(1999, -2)` | Signed exponent `-2` = 2 decimal places |
| `a.Add(b)`, `a.Sub(b)`, `a.Mul(b)` | `a.Add(b)`, `a.Sub(b)`, `a.Mul(b)` | Root never overflows 19 digits; `fixed.Dec64` returns `fixed.ErrOverflow` |
| `a.Quo(b)` (rounds at 19 digits) | `a.Div(b)` (exact) or `ctx.Div(a, b)` / `ctx.DivToExponent(a, b, -s)` | Explicit precision or scale |
| `a.Round(scale)` (ties to even) | `a.Round(scale, decimal.TiesToEven)` | Explicit `RoundingMode` |
| `a.Ceil(s)` / `a.Floor(s)` / `a.Trunc(s)` | `a.Round(s, decimal.TowardPositiveInfinity)` / `TowardNegativeInfinity` / `TowardZero` | One uniform rounding API |
| `decimal.Sum(xs...)` | `decimal.Sum(xs...)` or `fixed.SumDec64(xs)` | SIMD-accelerated same-scale batch sum |
| `decimal.NullDecimal` | `decimal.NullDecimal` or `fixed.NullDec64` | `fixed.NullDec64` is 24B `noscan` for SQL scan parity |
| `a.Cmp(b)` / `a.Equal(b)` | `a.Compare(b)` / `a.Equal(b)` | Plus `d.Key()` for native `map[decimal.Key]V` |
| `a.Append(dst)` | `a.AppendText(dst)` | Implements `encoding.TextAppender` |

### Side-by-side recipe

Before (`govalues/decimal`):

```text
var cell decimal.NullDecimal
if err := cell.Scan([]byte("1234.56")); err != nil {
	return err
}
tax, err := cell.Decimal.Mul(decimal.MustParse("0.0825"))
if err != nil {
	return err
}
cents := tax.Round(2)
```

After (`github.com/0xCarbon/decimal` + `core/fixed`):

<!-- example: Example_migrateGovalues -->
```go
var cell fixed.NullDec64
if err := cell.Scan([]byte("1234.56")); err != nil {
	panic(err)
}
// Promote losslessly to arbitrary-precision Decimal when wider math is needed.
wide := decimal.FromFixed64(cell.Dec64)
exactTax, err := wide.Mul(decimal.MustParse("0.0825"))
if err != nil {
	panic(err)
}
cents, _, err := exactTax.Quantize(-2, decimal.TiesAwayFromZero)
if err != nil {
	panic(err)
}
stored, ok := decimal.ToFixed64(cents)
fmt.Println(cell.Valid, cell.Dec64, cents, stored, ok)
// Output: true 1234.56 101.85 101.85 true
```

---

## Next steps

- [Cookbook](cookbook.md) for invoice allocation, HTTP/JSON budgets, JS/TS
  quoting, `Session`, `Accumulator`, binary wire encoding and `Decimal.Key()`.
- [Interop guide](interop.md) for the full `database/sql` driver matrix,
  SQL `DECIMAL(p,s)` recipes, JSON v1/v2 and compact binary format.
- [Power-user `core/` guide](core-guide.md) for `core/fixed`, `core/arith`,
  `core/limbs`, `core/ball`, `core/text` and `core/cost`.
