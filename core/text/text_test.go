// SPDX-License-Identifier: Apache-2.0

package text_test

import (
	"fmt"
	"math"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/text"
)

func TestDigitSpanExhaustiveAllBytesAndLanes(t *testing.T) {
	t.Parallel()
	// Verify every byte 0..255 in every lane 0..15 for both []byte and string.
	for lane := range 16 {
		buf := []byte(strings.Repeat("5", 16))
		for b := range 256 {
			buf[lane] = byte(b)
			isDigit := b >= '0' && b <= '9'
			want := lane
			if isDigit {
				want = 16
			}
			if got := text.DigitSpan(buf); got != want {
				t.Fatalf("DigitSpan([]byte) lane=%d byte=0x%02x: got %d, want %d", lane, b, got, want)
			}
			if got := text.DigitSpan(string(buf)); got != want {
				t.Fatalf("DigitSpan(string) lane=%d byte=0x%02x: got %d, want %d", lane, b, got, want)
			}
			if lane < 8 {
				w := text.Load64(buf[:8])
				if got := text.IsEightDigits(w); got != isDigit {
					t.Fatalf("IsEightDigits lane=%d byte=0x%02x: got %v, want %v", lane, b, got, isDigit)
				}
			}
		}
	}
	if !text.ValidDigits("") || !text.ValidDigits("01234567890123456789") || text.ValidDigits("12345678a") {
		t.Fatal("ValidDigits failed")
	}
}

func TestZeroSpan(t *testing.T) {
	t.Parallel()
	for n := range 35 {
		s := strings.Repeat("0", n) + "1000"
		if got := text.ZeroSpan(s); got != n {
			t.Fatalf("ZeroSpan(string, %d) = %d", n, got)
		}
		if got := text.ZeroSpan([]byte(s)); got != n {
			t.Fatalf("ZeroSpan([]byte, %d) = %d", n, got)
		}
		allZero := strings.Repeat("0", n)
		if got := text.ZeroSpan(allZero); got != n {
			t.Fatalf("ZeroSpan(all zeros %d) = %d", n, got)
		}
	}
}

func TestPackAndParseEightDigits(t *testing.T) {
	t.Parallel()
	cases := []uint32{0, 1, 9, 10, 99, 100, 1234, 9999, 10000, 12345678, 87654321, 99999999}
	var buf [8]byte
	for _, v := range cases {
		text.PutEightDigits(buf[:], v)
		want := fmt.Sprintf("%08d", v)
		if string(buf[:]) != want {
			t.Fatalf("PutEightDigits(%d) = %q, want %q", v, buf[:], want)
		}
		w := text.Load64(buf[:])
		if !text.IsEightDigits(w) {
			t.Fatalf("IsEightDigits(%q) = false", buf[:])
		}
		if got := text.ParseEightDigits(w); got != v {
			t.Fatalf("ParseEightDigits(%q) = %d, want %d", buf[:], got, v)
		}
	}
}

func TestScanDecimal(t *testing.T) {
	t.Parallel()
	type tc struct {
		in     string
		status text.ScanStatus
		intg   string
		frac   string
		exp    int64
		neg    bool
	}
	cases := []tc{
		{"0", text.ScanOK, "0", "", 0, false},
		{"-123.45", text.ScanOK, "123", "45", -2, true},
		{"+.5e+3", text.ScanOK, "", "5", 2, false},
		{"12.", text.ScanOK, "12", "", 0, false},
		{"1.2E+2147483648", text.ScanOK, "1", "2", math.MaxInt32, false},
		{"1E+2147483648", text.ScanRange, "1", "", math.MaxInt32 + 1, false},
		{"1E-9999999999999999999999999", text.ScanRange, "1", "", -text.ScanSaturation, false},
		{"1E+9999999999999999999999999", text.ScanRange, "1", "", text.ScanSaturation, false},
		{"", text.ScanSyntax, "", "", 0, false},
		{".", text.ScanSyntax, "", "", 0, false},
		{"+", text.ScanSyntax, "", "", 0, false},
		{"1e", text.ScanSyntax, "", "", 0, false},
		{"1e+", text.ScanSyntax, "", "", 0, false},
		{"1e1a", text.ScanSyntax, "", "", 0, false},
		{" 1", text.ScanSyntax, "", "", 0, false},
	}
	for _, c := range cases {
		p, st := text.ScanDecimal(c.in)
		if st != c.status {
			t.Fatalf("ScanDecimal(%q) status = %v, want %v", c.in, st, c.status)
		}
		if st != text.ScanSyntax {
			if p.Integral != c.intg || p.Fraction != c.frac || p.Exponent != c.exp || p.Negative != c.neg {
				t.Fatalf("ScanDecimal(%q) = %+v, want intg=%q frac=%q exp=%d neg=%v",
					c.in, p, c.intg, c.frac, c.exp, c.neg)
			}
		}
		pb, stb := text.ScanDecimal([]byte(c.in))
		if stb != st || string(pb.Integral) != p.Integral || string(pb.Fraction) != p.Fraction || pb.Exponent != p.Exponent || pb.Negative != p.Negative {
			t.Fatalf("ScanDecimal([]byte(%q)) mismatch", c.in)
		}
	}
}

func TestParsePrefix(t *testing.T) {
	// Verify zero allocations on ParsePrefix before marking parallel.
	sample := "12345678901234567890.123456e-4,next"
	sampleBytes := []byte(sample)
	if allocs := testing.AllocsPerRun(50, func() {
		_, n, st := text.ParsePrefix(sample)
		if n != 30 || st != text.ScanOK {
			t.Fatalf("unexpected (%d, %v)", n, st)
		}
	}); allocs != 0 {
		t.Fatalf("ParsePrefix(string) allocs = %v, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		_, n, st := text.ParsePrefix(sampleBytes)
		if n != 30 || st != text.ScanOK {
			t.Fatalf("unexpected (%d, %v)", n, st)
		}
	}); allocs != 0 {
		t.Fatalf("ParsePrefix([]byte) allocs = %v, want 0", allocs)
	}
	t.Parallel()
	type tc struct {
		in       string
		consumed int
		status   text.ScanStatus
		intg     string
		frac     string
		exp      int64
		neg      bool
	}
	cases := []tc{
		// Exact literals (whole input consumed).
		{"0", 1, text.ScanOK, "0", "", 0, false},
		{"-123.45", 7, text.ScanOK, "123", "45", -2, true},
		{"+.5e+3", 6, text.ScanOK, "", "5", 2, false},
		{"12.", 3, text.ScanOK, "12", "", 0, false},
		{"1.2E+2147483648", 15, text.ScanOK, "1", "2", math.MaxInt32, false},
		// Trailing delimiters and non-numeric text (CSV/FIX/log streaming).
		{"12.34foo", 5, text.ScanOK, "12", "34", -2, false},
		{"12.34,56.78", 5, text.ScanOK, "12", "34", -2, false},
		{"12.34e+2,next", 8, text.ScanOK, "12", "34", 0, false},
		{"-0.005E-3\x0135=D", 9, text.ScanOK, "0", "005", -6, true},
		{"12.34e+2e3", 8, text.ScanOK, "12", "34", 0, false},
		{"12.foo", 3, text.ScanOK, "12", "", 0, false},
		{"12.e2,x", 5, text.ScanOK, "12", "", 2, false},
		{".5xyz", 2, text.ScanOK, "", "5", -1, false},
		{"-.5e1,z", 5, text.ScanOK, "", "5", 0, true},
		// Stray exponent markers MUST NOT be consumed.
		{"12e", 2, text.ScanOK, "12", "", 0, false},
		{"12E", 2, text.ScanOK, "12", "", 0, false},
		{"12e+", 2, text.ScanOK, "12", "", 0, false},
		{"12e-", 2, text.ScanOK, "12", "", 0, false},
		{"12e+foo", 2, text.ScanOK, "12", "", 0, false},
		{"12.34E-bar", 5, text.ScanOK, "12", "34", -2, false},
		{"12.34e.5", 5, text.ScanOK, "12", "34", -2, false},
		// Out-of-range exponents with trailing delimiters.
		{"1E+2147483648,next", 13, text.ScanRange, "1", "", math.MaxInt32 + 1, false},
		{"1E-9999999999999999999999999;end", 28, text.ScanRange, "1", "", -text.ScanSaturation, false},
		{"1E+9999999999999999999999999x", 28, text.ScanRange, "1", "", text.ScanSaturation, false},
		// Invalid leading prefixes (consumed == 0).
		{"", 0, text.ScanSyntax, "", "", 0, false},
		{".", 0, text.ScanSyntax, "", "", 0, false},
		{".foo", 0, text.ScanSyntax, "", "", 0, false},
		{"+.foo", 0, text.ScanSyntax, "", "", 0, false},
		{"-.e2", 0, text.ScanSyntax, "", "", 0, false},
		{"+", 0, text.ScanSyntax, "", "", 0, false},
		{"-", 0, text.ScanSyntax, "", "", 0, false},
		{" 1", 0, text.ScanSyntax, "", "", 0, false},
		{"foo123", 0, text.ScanSyntax, "", "", 0, false},
		{"e10", 0, text.ScanSyntax, "", "", 0, false},
		{"--1", 0, text.ScanSyntax, "", "", 0, false},
	}
	for _, c := range cases {
		p, n, st := text.ParsePrefix(c.in)
		if st != c.status || n != c.consumed {
			t.Fatalf("ParsePrefix(%q) = (consumed=%d, status=%v), want (consumed=%d, status=%v)",
				c.in, n, st, c.consumed, c.status)
		}
		if st != text.ScanSyntax {
			if p.Integral != c.intg || p.Fraction != c.frac || p.Exponent != c.exp || p.Negative != c.neg {
				t.Fatalf("ParsePrefix(%q) parts = %+v, want intg=%q frac=%q exp=%d neg=%v",
					c.in, p, c.intg, c.frac, c.exp, c.neg)
			}
			// Every consumed prefix must match ScanDecimal on s[:consumed].
			sp, sst := text.ScanDecimal(c.in[:n])
			if sst != st || sp != p {
				t.Fatalf("ParsePrefix(%q) prefix %q disagrees with ScanDecimal: (%+v,%v) vs (%+v,%v)",
					c.in, c.in[:n], p, st, sp, sst)
			}
		}
		// Must agree identically on []byte carrier.
		pb, nb, stb := text.ParsePrefix([]byte(c.in))
		if stb != st || nb != n || string(pb.Integral) != p.Integral || string(pb.Fraction) != p.Fraction || pb.Exponent != p.Exponent || pb.Negative != p.Negative {
			t.Fatalf("ParsePrefix([]byte(%q)) mismatch: (%+v,%d,%v)", c.in, pb, nb, stb)
		}
	}
}

func TestAppendWordAndUint128(t *testing.T) {
	t.Parallel()
	words := []uint64{0, 1, 9, 10, 99, 100, 99999999, 100000000, 1234567890123456789, math.MaxUint64}
	for _, w := range words {
		got := string(text.AppendWord(nil, w))
		want := strconv.FormatUint(w, 10)
		if got != want {
			t.Fatalf("AppendWord(%d) = %q, want %q", w, got, want)
		}
	}

	u128s := []arith.Uint128{
		{Lo: 0, Hi: 0}, {Lo: 1, Hi: 0}, {Lo: math.MaxUint64, Hi: 0}, {Lo: 0, Hi: 1},
		{Lo: math.MaxUint64, Hi: 1}, {Lo: 0xfedcba9876543210, Hi: 0x0123456789abcdef},
		arith.Pow10Uint128(38),
		{Lo: math.MaxUint64, Hi: math.MaxUint64},
	}
	for _, u := range u128s {
		got := string(text.AppendUint128(nil, u))
		want := new(big.Int).SetUint64(u.Hi)
		want.Lsh(want, 64)
		want.Or(want, new(big.Int).SetUint64(u.Lo))
		if got != want.String() {
			t.Fatalf("AppendUint128(%+v) = %q, want %q", u, got, want.String())
		}
	}
}
