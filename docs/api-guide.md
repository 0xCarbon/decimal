# API guide

How the package's API is organized and which call fits which job. The
package documentation (`go doc -all github.com/0xCarbon/decimal`) is the
reference for every function; the [semantics reference](reference/semantics.md)
states the rules they share. Every Go block on this page is the body of a
runnable example in [example_test.go](../example_test.go) whose output
`go test` checks, and a test keeps this page equal to it.

## A first program

<!-- example: Example -->
```go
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
fmt.Println(subtotal, tax, total)
// Output: 59.97 4.95 64.92
```

Multiplication is exact, so the tax keeps all six decimals until
`Quantize` rounds it to cents under the mode the code names.

## Naming

Everyday exact operations live on `Decimal`, and rounding, precision,
exponent guards, traps, transcendental functions and resource budgets live
on `Context`:

| Form | Signature shape | Meaning |
| --- | --- | --- |
| `x.Add(y)` | `(Decimal, error)` | exact result or refusal on `Decimal`, no quota |
| `ctx.Add(x, y)` | `(Decimal, Conditions, error)` | rounding under `ctx`, with conditions and `ctx`'s `Budget` |

`ExactContext()` (the zero `Context{}`) is exact, and `BudgetContext(b)`
attaches a `Budget` to it: `BudgetContext(b).Add(x, y)`,
`BudgetContext(b).Sum(xs...)`, `BudgetContext(b).ParseJSON(raw)` and
`BudgetContext(b).Scan(src)` are the budgeted exact forms. Fixed-target
rounding operations also live on `Context` (and `ParseToExponent` takes a
`Context`), using the context's rounding mode, traps and budget:

| Form | Signature shape | Adds |
| --- | --- | --- |
| `ctx.DivToExponent(x, y, target)` | `(Decimal, Conditions, error)` | one rounding to a stored exponent under `ctx`'s mode and budget |
| `ctx.RoundToMultiple(x, step)` | `(Decimal, Conditions, error)` | one rounding to a multiple under `ctx`'s mode and budget |
| `ctx.Sum(values...)` | `(Decimal, Conditions, error)` | exact accumulation rounded at most once under `ctx` |

Other suffixes follow the same pattern: `ToExponent` rounds once to a
stored exponent (`Context.DivToExponent`, `ParseToExponent`,
`Context.FromFloat64ToExponent`, `Context.FromRatToExponent`), `Append`
writes into a caller buffer (`Decimal.AppendText`, `Decimal.AppendBinary`,
`Decimal.AppendJSON`, `Decimal.AppendJSONString`, `NullDecimal.AppendText`,
`NullDecimal.AppendBinary`, `Context.AppendText`, `Context.AppendFixed`,
`Context.AppendScientific`, `Context.AppendEngineering`,
`AppendTwosComplement`), and package `core/cost` provides an `Estimate`
function per operation that returns its `Cost` from operand `Shape`s
(`ShapeOf(d)`, `ShapeOfSum(...)`) and `ctx.Spec()` before the call
(`EstimateAdd`, `EstimateParse`, `EstimateFixed`). The adaptive functions
(`Context.Exp` … `Context.Atanh`) have no completion estimate;
`core/cost.BoundEvaluation` turns their context's `Budget` into a heap
bound. Only `Must*` constructors (`MustParse`, `MustNewContext`) panic.

`Decimal` and `Context` are passed and returned by value. Methods on
`Decimal` have value receivers, except the decoders (`Scan`, `Compose`,
`UnmarshalText`, `UnmarshalJSON`, `UnmarshalJSONFrom`, `UnmarshalBinary`),
which set their pointer receiver only on success. Stateful helpers `Session`
(`ctx.NewSession()`) and `Accumulator` (`NewAccumulator()` /
`ctx.NewAccumulator()`) are goroutine-local pointer types.

## Choosing a call

| Task | Call |
| --- | --- |
| read a literal or user text | `Parse` (or `ParseContext(BudgetContext(b), s)` for untrusted input) |
| read text straight into a scale, SQL `CAST(text AS DECIMAL(p,s))` | `ParseToExponent(ctx, s, exp)` |
| exact sum, difference, product | `Add`, `Sub`, `Mul`, `Sum`, `NewAccumulator` |
| quotient that may not terminate | `ctx.Div(x, y)` (to p digits) or `ctx.DivToExponent(x, y, exp)` (to a scale) |
| integer quotient and remainder | `Quo`, `Rem`, `RemNear` (or `ctx.Quo`, `ctx.Rem`, `ctx.RemNear` with precision check) |
| x·y + z with one rounding | `ctx.FMA(x, y, z)` |
| dot product or streaming sum with one rounding | `ctx.Dot(xs, ys)`, `ctx.NewAccumulator()` (`Add`, `AddMul`, `AddSeq`) |
| multi-step formula with sticky conditions and one error check | `ctx.NewSession()` |
| square root, integer power | `d.Sqrt()`, `d.Pow(n)` (exact or refused), `ctx.Sqrt(d)`, `ctx.Pow(d, n)` |
| round to cents or another scale | `d.Quantize(exp, mode)` / `d.Round(places, mode)`, or `ctx.Quantize(d, exp)` / `ctx.Round(d, places)` |
| round to significant digits | `ctx.RoundToPrecision(d)` |
| round to a cash increment such as 0.05 | `ctx.RoundToMultiple(d, step)` |
| arithmetic at IEEE decimal64 precision | `Decimal64()` methods (`ctx.Add`, `ctx.Mul`, `ctx.Div`, …) |
| exp, ln, log10, powers, trigonometry and hyperbolic functions | `ctx.Exp`, `ctx.Ln`, `ctx.Log10`, `ctx.PowDecimal`, `ctx.Sin`, `ctx.Sinh`, … |
| compare, sort, test equality, clamp | `Compare` (with `slices.SortFunc`), `Equal`, `Clamp`, `IsPositive`, `IsNegative`, `IsInteger` |
| map keys | `Decimal.Key()` (`map[decimal.Key]V`), `Reduce().Text()` or `Hasher`; see the [cookbook](cookbook.md#keys-for-maps) |
| show a number to a person | `Fixed`, `Scientific`, `Engineering`, `fmt` verbs (or `ctx.Fixed`, `ctx.Scientific`, `ctx.Engineering`, `ctx.Append…` with a budget) |
| store or send text / JSON / compact binary | `Text`, `MarshalText`, `MarshalJSON`, `QuotedDecimal` / `encoding/json/v2` `json:",string"`, `AppendBinary` / `MarshalBinary` / `ctx.UnmarshalBinary`, `Value` |
| read a database column | `Scan` (or `ctx.Scan` / `ctx.ScanNull` with a budget; `NullDecimal` / `NullOf` for a nullable column); see the [interop guide](interop.md) |
| exchange an unscaled coefficient | `NewInt128`, `CoefficientInt128`, `NewTwosComplement`, `ctx.NewTwosComplement`, `AppendTwosComplement` |
| GC-free columnar storage & batch SIMD | `core/fixed.Dec64`, `core/fixed.Dec128`, `ToFixed64`, `FromFixed64`, `ToFixed128`, `FromFixed128`; see the [core guide](core-guide.md) |
| streaming prefix scanning (CSV/FIX/logs) | `core/text.ParsePrefix`, `core/text.ScanDecimal` |
| convert a float64 | `FromFloat64` (Dragonbox shortest digits), `FromFloat64Exact` (exact binary value), `ctx.FromFloat64`, `ctx.FromFloat64ToExponent`, `d.Float64`, `ctx.Float64`, `d.Float64Approx`, `CompareFloat64` |
| convert integers and math/big values | `FromInt`, `FromUint`, `FromInt64`, `FromUint64`, `Int64`, `Uint64`, `FromBigInt`, `BigInt`, `FromRat` (exact or refused), `ctx.FromRat`, `ctx.FromRatToExponent`, `Rat` |
| bound work before calling | `core/cost.Estimate…` with `ShapeOf(d)` and `ctx.Spec()`, then `Cost.Budget()` via `Context.WithBudget` or `BudgetContext` (`core/cost.BoundEvaluation` for the adaptive functions) |

## Handling results

- `(Decimal, error)`: the error is the only signal. On error, use the
  returned value only where the method documents it.
- `(Decimal, Conditions, error)`: `Conditions` tells you what the
  rounding did (`Inexact`, `Rounded`, `Increased`, `Decreased`, guard
  events). A nil error with `Inexact` is a successful rounding. A trapped
  condition becomes an `*Error`; `Context` operations still return their
  finite result beside it, while an `Exact` refusal returns none.
- Match errors with `errors.Is(err, decimal.ErrInexact)` and friends, and
  inspect them with `errors.As` into `*decimal.Error`, whose fields are
  listed in the [semantics reference](reference/semantics.md#errors).

## Integer minor units

Money kept as an integer count of minor units moves to and from `Decimal`
without loss: `New` places the exponent, and `Int64` returns the count
only when the value is integral.

<!-- example: ExampleNew_minorUnits -->
```go
price := decimal.New(1999, -2) // 1999 cents
total, err := price.Mul(decimal.FromInt64(3))
if err != nil {
	panic(err)
}
cents, err := total.Mul(decimal.FromInt64(100)) // exact: 5997.00
if err != nil {
	panic(err)
}
n, err := cents.Int64()
fmt.Println(price, total, n, err)

third, _, _ := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesToEven}).DivToExponent(total, decimal.FromInt64(7), -4) // 8.5671
scaled, _ := third.Mul(decimal.FromInt64(100))
_, err = scaled.Int64() // 856.7100 is not integral
fmt.Println(third, errors.Is(err, decimal.ErrNonIntegral))
// Output:
// 19.99 59.97 5997 <nil>
// 8.5671 true
```

Round to cents with `Quantize(-2, mode)` before converting a value that
may carry more decimals.

## More examples

[example_test.go](../example_test.go) holds every runnable example; `go doc`
shows each beside its function. The [cookbook](cookbook.md) collects task
recipes, the [interop guide](interop.md) covers databases, JSON v1/v2,
compact binary wire format and binary lanes, the
[power-user `core/` guide](core-guide.md) covers the six lower-level
packages, and the [migration guide](migration.md) provides recipes from
other Go decimal libraries.
