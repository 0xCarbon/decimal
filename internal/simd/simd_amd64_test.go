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
	}
	tiers := []tier{
		{"avx", HasAVX(), DigitSpanAVX, ZeroSpanAVX},
		{"avx2", HasAVX2(), DigitSpanAVX2, ZeroSpanAVX2},
		{"avx512", HasAVX512(), DigitSpanAVX512, ZeroSpanAVX512},
	}

	const maxLen = 65536
	baseDigits := make([]byte, maxLen)
	baseZeros := make([]byte, maxLen)
	for i := range maxLen {
		baseDigits[i] = byte('0' + i%10)
		baseZeros[i] = '0'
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
			for _, n := range []int{0, 1, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129, 255, 256, 257, 511, 512, 513, 520} {
				d := digits[:n]
				z := zeros[:n]
				if got, want := tr.digit(d), DigitSpanSWAR(d); got != want {
					t.Fatalf("%s all-digit len=%d: got=%d want=%d", tr.name, n, got, want)
				}
				if got, want := tr.zero(z), ZeroSpanSWAR(z); got != want {
					t.Fatalf("%s all-zero len=%d: got=%d want=%d", tr.name, n, got, want)
				}
				for pos := range n {
					for _, bad := range []byte{0x00, '/', ':', '1', 'x', 0x80, 0xFF} {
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
						z[pos] = '0'
					}
				}
			}

			// Large length differential up to 65536.
			bigD := append([]byte(nil), baseDigits...)
			bigZ := append([]byte(nil), baseZeros...)
			for _, n := range []int{1024, 4096, 16384, 65535, 65536} {
				if got, want := tr.digit(bigD[:n]), DigitSpanSWAR(bigD[:n]); got != want {
					t.Fatalf("%s large all-digit len=%d: got=%d want=%d", tr.name, n, got, want)
				}
				if got, want := tr.zero(bigZ[:n]), ZeroSpanSWAR(bigZ[:n]); got != want {
					t.Fatalf("%s large all-zero len=%d: got=%d want=%d", tr.name, n, got, want)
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
				bigZ[pos] = '0'
			}
		})
	}
}
