# Decimal cookbook

Recipes for common tasks. Every code block here is the body of a runnable
example in [example_test.go](../example_test.go); `go test` compiles it and
checks its printed output, and a test keeps this page equal to it.

## Rounding money

Rounding is always explicit, and the zero `RoundingMode` is `TiesToEven`:
`Context{}`, every preset and a `Quantize` call given an unset mode round a
tie to the even digit (banker's rounding is TiesToEven). Monetary rounding
should not rely on that default. Name the mode, usually `TiesAwayFromZero`
(commercial rounding is TiesAwayFromZero), at the point where an amount is
rounded to cents:

<!-- example: ExampleRoundingMode_monetary -->
```go
line, _ := decimal.MustParse("0.715").Mul(decimal.FromInt64(3)) // exact: 2.145

var unset decimal.RoundingMode // the default mode
even, _, _ := line.Quantize(-2, unset)
fmt.Println(line, unset, even)

cents, conditions, err := line.Quantize(-2, decimal.TiesAwayFromZero)
fmt.Println(cents, conditions, err)

refund, _, _ := line.Neg().Quantize(-2, decimal.TiesAwayFromZero)
fmt.Println(refund)
// Output:
// 2.145 TiesToEven 2.14
// 2.15 Inexact|Rounded|Increased <nil>
// -2.15
```

The exact product 2.145 is a tie at the cent. `TiesToEven` gives 2.14;
`TiesAwayFromZero` gives 2.15, and −2.15 for the refund. The returned
conditions report exactness and the direction of each rounding. The
source is `ExampleRoundingMode_monetary`. The `RoundingMode` documentation
has a worked table of every mode, including the negative ties −2.35 and
−2.45.

## Keys for maps

`Decimal` is not comparable, so it cannot be a map key: 1.10 and 1.1 are
one number and must be one key. Three recipes cover decimal-only keys.

For native Go `map[decimal.Key]V` lookups with zero heap allocations on
inline values (up to 38 significant digits), call `Decimal.Key()`:

<!-- example: ExampleDecimal_Key -->
```go
counts := make(map[decimal.Key]int)
for _, s := range []string{"1.20", "1.2", "1.200", "0.00", "-0"} {
	counts[decimal.MustParse(s).Key()]++
}
fmt.Println(len(counts), counts[decimal.MustParse("1.2").Key()], counts[decimal.Zero().Key()])
// Output: 2 3 2
```

When an external wire or string key is needed, key a `map[string]V` by the
canonical text of the reduced value; handle the error before using the key,
because `String` returns a diagnostic, not a number, when the text cannot be
produced:

<!-- example: ExampleDecimal_mapKeys -->
```go
entries := make(map[string]int)
for i, value := range []decimal.Decimal{decimal.MustParse("1.2300"), decimal.MustParse("1.23")} {
	key, err := value.Reduce().Text()
	if err != nil {
		panic(err) // handle refusal before inserting or querying a key
	}
	entries[key] = i
}
fmt.Println(len(entries), entries["1.23"])
// Output: 1 1
```

The second hashes the numeric value with `Hasher` and a `maphash.Hash`
the caller owns, for a hash table of the caller's own design:

<!-- example: ExampleHasher_mapKeys -->
```go
seed := maphash.MakeSeed() // one seed per consumer-owned table
pair := decimal.Hasher{}
digest := func(value decimal.Decimal) uint64 {
	var h maphash.Hash
	h.SetSeed(seed)
	pair.Hash(&h, value)
	return h.Sum64()
}
left, right := decimal.MustParse("1.2300"), decimal.MustParse("1.23")
fmt.Println(digest(left) == digest(right), pair.Equal(left, right))
// Output: true true
```

### Keys that span decimal and float64

Some systems, SQL engines among them, compare a `DECIMAL` and a `DOUBLE`
by exact value and need one key for both. A double is an exact binary
rational m·2^k, and a decimal is c·10^e = c·2^e·5^e. Every finite nonzero
number of either kind is uniquely sign·u·2^a·5^b with u an integer not
divisible by 2 or 5, so a key built from (sign, u, a, b) is equal exactly
when the two numbers are equal. The decimal side starts from the reduced
sign, coefficient and exponent, which `SQLDecimal.Decompose` returns for
`d.Reduce()`; the
double side from `big.Rat.SetFloat64`, which is exact:

<!-- example: ExampleDecimal_numericKey -->
```go
key := func(negative bool, magnitude *big.Int, a, b int64) string {
	if magnitude.Sign() == 0 {
		return "0" // every zero, including a negative zero float64
	}
	u := new(big.Int).Rsh(magnitude, magnitude.TrailingZeroBits())
	a += int64(magnitude.TrailingZeroBits())
	five, q, r := big.NewInt(5), new(big.Int), new(big.Int)
	for q.QuoRem(u, five, r); r.Sign() == 0; q.QuoRem(u, five, r) {
		u.Set(q)
		b++
	}
	sign := "+"
	if negative {
		sign = "-"
	}
	return fmt.Sprintf("%s%s*2^%d*5^%d", sign, u, a, b)
}
decimalKey := func(d decimal.Decimal) string {
	// The reduced sign, coefficient and exponent; Reduce keeps the
	// coefficient short and changes no key.
	_, negative, coefficient, exponent := decimal.SQLDecimal{Decimal: d.Reduce()}.Decompose(nil)
	return key(negative, new(big.Int).SetBytes(coefficient), int64(exponent), int64(exponent))
}
floatKey := func(f float64) string { // finite f only
	r := new(big.Rat).SetFloat64(f) // exact: numerator / 2^t
	return key(r.Sign() < 0, new(big.Int).Abs(r.Num()), -int64(r.Denom().BitLen()-1), 0)
}

fmt.Println(decimalKey(decimal.MustParse("1.00")), floatKey(1))
fmt.Println(decimalKey(decimal.MustParse("-2.50E+2")), floatKey(-250))
fmt.Println(decimalKey(decimal.MustParse("0.375")), floatKey(0.375))
fmt.Println(decimalKey(decimal.MustParse("0.1")) == floatKey(0.1))
fmt.Println(decimalKey(decimal.MustParse("0.00")), floatKey(math.Copysign(0, -1)))
// Output:
// +1*2^0*5^0 +1*2^0*5^0
// -1*2^1*5^3 -1*2^1*5^3
// +3*2^-3*5^0 +3*2^-3*5^0
// false
// 0 0
```

0.1 as a decimal and 0.1 as a double get different keys, because the
double is 3602879701896397/2^55. The key's work grows with the coefficient
length (the decomposition converts the coefficient to bytes, and the loop
divides out factors of 5), so bound untrusted values first, for example
with `CoefficientDigits`. Compare with `CompareFloat64` when you need an
order rather than a key.

## Invoice allocation

Splitting an invoice total proportionally across weights into whole minor
units without losing or inventing cents divides toward zero first and then
distributes the exact integer remainder one cent at a time:

<!-- example: Example_invoiceAllocation -->
```go
total := decimal.MustParse("100.00")
weights := []decimal.Decimal{
	decimal.FromInt64(1),
	decimal.FromInt64(1),
	decimal.FromInt64(1),
}
weightSum, err := decimal.Sum(weights...)
if err != nil {
	panic(err)
}
floorCtx := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TowardZero})
shares := make([]decimal.Decimal, len(weights))
allocated := decimal.New(0, -2)
for i, w := range weights {
	num, err := total.Mul(w)
	if err != nil {
		panic(err)
	}
	share, _, err := floorCtx.DivToExponent(num, weightSum, -2)
	if err != nil {
		panic(err)
	}
	shares[i] = share
	allocated, err = allocated.Add(share)
	if err != nil {
		panic(err)
	}
}
remainder, err := total.Sub(allocated)
if err != nil {
	panic(err)
}
cent := decimal.New(1, -2)
pennies, err := remainder.Mul(decimal.FromInt64(100))
if err != nil {
	panic(err)
}
left, err := pennies.Int64()
if err != nil {
	panic(err)
}
for i := range int(left) {
	shares[i], err = shares[i].Add(cent)
	if err != nil {
		panic(err)
	}
}
check, _ := decimal.Sum(shares...)
fmt.Println(shares, check.Equal(total))
// Output: [33.34 33.33 33.33] true
```

## Untrusted HTTP, JSON and binary budgets

Attach a `Budget` to an exact `Context` via `BudgetContext` before parsing
network input. Every budget axis is checked before allocating, and a refusal
wraps `ErrInsufficientStorage` with `Error.Resource` and `Error.Limit`:

<!-- example: ExampleBudgetContext -->
```go
ctx := decimal.BudgetContext(decimal.Budget{
	MaxInputBytes: 64,
	MaxDigits:     38,
	MaxAllocBytes: 1024,
})
okVal, err := ctx.ParseJSON([]byte(`"123456.78"`))
fmt.Println(okVal, err)

hugeJSON := []byte(`"` + strings.Repeat("9", 80) + `"`)
_, err = ctx.ParseJSON(hugeJSON)
var decErr *decimal.Error
if errors.As(err, &decErr) {
	fmt.Println(errors.Is(err, decimal.ErrInsufficientStorage), decErr.Resource, decErr.Limit)
}

raw, _ := decimal.MustParse("42.50").MarshalBinary()
binVal, err := ctx.UnmarshalBinary(raw)
fmt.Println(binVal, err)
// Output:
// 123456.78 <nil>
// true MaxInputBytes 64
// 42.50 <nil>
```

## JS and TypeScript safe JSON interop

JavaScript's `JSON.parse` decodes bare numbers as IEEE 754 `float64`,
silently rounding values with more than 53 bits of significand (such as
`9007199254740993.25`). Emit quoted strings per field or per call—with no
global toggle—using `QuotedDecimal` / `NullQuotedDecimal` with
`encoding/json` (v1), or struct tags (`json:",string"`) /
`jsonv2.StringifyNumbers(true)` with Go 1.27 `encoding/json/v2`:

<!-- example: ExampleQuotedDecimal -->
```go
type WireV1 struct {
	Price    decimal.QuotedDecimal     `json:"price"`
	Discount decimal.NullQuotedDecimal `json:"discount"`
}
inV1 := WireV1{
	Price: decimal.QuotedDecimal{Decimal: decimal.MustParse("9007199254740993.25")},
}
rawV1, _ := json.Marshal(inV1)
fmt.Println("v1:", string(rawV1))

type WireV2 struct {
	Price    decimal.Decimal     `json:"price,string"`
	Discount decimal.NullDecimal `json:"discount,string"`
}
inV2 := WireV2{
	Price:    decimal.MustParse("9007199254740993.25"),
	Discount: decimal.NullOf(decimal.MustParse("0.50")),
}
rawV2, _ := jsonv2.Marshal(inV2)
fmt.Println("v2 tag:", string(rawV2))

allQuoted, _ := jsonv2.Marshal(decimal.MustParse("19.95"), jsonv2.StringifyNumbers(true))
fmt.Println("v2 opt:", string(allQuoted))
// Output:
// v1: {"price":"9007199254740993.25","discount":null}
// v2 tag: {"price":"9007199254740993.25","discount":"0.50"}
// v2 opt: "19.95"
```

## Multi-step formulas with `Session`

A goroutine-local `Session` (`ctx.NewSession()`) accumulates sticky
`Conditions`, latches the first error, short-circuits subsequent operations,
and reuses internal scratch buffers and its `core/ball.Workspace` across
calls:

<!-- example: ExampleSession -->
```go
ctx := decimal.Decimal128()
s := ctx.NewSession()

principal := decimal.MustParse("1000.00")
rate := decimal.MustParse("0.05")
years := decimal.FromInt64(10)

// Continuous compounding: principal * exp(rate * years), rounded to cents.
factor := s.Exp(s.Mul(rate, years))
amount := s.Quantize(s.Mul(principal, factor), -2)
if err := s.Err(); err != nil {
	panic(err)
}
fmt.Println(amount, s.Conditions().Has(decimal.Inexact))
// Output: 1648.72 true
```

## Streaming accumulation and dot products

`Accumulator` accepts streaming `iter.Seq[decimal.Decimal]` inputs via
`AddSeq` (ideal for database row cursors) with zero heap allocations on
inline streams and at most one rounding on `Result`. For paired slices,
`Context.Dot` accumulates Σ `xs[i]*ys[i]` exactly and rounds once:

<!-- example: ExampleAccumulator -->
```go
rows := func(yield func(decimal.Decimal) bool) {
	for _, s := range []string{"19.99", "5.50", "12.01"} {
		if !yield(decimal.MustParse(s)) {
			return
		}
	}
}
var seq iter.Seq[decimal.Decimal] = rows

acc := decimal.NewAccumulator()
if err := acc.AddSeq(seq); err != nil {
	panic(err)
}
total, err := acc.Result()
if err != nil {
	panic(err)
}

prices := []decimal.Decimal{decimal.MustParse("19.99"), decimal.MustParse("4.50")}
qtys := []decimal.Decimal{decimal.FromInt64(3), decimal.FromInt64(2)}
dot, _, err := decimal.ExactContext().Dot(prices, qtys)
if err != nil {
	panic(err)
}
fmt.Println(total, dot)
// Output: 37.50 68.97
```

## Compact binary wire format

`Decimal` and `NullDecimal` implement `encoding.BinaryAppender`,
`encoding.BinaryMarshaler` and `encoding.BinaryUnmarshaler` with a canonical,
cohort-preserving self-delimiting wire format (3–5 bytes for typical money
amounts, 1 byte `0x00` for zero, and 1 byte `0xFC` for NULL):

<!-- example: ExampleDecimal_AppendBinary -->
```go
d := decimal.MustParse("19.99")
buf, err := d.AppendBinary(nil)
if err != nil {
	panic(err)
}
var decoded decimal.Decimal
if err := decoded.UnmarshalBinary(buf); err != nil {
	panic(err)
}
nullBytes, err := (decimal.NullDecimal{}).MarshalBinary()
if err != nil {
	panic(err)
}
var nd decimal.NullDecimal
if err := nd.UnmarshalBinary(nullBytes); err != nil {
	panic(err)
}
fmt.Println(len(buf), decoded, decoded.Exponent(), len(nullBytes), nd.Valid)
// Output: 3 19.99 -2 1 false
```

## Pointer-free columnar storage with `core/fixed`

When storing millions of 19-digit or 38-digit decimals in memory, use
pointer-free `core/fixed.Dec64` (16 bytes, `noscan`) or `Dec128` (24 bytes,
`noscan`) so Go's GC performs zero pointer scanning on the slice, and run
SIMD-accelerated batch operations before converting back to `Decimal` with
zero allocations:

<!-- example: ExampleToFixed64 -->
```go
colA := []fixed.Dec64{fixed.New64(1050, -2), fixed.New64(2500, -2), fixed.New64(450, -2), fixed.New64(1000, -2)}
colB := []fixed.Dec64{fixed.New64(50, -2), fixed.New64(100, -2), fixed.New64(50, -2), fixed.New64(200, -2)}
sum, err := fixed.SumDec64(colA)
if err != nil {
	panic(err)
}
out := make([]fixed.Dec64, len(colA))
if err := fixed.AddSliceDec64(out, colA, colB); err != nil {
	panic(err)
}
asDec := decimal.FromFixed64(sum)
back, ok := decimal.ToFixed64(asDec)
fmt.Println(sum, out[0], asDec, back, ok)
// Output: 50.00 11.00 50.00 50.00 true
```

## Streaming prefix parsing and fast `float64` output

`core/text.ParsePrefix` scans the longest leading decimal token from a
delimited CSV, FIX or log buffer without allocating, and
`Decimal.Float64Approx` returns the nearest IEEE 754 `float64` (ties to
even) without computing `Conditions`:

<!-- example: ExampleDecimal_Float64Approx -->
```go
line := "19.95,42.125,-0.5"
var vals []float64
for len(line) > 0 {
	_, n, status := text.ParsePrefix(line)
	if status != text.ScanOK {
		panic("unexpected token")
	}
	d, err := decimal.Parse(line[:n])
	if err != nil {
		panic(err)
	}
	vals = append(vals, d.Float64Approx())
	line = strings.TrimPrefix(line[n:], ",")
}
fmt.Println(vals)
// Output: [19.95 42.125 -0.5]
```
