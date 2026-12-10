// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func TestContextPresetsBuildersAndMustNewContext(t *testing.T) {
	t.Parallel()

	d32 := Decimal32()
	if g, ok := d32.ExponentGuards(); d32.Precision() != 7 || d32.Rounding() != TiesToEven || !ok || g.Emin != -95 || g.Emax != 96 {
		t.Fatalf("Decimal32 mismatch: %+v", d32.Spec())
	}
	d64 := Decimal64()
	if g, ok := d64.ExponentGuards(); d64.Precision() != 16 || !ok || g.Emin != -383 || g.Emax != 384 {
		t.Fatalf("Decimal64 mismatch: %+v", d64.Spec())
	}
	d128 := Decimal128()
	if g, ok := d128.ExponentGuards(); d128.Precision() != 34 || !ok || g.Emin != -6143 || g.Emax != 6144 {
		t.Fatalf("Decimal128 mismatch: %+v", d128.Spec())
	}
	ex := ExactContext()
	if _, ok := ex.ExponentGuards(); ex.Precision() != 0 || ex.Rounding() != TiesToEven || ok {
		t.Fatalf("ExactContext mismatch: %+v", ex.Spec())
	}
	if _, _, err := ex.Div(One(), MustParse("3")); !errors.Is(err, ErrInexact) {
		t.Fatalf("ExactContext.Div(1, 3) = %v, want ErrInexact", err)
	}
	if got, _, err := ex.Sqrt(New(9, 0)); err != nil || !got.Equal(New(3, 0)) {
		t.Fatalf("ExactContext.Sqrt(9) = (%v, %v), want 3", got, err)
	}

	// Fluent builders return independent immutable copies.
	custom, err := Decimal64().WithPrecision(10)
	if err != nil {
		t.Fatal(err)
	}
	if custom, err = custom.WithRounding(TiesAwayFromZero); err != nil {
		t.Fatal(err)
	}
	if custom, err = custom.WithGuards(ExponentGuards{Emin: -50, Emax: 50}); err != nil {
		t.Fatal(err)
	}
	if custom, err = custom.WithTraps(Overflow | Underflow); err != nil {
		t.Fatal(err)
	}
	custom = custom.WithBudget(Budget{MaxDigits: 64, MaxWork: 500})
	if custom.Precision() != 10 || custom.Rounding() != TiesAwayFromZero || custom.Traps() != Overflow|Underflow {
		t.Fatalf("fluent builders failed: %+v", custom.Spec())
	}
	if g, ok := custom.ExponentGuards(); !ok || g.Emin != -50 || g.Emax != 50 {
		t.Fatalf("WithGuards failed: %+v (%v)", g, ok)
	}
	if b := custom.Budget(); b.MaxDigits != 64 || b.MaxWork != 500 {
		t.Fatalf("WithBudget failed: %+v", b)
	}
	// Original preset is untouched.
	if d64.Precision() != 16 || d64.Budget() != (Budget{}) {
		t.Fatal("preset mutated by fluent builders")
	}

	// MustNewContext succeeds on valid config and panics on invalid config.
	_ = MustNewContext(ContextConfig{Precision: 12, Rounding: TowardZero})
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		_ = MustNewContext(ContextConfig{Precision: 0, Guards: &ExponentGuards{Emin: -5, Emax: 5}})
	}()
	if !panicked {
		t.Fatal("MustNewContext did not panic on invalid config")
	}

	// BudgetContext creates an exact-precision context with the given Budget.
	bc := BudgetContext(Budget{MaxOutputBytes: 4})
	if _, err := bc.Text(MustParse("12345")); !errors.Is(err, ErrInsufficientStorage) {
		t.Fatalf("BudgetContext.Text err = %v, want ErrInsufficientStorage", err)
	}
}

func TestDoSSafeErrorTruncationAndMemoryBound(t *testing.T) {
	// Not parallel: uses coldAllocatedWithin (runtime.ReadMemStats).
	const fourMiB = 4 << 20
	malformedText := strings.Repeat("9", fourMiB) + "!"
	malformedJSON := append(append([]byte{'"'}, []byte(strings.Repeat("1", fourMiB))...), 'x', '"')

	var textErr error
	textAlloc := coldAllocatedWithin(func() {
		_, textErr = Parse(malformedText)
	}, 256)
	var decErr *Error
	if !errors.Is(textErr, ErrConversionSyntax) || !errors.As(textErr, &decErr) {
		t.Fatalf("Parse(4MiB malformed) = %v, want *Error ErrConversionSyntax", textErr)
	}
	if textAlloc >= 256 {
		t.Fatalf("Parse(4MiB malformed) allocated %d bytes, want < 256", textAlloc)
	}
	if len(decErr.Input) > 96 || !strings.Contains(decErr.Input, "... (") {
		t.Fatalf("Error.Input not truncated: len=%d val=%q", len(decErr.Input), decErr.Input)
	}
	if len(decErr.Error()) > 160 {
		t.Fatalf("Error.Error() unbounded: len=%d val=%q", len(decErr.Error()), decErr.Error())
	}

	var jsonErr error
	jsonAlloc := coldAllocatedWithin(func() {
		_, jsonErr = ExactContext().ParseJSON(malformedJSON)
	}, 256)
	if !errors.Is(jsonErr, ErrConversionSyntax) || !errors.As(jsonErr, &decErr) {
		t.Fatalf("ParseJSON(4MiB malformed) = %v, want *Error ErrConversionSyntax", jsonErr)
	}
	if jsonAlloc >= 256 {
		t.Fatalf("ParseJSON(4MiB malformed) allocated %d bytes, want < 256", jsonAlloc)
	}
	if len(decErr.Input) > 96 || !strings.Contains(decErr.Input, "... (") {
		t.Fatalf("JSON Error.Input not truncated: len=%d val=%q", len(decErr.Input), decErr.Input)
	}

	// Byte-slice Parse must also truncate without copying 4 MiB.
	malformedBytes := []byte(malformedText)
	var bytesErr error
	bytesAlloc := coldAllocatedWithin(func() {
		_, bytesErr = Parse(malformedBytes)
	}, 256)
	if !errors.Is(bytesErr, ErrConversionSyntax) || bytesAlloc >= 256 {
		t.Fatalf("Parse([]byte 4MiB malformed): err=%v alloc=%d", bytesErr, bytesAlloc)
	}
}

func TestErrorResourceAndLimitAcrossAllBudgetAxes(t *testing.T) {
	t.Parallel()

	bigVal := MustParse(strings.Repeat("9", 60))
	cases := []struct {
		name      string
		wantAxis  BudgetAxis
		wantLimit uint64
		run       func() error
	}{
		{
			name:      "AxisInputBytes",
			wantAxis:  AxisInputBytes,
			wantLimit: 4,
			run: func() error {
				_, _, err := ParseContext(BudgetContext(Budget{MaxInputBytes: 4}), "12345")
				return err
			},
		},
		{
			name:      "AxisInputDigits",
			wantAxis:  AxisInputDigits,
			wantLimit: 5,
			run: func() error {
				_, err := BudgetContext(Budget{MaxInputDigits: 5}).Compose(0, false, []byte{0x01, 0x00, 0x00, 0x00}, 0)
				return err
			},
		},
		{
			name:      "AxisDigits",
			wantAxis:  AxisDigits,
			wantLimit: 3,
			run: func() error {
				_, _, err := BudgetContext(Budget{MaxDigits: 3}).Add(New(999, 0), One())
				return err
			},
		},
		{
			name:      "AxisOutputBytes",
			wantAxis:  AxisOutputBytes,
			wantLimit: 3,
			run: func() error {
				_, err := BudgetContext(Budget{MaxOutputBytes: 3}).Text(New(12345, 0))
				return err
			},
		},
		{
			name:      "AxisAllocBytes",
			wantAxis:  AxisAllocBytes,
			wantLimit: 16,
			run: func() error {
				_, _, err := BudgetContext(Budget{MaxAllocBytes: 16}).Add(bigVal, One())
				return err
			},
		},
		{
			name:      "AxisWork",
			wantAxis:  AxisWork,
			wantLimit: 2,
			run: func() error {
				_, _, err := BudgetContext(Budget{MaxWork: 2}).Add(bigVal, bigVal)
				return err
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			var decErr *Error
			if !errors.Is(err, ErrInsufficientStorage) || !errors.As(err, &decErr) {
				t.Fatalf("%s: got %v, want *Error ErrInsufficientStorage", tc.name, err)
			}
			if decErr.Resource != tc.wantAxis || decErr.Limit != tc.wantLimit {
				t.Fatalf("%s: got Resource=%v Limit=%d, want Resource=%v Limit=%d",
					tc.name, decErr.Resource, decErr.Limit, tc.wantAxis, tc.wantLimit)
			}
		})
	}
}

func TestWave2ErgonomicAPIs(t *testing.T) {
	t.Parallel()

	// Round(places, mode) and Context.Round(d, places).
	d := MustParse("1234.567")
	for _, tc := range []struct {
		places int32
		mode   RoundingMode
		want   string
	}{
		{2, TiesToEven, "1234.57"},
		{0, TiesToEven, "1235"},
		{-1, TiesToEven, "1.23E+3"},
		{-2, TiesAwayFromZero, "1.2E+3"},
		{4, TiesToEven, "1234.5670"},
	} {
		got, err := d.Round(tc.places, tc.mode)
		if err != nil || got.String() != tc.want {
			t.Fatalf("d.Round(%d, %v) = (%v, %v), want %s", tc.places, tc.mode, got, err, tc.want)
		}
		gotCtx, _, err := (Context{rounding: tc.mode}).Round(d, tc.places)
		if err != nil || !sameRepresentation(got, gotCtx) {
			t.Fatalf("Context.Round(%d, %v) = (%v, %v), want %v", tc.places, tc.mode, gotCtx, err, got)
		}
	}
	if _, err := d.Round(math.MinInt32, TiesToEven); !errors.Is(err, ErrExponentRange) {
		t.Fatalf("d.Round(MinInt32) err = %v, want ErrExponentRange", err)
	}
	if _, _, err := Decimal64().Round(d, math.MinInt32); !errors.Is(err, ErrExponentRange) {
		t.Fatalf("Context.Round(MinInt32) err = %v, want ErrExponentRange", err)
	}

	// Generic FromInt and FromUint across all Go integer kinds and named types.
	type myInt int32
	type myUint uint16
	if FromInt(int(-42)).String() != "-42" ||
		FromInt(int8(-128)).String() != "-128" ||
		FromInt(int16(32767)).String() != "32767" ||
		FromInt(int32(-100000)).String() != "-100000" ||
		FromInt(int64(math.MinInt64)).String() != "-9223372036854775808" ||
		FromInt(myInt(77)).String() != "77" {
		t.Fatal("FromInt mismatch")
	}
	if FromUint(uint(42)).String() != "42" ||
		FromUint(uint8(255)).String() != "255" ||
		FromUint(uint16(65535)).String() != "65535" ||
		FromUint(uint32(100000)).String() != "100000" ||
		FromUint(uint64(math.MaxUint64)).String() != "18446744073709551615" ||
		FromUint(uintptr(1234)).String() != "1234" ||
		FromUint(myUint(9)).String() != "9" {
		t.Fatal("FromUint mismatch")
	}

	// IsPositive, IsNegative, IsInteger.
	if Zero().IsPositive() || Zero().IsNegative() || !Zero().IsInteger() {
		t.Fatal("Zero predicate mismatch")
	}
	if !One().IsPositive() || One().IsNegative() || !One().IsInteger() {
		t.Fatal("One predicate mismatch")
	}
	neg := MustParse("-3.5")
	if neg.IsPositive() || !neg.IsNegative() || neg.IsInteger() {
		t.Fatal("-3.5 predicate mismatch")
	}
	// IsInteger across 1-word, 2-word, slow-band, and extreme exponents.
	integerChecks := []struct {
		lit  string
		want bool
	}{
		{"0.000", true},
		{"42", true},
		{"42.000", true},
		{"42.001", false},
		{"1E+100000", true},
		{"1E-100000", false},
		{"1000000000000000000000.000000", true},                    // 2-word inline exact integer
		{"1000000000000000000000.000001", false},                   // 2-word inline fractional
		{strings.Repeat("5", 50) + "0000000000E-10", true},         // slow-band exact integer
		{strings.Repeat("5", 50) + "0000000001E-10", false},        // slow-band fractional
		{strings.Repeat("9", 45) + "000000000000000000E-18", true}, // slow-band 2-limb trailing zeros
	}
	for _, tc := range integerChecks {
		v := MustParse(tc.lit)
		if got := v.IsInteger(); got != tc.want {
			t.Fatalf("IsInteger(%s) = %v, want %v", tc.lit, got, tc.want)
		}
	}

	// Clamp.
	lo, hi := MustParse("0"), MustParse("100")
	if got := MustParse("-5").Clamp(lo, hi); !got.Equal(lo) {
		t.Fatalf("Clamp(-5) = %v, want 0", got)
	}
	if got := MustParse("50").Clamp(lo, hi); !got.Equal(MustParse("50")) {
		t.Fatalf("Clamp(50) = %v, want 50", got)
	}
	if got := MustParse("150").Clamp(lo, hi); !got.Equal(hi) {
		t.Fatalf("Clamp(150) = %v, want 100", got)
	}
	// Swapped min/max still returns value within [min(a,b), max(a,b)].
	if got := MustParse("150").Clamp(hi, lo); !got.Equal(hi) {
		t.Fatalf("Clamp swapped bounds(150) = %v, want 100", got)
	}

	// NullOf.
	n := NullOf(MustParse("19.99"))
	if !n.Valid || n.Decimal.String() != "19.99" {
		t.Fatalf("NullOf = %+v", n)
	}

	// Conditions.{Has, IsExact, Trappable}.
	var c Conditions
	if !c.IsExact() || c.Has(Inexact) || c.Trappable() != 0 {
		t.Fatalf("zero Conditions mismatch: %v", c)
	}
	c = Inexact | Rounded | Increased | Overflow
	if c.IsExact() || !c.Has(Inexact|Overflow) || c.Has(Inexact|Underflow) {
		t.Fatalf("Conditions.Has/IsExact mismatch: %v", c)
	}
	if got := c.Trappable(); got != Inexact|Rounded|Overflow {
		t.Fatalf("Conditions.Trappable = %v, want Inexact|Rounded|Overflow", got)
	}
}
