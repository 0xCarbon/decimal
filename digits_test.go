// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"fmt"
	"math/rand/v2"
	"runtime"
	"strings"
	"testing"

	"github.com/0xCarbon/decimal/internal/simd"
)

// digitSpanBytewise is the one-byte-at-a-time oracle for digitSpan.
func digitSpanBytewise(s string) int {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return i
		}
	}
	return len(s)
}

// TestDigitPredicate places every byte value at every position of every
// length through two full SWAR words plus a tail, checking both the span and
// the whole-string predicate.
func TestDigitPredicate(t *testing.T) {
	t.Parallel()
	t.Logf("runtime=%s %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	for n := 0; n <= 129; n++ {
		data := []byte(strings.Repeat("9", n))
		if got := digitSpan(string(data)); got != n || !validDigits(string(data)) {
			t.Fatalf("valid length %d: span %d", n, got)
		}
		for pos := range data {
			for b := range 256 {
				data[pos] = byte(b)
				isDigit := byte(b) >= '0' && byte(b) <= '9'
				wantSpan := n
				if !isDigit {
					wantSpan = pos
				}
				if got := digitSpan(string(data)); got != wantSpan {
					t.Fatalf("length=%d position=%d byte=%d span=%d want=%d", n, pos, b, got, wantSpan)
				}
				if got := validDigits(string(data)); got != isDigit {
					t.Fatalf("length=%d position=%d byte=%d valid=%v want=%v", n, pos, b, got, isDigit)
				}
			}
			data[pos] = '9'
		}
	}
}

// TestZeroSpan checks the SWAR zero run against every byte at every
// position through two words plus a tail.
func TestZeroSpan(t *testing.T) {
	t.Parallel()
	for n := 0; n <= 40; n++ {
		data := []byte(strings.Repeat("0", n))
		if got := zeroSpan(string(data)); got != n {
			t.Fatalf("all-zero length %d: span %d", n, got)
		}
		for pos := range data {
			for b := range 256 {
				data[pos] = byte(b)
				want := n
				if byte(b) != '0' {
					want = pos
				}
				if got := zeroSpan(string(data)); got != want {
					t.Fatalf("length=%d position=%d byte=%d span=%d want=%d", n, pos, b, got, want)
				}
			}
			data[pos] = '0'
		}
	}
}

func TestRandomDigits(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(20260922, 1))
	for i := range 10000 {
		n := rng.IntN(4097)
		data := make([]byte, n)
		for j := range data {
			data[j] = byte('0' + rng.IntN(10))
		}
		if i%2 == 0 && n > 0 {
			data[rng.IntN(n)] = byte(rng.IntN(256))
		}
		s := string(data)
		if got, want := digitSpan(s), digitSpanBytewise(s); got != want {
			t.Fatalf("case=%d length=%d got=%v want=%v", i, n, got, want)
		}
	}
}

// TestDigitSpanBytesMatchesScalarTwin checks the dispatched internal/simd digit
// kernel against its SWAR scalar twin and bytewise oracle across seeded []byte
// and string inputs, with one byte planted at a random position in three of
// every four inputs cycling through all 256 byte values.
func TestDigitSpanBytesMatchesScalarTwin(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(20260929, 3))
	vector := 0
	var seen [256]bool
	planted := 0
	for i := range 4000 {
		n := rng.IntN(4097)
		data := make([]byte, n)
		for j := range data {
			data[j] = byte('0' + rng.IntN(10))
		}
		if i%4 != 0 && n > 0 {
			b := byte(planted % 256)
			planted++
			data[rng.IntN(n)] = b
			seen[b] = true
		}
		s := string(data)
		want := digitSpanBytewise(s)
		if gotB, gotS, swar := digitSpan(data), digitSpan(s), swarDigitSpan(data); gotB != want || gotS != want || swar != want {
			t.Fatalf("case=%d length=%d bytes=%d string=%d swar=%d want=%d", i, n, gotB, gotS, swar, want)
		}
		if n >= 16 {
			vector++
		}
	}
	var unseen []int
	for b, ok := range seen {
		if !ok {
			unseen = append(unseen, b)
		}
	}
	if len(unseen) > 0 {
		t.Fatalf("%d byte values never planted: %#x", len(unseen), unseen)
	}
	if vector < 1000 {
		t.Fatalf("only %d inputs reached the 16-byte SIMD threshold", vector)
	}
	t.Logf("vector-eligible inputs: %d (active tier: %s)", vector, simd.ActiveTier())
}

func TestDigitAllocations(t *testing.T) {
	for _, n := range []int{19, 38, 128, 1024, 1000000} {
		s := strings.Repeat("9", n)
		allocs := testing.AllocsPerRun(100, func() { digitSpan(s) })
		if allocs != 0 {
			t.Errorf("length=%d allocations=%v want=0", n, allocs)
		}
	}
}

var spanResult int

// BenchmarkDigitSpan compares the SWAR kernel with the bytewise oracle.
func BenchmarkDigitSpan(b *testing.B) {
	for _, n := range []int{8, 19, 38, 128, 1024, 1000000} {
		for _, valid := range []bool{true, false} {
			s := strings.Repeat("9", n)
			if !valid {
				s = s[:len(s)-1] + ":"
			}
			want := digitSpanBytewise(s)
			raw := []byte(s)
			// bytewise: oracle; swar: string input; bytes: []byte input,
			// which takes the portable SIMD kernel in goexperiment.simd builds.
			for _, kernel := range []string{"bytewise", "swar", "bytes"} {
				span := digitSpan[string]
				switch kernel {
				case "bytewise":
					span = digitSpanBytewise
				case "bytes":
					span = func(string) int { return digitSpan(raw) }
				}
				b.Run(fmt.Sprintf("%s/n%d/valid%v", kernel, n, valid), func(b *testing.B) {
					if span(s) != want {
						b.Fatal("matched-accuracy check failed")
					}
					b.ReportAllocs()
					b.SetBytes(int64(n))
					for b.Loop() {
						spanResult = span(s)
					}
				})
			}
		}
	}
}
