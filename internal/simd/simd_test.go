// SPDX-License-Identifier: Apache-2.0

package simd

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

func digitSpanBytewise(b []byte) int {
	for i, c := range b {
		if c < '0' || c > '9' {
			return i
		}
	}
	return len(b)
}

func zeroSpanBytewise(b []byte) int {
	for i, c := range b {
		if c != '0' {
			return i
		}
	}
	return len(b)
}

func TestActiveTier(t *testing.T) {
	t.Parallel()
	tier := ActiveTier()
	switch tier {
	case "avx512", "avx2", "avx", "neon", "scalar":
		t.Logf("active SIMD tier: %s", tier)
	default:
		t.Fatalf("unexpected ActiveTier() = %q", tier)
	}
}

func TestDigitSpanExhaustiveShort(t *testing.T) {
	t.Parallel()
	lengths := []int{0, 1, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129, 255, 256, 257}
	for _, n := range lengths {
		buf := bytes.Repeat([]byte{'7'}, n)
		if got := DigitSpan(buf); got != n {
			t.Fatalf("all-digit len=%d: DigitSpan=%d want=%d", n, got, n)
		}
		if got := DigitSpanSWAR(buf); got != n {
			t.Fatalf("all-digit len=%d: DigitSpanSWAR=%d want=%d", n, got, n)
		}
		if got := DigitSpanString(string(buf)); got != n {
			t.Fatalf("all-digit len=%d: DigitSpanString=%d want=%d", n, got, n)
		}
		for pos := range n {
			for b := range 256 {
				buf[pos] = byte(b)
				want := digitSpanBytewise(buf)
				if got := DigitSpanSWAR(buf); got != want {
					t.Fatalf("len=%d pos=%d byte=0x%02x: DigitSpanSWAR=%d want=%d", n, pos, b, got, want)
				}
				if got := DigitSpan(buf); got != want {
					t.Fatalf("len=%d pos=%d byte=0x%02x: DigitSpan=%d want=%d", n, pos, b, got, want)
				}
				if n <= 65 {
					if got := DigitSpanString(string(buf)); got != want {
						t.Fatalf("len=%d pos=%d byte=0x%02x: DigitSpanString=%d want=%d", n, pos, b, got, want)
					}
				}
			}
			buf[pos] = '7'
		}
	}
}

func TestZeroSpanExhaustiveShort(t *testing.T) {
	t.Parallel()
	lengths := []int{0, 1, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129, 255, 256, 257}
	for _, n := range lengths {
		buf := bytes.Repeat([]byte{'0'}, n)
		if got := ZeroSpan(buf); got != n {
			t.Fatalf("all-zero len=%d: ZeroSpan=%d want=%d", n, got, n)
		}
		if got := ZeroSpanSWAR(buf); got != n {
			t.Fatalf("all-zero len=%d: ZeroSpanSWAR=%d want=%d", n, got, n)
		}
		if got := ZeroSpanString(string(buf)); got != n {
			t.Fatalf("all-zero len=%d: ZeroSpanString=%d want=%d", n, got, n)
		}
		for pos := range n {
			for b := range 256 {
				buf[pos] = byte(b)
				want := zeroSpanBytewise(buf)
				if got := ZeroSpanSWAR(buf); got != want {
					t.Fatalf("len=%d pos=%d byte=0x%02x: ZeroSpanSWAR=%d want=%d", n, pos, b, got, want)
				}
				if got := ZeroSpan(buf); got != want {
					t.Fatalf("len=%d pos=%d byte=0x%02x: ZeroSpan=%d want=%d", n, pos, b, got, want)
				}
				if n <= 65 {
					if got := ZeroSpanString(string(buf)); got != want {
						t.Fatalf("len=%d pos=%d byte=0x%02x: ZeroSpanString=%d want=%d", n, pos, b, got, want)
					}
				}
			}
			buf[pos] = '0'
		}
	}
}

func TestSpanLargeLengthsTo65536(t *testing.T) {
	t.Parallel()
	const maxLen = 65536
	digits := make([]byte, maxLen)
	zeros := make([]byte, maxLen)
	for i := range maxLen {
		digits[i] = byte('0' + i%10)
		zeros[i] = '0'
	}

	// Verify full-span and boundary mismatches up to 65536.
	lengths := []int{
		0, 1, 15, 16, 31, 32, 63, 64, 127, 128, 255, 256,
		511, 512, 513, 1023, 1024, 1025, 4095, 4096, 4097,
		16383, 16384, 16385, 65535, 65536,
	}
	badBytes := []byte{0x00, '/', ':', 'a', '.', 'e', 0x7F, 0x80, 0xFF}

	for _, n := range lengths {
		d := digits[:n]
		z := zeros[:n]
		if got := DigitSpan(d); got != n {
			t.Fatalf("DigitSpan(len=%d) = %d, want %d", n, got, n)
		}
		if got := DigitSpanString(string(d)); got != n {
			t.Fatalf("DigitSpanString(len=%d) = %d, want %d", n, got, n)
		}
		if got := ZeroSpan(z); got != n {
			t.Fatalf("ZeroSpan(len=%d) = %d, want %d", n, got, n)
		}
		if got := ZeroSpanString(string(z)); got != n {
			t.Fatalf("ZeroSpanString(len=%d) = %d, want %d", n, got, n)
		}
	}

	// Test every mismatch position on a 513-byte buffer (covers 2x256B AVX-512,
	// 4x128B AVX2, 32x16B AVX/NEON, and SWAR tail).
	bufD := append([]byte(nil), digits[:513]...)
	bufZ := append([]byte(nil), zeros[:513]...)
	for pos := range len(bufD) {
		for _, bad := range badBytes {
			origD := bufD[pos]
			bufD[pos] = bad
			if got, want := DigitSpan(bufD), DigitSpanSWAR(bufD); got != want || got != pos {
				t.Fatalf("DigitSpan pos=%d bad=0x%02x: got=%d swar=%d want=%d", pos, bad, got, want, pos)
			}
			bufD[pos] = origD

			bufZ[pos] = bad
			if got, want := ZeroSpan(bufZ), ZeroSpanSWAR(bufZ); got != want || got != pos {
				t.Fatalf("ZeroSpan pos=%d bad=0x%02x: got=%d swar=%d want=%d", pos, bad, got, want, pos)
			}
			bufZ[pos] = '0'
		}
	}

	// Test every mismatch position near chunk boundaries and random positions up to 65536.
	rng := rand.New(rand.NewPCG(20261210, 1))
	workD := append([]byte(nil), digits...)
	workZ := append([]byte(nil), zeros...)
	for range 500 {
		n := rng.IntN(maxLen + 1)
		subD := workD[:n]
		subZ := workZ[:n]
		if n == 0 {
			continue
		}
		pos := rng.IntN(n)
		bad := badBytes[rng.IntN(len(badBytes))]

		orig := subD[pos]
		subD[pos] = bad
		if got, want := DigitSpan(subD), DigitSpanSWAR(subD); got != want {
			t.Fatalf("random DigitSpan len=%d pos=%d bad=0x%02x: got=%d want=%d", n, pos, bad, got, want)
		}
		if got, want := DigitSpanString(string(subD)), pos; got != want {
			t.Fatalf("random DigitSpanString len=%d pos=%d bad=0x%02x: got=%d want=%d", n, pos, bad, got, want)
		}
		subD[pos] = orig

		subZ[pos] = bad
		if got, want := ZeroSpan(subZ), ZeroSpanSWAR(subZ); got != want {
			t.Fatalf("random ZeroSpan len=%d pos=%d bad=0x%02x: got=%d want=%d", n, pos, bad, got, want)
		}
		if got, want := ZeroSpanString(string(subZ)), pos; got != want {
			t.Fatalf("random ZeroSpanString len=%d pos=%d bad=0x%02x: got=%d want=%d", n, pos, bad, got, want)
		}
		subZ[pos] = '0'
	}
}
