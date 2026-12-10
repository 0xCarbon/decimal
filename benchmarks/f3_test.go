// SPDX-License-Identifier: Apache-2.0

package benchmarks

import (
	"math/big"
	"reflect"
	"strconv"
	"testing"

	decimal "github.com/0xCarbon/decimal"
	"github.com/0xCarbon/decimal/benchmarks/workloads"
)

func f3Rat(tb testing.TB, text string) *big.Rat { return workloads.F3Rat(tb, text) }

func TestF3MoneyLoopCorpus(t *testing.T) {
	prices, quantities := workloads.F3MoneyLoopInputs()
	againPrices, againQuantities := workloads.F3MoneyLoopInputs()
	if len(prices) != 256 || len(quantities) != 256 || !reflect.DeepEqual(prices, againPrices) || !reflect.DeepEqual(quantities, againQuantities) {
		t.Fatal("F3 corpus length or seeded determinism changed")
	}
	for i, pair := range [][2]string{{"0.005", "1"}, {"0.015", "1"}, {"0.0050", "1"}, {"0.0051", "1"}, {"0.004", "1"}, {"0.006", "1"}} {
		if prices[i] != pair[0] || quantities[i] != pair[1] {
			t.Fatalf("F3 directed pair %d is %q/%q, want %q/%q", i, prices[i], quantities[i], pair[0], pair[1])
		}
	}
	for i, quantity := range quantities {
		n, err := strconv.Atoi(quantity)
		if err != nil || n < 1 || n > 50 {
			t.Fatalf("F3 quantity %d is %q, want integer 1..50", i, quantity)
		}
	}
	_, _, totals := workloads.F3MoneyLoopAccuracy(t, prices, quantities)
	if totals.Subtotal == "0.00" || totals.Fee == "0.00" || totals.Net == "0.00" {
		t.Fatalf("F3 corpus has vacuous totals: %+v", totals)
	}
}

func TestF3MoneyLoopFeeTies(t *testing.T) {
	for _, tc := range []struct {
		name, price, subtotal, feeRaw, fee, net string
	}{
		{"positive", "50.00", "50.00", "0.145000", "0.15", "49.85"},
		{"negative", "-50.00", "-50.00", "-0.145000", "-0.15", "-49.85"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, totals := workloads.F3MoneyLoopAccuracy(t, []string{tc.price}, []string{"1"})
			if totals != (workloads.F3OracleTotals{Subtotal: tc.subtotal, FeeRaw: tc.feeRaw, Fee: tc.fee, Net: tc.net}) {
				t.Fatalf("fee tie stages: %+v", totals)
			}
		})
	}
}

func TestF3MoneyLoopDirectedLineCuts(t *testing.T) {
	prices, quantities := workloads.F3MoneyLoopInputs()
	lines, rate, _ := workloads.F3MoneyLoopAccuracy(t, prices[:6], quantities[:6])
	wantRounded := []string{"0.01", "0.02", "0.01", "0.01", "0.00", "0.01"}
	wantSubtotal := []string{"0.01", "0.03", "0.04", "0.05", "0.05", "0.06"}
	// Every cut rounds up except 0.004, which rounds down to 0.00.
	wantDirection := []decimal.Conditions{decimal.Increased, decimal.Increased, decimal.Increased, decimal.Increased, decimal.Decreased, decimal.Increased}
	result, err := workloads.F3MoneyLoop(lines, rate, func(i int, product, rounded, subtotal decimal.Decimal, conditions decimal.Conditions) {
		if workloads.F3Text(t, product) != prices[i] || workloads.F3Text(t, rounded) != wantRounded[i] || workloads.F3Text(t, subtotal) != wantSubtotal[i] || conditions != decimal.Rounded|decimal.Inexact|wantDirection[i] {
			t.Errorf("directed line %d: product %s rounded %s subtotal %s conditions %v", i, workloads.F3Text(t, product), workloads.F3Text(t, rounded), workloads.F3Text(t, subtotal), conditions)
		}
	})
	if err != nil || workloads.F3Text(t, result.Net) != "0.06" {
		t.Fatalf("directed chain net %s, %v", workloads.F3Text(t, result.Net), err)
	}
	for _, tc := range []struct {
		price, rounded string
		conditions     decimal.Conditions
	}{
		{"-0.005", "-0.01", decimal.Rounded | decimal.Inexact | decimal.Decreased},
		{"1.2300", "1.23", decimal.Rounded},
	} {
		lines, rate, _ := workloads.F3MoneyLoopAccuracy(t, []string{tc.price}, []string{"1"})
		_, err := workloads.F3MoneyLoop(lines, rate, func(_ int, _, rounded, _ decimal.Decimal, conditions decimal.Conditions) {
			if workloads.F3Text(t, rounded) != tc.rounded || conditions != tc.conditions {
				t.Errorf("line %s: rounded %s conditions %v; want %s/%v", tc.price, workloads.F3Text(t, rounded), conditions, tc.rounded, tc.conditions)
			}
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestF3MoneyLoopExecutesChain checks that the public benchmark entry runs
// the whole chain: its published net equals the same-run oracle.
func TestF3MoneyLoopExecutesChain(t *testing.T) {
	prices, quantities := workloads.F3MoneyLoopInputs()
	_, _, totals := workloads.F3MoneyLoopAccuracy(t, prices, quantities)
	workloads.SinkDecimal = decimal.Zero()
	testing.Benchmark(BenchmarkF3MoneyLoop)
	text, err := workloads.SinkDecimal.Text(0)
	if err != nil || text != totals.Net {
		t.Fatalf("F3 benchmark net %q, %v; want %q", text, err, totals.Net)
	}
}
