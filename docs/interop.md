# Interop guide

How Decimal meets databases, JSON and other carriers. The
[semantics reference](reference/semantics.md) covers the value model.
Every Go block on this page is the body of a runnable example in
[example_test.go](../example_test.go) whose output `go test` checks, and a
test keeps this page equal to it.

## database/sql

- **Binding.** A `Decimal` parameter binds as its canonical text
  (`Value` returns a string such as `19.90`), which every listed driver
  accepts; the engine parses it into the column type.
- **Scanning.** `Scan` reads text (`string`, `[]byte`) with its written
  scale, every Go integer type except `uintptr`, `float64` and `float32` as
  their exact binary values, `big.Int` and `*big.Int`, terminating `big.Rat`
  and `*big.Rat`, and any value with a `Decompose` method. It refuses
  `big.Float` with a remedy, a non-terminating rational with `ErrInexact`,
  and SQL NULL.
- **NULL.** Scan nullable columns into `NullDecimal`; its
  `Value` is nil when `Valid` is false.
- **Decompose binding.** `SQLDecimal{d}` binds through the database/sql
  decompose convention, for drivers that type parameters by value. Drivers
  without decompose support reject it; pass the `Decimal` itself to them.
- **Driver-specific types.** A driver value without `Decompose` (DuckDB's
  decimal, for example) needs a small wrapper Scanner;
  `ExampleNullDecimal_driverDecimal` in example_test.go shows one.

<!-- example: ExampleNullDecimal -->
```go
var price decimal.NullDecimal
_ = price.Scan([]byte("19.90")) // a NUMERIC column as a driver delivers it
fmt.Println(price.Decimal, price.Valid)
_ = price.Scan(nil) // SQL NULL
v, _ := price.Value()
fmt.Println(price.Valid, v)
var d decimal.Decimal
_ = d.Scan(0.1) // a float column scans as its exact binary value
fmt.Println(d)
// Output:
// 19.90 true
// false <nil>
// 0.1000000000000000055511151231257827021181583404541015625
```

### Driver matrix

What each driver delivers for a `DECIMAL`/`NUMERIC` column by default,
according to its source at the listed version or commit (read in September
2026; only the SQLite behavior was run), with the `Scan` outcome of this
library. Each driver accepts the `Value` string on bind; whether Trino,
Databricks and BigQuery coerce it server-side was not tested.

| Driver | Version | Delivers by default | `Scan` |
| --- | --- | --- | --- |
| lib/pq | 451ac10 | `[]byte` PostgreSQL text | accepted |
| jackc/pgx v5 stdlib | 794073f | `string` | accepted |
| go-sql-driver/mysql | 16b91c5 | `[]byte` text on both protocols | accepted |
| microsoft/go-mssqldb | 1f52296 | `[]byte` scaled text | accepted |
| ClickHouse/clickhouse-go/v2 (std) | v2.48.0 | `string`, trailing zeros trimmed upstream | accepted; the column scale is already lost |
| snowflakedb/gosnowflake/v2 | v2.2.0 | `string`; `big.Float` or `big.Int` with `WithHigherPrecision` | accepted; `big.Int` accepted, `big.Float` refused |
| mattn/go-sqlite3 | v1.14.52 | `int64`, `float64`, `string` or `[]byte` by storage class | accepted |
| modernc.org/sqlite | v1.59.0 | as mattn; NUMERIC affinity stores `"1.10"` as REAL 1.1 | accepted; the loss is upstream |
| ncruces/go-sqlite3 | v0.35.6 | as mattn | accepted |
| godror/godror | v0.51.5 | `godror.Number` with `Decompose` | accepted through `Decompose` |
| sijms/go-ora/v2 | v2.9.0 | `string` | accepted |
| duckdb/duckdb-go/v2 | v2.10505.0 | `duckdb.Decimal` (no `Decompose`) | refused; use a wrapper Scanner |
| googleapis/go-sql-spanner | v1.26.0 | `big.Rat` (GoogleSQL), `string` (PostgreSQL dialect) | accepted (terminating rationals) |
| trinodb/trino-go-client | v0.336.0 | `string` | accepted |
| databricks/databricks-sql-go | v1.16.0 | `string`; `float64` with `WithKernelDecimalAsFloat` | accepted |
| gorm.io/driver/bigquery, viant/bigquery | v1.2.1, v0.5.3 | `*big.Rat`, `float64` | accepted (terminating rationals; `float64` as its binary value) |

The first four drivers transport the `Value` string losslessly. Only godror implements the
decompose convention, on its own type, and no listed driver consumes a
foreign decomposer on bind, so none of them needs `SQLDecimal`.

Scale lost upstream is not restored by `Scan`:

- A rational source (Spanner, BigQuery) carries no column scale and scans at
  the largest exponent not above 0, so a Spanner NUMERIC 1.10 scans as 1.1.
- ClickHouse's std mode trims trailing zeros.
- SQLite's NUMERIC affinity stores decimal text as REAL, godror's
  `NumberAsFloat64` option delivers `float64`, and in MariaDB's
  `sql_mode=ORACLE` a plain `NUMBER` column is a DOUBLE, not a DECIMAL.

## SQL DECIMAL(p,s) columns

An engine's `DECIMAL(p,s)` or `NUMERIC(p,s)` column stores values with at
most p digits, s of them after the point. Decimal has no column type and no
engine profile: the library keeps
exact values and their scale, and the caller applies the column rule with
a `Context` and `Quantize`.

- `ctx.Quantize(d, -s)` with `ctx` of precision p rounds to the
  column's scale once and refuses, with `ErrInvalidOperation`, a value
  whose result needs more than p digits, which is the
  assignment rule of engines that raise an error on precision overflow.
- The rounding mode is the engine's rule, named by the caller.
  PostgreSQL's `numeric` and MySQL's `DECIMAL` assignment round ties away
  from zero.
- Arithmetic stays exact until the assignment, so a product is rounded
  once. A division rounds once to the engine's result scale with
  `Context.DivToExponent`; that scale is the engine's rule (MySQL: the
  dividend's scale plus `div_precision_increment`; PostgreSQL and SQL
  Server use other formulas, and `AVG`'s result type is
  implementation-defined). Storing the quotient in a narrower column rounds
  a second time, as the engine does.
- `ParseToExponent(ctx, text, -s)` is the scale half of
  `CAST(text AS DECIMAL(p,s))`: it rounds the literal once and stores only
  the result's digits. A following `ctx.Quantize` at the same exponent is
  exact and adds the precision check.

<!-- example: ExampleContext_sqlDecimal -->
```go
// NUMERIC(5,2): five digits, two after the point, ties away from zero.
column, err := decimal.NewContext(decimal.ContextConfig{Precision: 5, Rounding: decimal.TiesAwayFromZero, Guards: nil, Traps: 0})
if err != nil {
	panic(err)
}
for _, text := range []string{"123.456", "7", "-0.005", "999.995", "1234.5"} {
	stored, conditions, err := column.Quantize(decimal.MustParse(text), -2)
	if err != nil {
		fmt.Println(text, "->", err, errors.Is(err, decimal.ErrInvalidOperation))
		continue
	}
	fmt.Println(text, "->", stored, conditions)
}

// Arithmetic is exact; the assignment rounds once.
price, quantity := decimal.MustParse("19.99"), decimal.MustParse("0.333")
line, _ := price.Mul(quantity) // exact: 6.65667
stored, conditions, _ := column.Quantize(line, -2)
fmt.Println(line, "->", stored, conditions)

// A quotient at MySQL's division scale (the dividend's scale 2 plus
// div_precision_increment 4), then assigned to the column: two roundings,
// as the engine performs them.
sum, _ := decimal.Sum(decimal.MustParse("10.00"), decimal.MustParse("20.00"), decimal.MustParse("20.00"))
quotient, conditions, _ := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesAwayFromZero}).DivToExponent(sum, decimal.FromInt64(3), -2-4)
fmt.Println(sum, "/ 3 ->", quotient, conditions)
stored, conditions, _ = column.Quantize(quotient, -2)
fmt.Println(quotient, "->", stored, conditions)
// Output:
// 123.456 -> 123.46 Inexact|Rounded|Increased
// 7 -> 7.00 0
// -0.005 -> -0.01 Inexact|Rounded|Decreased
// 999.995 -> decimal: Context.Quantize: invalid operation true
// 1234.5 -> decimal: Context.Quantize: invalid operation true
// 6.65667 -> 6.66 Inexact|Rounded|Increased
// 50.00 / 3 -> 16.666667 Inexact|Rounded|Increased
// 16.666667 -> 16.67 Inexact|Rounded|Increased
```

999.995 rounds to 1000.00, six digits, so `NUMERIC(5,2)` refuses it, as
it refuses 1234.5. Engine result-type rules compose from the same calls;
`TestEngineRulesComposeFromCoreOperations` builds a SQL Server
`decimal(38,6)` quotient from `Context.Div` at precision 38 and
`Quantize(-6, …)`, and MySQL's division scale (the dividend's scale plus
`div_precision_increment`) from `Context.DivToExponent`.

## JSON and text formats

- **JSON (`encoding/json` v1 and Go 1.27 `encoding/json/v2`).**
  `MarshalJSON` emits a bare canonical number, never a string and never
  through `float64`; `UnmarshalJSON` accepts a number or a string and keeps
  the written scale. `NullDecimal` implements `json.Marshaler` and
  `json.Unmarshaler`, encoding and decoding JSON `null` (including with
  surrounding whitespace) as `Valid: false`. Both `Decimal` and
  `NullDecimal` implement `encoding/json/v2.MarshalerTo` (`MarshalJSONTo`)
  and `encoding/json/v2.UnmarshalerFrom` (`UnmarshalJSONFrom`) with zero
  heap allocations on inline values and `null`, honoring
  `jsonv2.StringifyNumbers(true)` and struct tag `` `json:",string"` ``.
- **JS/TS-safe quoted JSON without global state.** Wrap fields in
  `QuotedDecimal` or `NullQuotedDecimal` for `encoding/json` v1 (or append
  directly with `AppendJSON` / `AppendJSONString`), or use `json:",string"`
  / `jsonv2.StringifyNumbers(true)` with `encoding/json/v2`.
- **Budgeted JSON decoding.** `Context.ParseJSON` (for example
  `BudgetContext(b).ParseJSON(raw)`) enforces `MaxInputBytes`, `MaxDigits`
  and `MaxAllocBytes` before allocating.
- **Text formats.** YAML and other text encoders use `MarshalText`,
  `AppendText` and `UnmarshalText` on both `Decimal` and `NullDecimal`;
  non-finite spellings such as `.nan` are rejected.

<!-- example: ExampleDecimal_MarshalJSON -->
```go
var order struct {
	Amount decimal.Decimal `json:"amount"`
	Fee    decimal.Decimal `json:"fee"`
}
if err := json.Unmarshal([]byte(`{"amount": 10.50, "fee": "0.25"}`), &order); err != nil {
	panic(err)
}
out, _ := json.Marshal(order)
fmt.Println(string(out))
// Output: {"amount":10.50,"fee":0.25}
```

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

## Compact binary wire format

`Decimal` and `NullDecimal` implement `encoding.BinaryAppender`,
`encoding.BinaryMarshaler` and `encoding.BinaryUnmarshaler` using a
canonical, cohort-preserving, self-delimiting binary wire format:

- Canonical zero (`0`) encodes in 1 byte (`0x00`); `NullDecimal{Valid: false}`
  encodes in 1 byte (`0xFC`).
- Inline values with common exponents `0`, `-2` or `-4` encode in 1 tag byte
  plus minimal little-endian coefficient bytes (3–5 bytes for typical money
  values) with zero heap allocations via `AppendBinary` / `UnmarshalBinary`.
- Larger values (`>= 2^128`) encode their zigzag-varint exponent, limb count
  and little-endian base-10¹⁸ `uint64` limbs.
- `Context.UnmarshalBinary` and `Context.UnmarshalBinaryNull` enforce
  `MaxInputBytes`, `MaxInputDigits`, `MaxDigits`, `MaxAllocBytes` and
  `MaxWork` before allocating. Non-canonical, truncated, negative-zero or
  trailing-byte payloads are rejected with `ErrConversionSyntax`.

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

## Binary coefficient lanes

A lane is a fixed-width binary column that holds the unscaled coefficient.

`NewInt128` and `CoefficientInt128` exchange the coefficient with 128-bit
storage words, and `NewTwosComplement` and `AppendTwosComplement` with
Parquet or Arrow two's-complement bytes of any width; the exponent (the
negated column scale) travels separately.

<!-- example: ExampleNewTwosComplement -->
```go
// A Parquet FIXED_LEN_BYTE_ARRAY(16) DECIMAL(38,2) value: big-endian
// two's complement coefficient, scale out of band.
lane := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xfb, 0x2e}
d, _ := decimal.NewTwosComplement(lane, binary.BigEndian, -2)
fmt.Println(d)
out, _ := decimal.AppendTwosComplement(nil, d, 4, binary.LittleEndian)
fmt.Printf("% x\n", out)
// Output:
// -12.34
// 2e fb ff ff
```

## math/big

`FromBigInt` and `BigInt` convert a `*big.Int` exactly; `BigInt` refuses a
value with a nonzero fraction (`ErrNonIntegral`). `Rat` returns the value
as an exact `*big.Rat` in lowest terms. `FromRat` converts a terminating
rational exactly and refuses one such as 1/3 with a remedy;
`Context.FromRat` and `Context.FromRatToExponent` round it once, as
`Context.Div` and `Context.DivToExponent` do. `BigInt` and `Rat` fill a
caller's destination (`d.BigInt(z)`, `d.Rat(z)`; nil allocates). Each
conversion is bounded by a `Budget` attached to a `Context`
(`ctx.FromRat`, `ctx.FromRatToExponent`, `ctx.FromBigInt`, `ctx.BigInt`,
`ctx.Rat`, via `ctx.WithBudget(b)` or `BudgetContext(b)`), and a
`big.Float` is never converted implicitly.

## Binary floating point

A `float64` is an exact binary rational, so `0.1` as a double is not the
decimal 0.1. `FromFloat64` uses Dragonbox to produce the shortest round-trip
digits matching `strconv` with zero heap allocation, and `FromFloat64Exact`
expands the exact binary value; `Context.FromFloat64ToExponent` and
`Context.FromFloat64` round the exact value once.
`Context.Float64` returns the double selected by the context's rounding
mode (so `TowardNegativeInfinity` and `TowardPositiveInfinity` bracket the
decimal), `Decimal.Float64Approx` returns the nearest double (ties to even)
without computing `Conditions`, and `CompareFloat64` orders the two without
converting. For a map key that a decimal and a double share exactly when
they are equal, see the
[cookbook](cookbook.md#keys-that-span-decimal-and-float64). For custom
driver codecs (`pgx/v5` base-10⁴ limbs) or pointer-free SQL scanning
(`core/fixed.NullDec64`), see the [power-user `core/` guide](core-guide.md).

<!-- example: ExampleContext_Float64 -->
```go
d := decimal.MustParse("0.1")
lo, lc, _ := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TowardNegativeInfinity}).Float64(d)
hi, hc, _ := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TowardPositiveInfinity}).Float64(d)
fmt.Println(lo, lc)
fmt.Println(hi, hc)
cmp, _ := decimal.CompareFloat64(d, 0.1)
fmt.Println(cmp)
exact, _ := decimal.FromFloat64Exact(0.1)
cast, _, _ := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesToEven}).FromFloat64ToExponent(2.675, -2)
fmt.Println(exact, cast)
// Output:
// 0.09999999999999999 Inexact|Rounded|Decreased
// 0.1 Inexact|Rounded|Increased
// -1
// 0.1000000000000000055511151231257827021181583404541015625 2.67
```
