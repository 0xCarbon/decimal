// SPDX-License-Identifier: Apache-2.0

package fixed

import (
	"math"
	"strconv"

	"github.com/0xCarbon/decimal/core/arith"
)

const (
	scanSaturation = int64(1) << 62
	maxUint64Div10 = math.MaxUint64 / 10
	maxUint64Mod10 = math.MaxUint64 % 10
)

const twoDigits = "0001020304050607080910111213141516171819" +
	"2021222324252627282930313233343536373839" +
	"4041424344454647484950515253545556575859" +
	"6061626364656667686970717273747576777879" +
	"8081828384858687888990919293949596979899"

// Parse64 parses a decimal literal into a Dec64 with zero heap allocations.
// Accepted grammar: [+-]? (D+ ('.' D*)? | '.' D+) ([eE] [+-]? D+)?
// Returns ErrConversionSyntax for malformed input, ErrExponentRange if the
// effective exponent leaves int32, or ErrOverflow if the written magnitude
// exceeds uint64.
func Parse64[T Literal](s T) (Dec64, error) {
	n := len(s)
	if n == 0 {
		return Dec64{}, ErrConversionSyntax
	}
	i := 0
	neg := false
	if s[0] == '+' || s[0] == '-' {
		neg = s[0] == '-'
		i = 1
	}

	var mag uint64
	overflow := false
	intStart := i
	for ; i < n; i++ {
		d := s[i] - '0'
		if d > 9 {
			break
		}
		if !overflow {
			if mag < maxUint64Div10 || (mag == maxUint64Div10 && uint64(d) <= maxUint64Mod10) {
				mag = mag*10 + uint64(d)
			} else {
				overflow = true
			}
		}
	}
	intDigits := i - intStart

	fracDigits := 0
	if i < n && s[i] == '.' {
		i++
		fracStart := i
		for ; i < n; i++ {
			d := s[i] - '0'
			if d > 9 {
				break
			}
			if !overflow {
				if mag < maxUint64Div10 || (mag == maxUint64Div10 && uint64(d) <= maxUint64Mod10) {
					mag = mag*10 + uint64(d)
				} else {
					overflow = true
				}
			}
		}
		fracDigits = i - fracStart
	}

	if intDigits+fracDigits == 0 {
		return Dec64{}, ErrConversionSyntax
	}

	var expVal int64
	if i < n {
		var ok bool
		expVal, ok = parseExponent(s[i:])
		if !ok {
			return Dec64{}, ErrConversionSyntax
		}
	}

	effExp := effectiveExponent(expVal, fracDigits)
	if effExp < math.MinInt32 || effExp > math.MaxInt32 {
		return Dec64{}, ErrExponentRange
	}
	if overflow {
		return Dec64{}, ErrOverflow
	}
	return FromParts64(mag, int32(effExp), neg), nil
}

// MustParse64 parses s as a Dec64 and panics if parsing fails.
func MustParse64[T Literal](s T) Dec64 {
	v, err := Parse64(s)
	if err != nil {
		panic(err)
	}
	return v
}

// Parse128 parses a decimal literal into a Dec128 with zero heap allocations.
// Accepted grammar: [+-]? (D+ ('.' D*)? | '.' D+) ([eE] [+-]? D+)?
// Returns ErrConversionSyntax for malformed input, ErrExponentRange if the
// effective exponent leaves int32, or ErrOverflow if the written magnitude
// exceeds Uint128.
func Parse128[T Literal](s T) (Dec128, error) {
	n := len(s)
	if n == 0 {
		return Dec128{}, ErrConversionSyntax
	}
	i := 0
	neg := false
	if s[0] == '+' || s[0] == '-' {
		neg = s[0] == '-'
		i = 1
	}

	var w arith.Uint128
	wide := false
	overflow := false

	intStart := i
	for ; i < n; i++ {
		d := s[i] - '0'
		if d > 9 {
			break
		}
		if overflow {
			continue
		}
		if !wide {
			if w.Lo < maxUint64Div10 || (w.Lo == maxUint64Div10 && uint64(d) <= maxUint64Mod10) {
				w.Lo = w.Lo*10 + uint64(d)
				continue
			}
			wide = true
		}
		var c1, c2 uint64
		w, c1 = w.Mul10()
		w, c2 = w.Add64(uint64(d))
		if c1|c2 != 0 {
			overflow = true
		}
	}
	intDigits := i - intStart

	fracDigits := 0
	if i < n && s[i] == '.' {
		i++
		fracStart := i
		for ; i < n; i++ {
			d := s[i] - '0'
			if d > 9 {
				break
			}
			if overflow {
				continue
			}
			if !wide {
				if w.Lo < maxUint64Div10 || (w.Lo == maxUint64Div10 && uint64(d) <= maxUint64Mod10) {
					w.Lo = w.Lo*10 + uint64(d)
					continue
				}
				wide = true
			}
			var c1, c2 uint64
			w, c1 = w.Mul10()
			w, c2 = w.Add64(uint64(d))
			if c1|c2 != 0 {
				overflow = true
			}
		}
		fracDigits = i - fracStart
	}

	if intDigits+fracDigits == 0 {
		return Dec128{}, ErrConversionSyntax
	}

	var expVal int64
	if i < n {
		var ok bool
		expVal, ok = parseExponent(s[i:])
		if !ok {
			return Dec128{}, ErrConversionSyntax
		}
	}

	effExp := effectiveExponent(expVal, fracDigits)
	if effExp < math.MinInt32 || effExp > math.MaxInt32 {
		return Dec128{}, ErrExponentRange
	}
	if overflow {
		return Dec128{}, ErrOverflow
	}
	return FromUint128(w, int32(effExp), neg), nil
}

// MustParse128 parses s as a Dec128 and panics if parsing fails.
func MustParse128[T Literal](s T) Dec128 {
	v, err := Parse128(s)
	if err != nil {
		panic(err)
	}
	return v
}

func parseExponent[T Literal](s T) (int64, bool) {
	n := len(s)
	if n < 2 || (s[0] != 'e' && s[0] != 'E') {
		return 0, false
	}
	i := 1
	negExp := false
	if s[i] == '+' || s[i] == '-' {
		negExp = s[i] == '-'
		i++
		if i == n {
			return 0, false
		}
	}
	var mag int64
	for ; i < n; i++ {
		d := s[i] - '0'
		if d > 9 {
			return 0, false
		}
		if mag <= scanSaturation/10 {
			mag = mag*10 + int64(d)
			if mag > scanSaturation {
				mag = scanSaturation
			}
		} else {
			mag = scanSaturation
		}
	}
	if negExp {
		return -mag, true
	}
	return mag, true
}

func effectiveExponent(expVal int64, fracDigits int) int64 {
	if expVal == scanSaturation {
		return scanSaturation
	}
	if expVal == -scanSaturation {
		return -scanSaturation
	}
	eff := expVal - int64(fracDigits)
	if eff > scanSaturation {
		return scanSaturation
	}
	if eff < -scanSaturation {
		return -scanSaturation
	}
	return eff
}

// emitUint64 writes the decimal digits of w right-aligned at dst[:end] and
// returns the starting index.
func emitUint64(dst []byte, end int, w uint64) int {
	i := end
	for w >= 100 {
		q := w / 100
		r := (w - q*100) * 2
		i -= 2
		dst[i] = twoDigits[r]
		dst[i+1] = twoDigits[r+1]
		w = q
	}
	if w >= 10 {
		r := w * 2
		i -= 2
		dst[i] = twoDigits[r]
		dst[i+1] = twoDigits[r+1]
		return i
	}
	i--
	dst[i] = byte('0' + w)
	return i
}

// emitPadded19 writes exactly 19 zero-padded decimal digits of v (< 10^19)
// into dst[end-19:end].
func emitPadded19(dst []byte, end int, v uint64) {
	i := end
	for range 9 {
		q := v / 100
		r := (v - q*100) * 2
		i -= 2
		dst[i] = twoDigits[r]
		dst[i+1] = twoDigits[r+1]
		v = q
	}
	dst[i-1] = byte('0' + v)
}

func emitUint128(dst []byte, end int, w arith.Uint128) int {
	if w.Hi == 0 {
		return emitUint64(dst, end, w.Lo)
	}
	q, low := arith.DivPow10Uint128(w, arith.MaxPow10Word)
	emitPadded19(dst, end, low)
	if q.Hi == 0 {
		return emitUint64(dst, end-19, q.Lo)
	}
	top, mid := arith.DivPow10Uint128(q, arith.MaxPow10Word)
	emitPadded19(dst, end-19, mid)
	return emitUint64(dst, end-38, top.Lo)
}

func appendCanonical(dst []byte, digits []byte, exp int32, neg bool) []byte {
	n := len(digits)
	e := int64(exp)
	adj := e + int64(n) - 1
	if neg {
		dst = append(dst, '-')
	}
	// Plain notation iff exp <= 0 and adjusted exponent >= -6 (GDA canonical form).
	if e <= 0 && adj >= -6 {
		if e == 0 {
			return append(dst, digits...)
		}
		pointPos := int(int64(n) + e)
		if pointPos > 0 {
			dst = append(dst, digits[:pointPos]...)
			dst = append(dst, '.')
			return append(dst, digits[pointPos:]...)
		}
		dst = append(dst, '0', '.')
		for range -pointPos {
			dst = append(dst, '0')
		}
		return append(dst, digits...)
	}
	// Scientific notation.
	dst = append(dst, digits[0])
	if n > 1 {
		dst = append(dst, '.')
		dst = append(dst, digits[1:]...)
	}
	dst = append(dst, 'E')
	if adj >= 0 {
		dst = append(dst, '+')
	} else {
		dst = append(dst, '-')
		adj = -adj
	}
	return strconv.AppendUint(dst, uint64(adj), 10)
}

// AppendText appends the canonical GDA text of d to dst without allocating
// when dst has sufficient capacity (at most 34 bytes for Dec64).
// Implements encoding.TextAppender.
func (d Dec64) AppendText(dst []byte) ([]byte, error) {
	var dbuf [20]byte
	start := emitUint64(dbuf[:], len(dbuf), d.mag)
	return appendCanonical(dst, dbuf[start:], d.Exponent(), d.IsNegative()), nil
}

// Text returns the canonical GDA text of d.
func (d Dec64) Text() string {
	var buf [40]byte
	out, _ := d.AppendText(buf[:0])
	return string(out)
}

// String returns the canonical GDA text of d.
func (d Dec64) String() string {
	return d.Text()
}

// MarshalText implements encoding.TextMarshaler.
func (d Dec64) MarshalText() ([]byte, error) {
	var buf [40]byte
	out, _ := d.AppendText(buf[:0])
	res := make([]byte, len(out))
	copy(res, out)
	return res, nil
}

// UnmarshalText implements encoding.TextUnmarshaler. On error d is unchanged.
func (d *Dec64) UnmarshalText(text []byte) error {
	if d == nil {
		return ErrInvalidOperation
	}
	v, err := Parse64(text)
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// AppendText appends the canonical GDA text of d to dst without allocating
// when dst has sufficient capacity (at most 53 bytes for Dec128).
// Implements encoding.TextAppender.
func (d Dec128) AppendText(dst []byte) ([]byte, error) {
	var dbuf [39]byte
	start := emitUint128(dbuf[:], len(dbuf), d.words)
	return appendCanonical(dst, dbuf[start:], d.Exponent(), d.IsNegative()), nil
}

// Text returns the canonical GDA text of d.
func (d Dec128) Text() string {
	var buf [64]byte
	out, _ := d.AppendText(buf[:0])
	return string(out)
}

// String returns the canonical GDA text of d.
func (d Dec128) String() string {
	return d.Text()
}

// MarshalText implements encoding.TextMarshaler.
func (d Dec128) MarshalText() ([]byte, error) {
	var buf [64]byte
	out, _ := d.AppendText(buf[:0])
	res := make([]byte, len(out))
	copy(res, out)
	return res, nil
}

// UnmarshalText implements encoding.TextUnmarshaler. On error d is unchanged.
func (d *Dec128) UnmarshalText(text []byte) error {
	if d == nil {
		return ErrInvalidOperation
	}
	v, err := Parse128(text)
	if err != nil {
		return err
	}
	*d = v
	return nil
}

// AppendText appends the canonical text when Valid is true, or nothing when
// invalid (null). Implements encoding.TextAppender.
func (n NullDec64) AppendText(dst []byte) ([]byte, error) {
	if !n.Valid {
		return dst, nil
	}
	return n.Dec64.AppendText(dst)
}

// MarshalText implements encoding.TextMarshaler: empty bytes when invalid,
// canonical text otherwise.
func (n NullDec64) MarshalText() ([]byte, error) {
	if !n.Valid {
		return nil, nil
	}
	return n.Dec64.MarshalText()
}

// UnmarshalText implements encoding.TextUnmarshaler: empty input sets Valid to
// false and clears Dec64; otherwise parses as Dec64 with Valid true. On error
// n is unchanged.
func (n *NullDec64) UnmarshalText(text []byte) error {
	if n == nil {
		return ErrInvalidOperation
	}
	if len(text) == 0 {
		*n = NullDec64{}
		return nil
	}
	v, err := Parse64(text)
	if err != nil {
		return err
	}
	*n = Null64Of(v)
	return nil
}

// AppendText appends the canonical text when Valid is true, or nothing when
// invalid (null). Implements encoding.TextAppender.
func (n NullDec128) AppendText(dst []byte) ([]byte, error) {
	if !n.Valid {
		return dst, nil
	}
	return n.Dec128.AppendText(dst)
}

// MarshalText implements encoding.TextMarshaler: empty bytes when invalid,
// canonical text otherwise.
func (n NullDec128) MarshalText() ([]byte, error) {
	if !n.Valid {
		return nil, nil
	}
	return n.Dec128.MarshalText()
}

// UnmarshalText implements encoding.TextUnmarshaler: empty input sets Valid to
// false and clears Dec128; otherwise parses as Dec128 with Valid true. On error
// n is unchanged.
func (n *NullDec128) UnmarshalText(text []byte) error {
	if n == nil {
		return ErrInvalidOperation
	}
	if len(text) == 0 {
		*n = NullDec128{}
		return nil
	}
	v, err := Parse128(text)
	if err != nil {
		return err
	}
	*n = Null128Of(v)
	return nil
}
