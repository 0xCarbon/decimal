// SPDX-License-Identifier: Apache-2.0

package benchmarks

import (
	"testing"

	"github.com/0xCarbon/decimal/benchmarks/workloads"
)

// TestF12GCBatchOracle checks every F12 GC & batch row against its independent oracle.
func TestF12GCBatchOracle(t *testing.T) {
	t.Parallel()
	rows := workloads.DecimalF12Rows()
	want := workloads.PortfolioFamilyVariants["F12GCBatch"]
	if len(rows) != len(want) {
		t.Fatalf("F12 row count = %d, want %d", len(rows), len(want))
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

// BenchmarkF12GCBatch measures []Decimal vs pointer-free []fixed.Dec128 /
// []fixed.Dec64 GC mark/scan pause and same-scale / mixed-scale Sum batch
// throughput.
func BenchmarkF12GCBatch(b *testing.B) {
	workloads.BenchDecimalF12GCBatch(b)
}
