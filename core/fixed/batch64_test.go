// SPDX-License-Identifier: Apache-2.0

package fixed_test

import (
	"errors"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/0xCarbon/decimal/core/fixed"
)

func TestBatchDec64Ops(t *testing.T) {
	t.Parallel()

	// Validation errors.
	if err := fixed.AddSliceDec64(make([]fixed.Dec64, 1), make([]fixed.Dec64, 2), make([]fixed.Dec64, 2)); !errors.Is(err, fixed.ErrInvalidOperation) {
		t.Fatalf("AddSliceDec64 short dst = %v, want ErrInvalidOperation", err)
	}
	if err := fixed.AddSliceDec64(make([]fixed.Dec64, 2), make([]fixed.Dec64, 2), make([]fixed.Dec64, 1)); !errors.Is(err, fixed.ErrInvalidOperation) {
		t.Fatalf("AddSliceDec64 len mismatch = %v, want ErrInvalidOperation", err)
	}
	if err := fixed.SubSliceDec64(make([]fixed.Dec64, 1), make([]fixed.Dec64, 2), make([]fixed.Dec64, 2)); !errors.Is(err, fixed.ErrInvalidOperation) {
		t.Fatalf("SubSliceDec64 short dst = %v, want ErrInvalidOperation", err)
	}
	if err := fixed.CmpSliceDec64(make([]int8, 1), make([]fixed.Dec64, 2), make([]fixed.Dec64, 2)); !errors.Is(err, fixed.ErrInvalidOperation) {
		t.Fatalf("CmpSliceDec64 short dst = %v, want ErrInvalidOperation", err)
	}

	lengths := []int{0, 1, 2, 3, 4, 5, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 128, 255, 1000, 1025}
	rng := rand.New(rand.NewPCG(4242, 9999))

	for _, n := range lengths {
		a := make([]fixed.Dec64, n)
		b := make([]fixed.Dec64, n)
		for i := range n {
			a[i] = fixed.FromParts64(rng.Uint64N(1<<60), -2, rng.IntN(2) == 1)
			b[i] = fixed.FromParts64(rng.Uint64N(1<<60), -2, rng.IntN(2) == 1)
		}
		if n >= 3 {
			// Exact cancellation + equality + zero.
			a[0] = fixed.New64(12345, -2)
			b[0] = fixed.New64(-12345, -2)
			a[1] = fixed.New64(-999, -2)
			b[1] = fixed.New64(-999, -2)
			a[2] = fixed.FromParts64(0, -2, false)
			b[2] = fixed.FromParts64(0, -2, false)
		}

		dstAdd := make([]fixed.Dec64, n)
		if err := fixed.AddSliceDec64(dstAdd, a, b); err != nil {
			t.Fatalf("AddSliceDec64 (n=%d) err=%v", n, err)
		}
		for i := range n {
			want, err := a[i].Add(b[i])
			if err != nil || dstAdd[i] != want {
				t.Fatalf("AddSliceDec64[%d] (n=%d) = %+v, want %+v (err=%v)", i, n, dstAdd[i], want, err)
			}
		}

		// In-place aliasing dst == a.
		inPlace := append([]fixed.Dec64(nil), a...)
		if err := fixed.AddSliceDec64(inPlace, inPlace, b); err != nil {
			t.Fatalf("AddSliceDec64 in-place (n=%d) err=%v", n, err)
		}
		for i := range n {
			if inPlace[i] != dstAdd[i] {
				t.Fatalf("AddSliceDec64 in-place[%d] mismatch", i)
			}
		}

		dstSub := make([]fixed.Dec64, n)
		if err := fixed.SubSliceDec64(dstSub, a, b); err != nil {
			t.Fatalf("SubSliceDec64 (n=%d) err=%v", n, err)
		}
		for i := range n {
			want, err := a[i].Sub(b[i])
			if err != nil || dstSub[i] != want {
				t.Fatalf("SubSliceDec64[%d] (n=%d) = %+v, want %+v (err=%v)", i, n, dstSub[i], want, err)
			}
		}

		dstCmp := make([]int8, n)
		if err := fixed.CmpSliceDec64(dstCmp, a, b); err != nil {
			t.Fatalf("CmpSliceDec64 (n=%d) err=%v", n, err)
		}
		for i := range n {
			want := int8(a[i].Compare(b[i]))
			if dstCmp[i] != want {
				t.Fatalf("CmpSliceDec64[%d] (n=%d) = %d, want %d", i, n, dstCmp[i], want)
			}
		}

		// Mixed scale fallback mid-slice + large uint64 magnitudes.
		if n >= 6 {
			pos := n / 2
			a[pos] = fixed.FromParts64(math.MaxUint64-10, -2, false)
			b[pos] = fixed.FromParts64(5, -2, false)
			a[pos+1] = fixed.New64(123, -1)
			b[pos+1] = fixed.New64(456, -3)

			if err := fixed.AddSliceDec64(dstAdd, a, b); err != nil {
				t.Fatalf("AddSliceDec64 mixed (n=%d) err=%v", n, err)
			}
			for i := range n {
				want, err := a[i].Add(b[i])
				if err != nil || dstAdd[i] != want {
					t.Fatalf("AddSliceDec64 mixed[%d] (n=%d) = %+v, want %+v", i, n, dstAdd[i], want)
				}
			}
			if err := fixed.SubSliceDec64(dstSub, a, b); err != nil {
				t.Fatalf("SubSliceDec64 mixed (n=%d) err=%v", n, err)
			}
			for i := range n {
				want, err := a[i].Sub(b[i])
				if err != nil || dstSub[i] != want {
					t.Fatalf("SubSliceDec64 mixed[%d] (n=%d) = %+v, want %+v", i, n, dstSub[i], want)
				}
			}
			if err := fixed.CmpSliceDec64(dstCmp, a, b); err != nil {
				t.Fatalf("CmpSliceDec64 mixed (n=%d) err=%v", n, err)
			}
			for i := range n {
				if want := int8(a[i].Compare(b[i])); dstCmp[i] != want {
					t.Fatalf("CmpSliceDec64 mixed[%d] (n=%d) = %d, want %d", i, n, dstCmp[i], want)
				}
			}

			// Overflow detection.
			b[pos] = fixed.FromParts64(20, -2, false)
			if err := fixed.AddSliceDec64(dstAdd, a, b); !errors.Is(err, fixed.ErrOverflow) {
				t.Fatalf("AddSliceDec64 overflow (n=%d) = %v, want ErrOverflow", n, err)
			}
			b[pos] = fixed.FromParts64(20, -2, true)
			if err := fixed.SubSliceDec64(dstSub, a, b); !errors.Is(err, fixed.ErrOverflow) {
				t.Fatalf("SubSliceDec64 overflow (n=%d) = %v, want ErrOverflow", n, err)
			}
		}
	}
}

func TestBatchDec64ZeroAllocs(t *testing.T) {
	const n = 256
	a := make([]fixed.Dec64, n)
	b := make([]fixed.Dec64, n)
	dst := make([]fixed.Dec64, n)
	cmp := make([]int8, n)
	for i := range n {
		a[i] = fixed.New64(int64(i*17-500), -2)
		b[i] = fixed.New64(int64(i*13-200), -2)
	}
	if allocs := testing.AllocsPerRun(50, func() { _, _ = fixed.SumDec64(a) }); allocs != 0 {
		t.Errorf("SumDec64 allocs=%.1f, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = fixed.AddSliceDec64(dst, a, b) }); allocs != 0 {
		t.Errorf("AddSliceDec64 allocs=%.1f, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = fixed.SubSliceDec64(dst, a, b) }); allocs != 0 {
		t.Errorf("SubSliceDec64 allocs=%.1f, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() { _ = fixed.CmpSliceDec64(cmp, a, b) }); allocs != 0 {
		t.Errorf("CmpSliceDec64 allocs=%.1f, want 0", allocs)
	}
}

func BenchmarkSumDec64_1k(b *testing.B) {
	const n = 1000
	same := make([]fixed.Dec64, n)
	for i := range n {
		v := int64(i*9973 + 123456)
		if i%3 == 0 {
			v = -v
		}
		same[i] = fixed.New64(v, -2)
	}
	b.Run("same-scale", func(b *testing.B) {
		var sink fixed.Dec64
		for b.Loop() {
			s, err := fixed.SumDec64(same)
			if err != nil {
				b.Fatal(err)
			}
			sink = s
		}
		_ = sink
	})
}

func BenchmarkBatchDec64_1k(b *testing.B) {
	const n = 1000
	a := make([]fixed.Dec64, n)
	c := make([]fixed.Dec64, n)
	dst := make([]fixed.Dec64, n)
	cmp := make([]int8, n)
	for i := range n {
		a[i] = fixed.New64(int64(i*9973-500000), -2)
		c[i] = fixed.New64(int64(i*7919-300000), -2)
	}
	b.Run("AddSliceDec64", func(b *testing.B) {
		for b.Loop() {
			if err := fixed.AddSliceDec64(dst, a, c); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("SubSliceDec64", func(b *testing.B) {
		for b.Loop() {
			if err := fixed.SubSliceDec64(dst, a, c); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("CmpSliceDec64", func(b *testing.B) {
		for b.Loop() {
			if err := fixed.CmpSliceDec64(cmp, a, c); err != nil {
				b.Fatal(err)
			}
		}
	})
}
