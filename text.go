// SPDX-License-Identifier: Apache-2.0

package decimal

import (
	"math"
	"math/bits"
	"slices"
	"strings"

	coretext "github.com/0xCarbon/decimal/core/text"
)

// isPlain16Canonical reports whether w*10^e (for a one-word coefficient w)
// renders as plain canonical text via core/text's 16-digit SWAR path:
// w < 1e16 and e in [-8, 0] with -e <= wordDigits(w)+5.
func isPlain16Canonical(w uint64, e int32) (int, bool) {
	frac := -e
	if uint32(frac) <= 8 && w < 1e16 && (w >= 100 || frac <= 6 || (frac == 7 && w >= 10)) {
		return int(frac), true
	}
	return 0, false
}

// growInline extends dst by n bytes using a direct spare-capacity check before
// falling back to slices.Grow.
func growInline(dst []byte, n int) []byte {
	cur := len(dst)
	if cap(dst)-cur >= n {
		return dst[:cur+n]
	}
	return slices.Grow(dst, n)[:cur+n]
}

// checkedDigitCount refuses a coefficient whose digits cannot fit a Go
// string, before any size calculation casts the length to int64.
func checkedDigitCount(limbCount int, top uint64) (uint64, bool) {
	if limbCount < 1 {
		return 0, false
	}
	topDigits := uint64(limbDigits(top))
	if uint64(limbCount-1) > (uint64(math.MaxInt)-topDigits)/decimalLimbDigits {
		return 0, false
	}
	return uint64(limbCount-1)*decimalLimbDigits + topDigits, true
}

// Text returns the canonical text for d with no caller-imposed byte cap.
// For a budgeted text conversion, use BudgetContext(b).Text(d) or ctx.Text(d).
func (d Decimal) Text() (string, error) {
	return d.text(0, math.MaxInt)
}

// Text returns the canonical text for d bounded by c's Budget
// (MaxOutputBytes and MaxAllocBytes).
func (c Context) Text(d Decimal) (string, error) {
	b := c.Budget()
	return d.textBudget(b.MaxOutputBytes, b.MaxAllocBytes, math.MaxInt, "Context.Text")
}

// AppendText appends the canonical text for d to dst bounded by c's Budget
// (MaxOutputBytes and MaxAllocBytes). On refusal it returns dst unchanged.
func (c Context) AppendText(dst []byte, d Decimal) ([]byte, error) {
	b := c.Budget()
	if d.slow == nil {
		return d.appendInlineTextOp(dst, b.MaxOutputBytes, "Context.AppendText")
	}
	return d.appendSlowTextBudget(dst, b.MaxOutputBytes, b.MaxAllocBytes, "Context.AppendText")
}

func (d Decimal) textBudget(maxBytes, maxAlloc, addressLimit uint64, op string) (string, error) {
	if maxAlloc != 0 && d.slow != nil {
		layout, err := d.slowTextLayoutOp(maxBytes, addressLimit, op)
		if err != nil {
			return "", err
		}
		if err := (limits{MaxAllocBytes: maxAlloc}).checkAlloc(op, layout.size); err != nil {
			return "", err
		}
		var b strings.Builder
		b.Grow(int(layout.size))
		var chunk [512]byte
		i := layout.emit(chunk[:], &b)
		b.Write(chunk[:i])
		return b.String(), nil
	}
	s, err := d.textOp(maxBytes, addressLimit, op)
	if err != nil {
		return "", err
	}
	if maxAlloc != 0 && uint64(len(s)) > maxAlloc {
		return "", budgetError(op, AxisAllocBytes, maxAlloc)
	}
	return s, nil
}

func (d Decimal) text(maxBytes, addressLimit uint64) (string, error) {
	return d.textOp(maxBytes, addressLimit, "Text")
}

func (d Decimal) textOp(maxBytes, addressLimit uint64, op string) (string, error) {
	if d.slow == nil {
		if d.words.hi == 0 {
			w := d.words.lo
			e := d.exponent()
			if frac, ok := isPlain16Canonical(w, e); ok {
				var b [24]byte
				n := coretext.FormatPlain16(&b, w, frac, d.negative())
				if maxBytes != 0 && uint64(n) > maxBytes {
					return "", budgetError(op, AxisOutputBytes, maxBytes)
				}
				return string(b[:n]), nil
			}
			if e <= 0 && (-int64(e) <= 6 || -int64(e) <= int64(wordDigits(w))+5) {
				return d.textInlinePlainOp(maxBytes, int(-int64(e)), op)
			}
		}
		return d.textInlineOtherOp(maxBytes, op)
	}
	return d.textSlowOp(maxBytes, addressLimit, op)
}

func (d Decimal) textInlinePlainOp(maxBytes uint64, frac int, op string) (string, error) {
	var b [32]byte
	i := emitInlinePlain(b[:], d.words.lo, frac, d.negative())
	if maxBytes != 0 && uint64(len(b)-i) > maxBytes {
		return "", budgetError(op, AxisOutputBytes, maxBytes)
	}
	return string(b[i:]), nil
}

func (d Decimal) textInlineOtherOp(maxBytes uint64, op string) (string, error) {
	var buf [inlineTextMax]byte
	if d.words.hi == 0 {
		n := wordDigits(d.words.lo)
		size := d.inlineTextSize(n)
		if maxBytes != 0 && uint64(size) > maxBytes {
			return "", budgetError(op, AxisOutputBytes, maxBytes)
		}
		d.emitWordText(buf[:size], n)
		return string(buf[:size]), nil
	}
	c := splitWide(d.words)
	size := d.inlineTextSize(c.n)
	if maxBytes != 0 && uint64(size) > maxBytes {
		return "", budgetError(op, AxisOutputBytes, maxBytes)
	}
	d.emitWideText(buf[:size], c)
	return string(buf[:size]), nil
}

func (d Decimal) textSlowOp(maxBytes, addressLimit uint64, op string) (string, error) {
	layout, err := d.slowTextLayoutOp(maxBytes, addressLimit, op)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.Grow(int(layout.size))
	var chunk [512]byte
	i := layout.emit(chunk[:], &b)
	b.Write(chunk[:i])
	return b.String(), nil
}

// slowText is the exact layout of a slow coefficient's canonical text: an
// optional sign, "0." and zeros leading zeros when zeros >= 0, the
// coefficient digits with a point after splitAt of them (none when splitAt
// is zero), and in scientific form E, the exponent sign and expMagnitude.
type slowText struct {
	v            coefficientView
	size         uint64
	splitAt      uint64
	expMagnitude uint64
	zeros        int
	negative     bool
	scientific   bool
	expNegative  bool
}

// slowTextLayout sizes the canonical text of a slow coefficient, refusing
// with Text's storage error when the exact size exceeds a positive maxBytes
// or addressLimit, before any allocation or signed size arithmetic.
func (d Decimal) slowTextLayout(maxBytes, addressLimit uint64) (slowText, error) {
	return d.slowTextLayoutOp(maxBytes, addressLimit, "Text")
}

func (d Decimal) slowTextLayoutOp(maxBytes, addressLimit uint64, op string) (slowText, error) {
	// Text and numeric equality share one read-only view of either storage
	// band. Zero has a single emitted coefficient digit even though it stores
	// no magnitude limbs.
	t := slowText{v: coefficientViewOf(d), zeros: -1, negative: d.negative()}
	if t.v.count == 0 {
		t.v.inline[0] = 0
		t.v.count = 1
	}
	// Refuse an unaddressable coefficient before allocating a text buffer
	// or converting its digit count to signed arithmetic.
	n, ok := checkedDigitCount(t.v.count, t.v.limb(t.v.count-1))
	if !ok {
		return t, newError(op, ErrInsufficientStorage)
	}
	if d.exponent() < 0 {
		e := uint64(-int64(d.exponent()))
		if n-1 >= e {
			t.expMagnitude = n - 1 - e
		} else {
			t.expMagnitude = e - (n - 1)
			t.expNegative = true
		}
	} else {
		t.expMagnitude = n - 1 + uint64(d.exponent())
	}
	plain := d.exponent() <= 0 && uint64(-int64(d.exponent())) <= n+5
	t.size = n
	if t.negative {
		t.size++
	}
	if plain {
		pointPos := int64(n) + int64(d.exponent())
		if d.exponent() < 0 {
			if pointPos > 0 {
				t.size++ // decimal point within the coefficient
			} else {
				t.size += 2 + uint64(-pointPos) // 0. and leading zeros
				t.zeros = int(-pointPos)
			}
		}
		if pointPos > 0 && uint64(pointPos) < n {
			t.splitAt = uint64(pointPos)
		}
	} else {
		t.scientific = true
		if n > 1 {
			t.size++ // decimal point after the first digit
			t.splitAt = 1
		}
		t.size += 2 + uint64(wordDigits(t.expMagnitude)) // E, sign, digits
	}
	if maxBytes != 0 && t.size > maxBytes {
		return t, budgetError(op, AxisOutputBytes, maxBytes)
	}
	if t.size > addressLimit {
		return t, newError(op, ErrInsufficientStorage)
	}
	return t, nil
}

// emit writes the text left to right into buf and returns the bytes used
// in its final fill. With a nil sink buf is exactly t.size long; otherwise
// a piece that would overflow buf first flushes it to sink. A piece is at
// most 22 bytes, and the sign and zero prefix at most 8, so a sink's buf
// needs at least 30 bytes.
func (t *slowText) emit(buf []byte, sink *strings.Builder) int {
	i := 0
	if t.negative {
		buf[i] = '-'
		i++
	}
	if t.zeros >= 0 {
		buf[i], buf[i+1] = '0', '.'
		i += 2
		for range t.zeros {
			buf[i] = '0'
			i++
		}
	}
	var emitted uint64
	for k := t.v.count - 1; k >= 0; k-- {
		limb := t.v.limb(k)
		width := decimalLimbDigits
		if k == t.v.count-1 {
			width = int(limbDigits(limb))
		}
		// The point falls inside this limb's digits or right after them;
		// splitAt is zero or below n, so neither holds for no point.
		inside := t.splitAt > emitted && t.splitAt < emitted+uint64(width)
		after := t.splitAt == emitted+uint64(width)
		piece := width
		if inside || after {
			piece++
		}
		if sink != nil && len(buf)-i < piece {
			sink.Write(buf[:i])
			i = 0
		}
		if width == decimalLimbDigits {
			emitEighteen(buf, i+decimalLimbDigits, limb)
		} else {
			emitWord(buf, i+width, limb)
		}
		if inside {
			at := i + int(t.splitAt-emitted)
			copy(buf[at+1:i+width+1], buf[at:i+width])
			buf[at] = '.'
		}
		i += piece
		if after {
			buf[i-1] = '.'
		}
		emitted += uint64(width)
	}
	if t.scientific {
		piece := 2 + wordDigits(t.expMagnitude)
		if sink != nil && len(buf)-i < piece {
			sink.Write(buf[:i])
			i = 0
		}
		buf[i], buf[i+1] = 'E', '+'
		if t.expNegative {
			buf[i+1] = '-'
		}
		i += piece
		emitWord(buf, i, t.expMagnitude)
	}
	return i
}

// appendSlowText appends the canonical text of a slow coefficient at its
// exact size, growing dst at most once; on refusal dst is unchanged.
func (d Decimal) appendSlowText(dst []byte) ([]byte, error) {
	layout, err := d.slowTextLayout(0, math.MaxInt)
	if err != nil {
		return dst, err
	}
	start := len(dst)
	dst = slices.Grow(dst, int(layout.size))[:start+int(layout.size)]
	layout.emit(dst[start:], nil)
	return dst, nil
}

// String returns canonical text, or a nonnumeric resource diagnostic when
// the checked output size is not addressable.
func (d Decimal) String() string {
	return diagnoseText(d.Text())
}

// resourceLimitDiagnostic is String's nonnumeric result on checked refusal.
const resourceLimitDiagnostic = "%!decimal(resource limit)"

// diagnoseText maps a checked Text refusal to String's diagnostic.
func diagnoseText(s string, err error) string {
	if err != nil {
		return resourceLimitDiagnostic
	}
	return s
}

// inlineTextMax bounds canonical text for an inline coefficient: a sign, at
// most 39 digits, and either "0." plus five leading zeros or a point, "E",
// an exponent sign and ten exponent digits.
const inlineTextMax = 56

// appendInlineText appends Text's canonical form for an inline coefficient,
// refusing before any append when the exact size exceeds a positive quota.
// Common short plain scales pack left-aligned in 64-bit words; all
// other inline shapes are sized and emitted right to left into the tail.
func (d Decimal) appendSlowTextBudget(dst []byte, maxBytes, maxAlloc uint64, op string) ([]byte, error) {
	layout, err := d.slowTextLayoutOp(maxBytes, math.MaxInt, op)
	if err != nil {
		return dst, err
	}
	if layout.size > uint64(math.MaxInt)-uint64(len(dst)) {
		return dst, newError(op, ErrInsufficientStorage)
	}
	if maxAlloc != 0 && int(layout.size) > cap(dst)-len(dst) {
		if err := (limits{MaxAllocBytes: maxAlloc}).checkAlloc(op, uint64(len(dst))+layout.size); err != nil {
			return dst, err
		}
	}
	start := len(dst)
	dst = slices.Grow(dst, int(layout.size))[:start+int(layout.size)]
	layout.emit(dst[start:], nil)
	return dst, nil
}

func (d Decimal) appendInlineText(dst []byte, maxBytes uint64) ([]byte, error) {
	return d.appendInlineTextOp(dst, maxBytes, "Text")
}

func (d Decimal) appendInlineTextOp(dst []byte, maxBytes uint64, op string) ([]byte, error) {
	if d.words.hi == 0 {
		w := d.words.lo
		if frac, ok := isPlain16Canonical(w, d.exponent()); ok {
			out, admitted := coretext.AppendPlain16Budget(dst, w, frac, d.negative(), maxBytes)
			if !admitted {
				return dst, budgetError(op, AxisOutputBytes, maxBytes)
			}
			return out, nil
		}
		n := wordDigits(w)
		size := d.inlineTextSize(n)
		if maxBytes != 0 && uint64(size) > maxBytes {
			return dst, budgetError(op, AxisOutputBytes, maxBytes)
		}
		start := len(dst)
		dst = growInline(dst, size)
		d.emitWordText(dst[start:], n)
		return dst, nil
	}
	c := splitWide(d.words)
	size := d.inlineTextSize(c.n)
	if maxBytes != 0 && uint64(size) > maxBytes {
		return dst, budgetError(op, AxisOutputBytes, maxBytes)
	}
	start := len(dst)
	dst = growInline(dst, size)
	d.emitWideText(dst[start:], c)
	return dst, nil
}

// wideCoefficient is a two-word inline coefficient split for right-to-left
// emission: the digits of head, unpadded, then one or two
// zero-padded nineteen-digit groups, mid before low. n is the total digit
// count.
type wideCoefficient struct {
	head, mid, low uint64
	groups, n      int
}

// splitWide splits an inline coefficient of at least 2^64 using precomputed
// 10^19 reciprocals, with a second split only at or above 10^19×2^64.
func splitWide(w uint128) wideCoefficient {
	q, low := divPow10Wide(w, 19)
	if q.hi == 0 {
		return wideCoefficient{head: q.lo, low: low, groups: 1, n: 19 + wordDigits(q.lo)}
	}
	// q < 2^128/10^19 < 4×10^19: one leading digit and nineteen more.
	top, mid := divPow10Wide(q, 19)
	return wideCoefficient{head: top.lo, mid: mid, low: low, groups: 2, n: 39}
}

// emitDigits writes c's n digits so that they end just before dst[end] and
// returns the index of the first digit.
func (c *wideCoefficient) emitDigits(dst []byte, end int) int {
	emitPadded19(dst, end, c.low)
	end -= 19
	if c.groups > 1 {
		emitPadded19(dst, end, c.mid)
		end -= 19
	}
	return emitWord(dst, end, c.head)
}

// inlineTextSize returns the exact canonical text length of an inline
// coefficient of n digits. The plain/scientific choice is Text's: plain
// when the exponent is at most zero and at most n+5 zeros follow the point
// before the coefficient's last digit.
func (d Decimal) inlineTextSize(n int) int {
	e := int64(d.exponent())
	size := 0
	if d.negative() {
		size = 1
	}
	if e <= 0 && -e <= int64(n)+5 {
		return size + plainTextSize(n, int(-e))
	}
	adjusted := int64(n) - 1 + e
	return size + plainTextSize(n, n-1) + 2 + wordDigits(uint64(max(adjusted, -adjusted)))
}

// emitWordText fills dst, exactly inlineTextSize long, with the canonical
// text of a one-word coefficient of n digits.
func (d Decimal) emitWordText(dst []byte, n int) {
	if e := int64(d.exponent()); e <= 0 && -e <= int64(n)+5 {
		emitInlinePlain(dst, d.words.lo, int(-e), d.negative())
		return
	}
	dst, frac := d.emitInlineExponent(dst, n)
	emitInlinePlain(dst, d.words.lo, frac, d.negative())
}

// emitWideText fills dst, exactly inlineTextSize long, with the canonical
// text of the two-word coefficient c.
func (d Decimal) emitWideText(dst []byte, c wideCoefficient) {
	dst, frac := d.emitInlineExponent(dst, c.n)
	end := plainDigitsEnd(len(dst), c.n, frac)
	finishPlain(dst, c.emitDigits(dst, end), end, frac, d.negative())
}

// emitInlineExponent starts the canonical text of an inline coefficient of
// n digits in dst, exactly inlineTextSize long. Scientific text is the
// plain rendering of the coefficient with n-1 fractional digits followed by
// E, the exponent sign and the adjusted exponent's digits: it writes that
// suffix and returns the prefix left for the plain part with its frac.
// Plain text returns dst whole and the exponent's magnitude as frac.
func (d Decimal) emitInlineExponent(dst []byte, n int) ([]byte, int) {
	e := int64(d.exponent())
	if e <= 0 && -e <= int64(n)+5 {
		return dst, int(-e)
	}
	adjusted := int64(n) - 1 + e
	magnitude, sign := uint64(adjusted), byte('+')
	if adjusted < 0 {
		magnitude, sign = uint64(-adjusted), '-'
	}
	i := emitWord(dst, len(dst), magnitude)
	dst[i-2], dst[i-1] = 'E', sign
	return dst[:i-2], n - 1
}

// plainTextSize is the unsigned length of a coefficient of n digits written
// with frac fractional digits: the integer digits (at least "0"), and when
// frac is positive a point and frac digits, zero-padded on the left.
func plainTextSize(n, frac int) int {
	if frac == 0 {
		return n
	}
	return max(n-frac, 1) + 1 + frac
}

// emitInlinePlain writes w×10^-frac right-aligned at the end of dst (which
// holds at least plainTextSize plus one sign byte) and returns the starting
// index: frac fractional digits (eight or two per division, zero-padded on
// the left), the point, the integer digits (at least one), and '-' when
// negative.
func emitInlinePlain(dst []byte, w uint64, frac int, negative bool) int {
	i := len(dst)
	if frac > 0 {
		if frac == 2 {
			q := w / 100
			r := (w - q*100) * 2
			dst[i-1] = twoDigits[r+1]
			dst[i-2] = twoDigits[r]
			dst[i-3] = '.'
			i -= 3
			w = q
		} else {
			for ; frac >= 8; frac -= 8 {
				q := w / 1e8
				emitEight(dst, i, uint32(w-q*1e8))
				i -= 8
				w = q
			}
			for ; frac >= 2; frac -= 2 {
				q := w / 100
				r := (w - q*100) * 2
				i -= 2
				dst[i], dst[i+1] = twoDigits[r], twoDigits[r+1]
				w = q
			}
			if frac == 1 {
				q := w / 10
				i--
				dst[i] = byte('0' + w - q*10)
				w = q
			}
			i--
			dst[i] = '.'
		}
	}
	i = emitWord(dst, i, w)
	if negative {
		i--
		dst[i] = '-'
	}
	return i
}

// plainDigitsEnd is where the n coefficient digits of plain text exactly
// size long end before finishPlain places the point: one byte short of the
// end when the point falls within the digits and at most as many digits
// follow it as precede it, so finishPlain moves the shorter side.
func plainDigitsEnd(size, n, frac int) int {
	if frac > 0 && frac <= n-frac {
		return size - 1
	}
	return size
}

// finishPlain completes plain text in dst, exactly plainTextSize long plus
// one byte for a sign, whose coefficient digits fill dst[start:end] with
// end from plainDigitsEnd. With frac fractional digits it moves the
// fraction one byte right (end short of len(dst)) or the integer digits
// one byte left for the point or, when no integer digit remains, writes
// "0." and the zeros between the point and the digits; then '-' when
// negative.
func finishPlain(dst []byte, start, end, frac int, negative bool) {
	if frac > 0 {
		point := end - frac
		switch {
		case end < len(dst):
			for i := end; i > point; i-- {
				dst[i] = dst[i-1]
			}
			dst[point] = '.'
		case point > start:
			for i := start; i < point; i++ {
				dst[i-1] = dst[i]
			}
			dst[point-1] = '.'
			start--
		default:
			for i := point; i < start; i++ {
				dst[i] = '0'
			}
			dst[point-2], dst[point-1] = '0', '.'
			start = point - 2
		}
	}
	if negative {
		dst[start-1] = '-'
	}
}

// emitWord writes the decimal digits of w so that they end just before
// dst[end], eight per 64-bit division and then two per 32-bit division,
// and returns the index of the first digit.
func emitWord(dst []byte, end int, w uint64) int {
	i := end
	for w >= 1e8 {
		q := w / 1e8
		emitEight(dst, i, uint32(w-q*1e8))
		i -= 8
		w = q
	}
	v := uint32(w)
	for v >= 100 {
		q := v / 100
		r := (v - q*100) * 2
		i -= 2
		dst[i], dst[i+1] = twoDigits[r], twoDigits[r+1]
		v = q
	}
	if v >= 10 {
		r := v * 2
		i -= 2
		dst[i], dst[i+1] = twoDigits[r], twoDigits[r+1]
		return i
	}
	i--
	dst[i] = byte('0' + v)
	return i
}

// emitEight writes v < 10^8 as exactly eight digits ending just before
// dst[end] with one store.
func emitEight(dst []byte, end int, v uint32) {
	coretext.PutEightDigits(dst[end-8:end], v)
}

// emitEighteen writes a base-10^18 limb as exactly eighteen digits ending just
// before dst[end].
func emitEighteen(dst []byte, end int, v uint64) {
	coretext.PutEighteenDigits(dst[end-18:end], v)
}

// emitPadded19 writes v < 10^19 as exactly nineteen digits ending just
// before dst[end].
func emitPadded19(dst []byte, end int, v uint64) {
	coretext.PutNineteenDigits(dst[end-19:end], v)
}

// twoDigits holds the two-digit decimal text of 00 through 99.
const twoDigits = "0001020304050607080910111213141516171819" +
	"2021222324252627282930313233343536373839" +
	"4041424344454647484950515253545556575859" +
	"6061626364656667686970717273747576777879" +
	"8081828384858687888990919293949596979899"

// wordDigits is the decimal digit count of w, at least one. 1233/4096
// approximates log10(2), so the bit-length estimate is exact or one low
// and one comparison against pow10Words corrects it.
func wordDigits(w uint64) int {
	n := bits.Len64(w) * 1233 >> 12
	if w >= pow10Words[n] {
		n++
	}
	return max(n, 1)
}

// appendUint128 appends the decimal digits of an unsigned 128-bit value.
func appendUint128(dst []byte, w uint128) []byte {
	var buf [39]byte
	if w.hi == 0 {
		return append(dst, buf[emitWord(buf[:], len(buf), w.lo):]...)
	}
	c := splitWide(w)
	return append(dst, buf[c.emitDigits(buf[:], len(buf)):]...)
}
