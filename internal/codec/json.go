// SPDX-License-Identifier: Apache-2.0

package codec

import (
	"math/bits"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/0xCarbon/decimal/internal/simd"
)

// IsJSONSpace reports whether b is RFC 8259 JSON insignificant whitespace
// (space, horizontal tab, line feed, or carriage return).
func IsJSONSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

// TrimJSONSpace strips leading and trailing RFC 8259 whitespace from raw.
func TrimJSONSpace(raw []byte) []byte {
	if len(raw) > 0 && raw[0] > ' ' && raw[len(raw)-1] > ' ' {
		return raw
	}
	for len(raw) > 0 && IsJSONSpace(raw[0]) {
		raw = raw[1:]
	}
	for len(raw) > 0 && IsJSONSpace(raw[len(raw)-1]) {
		raw = raw[:len(raw)-1]
	}
	return raw
}

// JSONDecodeEnvelope checks the two decoded D-byte objects against resident
// raw R and maxObject, returning R + 2*D on success.
func JSONDecodeEnvelope(rawBytes, decodedBytes, maxObject uint64) (uint64, bool) {
	if rawBytes < 2 || rawBytes > maxObject || decodedBytes > rawBytes-2 || decodedBytes > maxObject {
		return 0, false
	}
	hi, twice := bits.Mul64(decodedBytes, 2)
	if hi != 0 {
		return 0, false
	}
	total, carry := bits.Add64(rawBytes, twice, 0)
	return total, carry == 0
}

// JSONHex4 decodes exactly four ASCII hexadecimal digits from raw[:4].
func JSONHex4(raw []byte) (rune, bool) {
	if len(raw) < 4 {
		return 0, false
	}
	var value rune
	for _, b := range raw[:4] {
		value <<= 4
		switch {
		case '0' <= b && b <= '9':
			value += rune(b - '0')
		case 'a' <= b && b <= 'f':
			value += rune(b-'a') + 10
		case 'A' <= b && b <= 'F':
			value += rune(b-'A') + 10
		default:
			return 0, false
		}
	}
	return value, true
}

// WalkJSONQuoted validates one RFC 8259 JSON string token (including enclosing
// quotes) and computes its decoded byte length. When dst is nil it counts
// without allocating; when dst is non-nil it writes the decoded bytes into dst.
// Invalid escapes, unescaped control bytes (< 0x20), unescaped quotes, and
// invalid raw UTF-8 are rejected. Long runs of unescaped bytes are skipped at
// SIMD width via internal/simd.JSONQuoteSpan.
func WalkJSONQuoted(token, dst []byte) (int, bool) {
	if len(token) < 2 || token[0] != '"' || token[len(token)-1] != '"' {
		return 0, false
	}
	body := token[1 : len(token)-1]
	n := 0
	emit := func(src []byte) bool {
		if len(src) > len(body)-n || dst != nil && n+len(src) > len(dst) {
			return false
		}
		if dst != nil {
			copy(dst[n:], src)
		}
		n += len(src)
		return true
	}
	emitByte := func(b byte) bool {
		if n >= len(body) || dst != nil && n >= len(dst) {
			return false
		}
		if dst != nil {
			dst[n] = b
		}
		n++
		return true
	}
	emitRune := func(r rune) bool {
		var buf [utf8.UTFMax]byte
		size := utf8.EncodeRune(buf[:], r)
		return emit(buf[:size])
	}
	for i := 0; i < len(body); {
		if span := simd.JSONQuoteSpan(body[i:]); span > 0 {
			chunk := body[i : i+span]
			if !utf8.Valid(chunk) || !emit(chunk) {
				return 0, false
			}
			i += span
			if i == len(body) {
				break
			}
		}
		if body[i] != '\\' {
			// JSONQuoteSpan stops only on '\\', '"', or control bytes (< 0x20).
			return 0, false
		}
		if i+1 >= len(body) {
			return 0, false
		}
		var value byte
		switch body[i+1] {
		case '"', '\\', '/':
			value = body[i+1]
		case 'b':
			value = '\b'
		case 'f':
			value = '\f'
		case 'n':
			value = '\n'
		case 'r':
			value = '\r'
		case 't':
			value = '\t'
		case 'u':
			if len(body)-i < 6 {
				return 0, false
			}
			r, ok := JSONHex4(body[i+2 : i+6])
			if !ok {
				return 0, false
			}
			i += 6
			if 0xD800 <= r && r <= 0xDBFF && len(body)-i >= 6 && body[i] == '\\' && body[i+1] == 'u' {
				if low, ok := JSONHex4(body[i+2 : i+6]); ok && 0xDC00 <= low && low <= 0xDFFF {
					r = utf16.DecodeRune(r, low)
					i += 6
				}
			}
			if 0xD800 <= r && r <= 0xDFFF {
				r = utf8.RuneError
			}
			if !emitRune(r) {
				return 0, false
			}
			continue
		default:
			return 0, false
		}
		if !emitByte(value) {
			return 0, false
		}
		i += 2
	}
	return n, true
}
