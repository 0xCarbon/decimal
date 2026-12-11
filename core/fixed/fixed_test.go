// SPDX-License-Identifier: Apache-2.0

package fixed_test

import (
	"database/sql"
	"database/sql/driver"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/fixed"
	"github.com/0xCarbon/decimal/internal/testutil"
	"github.com/0xCarbon/decimal/internal/unsafeutil"
)

// Compile-time stdlib interface checks.
var (
	_ fmt.Stringer             = fixed.Dec64{}
	_ encoding.TextAppender    = fixed.Dec64{}
	_ encoding.TextMarshaler   = fixed.Dec64{}
	_ encoding.TextUnmarshaler = (*fixed.Dec64)(nil)
	_ json.Marshaler           = fixed.Dec64{}
	_ json.Unmarshaler         = (*fixed.Dec64)(nil)
	_ driver.Valuer            = fixed.Dec64{}
	_ sql.Scanner              = (*fixed.Dec64)(nil)

	_ fmt.Stringer             = fixed.Dec128{}
	_ encoding.TextAppender    = fixed.Dec128{}
	_ encoding.TextMarshaler   = fixed.Dec128{}
	_ encoding.TextUnmarshaler = (*fixed.Dec128)(nil)
	_ json.Marshaler           = fixed.Dec128{}
	_ json.Unmarshaler         = (*fixed.Dec128)(nil)
	_ driver.Valuer            = fixed.Dec128{}
	_ sql.Scanner              = (*fixed.Dec128)(nil)

	_ encoding.TextAppender    = fixed.NullDec64{}
	_ encoding.TextMarshaler   = fixed.NullDec64{}
	_ encoding.TextUnmarshaler = (*fixed.NullDec64)(nil)
	_ json.Marshaler           = fixed.NullDec64{}
	_ json.Unmarshaler         = (*fixed.NullDec64)(nil)
	_ driver.Valuer            = fixed.NullDec64{}
	_ sql.Scanner              = (*fixed.NullDec64)(nil)

	_ encoding.TextAppender    = fixed.NullDec128{}
	_ encoding.TextMarshaler   = fixed.NullDec128{}
	_ encoding.TextUnmarshaler = (*fixed.NullDec128)(nil)
	_ json.Marshaler           = fixed.NullDec128{}
	_ json.Unmarshaler         = (*fixed.NullDec128)(nil)
	_ driver.Valuer            = fixed.NullDec128{}
	_ sql.Scanner              = (*fixed.NullDec128)(nil)
)

// hasPointerFields recursively verifies whether t contains any pointer-bearing
// kind. A struct with hasPointerFields(t) == false has PtrBytes == 0 (GC noscan).
func hasPointerFields(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64,
		reflect.Complex64, reflect.Complex128:
		return false
	case reflect.Array:
		if t.Len() == 0 {
			return false
		}
		return hasPointerFields(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if hasPointerFields(t.Field(i).Type) {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func TestLayoutSizesAndNoScan(t *testing.T) {
	t.Parallel()
	nullAlign := uintptr(reflect.TypeFor[fixed.Dec64]().Align())
	cases := []struct {
		name     string
		typ      reflect.Type
		unsafeSz uintptr
		wantSize uintptr
	}{
		{"Dec64", reflect.TypeFor[fixed.Dec64](), unsafeutil.Sizeof[fixed.Dec64](), 16},
		{"Dec128", reflect.TypeFor[fixed.Dec128](), unsafeutil.Sizeof[fixed.Dec128](), 24},
		{"NullDec64", reflect.TypeFor[fixed.NullDec64](), unsafeutil.Sizeof[fixed.NullDec64](), 16 + nullAlign},
		{"NullDec128", reflect.TypeFor[fixed.NullDec128](), unsafeutil.Sizeof[fixed.NullDec128](), 24 + nullAlign},
	}
	for _, tc := range cases {
		if tc.typ.Size() != tc.wantSize || tc.unsafeSz != tc.wantSize {
			t.Errorf("sizeof(%s) = reflect:%d unsafe:%d, want %d", tc.name, tc.typ.Size(), tc.unsafeSz, tc.wantSize)
		}
		if hasPointerFields(tc.typ) {
			t.Errorf("%s contains pointer-bearing fields (must be 0-pointer noscan)", tc.name)
		}
	}
}

func TestConstructorsPartsAndConversions(t *testing.T) {
	t.Parallel()

	// Unsigned zero invariant.
	z64 := fixed.FromParts64(0, -3, true)
	mag, exp, neg := z64.Parts()
	if mag != 0 || exp != -3 || neg || !z64.IsZero() || z64.IsNegative() || z64.IsPositive() || z64.Sign() != 0 {
		t.Fatalf("zero Dec64 invariant violated: %+v", z64)
	}
	if z64.Neg() != z64 || z64.Abs() != z64 {
		t.Fatalf("zero Dec64 Neg/Abs should preserve zero: %+v", z64)
	}

	min64 := fixed.New64(math.MinInt64, -4)
	mag, exp, neg = min64.Parts()
	if mag != 1<<63 || exp != -4 || !neg || min64.Sign() != -1 || !min64.IsNegative() || min64.IsPositive() {
		t.Fatalf("New64(MinInt64, -4) mismatch: mag=%d exp=%d neg=%v", mag, exp, neg)
	}
	if abs := min64.Abs(); abs.IsNegative() || !abs.IsPositive() || abs.Sign() != 1 {
		t.Fatalf("Abs mismatch: %+v", abs)
	}
	if negBack := min64.Neg(); negBack.IsNegative() || negBack != min64.Abs() {
		t.Fatalf("Neg mismatch: %+v", negBack)
	}

	fromI := fixed.FromInt64(-42)
	if m, e, n := fromI.Parts(); m != 42 || e != 0 || !n {
		t.Fatalf("FromInt64(-42) = (%d, %d, %v)", m, e, n)
	}
	fromU := fixed.FromUint64(math.MaxUint64)
	if m, e, n := fromU.Parts(); m != math.MaxUint64 || e != 0 || n {
		t.Fatalf("FromUint64(MaxUint64) = (%d, %d, %v)", m, e, n)
	}

	// Dec64 <-> Dec128 conversions.
	w128 := min64.To128()
	w, e128, n128 := w128.Parts()
	if w != (arith.Uint128{Lo: 1 << 63}) || e128 != -4 || !n128 {
		t.Fatalf("To128 mismatch: w=%+v exp=%d neg=%v", w, e128, n128)
	}
	back64, ok := w128.To64()
	if !ok || back64 != min64 {
		t.Fatalf("To64 roundtrip mismatch: got (%+v, %v), want (%+v, true)", back64, ok, min64)
	}
	wide128 := fixed.New128(123, 456, 7, true)
	if _, ok := wide128.To64(); ok {
		t.Fatalf("To64 should return false when Hi != 0")
	}
	if wide128.Neg().IsNegative() || !wide128.Neg().IsPositive() || wide128.Sign() != -1 {
		t.Fatalf("Dec128 sign/neg mismatch")
	}

	z128 := fixed.FromUint128(arith.Uint128{}, 5, true)
	if w, e, n := z128.Parts(); !w.IsZero() || e != 5 || n || !z128.IsZero() || z128.Sign() != 0 {
		t.Fatalf("zero Dec128 invariant violated: %+v", z128)
	}

	null64 := fixed.Null64Of(fromI)
	if !null64.Valid || null64.Dec64 != fromI {
		t.Fatalf("Null64Of mismatch: %+v", null64)
	}
	null128 := fixed.Null128Of(wide128)
	if !null128.Valid || null128.Dec128 != wide128 {
		t.Fatalf("Null128Of mismatch: %+v", null128)
	}
}

func TestReduce(t *testing.T) {
	t.Parallel()

	// Dec64 Reduce.
	if got := fixed.FromParts64(0, -5, false).Reduce(); got != (fixed.Dec64{}) {
		t.Fatalf("0E-5 Reduce = %+v, want 0E0", got)
	}
	if got := fixed.New64(12000, -3).Reduce(); got != fixed.New64(12, 0) {
		t.Fatalf("12000E-3 Reduce = %v, want 12", got)
	}
	if got := fixed.FromParts64(10_000_000_000_000_000_000, -19, true).Reduce(); got != fixed.New64(-1, 0) {
		t.Fatalf("-10^19E-19 Reduce = %v, want -1", got)
	}
	// MaxInt32 exponent cap.
	nearMax := fixed.New64(1000, math.MaxInt32-1)
	if got := nearMax.Reduce(); got != fixed.New64(100, math.MaxInt32) {
		t.Fatalf("near MaxInt32 Reduce = %+v, want 100E+MaxInt32", got)
	}
	atMax := fixed.New64(1000, math.MaxInt32)
	if got := atMax.Reduce(); got != atMax {
		t.Fatalf("at MaxInt32 Reduce = %+v, want unchanged", got)
	}

	// Dec128 Reduce including 38 trailing zeros.
	if got := fixed.FromUint128(arith.Uint128{}, -9, false).Reduce(); got != (fixed.Dec128{}) {
		t.Fatalf("Dec128 0E-9 Reduce = %+v, want 0E0", got)
	}
	p38 := arith.Pow10Uint128(38)
	for mul := uint64(1); mul <= 3; mul++ {
		w, carry := p38.Mul64(mul)
		if carry != 0 {
			t.Fatalf("unexpected carry for %d*10^38", mul)
		}
		d := fixed.FromUint128(w, -38, mul == 2)
		got := d.Reduce()
		want := fixed.FromUint128(arith.Uint128{Lo: mul}, 0, mul == 2)
		if got != want {
			t.Fatalf("Reduce(%d*10^38E-38) = %+v, want %+v", mul, got, want)
		}
	}
	// Test every trailing zero count 0..38 on Dec128.
	for tz := 0; tz <= 38; tz++ {
		w := arith.Pow10Uint128(tz)
		d := fixed.FromUint128(w, -20, tz%2 == 1)
		got := d.Reduce()
		want := fixed.FromUint128(arith.Uint128{Lo: 1}, int32(-20+tz), tz%2 == 1)
		if got != want {
			t.Fatalf("Reduce(10^%d E-20) = %+v, want %+v", tz, got, want)
		}
	}
	// Exponent cap on Dec128.
	nearMax128 := fixed.FromUint128(arith.Pow10Uint128(25), math.MaxInt32-10, false)
	wantCap128 := fixed.FromUint128(arith.Pow10Uint128(15), math.MaxInt32, false)
	if got := nearMax128.Reduce(); got != wantCap128 {
		t.Fatalf("Dec128 near MaxInt32 Reduce = %+v, want %+v", got, wantCap128)
	}
}

func ratOf64(d fixed.Dec64) *big.Rat {
	mag, exp, neg := d.Parts()
	c := new(big.Int).SetUint64(mag)
	if neg {
		c.Neg(c)
	}
	return testutil.RatFromDecimalParts(c, exp)
}

func ratOf128(d fixed.Dec128) *big.Rat {
	w, exp, neg := d.Parts()
	c := new(big.Int).SetUint64(w.Hi)
	c.Lsh(c, 64)
	c.Or(c, new(big.Int).SetUint64(w.Lo))
	if neg {
		c.Neg(c)
	}
	return testutil.RatFromDecimalParts(c, exp)
}

func bigIntFitsUint64(v *big.Int) (uint64, bool) {
	a := new(big.Int).Abs(v)
	if !a.IsUint64() {
		return 0, false
	}
	return a.Uint64(), true
}

func bigIntFitsUint128(v *big.Int) (arith.Uint128, bool) {
	a := new(big.Int).Abs(v)
	if a.BitLen() > 128 {
		return arith.Uint128{}, false
	}
	lo := a.Uint64()
	hi := new(big.Int).Rsh(a, 64).Uint64()
	return arith.Uint128{Lo: lo, Hi: hi}, true
}

func scaleRatByPow10(r *big.Rat, k int64) *big.Rat {
	if k == 0 || r.Sign() == 0 {
		return new(big.Rat).Set(r)
	}
	if k > 0 {
		return new(big.Rat).Mul(r, new(big.Rat).SetInt(testutil.Pow10Big(k)))
	}
	return new(big.Rat).Quo(r, new(big.Rat).SetInt(testutil.Pow10Big(-k)))
}

func TestCompareAndEqualOracle(t *testing.T) {
	t.Parallel()
	vals64 := []fixed.Dec64{
		fixed.FromParts64(0, 0, false),
		fixed.FromParts64(0, -5, false),
		fixed.FromParts64(0, 5, false),
		fixed.New64(1, 0),
		fixed.New64(100, -2),
		fixed.New64(-1, 0),
		fixed.New64(-100, -2),
		fixed.FromParts64(math.MaxUint64, 0, false),
		fixed.FromParts64(math.MaxUint64, 0, true),
		fixed.FromParts64(2, 19, false),
		fixed.FromParts64(1, 19, false),
		fixed.FromParts64(18446744073709551615, 0, false),
		fixed.FromParts64(1844674407370955161, 1, false),
		fixed.FromParts64(1844674407370955162, 1, false),
		fixed.FromParts64(1, 100, false),
		fixed.FromParts64(1, -100, false),
		fixed.FromParts64(1, 100, true),
	}
	for _, a := range vals64 {
		ra := ratOf64(a)
		for _, b := range vals64 {
			rb := ratOf64(b)
			want := ra.Cmp(rb)
			if got := a.Compare(b); got != want {
				t.Fatalf("Dec64(%v).Compare(%v) = %d, want %d", a, b, got, want)
			}
			if got := a.Equal(b); got != (want == 0) {
				t.Fatalf("Dec64(%v).Equal(%v) = %v, want %v", a, b, got, want == 0)
			}
			a128, b128 := a.To128(), b.To128()
			if got := a128.Compare(b128); got != want {
				t.Fatalf("Dec128(%v).Compare(%v) = %d, want %d", a128, b128, got, want)
			}
			if got := a128.Equal(b128); got != (want == 0) {
				t.Fatalf("Dec128(%v).Equal(%v) = %v, want %v", a128, b128, got, want == 0)
			}
		}
	}

	// Extreme Dec128 comparison around 2^128-1 vs 3*10^38 and 4*10^38.
	max128 := fixed.New128(math.MaxUint64, math.MaxUint64, 0, false)
	c3e38 := fixed.New128(3, 0, 38, false)
	c4e38 := fixed.New128(4, 0, 38, false)
	if max128.Compare(c3e38) <= 0 || max128.Compare(c4e38) >= 0 {
		t.Fatalf("Dec128 2^128-1 compare vs 3e38/4e38 failed")
	}
	if max128.Neg().Compare(c4e38.Neg()) <= 0 || max128.Neg().Compare(c3e38.Neg()) >= 0 {
		t.Fatalf("Dec128 -(2^128-1) compare vs -3e38/-4e38 failed")
	}
	// Extreme int32 exponents (cannot use big.Rat without giant pow10, check directly).
	bigPos := fixed.New64(1, math.MaxInt32)
	bigNeg := fixed.New64(1, math.MinInt32)
	if bigPos.Compare(bigNeg) != 1 || bigNeg.Compare(bigPos) != -1 {
		t.Fatalf("extreme exponent Dec64 compare failed")
	}
	if bigPos.To128().Compare(bigNeg.To128()) != 1 {
		t.Fatalf("extreme exponent Dec128 compare failed")
	}
}

func randomDec64(rng *rand.Rand) fixed.Dec64 {
	var mag uint64
	switch rng.IntN(6) {
	case 0:
		mag = 0
	case 1:
		mag = uint64(rng.IntN(100))
	case 2:
		mag = uint64(rng.IntN(1_000_000))
	case 3:
		mag = rng.Uint64() & ((1 << 40) - 1)
	case 4:
		mag = rng.Uint64()
	case 5:
		mag = math.MaxUint64 - uint64(rng.IntN(20))
	}
	exp := int32(rng.IntN(25) - 12)
	neg := rng.IntN(2) == 1
	return fixed.FromParts64(mag, exp, neg)
}

func randomDec128(rng *rand.Rand) fixed.Dec128 {
	var w arith.Uint128
	switch rng.IntN(7) {
	case 0:
		w = arith.Uint128{}
	case 1:
		w = arith.Uint128{Lo: uint64(rng.IntN(1000))}
	case 2:
		w = arith.Uint128{Lo: rng.Uint64()}
	case 3:
		w = arith.Uint128{Lo: rng.Uint64(), Hi: uint64(rng.IntN(100))}
	case 4:
		w = arith.Uint128{Lo: rng.Uint64(), Hi: rng.Uint64()}
	case 5:
		w = arith.Uint128{Lo: math.MaxUint64 - uint64(rng.IntN(10)), Hi: math.MaxUint64}
	case 6:
		// Powers of 2*5 for terminating DivExact hits.
		p2 := uint(rng.IntN(12))
		p5 := rng.IntN(8)
		v := uint64(1) << p2
		for range p5 {
			v *= 5
		}
		w = arith.Uint128{Lo: v}
	}
	exp := int32(rng.IntN(45) - 22)
	neg := rng.IntN(2) == 1
	return fixed.FromUint128(w, exp, neg)
}

var allModes = [8]arith.RoundingMode{
	arith.TiesToEven,
	arith.TiesAwayFromZero,
	arith.TiesTowardZero,
	arith.TowardZero,
	arith.AwayFromZero,
	arith.TowardPositiveInfinity,
	arith.TowardNegativeInfinity,
	arith.Exact,
}

func TestDec64ArithmeticOracle(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(1, 2))

	// Explicit cancellation across uint64 boundary: 2E19 - 5e18*10^0 = 15e18 (fits!).
	a := fixed.New64(2, 19)
	b := fixed.New64(-5_000_000_000_000_000_000, 0)
	got, err := a.Add(b)
	if err != nil || got != fixed.FromParts64(15_000_000_000_000_000_000, 0, false) {
		t.Fatalf("2E19 + -5e18 = (%+v, %v)", got, err)
	}
	// 1E19 - 1 = 9999999999999999999 (fits!).
	got, err = fixed.New64(1, 19).Sub(fixed.New64(1, 0))
	if err != nil || got != fixed.FromParts64(9_999_999_999_999_999_999, 0, false) {
		t.Fatalf("1E19 - 1 = (%+v, %v)", got, err)
	}
	// Exponent range on Mul.
	if _, err := fixed.New64(1, math.MaxInt32).Mul(fixed.New64(1, 1)); !errors.Is(err, fixed.ErrExponentRange) {
		t.Fatalf("Mul exponent overflow = %v, want ErrExponentRange", err)
	}
	if _, err := fixed.New64(0, math.MinInt32).Mul(fixed.New64(0, -1)); !errors.Is(err, fixed.ErrExponentRange) {
		t.Fatalf("Mul zero exponent underflow = %v, want ErrExponentRange", err)
	}
	// Invalid mode & div-by-zero & 0/0.
	if _, err := fixed.New64(1, 0).Quantize(0, arith.RoundingMode(99)); !errors.Is(err, fixed.ErrInvalidOperation) {
		t.Fatalf("Quantize invalid mode = %v", err)
	}
	if _, err := fixed.New64(1, 0).Round(math.MinInt32, arith.TiesToEven); !errors.Is(err, fixed.ErrExponentRange) {
		t.Fatalf("Round(MinInt32) = %v", err)
	}
	if _, err := fixed.New64(0, 0).Div(fixed.New64(0, 0), 0, arith.TiesToEven); !errors.Is(err, fixed.ErrDivisionUndefined) {
		t.Fatalf("0/0 Div = %v", err)
	}
	if _, err := fixed.New64(5, 0).Div(fixed.New64(0, 0), 0, arith.TiesToEven); !errors.Is(err, fixed.ErrDivisionByZero) {
		t.Fatalf("5/0 Div = %v", err)
	}
	if _, err := fixed.New64(0, 0).DivExact(fixed.New64(0, 0)); !errors.Is(err, fixed.ErrDivisionUndefined) {
		t.Fatalf("0/0 DivExact = %v", err)
	}
	if _, err := fixed.New64(5, 0).DivExact(fixed.New64(0, 0)); !errors.Is(err, fixed.ErrDivisionByZero) {
		t.Fatalf("5/0 DivExact = %v", err)
	}
	if _, err := fixed.New64(1, 0).DivExact(fixed.New64(3, 0)); !errors.Is(err, fixed.ErrInexact) {
		t.Fatalf("1/3 DivExact = %v", err)
	}

	// Differential Add, Sub, Mul, Quantize, Round, Div, DivExact vs big.Rat.
	for range 600 {
		x := randomDec64(rng)
		y := randomDec64(rng)
		rx, ry := ratOf64(x), ratOf64(y)

		// Add
		wantExp := min(x.Exponent(), y.Exponent())
		sumRat := new(big.Rat).Add(rx, ry)
		sumScaled := scaleRatByPow10(sumRat, -int64(wantExp))
		if !sumScaled.IsInt() {
			t.Fatalf("internal oracle error: sum not integer at minExp")
		}
		gotSum, sumErr := x.Add(y)
		if mag, ok := bigIntFitsUint64(sumScaled.Num()); ok {
			want := fixed.FromParts64(mag, wantExp, sumScaled.Sign() < 0)
			if sumErr != nil || gotSum != want {
				t.Fatalf("Dec64 Add(%v, %v) = (%v, %v), want (%v, nil)", x, y, gotSum, sumErr, want)
			}
		} else if !errors.Is(sumErr, fixed.ErrOverflow) {
			t.Fatalf("Dec64 Add(%v, %v) = (%v, %v), want ErrOverflow", x, y, gotSum, sumErr)
		}

		// Sub
		diffRat := new(big.Rat).Sub(rx, ry)
		diffScaled := scaleRatByPow10(diffRat, -int64(wantExp))
		gotDiff, diffErr := x.Sub(y)
		if mag, ok := bigIntFitsUint64(diffScaled.Num()); ok {
			want := fixed.FromParts64(mag, wantExp, diffScaled.Sign() < 0)
			if diffErr != nil || gotDiff != want {
				t.Fatalf("Dec64 Sub(%v, %v) = (%v, %v), want (%v, nil)", x, y, gotDiff, diffErr, want)
			}
		} else if !errors.Is(diffErr, fixed.ErrOverflow) {
			t.Fatalf("Dec64 Sub(%v, %v) = (%v, %v), want ErrOverflow", x, y, gotDiff, diffErr)
		}

		// Mul
		mulExp := x.Exponent() + y.Exponent()
		prodRat := new(big.Rat).Mul(rx, ry)
		prodScaled := scaleRatByPow10(prodRat, -int64(mulExp))
		gotMul, mulErr := x.Mul(y)
		if mag, ok := bigIntFitsUint64(prodScaled.Num()); ok {
			want := fixed.FromParts64(mag, mulExp, prodScaled.Sign() < 0)
			if mulErr != nil || gotMul != want {
				t.Fatalf("Dec64 Mul(%v, %v) = (%v, %v), want (%v, nil)", x, y, gotMul, mulErr, want)
			}
		} else if !errors.Is(mulErr, fixed.ErrOverflow) {
			t.Fatalf("Dec64 Mul(%v, %v) = (%v, %v), want ErrOverflow", x, y, gotMul, mulErr)
		}

		// Quantize & Round across all 8 modes.
		targetExp := x.Exponent() + int32(rng.IntN(45)-22)
		qScaled := scaleRatByPow10(rx, -int64(targetExp))
		for _, mode := range allModes {
			rounded, _, ok := testutil.RoundRatToInt(qScaled, uint8(mode))
			gotQ, qErr := x.Quantize(targetExp, mode)
			if !ok {
				if !errors.Is(qErr, fixed.ErrInexact) {
					t.Fatalf("Dec64 Quantize(%v, %d, %v) = (%v, %v), want ErrInexact", x, targetExp, mode, gotQ, qErr)
				}
			} else if mag, fits := bigIntFitsUint64(rounded); fits {
				want := fixed.FromParts64(mag, targetExp, rounded.Sign() < 0)
				if qErr != nil || gotQ != want {
					t.Fatalf("Dec64 Quantize(%v, %d, %v) = (%v, %v), want (%v, nil)", x, targetExp, mode, gotQ, qErr, want)
				}
			} else if !errors.Is(qErr, fixed.ErrOverflow) {
				t.Fatalf("Dec64 Quantize(%v, %d, %v) = (%v, %v), want ErrOverflow", x, targetExp, mode, gotQ, qErr)
			}
			// Round(-targetExp, mode) matches Quantize(targetExp, mode).
			gotR, rErr := x.Round(-targetExp, mode)
			if gotR != gotQ || rErr != qErr {
				t.Fatalf("Dec64 Round(%v, %d, %v) = (%v, %v), Quantize = (%v, %v)", x, -targetExp, mode, gotR, rErr, gotQ, qErr)
			}
		}

		// Div across all 8 modes & DivExact when y != 0.
		if !y.IsZero() {
			divRat := new(big.Rat).Quo(rx, ry)
			divTarget := int32(rng.IntN(30) - 15)
			divScaled := scaleRatByPow10(divRat, -int64(divTarget))
			for _, mode := range allModes {
				rounded, _, ok := testutil.RoundRatToInt(divScaled, uint8(mode))
				gotD, dErr := x.Div(y, divTarget, mode)
				if !ok {
					truncQ := new(big.Int).Quo(new(big.Int).Abs(divScaled.Num()), divScaled.Denom())
					if _, fits := bigIntFitsUint64(truncQ); !fits {
						if !errors.Is(dErr, fixed.ErrOverflow) && !errors.Is(dErr, fixed.ErrInexact) {
							t.Fatalf("Dec64 Div(%v, %v, %d, %v) = (%v, %v), want ErrOverflow or ErrInexact", x, y, divTarget, mode, gotD, dErr)
						}
					} else if !errors.Is(dErr, fixed.ErrInexact) {
						t.Fatalf("Dec64 Div(%v, %v, %d, %v) = (%v, %v), want ErrInexact", x, y, divTarget, mode, gotD, dErr)
					}
				} else if mag, fits := bigIntFitsUint64(rounded); fits {
					want := fixed.FromParts64(mag, divTarget, rounded.Sign() < 0)
					if dErr != nil || gotD != want {
						t.Fatalf("Dec64 Div(%v, %v, %d, %v) = (%v, %v), want (%v, nil)", x, y, divTarget, mode, gotD, dErr, want)
					}
				} else if !errors.Is(dErr, fixed.ErrOverflow) {
					t.Fatalf("Dec64 Div(%v, %v, %d, %v) = (%v, %v), want ErrOverflow", x, y, divTarget, mode, gotD, dErr)
				}
			}

			gotEx, exErr := x.DivExact(y)
			if !testutil.TerminatesInBase10(divRat) {
				if !errors.Is(exErr, fixed.ErrInexact) {
					t.Fatalf("Dec64 DivExact(%v, %v) = (%v, %v), want ErrInexact", x, y, gotEx, exErr)
				}
			} else if exErr == nil {
				if ratOf64(gotEx).Cmp(divRat) != 0 {
					t.Fatalf("Dec64 DivExact(%v, %v) = %v, rational mismatch vs %v", x, y, gotEx, divRat)
				}
			} else if !errors.Is(exErr, fixed.ErrOverflow) {
				t.Fatalf("Dec64 DivExact(%v, %v) unexpected err: %v", x, y, exErr)
			}
		}
	}
}

func TestDec128ArithmeticOracle(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(10, 20))

	// Explicit cancellation across Uint128 boundary: 4E38 - 1E38 = 3E38 (fits!).
	a := fixed.New128(4, 0, 38, false)
	b := fixed.New128(1, 0, 38, true)
	got, err := a.Add(b)
	if err != nil || ratOf128(got).Cmp(ratOf128(fixed.New128(3, 0, 38, false))) != 0 {
		t.Fatalf("4E38 + -1E38 = (%v, %v)", got, err)
	}
	// Exact boundary: 1E38 - 1 (fits in Uint128).
	got, err = fixed.New128(1, 0, 38, false).Sub(fixed.New128(1, 0, 0, false))
	if err != nil {
		t.Fatalf("1E38 - 1 failed: %v", err)
	}
	want99, _ := fixed.Parse128("99999999999999999999999999999999999999")
	if got != want99 {
		t.Fatalf("1E38 - 1 = %v, want %v", got, want99)
	}

	// Exponent range & invalid operations.
	if _, err := fixed.New128(1, 0, math.MaxInt32, false).Mul(fixed.New128(1, 0, 1, false)); !errors.Is(err, fixed.ErrExponentRange) {
		t.Fatalf("Dec128 Mul exponent overflow = %v", err)
	}
	if _, err := fixed.New128(1, 0, 0, false).Round(math.MinInt32, arith.TiesToEven); !errors.Is(err, fixed.ErrExponentRange) {
		t.Fatalf("Dec128 Round(MinInt32) = %v", err)
	}
	if _, err := fixed.New128(0, 0, 0, false).Div(fixed.New128(0, 0, 0, false), 0, arith.TiesToEven); !errors.Is(err, fixed.ErrDivisionUndefined) {
		t.Fatalf("Dec128 0/0 Div = %v", err)
	}
	if _, err := fixed.New128(1, 0, 0, false).Div(fixed.New128(0, 0, 0, false), 0, arith.TiesToEven); !errors.Is(err, fixed.ErrDivisionByZero) {
		t.Fatalf("Dec128 1/0 Div = %v", err)
	}
	if _, err := fixed.New128(1, 0, 0, false).DivExact(fixed.New128(7, 0, 0, false)); !errors.Is(err, fixed.ErrInexact) {
		t.Fatalf("Dec128 1/7 DivExact = %v", err)
	}

	// Specific DivExact cohort tests (matching GDA / root Decimal).
	qEx, err := fixed.MustParse128("2.400").DivExact(fixed.MustParse128("2.0"))
	if err != nil || qEx.Text() != "1.20" {
		t.Fatalf("2.400 / 2.0 = (%q, %v), want 1.20", qEx.Text(), err)
	}
	qEx, err = fixed.MustParse128("1").DivExact(fixed.MustParse128("4"))
	if err != nil || qEx.Text() != "0.25" {
		t.Fatalf("1 / 4 = (%q, %v), want 0.25", qEx.Text(), err)
	}
	qEx64, err := fixed.MustParse64("2.400").DivExact(fixed.MustParse64("2.0"))
	if err != nil || qEx64.Text() != "1.20" {
		t.Fatalf("Dec64 2.400 / 2.0 = (%q, %v), want 1.20", qEx64.Text(), err)
	}

	// Test div256by128 corner cases: d.Hi with MSB set (s=0) and MSB clear (s>0),
	// and a2 == d1 inside div3by2.
	cornerDivs := [][2]fixed.Dec128{
		{fixed.New128(math.MaxUint64, math.MaxUint64, 0, false), fixed.New128(math.MaxUint64, math.MaxUint64, 0, false)},
		{fixed.New128(math.MaxUint64, math.MaxUint64, 0, false), fixed.New128(0, 1<<63, 0, false)},
		{fixed.New128(0, 1<<63, 18, false), fixed.New128(1, 1<<63, 0, false)},
		{fixed.New128(math.MaxUint64, 1<<63-1, 19, false), fixed.New128(math.MaxUint64, 1<<62, 0, false)},
		{fixed.New128(1, 1, 38, false), fixed.New128(2, 1, 0, false)},
	}
	for _, pair := range cornerDivs {
		x, y := pair[0], pair[1]
		divRat := new(big.Rat).Quo(ratOf128(x), ratOf128(y))
		for _, target := range []int32{-10, 0, 5} {
			scaled := scaleRatByPow10(divRat, -int64(target))
			for _, mode := range allModes {
				rounded, _, ok := testutil.RoundRatToInt(scaled, uint8(mode))
				gotD, dErr := x.Div(y, target, mode)
				if !ok {
					// When quotient also overflows Uint128, ErrOverflow may precede ErrInexact.
					truncQ := new(big.Int).Quo(new(big.Int).Abs(scaled.Num()), scaled.Denom())
					if _, fits := bigIntFitsUint128(truncQ); !fits {
						if !errors.Is(dErr, fixed.ErrOverflow) && !errors.Is(dErr, fixed.ErrInexact) {
							t.Fatalf("corner Div(%v, %v, %d, %v) = (%v, %v), want ErrOverflow or ErrInexact", x, y, target, mode, gotD, dErr)
						}
					} else if !errors.Is(dErr, fixed.ErrInexact) {
						t.Fatalf("corner Div(%v, %v, %d, %v) = (%v, %v), want ErrInexact", x, y, target, mode, gotD, dErr)
					}
				} else if w, fits := bigIntFitsUint128(rounded); fits {
					want := fixed.FromUint128(w, target, rounded.Sign() < 0)
					if dErr != nil || gotD != want {
						t.Fatalf("corner Div(%v, %v, %d, %v) = (%v, %v), want (%v, nil)", x, y, target, mode, gotD, dErr, want)
					}
				} else if !errors.Is(dErr, fixed.ErrOverflow) {
					t.Fatalf("corner Div(%v, %v, %d, %v) = (%v, %v), want ErrOverflow", x, y, target, mode, gotD, dErr)
				}
			}
		}
	}

	// Randomized differential testing against big.Rat.
	for range 600 {
		x := randomDec128(rng)
		y := randomDec128(rng)
		rx, ry := ratOf128(x), ratOf128(y)

		// Add
		wantExp := min(x.Exponent(), y.Exponent())
		sumScaled := scaleRatByPow10(new(big.Rat).Add(rx, ry), -int64(wantExp))
		gotSum, sumErr := x.Add(y)
		if w, ok := bigIntFitsUint128(sumScaled.Num()); ok {
			want := fixed.FromUint128(w, wantExp, sumScaled.Sign() < 0)
			if sumErr != nil || gotSum != want {
				t.Fatalf("Dec128 Add(%v, %v) = (%v, %v), want (%v, nil)", x, y, gotSum, sumErr, want)
			}
		} else if !errors.Is(sumErr, fixed.ErrOverflow) {
			t.Fatalf("Dec128 Add(%v, %v) = (%v, %v), want ErrOverflow", x, y, gotSum, sumErr)
		}

		// Sub
		diffScaled := scaleRatByPow10(new(big.Rat).Sub(rx, ry), -int64(wantExp))
		gotDiff, diffErr := x.Sub(y)
		if w, ok := bigIntFitsUint128(diffScaled.Num()); ok {
			want := fixed.FromUint128(w, wantExp, diffScaled.Sign() < 0)
			if diffErr != nil || gotDiff != want {
				t.Fatalf("Dec128 Sub(%v, %v) = (%v, %v), want (%v, nil)", x, y, gotDiff, diffErr, want)
			}
		} else if !errors.Is(diffErr, fixed.ErrOverflow) {
			t.Fatalf("Dec128 Sub(%v, %v) = (%v, %v), want ErrOverflow", x, y, gotDiff, diffErr)
		}

		// Mul
		mulExp := x.Exponent() + y.Exponent()
		prodScaled := scaleRatByPow10(new(big.Rat).Mul(rx, ry), -int64(mulExp))
		gotMul, mulErr := x.Mul(y)
		if w, ok := bigIntFitsUint128(prodScaled.Num()); ok {
			want := fixed.FromUint128(w, mulExp, prodScaled.Sign() < 0)
			if mulErr != nil || gotMul != want {
				t.Fatalf("Dec128 Mul(%v, %v) = (%v, %v), want (%v, nil)", x, y, gotMul, mulErr, want)
			}
		} else if !errors.Is(mulErr, fixed.ErrOverflow) {
			t.Fatalf("Dec128 Mul(%v, %v) = (%v, %v), want ErrOverflow", x, y, gotMul, mulErr)
		}

		// Quantize across all 8 modes (including shifts > 19 and > 38!).
		targetExp := x.Exponent() + int32(rng.IntN(85)-42)
		qScaled := scaleRatByPow10(rx, -int64(targetExp))
		for _, mode := range allModes {
			rounded, _, ok := testutil.RoundRatToInt(qScaled, uint8(mode))
			gotQ, qErr := x.Quantize(targetExp, mode)
			if !ok {
				if !errors.Is(qErr, fixed.ErrInexact) {
					t.Fatalf("Dec128 Quantize(%v, %d, %v) = (%v, %v), want ErrInexact", x, targetExp, mode, gotQ, qErr)
				}
			} else if w, fits := bigIntFitsUint128(rounded); fits {
				want := fixed.FromUint128(w, targetExp, rounded.Sign() < 0)
				if qErr != nil || gotQ != want {
					t.Fatalf("Dec128 Quantize(%v, %d, %v) = (%v, %v), want (%v, nil)", x, targetExp, mode, gotQ, qErr, want)
				}
			} else if !errors.Is(qErr, fixed.ErrOverflow) {
				t.Fatalf("Dec128 Quantize(%v, %d, %v) = (%v, %v), want ErrOverflow", x, targetExp, mode, gotQ, qErr)
			}
		}

		// Div across all 8 modes & DivExact.
		if !y.IsZero() {
			divRat := new(big.Rat).Quo(rx, ry)
			divTarget := int32(rng.IntN(50) - 25)
			divScaled := scaleRatByPow10(divRat, -int64(divTarget))
			for _, mode := range allModes {
				rounded, _, ok := testutil.RoundRatToInt(divScaled, uint8(mode))
				gotD, dErr := x.Div(y, divTarget, mode)
				if !ok {
					truncQ := new(big.Int).Quo(new(big.Int).Abs(divScaled.Num()), divScaled.Denom())
					if _, fits := bigIntFitsUint128(truncQ); !fits {
						if !errors.Is(dErr, fixed.ErrOverflow) && !errors.Is(dErr, fixed.ErrInexact) {
							t.Fatalf("Dec128 Div(%v, %v, %d, %v) = (%v, %v), want ErrOverflow or ErrInexact", x, y, divTarget, mode, gotD, dErr)
						}
					} else if !errors.Is(dErr, fixed.ErrInexact) {
						t.Fatalf("Dec128 Div(%v, %v, %d, %v) = (%v, %v), want ErrInexact", x, y, divTarget, mode, gotD, dErr)
					}
				} else if w, fits := bigIntFitsUint128(rounded); fits {
					want := fixed.FromUint128(w, divTarget, rounded.Sign() < 0)
					if dErr != nil || gotD != want {
						t.Fatalf("Dec128 Div(%v, %v, %d, %v) = (%v, %v), want (%v, nil)", x, y, divTarget, mode, gotD, dErr, want)
					}
				} else if !errors.Is(dErr, fixed.ErrOverflow) {
					t.Fatalf("Dec128 Div(%v, %v, %d, %v) = (%v, %v), want ErrOverflow", x, y, divTarget, mode, gotD, dErr)
				}
			}

			gotEx, exErr := x.DivExact(y)
			if !testutil.TerminatesInBase10(divRat) {
				if !errors.Is(exErr, fixed.ErrInexact) {
					t.Fatalf("Dec128 DivExact(%v, %v) = (%v, %v), want ErrInexact", x, y, gotEx, exErr)
				}
			} else if exErr == nil {
				if ratOf128(gotEx).Cmp(divRat) != 0 {
					t.Fatalf("Dec128 DivExact(%v, %v) = %v, rational mismatch vs %v", x, y, gotEx, divRat)
				}
			} else if !errors.Is(exErr, fixed.ErrOverflow) {
				t.Fatalf("Dec128 DivExact(%v, %v) unexpected err: %v", x, y, exErr)
			}
		}
	}
}

func TestSumDec64AndDec128(t *testing.T) {
	t.Parallel()

	// Empty & single.
	if s, err := fixed.SumDec64(nil); err != nil || s != (fixed.Dec64{}) {
		t.Fatalf("SumDec64(nil) = (%+v, %v)", s, err)
	}
	if s, err := fixed.SumDec128(nil); err != nil || s != (fixed.Dec128{}) {
		t.Fatalf("SumDec128(nil) = (%+v, %v)", s, err)
	}
	one64 := fixed.New64(123, -2)
	if s, err := fixed.SumDec64([]fixed.Dec64{one64}); err != nil || s != one64 {
		t.Fatalf("SumDec64(single) = (%+v, %v)", s, err)
	}

	// Same-scale intermediate overflow that cancels cleanly!
	max64 := fixed.FromParts64(math.MaxUint64, -2, false)
	got64, err := fixed.SumDec64([]fixed.Dec64{max64, max64, max64.Neg(), max64.Neg(), fixed.New64(42, -2)})
	if err != nil || got64 != fixed.New64(42, -2) {
		t.Fatalf("SumDec64 cancel overflow = (%+v, %v), want 0.42", got64, err)
	}
	// Same-scale true overflow.
	if _, err := fixed.SumDec64([]fixed.Dec64{max64, fixed.New64(1, -2)}); !errors.Is(err, fixed.ErrOverflow) {
		t.Fatalf("SumDec64 overflow = %v, want ErrOverflow", err)
	}

	// Extreme exponent cancellation (spread = 2 billion!) with zero allocs.
	hugeCancel64 := []fixed.Dec64{
		fixed.New64(1, 1_000_000_000),
		fixed.New64(-1, 1_000_000_000),
		fixed.New64(7, -1_000_000_000),
	}
	got64, err = fixed.SumDec64(hugeCancel64)
	if err != nil || got64 != fixed.New64(7, -1_000_000_000) {
		t.Fatalf("SumDec64 extreme cancel = (%+v, %v)", got64, err)
	}
	// Multi-window cascading cancellation across > 50 digits!
	cascade64 := []fixed.Dec64{
		fixed.New64(1, 100),
		fixed.New64(-999_999_999_999_999_999, 82),
		fixed.New64(-999_999_999_999_999_999, 64),
		fixed.New64(-999_999_999_999_999_999, 46),
		fixed.New64(-1, 46),
		fixed.New64(5, 0),
	}
	got64, err = fixed.SumDec64(cascade64)
	if err != nil || got64 != fixed.New64(5, 0) {
		t.Fatalf("SumDec64 cascading cancel = (%+v, %v), want 5", got64, err)
	}
	// Extreme spread overflow (no cancellation).
	if _, err := fixed.SumDec64([]fixed.Dec64{fixed.New64(1, 1_000_000_000), fixed.New64(1, -1_000_000_000)}); !errors.Is(err, fixed.ErrOverflow) {
		t.Fatalf("SumDec64 extreme overflow = %v, want ErrOverflow", err)
	}

	// Same checks on Dec128.
	max128 := fixed.New128(math.MaxUint64, math.MaxUint64, -4, false)
	got128, err := fixed.SumDec128([]fixed.Dec128{max128, max128, max128.Neg(), max128.Neg(), fixed.New128(99, 0, -4, false)})
	if err != nil || got128 != fixed.New128(99, 0, -4, false) {
		t.Fatalf("SumDec128 cancel overflow = (%+v, %v)", got128, err)
	}
	hugeCancel128 := []fixed.Dec128{
		fixed.New128(1, 0, 1_000_000_000, false),
		fixed.New128(1, 0, 1_000_000_000, true),
		fixed.New128(7, 0, -1_000_000_000, false),
	}
	got128, err = fixed.SumDec128(hugeCancel128)
	if err != nil || got128 != fixed.New128(7, 0, -1_000_000_000, false) {
		t.Fatalf("SumDec128 extreme cancel = (%+v, %v)", got128, err)
	}
	cascade128 := make([]fixed.Dec128, len(cascade64))
	for i, v := range cascade64 {
		cascade128[i] = v.To128()
	}
	got128, err = fixed.SumDec128(cascade128)
	if err != nil || got128 != fixed.New128(5, 0, 0, false) {
		t.Fatalf("SumDec128 cascading cancel = (%+v, %v)", got128, err)
	}

	// Randomized oracle check for SumDec64 and SumDec128.
	rng := rand.New(rand.NewPCG(77, 88))
	for range 200 {
		n := rng.IntN(25) + 1
		s64 := make([]fixed.Dec64, n)
		s128 := make([]fixed.Dec128, n)
		tot64 := new(big.Rat)
		tot128 := new(big.Rat)
		var minE64, minE128 int32
		for i := range n {
			v64 := fixed.FromParts64(uint64(rng.IntN(1_000_000)), int32(rng.IntN(12)-6), rng.IntN(2) == 1)
			v128 := fixed.FromUint128(arith.Uint128{Lo: rng.Uint64(), Hi: uint64(rng.IntN(10))}, int32(rng.IntN(20)-10), rng.IntN(2) == 1)
			s64[i], s128[i] = v64, v128
			tot64.Add(tot64, ratOf64(v64))
			tot128.Add(tot128, ratOf128(v128))
			if i == 0 || v64.Exponent() < minE64 {
				minE64 = v64.Exponent()
			}
			if i == 0 || v128.Exponent() < minE128 {
				minE128 = v128.Exponent()
			}
		}
		got64, err64 := fixed.SumDec64(s64)
		sc64 := scaleRatByPow10(tot64, -int64(minE64))
		if mag, ok := bigIntFitsUint64(sc64.Num()); ok {
			want := fixed.FromParts64(mag, minE64, sc64.Sign() < 0)
			if err64 != nil || got64 != want {
				t.Fatalf("SumDec64 mismatch: got (%v, %v), want (%v, nil)", got64, err64, want)
			}
		} else if !errors.Is(err64, fixed.ErrOverflow) {
			t.Fatalf("SumDec64 want ErrOverflow, got (%v, %v)", got64, err64)
		}

		got128, err128 := fixed.SumDec128(s128)
		sc128 := scaleRatByPow10(tot128, -int64(minE128))
		if w, ok := bigIntFitsUint128(sc128.Num()); ok {
			want := fixed.FromUint128(w, minE128, sc128.Sign() < 0)
			if err128 != nil || got128 != want {
				t.Fatalf("SumDec128 mismatch: got (%v, %v), want (%v, nil)", got128, err128, want)
			}
		} else if !errors.Is(err128, fixed.ErrOverflow) {
			t.Fatalf("SumDec128 want ErrOverflow, got (%v, %v)", got128, err128)
		}
	}
}

func TestParseAndTextFormatting(t *testing.T) {
	t.Parallel()

	type namedStr string
	type namedBytes []byte

	// Canonical GDA formatting cases (plain vs scientific boundary at adj == -6 vs -7).
	cases := []struct {
		in   string
		want string
	}{
		{"0", "0"},
		{"-0", "0"},
		{"+0.00", "0.00"},
		{"0.000000", "0.000000"},
		{"0.0000000", "0E-7"},
		{"0e+5", "0E+5"},
		{"0e-2147483648", "0E-2147483648"},
		{"123.45", "123.45"},
		{"-123.450", "-123.450"},
		{".5", "0.5"},
		{"5.", "5"},
		{"00000000000000000000000012.34", "12.34"},
		{"1e2", "1E+2"},
		{"123e2", "1.23E+4"},
		{"123e-5", "0.00123"},
		{"123e-8", "0.00000123"},
		{"123e-9", "1.23E-7"},
		{"18446744073709551615", "18446744073709551615"},
		{"-18446744073709551615e-19", "-1.8446744073709551615"},
		{"1e+00000000000000000000005", "1E+5"},
		{"1e-2147483648", "1E-2147483648"},
		{"1e+2147483647", "1E+2147483647"},
	}
	for _, tc := range cases {
		d64, err := fixed.Parse64(tc.in)
		if err != nil {
			t.Fatalf("Parse64(%q) unexpected err: %v", tc.in, err)
		}
		if got := d64.Text(); got != tc.want {
			t.Fatalf("Dec64(%q).Text() = %q, want %q", tc.in, got, tc.want)
		}
		if d64.String() != tc.want {
			t.Fatalf("Dec64(%q).String() = %q, want %q", tc.in, d64.String(), tc.want)
		}
		// Generic ~string and ~[]byte instantiation.
		if g, err := fixed.Parse64(namedStr(tc.in)); err != nil || g != d64 {
			t.Fatalf("Parse64(namedStr) mismatch")
		}
		if g, err := fixed.Parse64(namedBytes(tc.in)); err != nil || g != d64 {
			t.Fatalf("Parse64(namedBytes) mismatch")
		}
		// MarshalText / UnmarshalText round-trip.
		mt, err := d64.MarshalText()
		if err != nil || string(mt) != tc.want {
			t.Fatalf("Dec64 MarshalText(%q) = (%q, %v)", tc.in, mt, err)
		}
		var rt64 fixed.Dec64
		if err := rt64.UnmarshalText(mt); err != nil || rt64 != d64 {
			t.Fatalf("Dec64 UnmarshalText(%q) = (%+v, %v), want %+v", mt, rt64, err, d64)
		}
		// Dec128 parity.
		d128, err := fixed.Parse128(tc.in)
		if err != nil || d128.Text() != tc.want {
			t.Fatalf("Dec128(%q) = (%q, %v), want %q", tc.in, d128.Text(), err, tc.want)
		}
	}

	// Dec128 full 39-digit max value & round-trip at MaxInt32.
	max128Str := "340282366920938463463374607431768211455"
	d128Max, err := fixed.Parse128(max128Str)
	if err != nil || d128Max.Text() != max128Str {
		t.Fatalf("Parse128(MaxUint128) = (%q, %v)", d128Max.Text(), err)
	}
	if _, err := fixed.Parse64(max128Str); !errors.Is(err, fixed.ErrOverflow) {
		t.Fatalf("Parse64(MaxUint128) = %v, want ErrOverflow", err)
	}
	if _, err := fixed.Parse128("340282366920938463463374607431768211456"); !errors.Is(err, fixed.ErrOverflow) {
		t.Fatalf("Parse128(2^128) = %v, want ErrOverflow", err)
	}
	// MaxUint128 at MaxInt32 round-trip.
	extreme128 := fixed.New128(math.MaxUint64, math.MaxUint64, math.MaxInt32, true)
	extremeTxt := extreme128.Text()
	parsedExtreme, err := fixed.Parse128(extremeTxt)
	if err != nil || parsedExtreme != extreme128 {
		t.Fatalf("extreme Dec128 round-trip: txt=%q parsed=(%+v, %v), want %+v", extremeTxt, parsedExtreme, err, extreme128)
	}

	// Syntax vs Overflow vs ExponentRange error checks.
	syntaxErrs := []string{
		"", "+", "-", ".", "+.", "-.", " 1", "1 ", "1e", "1e+", "1e-", "1e1.5",
		"1.2.3", "abc", "NaN", "Inf", "99999999999999999999999999999999999999999x",
		"1e9999999999999999999x",
	}
	for _, bad := range syntaxErrs {
		if _, err := fixed.Parse64(bad); !errors.Is(err, fixed.ErrConversionSyntax) {
			t.Fatalf("Parse64(%q) = %v, want ErrConversionSyntax", bad, err)
		}
		if _, err := fixed.Parse128(bad); !errors.Is(err, fixed.ErrConversionSyntax) {
			t.Fatalf("Parse128(%q) = %v, want ErrConversionSyntax", bad, err)
		}
	}
	rangeErrs := []string{"1e2147483648", "1e-2147483649", "1.0e-2147483648", "1e99999999999999999999"}
	for _, r := range rangeErrs {
		if _, err := fixed.Parse64(r); !errors.Is(err, fixed.ErrExponentRange) {
			t.Fatalf("Parse64(%q) = %v, want ErrExponentRange", r, err)
		}
		if _, err := fixed.Parse128(r); !errors.Is(err, fixed.ErrExponentRange) {
			t.Fatalf("Parse128(%q) = %v, want ErrExponentRange", r, err)
		}
	}
	// Overflow boundary 2^64.
	if _, err := fixed.Parse64("18446744073709551616"); !errors.Is(err, fixed.ErrOverflow) {
		t.Fatalf("Parse64(2^64) = %v, want ErrOverflow", err)
	}

	// NullDec64 & NullDec128 Text round-trip.
	var n64 fixed.NullDec64
	if mt, err := n64.MarshalText(); err != nil || len(mt) != 0 {
		t.Fatalf("NullDec64{}.MarshalText() = (%q, %v)", mt, err)
	}
	n64 = fixed.Null64Of(fixed.New64(123, -2))
	if err := n64.UnmarshalText(nil); err != nil || n64.Valid || n64.Dec64 != (fixed.Dec64{}) {
		t.Fatalf("NullDec64.UnmarshalText(empty) = (%+v, %v)", n64, err)
	}
	if err := n64.UnmarshalText([]byte("-45.67")); err != nil || !n64.Valid || n64.Dec64.Text() != "-45.67" {
		t.Fatalf("NullDec64.UnmarshalText(-45.67) = (%+v, %v)", n64, err)
	}
	var n128 fixed.NullDec128
	if err := n128.UnmarshalText([]byte(max128Str)); err != nil || !n128.Valid || n128.Dec128.Text() != max128Str {
		t.Fatalf("NullDec128.UnmarshalText = (%+v, %v)", n128, err)
	}
	if err := n128.UnmarshalText([]byte{}); err != nil || n128.Valid {
		t.Fatalf("NullDec128.UnmarshalText(empty) = (%+v, %v)", n128, err)
	}
	// Nil receiver checks.
	if err := (*fixed.Dec64)(nil).UnmarshalText([]byte("1")); !errors.Is(err, fixed.ErrInvalidOperation) {
		t.Fatalf("nil Dec64 UnmarshalText = %v", err)
	}
	if err := (*fixed.NullDec64)(nil).UnmarshalText([]byte("1")); !errors.Is(err, fixed.ErrInvalidOperation) {
		t.Fatalf("nil NullDec64 UnmarshalText = %v", err)
	}
}

func TestJSONInterop(t *testing.T) {
	t.Parallel()

	type row struct {
		A  fixed.Dec64      `json:"a"`
		B  fixed.Dec128     `json:"b"`
		NA fixed.NullDec64  `json:"na"`
		NB fixed.NullDec128 `json:"nb"`
	}

	in := row{
		A:  fixed.MustParse64("-12345.670"),
		B:  fixed.MustParse128("34028236692093846346337460743176821145.5"),
		NA: fixed.Null64Of(fixed.MustParse64("99.95")),
		NB: fixed.NullDec128{},
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	wantJSON := `{"a":-12345.670,"b":34028236692093846346337460743176821145.5,"na":99.95,"nb":null}`
	if string(raw) != wantJSON {
		t.Fatalf("json.Marshal = %s, want %s", raw, wantJSON)
	}
	var out row
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}
	if out != in {
		t.Fatalf("json round-trip mismatch: got %+v, want %+v", out, in)
	}

	// Quoted string, unicode escapes, and spaced null.
	var d64 fixed.Dec64
	if err := d64.UnmarshalJSON([]byte(` "123.45" `)); err != nil || d64.Text() != "123.45" {
		t.Fatalf("Dec64 quoted JSON = (%v, %v)", d64, err)
	}
	if err := d64.UnmarshalJSON([]byte(`"\u0031\u0032.5"`)); err != nil || d64.Text() != "12.5" {
		t.Fatalf("Dec64 escaped JSON = (%v, %v)", d64, err)
	}
	var d128 fixed.Dec128
	if err := d128.UnmarshalJSON([]byte(`"\u002d99.75"`)); err != nil || d128.Text() != "-99.75" {
		t.Fatalf("Dec128 escaped JSON = (%v, %v)", d128, err)
	}
	n64 := fixed.Null64Of(d64)
	if err := n64.UnmarshalJSON([]byte(" null ")); err != nil || n64.Valid || n64.Dec64 != (fixed.Dec64{}) {
		t.Fatalf("NullDec64 spaced null = (%+v, %v)", n64, err)
	}
	n128 := fixed.Null128Of(d128)
	if err := n128.UnmarshalJSON([]byte("\t\n null \r")); err != nil || n128.Valid || n128.Dec128 != (fixed.Dec128{}) {
		t.Fatalf("NullDec128 spaced null = (%+v, %v)", n128, err)
	}

	// Reject invalid JSON and verify receiver unchanged on error.
	sentinel64 := fixed.New64(777, -1)
	badJSON := []string{"", "null", "+1", "01", ".5", "5.", "1e", `"abc"`, `"\x"`, `"1"2"`}
	for _, bad := range badJSON {
		v := sentinel64
		if err := v.UnmarshalJSON([]byte(bad)); !errors.Is(err, fixed.ErrConversionSyntax) || v != sentinel64 {
			t.Fatalf("Dec64.UnmarshalJSON(%q) = (%v, %v), want ErrConversionSyntax & unchanged", bad, v, err)
		}
	}
	sentinel128 := sentinel64.To128()
	for _, bad := range badJSON {
		v := sentinel128
		if err := v.UnmarshalJSON([]byte(bad)); !errors.Is(err, fixed.ErrConversionSyntax) || v != sentinel128 {
			t.Fatalf("Dec128.UnmarshalJSON(%q) = (%v, %v), want ErrConversionSyntax & unchanged", bad, v, err)
		}
	}
}

type fakeDecomposer struct {
	form  byte
	neg   bool
	coeff []byte
	exp   int32
}

func (f *fakeDecomposer) Decompose(buf []byte) (byte, bool, []byte, int32) {
	return f.form, f.neg, append(buf[:0], f.coeff...), f.exp
}

func TestSQLInterop(t *testing.T) {
	t.Parallel()

	// Value().
	d64 := fixed.MustParse64("-12.340")
	if v, err := d64.Value(); err != nil || v != "-12.340" {
		t.Fatalf("Dec64.Value() = (%v, %v)", v, err)
	}
	d128 := fixed.MustParse128("12345678901234567890123.45")
	if v, err := d128.Value(); err != nil || v != "12345678901234567890123.45" {
		t.Fatalf("Dec128.Value() = (%v, %v)", v, err)
	}
	if v, err := (fixed.NullDec64{}).Value(); err != nil || v != nil {
		t.Fatalf("NullDec64{}.Value() = (%v, %v)", v, err)
	}
	if v, err := fixed.Null64Of(d64).Value(); err != nil || v != "-12.340" {
		t.Fatalf("Null64Of.Value() = (%v, %v)", v, err)
	}
	if v, err := (fixed.NullDec128{}).Value(); err != nil || v != nil {
		t.Fatalf("NullDec128{}.Value() = (%v, %v)", v, err)
	}
	if v, err := fixed.Null128Of(d128).Value(); err != nil || v != "12345678901234567890123.45" {
		t.Fatalf("Null128Of.Value() = (%v, %v)", v, err)
	}

	// Scan matrix for Dec64 & Dec128.
	sources := []struct {
		src  any
		want string
	}{
		{"99.95", "99.95"},
		{[]byte("-0.0050"), "-0.0050"},
		{int64(-42), "-42"},
		{uint64(math.MaxUint64), "18446744073709551615"},
		{int(-7), "-7"},
		{int32(32), "32"},
		{int16(-16), "-16"},
		{int8(8), "8"},
		{uint(7), "7"},
		{uint32(32), "32"},
		{uint16(16), "16"},
		{uint8(8), "8"},
		{float64(12.5), "12.5"},
		{float64(0.1), "0.1"},
		{float32(0.25), "0.25"},
		{d64, "-12.340"},
		{&d64, "-12.340"},
		{&fakeDecomposer{form: 0, neg: true, coeff: []byte{0x00, 0x04, 0xd2}, exp: -2}, "-12.34"},
	}
	for _, tc := range sources {
		var g64 fixed.Dec64
		if err := g64.Scan(tc.src); err != nil || g64.Text() != tc.want {
			t.Fatalf("Dec64.Scan(%T %v) = (%q, %v), want %q", tc.src, tc.src, g64.Text(), err, tc.want)
		}
		var g128 fixed.Dec128
		if err := g128.Scan(tc.src); err != nil || g128.Text() != tc.want {
			t.Fatalf("Dec128.Scan(%T %v) = (%q, %v), want %q", tc.src, tc.src, g128.Text(), err, tc.want)
		}
		var ng64 fixed.NullDec64
		if err := ng64.Scan(tc.src); err != nil || !ng64.Valid || ng64.Dec64.Text() != tc.want {
			t.Fatalf("NullDec64.Scan(%T) = (%+v, %v)", tc.src, ng64, err)
		}
		var ng128 fixed.NullDec128
		if err := ng128.Scan(tc.src); err != nil || !ng128.Valid || ng128.Dec128.Text() != tc.want {
			t.Fatalf("NullDec128.Scan(%T) = (%+v, %v)", tc.src, ng128, err)
		}
	}

	// Null scanning.
	var g64 fixed.Dec64
	if err := g64.Scan(nil); !errors.Is(err, fixed.ErrInvalidOperation) {
		t.Fatalf("Dec64.Scan(nil) = %v, want ErrInvalidOperation", err)
	}
	var g128 fixed.Dec128
	if err := g128.Scan(nil); !errors.Is(err, fixed.ErrInvalidOperation) {
		t.Fatalf("Dec128.Scan(nil) = %v, want ErrInvalidOperation", err)
	}
	ng64 := fixed.Null64Of(d64)
	if err := ng64.Scan(nil); err != nil || ng64.Valid || ng64.Dec64 != (fixed.Dec64{}) {
		t.Fatalf("NullDec64.Scan(nil) = (%+v, %v)", ng64, err)
	}
	ng128 := fixed.Null128Of(d128)
	if err := ng128.Scan(nil); err != nil || ng128.Valid || ng128.Dec128 != (fixed.Dec128{}) {
		t.Fatalf("NullDec128.Scan(nil) = (%+v, %v)", ng128, err)
	}

	// Invalid / non-finite / typed-nil / overflow decomposer sources.
	var nilDec *fakeDecomposer
	if err := g64.Scan(nilDec); !errors.Is(err, fixed.ErrConversionSyntax) {
		t.Fatalf("Dec64.Scan(nil decomposer) = %v", err)
	}
	if err := g64.Scan(math.NaN()); !errors.Is(err, fixed.ErrConversionSyntax) {
		t.Fatalf("Dec64.Scan(NaN) = %v", err)
	}
	if err := g128.Scan(math.Inf(1)); !errors.Is(err, fixed.ErrConversionSyntax) {
		t.Fatalf("Dec128.Scan(+Inf) = %v", err)
	}
	if err := g64.Scan(&fakeDecomposer{form: 1}); !errors.Is(err, fixed.ErrConversionSyntax) {
		t.Fatalf("Dec64.Scan(non-finite form) = %v", err)
	}
	if err := g64.Scan(&fakeDecomposer{coeff: make([]byte, 9)}); err != nil {
		// 9 zero bytes trim to 0 -> valid!
		t.Fatalf("9 zero bytes should trim cleanly, got %v", err)
	}
	bigBytes := []byte{1, 0, 0, 0, 0, 0, 0, 0, 0} // 2^64
	if err := g64.Scan(&fakeDecomposer{coeff: bigBytes}); !errors.Is(err, fixed.ErrOverflow) {
		t.Fatalf("Dec64.Scan(2^64 decomposer) = %v, want ErrOverflow", err)
	}
	if err := g128.Scan(&fakeDecomposer{coeff: bigBytes}); err != nil {
		t.Fatalf("Dec128.Scan(2^64 decomposer) unexpected err: %v", err)
	}
	if err := g64.Scan(struct{}{}); !errors.Is(err, fixed.ErrConversionSyntax) {
		t.Fatalf("Dec64.Scan(struct{}{}) = %v, want ErrConversionSyntax", err)
	}
}

func TestZeroAllocations(t *testing.T) {
	// Not parallel: testing.AllocsPerRun requires sequential execution.
	a64 := fixed.MustParse64("1234567890.1234")
	b64 := fixed.MustParse64("98765432.109876")
	a128 := fixed.MustParse128("12345678901234567890123456.789")
	b128 := fixed.MustParse128("9876543210987654321.123456789")

	same64 := []fixed.Dec64{fixed.New64(100, -2), fixed.New64(250, -2), fixed.New64(-50, -2), fixed.New64(999, -2)}
	mixed64 := []fixed.Dec64{fixed.New64(100, -2), fixed.New64(250, -4), fixed.New64(-50, 0), fixed.New64(999, -6)}
	wide64 := []fixed.Dec64{fixed.New64(1, 100), fixed.New64(-1, 100), fixed.New64(5, 0)}

	same128 := []fixed.Dec128{a128, b128.Neg(), a128}
	mixed128 := []fixed.Dec128{a128, fixed.New128(5, 0, -10, false), fixed.New128(3, 0, 2, true)}
	wide128 := []fixed.Dec128{fixed.New128(1, 0, 100, false), fixed.New128(1, 0, 100, true), fixed.New128(5, 0, 0, false)}

	var buf [128]byte
	rawNum := []byte("123456.7890")
	rawQuoted := []byte(`"-9876543210.12345"`)
	rawEscaped := []byte(`"\u0031\u0032.34"`)
	rawNull := []byte(" null ")
	strInput := "123456789012345678.9"
	str128 := "12345678901234567890123456789012.3456"
	// Pre-box driver.Value sources as database/sql drivers deliver them, so we
	// measure Scan itself rather than caller-side interface boxing of slice headers.
	var (
		srcStr    any = strInput
		srcStr128 any = str128
		srcBytes  any = rawNum
		srcInt64  any = int64(42)
		srcF64    any = float64(12.5)
	)

	checks := []struct {
		name string
		fn   func()
	}{
		{"Dec64.Add", func() { _, _ = a64.Add(b64) }},
		{"Dec64.Sub", func() { _, _ = a64.Sub(b64) }},
		{"Dec64.Mul", func() { _, _ = fixed.New64(12345, -2).Mul(fixed.New64(6789, -2)) }},
		{"Dec64.Div", func() { _, _ = a64.Div(b64, -6, arith.TiesToEven) }},
		{"Dec64.DivExact", func() { _, _ = fixed.New64(100, -2).DivExact(fixed.New64(4, 0)) }},
		{"Dec64.Quantize", func() { _, _ = a64.Quantize(-2, arith.TiesAwayFromZero) }},
		{"Dec64.Round", func() { _, _ = a64.Round(2, arith.TiesToEven) }},
		{"Dec64.Compare", func() { _ = a64.Compare(b64) }},
		{"Dec64.Reduce", func() { _ = fixed.New64(12000, -3).Reduce() }},
		{"Dec64.OverflowErr", func() { _, _ = fixed.FromUint64(math.MaxUint64).Add(fixed.FromInt64(1)) }},
		{"Dec128.Add", func() { _, _ = a128.Add(b128) }},
		{"Dec128.Sub", func() { _, _ = a128.Sub(b128) }},
		{"Dec128.Mul", func() { _, _ = fixed.New128(123456789, 1, -2, false).Mul(fixed.New128(987654321, 0, -2, false)) }},
		{"Dec128.Div", func() { _, _ = a128.Div(b128, -8, arith.TiesToEven) }},
		{"Dec128.DivExact", func() { _, _ = fixed.New128(2400, 0, -3, false).DivExact(fixed.New128(20, 0, -1, false)) }},
		{"Dec128.Quantize", func() { _, _ = a128.Quantize(-1, arith.TiesToEven) }},
		{"Dec128.Round", func() { _, _ = a128.Round(1, arith.TiesAwayFromZero) }},
		{"Dec128.Compare", func() { _ = a128.Compare(b128) }},
		{"Dec128.Reduce", func() { _ = fixed.New128(12000, 0, -3, false).Reduce() }},
		{"SumDec64.SameScale", func() { _, _ = fixed.SumDec64(same64) }},
		{"SumDec64.MixedScale", func() { _, _ = fixed.SumDec64(mixed64) }},
		{"SumDec64.WideWindow", func() { _, _ = fixed.SumDec64(wide64) }},
		{"SumDec128.SameScale", func() { _, _ = fixed.SumDec128(same128) }},
		{"SumDec128.MixedScale", func() { _, _ = fixed.SumDec128(mixed128) }},
		{"SumDec128.WideWindow", func() { _, _ = fixed.SumDec128(wide128) }},
		{"Parse64.String", func() { _, _ = fixed.Parse64(strInput) }},
		{"Parse64.Bytes", func() { _, _ = fixed.Parse64(rawNum) }},
		{"Parse128.String", func() { _, _ = fixed.Parse128(str128) }},
		{"Parse128.Bytes", func() { _, _ = fixed.Parse128(rawNum) }},
		{"Dec64.AppendText", func() { _, _ = a64.AppendText(buf[:0]) }},
		{"Dec128.AppendText", func() { _, _ = a128.AppendText(buf[:0]) }},
		{"NullDec64.AppendText", func() { _, _ = fixed.Null64Of(a64).AppendText(buf[:0]) }},
		{"NullDec128.AppendText", func() { _, _ = fixed.Null128Of(a128).AppendText(buf[:0]) }},
		{"Dec64.UnmarshalText", func() { var d fixed.Dec64; _ = d.UnmarshalText(rawNum) }},
		{"Dec128.UnmarshalText", func() { var d fixed.Dec128; _ = d.UnmarshalText(rawNum) }},
		{"Dec64.UnmarshalJSON.Number", func() { var d fixed.Dec64; _ = d.UnmarshalJSON(rawNum) }},
		{"Dec64.UnmarshalJSON.Quoted", func() { var d fixed.Dec64; _ = d.UnmarshalJSON(rawQuoted) }},
		{"Dec64.UnmarshalJSON.Escaped", func() { var d fixed.Dec64; _ = d.UnmarshalJSON(rawEscaped) }},
		{"Dec128.UnmarshalJSON.Number", func() { var d fixed.Dec128; _ = d.UnmarshalJSON(rawNum) }},
		{"NullDec64.UnmarshalJSON.Null", func() { var n fixed.NullDec64; _ = n.UnmarshalJSON(rawNull) }},
		{"NullDec128.UnmarshalJSON.Null", func() { var n fixed.NullDec128; _ = n.UnmarshalJSON(rawNull) }},
		{"Dec64.Scan.String", func() { var d fixed.Dec64; _ = d.Scan(srcStr) }},
		{"Dec64.Scan.Bytes", func() { var d fixed.Dec64; _ = d.Scan(srcBytes) }},
		{"Dec64.Scan.Int64", func() { var d fixed.Dec64; _ = d.Scan(srcInt64) }},
		{"Dec64.Scan.Float64", func() { var d fixed.Dec64; _ = d.Scan(srcF64) }},
		{"Dec128.Scan.String", func() { var d fixed.Dec128; _ = d.Scan(srcStr128) }},
		{"NullDec64.Scan.Nil", func() { var n fixed.NullDec64; _ = n.Scan(nil) }},
	}
	for _, tc := range checks {
		allocs := testing.AllocsPerRun(50, tc.fn)
		if allocs != 0 {
			t.Errorf("%s: got %.1f allocs/op, want 0", tc.name, allocs)
		}
	}
}
