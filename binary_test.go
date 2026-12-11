// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"bytes"
	"encoding"
	"encoding/binary"
	"errors"
	"math"
	"math/big"
	"math/rand/v2"
	"strings"
	"testing"
)

// Compile-time stdlib binary interface conformance assertions.
var (
	_ encoding.BinaryAppender    = Decimal{}
	_ encoding.BinaryMarshaler   = Decimal{}
	_ encoding.BinaryUnmarshaler = (*Decimal)(nil)
	_ encoding.BinaryAppender    = NullDecimal{}
	_ encoding.BinaryMarshaler   = NullDecimal{}
	_ encoding.BinaryUnmarshaler = (*NullDecimal)(nil)
)

func assertSameCohort(t *testing.T, label string, got, want Decimal) {
	t.Helper()
	if !got.Equal(want) || got.Exponent() != want.Exponent() || got.Sign() != want.Sign() || got.String() != want.String() {
		t.Fatalf("%s: got %s (exp=%d, slow=%t), want %s (exp=%d, slow=%t)",
			label, got.String(), got.Exponent(), got.slow != nil, want.String(), want.Exponent(), want.slow != nil)
	}
	if (got.slow == nil) != (want.slow == nil) {
		t.Fatalf("%s: band mismatch got slow=%t, want slow=%t", label, got.slow != nil, want.slow != nil)
	}
}

func TestBinaryWireSizesAndVectors(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		value   Decimal
		wantLen int
		wantHex []byte // optional exact byte assertion
	}{
		{"canonical-zero", Zero(), 1, []byte{0x00}},
		{"zero-exp-2", zeroDecimal(-2), 1, []byte{0x20}},
		{"zero-exp-4", zeroDecimal(-4), 1, []byte{0x40}},
		{"zero-exp-1", zeroDecimal(-1), 2, []byte{0x60, 0x01}},
		{"zero-exp-6", zeroDecimal(-6), 2, []byte{0x60, 0x0b}},
		{"zero-min-exp", zeroDecimal(math.MinInt32), 6, nil},
		{"zero-max-exp", zeroDecimal(math.MaxInt32), 6, nil},
		{"one", One(), 2, []byte{0x01, 0x01}},
		{"neg-one", New(-1, 0), 2, []byte{0x81, 0x01}},
		{"money-123.45", MustParse("123.45"), 3, []byte{0x22, 0x39, 0x30}},
		{"money-neg-123.45", MustParse("-123.45"), 3, []byte{0xA2, 0x39, 0x30}},
		{"money-123456.78", MustParse("123456.78"), 4, []byte{0x23, 0x4E, 0x61, 0xBC}},
		{"money-12345678.90", MustParse("12345678.90"), 5, []byte{0x24, 0xD2, 0x02, 0x96, 0x49}},
		{"rate-12.3400", MustParse("12.3400"), 4, []byte{0x43, 0x08, 0xE2, 0x01}},
		{"uint128-max", inlineDecimal(uint128{math.MaxUint64, math.MaxUint64}, 0, false), 17, nil},
		{"uint128-max-neg-exp", inlineDecimal(uint128{math.MaxUint64, math.MaxUint64}, math.MinInt32, true), 22, nil},
		{"2pow128-slow-boundary", MustParse("340282366920938463463374607431768211456"), 27, nil},
		{"2pow128-minus-1-inline", MustParse("340282366920938463463374607431768211455"), 17, nil},
		{"neg-2pow128-slow", MustParse("-340282366920938463463374607431768211456"), 27, nil},
		{"slow-100d", MustParse(strings.Repeat("9", 100) + "E-25"), 1 + 1 + 1 + 6*8, nil},
		{"slow-1000d", MustParse("-" + strings.Repeat("7", 1000) + "E12345"), 1 + 3 + 1 + 56*8, nil},
	}

	// Verify 2^128 boundary constants against math/big.
	two128 := new(big.Int).Lsh(big.NewInt(1), 128)
	base := new(big.Int).SetUint64(decimalLimbBase)
	wantTwo128 := new(big.Int).SetUint64(two128Limb2)
	wantTwo128.Mul(wantTwo128, base)
	wantTwo128.Add(wantTwo128, new(big.Int).SetUint64(two128Limb1))
	wantTwo128.Mul(wantTwo128, base)
	wantTwo128.Add(wantTwo128, new(big.Int).SetUint64(two128Limb0))
	if wantTwo128.Cmp(two128) != 0 {
		t.Fatalf("2^128 limb constants mismatch: got %s, want %s", wantTwo128, two128)
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := tc.value.MarshalBinary()
			if err != nil {
				t.Fatalf("MarshalBinary: %v", err)
			}
			if len(raw) != tc.wantLen {
				t.Fatalf("len(raw) = %d (%x), want %d", len(raw), raw, tc.wantLen)
			}
			if tc.wantHex != nil && !bytes.Equal(raw, tc.wantHex) {
				t.Fatalf("raw = %x, want %x", raw, tc.wantHex)
			}

			// AppendBinary with existing prefix must preserve prefix and emit identical bytes.
			prefix := []byte("HDR:")
			appended, err := tc.value.AppendBinary(prefix)
			if err != nil {
				t.Fatalf("AppendBinary: %v", err)
			}
			if !bytes.Equal(appended[:len(prefix)], prefix) || !bytes.Equal(appended[len(prefix):], raw) {
				t.Fatalf("AppendBinary mismatch: %x vs prefix+%x", appended, raw)
			}

			// Round-trip Decimal.UnmarshalBinary.
			var got Decimal
			if err := got.UnmarshalBinary(raw); err != nil {
				t.Fatalf("UnmarshalBinary(%x): %v", raw, err)
			}
			assertSameCohort(t, tc.name, got, tc.value)

			// Re-marshal must be byte-for-byte identical.
			raw2, err := got.MarshalBinary()
			if err != nil {
				t.Fatalf("re-MarshalBinary: %v", err)
			}
			if !bytes.Equal(raw2, raw) {
				t.Fatalf("re-marshal mismatch: %x vs %x", raw2, raw)
			}

			// Mutating raw after UnmarshalBinary must not affect got.
			mut := append([]byte(nil), raw...)
			var gotOwned Decimal
			if err := gotOwned.UnmarshalBinary(mut); err != nil {
				t.Fatalf("UnmarshalBinary(mut): %v", err)
			}
			for i := range mut {
				mut[i] ^= 0xFF
			}
			assertSameCohort(t, tc.name+"/owned", gotOwned, tc.value)

			// Context.UnmarshalBinary with unlimited context.
			gotCtx, err := ExactContext().UnmarshalBinary(raw)
			if err != nil {
				t.Fatalf("Context.UnmarshalBinary: %v", err)
			}
			assertSameCohort(t, tc.name+"/ctx", gotCtx, tc.value)

			// NullDecimal valid round-trip shares exact wire bytes.
			nv := NullOf(tc.value)
			nraw, err := nv.MarshalBinary()
			if err != nil {
				t.Fatalf("NullDecimal.MarshalBinary: %v", err)
			}
			if !bytes.Equal(nraw, raw) {
				t.Fatalf("NullDecimal valid bytes %x != Decimal bytes %x", nraw, raw)
			}
			var gotNull NullDecimal
			if err := gotNull.UnmarshalBinary(nraw); err != nil {
				t.Fatalf("NullDecimal.UnmarshalBinary: %v", err)
			}
			if !gotNull.Valid {
				t.Fatalf("NullDecimal.Valid = false, want true")
			}
			assertSameCohort(t, tc.name+"/null", gotNull.Decimal, tc.value)

			gotNullCtx, err := ExactContext().UnmarshalBinaryNull(nraw)
			if err != nil {
				t.Fatalf("Context.UnmarshalBinaryNull: %v", err)
			}
			if !gotNullCtx.Valid {
				t.Fatalf("Context.UnmarshalBinaryNull.Valid = false")
			}
			assertSameCohort(t, tc.name+"/nullctx", gotNullCtx.Decimal, tc.value)
		})
	}
}

func TestBinaryNullDecimal(t *testing.T) {
	t.Parallel()
	// Invalid NullDecimal (even with non-zero Decimal field) encodes as 1-byte 0xFC.
	invalid := NullDecimal{Decimal: MustParse("123.45"), Valid: false}
	raw, err := invalid.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary(NULL): %v", err)
	}
	if !bytes.Equal(raw, []byte{binaryTagNull}) {
		t.Fatalf("NULL bytes = %x, want fc", raw)
	}
	app, err := invalid.AppendBinary([]byte{0xAA})
	if err != nil || !bytes.Equal(app, []byte{0xAA, binaryTagNull}) {
		t.Fatalf("AppendBinary(NULL) = (%x, %v), want ([aa fc], nil)", app, err)
	}

	// Decoding NULL clears Decimal and sets Valid=false.
	dst := NullOf(MustParse("999.99"))
	if err := dst.UnmarshalBinary(raw); err != nil {
		t.Fatalf("NullDecimal.UnmarshalBinary(NULL): %v", err)
	}
	if dst.Valid || !dst.Decimal.IsZero() || dst.Decimal.Exponent() != 0 {
		t.Fatalf("after NULL decode: %+v, want zero invalid NullDecimal", dst)
	}

	// Context.UnmarshalBinaryNull decodes NULL.
	gotCtx, err := ExactContext().UnmarshalBinaryNull(raw)
	if err != nil || gotCtx.Valid {
		t.Fatalf("Context.UnmarshalBinaryNull(NULL) = (%+v, %v), want invalid nil", gotCtx, err)
	}

	// Decimal.UnmarshalBinary and Context.UnmarshalBinary MUST reject NULL with ErrConversionSyntax.
	sentinel := MustParse("42.00")
	err = sentinel.UnmarshalBinary(raw)
	if !errors.Is(err, ErrConversionSyntax) {
		t.Fatalf("Decimal.UnmarshalBinary(NULL) err = %v, want ErrConversionSyntax", err)
	}
	assertSameCohort(t, "unchanged-on-null", sentinel, MustParse("42.00"))

	if _, err := ExactContext().UnmarshalBinary(raw); !errors.Is(err, ErrConversionSyntax) {
		t.Fatalf("Context.UnmarshalBinary(NULL) err = %v, want ErrConversionSyntax", err)
	}

	// Trailing bytes after NULL tag rejected by NullDecimal and Context.UnmarshalBinaryNull.
	dst = NullOf(MustParse("7.5"))
	if err := dst.UnmarshalBinary([]byte{binaryTagNull, 0x00}); !errors.Is(err, ErrConversionSyntax) {
		t.Fatalf("NullDecimal.UnmarshalBinary([fc 00]) err = %v, want ErrConversionSyntax", err)
	}
	if !dst.Valid || dst.Decimal.String() != "7.5" {
		t.Fatalf("NullDecimal mutated on error: %+v", dst)
	}
	if _, err := ExactContext().UnmarshalBinaryNull([]byte{binaryTagNull, 0x00}); !errors.Is(err, ErrConversionSyntax) {
		t.Fatalf("Context.UnmarshalBinaryNull([fc 00]) err = %v, want ErrConversionSyntax", err)
	}
}

func TestBinaryNilReceiversAndNoMutationOnError(t *testing.T) {
	t.Parallel()
	var nilDec *Decimal
	if err := nilDec.UnmarshalBinary([]byte{0x00}); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("(*Decimal)(nil).UnmarshalBinary err = %v, want ErrInvalidOperation", err)
	}
	var nilNull *NullDecimal
	if err := nilNull.UnmarshalBinary([]byte{binaryTagNull}); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("(*NullDecimal)(nil).UnmarshalBinary err = %v, want ErrInvalidOperation", err)
	}

	orig := MustParse("-9876543210.1234")
	d := orig
	if err := d.UnmarshalBinary([]byte{0xFF}); !errors.Is(err, ErrConversionSyntax) {
		t.Fatalf("corrupt err = %v, want ErrConversionSyntax", err)
	}
	assertSameCohort(t, "decimal-unchanged", d, orig)

	norig := NullOf(orig)
	n := norig
	if err := n.UnmarshalBinary([]byte{0xFF}); !errors.Is(err, ErrConversionSyntax) {
		t.Fatalf("null corrupt err = %v, want ErrConversionSyntax", err)
	}
	if !n.Valid {
		t.Fatalf("NullDecimal Valid changed on error")
	}
	assertSameCohort(t, "null-unchanged", n.Decimal, orig)
}

func TestBinaryRoundtripRandom(t *testing.T) {
	t.Parallel()
	rng := rand.New(rand.NewPCG(20261211, 613))
	exps := []int32{0, -2, -4, -1, -3, -6, -8, 1, 2, 10, -100, 1000, -100000, math.MinInt32, math.MaxInt32}
	var buf []byte

	// Exhaustive 1..16 byte inline widths + all representative exponents.
	for width := 1; width <= 16; width++ {
		for _, exp := range exps {
			for _, neg := range []bool{false, true} {
				var hi, lo uint64
				if width <= 8 {
					bitsN := uint(width * 8)
					mask := uint64(math.MaxUint64) >> (64 - bitsN)
					lo = (rng.Uint64() & mask) | (uint64(1) << (bitsN - 8))
				} else {
					lo = rng.Uint64()
					hiBits := uint((width - 8) * 8)
					mask := uint64(math.MaxUint64) >> (64 - hiBits)
					hi = (rng.Uint64() & mask) | (uint64(1) << (hiBits - 8))
				}
				d := inlineDecimal(uint128{lo: lo, hi: hi}, exp, neg)
				var err error
				buf, err = d.AppendBinary(buf[:0])
				if err != nil {
					t.Fatalf("AppendBinary(width=%d,exp=%d): %v", width, exp, err)
				}
				var got Decimal
				if err := got.UnmarshalBinary(buf); err != nil {
					t.Fatalf("UnmarshalBinary(width=%d,exp=%d,raw=%x): %v", width, exp, buf, err)
				}
				assertSameCohort(t, "inline-random", got, d)
			}
		}
	}

	// Random slow values from 3 limbs (39 digits) up to 60 limbs (~1080 digits).
	for trial := range 400 {
		limbCount := 3 + rng.IntN(58)
		limbs := make([]uint64, limbCount)
		for i := range limbs {
			limbs[i] = rng.Uint64() % decimalLimbBase
		}
		if limbCount == 3 {
			limbs[2] = 341 + rng.Uint64()%(decimalLimbBase-341)
		} else {
			limbs[limbCount-1] = 1 + rng.Uint64()%(decimalLimbBase-1)
		}
		exp := exps[trial%len(exps)]
		if trial%5 == 0 {
			exp = int32(rng.Uint32())
		}
		neg := trial%2 == 1
		d := makeSlowDecimal(limbs, exp, neg)

		var err error
		buf, err = d.AppendBinary(buf[:0])
		if err != nil {
			t.Fatalf("AppendBinary slow trial %d: %v", trial, err)
		}
		var got Decimal
		if err := got.UnmarshalBinary(buf); err != nil {
			t.Fatalf("UnmarshalBinary slow trial %d: %v", trial, err)
		}
		assertSameCohort(t, "slow-random", got, d)
	}
}

func TestBinaryUnmarshalMalformed(t *testing.T) {
	t.Parallel()
	makeSlow := func(tag byte, exp int32, limbCount uint64, limbs ...uint64) []byte {
		var b []byte
		b = append(b, tag)
		var tmp [10]byte
		n := putUvarint32(tmp[:], zigzagEncode32(exp))
		b = append(b, tmp[:n]...)
		n = putUvarint64(tmp[:], limbCount)
		b = append(b, tmp[:n]...)
		for _, v := range limbs {
			b = binary.LittleEndian.AppendUint64(b, v)
		}
		return b
	}

	malformed := []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"empty-non-nil", []byte{}},
		{"trailing-after-zero", []byte{0x00, 0x00}},
		{"trailing-after-zero-exp-2", []byte{0x20, 0x00}},
		{"negative-zero-exp-0", []byte{0x80}},
		{"negative-zero-exp-2", []byte{0xA0}},
		{"negative-zero-exp-4", []byte{0xC0}},
		{"negative-zero-varint", []byte{0xE0, 0x01}},
		{"non-minimal-inline-1byte-zero", []byte{0x01, 0x00}},
		{"non-minimal-inline-2byte-high-zero", []byte{0x22, 0x39, 0x00}},
		{"non-minimal-inline-16byte-high-zero", append([]byte{0x10}, make([]byte, 16)...)},
		{"truncated-inline-2byte", []byte{0x22, 0x39}},
		{"trailing-inline-2byte", []byte{0x22, 0x39, 0x30, 0x01}},
		{"non-minimal-varint-exp-0", []byte{0x61, 0x00, 0x01}},
		{"non-minimal-varint-exp-neg2", []byte{0x61, 0x03, 0x01}},
		{"non-minimal-varint-exp-neg4", []byte{0x61, 0x07, 0x01}},
		{"overlong-varint-exp", []byte{0x61, 0x81, 0x00, 0x01}},
		{"overflow-varint32-exp", []byte{0x61, 0xFF, 0xFF, 0xFF, 0xFF, 0x10, 0x01}},
		{"truncated-varint-exp", []byte{0x61, 0x80}},
		{"reserved-tag-0x11", []byte{0x11}},
		{"reserved-tag-0x1F", []byte{0x1F}},
		{"reserved-tag-0xFD", []byte{0xFD}},
		{"null-tag-for-decimal", []byte{binaryTagNull}},
		{"slow-truncated-header", []byte{binaryTagSlowPos}},
		{"slow-truncated-exp", []byte{binaryTagSlowPos, 0x80}},
		{"slow-truncated-count", []byte{binaryTagSlowPos, 0x00}},
		{"slow-overlong-exp", []byte{binaryTagSlowPos, 0x80, 0x00, 0x03}},
		{"slow-overlong-count", []byte{binaryTagSlowPos, 0x00, 0x83, 0x00}},
		{"slow-count-0", makeSlow(binaryTagSlowPos, 0, 0)},
		{"slow-count-1", makeSlow(binaryTagSlowPos, 0, 1, 1)},
		{"slow-count-2", makeSlow(binaryTagSlowPos, 0, 2, 1, 1)},
		{"slow-count-3-below-2pow128-top", makeSlow(binaryTagSlowPos, 0, 3, 0, 0, 339)},
		{"slow-count-3-below-2pow128-exact", makeSlow(binaryTagSlowPos, 0, 3, two128Limb0-1, two128Limb1, two128Limb2)},
		{"slow-top-zero", makeSlow(binaryTagSlowPos, 0, 4, 1, 2, 3, 0)},
		{"slow-top-at-base", makeSlow(binaryTagSlowPos, 0, 3, 0, 0, decimalLimbBase)},
		{"slow-low-limb-at-base", makeSlow(binaryTagSlowPos, 0, 4, decimalLimbBase, 0, 0, 1)},
		{"slow-mid-limb-above-base", makeSlow(binaryTagSlowNeg, -2, 4, 0, decimalLimbBase+7, 0, 1)},
		{"slow-truncated-limb-bytes", append(makeSlow(binaryTagSlowPos, 0, 3, two128Limb0, two128Limb1), 1, 2, 3)},
		{"slow-trailing-byte", append(makeSlow(binaryTagSlowPos, 0, 3, two128Limb0, two128Limb1, two128Limb2), 0x00)},
		{"slow-count-mismatch-high", makeSlow(binaryTagSlowPos, 0, 10, two128Limb0, two128Limb1, two128Limb2)},
		{"slow-count-huge-uvarint", []byte{binaryTagSlowPos, 0x00, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x01}},
		{"slow-count-overflow-uvarint64", []byte{binaryTagSlowPos, 0x00, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0x02}},
	}

	for _, tc := range malformed {
		t.Run(tc.name, func(t *testing.T) {
			var d Decimal
			err := d.UnmarshalBinary(tc.data)
			if !errors.Is(err, ErrConversionSyntax) {
				t.Fatalf("Decimal.UnmarshalBinary(%x) = (%s, %v), want ErrConversionSyntax", tc.data, d, err)
			}
			var e *Error
			if !errors.As(err, &e) || e.Condition != ConversionSyntax {
				t.Fatalf("expected *Error with ConversionSyntax, got %#v", err)
			}
			if _, err := ExactContext().UnmarshalBinary(tc.data); !errors.Is(err, ErrConversionSyntax) {
				t.Fatalf("Context.UnmarshalBinary(%x) = %v, want ErrConversionSyntax", tc.data, err)
			}
			if !bytes.Equal(tc.data, []byte{binaryTagNull}) {
				var n NullDecimal
				if err := n.UnmarshalBinary(tc.data); !errors.Is(err, ErrConversionSyntax) {
					t.Fatalf("NullDecimal.UnmarshalBinary(%x) = %v, want ErrConversionSyntax", tc.data, err)
				}
			}
		})
	}

	// Random adversarial fuzz-like byte streams: must never panic, and any
	// accepted byte sequence must round-trip identically!
	rng := rand.New(rand.NewPCG(20261211, 999))
	for range 20000 {
		n := rng.IntN(48)
		raw := make([]byte, n)
		for i := range raw {
			raw[i] = byte(rng.Uint32())
		}
		var d Decimal
		if err := d.UnmarshalBinary(raw); err == nil {
			re, merr := d.MarshalBinary()
			if merr != nil {
				t.Fatalf("MarshalBinary after accepting %x failed: %v", raw, merr)
			}
			if !bytes.Equal(re, raw) {
				t.Fatalf("non-canonical accepted! input=%x re-marshaled=%x (%s)", raw, re, d)
			}
		}
		var nd NullDecimal
		if err := nd.UnmarshalBinary(raw); err == nil {
			re, merr := nd.MarshalBinary()
			if merr != nil {
				t.Fatalf("NullDecimal.MarshalBinary after accepting %x failed: %v", raw, merr)
			}
			if !bytes.Equal(re, raw) {
				t.Fatalf("NullDecimal non-canonical accepted! input=%x re-marshaled=%x", raw, re)
			}
		}
	}
}

func TestBinaryContextBudgets(t *testing.T) {
	t.Parallel()
	inlineVal := MustParse("123456.78") // 8 digits, 4 wire bytes
	inlineRaw, err := inlineVal.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}

	// 100-digit slow value (6 limbs, 51 wire bytes).
	slowVal := MustParse("-" + strings.Repeat("9", 100) + "E-10")
	slowRaw, err := slowVal.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}

	checkBudgetRefusal := func(name string, b Budget, raw []byte, wantAxis BudgetAxis, wantLimit uint64) {
		t.Helper()
		ctx := BudgetContext(b)
		_, err := ctx.UnmarshalBinary(raw)
		if !errors.Is(err, ErrInsufficientStorage) {
			t.Fatalf("%s: err = %v, want ErrInsufficientStorage", name, err)
		}
		var e *Error
		if !errors.As(err, &e) {
			t.Fatalf("%s: not *Error: %T", name, err)
		}
		if e.Resource != wantAxis || e.Limit != wantLimit {
			t.Fatalf("%s: Resource=%v Limit=%d, want Resource=%v Limit=%d", name, e.Resource, e.Limit, wantAxis, wantLimit)
		}
		// Null variant refuses identically.
		_, nerr := ctx.UnmarshalBinaryNull(raw)
		var ne *Error
		if !errors.Is(nerr, ErrInsufficientStorage) || !errors.As(nerr, &ne) || ne.Resource != wantAxis || ne.Limit != wantLimit {
			t.Fatalf("%s/null: got (%v, %+v), want axis=%v limit=%d", name, nerr, ne, wantAxis, wantLimit)
		}
	}

	// Inline refusals.
	checkBudgetRefusal("inline-input-bytes", Budget{MaxInputBytes: 3}, inlineRaw, AxisInputBytes, 3)
	checkBudgetRefusal("inline-input-digits", Budget{MaxInputDigits: 7}, inlineRaw, AxisInputDigits, 7)
	checkBudgetRefusal("inline-digits", Budget{MaxDigits: 7}, inlineRaw, AxisDigits, 7)

	// Inline exact-boundary admission.
	got, err := BudgetContext(Budget{MaxInputBytes: uint64(len(inlineRaw)), MaxInputDigits: 8, MaxDigits: 8, MaxWork: 1, MaxAllocBytes: 1}).UnmarshalBinary(inlineRaw)
	if err != nil {
		t.Fatalf("inline exact budget refused: %v", err)
	}
	assertSameCohort(t, "inline-exact-budget", got, inlineVal)

	// Slow refusals on every axis (BEFORE allocating!).
	checkBudgetRefusal("slow-input-bytes", Budget{MaxInputBytes: uint64(len(slowRaw) - 1)}, slowRaw, AxisInputBytes, uint64(len(slowRaw)-1))
	checkBudgetRefusal("slow-input-digits", Budget{MaxInputDigits: 99}, slowRaw, AxisInputDigits, 99)
	checkBudgetRefusal("slow-digits", Budget{MaxDigits: 99}, slowRaw, AxisDigits, 99)
	checkBudgetRefusal("slow-work", Budget{MaxWork: 5}, slowRaw, AxisWork, 5)
	checkBudgetRefusal("slow-alloc", Budget{MaxAllocBytes: 16}, slowRaw, AxisAllocBytes, 16)

	// Slow exact-boundary admission.
	gotSlow, err := BudgetContext(Budget{
		MaxInputBytes:  uint64(len(slowRaw)),
		MaxInputDigits: 100,
		MaxDigits:      100,
		MaxWork:        6,
		MaxAllocBytes:  1024,
	}).UnmarshalBinary(slowRaw)
	if err != nil {
		t.Fatalf("slow exact budget refused: %v", err)
	}
	assertSameCohort(t, "slow-exact-budget", gotSlow, slowVal)

	// NullDecimal NULL respects MaxInputBytes.
	if gotNull, err := BudgetContext(Budget{MaxInputBytes: 1}).UnmarshalBinaryNull([]byte{binaryTagNull}); err != nil || gotNull.Valid {
		t.Fatalf("NULL MaxInputBytes=1 got (%+v, %v)", gotNull, err)
	}
	if _, err := BudgetContext(Budget{MaxInputBytes: 1}).UnmarshalBinaryNull([]byte{binaryTagNull, 0x00}); !errors.Is(err, ErrInsufficientStorage) {
		t.Fatalf("NULL 2B with MaxInputBytes=1 err = %v, want ErrInsufficientStorage", err)
	}
}

func BenchmarkBinaryRoundtripInline(b *testing.B) {
	cases := []struct {
		name string
		val  Decimal
	}{
		{"zero", Zero()},
		{"money_123.45_3B", MustParse("123.45")},
		{"money_123456.78_4B", MustParse("123456.78")},
		{"money_12345678.90_5B", MustParse("12345678.90")},
		{"dec128_34d", MustParse("-12345678901234567890123456789012.34")},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			var buf [32]byte
			var out Decimal
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				enc, err := tc.val.AppendBinary(buf[:0])
				if err != nil {
					b.Fatal(err)
				}
				if err := out.UnmarshalBinary(enc); err != nil {
					b.Fatal(err)
				}
			}
			if out.Exponent() != tc.val.Exponent() {
				b.Fatal("mismatch")
			}
		})
	}
}

func BenchmarkBinaryRoundtripSlow(b *testing.B) {
	cases := []struct {
		name string
		val  Decimal
	}{
		{"50d_3limbs", MustParse(strings.Repeat("9", 50) + "E-10")},
		{"200d_12limbs", MustParse("-" + strings.Repeat("7", 200) + "E-20")},
		{"1000d_56limbs", MustParse(strings.Repeat("3", 1000) + "E-100")},
	}
	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			raw, err := tc.val.MarshalBinary()
			if err != nil {
				b.Fatal(err)
			}
			buf := make([]byte, 0, len(raw))
			var out Decimal
			b.SetBytes(int64(len(raw)))
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				enc, err := tc.val.AppendBinary(buf[:0])
				if err != nil {
					b.Fatal(err)
				}
				if err := out.UnmarshalBinary(enc); err != nil {
					b.Fatal(err)
				}
			}
			if out.Exponent() != tc.val.Exponent() {
				b.Fatal("mismatch")
			}
		})
	}
}
