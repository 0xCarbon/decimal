// SPDX-License-Identifier: Apache-2.0

package workloads

import (
	"fmt"
	"hash/maphash"
	"math/big"
	"strconv"
	"strings"
	"testing"

	decimal "github.com/0xCarbon/decimal"
	"github.com/0xCarbon/decimal/core/fixed"
)

// Exported sinks keep timed benchmark loops from being optimized away.
var (
	SinkDecimal decimal.Decimal
	SinkDec64   fixed.Dec64
	SinkDec128  fixed.Dec128
	SinkString  string
	SinkInt     int
	SinkBytes   []byte
	SinkBigInt  *big.Int
	SinkBigRat  *big.Rat
)

// ------------------------------------------------------------------ F1 Parse

// BenchDecimalF1Parse measures public Parse on the F1 corpus with matched-accuracy preconditions.
func BenchDecimalF1Parse(b *testing.B) {
	inputs := PortfolioF1Inputs
	for _, variant := range PortfolioFamilyVariants["F1Parse"] {
		corpus := inputs[variant]
		b.Run("decimal/"+variant, func(b *testing.B) {
			got := make([]string, len(corpus))
			want := make([]string, len(corpus))
			for i, input := range corpus {
				value, err := decimal.Parse(input)
				if err != nil {
					b.Fatalf("Parse(%q): %v", input, err)
				}
				text, err := value.Text()
				if err != nil {
					b.Fatalf("Text(Parse(%q)): %v", input, err)
				}
				parsed, ok := new(big.Rat).SetString(text)
				if !ok {
					b.Fatalf("canonical text %q is not a rational", text)
				}
				oracle, ok := new(big.Rat).SetString(input)
				if !ok {
					b.Fatalf("portfolio input %q is not a rational", input)
				}
				if parsed.Cmp(oracle) != 0 {
					b.Fatalf("numeric mismatch on F1 %s input %q: got %s, want %s", variant, input, parsed.RatString(), oracle.RatString())
				}
				got[i], want[i] = text, F1ExpectedCanonical(variant, input)
			}
			RequireMatchedAccuracy(b, "F1Parse/"+variant, got, want)
			b.ReportAllocs()
			b.ResetTimer()
			i := 0
			for b.Loop() {
				var err error
				SinkDecimal, err = decimal.Parse(corpus[i])
				if err != nil {
					b.Fatal(err)
				}
				if i++; i == len(corpus) {
					i = 0
				}
			}
		})
	}
}

// ------------------------------------------------------------------ F2 Aggregate

// BenchDecimalF2Aggregate measures 1000 public exact adds per iteration.
func BenchDecimalF2Aggregate(b *testing.B) {
	inputs := PortfolioF2Inputs
	if len(inputs) != 1000 {
		b.Fatalf("F2 corpus has %d operands, want 1000", len(inputs))
	}
	values := make([]decimal.Decimal, len(inputs))
	got, want := make([]string, len(inputs)), make([]string, len(inputs))
	cohortGot, cohortWant := make([]string, len(inputs)), make([]string, len(inputs))
	var sum decimal.Decimal
	oracle := new(big.Rat)
	scale := 0
	for i, input := range inputs {
		var err error
		values[i], err = decimal.Parse(input)
		if err != nil {
			b.Fatalf("Parse(%q): %v", input, err)
		}
		sum, err = sum.Add(values[i])
		if err != nil {
			b.Fatalf("F2 prefix %d Add: %v", i, err)
		}
		text, err := sum.Text()
		if err != nil {
			b.Fatalf("F2 prefix %d Text: %v", i, err)
		}
		numeric, ok := new(big.Rat).SetString(text)
		if !ok {
			b.Fatalf("F2 prefix %d invalid result %q", i, text)
		}
		operand, ok := new(big.Rat).SetString(input)
		if !ok {
			b.Fatalf("F2 invalid input %q", input)
		}
		oracle.Add(oracle, operand)
		got[i], want[i] = numeric.RatString(), oracle.RatString()
		if dot := strings.IndexByte(input, '.'); dot >= 0 {
			scale = max(scale, len(input)-dot-1)
		}
		cohortGot[i], cohortWant[i] = text, oracle.FloatString(scale)
	}
	b.Run("decimal/mixed1000", func(b *testing.B) {
		RequireMatchedAccuracy(b, "F2Aggregate/mixed1000", got, want)
		RequireMatchedAccuracy(b, "F2Aggregate/mixed1000-cohort", cohortGot, cohortWant)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			var accumulator decimal.Decimal
			for _, value := range values {
				var err error
				accumulator, err = accumulator.Add(value)
				if err != nil {
					b.Fatal(err)
				}
			}
			SinkDecimal = accumulator
		}
	})
}

// ------------------------------------------------------------------ F3 MoneyLoop

// F3Line pairs a price and quantity for the F3 money loop.
type F3Line struct {
	Price, Quantity decimal.Decimal
}

// F3Result holds the final stages of one F3 money loop execution.
type F3Result struct {
	Subtotal, FeeRaw, Fee, Net decimal.Decimal
	FeeConditions              decimal.Conditions
}

// F3OracleTotals holds the oracle text of the four F3 final stages.
type F3OracleTotals struct {
	Subtotal, FeeRaw, Fee, Net string
}

// F3MoneyLoop executes price*qty -> Quantize(-2, TiesAwayFromZero) -> accumulate -> fee -> net.
func F3MoneyLoop(lines []F3Line, feeRate decimal.Decimal, observe func(int, decimal.Decimal, decimal.Decimal, decimal.Decimal, decimal.Conditions)) (F3Result, error) {
	subtotal := decimal.Zero()
	for i, line := range lines {
		product, err := line.Price.Mul(line.Quantity)
		if err != nil {
			return F3Result{}, fmt.Errorf("line %d product: %w", i, err)
		}
		rounded, conditions, err := product.Quantize(-2, decimal.TiesAwayFromZero)
		if err != nil {
			return F3Result{}, fmt.Errorf("line %d round: %w", i, err)
		}
		subtotal, err = subtotal.Add(rounded)
		if err != nil {
			return F3Result{}, fmt.Errorf("line %d accumulate: %w", i, err)
		}
		if observe != nil {
			observe(i, product, rounded, subtotal, conditions)
		}
	}
	feeRaw, err := subtotal.Mul(feeRate)
	if err != nil {
		return F3Result{}, fmt.Errorf("fee product: %w", err)
	}
	fee, feeConditions, err := feeRaw.Quantize(-2, decimal.TiesAwayFromZero)
	if err != nil {
		return F3Result{}, fmt.Errorf("fee round: %w", err)
	}
	net, err := subtotal.Sub(fee)
	if err != nil {
		return F3Result{}, fmt.Errorf("net subtract: %w", err)
	}
	return F3Result{subtotal, feeRaw, fee, net, feeConditions}, nil
}

// F3Text renders a Decimal's canonical text or fails tb.
func F3Text(tb testing.TB, value decimal.Decimal) string {
	tb.Helper()
	text, err := value.Text()
	if err != nil {
		tb.Fatal(err)
	}
	return text
}

// F3MoneyLoopAccuracy validates source cohorts and every stage against math/big.Rat.
func F3MoneyLoopAccuracy(tb testing.TB, prices, quantities []string) ([]F3Line, decimal.Decimal, F3OracleTotals) {
	tb.Helper()
	if len(prices) == 0 || len(prices) != len(quantities) {
		tb.Fatalf("F3 corpus arity %d/%d", len(prices), len(quantities))
	}
	lines := make([]F3Line, len(prices))
	priceRats, quantityRats := make([]*big.Rat, len(prices)), make([]*big.Rat, len(prices))
	gotInputs, wantInputs := make([]string, 0, len(prices)*2), make([]string, 0, len(prices)*2)
	for i := range prices {
		var err error
		lines[i].Price, err = decimal.Parse(prices[i])
		if err != nil {
			tb.Fatalf("F3 price %d: %v", i, err)
		}
		lines[i].Quantity, err = decimal.Parse(quantities[i])
		if err != nil {
			tb.Fatalf("F3 quantity %d: %v", i, err)
		}
		priceRats[i], quantityRats[i] = F3Rat(tb, prices[i]), F3Rat(tb, quantities[i])
		gotInputs = append(gotInputs, F3Text(tb, lines[i].Price), F3Text(tb, lines[i].Quantity))
		wantInputs = append(wantInputs, prices[i], quantities[i])
	}
	RequireMatchedAccuracy(tb, "F3MoneyLoop/input-cohorts", gotInputs, wantInputs)
	rate := decimal.MustParse("0.0029")
	if F3Text(tb, rate) != "0.0029" {
		tb.Fatal("F3 fee rate cohort changed")
	}
	got := make([]string, 0, len(lines)*4+4)
	result, err := F3MoneyLoop(lines, rate, func(_ int, product, rounded, subtotal decimal.Decimal, conditions decimal.Conditions) {
		got = append(got, F3Text(tb, product), F3Text(tb, rounded), F3Text(tb, subtotal), strconv.FormatUint(uint64(conditions), 10))
	})
	if err != nil {
		tb.Fatal(err)
	}
	got = append(got, F3Text(tb, result.FeeRaw), F3Text(tb, result.Fee), F3Text(tb, result.Net), strconv.FormatUint(uint64(result.FeeConditions), 10))
	want := make([]string, 0, len(got))
	subtotal := new(big.Rat)
	for i := range lines {
		product := new(big.Rat).Mul(priceRats[i], quantityRats[i])
		scale := F3Scale(prices[i]) + F3Scale(quantities[i])
		rounded, conditions := F3RoundCents(product, scale > 2)
		subtotal.Add(subtotal, rounded)
		want = append(want, product.FloatString(scale), rounded.FloatString(2), subtotal.FloatString(2), strconv.FormatUint(uint64(conditions), 10))
	}
	feeRaw := new(big.Rat).Mul(subtotal, F3Rat(tb, "0.0029"))
	fee, feeConditions := F3RoundCents(feeRaw, true)
	net := new(big.Rat).Sub(subtotal, fee)
	want = append(want, feeRaw.FloatString(6), fee.FloatString(2), net.FloatString(2), strconv.FormatUint(uint64(feeConditions), 10))
	RequireMatchedAccuracy(tb, "F3MoneyLoop/price-qty-round-fee", got, want)
	return lines, rate, F3OracleTotals{subtotal.FloatString(2), feeRaw.FloatString(6), fee.FloatString(2), net.FloatString(2)}
}

// BenchDecimalF3MoneyLoop runs price*qty -> round -> accumulate -> fee -> net per iteration.
func BenchDecimalF3MoneyLoop(b *testing.B) {
	prices, qtys := F3MoneyLoopInputs()
	b.Run("decimal/price-qty-round-fee", func(b *testing.B) {
		lines, rate, _ := F3MoneyLoopAccuracy(b, prices, qtys)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			result, err := F3MoneyLoop(lines, rate, nil)
			if err != nil {
				b.Fatal(err)
			}
			SinkDecimal = result.Net
		}
	})
}

// ------------------------------------------------------------------ F4 Format

// F4FormatValue formats value according to the F4 display variant.
func F4FormatValue(variant string, value decimal.Decimal) (string, error) {
	switch variant {
	case "fixed2dp":
		return value.Fixed(2, decimal.TiesToEven)
	case "scientific":
		return value.Scientific(3, decimal.TiesToEven)
	default:
		panic("unknown F4 display variant: " + variant)
	}
}

// BenchDecimalF4Format measures the F4 format family (plain, fixed2dp, scientific).
func BenchDecimalF4Format(b *testing.B) {
	inputs := PortfolioF4Inputs
	for _, variant := range PortfolioFamilyVariants["F4Format"] {
		corpus := inputs[variant]
		if variant == "plain" {
			values := make([]decimal.Decimal, len(corpus))
			got := make([]string, len(corpus))
			want := make([]string, len(corpus))
			for i, input := range corpus {
				var err error
				values[i], err = decimal.Parse(input)
				if err != nil {
					b.Fatalf("Parse(%q): %v", input, err)
				}
				got[i], err = values[i].Text()
				if err != nil {
					b.Fatalf("Text(Parse(%q)): %v", input, err)
				}
				oracle, ok := new(big.Int).SetString(input, 10)
				if !ok {
					b.Fatalf("portfolio input %q is not an integer", input)
				}
				want[i] = oracle.String()
			}
			b.Run("decimal/plain", func(b *testing.B) {
				RequireMatchedAccuracy(b, "F4Format/plain", got, want)
				b.ReportAllocs()
				b.ResetTimer()
				i := 0
				for b.Loop() {
					var err error
					SinkString, err = values[i].Text()
					if err != nil {
						b.Fatal(err)
					}
					if i++; i == len(values) {
						i = 0
					}
				}
			})
			continue
		}
		values := make([]decimal.Decimal, len(corpus))
		got, want := make([]string, len(corpus)), make([]string, len(corpus))
		gotNumeric, wantNumeric := make([]string, len(corpus)), make([]string, len(corpus))
		for i, input := range corpus {
			var err error
			values[i], err = decimal.Parse(input)
			if err != nil {
				b.Fatalf("Parse(%q): %v", input, err)
			}
			got[i], err = F4FormatValue(variant, values[i])
			if err != nil {
				b.Fatalf("F4 %s(%q): %v", variant, input, err)
			}
			switch variant {
			case "fixed2dp":
				want[i] = F4ExpectedFixed2dp(input)
			case "scientific":
				want[i] = F4ExpectedScientific3(input)
			}
			actual, actualOK := new(big.Rat).SetString(got[i])
			expected, expectedOK := new(big.Rat).SetString(want[i])
			if !actualOK || !expectedOK {
				b.Fatalf("F4 %s input %q produced invalid rational text: got %q, want %q", variant, input, got[i], want[i])
			}
			gotNumeric[i], wantNumeric[i] = actual.RatString(), expected.RatString()
		}
		b.Run("decimal/"+variant, func(b *testing.B) {
			RequireMatchedAccuracy(b, "F4Format/"+variant, got, want)
			RequireMatchedAccuracy(b, "F4Format/"+variant+"-numeric", gotNumeric, wantNumeric)
			b.ReportAllocs()
			b.ResetTimer()
			i := 0
			for b.Loop() {
				var err error
				SinkString, err = F4FormatValue(variant, values[i])
				if err != nil {
					b.Fatal(err)
				}
				if i++; i == len(values) {
					i = 0
				}
			}
		})
	}
}

// ------------------------------------------------------------------ F5 MapKey

type f5Slot struct {
	key   decimal.Decimal
	hash  uint64
	cycle uint64
	value int
	state uint8
}

// F5HashTable is a consumer-owned benchmark adapter using decimal.Hasher.
type F5HashTable struct {
	slots  []f5Slot
	seed   maphash.Seed
	hasher decimal.Hasher
	cycle  uint64
	count  int
}

// NewF5HashTable creates a 2048-slot hash table for F5 1024-entry churn.
func NewF5HashTable() *F5HashTable {
	return &F5HashTable{slots: make([]f5Slot, 2048), seed: maphash.MakeSeed(), cycle: 1}
}

// Count returns the number of live entries in t.
func (t *F5HashTable) Count() int { return t.count }

func (t *F5HashTable) digest(key decimal.Decimal) uint64 {
	var h maphash.Hash
	h.SetSeed(t.seed)
	t.hasher.Hash(&h, key)
	return h.Sum64()
}

// NextCycle advances the table epoch when empty.
func (t *F5HashTable) NextCycle() bool {
	if t.count != 0 {
		return false
	}
	t.cycle++
	if t.cycle == 0 {
		clear(t.slots)
		t.cycle = 1
	}
	return true
}

// Put inserts or updates key.
func (t *F5HashTable) Put(key decimal.Decimal, value int) bool {
	return t.PutAt(t.digest(key), key, value)
}

// PutAt inserts or updates key at an explicit hash value.
func (t *F5HashTable) PutAt(hash uint64, key decimal.Decimal, value int) bool {
	mask := uint64(len(t.slots) - 1)
	firstDeleted := -1
	for step := range len(t.slots) {
		index := int((hash + uint64(step)) & mask)
		slot := &t.slots[index]
		if slot.cycle != t.cycle {
			if firstDeleted >= 0 {
				slot = &t.slots[firstDeleted]
			}
			*slot = f5Slot{key: key, hash: hash, cycle: t.cycle, value: value, state: 1}
			t.count++
			return true
		}
		if slot.state == 2 {
			if firstDeleted < 0 {
				firstDeleted = index
			}
			continue
		}
		if slot.hash == hash && t.hasher.Equal(slot.key, key) {
			slot.value = value
			return true
		}
	}
	if firstDeleted >= 0 {
		t.slots[firstDeleted] = f5Slot{key: key, hash: hash, cycle: t.cycle, value: value, state: 1}
		t.count++
		return true
	}
	return false
}

// GetAt looks up key at an explicit hash value.
func (t *F5HashTable) GetAt(hash uint64, key decimal.Decimal) (int, bool) {
	mask := uint64(len(t.slots) - 1)
	for step := range len(t.slots) {
		slot := &t.slots[int((hash+uint64(step))&mask)]
		if slot.cycle != t.cycle {
			return 0, false
		}
		if slot.state == 1 && slot.hash == hash && t.hasher.Equal(slot.key, key) {
			return slot.value, true
		}
	}
	return 0, false
}

// Take removes and returns the value associated with key.
func (t *F5HashTable) Take(key decimal.Decimal) (int, bool) {
	return t.TakeAt(t.digest(key), key)
}

// TakeAt removes and returns the value associated with key at an explicit hash value.
func (t *F5HashTable) TakeAt(hash uint64, key decimal.Decimal) (int, bool) {
	mask := uint64(len(t.slots) - 1)
	for step := range len(t.slots) {
		slot := &t.slots[int((hash+uint64(step))&mask)]
		if slot.cycle != t.cycle {
			return 0, false
		}
		if slot.state == 1 && slot.hash == hash && t.hasher.Equal(slot.key, key) {
			value := slot.value
			slot.key = decimal.Decimal{}
			slot.state = 2
			t.count--
			return value, true
		}
	}
	return 0, false
}

// DeleteAt removes key at an explicit hash value.
func (t *F5HashTable) DeleteAt(hash uint64, key decimal.Decimal) bool {
	_, ok := t.TakeAt(hash, key)
	return ok
}

// BenchDecimalF5MapKey measures string1024 and hasher1024 numeric-key churn.
func BenchDecimalF5MapKey(b *testing.B) {
	pairs := PortfolioF5Inputs
	values := make([]decimal.Decimal, len(pairs))
	cohorts := make([]decimal.Decimal, len(pairs))
	wantKeys := make([]string, 0, 2*len(pairs))
	gotKeys := make([]string, 0, 2*len(pairs))
	for i, pair := range pairs {
		var err error
		values[i], err = decimal.Parse(pair.Base)
		if err != nil {
			b.Fatal(err)
		}
		cohorts[i], err = decimal.Parse(pair.Cohort)
		if err != nil {
			b.Fatal(err)
		}
		left, ok := new(big.Rat).SetString(pair.Base)
		if !ok {
			b.Fatalf("invalid F5 corpus input %q", pair.Base)
		}
		right, ok := new(big.Rat).SetString(pair.Cohort)
		if !ok || left.Cmp(right) != 0 || !values[i].Equal(cohorts[i]) || values[i].Compare(cohorts[i]) != 0 {
			b.Fatalf("F5 cohort mismatch: %q / %q", pair.Base, pair.Cohort)
		}
		want := F5ExpectedKey(pair.Base)
		for _, value := range [...]decimal.Decimal{values[i], cohorts[i]} {
			key, err := value.Reduce().Text()
			if err != nil {
				b.Fatal(err)
			}
			gotKeys = append(gotKeys, key)
			wantKeys = append(wantKeys, want)
		}
	}

	b.Run("decimal/string1024", func(b *testing.B) {
		RequireMatchedAccuracy(b, "F5MapKey/string1024", gotKeys, wantKeys)
		m := make(map[string]int, len(pairs))
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			for i, value := range values {
				key, err := value.Reduce().Text()
				if err != nil {
					b.Fatal(err)
				}
				m[key] = i
			}
			for i, value := range cohorts {
				key, err := value.Reduce().Text()
				if err != nil {
					b.Fatal(err)
				}
				if got, ok := m[key]; !ok || got != i {
					b.Fatalf("F5 string key %d mismatch: got %d, present %v", i, got, ok)
				}
				delete(m, key)
			}
			if len(m) != 0 {
				b.Fatalf("F5 string map retained %d entries", len(m))
			}
		}
	})

	b.Run("decimal/hasher1024", func(b *testing.B) {
		table := NewF5HashTable()
		got := make([]string, len(pairs))
		want := make([]string, len(pairs))
		for i, value := range values {
			if !table.Put(value, i) {
				b.Fatal("F5 table full during accuracy setup")
			}
		}
		for i, value := range cohorts {
			result, ok := table.Take(value)
			if !ok {
				b.Fatalf("F5 Hasher cohort %d not found during accuracy setup", i)
			}
			got[i], want[i] = strconv.Itoa(result), strconv.Itoa(i)
		}
		if table.Count() != 0 {
			b.Fatalf("F5 table retained %d entries after accuracy setup", table.Count())
		}
		RequireMatchedAccuracy(b, "F5MapKey/hasher1024", got, want)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			if !table.NextCycle() {
				b.Fatal("F5 table not empty before churn")
			}
			for i, value := range values {
				if !table.Put(value, i) {
					b.Fatal("F5 table full during churn")
				}
			}
			for i, value := range cohorts {
				result, ok := table.Take(value)
				if !ok || result != i {
					b.Fatalf("F5 Hasher key %d mismatch: got %d, present %v", i, result, ok)
				}
			}
			if table.Count() != 0 {
				b.Fatalf("F5 table retained %d entries", table.Count())
			}
		}
	})

	b.Run("decimal/key1024", func(b *testing.B) {
		m := make(map[decimal.Key]int, len(pairs))
		got := make([]string, len(pairs))
		want := make([]string, len(pairs))
		for i, value := range values {
			m[value.Key()] = i
		}
		for i, value := range cohorts {
			result, ok := m[value.Key()]
			if !ok {
				b.Fatalf("F5 Key cohort %d not found during accuracy setup", i)
			}
			got[i], want[i] = strconv.Itoa(result), strconv.Itoa(i)
			delete(m, value.Key())
		}
		if len(m) != 0 {
			b.Fatalf("F5 Key map retained %d entries after accuracy setup", len(m))
		}
		RequireMatchedAccuracy(b, "F5MapKey/key1024", got, want)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			for i, value := range values {
				m[value.Key()] = i
			}
			for i, value := range cohorts {
				k := value.Key()
				if result, ok := m[k]; !ok || result != i {
					b.Fatalf("F5 Key %d mismatch: got %d, present %v", i, result, ok)
				}
				delete(m, k)
			}
			if len(m) != 0 {
				b.Fatalf("F5 Key map retained %d entries", len(m))
			}
		}
	})
}

// ------------------------------------------------------------------ F6 TightArith

// BenchDecimalF6TightArith measures public 19-digit add, mul, mulsmall, div2dp, divby4, cmp19.
func BenchDecimalF6TightArith(b *testing.B) {
	inputs := PortfolioF6Inputs
	for _, variant := range PortfolioFamilyVariants["F6TightArith"] {
		pair := inputs[variant]
		if variant == "cmp19" {
			left, lerr := decimal.Parse(pair[0])
			right, rerr := decimal.Parse(pair[1])
			li, lok := new(big.Int).SetString(pair[0], 10)
			ri, rok := new(big.Int).SetString(pair[1], 10)
			if lerr != nil || rerr != nil || !lok || !rok {
				b.Fatalf("invalid F6 cmp19 inputs: %q, %q", pair[0], pair[1])
			}
			got := []string{strconv.Itoa(left.Compare(right)), strconv.Itoa(right.Compare(left)), strconv.Itoa(left.Compare(left))}
			want := []string{strconv.Itoa(li.Cmp(ri)), strconv.Itoa(ri.Cmp(li)), "0"}
			b.Run("decimal/"+variant, func(b *testing.B) {
				RequireMatchedAccuracy(b, "F6TightArith/"+variant, got, want)
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					SinkInt = left.Compare(right)
				}
			})
			continue
		}
		if variant == "add19" || variant == "mul19" || variant == "mulsmall" {
			left, err := decimal.Parse(pair[0])
			if err != nil {
				b.Fatal(err)
			}
			right, err := decimal.Parse(pair[1])
			if err != nil {
				b.Fatal(err)
			}
			li, lok := new(big.Int).SetString(pair[0], 10)
			ri, rok := new(big.Int).SetString(pair[1], 10)
			if !lok || !rok {
				b.Fatalf("invalid F6 integer inputs: %q, %q", pair[0], pair[1])
			}
			var result decimal.Decimal
			var expected *big.Int
			if variant == "add19" {
				result, err = left.Add(right)
				expected = new(big.Int).Add(li, ri)
			} else {
				result, err = left.Mul(right)
				expected = new(big.Int).Mul(li, ri)
			}
			if err != nil {
				b.Fatalf("F6 %s accuracy operation: %v", variant, err)
			}
			actual, err := result.Text()
			if err != nil {
				b.Fatalf("F6 %s accuracy Text: %v", variant, err)
			}
			b.Run("decimal/"+variant, func(b *testing.B) {
				RequireMatchedAccuracy(b, "F6TightArith/"+variant, []string{actual}, []string{expected.String()})
				b.ReportAllocs()
				b.ResetTimer()
				for b.Loop() {
					if variant == "add19" {
						SinkDecimal, err = left.Add(right)
					} else {
						SinkDecimal, err = left.Mul(right)
					}
					if err != nil {
						b.Fatal(err)
					}
				}
			})
			continue
		}
		left, err := decimal.Parse(pair[0])
		if err != nil {
			b.Fatal(err)
		}
		right, err := decimal.Parse(pair[1])
		if err != nil {
			b.Fatal(err)
		}
		q, ok := new(big.Rat).SetString(pair[0] + "/" + pair[1])
		if !ok {
			b.Fatalf("invalid F6 division inputs: %q, %q", pair[0], pair[1])
		}
		exactCtx := decimal.ExactContext()
		var actual, expected string
		if variant == "div2dp" {
			result, _, err := exactCtx.DivToExponent(left, right, -2)
			if err != nil {
				b.Fatalf("F6 div2dp accuracy operation: %v", err)
			}
			actual, expected = result.String(), RoundRatTiesToEven(q, 2)
		} else {
			result, err := left.Div(right)
			if err != nil {
				b.Fatalf("F6 divby4 accuracy operation: %v", err)
			}
			places := 0
			for !new(big.Rat).Mul(q, new(big.Rat).SetInt(Pow10(places))).IsInt() {
				places++
			}
			actual, expected = result.String(), q.FloatString(places)
		}
		b.Run("decimal/"+variant, func(b *testing.B) {
			RequireMatchedAccuracy(b, "F6TightArith/"+variant, []string{actual}, []string{expected})
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				if variant == "div2dp" {
					SinkDecimal, _, err = exactCtx.DivToExponent(left, right, -2)
				} else {
					SinkDecimal, err = left.Div(right)
				}
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// ------------------------------------------------------------------ F7 JSON

// BenchDecimalF7JSON measures family F7 JSON (plain and quoted variants).
func BenchDecimalF7JSON(b *testing.B) {
	inputs := F7JSONValues()
	for _, variant := range PortfolioFamilyVariants["F7JSON"] {
		corpus := make([][]byte, len(inputs[variant]))
		got, want := make([]string, len(corpus)), make([]string, len(corpus))
		for i, token := range inputs[variant] {
			corpus[i] = []byte(token)
			want[i] = strings.Trim(token, `"`)
			var d decimal.Decimal
			if err := d.UnmarshalJSON(corpus[i]); err != nil {
				b.Fatalf("F7 %s accuracy UnmarshalJSON(%s): %v", variant, token, err)
			}
			blob, err := d.MarshalJSON()
			if err != nil {
				b.Fatalf("F7 %s accuracy MarshalJSON: %v", variant, err)
			}
			got[i] = string(blob)
		}
		b.Run("decimal/"+variant, func(b *testing.B) {
			RequireMatchedAccuracy(b, "F7JSON/"+variant, got, want)
			b.ReportAllocs()
			b.ResetTimer()
			i := 0
			for b.Loop() {
				var d decimal.Decimal
				if err := d.UnmarshalJSON(corpus[i]); err != nil {
					b.Fatal(err)
				}
				blob, err := d.MarshalJSON()
				if err != nil {
					b.Fatal(err)
				}
				SinkInt = len(blob)
				if i++; i == len(corpus) {
					i = 0
				}
			}
		})
	}
}

// ------------------------------------------------------------------ F8 Database

// BenchDecimalF8Database times family F8 through the in-tree fake driver.
func BenchDecimalF8Database(b *testing.B) {
	db := OpenF8(b)
	defer db.Close()
	values, _, valid := F8Corpus()
	sqlValues := make([]decimal.SQLDecimal, len(values))
	fixed64Values := make([]fixed.Dec64, len(values))
	fixed128Values := make([]fixed.Dec128, len(values))
	for i, v := range values {
		sqlValues[i] = decimal.SQLDecimal{Decimal: v}
		f64, ok := decimal.ToFixed64(v)
		if !ok {
			b.Fatalf("F8 value %d (%v) does not fit fixed.Dec64", i, v)
		}
		fixed64Values[i] = f64
		fixed128Values[i] = f64.To128()
	}
	for _, variant := range PortfolioFamilyVariants["F8Database"] {
		got, want := F8Accuracy(b, db, variant)
		b.Run("decimal/"+variant, func(b *testing.B) {
			RequireMatchedAccuracy(b, "F8Database/"+variant, got, want)
			b.ReportAllocs()
			b.ResetTimer()
			i := 0
			for b.Loop() {
				var err error
				switch variant {
				case "valuer-scan":
					var out decimal.Decimal
					err = db.QueryRow("echo", values[i]).Scan(&out)
				case "sqldecimal-compose":
					var out decimal.Decimal
					err = db.QueryRow("echo", &sqlValues[i]).Scan(&out)
				case "null-roundtrip":
					var out decimal.NullDecimal
					err = db.QueryRow("echo", decimal.NullDecimal{Decimal: values[i], Valid: valid[i]}).Scan(&out)
				case "fixed64-valuer-scan":
					var out fixed.Dec64
					err = db.QueryRow("echo", fixed64Values[i]).Scan(&out)
				case "fixed64-null-roundtrip":
					var out fixed.NullDec64
					err = db.QueryRow("echo", fixed.NullDec64{Dec64: fixed64Values[i], Valid: valid[i]}).Scan(&out)
				case "fixed128-valuer-scan":
					var out fixed.Dec128
					err = db.QueryRow("echo", fixed128Values[i]).Scan(&out)
				case "fixed128-null-roundtrip":
					var out fixed.NullDec128
					err = db.QueryRow("echo", fixed.NullDec128{Dec128: fixed128Values[i], Valid: valid[i]}).Scan(&out)
				}
				if err != nil {
					b.Fatal(err)
				}
				if i++; i == len(values) {
					i = 0
				}
			}
		})
	}
}
