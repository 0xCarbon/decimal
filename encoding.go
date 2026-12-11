// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"database/sql/driver"
	"math"

	coretext "github.com/0xCarbon/decimal/core/text"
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
		if d.words.hi == 0 {
			if frac, ok := isPlain16Canonical(d.words.lo, d.exponent()); ok {
				return coretext.AppendPlain16(b, d.words.lo, frac, d.negative()), nil
			}
		}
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
			e := d.exponent()
			if frac, ok := isPlain16Canonical(w, e); ok {
				var b [24]byte
				size := coretext.FormatPlain16(&b, w, frac, d.negative())
				text := make([]byte, size)
				copy(text, b[:size])
				return text, nil
			}
			n := wordDigits(w)
			if e <= 0 && -int64(e) <= int64(n)+5 {
				frac := int(-int64(e))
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
