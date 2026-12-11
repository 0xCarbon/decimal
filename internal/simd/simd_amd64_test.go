// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && amd64

package simd

import (
	"math/rand/v2"
	"testing"
)

func TestAMD64TiersMatchSWAR(t *testing.T) {
	t.Parallel()
	type tier struct {
		name      string
		supported bool
		digit     func([]byte) int
		zero      func([]byte) int
		jsonQuote func([]byte) int
		trailZero func([]byte) int
	}
	tiers := []tier{
		{"avx", HasAVX(), DigitSpanAVX, ZeroSpanAVX, JSONQuoteSpanAVX, TrailingZeroSpanAVX},
		{"avx2", HasAVX2(), DigitSpanAVX2, ZeroSpanAVX2, JSONQuoteSpanAVX2, TrailingZeroSpanAVX2},
		{"avx512", HasAVX512(), DigitSpanAVX512, ZeroSpanAVX512, JSONQuoteSpanAVX512, TrailingZeroSpanAVX512},
	}

	const maxLen = 65536
	baseDigits := make([]byte, maxLen)
	baseZeros := make([]byte, maxLen)
	baseText := make([]byte, maxLen)
	for i := range maxLen {
		baseDigits[i] = byte('0' + i%10)
		baseZeros[i] = '0'
		b := byte(0x20 + i%(256-0x20))
		if b == '"' || b == '\\' {
			b = 'a'
		}
		baseText[i] = b
	}

	for _, tr := range tiers {
		t.Run(tr.name, func(t *testing.T) {
			t.Parallel()
			if !tr.supported {
				t.Skipf("CPU does not support %s", tr.name)
			}

			// Exhaustive mismatch positions across 0..520 covering all unrolled + tail boundaries.
			digits := append([]byte(nil), baseDigits[:520]...)
			zeros := append([]byte(nil), baseZeros[:520]...)
			text := append([]byte(nil), baseText[:520]...)
			for _, n := range []int{0, 1, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129, 255, 256, 257, 511, 512, 513, 520} {
				d := digits[:n]
				z := zeros[:n]
				q := text[:n]
				if got, want := tr.digit(d), DigitSpanSWAR(d); got != want {
					t.Fatalf("%s all-digit len=%d: got=%d want=%d", tr.name, n, got, want)
				}
				if got, want := tr.zero(z), ZeroSpanSWAR(z); got != want {
					t.Fatalf("%s all-zero len=%d: got=%d want=%d", tr.name, n, got, want)
				}
				if got, want := tr.jsonQuote(q), JSONQuoteSpanSWAR(q); got != want {
					t.Fatalf("%s all-safe len=%d: got=%d want=%d", tr.name, n, got, want)
				}
				if got, want := tr.trailZero(z), TrailingZeroSpanSWAR(z); got != want {
					t.Fatalf("%s all-trailing-zero len=%d: got=%d want=%d", tr.name, n, got, want)
				}
				for pos := range n {
					for _, bad := range []byte{0x00, 0x1f, '"', '\\', '/', ':', '1', 'x', 0x80, 0xFF} {
						origD := d[pos]
						d[pos] = bad
						if got, want := tr.digit(d), DigitSpanSWAR(d); got != want {
							t.Fatalf("%s DigitSpan len=%d pos=%d byte=0x%02x: got=%d want=%d", tr.name, n, pos, bad, got, want)
						}
						d[pos] = origD

						z[pos] = bad
						if got, want := tr.zero(z), ZeroSpanSWAR(z); got != want {
							t.Fatalf("%s ZeroSpan len=%d pos=%d byte=0x%02x: got=%d want=%d", tr.name, n, pos, bad, got, want)
						}
						if got, want := tr.trailZero(z), TrailingZeroSpanSWAR(z); got != want {
							t.Fatalf("%s TrailingZeroSpan len=%d pos=%d byte=0x%02x: got=%d want=%d", tr.name, n, pos, bad, got, want)
						}
						z[pos] = '0'

						origQ := q[pos]
						q[pos] = bad
						if got, want := tr.jsonQuote(q), JSONQuoteSpanSWAR(q); got != want {
							t.Fatalf("%s JSONQuoteSpan len=%d pos=%d byte=0x%02x: got=%d want=%d", tr.name, n, pos, bad, got, want)
						}
						q[pos] = origQ
					}
				}
			}

			// Large length differential up to 65536.
			bigD := append([]byte(nil), baseDigits...)
			bigZ := append([]byte(nil), baseZeros...)
			bigQ := append([]byte(nil), baseText...)
			for _, n := range []int{1024, 4096, 16384, 65535, 65536} {
				if got, want := tr.digit(bigD[:n]), DigitSpanSWAR(bigD[:n]); got != want {
					t.Fatalf("%s large all-digit len=%d: got=%d want=%d", tr.name, n, got, want)
				}
				if got, want := tr.zero(bigZ[:n]), ZeroSpanSWAR(bigZ[:n]); got != want {
					t.Fatalf("%s large all-zero len=%d: got=%d want=%d", tr.name, n, got, want)
				}
				if got, want := tr.jsonQuote(bigQ[:n]), JSONQuoteSpanSWAR(bigQ[:n]); got != want {
					t.Fatalf("%s large all-safe len=%d: got=%d want=%d", tr.name, n, got, want)
				}
				if got, want := tr.trailZero(bigZ[:n]), TrailingZeroSpanSWAR(bigZ[:n]); got != want {
					t.Fatalf("%s large all-trailing-zero len=%d: got=%d want=%d", tr.name, n, got, want)
				}
			}

			rng := rand.New(rand.NewPCG(20261210, 2))
			for range 400 {
				n := 1 + rng.IntN(maxLen)
				pos := rng.IntN(n)
				bad := byte(rng.IntN(256))
				orig := bigD[pos]
				bigD[pos] = bad
				if got, want := tr.digit(bigD[:n]), DigitSpanSWAR(bigD[:n]); got != want {
					t.Fatalf("%s random DigitSpan len=%d pos=%d byte=0x%02x: got=%d want=%d", tr.name, n, pos, bad, got, want)
				}
				bigD[pos] = orig

				bigZ[pos] = bad
				if got, want := tr.zero(bigZ[:n]), ZeroSpanSWAR(bigZ[:n]); got != want {
					t.Fatalf("%s random ZeroSpan len=%d pos=%d byte=0x%02x: got=%d want=%d", tr.name, n, pos, bad, got, want)
				}
				if got, want := tr.trailZero(bigZ[:n]), TrailingZeroSpanSWAR(bigZ[:n]); got != want {
					t.Fatalf("%s random TrailingZeroSpan len=%d pos=%d byte=0x%02x: got=%d want=%d", tr.name, n, pos, bad, got, want)
				}
				bigZ[pos] = '0'

				origQ := bigQ[pos]
				bigQ[pos] = bad
				if got, want := tr.jsonQuote(bigQ[:n]), JSONQuoteSpanSWAR(bigQ[:n]); got != want {
					t.Fatalf("%s random JSONQuoteSpan len=%d pos=%d byte=0x%02x: got=%d want=%d", tr.name, n, pos, bad, got, want)
				}
				bigQ[pos] = origQ
			}
		})
	}
}

func TestAMD64ParseFormatTiersMatchSWAR(t *testing.T) {
	t.Parallel()
	t.Run("Parse16DigitsAVX", func(t *testing.T) {
		t.Parallel()
		if !HasAVX() {
			t.Skip("CPU does not support AVX")
		}
		testParse16Tier(t, "avx", Parse16DigitsAVX)
	})
	t.Run("Parse16DigitsAVX2", func(t *testing.T) {
		t.Parallel()
		if !HasAVX2() {
			t.Skip("CPU does not support AVX2")
		}
		testParse16Tier(t, "avx2", Parse16DigitsAVX2)
	})
	t.Run("Parse32DigitsAVX2", func(t *testing.T) {
		t.Parallel()
		if !HasAVX2() {
			t.Skip("CPU does not support AVX2")
		}
		base := []byte("01234567890123459876543210987654")
		for pos := range 32 {
			orig := base[pos]
			for b := range 256 {
				base[pos] = byte(b)
				gHi, gLo, gOK := Parse32DigitsAVX2(base)
				wHi, wLo, wOK := Parse32DigitsSWAR(base)
				if gOK != wOK || gHi != wHi || gLo != wLo {
					t.Fatalf("avx2 Parse32Digits pos=%d byte=0x%02x: got=(%d,%d,%v) want=(%d,%d,%v)", pos, b, gHi, gLo, gOK, wHi, wLo, wOK)
				}
			}
			base[pos] = orig
		}
		rng := rand.New(rand.NewPCG(20261211, 10))
		var buf [32]byte
		for range 5000 {
			a0 := format16DigitsRef(rng.Uint64N(10_000_000_000_000_000))
			a1 := format16DigitsRef(rng.Uint64N(10_000_000_000_000_000))
			copy(buf[:16], a0[:])
			copy(buf[16:], a1[:])
			gHi, gLo, gOK := Parse32DigitsAVX2(buf[:])
			wHi, wLo, wOK := Parse32DigitsSWAR(buf[:])
			if gOK != wOK || gHi != wHi || gLo != wLo {
				t.Fatalf("avx2 random Parse32Digits: got=(%d,%d,%v) want=(%d,%d,%v)", gHi, gLo, gOK, wHi, wLo, wOK)
			}
		}
	})
	t.Run("Format16DigitsAVX2", func(t *testing.T) {
		t.Parallel()
		if !HasAVX2() {
			t.Skip("CPU does not support AVX2")
		}
		var dstAVX2, dstSWAR [16]byte
		for _, v := range []uint64{0, 1, 9, 10, 99, 100, 9999, 10000, 99_999_999, 100_000_000, 9_999_999_999_999_999} {
			Format16DigitsAVX2(dstAVX2[:], v)
			Format16DigitsSWAR(dstSWAR[:], v)
			if dstAVX2 != dstSWAR {
				t.Fatalf("avx2 Format16Digits(%d) = %q, want %q", v, dstAVX2, dstSWAR)
			}
		}
		rng := rand.New(rand.NewPCG(20261211, 11))
		for range 50000 {
			v := rng.Uint64N(10_000_000_000_000_000)
			Format16DigitsAVX2(dstAVX2[:], v)
			Format16DigitsSWAR(dstSWAR[:], v)
			if dstAVX2 != dstSWAR {
				t.Fatalf("avx2 random Format16Digits(%d) = %q, want %q", v, dstAVX2, dstSWAR)
			}
		}
	})
}

func testParse16Tier(t *testing.T, name string, fn func([]byte) (uint64, bool)) {
	t.Helper()
	base := []byte("0123456789012345")
	for pos := range 16 {
		orig := base[pos]
		for b := range 256 {
			base[pos] = byte(b)
			gV, gOK := fn(base)
			wV, wOK := Parse16DigitsSWAR(base)
			if gOK != wOK || gV != wV {
				t.Fatalf("%s Parse16Digits pos=%d byte=0x%02x: got=(%d,%v) want=(%d,%v)", name, pos, b, gV, gOK, wV, wOK)
			}
		}
		base[pos] = orig
	}
	rng := rand.New(rand.NewPCG(20261211, 9))
	for range 5000 {
		arr := format16DigitsRef(rng.Uint64N(10_000_000_000_000_000))
		gV, gOK := fn(arr[:])
		wV, wOK := Parse16DigitsSWAR(arr[:])
		if gOK != wOK || gV != wV {
			t.Fatalf("%s random Parse16Digits(%q): got=(%d,%v) want=(%d,%v)", name, arr, gV, gOK, wV, wOK)
		}
	}
}
