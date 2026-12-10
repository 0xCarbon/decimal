// SPDX-License-Identifier: Apache-2.0

// Family F8 tests and SQLCompose benchmark (shared fake driver lives in
// benchmarks/workloads).

package benchmarks

import (
	"fmt"
	"math/big"
	"strings"
	"testing"

	decimal "github.com/0xCarbon/decimal"
	"github.com/0xCarbon/decimal/benchmarks/workloads"
)

// TestF8FakeDriverRoundTrip pins that the fake driver family is
// deterministic: every F8 variant round-trips the committed-seed corpus
// through the stdlib-only fake driver, twice with identical outputs,
// against the independent canonical-form oracle.
func TestF8FakeDriverRoundTrip(t *testing.T) {
	db := workloads.OpenF8(t)
	defer db.Close()
	for _, variant := range portfolioFamilyVariants["F8Database"] {
		got, want := workloads.F8Accuracy(t, db, variant)
		if err := matchedAccuracyError("F8Database/"+variant, got, want); err != nil {
			t.Fatal(err)
		}
		again, _ := workloads.F8Accuracy(t, db, variant)
		if strings.Join(again, "\n") != strings.Join(got, "\n") {
			t.Fatalf("F8 %s is not deterministic", variant)
		}
	}
}

// BenchmarkSQLCompose isolates the public Compose operation from database/sql
// bookkeeping. It supplements the F8 round trips; each coefficient
// and cohort is checked against math/big before timing, including the general
// path beyond 16 bytes.
func BenchmarkSQLCompose(b *testing.B) {
	for _, width := range []int{0, 4, 8, 16, 17, 32} {
		b.Run(fmt.Sprintf("bytes%d", width), func(b *testing.B) {
			rng := newPortfolioRNG()
			coefficients := make([][]byte, 256)
			var out decimal.Decimal
			for i := range coefficients {
				coefficient := make([]byte, width)
				for j := range coefficient {
					coefficient[j] = byte(rng.Intn(256))
				}
				coefficients[i] = coefficient
				negative := i%2 != 0
				if err := out.Compose(0, negative, coefficient, -2); err != nil {
					b.Fatal(err)
				}
				want := new(big.Int).SetBytes(coefficient)
				if err := sameCohort(out, negative && want.Sign() != 0, want, -2); err != nil {
					b.Fatalf("input %d: %v (timing void)", i, err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			i := 0
			for b.Loop() {
				if err := out.Compose(0, i%2 != 0, coefficients[i], -2); err != nil {
					b.Fatal(err)
				}
				i = (i + 1) % len(coefficients)
			}
		})
	}
}
