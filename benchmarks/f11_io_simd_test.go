// SPDX-License-Identifier: Apache-2.0

package benchmarks

import (
	"testing"

	"github.com/0xCarbon/decimal/benchmarks/workloads"
)

// TestF11IOSIMDOracle checks every F11 I/O & SIMD row against its independent oracle.
func TestF11IOSIMDOracle(t *testing.T) {
	t.Parallel()
	rows := workloads.DecimalF11Rows()
	want := workloads.PortfolioFamilyVariants["F11IOSIMD"]
	if len(rows) != len(want) {
		t.Fatalf("F11 row count = %d, want %d", len(rows), len(want))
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

// BenchmarkF11IOSIMD measures 20-38d inline Parse/UnmarshalJSON/Scan, financial-scale
// AppendText, slow Fixed/Scientific, Decimal.Format, FromFloat64WithContext, and
// digit-scan sweeps across 6B..64KB for string and []byte.
func BenchmarkF11IOSIMD(b *testing.B) {
	workloads.BenchDecimalF11IOSIMD(b)
}
