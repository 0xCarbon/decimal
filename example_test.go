// SPDX-License-Identifier: Apache-2.0

package decimal_test

import (
	"encoding/binary"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"hash/maphash"
	"iter"
	"math"
	"math/big"
	"strings"

	decimal "github.com/0xCarbon/decimal"
	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/ball"
	"github.com/0xCarbon/decimal/core/cost"
	"github.com/0xCarbon/decimal/core/fixed"
	"github.com/0xCarbon/decimal/core/limbs"
	"github.com/0xCarbon/decimal/core/text"
)

func ExampleDecimal_mapKeys() {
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
}

func ExampleHasher_mapKeys() {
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
}

func Example() {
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
}

func ExampleParse() {
	for _, text := range []string{"1.10", "-0.005", "12E+3", "1e-7", "abc"} {
		d, err := decimal.Parse(text)
		if err != nil {
			fmt.Println(text, "->", err)
			continue
		}
		fmt.Println(text, "->", d, d.Exponent())
	}
	// Output:
	// 1.10 -> 1.10 -2
	// -0.005 -> -0.005 -3
	// 12E+3 -> 1.2E+4 3
	// 1e-7 -> 1E-7 -7
	// abc -> decimal: Parse: conversion syntax: abc
}

func ExampleDecimal_Equal() {
	a, b := decimal.MustParse("1.10"), decimal.MustParse("1.1")
	fmt.Println(a.Equal(b), a.Compare(b), a, b, a.Reduce())
	// Output: true 0 1.10 1.1 1.1
}

func ExampleDecimal_Quantize() {
	for _, mode := range []decimal.RoundingMode{decimal.TiesToEven, decimal.TiesAwayFromZero, decimal.TowardZero} {
		d, conditions, err := decimal.MustParse("2.345").Quantize(-2, mode)
		fmt.Println(mode, d, conditions, err)
	}
	_, _, err := decimal.MustParse("2.345").Quantize(-2, decimal.Exact)
	fmt.Println(err)
	// Output:
	// TiesToEven 2.34 Inexact|Rounded|Decreased <nil>
	// TiesAwayFromZero 2.35 Inexact|Rounded|Increased <nil>
	// TowardZero 2.34 Inexact|Rounded|Decreased <nil>
	// decimal: Quantize: condition Inexact
}

// ExampleRoundingMode_monetary rounds an invoice line to cents. The zero
// RoundingMode is TiesToEven, so monetary code names TiesAwayFromZero
// explicitly instead of relying on the default.
func ExampleRoundingMode_monetary() {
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
}

func ExampleContext_Add() {
	ctx := decimal.Decimal64() // 16 digits, TiesToEven
	third := decimal.MustParse("0.3333333333333333")
	sum, conditions, err := ctx.Add(third, decimal.MustParse("0.00000000000000005"))
	fmt.Println(sum, conditions, err)

	trapping, _ := ctx.WithTraps(decimal.Inexact)
	_, _, err = trapping.Add(third, decimal.MustParse("0.00000000000000005"))
	fmt.Println(err, errors.Is(err, decimal.ErrInexact))
	// Output:
	// 0.3333333333333334 Inexact|Rounded|Increased <nil>
	// decimal: Context.Add: condition Inexact true
}

func ExampleDecimal_Fixed() {
	d := decimal.MustParse("-1234.5678")
	fixed, _ := d.Fixed(2, decimal.TiesToEven)
	scientific, _ := d.Scientific(3, decimal.TiesToEven)
	engineering, _ := decimal.MustParse("12345").Engineering()
	fmt.Println(fixed, scientific, engineering)
	fmt.Printf("%v|%.1f|%.2e|%12s|\n", d, d, d, d)
	// Output:
	// -1234.57 -1.23E+3 12.345E+3
	// -1234.5678|-1234.6|-1.2E+3|  -1234.5678|
}

func ExampleDecimal_MarshalJSON() {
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
}

func ExampleParseToExponent() {
	price, conditions, _ := decimal.ParseToExponent(decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesToEven}), "19.995", -2)
	fmt.Println(price, conditions)
	tiny, _, _ := decimal.ParseToExponent(decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TowardPositiveInfinity}), []byte("1e-99999999999"), -2)
	fmt.Println(tiny)
	_, err := decimal.Parse("1e-99999999999")
	fmt.Println(errors.Is(err, decimal.ErrExponentRange))
	// Output:
	// 20.00 Inexact|Rounded|Increased
	// 0.01
	// true
}

func ExampleContext_DivToExponent() {
	total := decimal.MustParse("100.00")
	count := decimal.FromInt64(3)
	avg, conditions, _ := decimal.MustNewContext(decimal.ContextConfig{Rounding: decimal.TiesToEven}).DivToExponent(total, count, -6)
	fmt.Println(avg, conditions)
	_, err := total.Div(count)
	fmt.Println(errors.Is(err, decimal.ErrInexact))
	// Output:
	// 33.333333 Inexact|Rounded|Decreased
	// true
}

func ExampleDecimal_Rem() {
	x, y := decimal.MustParse("10.5"), decimal.MustParse("3")
	q, _ := x.Quo(y)
	r, _ := x.Rem(y)
	near, _ := x.RemNear(y)
	fmt.Println(q, r, near)
	p2, _ := decimal.NewContext(decimal.ContextConfig{Precision: 2, Rounding: decimal.TiesToEven, Guards: nil, Traps: 0})
	_, _, err := p2.Rem(decimal.MustParse("1234"), y)
	fmt.Println(errors.Is(err, decimal.ErrDivisionImpossible))
	// Output:
	// 3 1.5 -1.5
	// true
}

func ExampleContext_FromRat() {
	third := big.NewRat(1, 3)
	down, _ := decimal.NewContext(decimal.ContextConfig{Precision: 7, Rounding: decimal.TowardNegativeInfinity, Guards: nil, Traps: 0})
	up, _ := decimal.NewContext(decimal.ContextConfig{Precision: 7, Rounding: decimal.TowardPositiveInfinity, Guards: nil, Traps: 0})
	lo, lc, _ := down.FromRat(third)
	hi, hc, _ := up.FromRat(third)
	fmt.Println(lo, lc, hi, hc)
	_, err := decimal.FromRat(third)
	fmt.Println(errors.Is(err, decimal.ErrInexact))
	exact, _ := decimal.FromRat(big.NewRat(3, 40))
	back, _ := exact.Rat(nil)
	fmt.Println(exact, back)
	// Output:
	// 0.3333333 Inexact|Rounded|Decreased 0.3333334 Inexact|Rounded|Increased
	// true
	// 0.075 3/40
}

func ExampleContext_Float64() {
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
}

func ExampleNullDecimal() {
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
}

func ExampleNewTwosComplement() {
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
}

func ExampleDecimal_BigInt() {
	d, _ := decimal.FromBigInt(new(big.Int).Lsh(big.NewInt(1), 100))
	n, err := d.BigInt(nil)
	fmt.Println(d, n, err)
	_, err = decimal.MustParse("0.5").BigInt(nil)
	fmt.Println(errors.Is(err, decimal.ErrNonIntegral))
	// Output:
	// 1267650600228229401496703205376 1267650600228229401496703205376 <nil>
	// true
}

func ExampleDecimal_Int64() {
	n, err := decimal.MustParse("4.200E+2").Int64()
	fmt.Println(n, err)
	_, err = decimal.MustParse("4.2").Int64()
	fmt.Println(err, errors.Is(err, decimal.ErrNonIntegral))
	// Output:
	// 420 <nil>
	// decimal: Int64: nonintegral value true
}

// driverDecimal models a driver value that keeps a coefficient and scale.
type driverDecimal struct {
	Width, Scale uint8
	Value        *big.Int
}

// String models a driver's convenience conversion that discards scale.
func (v driverDecimal) String() string {
	text := new(big.Rat).SetFrac(v.Value, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(v.Scale)), nil)).FloatString(int(v.Scale))
	if strings.Contains(text, ".") {
		text = strings.TrimRight(strings.TrimRight(text, "0"), ".")
	}
	return text
}

type driverDecimalScanner struct{ decimal.NullDecimal }

func (n *driverDecimalScanner) Scan(src any) error {
	if src == nil {
		n.NullDecimal = decimal.NullDecimal{}
		return nil
	}
	v, ok := src.(driverDecimal)
	if !ok {
		return n.NullDecimal.Scan(src)
	}
	if v.Value == nil {
		return errors.New("driver decimal has nil coefficient")
	}
	var d decimal.Decimal
	if err := d.Compose(0, v.Value.Sign() < 0, new(big.Int).Abs(v.Value).Bytes(), -int32(v.Scale)); err != nil {
		return err
	}
	n.NullDecimal = decimal.NullDecimal{Decimal: d, Valid: true}
	return nil
}

func ExampleNullDecimal_driverDecimal() {
	var value driverDecimalScanner
	for _, src := range []any{
		driverDecimal{Width: 3, Scale: 2, Value: big.NewInt(110)},
		driverDecimal{Width: 10, Scale: 10, Value: big.NewInt(-5000000000)},
	} {
		if err := value.Scan(src); err != nil {
			panic(err)
		}
		fmt.Println(value.Decimal)
	}
	fmt.Println(value.Scan(driverDecimal{}) != nil, value.Decimal)
	_ = value.Scan(nil)
	fmt.Println(value.Valid)
	_ = value.Scan("2.00")
	fmt.Println(value.Decimal)
	// Output:
	// 1.10
	// -0.5000000000
	// true -0.5000000000
	// false
	// 2.00
}

// ExampleContext_sqlDecimal stores values in a NUMERIC(5,2) column: Quantize
// to the column's exponent under a context whose precision is the column's,
// so one call rounds to the scale and refuses a value that needs more digits.
func ExampleContext_sqlDecimal() {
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
}

// ExampleDecimal_numericKey builds a map key that a Decimal and a float64
// share exactly when they are equal as rationals.
// Every finite nonzero decimal c·10^e and binary m·2^k is uniquely
// sign·u·2^a·5^b with u coprime to 10; the key spells that form.
func ExampleDecimal_numericKey() {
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
}

// ExampleNew_minorUnits moves between integer minor units (cents) and
// Decimal: New places the exponent, and Int64 of the value scaled by 100
// returns the cents exactly or fails instead of truncating.
func ExampleNew_minorUnits() {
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
}

// Example_invoiceAllocation splits an invoice total proportionally by weight
// into whole cents and distributes the exact remaining cents so the parts sum
// back to the original total with no cent lost or invented.
func Example_invoiceAllocation() {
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
}

// ExampleBudgetContext enforces pre-allocation input and size budgets on
// untrusted JSON and binary payloads.
func ExampleBudgetContext() {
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
}

// ExampleQuotedDecimal demonstrates JS/TS-safe quoted JSON output in both
// encoding/json (v1) via QuotedDecimal/NullQuotedDecimal and Go 1.27
// encoding/json/v2 via struct tags and jsonv2.StringifyNumbers.
func ExampleQuotedDecimal() {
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
}

// ExampleSession runs a multi-step formula with sticky GDA Conditions, a
// single end-of-formula Err check, and reusable internal scratch space.
func ExampleSession() {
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
}

// ExampleAccumulator streams values through iter.Seq with zero heap
// allocations on inline streams, and computes an exact dot product.
func ExampleAccumulator() {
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
}

// ExampleDecimal_AppendBinary encodes and decodes Decimal and NullDecimal
// using the canonical self-delimiting binary wire format.
func ExampleDecimal_AppendBinary() {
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
}

// ExampleToFixed64 stores values in pointer-free core/fixed.Dec64 slices for
// GC-free columnar analytics and converts back to Decimal with zero allocations.
func ExampleToFixed64() {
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
}

// ExampleDecimal_Key uses Decimal.Key() directly in a native Go map with
// cohort-invariant numeric equality and zero heap allocations for inline values.
func ExampleDecimal_Key() {
	counts := make(map[decimal.Key]int)
	for _, s := range []string{"1.20", "1.2", "1.200", "0.00", "-0"} {
		counts[decimal.MustParse(s).Key()]++
	}
	fmt.Println(len(counts), counts[decimal.MustParse("1.2").Key()], counts[decimal.Zero().Key()])
	// Output: 2 3 2
}

// ExampleDecimal_Float64Approx parses a delimited decimal stream with
// core/text.ParsePrefix and converts values quickly with Float64Approx.
func ExampleDecimal_Float64Approx() {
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
}

// Example_coreArith demonstrates low-level rounding and branch-minimal
// power-of-ten division primitives in package core/arith.
func Example_coreArith() {
	q, r := arith.DivPow10Word(12250, 2)
	half := arith.HalfClassFromRemainder(r, 50, false)
	odd := q&1 != 0
	evenUp := arith.TiesToEven.RoundIncrement(false, odd, half)
	awayUp := arith.TiesAwayFromZero.RoundIncrement(false, odd, half)
	fmt.Println(q, r, evenUp, awayUp)
	// Output: 122 50 false true
}

// Example_coreLimbs multiplies native base-10^18 limbs and bridges to
// PostgreSQL base-10^4 NUMERIC digits.
func Example_coreLimbs() {
	a := []uint64{123_456_789_000_000_000, 1} // 1_123_456_789_000_000_000
	var pgDigits []uint16
	pgDigits = limbs.AppendBase10000(pgDigits, a)
	back, ok := limbs.FromBase10000(make([]uint64, len(a)+1), pgDigits)
	fmt.Println(ok, len(pgDigits), back)
	// Output: true 5 [123456789000000000 1]
}

// Example_coreBall evaluates exp(1) in stack-allocated Tier-1 Ball128 and
// rounds to 16 decimal digits without heap allocation.
func Example_coreBall() {
	one := ball.FromDecimalInline128(1, 0, 0, false)
	e := one.Exp()
	lo, _, exp10, neg, inexact, _, decided := e.RoundToDecimalInline(16, arith.TiesToEven)
	fmt.Println(decided, neg, inexact, lo, exp10)
	// Output: true false true 2718281828459045 -15
}

// Example_coreText scans a decimal literal without allocating and formats a
// scaled word directly into a stack buffer.
func Example_coreText() {
	parts, status := text.ScanDecimal("-123.45e+2")
	var buf [24]byte
	n := text.FormatPlain16(&buf, 12345, 2, true)
	fmt.Println(status == text.ScanOK, parts.Negative, parts.Integral, parts.Fraction, parts.Exponent, string(buf[:n]))
	// Output: true true 123 45 0 -123.45
}

// Example_coreCost estimates a multiplication's resource cost before calling
// and derives an admitting Budget, plus bounds an adaptive evaluation attempt.
func Example_coreCost() {
	x, y := decimal.MustParse("12345.67"), decimal.MustParse("89.0123")
	ctx := decimal.Decimal128()
	c, err := cost.EstimateMul(decimal.ShapeOf(x), decimal.ShapeOf(y), ctx.Spec())
	if err != nil {
		panic(err)
	}
	prod, _, err := ctx.WithBudget(c.Budget()).Mul(x, y)
	if err != nil {
		panic(err)
	}
	bound, err := cost.BoundEvaluation(decimal.Budget{MaxWork: 100_000})
	if err != nil {
		panic(err)
	}
	fmt.Println(prod, c.Digits, bound.HeapBytes > 0)
	// Output: 1098916.481741 13 true
}

// Example_migrateShopspring shows the idiomatic Decimal equivalent of a common
// shopspring/decimal pricing, division, and JSON flow.
func Example_migrateShopspring() {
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
}

// Example_migrateAPD shows the idiomatic Decimal equivalent of a
// cockroachdb/apd Context, Quantize, and Exp/Ln workflow using immutable values
// and a goroutine-local Session.
func Example_migrateAPD() {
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
}

// Example_migrateGovalues shows pairing arbitrary-precision Decimal with
// pointer-free core/fixed.Dec64 and NullDec64 for GC-free columnar storage and
// zero-alloc SQL scanning.
func Example_migrateGovalues() {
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
}
