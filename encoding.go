// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"database/sql/driver"
	"encoding/binary"
	"math"
)

// UnmarshalText parses raw decimal bytes and replaces d only on success.
// It owns the parsed coefficient, never retains the caller's byte slice and
// copies it only into an *Error.
func (d *Decimal) UnmarshalText(text []byte) error {
	if d == nil {
		return newError("UnmarshalText", ErrInvalidOperation)
	}
	parsed, err := parseWithBudget(text, textLimits{}, "UnmarshalText")
	if err != nil {
		return err
	}
	*d = parsed
	return nil
}

// Value returns the checked canonical decimal text as a string driver value.
func (d Decimal) Value() (driver.Value, error) {
	text, err := d.text(0, math.MaxInt)
	if err != nil {
		return nil, err
	}
	return text, nil
}

// AppendText implements encoding.TextAppender. It appends the checked
// canonical text to b; on refusal it returns b unchanged and the error.
func (d Decimal) AppendText(b []byte) ([]byte, error) {
	if d.slow == nil {
		return d.appendInlineText(b, 0)
	}
	return d.appendSlowText(b)
}

// MarshalText returns the checked canonical decimal text as owned bytes.
func (d Decimal) MarshalText() ([]byte, error) {
	return d.marshalCanonical()
}

// marshalCanonical returns exactly sized owned canonical text bytes: one
// exact allocation, filled once.
func (d Decimal) marshalCanonical() ([]byte, error) {
	if d.slow == nil {
		if d.words.hi == 0 {
			w := d.words.lo
			e := int64(d.exponent())
			if w < 1e8 && (e == 0 || e == -2 || e == -3 || (e == -1 && w < 1e7)) {
				z := packEightDigits(uint32(w))
				neg := uint64(d.meta) >> 63
				var lo, hi uint64
				var size int
				switch e {
				case 0:
					lo, hi, size = alignPackedInt(z, neg)
				case -2:
					if w < 1e7 {
						lo, hi, size = alignPackedFrac7(z, neg, 0xffff_0000_0000_0000, uint64('.')<<40, 0x0000_00ff_ffff_ffff, 1<<40)
					} else {
						lo, hi, size = alignPackedFrac8(z, neg, 0x0000_ffff_ffff_ffff, uint64('.')<<48, 0x00ff_0000_0000_0000)
					}
				case -3:
					if w < 1e7 {
						lo, hi, size = alignPackedFrac7(z, neg, 0xffff_ff00_0000_0000, uint64('.')<<32, 0x0000_0000_ffff_ffff, 1<<32)
					} else {
						lo, hi, size = alignPackedFrac8(z, neg, 0x0000_00ff_ffff_ffff, uint64('.')<<40, 0x00ff_ff00_0000_0000)
					}
				default: // e == -1 && w < 1e7
					lo, hi, size = alignPackedFrac7(z, neg, 0xff00_0000_0000_0000, uint64('.')<<48, 0x0000_ffff_ffff_ffff, 1<<48)
				}
				var b [16]byte
				binary.LittleEndian.PutUint64(b[0:8], lo)
				binary.LittleEndian.PutUint64(b[8:16], hi)
				text := make([]byte, size)
				copy(text, b[:size])
				return text, nil
			}
			n := wordDigits(w)
			if e <= 0 && -e <= int64(n)+5 {
				frac := int(-e)
				size := plainTextSize(n, frac)
				if d.negative() {
					size++
				}
				text := make([]byte, size)
				emitInlinePlain(text, w, frac, d.negative())
				return text, nil
			}
			text := make([]byte, d.inlineTextSize(n))
			d.emitWordText(text, n)
			return text, nil
		}
		c := splitWide(d.words)
		text := make([]byte, d.inlineTextSize(c.n))
		d.emitWideText(text, c)
		return text, nil
	}
	return d.marshalCanonicalSlow()
}

//go:noinline
func (d Decimal) marshalCanonicalSlow() ([]byte, error) {
	layout, err := d.slowTextLayout(0, math.MaxInt)
	if err != nil {
		return nil, err
	}
	text := make([]byte, layout.size)
	layout.emit(text, nil)
	return text, nil
}
