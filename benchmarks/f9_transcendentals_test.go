// SPDX-License-Identifier: Apache-2.0

package benchmarks

import (
	"strconv"
	"testing"

	"github.com/0xCarbon/decimal/benchmarks/workloads"
)

// TestF9TranscendentalsOracle verifies all 19 algebraic/transcendental ops
// against the independent 1400-bit math/big.Float oracle across p=16, 34, 100
// (and p=300 when not running under -short).
func TestF9TranscendentalsOracle(t *testing.T) {
	t.Parallel()
	precs := workloads.F9Precisions
	if testing.Short() {
		precs = []uint32{16, 34}
	}
	for _, op := range workloads.F9Ops {
		for _, prec := range precs {
			name := op + "-p" + strconv.FormatUint(uint64(prec), 10)
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				if err := workloads.VerifyDecimalF9Row(op, prec); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// BenchmarkF9Transcendentals measures all 19 algebraic/transcendental operations
// at Decimal64 (p=16), Decimal128 (p=34), p=100, and p=300.
func BenchmarkF9Transcendentals(b *testing.B) {
	workloads.BenchDecimalF9Transcendentals(b)
}
