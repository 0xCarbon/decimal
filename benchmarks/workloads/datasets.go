// SPDX-License-Identifier: Apache-2.0

package workloads

import (
	"math/rand"
	"strconv"
	"strings"
)

// PortfolioSeed is the committed input seed shared across all benchmark families.
const PortfolioSeed = 20260918

// NewPortfolioRNG returns a fresh deterministic source rooted at PortfolioSeed.
func NewPortfolioRNG() *rand.Rand {
	return rand.New(rand.NewSource(PortfolioSeed))
}

// PortfolioFamilyVariants is the fixed name table for families F1–F12.
// No variant name may end in -<digits>, which go test strips as a GOMAXPROCS suffix.
var PortfolioFamilyVariants = map[string][]string{
	"F1Parse":      {"money6", "int19", "big40", "expform"},
	"F2Aggregate":  {"mixed1000"},
	"F3MoneyLoop":  {"price-qty-round-fee"},
	"F4Format":     {"plain", "fixed2dp", "scientific"},
	"F5MapKey":     {"string1024", "hasher1024", "key1024"},
	"F6TightArith": {"add19", "mul19", "mulsmall", "div2dp", "divby4", "cmp19"},
	"F7JSON":       {"plain", "quoted"},
	"F8Database": {
		"valuer-scan", "sqldecimal-compose", "null-roundtrip",
		"fixed64-valuer-scan", "fixed64-null-roundtrip",
		"fixed128-valuer-scan", "fixed128-null-roundtrip",
	},
	"F9Transcendentals": func() []string {
		var out []string
		for _, op := range F9Ops {
			for _, p := range F9Precisions {
				out = append(out, op+"-p"+strconv.FormatUint(uint64(p), 10))
			}
		}
		return out
	}(),
	"F10WideArith": {
		"div-p16", "div-p34", "div-p100",
		"quorem-d128", "quorem-wide",
		"addgap-zero-above", "addgap-zero-below",
		"mulctx-200d", "mulctx-1500d",
		"frombigint-500d", "bigint-500d",
		"frombigint-5000d", "bigint-5000d",
		"fromrat-d128", "rat-d128",
	},
	"F11IOSIMD": {
		"parse-22d", "parse-34d",
		"unmarshaljson-22d", "unmarshaljson-34d",
		"scan-22d", "scan-34d",
		"appendtext-1m-e2", "appendtext-e4", "appendtext-e6", "appendtext-e8",
		"fixed-slow", "scientific-slow",
		"format-fprintf",
		"fromfloat64ctx-1e6neg", "fromfloat64ctx-normalmin",
		"scan-string-6B", "scan-string-19B", "scan-string-34B", "scan-string-128B",
		"scan-string-256B", "scan-string-1KB", "scan-string-16KB", "scan-string-64KB",
		"scan-bytes-6B", "scan-bytes-19B", "scan-bytes-34B", "scan-bytes-128B",
		"scan-bytes-256B", "scan-bytes-1KB", "scan-bytes-16KB", "scan-bytes-64KB",
	},
	"F12GCBatch": {
		"gc-slice-1m",
		"gc-slice-fixed128-1m",
		"gc-slice-fixed64-1m",
		"sum-samescale-1k",
		"sum-samescale-fixed64-1k",
		"sum-samescale-fixed128-1k",
		"sum-mixedscale-1k",
		"sum-mixedscale-fixed64-1k",
		"sum-mixedscale-fixed128-1k",
	},
}

// RandDigits returns n decimal digits drawn from r.
func RandDigits(r *rand.Rand, n int) string {
	var sb strings.Builder
	sb.Grow(n)
	for range n {
		sb.WriteByte(byte('0' + r.Intn(10)))
	}
	return sb.String()
}

// RandNonzeroDigits returns n decimal digits with a nonzero leading digit.
func RandNonzeroDigits(r *rand.Rand, n int) string {
	return strconv.Itoa(1+r.Intn(9)) + RandDigits(r, n-1)
}

// ------------------------------------------------------------------ F1–F8

// F1ParseInputs returns the F1 parse corpus per variant.
func F1ParseInputs() map[string][]string {
	r := NewPortfolioRNG()
	out := map[string][]string{}
	for range 256 {
		major := RandNonzeroDigits(r, 4)
		minor := RandDigits(r, 2)
		out["money6"] = append(out["money6"], major+"."+minor)
		out["int19"] = append(out["int19"], RandNonzeroDigits(r, 19))
		out["big40"] = append(out["big40"], RandNonzeroDigits(r, 1)+"."+RandDigits(r, 39))
		out["expform"] = append(out["expform"], "1."+RandDigits(r, 4)+"E+"+strconv.Itoa(r.Intn(9)+1))
	}
	return out
}

// PortfolioF1Inputs is the committed-seed F1 corpus.
var PortfolioF1Inputs = F1ParseInputs()

// F2AggregateInputs returns 1000 mixed-scale exact-add operands.
func F2AggregateInputs() []string {
	r := NewPortfolioRNG()
	out := make([]string, 0, 1000)
	for range 1000 {
		scale := r.Intn(4)
		var sb strings.Builder
		sb.WriteString(strings.TrimLeft(RandDigits(r, 1+r.Intn(6)), "0"))
		if scale > 0 {
			sb.WriteByte('.')
			sb.WriteString(RandDigits(r, scale))
		}
		if sb.Len() == 0 || sb.String() == "." {
			sb.Reset()
			sb.WriteByte('0')
		}
		out = append(out, sb.String())
	}
	return out
}

// PortfolioF2Inputs is the committed-seed F2 corpus.
var PortfolioF2Inputs = F2AggregateInputs()

// F3MoneyLoopInputs returns 256 prices with integer quantities 1..50.
func F3MoneyLoopInputs() (prices, qtys []string) {
	prices = []string{"0.005", "0.015", "0.0050", "0.0051", "0.004", "0.006"}
	qtys = []string{"1", "1", "1", "1", "1", "1"}
	r := NewPortfolioRNG()
	for range 256 - len(prices) {
		prices = append(prices, RandNonzeroDigits(r, 1+r.Intn(3))+"."+RandDigits(r, 3+r.Intn(2)))
		qtys = append(qtys, strconv.Itoa(1+r.Intn(50)))
	}
	return prices, qtys
}

// F4FormatInputs returns values per F4 variant.
func F4FormatInputs() map[string][]string {
	r := NewPortfolioRNG()
	out := map[string][]string{}
	fixedSuffixes := [...]string{".00", ".12", ".123", ".126", ".125", ".135", ".999", ".995"}
	for i := range 256 {
		out["plain"] = append(out["plain"], RandDigits(r, 1+r.Intn(9)))
		fixed := RandDigits(r, 1+r.Intn(5)) + fixedSuffixes[i%len(fixedSuffixes)]
		if i%16 >= 8 {
			fixed = "-" + fixed
		}
		out["fixed2dp"] = append(out["fixed2dp"], fixed)
		out["scientific"] = append(out["scientific"], RandDigits(r, 1)+"."+RandDigits(r, 6)+"E-"+strconv.Itoa(r.Intn(6)))
	}
	return out
}

// PortfolioF4Inputs is the committed-seed F4 corpus.
var PortfolioF4Inputs = F4FormatInputs()

// F5KeyInput pairs a base literal with an equal-value cohort literal.
type F5KeyInput struct {
	Base   string
	Cohort string
}

// F5MapKeyInputs returns 1024 distinct numeric keys plus alternate same-value cohorts.
func F5MapKeyInputs() []F5KeyInput {
	r := NewPortfolioRNG()
	out := make([]F5KeyInput, 0, 1024)
	for _, index := range r.Perm(1024) {
		base := strconv.Itoa(1000+index) + "." + RandDigits(r, 2)
		out = append(out, F5KeyInput{Base: base, Cohort: base + "0"})
	}
	return out
}

// PortfolioF5Inputs is the committed-seed F5 corpus.
var PortfolioF5Inputs = F5MapKeyInputs()

// F6TightInputs returns operand pairs per F6 variant.
func F6TightInputs() map[string][2]string { return F6TightInputsFrom(NewPortfolioRNG()) }

// F6TightInputsFrom generates F6 operand pairs from r.
func F6TightInputsFrom(r *rand.Rand) map[string][2]string {
	pair := func() [2]string {
		return [2]string{RandNonzeroDigits(r, 19), RandNonzeroDigits(r, 19)}
	}
	return map[string][2]string{
		"add19": pair(), "mul19": pair(), "mulsmall": {RandNonzeroDigits(r, 19), strconv.Itoa(1 + r.Intn(9))},
		"div2dp": pair(), "divby4": {RandNonzeroDigits(r, 19), strconv.Itoa(4)}, "cmp19": pair(),
	}
}

// PortfolioF6Inputs is the committed-seed F6 corpus.
var PortfolioF6Inputs = F6TightInputs()

// F7JSONValues returns the F7 JSON corpus per variant.
func F7JSONValues() map[string][]string {
	r := NewPortfolioRNG()
	out := map[string][]string{}
	for range 256 {
		v := strconv.Itoa(r.Intn(1_000_000)) + "." + RandDigits(r, 2)
		out["plain"] = append(out["plain"], v)
		out["quoted"] = append(out["quoted"], `"`+v+`"`)
	}
	return out
}

// F8NullPattern derives the NULL pattern for F8 null-roundtrip from PortfolioSeed.
func F8NullPattern(n int) []bool {
	r := NewPortfolioRNG()
	valid := make([]bool, n)
	for i := range valid {
		valid[i] = r.Intn(4) != 0
	}
	return valid
}

// ------------------------------------------------------------------ F9 Transcendentals

// F9Ops lists all 19 algebraic/transcendental operations measured in F9.
var F9Ops = []string{
	"exp", "ln", "log10", "pow", "powdec",
	"sin", "cos", "tan",
	"asin", "acos", "atan", "atan2",
	"sinh", "cosh", "tanh",
	"asinh", "acosh", "atanh",
	"sqrt",
}

// F9Precisions lists the four precisions measured in F9.
var F9Precisions = []uint32{16, 34, 100, 300}

// F9UnaryInputs returns four well-conditioned, non-trivial domain inputs per unary F9 op.
// All inputs avoid trivial exact shortcuts (0, 1, exact powers of 10, exact squares) and
// remain well inside finite domains across p=16, 34, 100, 300.
func F9UnaryInputs(op string) []string {
	switch op {
	case "exp":
		return []string{"0.73125", "-0.41875", "1.23456", "2.15625"}
	case "ln", "log10":
		return []string{"2.71828", "0.37512", "12.3456", "1.05127"}
	case "sin", "cos", "tan":
		return []string{"0.52359", "-0.78539", "1.04719", "0.31415"}
	case "asin", "acos":
		return []string{"0.375", "-0.625", "0.8125", "-0.25"}
	case "atan":
		return []string{"0.5", "-1.25", "2.75", "0.1875"}
	case "sinh", "cosh", "tanh":
		return []string{"0.625", "-1.125", "1.75", "0.3125"}
	case "asinh":
		return []string{"0.75", "-1.5", "2.25", "0.375"}
	case "acosh":
		return []string{"1.25", "2.5", "4.125", "1.625"}
	case "atanh":
		return []string{"0.375", "-0.625", "0.75", "-0.25"}
	case "sqrt":
		return []string{"2", "3.14159", "1234.56", "0.075"}
	default:
		return nil
	}
}

// F9PowIntInput pairs a decimal base with an int32 exponent for F9 Pow.
type F9PowIntInput struct {
	Base string
	Exp  int32
}

// F9PowIntInputs returns four compounding-style inputs for F9 Pow.
func F9PowIntInputs() []F9PowIntInput {
	return []F9PowIntInput{
		{Base: "1.002345", Exp: 365},
		{Base: "1.0125", Exp: 85},
		{Base: "0.9975", Exp: 120},
		{Base: "1.00075", Exp: 360},
	}
}

// F9PairInput pairs two decimal literals for binary F9 ops (PowDecimal, Atan2).
type F9PairInput struct {
	A, B string
}

// F9PowDecInputs returns four (x, y) pairs for F9 PowDecimal.
func F9PowDecInputs() []F9PairInput {
	return []F9PairInput{
		{A: "2.345", B: "0.7125"},
		{A: "1.0525", B: "3.45"},
		{A: "0.875", B: "1.375"},
		{A: "3.1415", B: "0.5"},
	}
}

// F9Atan2Inputs returns four (y, x) pairs spanning all four quadrants for F9 Atan2.
func F9Atan2Inputs() []F9PairInput {
	return []F9PairInput{
		{A: "0.75", B: "1.25"},
		{A: "1.5", B: "-0.5"},
		{A: "-0.625", B: "-1.375"},
		{A: "-1.125", B: "0.875"},
	}
}

// ------------------------------------------------------------------ F10 Wide Arithmetic

// F10DivPairs returns 64 deterministic (x, y) division pairs sized for precision p.
func F10DivPairs(p int) [][2]string {
	r := rand.New(rand.NewSource(PortfolioSeed + int64(p)*17))
	out := make([][2]string, 64)
	for i := range out {
		x := RandNonzeroDigits(r, p)
		y := RandNonzeroDigits(r, p)
		expX := -r.Intn(p / 2)
		expY := -r.Intn(p / 2)
		out[i] = [2]string{
			x + "E" + strconv.Itoa(expX),
			y + "E" + strconv.Itoa(expY),
		}
	}
	return out
}

// F10QuoRemPairs returns deterministic (x, y) integer-division pairs.
func F10QuoRemPairs(wide bool) [][2]string {
	seed := int64(PortfolioSeed + 101)
	xDigits, yDigits := 34, 17
	if wide {
		seed = PortfolioSeed + 102
		xDigits, yDigits = 120, 45
	}
	r := rand.New(rand.NewSource(seed))
	out := make([][2]string, 64)
	for i := range out {
		x := RandNonzeroDigits(r, xDigits)
		y := RandNonzeroDigits(r, yDigits)
		out[i] = [2]string{x[:xDigits-2] + "." + x[xDigits-2:], y[:yDigits-2] + "." + y[yDigits-2:]}
	}
	return out
}

// F10MulContextPair returns a deterministic pair of digits-long operands for wide Context.Mul.
func F10MulContextPair(digits int) (string, string) {
	r := rand.New(rand.NewSource(PortfolioSeed + int64(digits)*31))
	x := RandNonzeroDigits(r, digits)
	y := RandNonzeroDigits(r, digits)
	return x[:1] + "." + x[1:], y[:1] + "." + y[1:]
}

// F10BigIntStrings returns 16 deterministic integer strings of length digits.
func F10BigIntStrings(digits int) []string {
	r := rand.New(rand.NewSource(PortfolioSeed + int64(digits)*43))
	out := make([]string, 16)
	for i := range out {
		s := RandNonzeroDigits(r, digits)
		if i%2 == 1 {
			s = "-" + s
		}
		out[i] = s
	}
	return out
}

// F10RatInputs returns 64 deterministic Decimal128-scale exact decimal strings (denominator 10^s)
// for FromRat / Rat benchmarks.
func F10RatInputs() []string {
	r := rand.New(rand.NewSource(PortfolioSeed + 109))
	out := make([]string, 64)
	for i := range out {
		digits := RandNonzeroDigits(r, 34)
		// Ensure last digit is odd and not 5 so the scale doesn't trivially collapse.
		last := byte('1' + 2*(r.Intn(4)))
		if last == '5' {
			last = '7'
		}
		digits = digits[:33] + string(last)
		s := digits[:18] + "." + digits[18:]
		if i%2 == 1 {
			s = "-" + s
		}
		out[i] = s
	}
	return out
}

// ------------------------------------------------------------------ F11 I/O & SIMD

// F11InlineDigitsCorpus returns 256 deterministic decimal literals of the given total
// significant digit count (e.g. 22 or 34) with 6 fractional digits.
func F11InlineDigitsCorpus(digits int) []string {
	r := rand.New(rand.NewSource(PortfolioSeed + int64(digits)*53))
	out := make([]string, 256)
	for i := range out {
		d := RandNonzeroDigits(r, digits)
		s := d[:digits-6] + "." + d[digits-6:]
		if i%4 == 3 {
			s = "-" + s
		}
		out[i] = s
	}
	return out
}

// F11AppendTextCorpus returns 256 deterministic financial-scale decimal literals:
//   - "1m-e2": $1M..$999M at e=-2
//   - "e4":    SQL MONEY / DECIMAL(19,4) at e=-4
//   - "e6":    USDC-style at e=-6
//   - "e8":    BTC-style at e=-8
func F11AppendTextCorpus(variant string) []string {
	var intDigits, fracDigits int
	var seedOffset int64
	switch variant {
	case "1m-e2":
		intDigits, fracDigits, seedOffset = 8, 2, 1101
	case "e4":
		intDigits, fracDigits, seedOffset = 6, 4, 1102
	case "e6":
		intDigits, fracDigits, seedOffset = 5, 6, 1103
	case "e8":
		intDigits, fracDigits, seedOffset = 4, 8, 1104
	default:
		panic("unknown F11AppendTextCorpus variant: " + variant)
	}
	r := rand.New(rand.NewSource(PortfolioSeed + seedOffset))
	out := make([]string, 256)
	for i := range out {
		s := RandNonzeroDigits(r, intDigits) + "." + RandDigits(r, fracDigits)
		if i%4 == 3 {
			s = "-" + s
		}
		out[i] = s
	}
	return out
}

// F11SlowDisplayCorpus returns 64 deterministic 60-digit (>38d slow) decimal literals.
func F11SlowDisplayCorpus() []string {
	r := rand.New(rand.NewSource(PortfolioSeed + 1110))
	out := make([]string, 64)
	for i := range out {
		d := RandNonzeroDigits(r, 60)
		s := d[:12] + "." + d[12:]
		if i%2 == 1 {
			s = "-" + s
		}
		out[i] = s
	}
	return out
}

// F11ScanSize defines one digit-scan sweep point.
type F11ScanSize struct {
	Label string
	Bytes int
}

// F11ScanSizes lists the 8 digit-scan sweep points from 6B to 64KB.
var F11ScanSizes = []F11ScanSize{
	{Label: "6B", Bytes: 6},
	{Label: "19B", Bytes: 19},
	{Label: "34B", Bytes: 34},
	{Label: "128B", Bytes: 128},
	{Label: "256B", Bytes: 256},
	{Label: "1KB", Bytes: 1024},
	{Label: "16KB", Bytes: 16 * 1024},
	{Label: "64KB", Bytes: 64 * 1024},
}

// F11ScanLiteral builds a deterministic fractional decimal string of exactly n bytes
// (n-1 ASCII digits plus one decimal point in the middle).
func F11ScanLiteral(n int) string {
	digits := strings.Repeat("1234567890", n/10+2)[:n-1]
	mid := (n - 1) / 2
	return digits[:mid] + "." + digits[mid:]
}

// ------------------------------------------------------------------ F12 GC & Batch

// F12GCSliceLen is the live slice length used by the GC mark/scan benchmark.
const F12GCSliceLen = 1_000_000

// F12SameScaleInputs returns 1000 deterministic inline financial values all at scale -2.
func F12SameScaleInputs() []string {
	r := rand.New(rand.NewSource(PortfolioSeed + 1201))
	out := make([]string, 1000)
	for i := range out {
		s := RandNonzeroDigits(r, 1+r.Intn(6)) + "." + RandDigits(r, 2)
		if i%5 == 4 {
			s = "-" + s
		}
		out[i] = s
	}
	return out
}
