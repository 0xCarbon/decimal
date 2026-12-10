// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"strings"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/fixed"
)

func TestFixedConversionsRoundTripAndBounds(t *testing.T) {
	t.Parallel()

	// Exact Dec64 and Dec128 round-trip cases preserving cohort, sign, and extreme exponents.
	fit64 := []Decimal{
		Zero(),
		New(0, -2),
		New(0, 5),
		New(0, math.MinInt32),
		New(0, math.MaxInt32),
		One(),
		New(-1, 0),
		MustParse("123.4500"),
		MustParse("-123.4500"),
		New(math.MaxInt64, -4),
		New(math.MinInt64, 4),
		MustParse("18446744073709551615"),        // 2^64 - 1
		MustParse("-18446744073709551615E-19"),   // -(2^64 - 1) * 10^-19
		MustParse("18446744073709551615E+10000"), // large exponent
		FromUint(uint64(math.MaxUint64)),
		FromFixed64(fixed.FromParts64(math.MaxUint64, math.MinInt32, true)),
		FromFixed64(fixed.FromParts64(math.MaxUint64, math.MaxInt32, false)),
	}
	for _, d := range fit64 {
		f64, ok := ToFixed64(d)
		if !ok {
			t.Fatalf("ToFixed64(%v) = (_, false), want true", d)
		}
		back64 := FromFixed64(f64)
		if !back64.validRepresentation() {
			t.Fatalf("FromFixed64(%v) produced invalid representation", f64)
		}
		if !sameRepresentation(d, back64) {
			t.Fatalf("FromFixed64(ToFixed64(%v)) = %v (exp %d), want %v (exp %d)", d, back64, back64.Exponent(), d, d.Exponent())
		}
		if f64.String() != d.String() {
			t.Fatalf("Dec64.String() = %q, Decimal.String() = %q", f64.String(), d.String())
		}

		// Every Dec64-fitting value must also fit Dec128 with identical cohort.
		f128, ok := ToFixed128(d)
		if !ok {
			t.Fatalf("ToFixed128(%v) = (_, false), want true", d)
		}
		if f128 != f64.To128() {
			t.Fatalf("ToFixed128(%v) = %v, want %v", d, f128, f64.To128())
		}
		back128 := FromFixed128(f128)
		if !back128.validRepresentation() || !sameRepresentation(d, back128) {
			t.Fatalf("FromFixed128(ToFixed128(%v)) = %v, want %v", d, back128, d)
		}
	}

	// Values fitting Dec128 (2^64 .. 2^128-1) must fail ToFixed64 and succeed ToFixed128.
	fit128Only := []Decimal{
		MustParse("18446744073709551616"),                    // 2^64
		MustParse("-18446744073709551616E-20"),               // -2^64 * 10^-20
		MustParse("999999999999999999999999999999999999.00"), // 38 digits
		MustParse("340282366920938463463374607431768211455"), // 2^128 - 1
		MustParse("-340282366920938463463374607431768211455E-38"),
		FromFixed128(fixed.FromUint128(arith.Uint128{Lo: math.MaxUint64, Hi: math.MaxUint64}, math.MinInt32, true)),
		FromFixed128(fixed.FromUint128(arith.Uint128{Lo: 0, Hi: 1}, math.MaxInt32, false)),
	}
	for _, d := range fit128Only {
		if f64, ok := ToFixed64(d); ok || f64 != (fixed.Dec64{}) {
			t.Fatalf("ToFixed64(%v) = (%v, %t), want (zero, false)", d, f64, ok)
		}
		f128, ok := ToFixed128(d)
		if !ok {
			t.Fatalf("ToFixed128(%v) = (_, false), want true", d)
		}
		back := FromFixed128(f128)
		if !back.validRepresentation() || !sameRepresentation(d, back) {
			t.Fatalf("FromFixed128(ToFixed128(%v)) = %v, want %v", d, back, d)
		}
		if f128.String() != d.String() {
			t.Fatalf("Dec128.String() = %q, Decimal.String() = %q", f128.String(), d.String())
		}
	}

	// Slow-band values (>= 2^128) must fail both ToFixed64 and ToFixed128.
	slowVals := []Decimal{
		MustParse("340282366920938463463374607431768211456"), // 2^128
		MustParse("-340282366920938463463374607431768211456E-10"),
		MustParse(strings.Repeat("9", 100) + "E-50"),
	}
	for _, d := range slowVals {
		if f64, ok := ToFixed64(d); ok || f64 != (fixed.Dec64{}) {
			t.Fatalf("ToFixed64(slow %v) = (%v, %t), want (zero, false)", d, f64, ok)
		}
		if f128, ok := ToFixed128(d); ok || f128 != (fixed.Dec128{}) {
			t.Fatalf("ToFixed128(slow %v) = (%v, %t), want (zero, false)", d, f128, ok)
		}
	}

	// Zero with negative flag passed to fixed constructors remains unsigned on Decimal.
	negZero64 := FromFixed64(fixed.FromParts64(0, -3, true))
	if negZero64.IsNegative() || negZero64.Exponent() != -3 || !negZero64.validRepresentation() {
		t.Fatalf("FromFixed64(neg zero) = %v (neg=%t, exp=%d)", negZero64, negZero64.IsNegative(), negZero64.Exponent())
	}
	negZero128 := FromFixed128(fixed.FromUint128(arith.Uint128{}, 7, true))
	if negZero128.IsNegative() || negZero128.Exponent() != 7 || !negZero128.validRepresentation() {
		t.Fatalf("FromFixed128(neg zero) = %v (neg=%t, exp=%d)", negZero128, negZero128.IsNegative(), negZero128.Exponent())
	}
}

func TestFixedConversionsZeroAllocs(t *testing.T) {
	// Not parallel: testing.AllocsPerRun measures global heap allocations.
	d64 := MustParse("-12345678901234.56")
	d128 := MustParse("340282366920938463463374607431768211455E-18")
	dSlow := MustParse("340282366920938463463374607431768211456")
	f64 := fixed.MustParse64("-12345678901234.56")
	f128 := fixed.MustParse128("340282366920938463463374607431768211455E-18")

	var sink64 fixed.Dec64
	var sink128 fixed.Dec128
	var sinkDec Decimal
	var sinkOK bool

	cases := []struct {
		name string
		fn   func()
	}{
		{"ToFixed64/fit", func() { sink64, sinkOK = ToFixed64(d64) }},
		{"ToFixed64/overflow128", func() { sink64, sinkOK = ToFixed64(d128) }},
		{"ToFixed64/overflowSlow", func() { sink64, sinkOK = ToFixed64(dSlow) }},
		{"ToFixed128/fit", func() { sink128, sinkOK = ToFixed128(d128) }},
		{"ToFixed128/overflowSlow", func() { sink128, sinkOK = ToFixed128(dSlow) }},
		{"FromFixed64", func() { sinkDec = FromFixed64(f64) }},
		{"FromFixed128", func() { sinkDec = FromFixed128(f128) }},
	}
	for _, tc := range cases {
		allocs := testing.AllocsPerRun(100, tc.fn)
		if allocs != 0 {
			t.Errorf("%s allocated %.2f allocs/run, want 0", tc.name, allocs)
		}
	}
	_, _, _, _ = sink64, sink128, sinkDec, sinkOK
}
