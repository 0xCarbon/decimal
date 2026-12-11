// SPDX-License-Identifier: Apache-2.0

package benchmarks

import (
	"hash/maphash"
	"testing"

	decimal "github.com/0xCarbon/decimal"
	"github.com/0xCarbon/decimal/benchmarks/workloads"
)

func TestF5HasherTableTake(t *testing.T) {
	table := workloads.NewF5HashTable()
	base := [...]decimal.Decimal{
		decimal.MustParse("1.20"),
		decimal.MustParse("2.30"),
		decimal.MustParse("3.40"),
	}
	cohort := [...]decimal.Decimal{
		decimal.MustParse("1.200"),
		decimal.MustParse("2.300"),
		decimal.MustParse("3.400"),
	}
	const collision = uint64(7)
	for i, key := range base {
		if !table.PutAt(collision, key, i) {
			t.Fatal("failed to fill collision chain")
		}
	}
	if got, ok := table.TakeAt(collision, cohort[1]); !ok || got != 1 || table.Count() != 2 {
		t.Fatalf("take in collision chain: got %d, present %v, count %d", got, ok, table.Count())
	}
	if got, ok := table.GetAt(collision, cohort[1]); ok {
		t.Fatalf("taken key remains present with value %d", got)
	}
	if got, ok := table.TakeAt(collision, cohort[2]); !ok || got != 2 {
		t.Fatalf("take beyond tombstone: got %d, present %v", got, ok)
	}
	if got, ok := table.TakeAt(collision, cohort[1]); ok {
		t.Fatalf("repeated take found value %d", got)
	}
	if got, ok := table.TakeAt(collision, decimal.MustParse("9.90")); ok {
		t.Fatalf("missing key returned %d", got)
	}
	if got, ok := table.TakeAt(collision, cohort[0]); !ok || got != 0 || table.Count() != 0 {
		t.Fatalf("final take: got %d, present %v, count %d", got, ok, table.Count())
	}
	if !table.NextCycle() {
		t.Fatal("nonempty table at next cycle")
	}
	if !table.Put(base[0], 42) {
		t.Fatal("failed to insert normally hashed key")
	}
	if got, ok := table.Take(cohort[0]); !ok || got != 42 || table.Count() != 0 {
		t.Fatalf("normal hashed take: got %d, present %v, count %d", got, ok, table.Count())
	}
}

func TestF5HasherTableCollisionsAndCycles(t *testing.T) {
	table := workloads.NewF5HashTable()
	values := [...]decimal.Decimal{decimal.MustParse("1.20"), decimal.MustParse("2.30"), decimal.MustParse("3.40")}
	cohorts := [...]decimal.Decimal{decimal.MustParse("1.200"), decimal.MustParse("2.300"), decimal.MustParse("3.400")}
	const forcedHash = uint64(7)
	for cycle := range 200 {
		if cycle > 0 && !table.NextCycle() {
			t.Fatal("table not empty at cycle boundary")
		}
		for i, value := range values {
			if !table.PutAt(forcedHash, value, i) {
				t.Fatal("table refused colliding insertion")
			}
		}
		if !table.PutAt(forcedHash, cohorts[1], 99) || table.Count() != 3 {
			t.Fatal("equal cohort did not update its existing slot")
		}
		for i, value := range cohorts {
			got, ok := table.GetAt(forcedHash, value)
			want := i
			if i == 1 {
				want = 99
			}
			if !ok || got != want {
				t.Fatalf("collision lookup %d: got %d, present %v", i, got, ok)
			}
		}
		if !table.DeleteAt(forcedHash, cohorts[0]) || !table.PutAt(forcedHash, values[0], 0) || table.Count() != 3 {
			t.Fatal("deleted collision slot was not reusable")
		}
		for _, value := range cohorts {
			if !table.DeleteAt(forcedHash, value) {
				t.Fatal("collision deletion lost an equal cohort")
			}
		}
		if table.Count() != 0 {
			t.Fatal("table retained entries after a full collision cycle")
		}
	}
}

var (
	sinkF5Bool    bool
	sinkF5Int     int
	sinkF5Decimal decimal.Decimal
	sinkF5Hash    uint64
)

// BenchmarkF5Methods isolates the public F5 methods around small and slow
// coefficients. These directed variants supplement the two matched 1024-key
// churn recipes; they are reported as their own rows.
func BenchmarkF5Methods(b *testing.B) {
	small := decimal.MustParse("123.4500")
	smallEqual := decimal.MustParse("123.45")
	smallOther := decimal.MustParse("123.46")
	large := decimal.MustParse("1234567890123456789012345678901234567890.00")
	largeEqual := decimal.MustParse("1234567890123456789012345678901234567890")
	largeOther := decimal.MustParse("1234567890123456789012345678901234567890.01")
	if !small.Equal(smallEqual) || small.Equal(smallOther) || small.Compare(smallOther) >= 0 ||
		!large.Equal(largeEqual) || large.Equal(largeOther) || large.Compare(largeOther) >= 0 {
		b.Fatal("F5 directed method inputs do not satisfy their checked relations")
	}
	if got := small.Reduce().String(); got != "123.45" {
		b.Fatalf("Reduce(123.4500) = %s", got)
	}
	if got := large.Reduce(); got.String() != "1.23456789012345678901234567890123456789E+39" || got.CoefficientDigits() != 39 {
		b.Fatalf("Reduce of the large operand = %s", got)
	}
	seed := maphash.MakeSeed()
	hasher := decimal.Hasher{}
	var h1, h2 maphash.Hash
	h1.SetSeed(seed)
	h2.SetSeed(seed)
	hasher.Hash(&h1, large)
	hasher.Hash(&h2, largeEqual)
	if h1.Sum64() != h2.Sum64() {
		b.Fatal("F5 equal large cohorts disagree under the same hash seed")
	}
	h1.Reset()
	h2.Reset()
	hasher.Hash(&h1, small)
	hasher.Hash(&h2, smallEqual)
	if h1.Sum64() != h2.Sum64() {
		b.Fatal("F5 equal small cohorts disagree under the same hash seed")
	}
	run := func(name string, operation func()) {
		b.Run("decimal/"+name, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				operation()
			}
		})
	}
	run("equal-small-cohort", func() { sinkF5Bool = small.Equal(smallEqual) })
	run("equal-large-cohort", func() { sinkF5Bool = large.Equal(largeEqual) })
	run("equal-small-unequal", func() { sinkF5Bool = small.Equal(smallOther) })
	run("compare-small-unequal", func() { sinkF5Int = small.Compare(smallOther) })
	run("compare-large-unequal", func() { sinkF5Int = large.Compare(largeOther) })
	run("reduce-small", func() { sinkF5Decimal = small.Reduce() })
	run("reduce-large", func() { sinkF5Decimal = large.Reduce() })
	var h maphash.Hash
	h.SetSeed(seed)
	run("hash-small", func() {
		h.Reset()
		hasher.Hash(&h, small)
		sinkF5Hash = h.Sum64()
	})
	run("hash-large", func() {
		h.Reset()
		hasher.Hash(&h, large)
		sinkF5Hash = h.Sum64()
	})
}
