// SPDX-License-Identifier: Apache-2.0

package fixed_test

import (
	"math"
	"reflect"
	"testing"

	"github.com/0xCarbon/decimal/core/arith"
	"github.com/0xCarbon/decimal/core/fixed"
)

func TestLayoutAndSizes(t *testing.T) {
	t.Parallel()
	if sz := reflect.TypeFor[fixed.Dec64]().Size(); sz != 16 {
		t.Fatalf("sizeof(Dec64) = %d, want 16", sz)
	}
	if sz := reflect.TypeFor[fixed.Dec128]().Size(); sz != 24 {
		t.Fatalf("sizeof(Dec128) = %d, want 24", sz)
	}
	if sz := reflect.TypeFor[fixed.NullDec64]().Size(); sz != 24 {
		t.Fatalf("sizeof(NullDec64) = %d, want 24", sz)
	}
	if sz := reflect.TypeFor[fixed.NullDec128]().Size(); sz != 32 {
		t.Fatalf("sizeof(NullDec128) = %d, want 32", sz)
	}
}

func TestDec64AndDec128Constructors(t *testing.T) {
	t.Parallel()
	z := fixed.Dec64FromParts(0, -2, true)
	if !z.IsZero() || z.IsNegative() || z.Exponent() != -2 {
		t.Fatalf("zero Dec64 should be unsigned with exp -2: %+v", z)
	}

	min64 := fixed.NewDec64(math.MinInt64, -4)
	if !min64.IsNegative() || min64.Coeff() != 1<<63 || min64.Exponent() != -4 {
		t.Fatalf("MinInt64 Dec64 mismatch: %+v", min64)
	}

	w128 := min64.Dec128()
	if !w128.IsNegative() || w128.Words() != (arith.Uint128{Lo: 1 << 63}) || w128.Exponent() != -4 {
		t.Fatalf("Dec64.Dec128 widen mismatch: %+v", w128)
	}

	min128 := fixed.NewDec128(math.MinInt64, 0, 3)
	if !min128.IsNegative() || min128.Words() != (arith.Uint128{Hi: 1 << 63}) || min128.Exponent() != 3 {
		t.Fatalf("MinInt128 Dec128 mismatch: %+v", min128)
	}

	z128 := fixed.Dec128FromParts(arith.Uint128{}, 5, true)
	if !z128.IsZero() || z128.IsNegative() || z128.Exponent() != 5 {
		t.Fatalf("zero Dec128 mismatch: %+v", z128)
	}
}
