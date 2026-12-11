// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"encoding/binary"
	"math"
	"math/bits"
	"slices"

	"github.com/0xCarbon/decimal/internal/tariff"
)

// Compact self-delimiting binary wire format:
//
//   - 0x00: canonical zero (0E0), 1 byte total.
//   - Inline tag (tag & 0x1F <= 16):
//     bit 7:     sign (0 = non-negative, 1 = negative; forbidden when coeffLen == 0)
//     bits 6..5: exponent code
//     00 -> exp = 0
//     01 -> exp = -2
//     10 -> exp = -4
//     11 -> canonical zigzag uvarint32 exponent follows (must not be 0, -2, -4)
//     bits 4..0: coeffLen in 0..16 (0 = zero coefficient; 1..16 = minimal little-endian
//     unsigned coefficient bytes with coeff[coeffLen-1] != 0)
//   - 0xFC: NullDecimal SQL NULL (1 byte total; invalid for Decimal.UnmarshalBinary).
//   - 0xFE / 0xFF: slow positive / negative Decimal (magnitude >= 2^128):
//     canonical zigzag uvarint32 exponent
//     canonical uvarint64 limbCount (>= 3, limbCount*8 == remaining bytes)
//     limbCount little-endian uint64 base-10^18 limbs (each < 10^18, top != 0, value >= 2^128)
//
// Every valid Decimal has a unique canonical binary encoding; unmarshaling
// preserves cohort exponent and rejects truncated, trailing, overlong,
// unnormalized, negative-zero, out-of-range-limb, and non-minimal encodings
// with *Error wrapping ErrConversionSyntax.
const (
	binaryTagNull      byte = 0xFC
	binaryTagSlowPos   byte = 0xFE
	binaryTagSlowNeg   byte = 0xFF
	binarySignBit      byte = 0x80
	binaryExpVarint    byte = 0x60
	binaryCoeffLenMask byte = 0x1F

	// 2^128 = 340*10^36 + 282366920938463463*10^18 + 374607431768211456.
	two128Limb0 uint64 = 374_607_431_768_211_456
	two128Limb1 uint64 = 282_366_920_938_463_463
	two128Limb2 uint64 = 340
)

// AppendBinary implements encoding.BinaryAppender. It appends the canonical
// compact binary encoding of d to b, preserving cohort exponent. On error it
// returns b unchanged.
func (d Decimal) AppendBinary(b []byte) ([]byte, error) {
	if d.slow == nil {
		if d.words.hi == 0 {
			lo := d.words.lo
			exp := d.exponent()
			if u := uint32(-exp); u <= 4 && u&1 == 0 {
				start := len(b)
				if lo == 0 {
					if cap(b)-start >= 1 {
						b = b[:start+1]
						b[start] = byte(u << 4)
						return b, nil
					}
					return append(b, byte(u<<4)), nil
				}
				n := (bits.Len64(lo) + 7) >> 3
				if cap(b)-start >= 1+n {
					b = b[:start+1+n]
					tail := b[start:]
					tail[0] = (byte(d.meta>>56) & binarySignBit) | byte(u<<4) | byte(n)
					putLittleEndianShort(tail[1:], lo)
					return b, nil
				}
			}
		}
		return d.appendBinaryInlineGeneral(b), nil
	}
	return d.appendBinarySlow(b, "AppendBinary")
}

// MarshalBinary implements encoding.BinaryMarshaler. It returns the canonical
// compact binary encoding of d as an owned byte slice, preserving cohort
// exponent.
func (d Decimal) MarshalBinary() ([]byte, error) {
	if d.slow == nil {
		var stack [22]byte
		encoded, _ := d.AppendBinary(stack[:0])
		out := make([]byte, len(encoded))
		copy(out, encoded)
		return out, nil
	}
	return d.appendBinarySlow(nil, "MarshalBinary")
}

// UnmarshalBinary implements encoding.BinaryUnmarshaler. It decodes the
// compact binary encoding into d, preserving cohort exponent, and mutates d
// only on success. It never retains data.
func (d *Decimal) UnmarshalBinary(data []byte) error {
	if d != nil && len(data) > 0 {
		tag := data[0]
		if tag == 0 {
			if len(data) == 1 {
				*d = Decimal{}
				return nil
			}
		} else {
			n := int(tag & binaryCoeffLenMask)
			expCode := (tag >> 5) & 3
			if expCode < 3 && len(data) == 1+n {
				if n == 0 {
					if tag&binarySignBit == 0 {
						*d = zeroDecimal(-int32(expCode) << 1)
						return nil
					}
				} else if n <= 8 && data[n] != 0 {
					*d = Decimal{
						words: uint128{lo: littleEndianShort(data[1:])},
						meta:  packSignExponent(-int32(expCode)<<1, tag&binarySignBit != 0),
					}
					return nil
				} else if n <= 16 && data[n] != 0 {
					*d = Decimal{
						words: littleEndian128(data[1:]),
						meta:  packSignExponent(-int32(expCode)<<1, tag&binarySignBit != 0),
					}
					return nil
				}
			}
		}
	}
	return d.unmarshalBinaryFallback(data)
}

// UnmarshalBinary decodes a compact binary Decimal under c's Budget
// (MaxInputBytes, MaxInputDigits, MaxDigits, MaxAllocBytes, MaxWork), refusing
// over-budget slow payloads before allocating.
func (c Context) UnmarshalBinary(data []byte) (Decimal, error) {
	return unmarshalBinary(data, c.Budget(), "Context.UnmarshalBinary")
}

// AppendBinary implements encoding.BinaryAppender for NullDecimal. An invalid
// (NULL) NullDecimal encodes as a single byte (0xFC); a valid NullDecimal
// encodes identically to its Decimal.
func (n NullDecimal) AppendBinary(b []byte) ([]byte, error) {
	if !n.Valid {
		return append(b, binaryTagNull), nil
	}
	return n.Decimal.AppendBinary(b)
}

// MarshalBinary implements encoding.BinaryMarshaler for NullDecimal.
func (n NullDecimal) MarshalBinary() ([]byte, error) {
	if !n.Valid {
		return []byte{binaryTagNull}, nil
	}
	return n.Decimal.MarshalBinary()
}

// UnmarshalBinary implements encoding.BinaryUnmarshaler for NullDecimal. It
// decodes the NULL tag (0xFC) to an invalid NullDecimal and any valid Decimal
// binary encoding to a valid NullDecimal. On error n is unchanged.
func (n *NullDecimal) UnmarshalBinary(data []byte) error {
	if n != nil && len(data) > 0 {
		tag := data[0]
		if tag == binaryTagNull {
			if len(data) == 1 {
				*n = NullDecimal{}
				return nil
			}
		} else if tag == 0 {
			if len(data) == 1 {
				*n = NullDecimal{Valid: true}
				return nil
			}
		} else {
			k := int(tag & binaryCoeffLenMask)
			expCode := (tag >> 5) & 3
			if k <= 16 && expCode < 3 && len(data) == 1+k {
				if k == 0 {
					if tag&binarySignBit == 0 {
						*n = NullDecimal{Decimal: zeroDecimal(-int32(expCode) << 1), Valid: true}
						return nil
					}
				} else if data[k] != 0 {
					*n = NullDecimal{
						Decimal: Decimal{
							words: littleEndian128(data[1:]),
							meta:  packSignExponent(-int32(expCode)<<1, tag&binarySignBit != 0),
						},
						Valid: true,
					}
					return nil
				}
			}
		}
	}
	return n.unmarshalBinaryFallback(data)
}

// UnmarshalBinaryNull decodes a compact binary NullDecimal (including NULL)
// under c's Budget (MaxInputBytes, MaxInputDigits, MaxDigits, MaxAllocBytes,
// MaxWork).
func (c Context) UnmarshalBinaryNull(data []byte) (NullDecimal, error) {
	const op = "Context.UnmarshalBinaryNull"
	budget := c.Budget()
	if budget.MaxInputBytes != 0 && uint64(len(data)) > budget.MaxInputBytes {
		return NullDecimal{}, budgetError(op, AxisInputBytes, budget.MaxInputBytes)
	}
	if len(data) > 0 && data[0] == binaryTagNull {
		if len(data) != 1 {
			return NullDecimal{}, newError(op, ErrConversionSyntax)
		}
		return NullDecimal{}, nil
	}
	v, err := unmarshalBinary(data, budget, op)
	if err != nil {
		return NullDecimal{}, err
	}
	return NullOf(v), nil
}

//go:noinline
func (d *Decimal) unmarshalBinaryFallback(data []byte) error {
	if d == nil {
		return newError("UnmarshalBinary", ErrInvalidOperation)
	}
	v, err := unmarshalBinary(data, Budget{}, "UnmarshalBinary")
	if err != nil {
		return err
	}
	*d = v
	return nil
}

//go:noinline
func (n *NullDecimal) unmarshalBinaryFallback(data []byte) error {
	if n == nil {
		return newError("UnmarshalBinary", ErrInvalidOperation)
	}
	if len(data) > 0 && data[0] == binaryTagNull {
		if len(data) != 1 {
			return newError("UnmarshalBinary", ErrConversionSyntax)
		}
		*n = NullDecimal{}
		return nil
	}
	v, err := unmarshalBinary(data, Budget{}, "UnmarshalBinary")
	if err != nil {
		return err
	}
	*n = NullDecimal{Decimal: v, Valid: true}
	return nil
}

//go:noinline
func (d Decimal) appendBinaryInlineGeneral(b []byte) []byte {
	hi, lo := d.words.hi, d.words.lo
	exp := d.exponent()
	sign := byte(d.meta>>56) & binarySignBit

	var coeffLen int
	if hi != 0 {
		coeffLen = 8 + (bits.Len64(hi)+7)>>3
	} else if lo != 0 {
		coeffLen = (bits.Len64(lo) + 7) >> 3
	}

	var tag byte
	var zz uint32
	expLen := 0
	if u := uint32(-exp); u <= 4 && u&1 == 0 {
		tag = sign | byte(u<<4) | byte(coeffLen)
	} else {
		tag = sign | binaryExpVarint | byte(coeffLen)
		zz = zigzagEncode32(exp)
		expLen = uvarintLen32(zz)
	}

	need := 1 + expLen + coeffLen
	start := len(b)
	if cap(b)-start >= need {
		b = b[:start+need]
	} else {
		b = slices.Grow(b, need)[:start+need]
	}
	tail := b[start:]
	tail[0] = tag
	pos := 1
	if expLen > 0 {
		pos += putUvarint32(tail[1:], zz)
	}
	if hi != 0 {
		binary.LittleEndian.PutUint64(tail[pos:pos+8], lo)
		putLittleEndianShort(tail[pos+8:], hi)
	} else if lo != 0 {
		putLittleEndianShort(tail[pos:], lo)
	}
	return b
}

//go:noinline
func (d Decimal) appendBinarySlow(b []byte, op string) ([]byte, error) {
	limbs := d.slowLimbs()
	zz := zigzagEncode32(d.exponent())
	count := uint64(len(limbs))
	hdrLen := 1 + uvarintLen32(zz) + uvarintLen64(count)
	payloadLen := count * 8
	total := uint64(hdrLen) + payloadLen

	rt := tariff.RuntimeTarget()
	if rt.MaxObjectBytes == 0 || total > uint64(math.MaxInt-len(b)) || uint64(len(b))+total > rt.MaxObjectBytes {
		return b, newError(op, ErrInsufficientStorage)
	}

	need := int(total)
	start := len(b)
	if cap(b)-start >= need {
		b = b[:start+need]
	} else if start == 0 {
		b = make([]byte, need)
	} else {
		b = slices.Grow(b, need)[:start+need]
	}
	tail := b[start:]
	if d.negative() {
		tail[0] = binaryTagSlowNeg
	} else {
		tail[0] = binaryTagSlowPos
	}
	pos := 1
	pos += putUvarint32(tail[pos:], zz)
	pos += putUvarint64(tail[pos:], count)
	p := tail[pos:]
	for _, v := range limbs {
		binary.LittleEndian.PutUint64(p, v)
		p = p[8:]
	}
	return b, nil
}

func unmarshalBinary(data []byte, budget Budget, op string) (Decimal, error) {
	if budget.MaxInputBytes != 0 && uint64(len(data)) > budget.MaxInputBytes {
		return Decimal{}, budgetError(op, AxisInputBytes, budget.MaxInputBytes)
	}
	if len(data) == 0 {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	tag := data[0]
	if tag == binaryTagSlowPos || tag == binaryTagSlowNeg {
		return unmarshalBinarySlow(data, tag == binaryTagSlowNeg, budget, op)
	}
	n := int(tag & binaryCoeffLenMask)
	if n > 16 {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	neg := tag&binarySignBit != 0
	if n == 0 && neg {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	expCode := (tag >> 5) & 3
	var exp int32
	pos := 1
	if expCode < 3 {
		exp = -int32(expCode) << 1
	} else {
		zz, en, ok := decodeUvarint32(data[1:])
		if !ok {
			return Decimal{}, newError(op, ErrConversionSyntax)
		}
		exp = zigzagDecode32(zz)
		if u := uint32(-exp); u <= 4 && u&1 == 0 {
			return Decimal{}, newError(op, ErrConversionSyntax)
		}
		pos += en
	}
	if len(data)-pos != n {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	var d Decimal
	if n == 0 {
		d = zeroDecimal(exp)
	} else {
		coeff := data[pos:]
		if coeff[n-1] == 0 {
			return Decimal{}, newError(op, ErrConversionSyntax)
		}
		d = Decimal{
			words: littleEndian128(coeff),
			meta:  packSignExponent(exp, neg),
		}
	}
	if budget != (Budget{}) {
		digits := d.CoefficientDigits()
		if budget.MaxInputDigits != 0 && digits > budget.MaxInputDigits {
			return Decimal{}, budgetError(op, AxisInputDigits, budget.MaxInputDigits)
		}
		if budget.MaxDigits != 0 && digits > budget.MaxDigits {
			return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
		}
		if budget.MaxWork != 0 && 1 > budget.MaxWork {
			return Decimal{}, budgetError(op, AxisWork, budget.MaxWork)
		}
	}
	return d, nil
}

func unmarshalBinarySlow(data []byte, neg bool, budget Budget, op string) (Decimal, error) {
	zz, en, ok := decodeUvarint32(data[1:])
	if !ok {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	exp := zigzagDecode32(zz)
	pos := 1 + en

	limbCount, cn, ok := decodeUvarint64(data[pos:])
	if !ok {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	pos += cn

	rem := uint64(len(data) - pos)
	if limbCount < 3 || rem%8 != 0 || limbCount != rem/8 {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	if limbCount > maxPhysicalLimbs {
		return Decimal{}, newError(op, ErrInsufficientStorage)
	}

	payload := data[pos:]
	top := binary.LittleEndian.Uint64(payload[(limbCount-1)*8:])
	if top == 0 || top >= decimalLimbBase {
		return Decimal{}, newError(op, ErrConversionSyntax)
	}
	if limbCount == 3 {
		lo := binary.LittleEndian.Uint64(payload[0:8])
		mid := binary.LittleEndian.Uint64(payload[8:16])
		if lo >= decimalLimbBase || mid >= decimalLimbBase || !slowLimbs3AtLeast2Pow128(lo, mid, top) {
			return Decimal{}, newError(op, ErrConversionSyntax)
		}
	}

	digits := (limbCount-1)*decimalLimbDigits + uint64(wordDigits(top))
	if budget.MaxInputDigits != 0 && digits > budget.MaxInputDigits {
		return Decimal{}, budgetError(op, AxisInputDigits, budget.MaxInputDigits)
	}
	if budget.MaxDigits != 0 && digits > budget.MaxDigits {
		return Decimal{}, budgetError(op, AxisDigits, budget.MaxDigits)
	}
	if budget.MaxWork != 0 && limbCount > budget.MaxWork {
		return Decimal{}, budgetError(op, AxisWork, budget.MaxWork)
	}
	rt := tariff.RuntimeTarget()
	if rt.MaxObjectBytes == 0 {
		return Decimal{}, newError(op, ErrInsufficientStorage)
	}
	if objBytes, ok := tariff.RoundPage(limbCount*8 + slowHolderBytes); !ok || objBytes > rt.MaxObjectBytes {
		return Decimal{}, newError(op, ErrInsufficientStorage)
	}
	if err := publishAllocCheck(budgetArith(budget), digits, limbCount, op); err != nil {
		return Decimal{}, err
	}

	out := make([]uint64, int(limbCount))
	p := payload
	for i := range out {
		v := binary.LittleEndian.Uint64(p)
		if v >= decimalLimbBase {
			return Decimal{}, newError(op, ErrConversionSyntax)
		}
		out[i] = v
		p = p[8:]
	}
	return makeSlowDecimal(out, exp, neg), nil
}

func slowLimbs3AtLeast2Pow128(lo, mid, top uint64) bool {
	if top != two128Limb2 {
		return top > two128Limb2
	}
	if mid != two128Limb1 {
		return mid > two128Limb1
	}
	return lo >= two128Limb0
}

// littleEndianShort reads 1..8 little-endian bytes into a uint64 using
// overlapping word loads.
func littleEndianShort(b []byte) uint64 {
	n := len(b)
	switch {
	case n == 8:
		return binary.LittleEndian.Uint64(b)
	case n >= 4:
		return uint64(binary.LittleEndian.Uint32(b)) | uint64(binary.LittleEndian.Uint32(b[n-4:]))<<(uint(n-4)*8)
	case n >= 2:
		return uint64(binary.LittleEndian.Uint16(b)) | uint64(binary.LittleEndian.Uint16(b[n-2:]))<<(uint(n-2)*8)
	default:
		return uint64(b[0])
	}
}

// putLittleEndianShort writes the lowest len(dst) bytes (1..8) of v in
// little-endian order using overlapping word stores.
func putLittleEndianShort(dst []byte, v uint64) {
	n := len(dst)
	switch {
	case n == 8:
		binary.LittleEndian.PutUint64(dst, v)
	case n >= 4:
		binary.LittleEndian.PutUint32(dst, uint32(v))
		binary.LittleEndian.PutUint32(dst[n-4:], uint32(v>>(uint(n-4)*8)))
	case n >= 2:
		binary.LittleEndian.PutUint16(dst, uint16(v))
		binary.LittleEndian.PutUint16(dst[n-2:], uint16(v>>(uint(n-2)*8)))
	case n == 1:
		dst[0] = byte(v)
	}
}

func zigzagEncode32(e int32) uint32 {
	return (uint32(e) << 1) ^ uint32(e>>31)
}

func zigzagDecode32(u uint32) int32 {
	return int32((u >> 1) ^ -(u & 1))
}

func uvarintLen32(v uint32) int {
	switch {
	case v < 1<<7:
		return 1
	case v < 1<<14:
		return 2
	case v < 1<<21:
		return 3
	case v < 1<<28:
		return 4
	default:
		return 5
	}
}

func putUvarint32(dst []byte, v uint32) int {
	i := 0
	for v >= 0x80 {
		dst[i] = byte(v) | 0x80
		v >>= 7
		i++
	}
	dst[i] = byte(v)
	return i + 1
}

func decodeUvarint32(b []byte) (uint32, int, bool) {
	if len(b) == 0 {
		return 0, 0, false
	}
	if b[0] < 0x80 {
		return uint32(b[0]), 1, true
	}
	var x uint32
	var s uint
	for i := 0; i < len(b) && i < 5; i++ {
		c := b[i]
		if c < 0x80 {
			if i > 0 && c == 0 {
				return 0, 0, false
			}
			if i == 4 && c > 0x0F {
				return 0, 0, false
			}
			return x | uint32(c)<<s, i + 1, true
		}
		x |= uint32(c&0x7F) << s
		s += 7
	}
	return 0, 0, false
}

func uvarintLen64(v uint64) int {
	n := 1
	for v >= 0x80 {
		v >>= 7
		n++
	}
	return n
}

func putUvarint64(dst []byte, v uint64) int {
	i := 0
	for v >= 0x80 {
		dst[i] = byte(v) | 0x80
		v >>= 7
		i++
	}
	dst[i] = byte(v)
	return i + 1
}

func decodeUvarint64(b []byte) (uint64, int, bool) {
	if len(b) == 0 {
		return 0, 0, false
	}
	if b[0] < 0x80 {
		return uint64(b[0]), 1, true
	}
	var x uint64
	var s uint
	for i := 0; i < len(b) && i < 10; i++ {
		c := b[i]
		if c < 0x80 {
			if i > 0 && c == 0 {
				return 0, 0, false
			}
			if i == 9 && c > 1 {
				return 0, 0, false
			}
			return x | uint64(c)<<s, i + 1, true
		}
		x |= uint64(c&0x7F) << s
		s += 7
	}
	return 0, 0, false
}
