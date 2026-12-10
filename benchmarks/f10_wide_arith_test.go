// SPDX-License-Identifier: Apache-2.0

package benchmarks

import (
	"testing"

	"github.com/0xCarbon/decimal/benchmarks/workloads"
)

// TestF10WideArithOracle checks every F10 wide-arithmetic row against its
// independent math/big oracle.
func TestF10WideArithOracle(t *testing.T) {
	t.Parallel()
	rows := workloads.DecimalF10Rows()
	want := workloads.PortfolioFamilyVariants["F10WideArith"]
	if len(rows) != len(want) {
		t.Fatalf("F10 row count = %d, want %d", len(rows), len(want))
	}
	for i, row := range rows {
		if row.Variant != want[i] {
			t.Errorf("row %d variant = %q, want %q", i, row.Variant, want[i])
		}
		t.Run(row.Variant, func(t *testing.T) {
			t.Parallel()
			if err := row.Check(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// BenchmarkF10WideArith measures wide division, QuoRem, zero-gap context add,
// >128-limb MulWithContext, large FromBigInt/BigInt, and Decimal128 FromRat/Rat.
func BenchmarkF10WideArith(b *testing.B) {
	workloads.BenchDecimalF10WideArith(b)
}
