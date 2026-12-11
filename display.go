// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"fmt"
	"io"
	"math"
	"math/bits"
	"strings"

	coretext "github.com/0xCarbon/decimal/core/text"
	"github.com/0xCarbon/decimal/internal/codec"
	"github.com/0xCarbon/decimal/internal/tariff"
)

// displayOptions is the internal display configuration combining rounding
// mode and per-call budget. Public callers pass mode directly to Decimal
// methods or attach a Budget to a Context.
type displayOptions struct {
	Mode   RoundingMode
	Budget Budget
}

func displayFailure(op string, cause ErrorCode) (string, error) {
	return "", newError(op, cause)
}

// Fixed renders exactly places decimal places, rounding once under mode.
// Zero places renders an integer; negative places returns ErrInvalidContext.
func (d Decimal) Fixed(places int32, mode RoundingMode) (string, error) {
	if places < 0 {
		return displayFailure("Fixed", ErrInvalidContext)
	}
	if mode == TiesToEven {
		return d.fixedTiesToEvenFast(uint64(places), "Fixed")
	}
	return d.fixedWithOptions(uint64(places), displayOptions{Mode: mode}, "Fixed")
}

// Fixed renders d with exactly places decimal places, rounding once under c's
// rounding mode and bounded by c's Budget.
func (c Context) Fixed(d Decimal, places int32) (string, error) {
	if places < 0 {
		return displayFailure("Context.Fixed", ErrInvalidContext)
	}
	return d.fixedWithOptions(uint64(places), displayOptions{Mode: c.rounding, Budget: c.Budget()}, "Context.Fixed")
}

func (d Decimal) fixedTiesToEvenFast(fractionalDigits uint64, op string) (string, error) {
	// Fused one-word fast path matching fixedTiesToEvenRound's exact domain:
	// one-word inline value, at most 19 places, scale shift in [-19, 19]
	// with product fitting 64 bits. Everything else defers to fixedFallback.
	if d.slow != nil {
		return d.display(displayFixed, fractionalDigits, displayOptions{}, op)
	}
	if d.words.hi == 0 && fractionalDigits <= 19 {
		w := d.words.lo
		var q uint64
		ok := true
		if w != 0 {
			switch shift := int64(d.exponent()) + int64(fractionalDigits); {
			case shift == 0:
				q = w
			case shift == -1:
				q = w / 10
				r := w - q*10
				_, up := bits.Sub64(5, r+(q&1), 0)
				q += up
			case shift < 0:
				if shift < -19 {
					ok = false
				} else {
					cut := int(-shift)
					var r uint64
					q, r = divPow10Word(w, cut)
					_, up := bits.Sub64(pow10Words[cut]>>1, r+(q&1), 0)
					q += up
				}
			case shift <= 19:
				var high uint64
				high, q = bits.Mul64(w, pow10Words[shift])
				ok = high == 0
			default:
				ok = false
			}
		}
		if ok {
			if fractionalDigits <= 8 && q < 1e16 {
				var buf [24]byte
				n := coretext.FormatPlain16(&buf, q, int(fractionalDigits), d.negative() && q != 0)
				return string(buf[:n]), nil
			}
			var buf [24]byte
			i := emitInlinePlain(buf[:], q, int(fractionalDigits), d.negative() && q != 0)
			return string(buf[i:]), nil
		}
	}
	return d.fixedFallback(fractionalDigits, op)
}

func (d Decimal) fixedFallback(fractionalDigits uint64, op string) (string, error) {
	if d.slow == nil {
		var buf [inlineTextMax]byte
		if i, ok := d.fixedInline(&buf, fractionalDigits, TiesToEven, displayLimits{}); ok {
			return string(buf[i:]), nil
		}
	}
	return d.display(displayFixed, fractionalDigits, displayOptions{}, op)
}

func (d Decimal) fixedWithOptions(fractionalDigits uint64, options displayOptions, op string) (string, error) {
	if options.Mode == TiesToEven {
		if options.Budget == (Budget{}) {
			return d.fixedTiesToEvenFast(fractionalDigits, op)
		}
		if text, ok := d.fixedTiesToEvenAdmitted(fractionalDigits, budgetDisplay(options.Budget)); ok {
			return text, nil
		}
	}
	return d.fixedWithOptionsFallback(fractionalDigits, options, op)
}

//go:noinline
func (d Decimal) fixedWithOptionsFallback(fractionalDigits uint64, options displayOptions, op string) (string, error) {
	if d.slow == nil {
		var buf [inlineTextMax]byte
		if i, ok := d.fixedInline(&buf, fractionalDigits, options.Mode, budgetDisplay(options.Budget)); ok {
			return string(buf[i:]), nil
		}
	}
	return d.display(displayFixed, fractionalDigits, options, op)
}

// fixedTiesToEvenAdmitted serves FixedWithOptions under TiesToEven for a
// one-word inline value and at most 19 places; ok=false defers to the
// planner (including when the budget does not admit the text, before any
// allocation).
func (d Decimal) fixedTiesToEvenAdmitted(places uint64, budget displayLimits) (string, bool) {
	q, negative, ok := d.fixedTiesToEvenRound(places)
	if !ok {
		return "", false
	}
	// q < 2^64 has at most 20 digits, so the text is at most 22 bytes.
	var buf [24]byte
	i := emitInlinePlain(buf[:], q, int(places), negative)
	if !budget.admitsWord(d.words.lo, len(buf)-i) {
		return "", false
	}
	return string(buf[i:]), true
}

// appendFixedTiesToEven is fixedTiesToEvenAdmitted appending to dst, which
// it leaves unchanged when it defers.
func (d Decimal) appendFixedTiesToEven(dst []byte, places uint64, budget displayLimits) ([]byte, bool) {
	q, negative, ok := d.fixedTiesToEvenRound(places)
	if !ok {
		return dst, false
	}
	if places <= 8 && q < 1e16 {
		if budget == (displayLimits{}) {
			return coretext.AppendPlain16(dst, q, int(places), negative), true
		}
		var b [24]byte
		size := coretext.FormatPlain16(&b, q, int(places), negative)
		if !budget.admitsWord(d.words.lo, size) {
			return dst, false
		}
		n := len(dst)
		dst = growInline(dst, size)
		copy(dst[n:], b[:size])
		return dst, true
	}
	size := plainTextSize(wordDigits(q), int(places))
	if negative {
		size++
	}
	if !budget.admitsWord(d.words.lo, size) {
		return dst, false
	}
	n := len(dst)
	dst = growInline(dst, size)
	emitInlinePlain(dst[n:], q, int(places), negative)
	return dst, true
}

// fixedTiesToEvenRound returns the rounded integer q and sign for the
// one-word TiesToEven fixed path (at most 19 places, shift in [-19, 19] with
// product fitting 64 bits), or ok=false when the planner owns the call.
func (d Decimal) fixedTiesToEvenRound(places uint64) (q uint64, negative, ok bool) {
	if d.slow != nil || d.words.hi != 0 || places > 19 {
		return 0, false, false
	}
	w := d.words.lo
	switch shift := int64(d.exponent()) + int64(places); {
	case w == 0:
	case shift == 0:
		q = w
	case shift == -1:
		q = w / 10
		r := w - q*10
		_, up := bits.Sub64(5, r+(q&1), 0)
		q += up
	case shift > 0:
		if shift > 19 {
			return 0, false, false
		}
		high, low := bits.Mul64(w, pow10Words[shift])
		if high != 0 {
			return 0, false, false
		}
		q = low
	case shift < -19:
		return 0, false, false
	default:
		cut := int(-shift)
		var r uint64
		q, r = divPow10Word(w, cut)
		// divisor is even, so half is exact and q+1 cannot overflow.
		_, up := bits.Sub64(pow10Words[cut]>>1, r+(q&1), 0)
		q += up
	}
	return q, d.negative() && q != 0, true
}

// displayInlinePlaces bounds the places the inline display paths serve: the
// digits of a coefficient scaled to 10^38, the largest power of ten below
// 2^128.
const displayInlinePlaces = 38

// displayLimits is the display family's view of a Budget: the output-byte
// and work axes, the only ones display reads, small enough to travel in
// registers through the inline paths.
type displayLimits struct {
	MaxOutputBytes uint64
	MaxAllocBytes  uint64
	MaxWork        uint64
}

// budgetDisplay returns b's display axes.
func budgetDisplay(b Budget) displayLimits {
	return displayLimits{MaxOutputBytes: b.MaxOutputBytes, MaxAllocBytes: b.MaxAllocBytes, MaxWork: b.MaxWork}
}

// admits reports whether l admits a rendering of size bytes from an
// n-digit source coefficient.
func (l displayLimits) admits(n, size uint64) bool {
	if l.MaxAllocBytes != 0 {
		var t tariff.Tally
		if tariff.AllocBound(&t, size) > l.MaxAllocBytes || t.Overflow {
			return false
		}
	}
	return (l.MaxOutputBytes == 0 || size <= l.MaxOutputBytes) && (l.MaxWork == 0 || n+size <= l.MaxWork)
}

// admitsWord is admits for a rendering of the one-word coefficient w, whose
// digits are counted only under a budget.
func (l displayLimits) admitsWord(w uint64, size int) bool {
	return l == (displayLimits{}) || l.admits(uint64(wordDigits(w)), uint64(size))
}

// emitInlineFixed writes q×10^-frac right-aligned in buf[:end] as
// emitInlinePlain does, for a q of either inline width, and returns the
// index of the first byte. The text needs at most a sign, max(39, frac+1)
// digits and a point.
func emitInlineFixed(buf []byte, end int, q uint128, frac int, negative bool) int {
	if q.hi == 0 {
		return emitInlinePlain(buf[:end], q.lo, frac, negative)
	}
	c := splitWide(q)
	size := plainTextSize(c.n, frac)
	if negative {
		size++
	}
	dst := buf[end-size : end]
	digitsEnd := plainDigitsEnd(size, c.n, frac)
	finishPlain(dst, c.emitDigits(dst, digitsEnd), digitsEnd, frac, negative)
	return end - size
}

// fixedInline serves Fixed for an inline value, at most displayInlinePlaces
// places, any rounding mode and any budget, right-aligned in buf from the
// returned index; ok=false defers to the planner. The rendered value is the
// coefficient q of d quantized to exponent −places, which the inline
// quantize kernel rounds as the planner does: the same guard, sticky and
// retained-parity classes under the value's sign, and an unsigned zero when
// nothing is retained. The path defers when that kernel does (a padded
// coefficient leaving 128 bits), on an Exact refusal and on an invalid
// mode, so the planner reports every error; and when the budget does not
// admit the text, whose refusal is the planner's because
// displayLimits.admits applies its checks to the exact digit count and
// size. The text is at most a sign, 39 digits and a point, or a sign, "0."
// and 38 places.
func (d Decimal) fixedInline(buf *[inlineTextMax]byte, places uint64, mode RoundingMode, budget displayLimits) (int, bool) {
	if d.slow != nil || places > displayInlinePlaces || mode > Exact {
		return 0, false
	}
	var q uint128
	n, negative := uint64(1), false
	if !d.isZero() {
		rounded, _, refused, ok := inlineQuantize(d, -int32(places), mode)
		if !ok || refused {
			return 0, false
		}
		q, negative, n = rounded.words, rounded.negative(), inlineDigits(d.words)
	}
	i := emitInlineFixed(buf[:], len(buf), q, int(places), negative)
	if !budget.admits(n, uint64(len(buf)-i)) {
		return 0, false
	}
	return i, true
}

// Scientific renders exactly digits significant digits, one before the point,
// an uppercase E, and an explicitly signed exponent, rounding once under mode.
// Zero digits returns ErrInvalidContext.
func (d Decimal) Scientific(digits uint32, mode RoundingMode) (string, error) {
	if mode == TiesToEven {
		return d.scientificTiesToEvenFast(uint64(digits), "Scientific")
	}
	return d.scientificWithOptions(uint64(digits), displayOptions{Mode: mode}, "Scientific")
}

// Scientific renders d with exactly digits significant digits under c's
// rounding mode and Budget. Zero digits returns ErrInvalidContext.
func (c Context) Scientific(d Decimal, digits uint32) (string, error) {
	return d.scientificWithOptions(uint64(digits), displayOptions{Mode: c.rounding, Budget: c.Budget()}, "Context.Scientific")
}

func (d Decimal) scientificTiesToEvenFast(significantDigits uint64, op string) (string, error) {
	if d.slow != nil {
		return d.display(displayScientific, significantDigits, displayOptions{}, op)
	}
	if d.words.hi == 0 && significantDigits-1 < 19 {
		var buf [scientificInlineMax]byte
		if i, ok := d.scientificTiesToEven(&buf, significantDigits); ok {
			return string(buf[i:]), nil
		}
	}
	return d.scientificFallback(significantDigits, op)
}

func (d Decimal) scientificFallback(significantDigits uint64, op string) (string, error) {
	if d.slow == nil {
		var wide [inlineTextMax]byte
		if i, ok := d.scientificInline(&wide, significantDigits, TiesToEven, displayLimits{}); ok {
			return string(wide[i:]), nil
		}
	}
	return d.display(displayScientific, significantDigits, displayOptions{}, op)
}

func (d Decimal) scientificWithOptions(significantDigits uint64, options displayOptions, op string) (string, error) {
	if options.Mode == TiesToEven {
		if options.Budget == (Budget{}) {
			return d.scientificTiesToEvenFast(significantDigits, op)
		}
		if d.slow == nil && d.words.hi == 0 && significantDigits-1 < 19 {
			var buf [scientificInlineMax]byte
			if i, ok := d.scientificTiesToEven(&buf, significantDigits); ok && budgetDisplay(options.Budget).admitsWord(d.words.lo, len(buf)-i) {
				return string(buf[i:]), nil
			}
		}
	}
	return d.scientificWithOptionsFallback(significantDigits, options, op)
}

//go:noinline
func (d Decimal) scientificWithOptionsFallback(significantDigits uint64, options displayOptions, op string) (string, error) {
	if d.slow == nil {
		var wide [inlineTextMax]byte
		if i, ok := d.scientificInline(&wide, significantDigits, options.Mode, budgetDisplay(options.Budget)); ok {
			return string(wide[i:]), nil
		}
	}
	return d.display(displayScientific, significantDigits, options, op)
}

// scientificInlineMax bounds scientificTiesToEven's text: a sign, 19 digits,
// a point, E, an exponent sign and at most 10 exponent digits.
const scientificInlineMax = 33

// scientificTiesToEven serves Scientific with TiesToEven for a one-word
// inline value and 1 to 19 significant digits, right-aligned in buf from
// the returned index; ok=false defers to the planner, which owns every
// other case and every error. A budgeted caller admits the text by
// displayLimits.admitsWord before using it. The coefficient is the
// integer q of exactly places digits: w padded with zeros when it has no
// more digits than places, otherwise divided once by 10^cut and rounded
// ties-to-even by comparing the remainder with half the even divisor, a
// carry to 10^places renormalizing to 10^(places−1) one decade up. The
// exponent is the adjusted exponent of q. Neither path fails, so the
// planner's refusals, which all need a budget, a mode or places beyond this
// range, never apply. A zero renders places zeros at exponent +0.
func (d Decimal) scientificTiesToEven(buf *[scientificInlineMax]byte, places uint64) (int, bool) {
	if d.slow != nil || d.words.hi != 0 || places-1 >= 19 {
		return 0, false
	}
	w := d.words.lo
	var x int64
	if w != 0 {
		n := wordDigits(w)
		x = int64(d.exponent()) + int64(n) - 1
		if n <= int(places) {
			w *= pow10Words[int(places)-n]
		} else {
			cut := n - int(places)
			q, r := divPow10Word(w, cut)
			_, up := bits.Sub64(pow10Words[cut]>>1, r+(q&1), 0)
			q += up
			if q == pow10Words[places] {
				q = pow10Words[places-1]
				x++
			}
			w = q
		}
	}
	end := emitInlineExponentSuffix(buf[:], x)
	var i int
	if places <= 8 {
		// end >= 21 for every int32 exponent, so buf[end-8:end] is in bounds;
		// w == 0 writes eight '0' bytes and takes the trailing places of them.
		coretext.PutEightDigits(buf[end-8:end], uint32(w))
		i = end - int(places)
	} else if w == 0 {
		i = end - int(places)
		for k := i; k < end; k++ {
			buf[k] = '0'
		}
	} else {
		i = emitWord(buf[:], end, w) // exactly places digits
	}
	if places > 1 {
		buf[i-1], buf[i] = buf[i], '.'
		i--
	}
	buf[i-1] = '-'
	i -= int(d.meta >> 63)
	return i, true
}

// emitInlineExponentSuffix writes E, the sign and the digits of the
// exponent x at the end of buf and returns the index of the E.
func emitInlineExponentSuffix(buf []byte, x int64) int {
	magnitude, sign := uint64(x), byte('+')
	if x < 0 {
		magnitude, sign = uint64(-x), '-'
	}
	n := len(buf)
	if magnitude < 10 {
		buf[n-1] = byte('0' + magnitude)
		buf[n-2] = sign
		buf[n-3] = 'E'
		return n - 3
	}
	if magnitude < 100 {
		t := (uint32(magnitude) * 103) >> 10
		buf[n-1] = byte('0' + uint32(magnitude) - t*10)
		buf[n-2] = byte('0' + t)
		buf[n-3] = sign
		buf[n-4] = 'E'
		return n - 4
	}
	i := emitWord(buf, n, magnitude)
	buf[i-1], buf[i-2] = sign, 'E'
	return i - 2
}

// scientificInline serves Scientific for an inline value, 1 to
// displayInlinePlaces significant digits, any rounding mode and any budget,
// right-aligned in buf from the returned index; ok=false defers to the
// planner. The coefficient is the integer q of exactly places digits: w
// padded with zeros when it has no more digits than places, and otherwise
// quantized by the inline kernel at the cut that keeps places digits, which
// rounds as the planner does, a carry to 10^places renormalizing to
// 10^(places−1) one decade up. The exponent is the adjusted exponent of q.
// The path defers when the kernel does, on an Exact refusal and on an
// invalid mode, so the planner reports every error; and when the budget
// does not admit the text, whose refusal is the planner's because
// displayLimits.admits applies its checks to the exact digit count and
// size. The text is at most a sign, 38 digits, a point, E, a sign and 10
// exponent digits. A zero renders places zeros at exponent +0.
func (d Decimal) scientificInline(buf *[inlineTextMax]byte, places uint64, mode RoundingMode, budget displayLimits) (int, bool) {
	if d.slow != nil || places-1 >= displayInlinePlaces || mode > Exact {
		return 0, false
	}
	q := pow10Wide[places-1] // a zero's leading digit is overwritten below
	n, zero := uint64(1), d.isZero()
	var x int64
	if !zero {
		n = inlineDigits(d.words)
		x = int64(d.exponent()) + int64(n) - 1
		if n <= places {
			var ok bool
			if q, ok = inlineScale(d.words, places-n); !ok {
				return 0, false
			}
		} else {
			target := int64(d.exponent()) + int64(n-places)
			if target > math.MaxInt32 {
				return 0, false
			}
			rounded, _, refused, ok := inlineQuantize(d, int32(target), mode)
			if !ok || refused {
				return 0, false
			}
			if q = rounded.words; q == pow10Wide[places] {
				q = pow10Wide[places-1]
				x++
			}
		}
	}
	end := emitInlineExponentSuffix(buf[:], x)
	// q has exactly places digits: the point goes after the first.
	i := emitInlineFixed(buf[:], end, q, int(places)-1, d.negative())
	if zero {
		buf[i] = '0'
	}
	if !budget.admits(n, uint64(len(buf)-i)) {
		return 0, false
	}
	return i, true
}

// Engineering renders a numerically equal value with an exponent divisible
// by three. It never rounds.
func (d Decimal) Engineering() (string, error) {
	if d.slow == nil {
		var buf [inlineTextMax]byte
		if i, ok := d.engineeringInline(&buf, displayLimits{}); ok {
			return string(buf[i:]), nil
		}
	}
	return d.display(displayEngineering, 0, displayOptions{}, "Engineering")
}

// Engineering renders d in engineering notation bounded by c's Budget.
func (c Context) Engineering(d Decimal) (string, error) {
	b := c.Budget()
	if d.slow == nil {
		var buf [inlineTextMax]byte
		if i, ok := d.engineeringInline(&buf, budgetDisplay(b)); ok {
			return string(buf[i:]), nil
		}
	}
	return d.display(displayEngineering, 0, displayOptions{Budget: b}, "Context.Engineering")
}

// engineeringInline serves Engineering for an inline value under any
// budget, right-aligned in buf from the returned index; ok=false defers to
// the planner. The exponent is the adjusted exponent rounded down to a
// multiple of three, and the one to three integer digits it leaves are the
// coefficient's leading digits, zero-padded when it has fewer; the rest
// follow the point. Nothing is rounded and nothing fails without a budget.
// The path defers when the budget does not admit the text, whose refusal
// is the planner's because displayLimits.admits applies its checks to the
// exact digit count and size. The text is at most a sign, 39 digits, a
// point, E, a sign and 10 exponent digits. A zero renders 0E+0.
func (d Decimal) engineeringInline(buf *[inlineTextMax]byte, budget displayLimits) (int, bool) {
	if d.slow != nil {
		return 0, false
	}
	w := d.words
	n := uint64(1)
	var x int64
	frac := 0
	if !d.isZero() {
		if w.hi == 0 {
			n = uint64(wordDigits(w.lo))
		} else {
			n = inlineDigits(w)
		}
		adjusted := int64(d.exponent()) + int64(n) - 1
		// adjusted >= MinInt32, so adding 3_000_000_000 (a multiple of 3) stays
		// positive and computes mod 3 with an unsigned multiply instead of IDIVQ.
		leading := int64(uint64(adjusted+3_000_000_000)%3) + 1
		x = adjusted - (leading - 1)
		if pad := leading - int64(n); pad > 0 {
			w.lo *= pow10Words[pad] // one or two digits padded to at most three
		} else {
			frac = int(-pad)
		}
	}
	end := emitInlineExponentSuffix(buf[:], x)
	i := emitInlineFixed(buf[:], end, w, frac, d.negative())
	if !budget.admits(n, uint64(len(buf)-i)) {
		return 0, false
	}
	return i, true
}

// appendInlineRoom reports whether a dst of the given length can take an
// inline display text, at most inlineTextMax bytes, within displayLimit,
// which is at least MaxInt32 on every target. A longer dst defers to the
// planner, which refuses a result the runtime cannot address.
func appendInlineRoom(length int) bool {
	return length <= math.MaxInt32-inlineTextMax
}

// AppendFixed appends c.Fixed(d, places)'s text to dst. On refusal it returns
// dst unchanged and the error.
func (c Context) AppendFixed(dst []byte, d Decimal, places int32) ([]byte, error) {
	if places < 0 {
		return dst, newError("Context.AppendFixed", ErrInvalidContext)
	}
	return d.appendFixed(dst, uint64(places), displayOptions{Mode: c.rounding, Budget: c.Budget()}, "Context.AppendFixed")
}

func (d Decimal) appendFixed(dst []byte, fractionalDigits uint64, options displayOptions, op string) ([]byte, error) {
	if !appendInlineRoom(len(dst)) {
		return d.appendDisplay(dst, displayFixed, fractionalDigits, options, op)
	}
	if options.Mode == TiesToEven {
		if out, ok := d.appendFixedTiesToEven(dst, fractionalDigits, budgetDisplay(options.Budget)); ok {
			return out, nil
		}
	}
	return d.appendFixedFallback(dst, fractionalDigits, options, op)
}

//go:noinline
func (d Decimal) appendFixedFallback(dst []byte, fractionalDigits uint64, options displayOptions, op string) ([]byte, error) {
	var buf [inlineTextMax]byte
	if i, ok := d.fixedInline(&buf, fractionalDigits, options.Mode, budgetDisplay(options.Budget)); ok {
		return append(dst, buf[i:]...), nil
	}
	return d.appendDisplay(dst, displayFixed, fractionalDigits, options, op)
}

// AppendScientific appends c.Scientific(d, digits)'s text to dst. On refusal
// it returns dst unchanged and the error.
func (c Context) AppendScientific(dst []byte, d Decimal, digits uint32) ([]byte, error) {
	return d.appendScientific(dst, uint64(digits), displayOptions{Mode: c.rounding, Budget: c.Budget()}, "Context.AppendScientific")
}

func (d Decimal) appendScientific(dst []byte, significantDigits uint64, options displayOptions, op string) ([]byte, error) {
	if !appendInlineRoom(len(dst)) {
		return d.appendDisplay(dst, displayScientific, significantDigits, options, op)
	}
	if options.Mode == TiesToEven {
		var buf [scientificInlineMax]byte
		if i, ok := d.scientificTiesToEven(&buf, significantDigits); ok && budgetDisplay(options.Budget).admitsWord(d.words.lo, len(buf)-i) {
			return append(dst, buf[i:]...), nil
		}
	}
	return d.appendScientificFallback(dst, significantDigits, options, op)
}

//go:noinline
func (d Decimal) appendScientificFallback(dst []byte, significantDigits uint64, options displayOptions, op string) ([]byte, error) {
	var wide [inlineTextMax]byte
	if i, ok := d.scientificInline(&wide, significantDigits, options.Mode, budgetDisplay(options.Budget)); ok {
		return append(dst, wide[i:]...), nil
	}
	return d.appendDisplay(dst, displayScientific, significantDigits, options, op)
}

// AppendEngineering appends c.Engineering(d)'s text to dst. On refusal it
// returns dst unchanged and the error.
func (c Context) AppendEngineering(dst []byte, d Decimal) ([]byte, error) {
	b := c.Budget()
	var buf [inlineTextMax]byte
	if i, ok := d.engineeringInline(&buf, budgetDisplay(b)); ok && appendInlineRoom(len(dst)) {
		return append(dst, buf[i:]...), nil
	}
	return d.appendDisplay(dst, displayEngineering, 0, displayOptions{Budget: b}, "Context.AppendEngineering")
}

type displayKind uint8

const (
	displayFixed displayKind = iota
	displayScientific
	displayEngineering
)

type displayPlan struct {
	v                                         coefficientView
	digits                                    [39]byte // inline coefficient text
	inline                                    bool
	kind                                      displayKind
	n, size, count, keep, fractional, leading uint64
	negative, zero, carry, roundUp            bool
	changeAt                                  uint64
	expNegative                               bool
	expMagnitude                              uint64
}

func displayAdd(a, b uint64) (uint64, bool) {
	if a > math.MaxUint64-b {
		return 0, false
	}
	return a + b, true
}

func displayExponent(n uint64, e int32) (negative bool, magnitude uint64) {
	if e >= 0 {
		return false, n - 1 + uint64(e)
	}
	m := uint64(-int64(e))
	if n-1 < m {
		return true, m - (n - 1)
	}
	return false, n - 1 - m
}

func (d Decimal) display(kind displayKind, places uint64, options displayOptions, op string) (string, error) {
	var p displayPlan
	if err := d.planDisplay(&p, kind, places, options, op); err != nil {
		return "", err
	}
	if err := budgetCheckAlloc(options.Budget, op, p.size); err != nil {
		return "", err
	}
	return p.render(), nil
}

func (d Decimal) appendDisplay(dst []byte, kind displayKind, places uint64, options displayOptions, op string) ([]byte, error) {
	var p displayPlan
	if err := d.planDisplay(&p, kind, places, options, op); err != nil {
		return dst, err
	}
	if p.size > displayLimit()-min(displayLimit(), uint64(len(dst))) {
		_, err := displayFailure(op, ErrInsufficientStorage)
		return dst, err
	}
	if options.Budget.MaxAllocBytes != 0 && int(p.size) > cap(dst)-len(dst) {
		if err := budgetCheckAlloc(options.Budget, op, uint64(len(dst))+p.size); err != nil {
			return dst, err
		}
	}
	return p.appendTo(dst), nil
}

// displayLimit is the largest text the runtime can be asked for: an int
// length within the target's largest object. Beyond it an allocation
// panics instead of failing.
func displayLimit() uint64 {
	return tariff.DisplayLimit()
}

func (d Decimal) planDisplay(p *displayPlan, kind displayKind, places uint64, options displayOptions, op string) error {
	if options.Mode > Exact || kind == displayScientific && places == 0 {
		_, err := displayFailure(op, ErrInvalidContext)
		return err
	}
	// Inline coefficients are rendered once; digit reads then index text
	// instead of dividing a limb per digit.
	var n uint64
	if d.slow == nil {
		p.inline = true
		n = uint64(len(appendUint128(p.digits[:0], d.words)))
	} else {
		p.v = coefficientViewOf(d)
		var ok bool
		n, ok = checkedDigitCount(p.v.count, p.v.limb(p.v.count-1))
		if !ok {
			_, err := displayFailure(op, ErrInsufficientStorage)
			return err
		}
	}
	p.kind, p.n, p.negative = kind, n, d.negative() && !d.isZero()
	budget := options.Budget
	if budget.MaxWork != 0 && n > budget.MaxWork {
		return budgetError(op, AxisWork, budget.MaxWork)
	}
	// These bounds need no coefficient scan and precede an Exact cut.
	var lower uint64
	switch kind {
	case displayFixed:
		if places > uint64(math.MaxInt)-2 {
			_, err := displayFailure(op, ErrInsufficientStorage)
			return err
		}
		lower = 1
		if places != 0 {
			lower = places + 2
		}
	case displayScientific:
		if places > uint64(math.MaxInt)-4 {
			_, err := displayFailure(op, ErrInsufficientStorage)
			return err
		}
		lower = places + 3
		if places > 1 {
			lower++
		}
	case displayEngineering:
		lower = 4
	}
	if budget.MaxOutputBytes != 0 && lower > budget.MaxOutputBytes {
		return budgetError(op, AxisOutputBytes, budget.MaxOutputBytes)
	}
	p.zero = d.isZero()
	return p.layout(d.exponent(), places, options.Mode, budget, op)
}

// layout plans the rendered form from the digit count, exponent and places
// and measures it against the budget.
func (p *displayPlan) layout(exponent int32, places uint64, mode RoundingMode, budget Budget, op string) error {
	n, kind := p.n, p.kind
	switch kind {
	case displayFixed:
		p.fractional = places
		if p.zero {
			p.count = 1
			break
		}
		if exponent >= 0 || places >= uint64(-int64(exponent)) {
			var grow uint64
			if exponent >= 0 {
				grow = places + uint64(exponent)
			} else {
				grow = places - uint64(-int64(exponent))
			}
			p.keep = n
			var ok bool
			p.count, ok = displayAdd(n, grow)
			if !ok {
				_, err := displayFailure(op, ErrInsufficientStorage)
				return err
			}
		} else {
			cut := uint64(-int64(exponent)) - places
			if err := p.round(cut, mode, op); err != nil {
				return err
			}
		}
	case displayScientific:
		p.expNegative, p.expMagnitude = displayExponent(n, exponent)
		if p.zero {
			p.expNegative, p.expMagnitude = false, 0
			p.count = places
			break
		}
		if places >= n {
			p.keep, p.count = n, places
		} else {
			if err := p.round(n-places, mode, op); err != nil {
				return err
			}
			p.count = places
			if p.carry {
				p.expNegative, p.expMagnitude = displaySignedIncrement(p.expNegative, p.expMagnitude)
			}
		}
	case displayEngineering:
		if p.zero {
			p.count, p.leading = 1, 1
			p.expMagnitude = 0
			break
		}
		negative, magnitude := displayExponent(n, exponent)
		var remainder uint64
		if negative {
			remainder = (3 - magnitude%3) % 3
			p.expNegative = true
			p.expMagnitude = magnitude + remainder
		} else {
			remainder = magnitude % 3
			p.expMagnitude = magnitude - remainder
		}
		if p.expMagnitude == 0 {
			p.expNegative = false
		}
		p.leading = remainder + 1
		p.keep, p.count = n, n
		if p.count < p.leading {
			p.count = p.leading
		}
	}
	if !p.measure() {
		_, err := displayFailure(op, ErrInsufficientStorage)
		return err
	}
	if budget.MaxOutputBytes != 0 && p.size > budget.MaxOutputBytes {
		return budgetError(op, AxisOutputBytes, budget.MaxOutputBytes)
	}
	if !quantizeAdmitted(budget.MaxWork, quantizeCount{lo: n}.addUint(p.size)) {
		return budgetError(op, AxisWork, budget.MaxWork)
	}
	return nil
}

func displaySignedIncrement(negative bool, magnitude uint64) (bool, uint64) {
	if negative {
		if magnitude == 1 {
			return false, 0
		}
		return true, magnitude - 1
	}
	return false, magnitude + 1
}

// slowDiscard extracts guard, sticky, and retainedLow in one limb division for
// 0 < cut <= n over base-10^18 limbs.
func slowDiscard(v *coefficientView, cut uint64) (guard uint32, sticky bool, retainedLow uint32) {
	g := int((cut - 1) / decimalLimbDigits)
	place := int((cut - 1) % decimalLimbDigits)
	q := v.limb(g)
	if place != 0 {
		var rem uint64
		q, rem = divPow10Word(q, place)
		sticky = rem != 0
	}
	q10 := q / 10
	guard = uint32(q - q10*10)
	if place < decimalLimbDigits-1 {
		retainedLow = uint32(q10 % 10)
	} else if g+1 < v.count {
		retainedLow = uint32(v.limb(g+1) % 10)
	}
	if !sticky {
		for i := range g {
			if v.limb(i) != 0 {
				sticky = true
				break
			}
		}
	}
	return guard, sticky, retainedLow
}

// slowFindChangeAt scans base-10^18 limbs upward from position startPos = n-keep
// to locate the lowest retained non-'9' digit for a round-up increment. It
// returns its MSB-first index (0..keep-1) and true, or (0, false) if all
// retained digits are '9' (full carry).
func slowFindChangeAt(v *coefficientView, n, keep uint64) (uint64, bool) {
	startPos := n - keep
	g := int(startPos / decimalLimbDigits)
	off := int(startPos % decimalLimbDigits)
	val := v.limb(g)
	var remWidth int
	if g == v.count-1 {
		remWidth = int(limbDigits(val)) - off
	} else {
		remWidth = decimalLimbDigits - off
	}
	if off != 0 {
		val, _ = divPow10Word(val, off)
	}
	if val != pow10Words[remWidth]-1 {
		var step uint64
		for val%10 == 9 {
			val /= 10
			step++
		}
		return n - 1 - (startPos + step), true
	}
	for g++; g < v.count; g++ {
		val = v.limb(g)
		allNines := uint64(decimalLimbBase - 1)
		if g == v.count-1 {
			allNines = pow10Words[limbDigits(val)] - 1
		}
		if val == allNines {
			continue
		}
		var step uint64
		for val%10 == 9 {
			val /= 10
			step++
		}
		return n - 1 - (uint64(g)*decimalLimbDigits + step), true
	}
	return 0, false
}

func (p *displayPlan) round(cut uint64, mode RoundingMode, op string) error {
	keep := uint64(0)
	if cut < p.n {
		keep = p.n - cut
	}
	var guard, low uint32
	sticky := false
	if cut > p.n {
		sticky = true
	} else if p.inline {
		guard, sticky, low = p.inlineDiscard(cut)
	} else {
		guard, sticky, low = slowDiscard(&p.v, cut)
	}
	if mode == Exact && (guard != 0 || sticky) {
		_, err := displayFailure(op, ErrInexact)
		return err
	}
	p.roundUp = contextRoundUp(mode, p.negative, guard, sticky, low)
	if keep == 0 {
		p.count = 1
		if p.roundUp {
			p.carry = true
		} else {
			p.zero, p.negative = true, false
		}
		return nil
	}
	p.keep, p.count = keep, keep
	if !p.roundUp {
		return nil
	}
	if low != 9 {
		p.changeAt = keep - 1
		return nil
	}
	if p.inline {
		for i := keep - 1; i > 0; i-- {
			if p.digits[i-1] != '9' {
				p.changeAt = i - 1
				return nil
			}
		}
		p.carry, p.count = true, keep+1
		return nil
	}
	if at, ok := slowFindChangeAt(&p.v, p.n, keep); ok {
		p.changeAt = at
		return nil
	}
	p.carry, p.count = true, keep+1
	return nil
}

// inlineDiscard is quantizeDiscard over the rendered inline digits, for
// 0 < cut <= n: the first discarded digit, whether any later discarded digit
// is nonzero, and the lowest retained digit (zero when none is retained).
func (p *displayPlan) inlineDiscard(cut uint64) (guard uint32, sticky bool, retainedLow uint32) {
	at := p.n - cut
	guard = uint32(p.digits[at] - '0')
	for _, digit := range p.digits[at+1 : p.n] {
		if digit != '0' {
			sticky = true
			break
		}
	}
	if at > 0 {
		retainedLow = uint32(p.digits[at-1] - '0')
	}
	return guard, sticky, retainedLow
}

func (p *displayPlan) measure() bool {
	var size uint64
	limit := displayLimit()
	if p.negative {
		size = 1
	}
	switch p.kind {
	case displayFixed:
		integral := uint64(1)
		if p.count > p.fractional {
			integral = p.count - p.fractional
		}
		if integral > limit-size {
			return false
		}
		size += integral
		if p.fractional > 0 {
			if p.fractional >= limit-size {
				return false
			}
			size += 1 + p.fractional
		}
	case displayScientific, displayEngineering:
		if p.count > limit-size {
			return false
		}
		size += p.count
		leading := p.leading
		if p.kind == displayScientific {
			leading = 1
		}
		extra := uint64(2) + uint64(wordDigits(p.expMagnitude))
		if p.count > leading {
			extra++
		}
		if extra > limit-size {
			return false
		}
		size += extra
	}
	p.size = size
	return true
}

const displayZeros64 = "0000000000000000000000000000000000000000000000000000000000000000"

type displayWriter struct {
	buf  []byte
	n    int
	sink *strings.Builder
}

func (w *displayWriter) flush() {
	if w.sink != nil && w.n > 0 {
		w.sink.Write(w.buf[:w.n])
		w.n = 0
	}
}

func (w *displayWriter) putByte(c byte) {
	if w.sink != nil && w.n == len(w.buf) {
		w.flush()
	}
	w.buf[w.n] = c
	w.n++
}

func (w *displayWriter) putBytes(p []byte) {
	if len(p) == 0 {
		return
	}
	if w.sink == nil || len(w.buf)-w.n >= len(p) {
		w.n += copy(w.buf[w.n:], p)
		return
	}
	w.flush()
	if len(p) >= len(w.buf) {
		w.sink.Write(p)
		return
	}
	w.n = copy(w.buf, p)
}

func (w *displayWriter) putZeros(count uint64) {
	for count > 0 {
		chunk := min(count, uint64(len(displayZeros64)))
		if w.sink != nil && len(w.buf)-w.n < int(chunk) {
			w.flush()
		}
		w.n += copy(w.buf[w.n:], displayZeros64[:chunk])
		count -= chunk
	}
}

func (p *displayPlan) render() string {
	// Output of at most 128 bytes stays in a stack buffer and is converted once
	// to an exactly sized string; longer output flushes in 512-byte chunks into
	// a builder grown once to the planned size.
	if p.size <= 128 {
		var buf [128]byte
		p.emitSlice(buf[:p.size])
		return string(buf[:p.size])
	}
	return p.renderLarge()
}

//go:noinline
func (p *displayPlan) renderLarge() string {
	var large strings.Builder
	large.Grow(int(p.size))
	var chunk [512]byte
	w := displayWriter{buf: chunk[:], sink: &large}
	p.emitTo(&w)
	w.flush()
	return large.String()
}

// appendTo appends the planned text to dst, grown once to fit it.
func (p *displayPlan) appendTo(dst []byte) []byte {
	n := len(dst)
	dst = growInline(dst, int(p.size))
	p.emitSlice(dst[n:])
	return dst
}

func writeZerosSlice(buf []byte, i int, count uint64) int {
	for count > 0 {
		chunk := min(count, uint64(len(displayZeros64)))
		i += copy(buf[i:], displayZeros64[:chunk])
		count -= chunk
	}
	return i
}

// emitSlice writes the planned text directly into buf (exact length p.size)
// with zero intermediate sink or chunk-flushing overhead.
func (p *displayPlan) emitSlice(buf []byte) {
	i := 0
	if p.negative {
		buf[0] = '-'
		i = 1
	}
	var dotPos uint64
	switch p.kind {
	case displayFixed:
		if p.count <= p.fractional {
			buf[i] = '0'
			i++
			if p.fractional != 0 {
				buf[i] = '.'
				i++
				i = writeZerosSlice(buf, i, p.fractional-p.count)
			}
		} else if p.fractional != 0 {
			dotPos = p.count - p.fractional
		}
	case displayScientific, displayEngineering:
		leading := p.leading
		if p.kind == displayScientific {
			leading = 1
		}
		if p.count > leading {
			dotPos = leading
		}
	}

	switch {
	case p.zero:
		if dotPos > 0 {
			i = writeZerosSlice(buf, i, dotPos)
			buf[i] = '.'
			i++
			i = writeZerosSlice(buf, i, p.count-dotPos)
		} else {
			i = writeZerosSlice(buf, i, p.count)
		}
	case p.carry:
		buf[i] = '1'
		i++
		if dotPos == 1 {
			buf[i] = '.'
			i++
			i = writeZerosSlice(buf, i, p.count-1)
		} else if dotPos > 1 {
			i = writeZerosSlice(buf, i, dotPos-1)
			buf[i] = '.'
			i++
			i = writeZerosSlice(buf, i, p.count-dotPos)
		} else if p.count > 1 {
			i = writeZerosSlice(buf, i, p.count-1)
		}
	default:
		emitSrc := p.keep
		if p.roundUp {
			emitSrc = p.changeAt + 1
		}
		if p.inline {
			digits := p.digits[:emitSrc]
			if p.roundUp {
				digits[p.changeAt]++
			}
			if dotPos > 0 && dotPos <= emitSrc {
				split := int(dotPos)
				i += copy(buf[i:], digits[:split])
				buf[i] = '.'
				i++
				i += copy(buf[i:], digits[split:])
			} else {
				i += copy(buf[i:], digits)
			}
		} else {
			var emitted uint64
			k := p.v.count - 1
			// Top limb (1..18 digits).
			{
				limb := p.v.limb(k)
				topWidth := int(limbDigits(limb))
				rem := emitSrc
				if uint64(topWidth) <= rem {
					// Entire top limb fits directly into buf.
					if dotPos > 0 && dotPos <= uint64(topWidth) {
						split := int(dotPos)
						if split == 1 {
							// Scientific/Engineering fast path: write shifted by 1, swap first digit + '.'.
							emitWord(buf, i+topWidth+1, limb)
							if p.roundUp && uint64(topWidth) == emitSrc {
								buf[i+topWidth]++
							}
							buf[i] = buf[i+1]
							buf[i+1] = '.'
						} else {
							emitWord(buf, i+topWidth, limb)
							if p.roundUp && uint64(topWidth) == emitSrc {
								buf[i+topWidth-1]++
							}
							copy(buf[i+split+1:i+topWidth+1], buf[i+split:i+topWidth])
							buf[i+split] = '.'
						}
						i += topWidth + 1
					} else {
						emitWord(buf, i+topWidth, limb)
						if p.roundUp && uint64(topWidth) == emitSrc {
							buf[i+topWidth-1]++
						}
						i += topWidth
					}
					emitted = uint64(topWidth)
				} else {
					var tmp [decimalLimbDigits]byte
					start := emitWord(tmp[:], decimalLimbDigits, limb)
					digits := tmp[start : start+int(rem)]
					if p.roundUp {
						digits[len(digits)-1]++
					}
					if dotPos > 0 && dotPos <= rem {
						split := int(dotPos)
						i += copy(buf[i:], digits[:split])
						buf[i] = '.'
						i++
						i += copy(buf[i:], digits[split:])
					} else {
						i += copy(buf[i:], digits)
					}
					emitted = rem
				}
				k--
			}
			// Lower full base-10^18 limbs.
			for emitted < emitSrc {
				limb := p.v.limb(k)
				k--
				rem := emitSrc - emitted
				if rem >= decimalLimbDigits {
					coretext.PutEighteenDigits(buf[i:i+decimalLimbDigits], limb)
					if p.roundUp && emitted+decimalLimbDigits == emitSrc {
						buf[i+decimalLimbDigits-1]++
					}
					if dotPos > emitted && dotPos <= emitted+decimalLimbDigits {
						split := int(dotPos - emitted)
						copy(buf[i+split+1:i+decimalLimbDigits+1], buf[i+split:i+decimalLimbDigits])
						buf[i+split] = '.'
						i += decimalLimbDigits + 1
					} else {
						i += decimalLimbDigits
					}
					emitted += decimalLimbDigits
				} else {
					var tmp [decimalLimbDigits]byte
					coretext.PutEighteenDigits(tmp[:], limb)
					digits := tmp[:rem]
					if p.roundUp {
						digits[len(digits)-1]++
					}
					if dotPos > emitted && dotPos <= emitted+rem {
						split := int(dotPos - emitted)
						i += copy(buf[i:], digits[:split])
						buf[i] = '.'
						i++
						i += copy(buf[i:], digits[split:])
					} else {
						i += copy(buf[i:], digits)
					}
					emitted = emitSrc
				}
			}
		}
		if dotPos > emitSrc {
			i = writeZerosSlice(buf, i, dotPos-emitSrc)
			buf[i] = '.'
			i++
			i = writeZerosSlice(buf, i, p.count-dotPos)
		} else if p.count > emitSrc {
			i = writeZerosSlice(buf, i, p.count-emitSrc)
		}
	}

	if p.kind != displayFixed {
		buf[i] = 'E'
		if p.expNegative {
			buf[i+1] = '-'
		} else {
			buf[i+1] = '+'
		}
		emitWord(buf, len(buf), p.expMagnitude)
	}
}

// emitChunkWithDot writes digits representing coefficient indices
// [emitted, emitted+len(digits)), inserting '.' if dotPos falls in
// (emitted, emitted+len(digits)].
func emitChunkWithDot(w *displayWriter, digits []byte, emitted, dotPos uint64) {
	if dotPos > emitted && dotPos <= emitted+uint64(len(digits)) {
		split := int(dotPos - emitted)
		w.putBytes(digits[:split])
		w.putByte('.')
		w.putBytes(digits[split:])
		return
	}
	w.putBytes(digits)
}

// emitTo writes the planned text limb-by-limb into w.
func (p *displayPlan) emitTo(w *displayWriter) {
	if p.negative {
		w.putByte('-')
	}
	var dotPos uint64
	switch p.kind {
	case displayFixed:
		if p.count <= p.fractional {
			w.putByte('0')
			if p.fractional != 0 {
				w.putByte('.')
				w.putZeros(p.fractional - p.count)
			}
		} else if p.fractional != 0 {
			dotPos = p.count - p.fractional
		}
	case displayScientific, displayEngineering:
		leading := p.leading
		if p.kind == displayScientific {
			leading = 1
		}
		if p.count > leading {
			dotPos = leading
		}
	}

	switch {
	case p.zero:
		if dotPos > 0 {
			w.putZeros(dotPos)
			w.putByte('.')
			w.putZeros(p.count - dotPos)
		} else {
			w.putZeros(p.count)
		}
	case p.carry:
		w.putByte('1')
		if dotPos == 1 {
			w.putByte('.')
			w.putZeros(p.count - 1)
		} else if dotPos > 1 {
			w.putZeros(dotPos - 1)
			w.putByte('.')
			w.putZeros(p.count - dotPos)
		} else if p.count > 1 {
			w.putZeros(p.count - 1)
		}
	default:
		emitSrc := p.keep
		if p.roundUp {
			emitSrc = p.changeAt + 1
		}
		if p.inline {
			digits := p.digits[:emitSrc]
			if p.roundUp {
				digits[p.changeAt]++
			}
			emitChunkWithDot(w, digits, 0, dotPos)
		} else {
			var limbBuf [decimalLimbDigits]byte
			var emitted uint64
			for k := p.v.count - 1; emitted < emitSrc; k-- {
				limb := p.v.limb(k)
				rem := emitSrc - emitted
				if w.sink == nil && k != p.v.count-1 && rem >= decimalLimbDigits &&
					!(dotPos > emitted && dotPos <= emitted+decimalLimbDigits) {
					dst := w.buf[w.n : w.n+decimalLimbDigits]
					coretext.PutEighteenDigits(dst, limb)
					if p.roundUp && emitted+decimalLimbDigits == emitSrc {
						dst[decimalLimbDigits-1]++
					}
					w.n += decimalLimbDigits
					emitted += decimalLimbDigits
					continue
				}
				var digits []byte
				if k == p.v.count-1 {
					start := emitWord(limbBuf[:], decimalLimbDigits, limb)
					digits = limbBuf[start:decimalLimbDigits]
				} else {
					coretext.PutEighteenDigits(limbBuf[:], limb)
					digits = limbBuf[:]
				}
				if uint64(len(digits)) > rem {
					digits = digits[:rem]
				}
				if p.roundUp && emitted+uint64(len(digits)) == emitSrc {
					digits[len(digits)-1]++
				}
				emitChunkWithDot(w, digits, emitted, dotPos)
				emitted += uint64(len(digits))
			}
		}
		if dotPos > emitSrc {
			w.putZeros(dotPos - emitSrc)
			w.putByte('.')
			w.putZeros(p.count - dotPos)
		} else if p.count > emitSrc {
			w.putZeros(p.count - emitSrc)
		}
	}

	if p.kind != displayFixed {
		var expBuf [22]byte
		i := emitWord(expBuf[:], len(expBuf), p.expMagnitude)
		expBuf[i-2] = 'E'
		if p.expNegative {
			expBuf[i-1] = '-'
		} else {
			expBuf[i-1] = '+'
		}
		w.putBytes(expBuf[i-2:])
	}
}

// formatInlineCanonical renders canonical text of an inline Decimal into buf
// and returns [start, end).
func (d Decimal) formatInlineCanonical(buf *[inlineTextMax]byte) (start, end int) {
	if d.words.hi == 0 {
		w := d.words.lo
		e := d.exponent()
		if frac, ok := isPlain16Canonical(w, e); ok {
			return 0, coretext.PutPlain16(buf[:], w, frac, d.negative())
		}
		if e <= 0 && (-int64(e) <= 6 || -int64(e) <= int64(wordDigits(w))+5) {
			i := emitInlinePlain(buf[:], w, int(-int64(e)), d.negative())
			return i, len(buf)
		}
		n := wordDigits(w)
		size := d.inlineTextSize(n)
		d.emitWordText(buf[:size], n)
		return 0, size
	}
	c := splitWide(d.words)
	size := d.inlineTextSize(c.n)
	d.emitWideText(buf[:size], c)
	return 0, size
}

func (d Decimal) formatInlineScientific(buf *[inlineTextMax]byte, places uint64) (start, end int, ok bool) {
	var sci [scientificInlineMax]byte
	if i, ok := d.scientificTiesToEven(&sci, places); ok {
		n := len(sci) - i
		copy(buf[:n], sci[i:])
		return 0, n, true
	}
	if i, ok := d.scientificInline(buf, places, TiesToEven, displayLimits{}); ok {
		return i, len(buf), true
	}
	return 0, 0, false
}

func formatFixed2DirectSW(sw io.StringWriter, state fmt.State, q uint64, neg bool) {
	intPart := uint32(q / 100)
	fracPart := uint32(q - uint64(intPart)*100)
	intLen := 1
	switch {
	case intPart >= 1000000:
		intLen = 7
	case intPart >= 100000:
		intLen = 6
	case intPart >= 10000:
		intLen = 5
	case intPart >= 1000:
		intLen = 4
	case intPart >= 100:
		intLen = 3
	case intPart >= 10:
		intLen = 2
	}
	totalLen := intLen + 3
	if neg {
		totalLen++
	}
	var padding int
	var leftAlign bool
	if width, ok := state.Width(); ok && width > totalLen {
		padding = width - totalLen
		leftAlign = state.Flag('-')
	}
	if padding > 0 && !leftAlign && !writePaddingSW(sw, padding) {
		return
	}
	if neg {
		if _, err := sw.WriteString("-"); err != nil {
			return
		}
	}
	if !coretext.WriteUint32ZeroAlloc(sw, intPart) {
		return
	}
	if _, err := sw.WriteString(coretext.DotTwoDigits(fracPart)); err != nil {
		return
	}
	if padding > 0 && leftAlign {
		writePaddingSW(sw, padding)
	}
}

func writePaddingSW(sw io.StringWriter, n int) bool {
	for n > 0 {
		chunk := min(n, codec.FormatSpacesChunk)
		if _, err := sw.WriteString(codec.FormatSpaces(chunk)); err != nil {
			return false
		}
		n -= chunk
	}
	return true
}

//go:noinline
func writeStateFallback(state fmt.State, buf [inlineTextMax]byte, start, end int, sharp bool, padding int, leftAlign bool) {
	if padding > 0 && !leftAlign && !codec.WritePadding(state, padding) {
		return
	}
	if sharp {
		if _, err := io.WriteString(state, `decimal.MustParse("`); err != nil {
			return
		}
	}
	if _, err := state.Write(buf[start:end]); err != nil {
		return
	}
	if sharp {
		if _, err := io.WriteString(state, `")`); err != nil {
			return
		}
	}
	if padding > 0 && leftAlign {
		_ = codec.WritePadding(state, padding)
	}
}

//go:noinline
func (d Decimal) formatSlow(state fmt.State, verb rune, sharp bool, precision int, explicit bool) {
	var text string
	var err error
	switch verb {
	case 'v', 's':
		text, err = d.Text()
		if sharp && err == nil {
			text = `decimal.MustParse("` + text + `")`
		}
	case 'f':
		places := uint64(precision)
		if !explicit {
			places = 0
			if d.exponent() < 0 {
				places = uint64(-int64(d.exponent()))
			}
		}
		text, err = d.fixedTiesToEvenFast(places, "Fixed")
	case 'e':
		places := uint64(precision)
		if !explicit {
			switch {
			case d.isZero():
				places = 1
			case d.slow == nil:
				places = inlineDigits(d.words)
			default:
				v := coefficientViewOf(d)
				places, _ = checkedDigitCount(v.count, v.limb(v.count-1))
			}
		}
		text, err = d.scientificTiesToEvenFast(places, "Scientific")
	}
	if err != nil {
		_, _ = io.WriteString(state, resourceLimitDiagnostic)
		return
	}
	if width, ok := state.Width(); ok && width > len(text) {
		padding := width - len(text)
		leftAlign := state.Flag('-')
		if !leftAlign && !codec.WritePadding(state, padding) {
			return
		}
		if _, err = io.WriteString(state, text); err == nil && leftAlign {
			_ = codec.WritePadding(state, padding)
		}
		return
	}
	_, _ = io.WriteString(state, text)
}

// Format implements the closed %v/%s, %f, and %e fmt verb set. An explicit
// %e precision counts total significant digits, unlike float formatting.
// %+v is %v, and %#v is the Go expression decimal.MustParse("text") that
// rebuilds the value and its cohort, because fmt passes those flags to
// every field of a struct printed with them. A *Decimal field prints the
// same expression, which then has the value's type, not the pointer's.
func (d Decimal) Format(state fmt.State, verb rune) {
	sharp := verb == 'v' && state.Flag('#')
	misplaced := verb != 'v' && (state.Flag('+') || state.Flag('#'))
	if misplaced || state.Flag(' ') || state.Flag('0') || state.Flag('\'') {
		_, _ = io.WriteString(state, "%!decimal(unsupported format)")
		return
	}
	precision, explicit := state.Precision()
	var buf [inlineTextMax]byte
	var start, end int
	inlineOK := false
	switch verb {
	case 'v', 's':
		if explicit {
			_, _ = io.WriteString(state, "%!decimal(unsupported format)")
			return
		}
		if d.slow == nil {
			start, end = d.formatInlineCanonical(&buf)
			inlineOK = true
		}
	case 'f':
		places := uint64(precision)
		if !explicit {
			places = 0
			if d.exponent() < 0 {
				places = uint64(-int64(d.exponent()))
			}
		}
		if d.slow == nil {
			if q, neg, ok := d.fixedTiesToEvenRound(places); ok {
				if places == 2 && q < 1e9 {
					if sw, isSW := state.(io.StringWriter); isSW {
						formatFixed2DirectSW(sw, state, q, neg)
						return
					}
				}
				if places <= 8 && q < 1e16 {
					end = coretext.PutPlain16(buf[:], q, int(places), neg)
					start = 0
				} else {
					start = emitInlinePlain(buf[:], q, int(places), neg)
					end = len(buf)
				}
				inlineOK = true
			} else if i, ok := d.fixedInline(&buf, places, TiesToEven, displayLimits{}); ok {
				start, end = i, len(buf)
				inlineOK = true
			}
		}
	case 'e':
		if explicit && precision == 0 {
			_, _ = io.WriteString(state, "%!decimal(invalid precision)")
			return
		}
		places := uint64(precision)
		if !explicit {
			switch {
			case d.isZero():
				places = 1
			case d.slow == nil:
				places = inlineDigits(d.words)
			default:
				v := coefficientViewOf(d)
				places, _ = checkedDigitCount(v.count, v.limb(v.count-1))
			}
		}
		if d.slow == nil {
			start, end, inlineOK = d.formatInlineScientific(&buf, places)
		}
	default:
		_, _ = io.WriteString(state, "%!decimal(unsupported format)")
		return
	}
	if !inlineOK {
		d.formatSlow(state, verb, sharp, precision, explicit)
		return
	}
	totalLen := end - start
	if sharp {
		totalLen += len(`decimal.MustParse("")`)
	}
	var padding int
	var leftAlign bool
	if width, ok := state.Width(); ok && width > totalLen {
		padding = width - totalLen
		leftAlign = state.Flag('-')
	}
	if sw, ok := state.(io.StringWriter); ok {
		if padding > 0 && !leftAlign && !writePaddingSW(sw, padding) {
			return
		}
		if sharp {
			if _, err := sw.WriteString(`decimal.MustParse("`); err != nil {
				return
			}
		}
		if !coretext.WriteASCIIZeroAlloc(sw, buf[start:end]) {
			return
		}
		if sharp {
			if _, err := sw.WriteString(`")`); err != nil {
				return
			}
		}
		if padding > 0 && leftAlign {
			writePaddingSW(sw, padding)
		}
		return
	}
	writeStateFallback(state, buf, start, end, sharp, padding, leftAlign)
}
