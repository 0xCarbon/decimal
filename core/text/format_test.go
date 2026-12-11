// SPDX-License-Identifier: Apache-2.0

package text

import (
	"errors"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

func plainOracle(w uint64, frac int, neg bool) string {
	s := strconv.FormatUint(w, 10)
	if frac > 0 {
		if len(s) <= frac {
			s = "0." + strings.Repeat("0", frac-len(s)) + s
		} else {
			cut := len(s) - frac
			s = s[:cut] + "." + s[cut:]
		}
	}
	if neg {
		return "-" + s
	}
	return s
}

func TestFormatAndAppendPlain16(t *testing.T) {
	t.Parallel()
	values := []uint64{
		0, 1, 2, 5, 9, 10, 11, 99, 100, 101, 999, 1000, 9999, 10000,
		99999, 100000, 999999, 1000000, 9999999, 10000000,
		12345678, 99999999, 100000000, 100000001, 123456789, 999999999,
		1000000000, 1234567890, 9999999999, 10000000000, 12345678901,
		99999999999, 100000000000, 123456789012, 999999999999,
		1000000000000, 123456789012345, 9999999999999999,
	}
	rng := rand.New(rand.NewSource(42))
	for range 200 {
		values = append(values, uint64(rng.Int63n(1e16)))
	}
	for _, w := range values {
		for frac := 0; frac <= 8; frac++ {
			for _, neg := range []bool{false, true} {
				want := plainOracle(w, frac, neg)

				var b [24]byte
				n := FormatPlain16(&b, w, frac, neg)
				if got := string(b[:n]); got != want {
					t.Fatalf("FormatPlain16(%d, %d, %v) = %q, want %q", w, frac, neg, got, want)
				}

				// Fast direct-to-dst path (spare >= 24).
				buf := append(make([]byte, 0, 64), "pre:"...)
				out := AppendPlain16(buf, w, frac, neg)
				if got := string(out); got != "pre:"+want {
					t.Fatalf("AppendPlain16(direct, %d, %d, %v) = %q, want %q", w, frac, neg, got, "pre:"+want)
				}

				// Exact-capacity path (spare == len(want)).
				exact := make([]byte, 2, 2+len(want))
				exact[0], exact[1] = 'x', '='
				outExact := AppendPlain16(exact, w, frac, neg)
				if got := string(outExact); got != "x="+want {
					t.Fatalf("AppendPlain16(exact, %d, %d, %v) = %q, want %q", w, frac, neg, got, "x="+want)
				}

				// Nil-dst path (triggers growth).
				outNil := AppendPlain16(nil, w, frac, neg)
				if got := string(outNil); got != want {
					t.Fatalf("AppendPlain16(nil, %d, %d, %v) = %q, want %q", w, frac, neg, got, want)
				}

				// Budget accept (exact cap) and refuse (len-1).
				gotB, ok := AppendPlain16Budget([]byte("p"), w, frac, neg, uint64(len(want)))
				if !ok || string(gotB) != "p"+want {
					t.Fatalf("AppendPlain16Budget(exact) = (%q, %v), want (%q, true)", gotB, ok, "p"+want)
				}
				if len(want) > 1 {
					prefix := []byte("keep")
					refused, ok := AppendPlain16Budget(prefix, w, frac, neg, uint64(len(want)-1))
					if ok || string(refused) != "keep" {
						t.Fatalf("AppendPlain16Budget(refuse) = (%q, %v), want (\"keep\", false)", refused, ok)
					}
				}
			}
		}
	}
}

func TestPutSixteenEighteenNineteenDigits(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewSource(99))
	var b16 [16]byte
	for _, v := range []uint64{0, 1, 9, 10, 99999999, 100000000, 1234567890123456, 9999999999999999} {
		PutSixteenDigits(b16[:], v)
		if got, want := string(b16[:]), fmt.Sprintf("%016d", v); got != want {
			t.Fatalf("PutSixteenDigits(%d) = %q, want %q", v, got, want)
		}
	}
	var b18 [18]byte
	for _, v := range []uint64{0, 1, 99, 1e16 - 1, 1e16, 123456789012345678, 999999999999999999} {
		PutEighteenDigits(b18[:], v)
		if got, want := string(b18[:]), fmt.Sprintf("%018d", v); got != want {
			t.Fatalf("PutEighteenDigits(%d) = %q, want %q", v, got, want)
		}
	}
	for range 100 {
		v := uint64(rng.Int63n(1e18))
		PutEighteenDigits(b18[:], v)
		if got, want := string(b18[:]), fmt.Sprintf("%018d", v); got != want {
			t.Fatalf("PutEighteenDigits(%d) = %q, want %q", v, got, want)
		}
	}
	var b19 [19]byte
	for _, v := range []uint64{0, 1, 999, 1e16, 1e18, 9999999999999999999} {
		PutNineteenDigits(b19[:], v)
		if got, want := string(b19[:]), fmt.Sprintf("%019d", v); got != want {
			t.Fatalf("PutNineteenDigits(%d) = %q, want %q", v, got, want)
		}
	}
}

type discardStringWriter struct {
	n       int
	failAt  int
	calls   int
	builder strings.Builder
	record  bool
}

func (w *discardStringWriter) WriteString(s string) (int, error) {
	w.calls++
	if w.failAt > 0 && w.calls >= w.failAt {
		return 0, errors.New("stop")
	}
	w.n += len(s)
	if w.record {
		w.builder.WriteString(s)
	}
	return len(s), nil
}

func TestWriteASCIIZeroAlloc(t *testing.T) {
	cases := []string{
		"0", "1", "12", "123", "1234", "12345.67", "-12345678.90",
		"0.00000001", "-9.9999999E-10", "1.23E+45", "12345678901234567890.1234567890",
	}
	for _, want := range cases {
		var w discardStringWriter
		w.record = true
		if ok := WriteASCIIZeroAlloc(&w, []byte(want)); !ok {
			t.Fatalf("WriteASCIIZeroAlloc(%q) returned false", want)
		}
		if got := w.builder.String(); got != want {
			t.Fatalf("WriteASCIIZeroAlloc(%q) = %q", want, got)
		}
	}

	// Verify write-error short-circuit.
	var fail discardStringWriter
	fail.failAt = 2
	if ok := WriteASCIIZeroAlloc(&fail, []byte("-12345678.90")); ok || fail.calls != 2 {
		t.Fatalf("WriteASCIIZeroAlloc failAt=2: ok=%v calls=%d", ok, fail.calls)
	}

	// Verify zero allocations when streaming a stack array through io.StringWriter.
	var sw discardStringWriter
	allocs := testing.AllocsPerRun(1000, func() {
		var buf [24]byte
		n := FormatPlain16(&buf, 1234567890, 2, true)
		if !WriteASCIIZeroAlloc(&sw, buf[:n]) {
			t.Fatal("write failed")
		}
	})
	if allocs != 0 {
		t.Fatalf("WriteASCIIZeroAlloc allocated %.1f times/op, want 0", allocs)
	}
}
