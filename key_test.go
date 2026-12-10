// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/rand"
	"strings"
	"testing"
)

func TestDecimalKeyCohortsAndEquality(t *testing.T) {
	t.Parallel()
	cohorts := [][]string{
		{"0", "-0", "0.0", "0.00000", "0E+100", "0E-100", "0E+2147483647", "0E-2147483648"},
		{"1", "1.0", "1.000", "1E0", "10E-1", "100000000000000000000E-20", "1" + strings.Repeat("0", 50) + "E-50"},
		{"-1", "-1.0", "-1.000", "-10E-1", "-1" + strings.Repeat("0", 45) + "E-45"},
		{"123.45", "123.4500", "12345E-2", "123450000000000000000000000000000000000000E-39"},
		{"-0.000125", "-0.000125000", "-125E-6", "-125000000000000000000000000000000000000000E-45"},
		{"100000E+2147483647", "1000000E+2147483646", "10000000E+2147483645"},
		{"340282366920938463463374607431768211455", "340282366920938463463374607431768211455.000"},
		{"340282366920938463463374607431768211456", "340282366920938463463374607431768211456.0000"},
		{
			"123456789012345678901234567890123456789012345678901",
			"123456789012345678901234567890123456789012345678901.000000000000000000000",
			"123456789012345678901234567890123456789012345678901000000000000000000000E-21",
		},
		{
			"-999999999999999999999999999999999999999999999999999999999999",
			"-999999999999999999999999999999999999999999999999999999999999.00000",
		},
	}

	// Verify zero Key{} identity.
	if got := Zero().Key(); got != (Key{}) {
		t.Fatalf("Zero().Key() = %+v, want zero Key{}", got)
	}

	reps := make([]Decimal, len(cohorts))
	keys := make([]Key, len(cohorts))
	for i, group := range cohorts {
		reps[i] = MustParse(group[0])
		keys[i] = reps[i].Key()
		for _, lit := range group {
			d := MustParse(lit)
			if d.Key() != keys[i] {
				t.Errorf("cohort %d: Key(%q) = %+v, want %+v", i, lit, d.Key(), keys[i])
			}
			// Also test forced slow representation for values in inline range.
			if d.slow == nil && !d.isZero() {
				slow := forceSlowBandForTest(t, d)
				if slow.Key() != keys[i] {
					t.Errorf("cohort %d: forced-slow Key(%q) = %+v, want %+v", i, lit, slow.Key(), keys[i])
				}
			}
		}
	}

	// Verify distinct cohorts produce distinct keys and map[Key]int works natively.
	m := make(map[Key]int, len(cohorts))
	for i, k := range keys {
		if prev, exists := m[k]; exists {
			t.Fatalf("key collision between cohort %d (%s) and %d (%s)", prev, cohorts[prev][0], i, cohorts[i][0])
		}
		m[k] = i
	}
	for i, group := range cohorts {
		for _, lit := range group {
			got, ok := m[MustParse(lit).Key()]
			if !ok || got != i {
				t.Fatalf("map lookup %q: got (%d, %v), want (%d, true)", lit, got, ok, i)
			}
		}
	}
}

func TestDecimalKeyRandomBijection(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(20261210))
	vals := make([]Decimal, 0, 200)
	for range 100 {
		digits := 1 + rng.Intn(55)
		var b strings.Builder
		if rng.Intn(2) == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(byte('1' + rng.Intn(9)))
		for range digits - 1 {
			b.WriteByte(byte('0' + rng.Intn(10)))
		}
		exp := int32(rng.Intn(41) - 20)
		if rng.Intn(10) == 0 {
			exp = math.MaxInt32 - int32(rng.Intn(5))
		}
		d := decimalFromParts(t, b.String(), int(exp), false)
		vals = append(vals, d)
		// Add a shifted cohort partner.
		shift := rng.Intn(12)
		if int64(exp)-int64(shift) >= math.MinInt32 {
			d2 := decimalFromParts(t, b.String()+strings.Repeat("0", shift), int(exp)-shift, false)
			vals = append(vals, d2)
		}
	}
	for i := range vals {
		ki := vals[i].Key()
		for j := i; j < len(vals); j++ {
			eq := vals[i].Equal(vals[j])
			keq := ki == vals[j].Key()
			if eq != keq {
				t.Fatalf("bijection violated for %s and %s: Equal=%v, Key==%v", vals[i], vals[j], eq, keq)
			}
		}
	}
}

func TestDecimalKeyInlineZeroAllocs(t *testing.T) {
	samples := []Decimal{
		Zero(),
		MustParse("0.000"),
		MustParse("123.45"),
		MustParse("123.4500"),
		MustParse("-9876543210987654321"),
		MustParse("123456789012345678901234567890.0000"),
		MustParse("-340282366920938463463374607431768211455"),
	}
	m := make(map[Key]int, len(samples))
	for i, d := range samples {
		m[d.Key()] = i
	}
	var sink Key
	var found int
	allocs := testing.AllocsPerRun(100, func() {
		for _, d := range samples {
			k := d.Key()
			sink = k
			found += m[k]
		}
	})
	_ = sink
	_ = found
	if allocs != 0 {
		t.Fatalf("inline Key() + map[Key]int lookup allocated %.1f allocs/op, want 0", allocs)
	}
}

func BenchmarkDecimalKeyMap1024(b *testing.B) {
	rng := rand.New(rand.NewSource(20261210))
	const n = 1024
	values := make([]Decimal, n)
	cohorts := make([]Decimal, n)
	for i := range n {
		base := New(int64(1000+i*97+rng.Intn(50)), -2)
		values[i] = base
		cohorts[i], _, _ = base.Quantize(-4, Exact)
	}
	b.Run("churn", func(b *testing.B) {
		m := make(map[Key]int, n)
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			for i, v := range values {
				m[v.Key()] = i
			}
			for i, v := range cohorts {
				k := v.Key()
				if got, ok := m[k]; !ok || got != i {
					b.Fatalf("key %d mismatch: (%d, %v)", i, got, ok)
				}
				delete(m, k)
			}
		}
	})
	b.Run("lookup1024", func(b *testing.B) {
		m := make(map[Key]int, n)
		for i, v := range values {
			m[v.Key()] = i
		}
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			for i, v := range cohorts {
				if got, ok := m[v.Key()]; !ok || got != i {
					b.Fatalf("key %d mismatch: (%d, %v)", i, got, ok)
				}
			}
		}
	})
	b.Run("key-inline", func(b *testing.B) {
		d := MustParse("123.4500")
		var sink Key
		b.ReportAllocs()
		b.ResetTimer()
		for b.Loop() {
			sink = d.Key()
		}
		_ = sink
	})
}
