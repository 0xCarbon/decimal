// SPDX-License-Identifier: Apache-2.0

package testutil

import (
	"bytes"
	"math/big"
	"testing"
)

func TestOracleHelpers(t *testing.T) {
	t.Parallel()
	if got := Pow10Big(0).String(); got != "1" {
		t.Fatalf("Pow10Big(0) = %s", got)
	}
	if got := Pow10Big(18).String(); got != "1000000000000000000" {
		t.Fatalf("Pow10Big(18) = %s", got)
	}

	r := RatFromDecimalParts(big.NewInt(125), -2)
	if r.RatString() != "5/4" {
		t.Fatalf("RatFromDecimalParts(125, -2) = %s, want 5/4", r.RatString())
	}
	if !TerminatesInBase10(r) {
		t.Fatal("5/4 should terminate in base 10")
	}
	if TerminatesInBase10(big.NewRat(1, 3)) {
		t.Fatal("1/3 should not terminate in base 10")
	}
	if r2, ok := RatFromDecimalString("-1.25E+2"); !ok || r2.RatString() != "-125" {
		t.Fatalf("RatFromDecimalString(-1.25E+2) = (%v, %v)", r2, ok)
	}
	if got := DecimalDigitsBig(big.NewInt(0)); got != 1 {
		t.Fatalf("DecimalDigitsBig(0) = %d, want 1", got)
	}
	if got := DecimalDigitsBig(big.NewInt(-9999)); got != 4 {
		t.Fatalf("DecimalDigitsBig(-9999) = %d, want 4", got)
	}

	tw, ok := TwosComplementBytes(big.NewInt(-1), 2)
	if !ok || !bytes.Equal(tw, []byte{0xFF, 0xFF}) {
		t.Fatalf("TwosComplementBytes(-1, 2) = (%x, %v)", tw, ok)
	}
	if _, ok := TwosComplementBytes(big.NewInt(128), 1); ok {
		t.Fatal("TwosComplementBytes(128, 1) unexpectedly fit")
	}

	// Test all 8 rounding modes on 2.5 and -2.5.
	halfPos := big.NewRat(5, 2)
	halfNeg := big.NewRat(-5, 2)
	wantPos := []int64{2, 3, 2, 2, 3, 3, 2}
	wantNeg := []int64{-2, -3, -2, -2, -3, -2, -3}
	for mode := uint8(0); mode < ModeExact; mode++ {
		gp, ex, ok := RoundRatToInt(halfPos, mode)
		if !ok || ex || gp.Int64() != wantPos[mode] {
			t.Fatalf("RoundRatToInt(2.5, mode=%d) = (%v, exact=%v, ok=%v), want %d", mode, gp, ex, ok, wantPos[mode])
		}
		gn, ex, ok := RoundRatToInt(halfNeg, mode)
		if !ok || ex || gn.Int64() != wantNeg[mode] {
			t.Fatalf("RoundRatToInt(-2.5, mode=%d) = (%v, exact=%v, ok=%v), want %d", mode, gn, ex, ok, wantNeg[mode])
		}
	}
	if _, _, ok := RoundRatToInt(halfPos, ModeExact); ok {
		t.Fatal("ModeExact accepted non-integer 2.5")
	}
	if g, ex, ok := RoundRatToInt(big.NewRat(6, 2), ModeExact); !ok || !ex || g.Int64() != 3 {
		t.Fatalf("ModeExact(3) = (%v, %v, %v)", g, ex, ok)
	}

	if got := FormatFixedBig(big.NewInt(-5), 3); got != "-0.005" {
		t.Fatalf("FormatFixedBig(-5, 3) = %q, want -0.005", got)
	}
	if got := FormatFixedBig(big.NewInt(12345), 2); got != "123.45" {
		t.Fatalf("FormatFixedBig(12345, 2) = %q, want 123.45", got)
	}
}

func TestVectors(t *testing.T) {
	t.Parallel()
	b := BoundaryDecimalStrings()
	if len(b) < 15 {
		t.Fatalf("expected at least 15 boundary strings, got %d", len(b))
	}
	for _, s := range b {
		if _, ok := RatFromDecimalString(s); !ok {
			t.Fatalf("boundary string %q failed RatFromDecimalString", s)
		}
	}

	r1 := RandomDecimalStrings(42, 50, 40)
	r2 := RandomDecimalStrings(42, 50, 40)
	if len(r1) != 50 {
		t.Fatalf("len(r1) = %d, want 50", len(r1))
	}
	for i := range r1 {
		if r1[i] != r2[i] {
			t.Fatalf("RandomDecimalStrings not deterministic at %d: %q vs %q", i, r1[i], r2[i])
		}
		if _, ok := RatFromDecimalString(r1[i]); !ok {
			t.Fatalf("generated string %q failed RatFromDecimalString", r1[i])
		}
	}
}
