// SPDX-License-Identifier: Apache-2.0

// Benchmark families F1–F8 (see portfolio_test.go and benchmarks/workloads
// for the portfolio contract and shared implementations).

package benchmarks

import (
	"crypto/sha256"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"testing"

	decimal "github.com/0xCarbon/decimal"
	"github.com/0xCarbon/decimal/benchmarks/workloads"
)

var sinkDecimal decimal.Decimal

const f4ExtraCorpusSHA = "247bdfe0740c2ba31e6054eaae48d32171db561462f677b1c631eb88e6c69e16"

func TestF4DisplayExtraIndependentOracle(t *testing.T) {
	for _, tc := range []struct{ input, want string }{
		{"0", "0E+0"},
		{"-0.000E+8", "0E+0"},
		{"1E+2", "100E+0"},
		{"1E-1", "100E-3"},
		{"12345", "12.345E+3"},
		{"-123.4500", "-123.4500E+0"},
		{"-5.0E-12", "-5.0E-12"},
	} {
		if got := f4ExtraEngineeringOracle(tc.input); got != tc.want {
			t.Errorf("engineering oracle(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
	if got := f4ExtraInputs(); len(got) != 256 {
		t.Errorf("supplemental F4 corpus has %d inputs, want 256", len(got))
	}
}

func TestF4DisplayExtraCorpusDigest(t *testing.T) {
	inputs := f4ExtraInputs()
	if len(inputs) != 256 {
		t.Fatalf("supplemental F4 corpus has %d inputs, want 256", len(inputs))
	}
	for i, want := range []string{"0", "-0.000E+8", "1E+2", "1E-1", "12345", "-123.4500", "9.995", "-9.995"} {
		if inputs[i] != want {
			t.Fatalf("anchor %d = %q, want %q", i, inputs[i], want)
		}
	}
	gotSHA := f4ExtraDigest(inputs)
	if gotSHA != f4ExtraCorpusSHA {
		t.Fatalf("supplemental F4 corpus SHA-256 = %s, want %s", gotSHA, f4ExtraCorpusSHA)
	}
}

func TestF4DisplayExtraRejectsCorpusDrift(t *testing.T) {
	inputs := f4ExtraInputs()
	inputs[20] = "2"
	if _, err := f4ExtraAccuracy(inputs); err == nil {
		t.Fatal("supplemental F4 accuracy accepted a changed corpus")
	}
}

func TestF4DisplayExtraPublicAccuracy(t *testing.T) {
	inputs := f4ExtraInputs()
	checks, err := f4ExtraAccuracy(inputs)
	if err != nil {
		t.Fatal(err)
	}
	if len(checks.values) != 256 || len(checks.engineeringGot) != 256 || len(checks.fmtGot) != 256 {
		t.Fatalf("supplemental F4 checks cover %d values, %d Engineering and %d fmt outputs; want 256 each", len(checks.values), len(checks.engineeringGot), len(checks.fmtGot))
	}
	requireMatchedAccuracy(t, "F4DisplayExtra/engineering", checks.engineeringGot, checks.engineeringWant)
	requireMatchedAccuracy(t, "F4DisplayExtra/fmt", checks.fmtGot, checks.fmtWant)
}

type f4ExtraCheck struct {
	values                          []decimal.Decimal
	engineeringGot, engineeringWant []string
	fmtGot, fmtWant                 []string
}

func f4ExtraInputs() []string {
	inputs := append([]string(nil), portfolioF4Inputs["scientific"]...)
	for i := range inputs {
		if i%2 == 1 {
			inputs[i] = "-" + inputs[i]
		}
	}
	anchors := [...]string{
		"0", "-0.000E+8", "1E+2", "1E-1", "12345", "-123.4500", "9.995", "-9.995",
		"1.235", "1.245", "1.2451", "0.000012345", "9999999999999999999999999999999999999999",
		"-0.0000000012300", "1000E+9", "-5.0E-12",
	}
	copy(inputs, anchors[:])
	return inputs
}

func f4ExtraDigest(inputs []string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(inputs, "\n")+"\n")))
}

func f4ExtraEngineeringOracle(input string) string {
	negative := strings.HasPrefix(input, "-")
	input = strings.TrimPrefix(input, "-")
	exponent := int64(0)
	if at := strings.IndexAny(input, "Ee"); at >= 0 {
		var err error
		exponent, err = strconv.ParseInt(input[at+1:], 10, 64)
		if err != nil {
			panic("invalid F4 supplemental exponent: " + input)
		}
		input = input[:at]
	}
	integer, fraction, hasPoint := strings.Cut(input, ".")
	if !hasPoint {
		fraction = ""
	}
	digits := strings.TrimLeft(integer+fraction, "0")
	if digits == "" {
		return "0E+0"
	}
	exponent -= int64(len(fraction))
	adjusted := exponent + int64(len(digits)-1)
	group := adjusted / 3 * 3
	if adjusted < 0 && adjusted%3 != 0 {
		group -= 3
	}
	before := int(adjusted - group + 1)
	if len(digits) < before {
		digits += strings.Repeat("0", before-len(digits))
	}
	coefficient := digits[:before]
	if len(digits) > before {
		coefficient += "." + digits[before:]
	}
	if negative {
		coefficient = "-" + coefficient
	}
	groupText := strconv.FormatInt(group, 10)
	if group >= 0 {
		groupText = "+" + groupText
	}
	return coefficient + "E" + groupText
}

func f4ExtraAccuracy(inputs []string) (f4ExtraCheck, error) {
	if len(inputs) != 256 || f4ExtraDigest(inputs) != f4ExtraCorpusSHA {
		return f4ExtraCheck{}, fmt.Errorf("F4 supplemental corpus size or digest mismatch")
	}
	checks := f4ExtraCheck{
		values:          make([]decimal.Decimal, len(inputs)),
		engineeringGot:  make([]string, len(inputs)),
		engineeringWant: make([]string, len(inputs)),
		fmtGot:          make([]string, len(inputs)),
		fmtWant:         make([]string, len(inputs)),
	}
	for i, input := range inputs {
		value, err := decimal.Parse(input)
		if err != nil {
			return f4ExtraCheck{}, fmt.Errorf("F4 supplemental input %d %q: %w", i, input, err)
		}
		checks.values[i] = value
		checks.engineeringGot[i], err = value.Engineering()
		if err != nil {
			return f4ExtraCheck{}, fmt.Errorf("F4 Engineering input %d %q: %w", i, input, err)
		}
		checks.engineeringWant[i] = f4ExtraEngineeringOracle(input)
		checks.fmtGot[i] = fmt.Sprintf("%12.3e", value)
		body := f4ExpectedScientific3(input)
		checks.fmtWant[i] = strings.Repeat(" ", max(0, 12-len(body))) + body
		inputRat, inputOK := new(big.Rat).SetString(input)
		engRat, engOK := new(big.Rat).SetString(checks.engineeringGot[i])
		wantEngRat, wantEngOK := new(big.Rat).SetString(checks.engineeringWant[i])
		fmtRat, fmtOK := new(big.Rat).SetString(strings.TrimSpace(checks.fmtGot[i]))
		wantFmtRat, wantFmtOK := new(big.Rat).SetString(body)
		if !inputOK || !engOK || !wantEngOK || !fmtOK || !wantFmtOK || engRat.Cmp(inputRat) != 0 || wantEngRat.Cmp(inputRat) != 0 || fmtRat.Cmp(wantFmtRat) != 0 {
			return f4ExtraCheck{}, fmt.Errorf("F4 supplemental numeric mismatch at %d: input %q, Engineering %q/%q, fmt %q/%q", i, input, checks.engineeringGot[i], checks.engineeringWant[i], checks.fmtGot[i], checks.fmtWant[i])
		}
	}
	return checks, nil
}

func roundRatTiesToEven(q *big.Rat, places int64) string {
	return workloads.RoundRatTiesToEven(q, places)
}

// BenchmarkF1Parse measures the parse family (conversion family).
func BenchmarkF1Parse(b *testing.B) { workloads.BenchDecimalF1Parse(b) }

// BenchmarkF2Aggregate measures 1000 public exact adds per iteration.
func BenchmarkF2Aggregate(b *testing.B) { workloads.BenchDecimalF2Aggregate(b) }

// BenchmarkF3MoneyLoop runs price*qty -> round -> accumulate -> fee -> net.
func BenchmarkF3MoneyLoop(b *testing.B) { workloads.BenchDecimalF3MoneyLoop(b) }

// BenchmarkF4Format measures the format family (plain, fixed2dp, scientific).
func BenchmarkF4Format(b *testing.B) { workloads.BenchDecimalF4Format(b) }

// BenchmarkF4DisplayExtra supplements the F4 table with Engineering and fmt.Formatter.
func BenchmarkF4DisplayExtra(b *testing.B) {
	inputs := f4ExtraInputs()
	if len(inputs) != 256 {
		b.Fatalf("F4 supplemental corpus has %d inputs, want 256", len(inputs))
	}
	checks, err := f4ExtraAccuracy(inputs)
	if err != nil {
		b.Fatal(err)
	}
	requireMatchedAccuracy(b, "F4DisplayExtra/engineering", checks.engineeringGot, checks.engineeringWant)
	requireMatchedAccuracy(b, "F4DisplayExtra/fmt", checks.fmtGot, checks.fmtWant)
	b.Run("decimal/engineering", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		i := 0
		for b.Loop() {
			var err error
			sinkString, err = checks.values[i].Engineering()
			if err != nil {
				b.Fatal(err)
			}
			i = (i + 1) & 255
		}
	})
	b.Run("decimal/fmt", func(b *testing.B) {
		b.ReportAllocs()
		b.ResetTimer()
		i := 0
		for b.Loop() {
			sinkString = fmt.Sprintf("%12.3e", checks.values[i])
			i = (i + 1) & 255
		}
	})
}

// BenchmarkF5MapKey measures two public numeric-key recipes over 1024-entry churn.
func BenchmarkF5MapKey(b *testing.B) { workloads.BenchDecimalF5MapKey(b) }

// BenchmarkF6TightArith measures public 19-digit add, multiply, small multiply,
// division and comparison paths.
func BenchmarkF6TightArith(b *testing.B) { workloads.BenchDecimalF6TightArith(b) }

// BenchmarkF7JSON measures family F7 JSON (plain and quoted variants).
func BenchmarkF7JSON(b *testing.B) { workloads.BenchDecimalF7JSON(b) }

// BenchmarkF8Database times family F8: database/sql round trip through the
// in-tree fake driver.
func BenchmarkF8Database(b *testing.B) { workloads.BenchDecimalF8Database(b) }
