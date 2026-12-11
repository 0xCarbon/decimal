// SPDX-License-Identifier: Apache-2.0

package simd

import (
	"bytes"
	"fmt"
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

func jsonQuoteSpanBytewise(b []byte) int {
	for i, c := range b {
		if c < 0x20 || c == '"' || c == '\\' {
			return i
		}
	}
	return len(b)
}

func trailingZeroSpanBytewise(b []byte) int {
	n := len(b)
	for i := n - 1; i >= 0; i-- {
		if b[i] != '0' {
			return n - 1 - i
		}
	}
	return n
}

func parse16DigitsRef(b []byte) (uint64, bool) {
	if len(b) < 16 {
		return 0, false
	}
	var v uint64
	for i := range 16 {
		c := b[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + uint64(c-'0')
	}
	return v, true
}

func parse32DigitsRef(b []byte) (uint64, uint64, bool) {
	if len(b) < 32 {
		return 0, 0, false
	}
	hi, okHi := parse16DigitsRef(b[:16])
	lo, okLo := parse16DigitsRef(b[16:32])
	if !okHi || !okLo {
		return 0, 0, false
	}
	return hi, lo, true
}

func format16DigitsRef(v uint64) [16]byte {
	var out [16]byte
	for i := 15; i >= 0; i-- {
		out[i] = byte('0' + v%10)
		v /= 10
	}
	return out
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

func TestJSONQuoteSpanExhaustiveShort(t *testing.T) {
	t.Parallel()
	lengths := []int{0, 1, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129, 255, 256, 257}
	for _, n := range lengths {
		buf := bytes.Repeat([]byte{'a'}, n)
		if got := JSONQuoteSpan(buf); got != n {
			t.Fatalf("all-safe len=%d: JSONQuoteSpan=%d want=%d", n, got, n)
		}
		if got := JSONQuoteSpanSWAR(buf); got != n {
			t.Fatalf("all-safe len=%d: JSONQuoteSpanSWAR=%d want=%d", n, got, n)
		}
		if got := JSONQuoteSpanString(string(buf)); got != n {
			t.Fatalf("all-safe len=%d: JSONQuoteSpanString=%d want=%d", n, got, n)
		}
		for pos := range n {
			for b := range 256 {
				buf[pos] = byte(b)
				want := jsonQuoteSpanBytewise(buf)
				if got := JSONQuoteSpanSWAR(buf); got != want {
					t.Fatalf("len=%d pos=%d byte=0x%02x: JSONQuoteSpanSWAR=%d want=%d", n, pos, b, got, want)
				}
				if got := JSONQuoteSpan(buf); got != want {
					t.Fatalf("len=%d pos=%d byte=0x%02x: JSONQuoteSpan=%d want=%d", n, pos, b, got, want)
				}
				if n <= 65 {
					if got := JSONQuoteSpanString(string(buf)); got != want {
						t.Fatalf("len=%d pos=%d byte=0x%02x: JSONQuoteSpanString=%d want=%d", n, pos, b, got, want)
					}
				}
			}
			buf[pos] = 'a'
		}
	}

	// Verify high-bit UTF-8 and adjacent-byte SWAR borrow boundaries (0x1f/0x20, 0x80..0xff).
	tricky := [][]byte{
		{0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20},
		{0x80, 0x81, 0x9f, 0xa0, 0xc3, 0xa9, 0xfe, 0xff},
		{0x20, 0x1f, 0x20, 0x20, 0x20, 0x20, 0x20, 0x20},
		{0x80, 0x20, 0x80, 0x20, 0x80, 0x20, 0x80, 0x1f},
		{0x21, 0x23, 0x5b, 0x5d, 0x7f, 0x80, 0x22, 0x5c},
		{0x21, 0x23, 0x5b, 0x5d, 0x7f, 0x80, 0x5c, 0x22},
		{0xc2, 0xa2, 0xe2, 0x82, 0xac, 0xf0, 0x90, 0x8d, 0x88, 0x20, 0x21, 0x7f, 0x80, 0xff, 0x20, 0x20},
	}
	for _, tc := range tricky {
		want := jsonQuoteSpanBytewise(tc)
		if got := JSONQuoteSpanSWAR(tc); got != want {
			t.Fatalf("tricky %x: SWAR=%d want=%d", tc, got, want)
		}
		if got := JSONQuoteSpan(tc); got != want {
			t.Fatalf("tricky %x: SIMD=%d want=%d", tc, got, want)
		}
		if got := JSONQuoteSpanString(string(tc)); got != want {
			t.Fatalf("tricky %x: String=%d want=%d", tc, got, want)
		}
	}
}

func TestJSONQuoteSpanLargeLengthsTo65536(t *testing.T) {
	t.Parallel()
	const maxLen = 65536
	safe := make([]byte, maxLen)
	for i := range maxLen {
		// Mix printable ASCII and high-bit UTF-8 bytes (0x80..0xff), excluding '"' and '\\'.
		b := byte(0x20 + (i % (256 - 0x20)))
		if b == '"' || b == '\\' {
			b = 'x'
		}
		safe[i] = b
	}

	lengths := []int{
		0, 1, 15, 16, 31, 32, 63, 64, 127, 128, 255, 256,
		511, 512, 513, 1023, 1024, 1025, 4095, 4096, 4097,
		16383, 16384, 16385, 65535, 65536,
	}
	for _, n := range lengths {
		s := safe[:n]
		if got := JSONQuoteSpan(s); got != n {
			t.Fatalf("JSONQuoteSpan(len=%d) = %d, want %d", n, got, n)
		}
		if got := JSONQuoteSpanString(string(s)); got != n {
			t.Fatalf("JSONQuoteSpanString(len=%d) = %d, want %d", n, got, n)
		}
	}

	stopBytes := []byte{0x00, 0x01, 0x09, 0x0a, 0x0d, 0x1f, '"', '\\'}
	buf := append([]byte(nil), safe[:513]...)
	for pos := range len(buf) {
		for _, stop := range stopBytes {
			orig := buf[pos]
			buf[pos] = stop
			if got, want := JSONQuoteSpan(buf), JSONQuoteSpanSWAR(buf); got != want || got != pos {
				t.Fatalf("JSONQuoteSpan pos=%d stop=0x%02x: got=%d swar=%d want=%d", pos, stop, got, want, pos)
			}
			buf[pos] = orig
		}
	}

	rng := rand.New(rand.NewPCG(20261211, 1))
	work := append([]byte(nil), safe...)
	for range 500 {
		n := 1 + rng.IntN(maxLen)
		sub := work[:n]
		pos := rng.IntN(n)
		stop := stopBytes[rng.IntN(len(stopBytes))]
		orig := sub[pos]
		sub[pos] = stop
		if got, want := JSONQuoteSpan(sub), JSONQuoteSpanSWAR(sub); got != want || got != pos {
			t.Fatalf("random JSONQuoteSpan len=%d pos=%d stop=0x%02x: got=%d swar=%d want=%d", n, pos, stop, got, want, pos)
		}
		if got := JSONQuoteSpanString(string(sub)); got != pos {
			t.Fatalf("random JSONQuoteSpanString len=%d pos=%d stop=0x%02x: got=%d want=%d", n, pos, stop, got, pos)
		}
		sub[pos] = orig
	}
}

func TestTrailingZeroSpanExhaustiveShort(t *testing.T) {
	t.Parallel()
	lengths := []int{0, 1, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129, 255, 256, 257}
	for _, n := range lengths {
		buf := bytes.Repeat([]byte{'0'}, n)
		if got := TrailingZeroSpan(buf); got != n {
			t.Fatalf("all-zero len=%d: TrailingZeroSpan=%d want=%d", n, got, n)
		}
		if got := TrailingZeroSpanSWAR(buf); got != n {
			t.Fatalf("all-zero len=%d: TrailingZeroSpanSWAR=%d want=%d", n, got, n)
		}
		for pos := range n {
			for b := range 256 {
				buf[pos] = byte(b)
				want := trailingZeroSpanBytewise(buf)
				if got := TrailingZeroSpanSWAR(buf); got != want {
					t.Fatalf("len=%d pos=%d byte=0x%02x: TrailingZeroSpanSWAR=%d want=%d", n, pos, b, got, want)
				}
				if got := TrailingZeroSpan(buf); got != want {
					t.Fatalf("len=%d pos=%d byte=0x%02x: TrailingZeroSpan=%d want=%d", n, pos, b, got, want)
				}
			}
			buf[pos] = '0'
		}
	}
}

func TestTrailingZeroSpanLargeLengthsTo65536(t *testing.T) {
	t.Parallel()
	const maxLen = 65536
	zeros := bytes.Repeat([]byte{'0'}, maxLen)
	lengths := []int{
		0, 1, 15, 16, 31, 32, 63, 64, 127, 128, 255, 256,
		511, 512, 513, 1023, 1024, 1025, 4095, 4096, 4097,
		16383, 16384, 16385, 65535, 65536,
	}
	for _, n := range lengths {
		if got := TrailingZeroSpan(zeros[:n]); got != n {
			t.Fatalf("TrailingZeroSpan(len=%d) = %d, want %d", n, got, n)
		}
	}

	badBytes := []byte{0x00, '/', '1', '9', 'x', 0x80, 0xFF}
	buf := bytes.Repeat([]byte{'0'}, 513)
	for pos := range len(buf) {
		for _, bad := range badBytes {
			buf[pos] = bad
			want := len(buf) - 1 - pos
			if got, swar := TrailingZeroSpan(buf), TrailingZeroSpanSWAR(buf); got != want || swar != want {
				t.Fatalf("TrailingZeroSpan pos=%d bad=0x%02x: got=%d swar=%d want=%d", pos, bad, got, swar, want)
			}
		}
		buf[pos] = '0'
	}

	rng := rand.New(rand.NewPCG(20261211, 2))
	work := bytes.Repeat([]byte{'0'}, maxLen)
	for range 500 {
		n := 1 + rng.IntN(maxLen)
		sub := work[:n]
		pos := rng.IntN(n)
		bad := badBytes[rng.IntN(len(badBytes))]
		sub[pos] = bad
		want := n - 1 - pos
		if got, swar := TrailingZeroSpan(sub), TrailingZeroSpanSWAR(sub); got != want || swar != want {
			t.Fatalf("random TrailingZeroSpan len=%d pos=%d bad=0x%02x: got=%d swar=%d want=%d", n, pos, bad, got, swar, want)
		}
		sub[pos] = '0'
	}
}

func TestParse16Digits(t *testing.T) {
	t.Parallel()
	// Short inputs must fail cleanly.
	for n := range 16 {
		b := bytes.Repeat([]byte{'5'}, n)
		if v, ok := Parse16Digits(b); ok || v != 0 {
			t.Fatalf("Parse16Digits(len=%d) = (%d, %v), want (0, false)", n, v, ok)
		}
		if v, ok := Parse16DigitsSWAR(b); ok || v != 0 {
			t.Fatalf("Parse16DigitsSWAR(len=%d) = (%d, %v), want (0, false)", n, v, ok)
		}
		if v, ok := Parse16DigitsString(string(b)); ok || v != 0 {
			t.Fatalf("Parse16DigitsString(len=%d) = (%d, %v), want (0, false)", n, v, ok)
		}
	}

	// Edge values + powers of 10.
	edges := []uint64{
		0, 1, 9, 10, 99, 100, 999, 1000, 9999, 10000,
		99_999_999, 100_000_000, 1234567890123456, 9876543210987654,
		9_999_999_999_999_999,
	}
	var p10 uint64 = 1
	for range 16 {
		edges = append(edges, p10)
		if p10 > 0 {
			edges = append(edges, p10-1)
		}
		if p10+1 < 10_000_000_000_000_000 {
			edges = append(edges, p10+1)
		}
		p10 *= 10
	}
	for _, want := range edges {
		arr := format16DigitsRef(want)
		// Also include trailing non-digit to verify only first 16 bytes are read.
		withTail := append(arr[:], 'X', 'Y')
		for _, tc := range [][]byte{arr[:], withTail} {
			if got, ok := Parse16Digits(tc); !ok || got != want {
				t.Fatalf("Parse16Digits(%q) = (%d, %v), want (%d, true)", tc, got, ok, want)
			}
			if got, ok := Parse16DigitsSWAR(tc); !ok || got != want {
				t.Fatalf("Parse16DigitsSWAR(%q) = (%d, %v), want (%d, true)", tc, got, ok, want)
			}
			if got, ok := Parse16DigitsString(string(tc)); !ok || got != want {
				t.Fatalf("Parse16DigitsString(%q) = (%d, %v), want (%d, true)", tc, got, ok, want)
			}
		}
	}

	// Non-digit validation at every position 0..15 for all 256 byte values.
	base := []byte("0123456789012345")
	for pos := range 16 {
		orig := base[pos]
		for b := range 256 {
			base[pos] = byte(b)
			wantV, wantOK := parse16DigitsRef(base)
			if gotV, gotOK := Parse16Digits(base); gotOK != wantOK || gotV != wantV {
				t.Fatalf("Parse16Digits pos=%d byte=0x%02x: got=(%d,%v) want=(%d,%v)", pos, b, gotV, gotOK, wantV, wantOK)
			}
			if gotV, gotOK := Parse16DigitsSWAR(base); gotOK != wantOK || gotV != wantV {
				t.Fatalf("Parse16DigitsSWAR pos=%d byte=0x%02x: got=(%d,%v) want=(%d,%v)", pos, b, gotV, gotOK, wantV, wantOK)
			}
			if gotV, gotOK := Parse16DigitsString(string(base)); gotOK != wantOK || gotV != wantV {
				t.Fatalf("Parse16DigitsString pos=%d byte=0x%02x: got=(%d,%v) want=(%d,%v)", pos, b, gotV, gotOK, wantV, wantOK)
			}
		}
		base[pos] = orig
	}

	rng := rand.New(rand.NewPCG(20261211, 3))
	for range 10000 {
		want := rng.Uint64N(10_000_000_000_000_000)
		arr := format16DigitsRef(want)
		if got, ok := Parse16Digits(arr[:]); !ok || got != want {
			t.Fatalf("random Parse16Digits(%q) = (%d, %v), want (%d, true)", arr, got, ok, want)
		}
		if got, ok := Parse16DigitsSWAR(arr[:]); !ok || got != want {
			t.Fatalf("random Parse16DigitsSWAR(%q) = (%d, %v), want (%d, true)", arr, got, ok, want)
		}
	}
}

func TestParse32Digits(t *testing.T) {
	t.Parallel()
	for n := range 32 {
		b := bytes.Repeat([]byte{'3'}, n)
		if hi, lo, ok := Parse32Digits(b); ok || hi != 0 || lo != 0 {
			t.Fatalf("Parse32Digits(len=%d) = (%d,%d,%v), want (0,0,false)", n, hi, lo, ok)
		}
		if hi, lo, ok := Parse32DigitsSWAR(b); ok || hi != 0 || lo != 0 {
			t.Fatalf("Parse32DigitsSWAR(len=%d) = (%d,%d,%v), want (0,0,false)", n, hi, lo, ok)
		}
		if hi, lo, ok := Parse32DigitsString(string(b)); ok || hi != 0 || lo != 0 {
			t.Fatalf("Parse32DigitsString(len=%d) = (%d,%d,%v), want (0,0,false)", n, hi, lo, ok)
		}
	}

	pairs := [][2]uint64{
		{0, 0},
		{0, 1},
		{1, 0},
		{9_999_999_999_999_999, 9_999_999_999_999_999},
		{1234567890123456, 9876543210987654},
		{99_999_999, 100_000_000},
	}
	for _, p := range pairs {
		a0 := format16DigitsRef(p[0])
		a1 := format16DigitsRef(p[1])
		buf := append(append([]byte(nil), a0[:]...), a1[:]...)
		withTail := append(append([]byte(nil), buf...), '!')
		for _, tc := range [][]byte{buf, withTail} {
			if hi, lo, ok := Parse32Digits(tc); !ok || hi != p[0] || lo != p[1] {
				t.Fatalf("Parse32Digits(%q) = (%d,%d,%v), want (%d,%d,true)", tc, hi, lo, ok, p[0], p[1])
			}
			if hi, lo, ok := Parse32DigitsSWAR(tc); !ok || hi != p[0] || lo != p[1] {
				t.Fatalf("Parse32DigitsSWAR(%q) = (%d,%d,%v), want (%d,%d,true)", tc, hi, lo, ok, p[0], p[1])
			}
			if hi, lo, ok := Parse32DigitsString(string(tc)); !ok || hi != p[0] || lo != p[1] {
				t.Fatalf("Parse32DigitsString(%q) = (%d,%d,%v), want (%d,%d,true)", tc, hi, lo, ok, p[0], p[1])
			}
		}
	}

	base := []byte("01234567890123459876543210987654")
	for pos := range 32 {
		orig := base[pos]
		for b := range 256 {
			base[pos] = byte(b)
			wHi, wLo, wOK := parse32DigitsRef(base)
			if hi, lo, ok := Parse32Digits(base); ok != wOK || hi != wHi || lo != wLo {
				t.Fatalf("Parse32Digits pos=%d byte=0x%02x: got=(%d,%d,%v) want=(%d,%d,%v)", pos, b, hi, lo, ok, wHi, wLo, wOK)
			}
			if hi, lo, ok := Parse32DigitsSWAR(base); ok != wOK || hi != wHi || lo != wLo {
				t.Fatalf("Parse32DigitsSWAR pos=%d byte=0x%02x: got=(%d,%d,%v) want=(%d,%d,%v)", pos, b, hi, lo, ok, wHi, wLo, wOK)
			}
			if hi, lo, ok := Parse32DigitsString(string(base)); ok != wOK || hi != wHi || lo != wLo {
				t.Fatalf("Parse32DigitsString pos=%d byte=0x%02x: got=(%d,%d,%v) want=(%d,%d,%v)", pos, b, hi, lo, ok, wHi, wLo, wOK)
			}
		}
		base[pos] = orig
	}

	rng := rand.New(rand.NewPCG(20261211, 4))
	var buf [32]byte
	for range 5000 {
		wHi := rng.Uint64N(10_000_000_000_000_000)
		wLo := rng.Uint64N(10_000_000_000_000_000)
		a0 := format16DigitsRef(wHi)
		a1 := format16DigitsRef(wLo)
		copy(buf[:16], a0[:])
		copy(buf[16:], a1[:])
		if hi, lo, ok := Parse32Digits(buf[:]); !ok || hi != wHi || lo != wLo {
			t.Fatalf("random Parse32Digits: got=(%d,%d,%v) want=(%d,%d,true)", hi, lo, ok, wHi, wLo)
		}
		if hi, lo, ok := Parse32DigitsSWAR(buf[:]); !ok || hi != wHi || lo != wLo {
			t.Fatalf("random Parse32DigitsSWAR: got=(%d,%d,%v) want=(%d,%d,true)", hi, lo, ok, wHi, wLo)
		}
	}
}

func TestFormat16Digits(t *testing.T) {
	t.Parallel()
	// Short destination must be a safe no-op.
	for n := range 16 {
		buf := bytes.Repeat([]byte{'Z'}, n)
		Format16Digits(buf, 1234567890123456)
		Format16DigitsSWAR(buf, 1234567890123456)
		for i, c := range buf {
			if c != 'Z' {
				t.Fatalf("Format16Digits modified short dst len=%d at %d: %q", n, i, c)
			}
		}
	}

	// Sentinel guard bytes after dst[:16] must remain untouched.
	var guard [20]byte
	for i := range guard {
		guard[i] = 0xAA
	}
	Format16Digits(guard[:], 1234567890123456)
	if string(guard[:16]) != "1234567890123456" {
		t.Fatalf("Format16Digits = %q, want 1234567890123456", guard[:16])
	}
	for i := 16; i < 20; i++ {
		if guard[i] != 0xAA {
			t.Fatalf("Format16Digits overwrote guard byte %d: 0x%02x", i, guard[i])
		}
	}

	// Exhaustively check all 0..9999 in every 4-digit quarter to verify reciprocal constants.
	var dstSIMD, dstSWAR [16]byte
	for _, mult := range []uint64{1, 10_000, 100_000_000, 1_000_000_000_000} {
		for q := range uint64(10000) {
			v := q * mult
			want := format16DigitsRef(v)
			Format16Digits(dstSIMD[:], v)
			Format16DigitsSWAR(dstSWAR[:], v)
			if dstSIMD != want {
				t.Fatalf("Format16Digits(%d) = %q, want %q", v, dstSIMD, want)
			}
			if dstSWAR != want {
				t.Fatalf("Format16DigitsSWAR(%d) = %q, want %q", v, dstSWAR, want)
			}
		}
	}

	// Edge cases and 50,000 random values with Parse16Digits round-trip.
	edges := []uint64{
		0, 1, 9, 10, 99, 100, 999, 1000, 9999, 10000,
		99_999_999, 100_000_000, 1234567890123456, 9876543210987654,
		9_999_999_999_999_999,
	}
	for _, v := range edges {
		want := format16DigitsRef(v)
		Format16Digits(dstSIMD[:], v)
		Format16DigitsSWAR(dstSWAR[:], v)
		if dstSIMD != want || dstSWAR != want {
			t.Fatalf("edge Format16Digits(%d): simd=%q swar=%q want=%q", v, dstSIMD, dstSWAR, want)
		}
	}

	rng := rand.New(rand.NewPCG(20261211, 5))
	for range 50000 {
		v := rng.Uint64N(10_000_000_000_000_000)
		want := format16DigitsRef(v)
		Format16Digits(dstSIMD[:], v)
		Format16DigitsSWAR(dstSWAR[:], v)
		if dstSIMD != want || dstSWAR != want {
			t.Fatalf("random Format16Digits(%d): simd=%q swar=%q want=%q", v, dstSIMD, dstSWAR, want)
		}
		if parsed, ok := Parse16Digits(dstSIMD[:]); !ok || parsed != v {
			t.Fatalf("round-trip Parse16Digits(%q) = (%d, %v), want (%d, true)", dstSIMD, parsed, ok, v)
		}
	}
}

func TestScanZeroAllocs(t *testing.T) {
	digits := bytes.Repeat([]byte{'7'}, 256)
	zeros := bytes.Repeat([]byte{'0'}, 256)
	text := bytes.Repeat([]byte{'a'}, 256)
	digitsStr := string(digits)
	zerosStr := string(zeros)
	textStr := string(text)
	var out [16]byte

	cases := []struct {
		name string
		fn   func()
	}{
		{"DigitSpan", func() { _ = DigitSpan(digits) }},
		{"DigitSpanString", func() { _ = DigitSpanString(digitsStr) }},
		{"ZeroSpan", func() { _ = ZeroSpan(zeros) }},
		{"ZeroSpanString", func() { _ = ZeroSpanString(zerosStr) }},
		{"JSONQuoteSpan", func() { _ = JSONQuoteSpan(text) }},
		{"JSONQuoteSpanString", func() { _ = JSONQuoteSpanString(textStr) }},
		{"TrailingZeroSpan", func() { _ = TrailingZeroSpan(zeros) }},
		{"Parse16Digits", func() { _, _ = Parse16Digits(digits) }},
		{"Parse16DigitsString", func() { _, _ = Parse16DigitsString(digitsStr) }},
		{"Parse32Digits", func() { _, _, _ = Parse32Digits(digits) }},
		{"Parse32DigitsString", func() { _, _, _ = Parse32DigitsString(digitsStr) }},
		{"Format16Digits", func() { Format16Digits(out[:], 1234567890123456) }},
	}
	for _, tc := range cases {
		if allocs := testing.AllocsPerRun(100, tc.fn); allocs != 0 {
			t.Errorf("%s: got %.0f allocs/run, want 0", tc.name, allocs)
		}
	}
}

var (
	benchSinkInt    int
	benchSinkUint64 uint64
	benchSinkBool   bool
)

var benchLengths = []int{6, 16, 32, 64, 128, 256, 1024, 4096, 65536}

func BenchmarkDigitSpan(b *testing.B) {
	for _, n := range benchLengths {
		buf := make([]byte, n)
		for i := range buf {
			buf[i] = byte('0' + i%10)
		}
		b.Run(fmt.Sprintf("SIMD/len=%d", n), func(b *testing.B) {
			b.SetBytes(int64(n))
			var s int
			for b.Loop() {
				s += DigitSpan(buf)
			}
			benchSinkInt = s
		})
		b.Run(fmt.Sprintf("SWAR/len=%d", n), func(b *testing.B) {
			b.SetBytes(int64(n))
			var s int
			for b.Loop() {
				s += DigitSpanSWAR(buf)
			}
			benchSinkInt = s
		})
	}
}

func BenchmarkZeroSpan(b *testing.B) {
	for _, n := range benchLengths {
		buf := bytes.Repeat([]byte{'0'}, n)
		b.Run(fmt.Sprintf("SIMD/len=%d", n), func(b *testing.B) {
			b.SetBytes(int64(n))
			var s int
			for b.Loop() {
				s += ZeroSpan(buf)
			}
			benchSinkInt = s
		})
		b.Run(fmt.Sprintf("SWAR/len=%d", n), func(b *testing.B) {
			b.SetBytes(int64(n))
			var s int
			for b.Loop() {
				s += ZeroSpanSWAR(buf)
			}
			benchSinkInt = s
		})
	}
}

func BenchmarkJSONQuoteSpan(b *testing.B) {
	for _, n := range benchLengths {
		buf := bytes.Repeat([]byte{'a'}, n)
		b.Run(fmt.Sprintf("SIMD/len=%d", n), func(b *testing.B) {
			b.SetBytes(int64(n))
			var s int
			for b.Loop() {
				s += JSONQuoteSpan(buf)
			}
			benchSinkInt = s
		})
		b.Run(fmt.Sprintf("SWAR/len=%d", n), func(b *testing.B) {
			b.SetBytes(int64(n))
			var s int
			for b.Loop() {
				s += JSONQuoteSpanSWAR(buf)
			}
			benchSinkInt = s
		})
	}
}

func BenchmarkTrailingZeroSpan(b *testing.B) {
	for _, n := range benchLengths {
		buf := bytes.Repeat([]byte{'0'}, n)
		b.Run(fmt.Sprintf("SIMD/len=%d", n), func(b *testing.B) {
			b.SetBytes(int64(n))
			var s int
			for b.Loop() {
				s += TrailingZeroSpan(buf)
			}
			benchSinkInt = s
		})
		b.Run(fmt.Sprintf("SWAR/len=%d", n), func(b *testing.B) {
			b.SetBytes(int64(n))
			var s int
			for b.Loop() {
				s += TrailingZeroSpanSWAR(buf)
			}
			benchSinkInt = s
		})
	}
}

func BenchmarkParse16Digits(b *testing.B) {
	buf := []byte("1234567890123456")
	str := string(buf)
	b.Run("SIMD", func(b *testing.B) {
		b.SetBytes(16)
		var sum uint64
		var ok bool
		for b.Loop() {
			v, o := Parse16Digits(buf)
			sum += v
			ok = o
		}
		benchSinkUint64 = sum
		benchSinkBool = ok
	})
	b.Run("SWAR", func(b *testing.B) {
		b.SetBytes(16)
		var sum uint64
		var ok bool
		for b.Loop() {
			v, o := Parse16DigitsSWAR(buf)
			sum += v
			ok = o
		}
		benchSinkUint64 = sum
		benchSinkBool = ok
	})
	b.Run("String", func(b *testing.B) {
		b.SetBytes(16)
		var sum uint64
		var ok bool
		for b.Loop() {
			v, o := Parse16DigitsString(str)
			sum += v
			ok = o
		}
		benchSinkUint64 = sum
		benchSinkBool = ok
	})
}

func BenchmarkParse32Digits(b *testing.B) {
	buf := []byte("12345678901234569876543210987654")
	str := string(buf)
	b.Run("SIMD", func(b *testing.B) {
		b.SetBytes(32)
		var sum uint64
		var ok bool
		for b.Loop() {
			hi, lo, o := Parse32Digits(buf)
			sum += hi ^ lo
			ok = o
		}
		benchSinkUint64 = sum
		benchSinkBool = ok
	})
	b.Run("SWAR", func(b *testing.B) {
		b.SetBytes(32)
		var sum uint64
		var ok bool
		for b.Loop() {
			hi, lo, o := Parse32DigitsSWAR(buf)
			sum += hi ^ lo
			ok = o
		}
		benchSinkUint64 = sum
		benchSinkBool = ok
	})
	b.Run("String", func(b *testing.B) {
		b.SetBytes(32)
		var sum uint64
		var ok bool
		for b.Loop() {
			hi, lo, o := Parse32DigitsString(str)
			sum += hi ^ lo
			ok = o
		}
		benchSinkUint64 = sum
		benchSinkBool = ok
	})
}

func BenchmarkFormat16Digits(b *testing.B) {
	var dst [16]byte
	v := uint64(1234567890123456)
	b.Run("SIMD", func(b *testing.B) {
		b.SetBytes(16)
		for b.Loop() {
			Format16Digits(dst[:], v)
			v += 17
			if v >= 10_000_000_000_000_000 {
				v = 0
			}
		}
		benchSinkUint64 = uint64(dst[15])
	})
	b.Run("SWAR", func(b *testing.B) {
		b.SetBytes(16)
		for b.Loop() {
			Format16DigitsSWAR(dst[:], v)
			v += 17
			if v >= 10_000_000_000_000_000 {
				v = 0
			}
		}
		benchSinkUint64 = uint64(dst[15])
	})
}
