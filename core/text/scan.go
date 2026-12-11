// SPDX-License-Identifier: Apache-2.0

package text

import (
	"math"
	"math/bits"

	"github.com/0xCarbon/decimal/internal/simd"
)

// Literal is the text constraint accepted by generic decimal scanners and
// parsers: any string or byte slice type.
type Literal interface {
	~string | ~[]byte
}

// ScanSaturation bounds the effective exponent produced by ScanDecimal so
// arbitrarily large lexical exponents saturate cleanly without int64 wrap.
const ScanSaturation = int64(1) << 62

// ScanStatus reports the outcome of ScanDecimal.
type ScanStatus uint8

const (
	// ScanOK means the literal is syntactically valid and its effective
	// exponent fits int32.
	ScanOK ScanStatus = iota
	// ScanSyntax means the input is not a valid decimal literal.
	ScanSyntax
	// ScanRange means the literal is syntactically valid, but its effective
	// exponent lies outside [math.MinInt32, math.MaxInt32].
	ScanRange
)

// ScannedParts is a zero-allocation lexical view into a decimal literal.
// Exponent is the effective exponent (lexical exponent minus len(Fraction)),
// saturated to ±ScanSaturation.
type ScannedParts[T Literal] struct {
	Integral T
	Fraction T
	Exponent int64
	Negative bool
}

// Load64 reads eight bytes from s[0:8] in little-endian order. The Go compiler
// lowers this pattern into a single unaligned 64-bit load on amd64/arm64.
func Load64[T Literal](s T) uint64 {
	_ = s[7]
	return uint64(s[0]) | uint64(s[1])<<8 | uint64(s[2])<<16 | uint64(s[3])<<24 |
		uint64(s[4])<<32 | uint64(s[5])<<40 | uint64(s[6])<<48 | uint64(s[7])<<56
}

// IsEightDigits reports whether the little-endian 64-bit word x holds eight
// ASCII decimal digits ('0'..'9') using 5-op SWAR classification.
func IsEightDigits(x uint64) bool {
	const high = 0x8080808080808080
	low := x &^ high
	return (^(low+0x5050505050505050)|(low+0x4646464646464646)|x)&high == 0
}

// ParseEightDigits converts eight validated ASCII digits packed little-endian
// (most-significant digit in byte 0) into their uint32 value in [0, 99_999_999]
// via pairwise SWAR multiply-adds.
func ParseEightDigits(x uint64) uint32 {
	x -= 0x3030303030303030
	x = x*10 + x>>8
	x = ((x&0x000000FF000000FF)*(100+(1_000_000<<32)) + (x>>16&0x000000FF000000FF)*(1+(10_000<<32))) >> 32
	return uint32(x)
}

// DigitSpan returns the length of the leading run of ASCII digits ('0'..'9')
// in s, delegating to internal/simd (AVX-512 / AVX2 / AVX-128 / NEON under
// GOEXPERIMENT=simd, and 5-op SWAR otherwise).
func DigitSpan[T Literal](s T) int {
	switch v := any(s).(type) {
	case []byte:
		return simd.DigitSpan(v)
	case string:
		return simd.DigitSpanString(v)
	}
	return digitSpanSWAR(s)
}

// digitSpanSWAR advances eight bytes per step with 5-op SWAR arithmetic for
// named ~string / ~[]byte types.
func digitSpanSWAR[T Literal](s T) int {
	const high = 0x8080808080808080
	i := 0
	for ; len(s)-i >= 8; i += 8 {
		x := Load64(s[i : i+8])
		low := x &^ high
		if other := (^(low + 0x5050505050505050) | (low + 0x4646464646464646) | x) & high; other != 0 {
			return i + bits.TrailingZeros64(other)>>3
		}
	}
	for ; i < len(s); i++ {
		if s[i]-'0' > 9 {
			return i
		}
	}
	return i
}

// ValidDigits reports whether every byte in s is an ASCII digit ('0'..'9').
// An empty input returns true.
func ValidDigits[T Literal](s T) bool {
	return DigitSpan(s) == len(s)
}

// ZeroSpan returns the length of the leading run of ASCII '0' bytes in s,
// delegating to internal/simd (AVX-512 / AVX2 / AVX-128 / NEON under
// GOEXPERIMENT=simd, and SWAR otherwise).
func ZeroSpan[T Literal](s T) int {
	switch v := any(s).(type) {
	case []byte:
		return simd.ZeroSpan(v)
	case string:
		return simd.ZeroSpanString(v)
	}
	return zeroSpanSWAR(s)
}

func zeroSpanSWAR[T Literal](s T) int {
	const zeros = 0x3030303030303030
	i := 0
	for ; len(s)-i >= 8; i += 8 {
		if other := Load64(s[i:i+8]) ^ zeros; other != 0 {
			return i + bits.TrailingZeros64(other)>>3
		}
	}
	for ; i < len(s); i++ {
		if s[i] != '0' {
			return i
		}
	}
	return i
}

// ScanDecimal splits a decimal literal into its integral digits, fractional
// digits, effective exponent (lexical exponent minus len(Fraction)), and sign
// without allocating.
//
// Accepted grammar: [+-]? (D+ ('.' D*)? | '.' D+) ([eE] [+-]? D+)?
func ScanDecimal[T Literal](s T) (ScannedParts[T], ScanStatus) {
	if len(s) == 0 {
		return ScannedParts[T]{}, ScanSyntax
	}
	negative := false
	if s[0] == '+' || s[0] == '-' {
		negative = s[0] == '-'
		s = s[1:]
	}
	n := DigitSpan(s)
	integral, fraction := s[:n], s[n:n]
	s = s[n:]
	if len(s) != 0 && s[0] == '.' {
		s = s[1:]
		n = DigitSpan(s)
		fraction, s = s[:n], s[n:]
	}
	if len(integral)+len(fraction) == 0 {
		return ScannedParts[T]{}, ScanSyntax
	}
	exponent := -int64(len(fraction))
	if len(s) != 0 {
		var ok bool
		if exponent, ok = scanExponent(s, exponent); !ok {
			return ScannedParts[T]{}, ScanSyntax
		}
	}
	p := ScannedParts[T]{
		Integral: integral,
		Fraction: fraction,
		Exponent: exponent,
		Negative: negative,
	}
	if exponent < math.MinInt32 || exponent > math.MaxInt32 {
		return p, ScanRange
	}
	return p, ScanOK
}

// ParsePrefix scans the longest valid leading decimal literal prefix from s
// without allocating, suitable for streaming CSV, FIX, and log parsers.
//
// Accepted prefix grammar: [+-]? (D+ ('.' D*)? | '.' D+) ([eE] [+-]? D+)?
//
// It returns the scanned parts, the number of bytes consumed, and the status:
//   - ScanOK: consumed > 0 and effective exponent fits int32.
//   - ScanRange: consumed > 0 and effective exponent lies outside int32.
//   - ScanSyntax: no valid decimal prefix at the start of s (consumed == 0).
//
// If a trailing 'e' or 'E' is not followed by [+-]? D+, ParsePrefix stops
// before the 'e'/'E' rather than consuming it (for example, "12e+foo" consumes
// 2 bytes for "12", while "12.34e+2,next" consumes 8 bytes for "12.34e+2").
func ParsePrefix[T Literal](s T) (parts ScannedParts[T], consumed int, status ScanStatus) {
	if len(s) == 0 {
		return ScannedParts[T]{}, 0, ScanSyntax
	}
	i := 0
	negative := false
	if s[0] == '+' || s[0] == '-' {
		negative = s[0] == '-'
		i = 1
	}
	n := DigitSpan(s[i:])
	integral := s[i : i+n]
	i += n
	fraction := s[i:i]
	if i < len(s) && s[i] == '.' {
		m := DigitSpan(s[i+1:])
		if n != 0 || m != 0 {
			fraction = s[i+1 : i+1+m]
			i += 1 + m
		}
	}
	if len(integral)+len(fraction) == 0 {
		return ScannedParts[T]{}, 0, ScanSyntax
	}
	exponent := -int64(len(fraction))
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		negativeExp := false
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			negativeExp = s[j] == '-'
			j++
		}
		if expDigits := DigitSpan(s[j:]); expDigits > 0 {
			exponent = accumulateExponentDigits(s[j:j+expDigits], negativeExp, exponent)
			i = j + expDigits
		}
	}
	p := ScannedParts[T]{
		Integral: integral,
		Fraction: fraction,
		Exponent: exponent,
		Negative: negative,
	}
	if exponent < math.MinInt32 || exponent > math.MaxInt32 {
		return p, i, ScanRange
	}
	return p, i, ScanOK
}

func scanExponent[T Literal](s T, base int64) (int64, bool) {
	if s[0] != 'e' && s[0] != 'E' || len(s) == 1 {
		return 0, false
	}
	exp := s[1:]
	negativeExp := false
	if exp[0] == '+' || exp[0] == '-' {
		negativeExp = exp[0] == '-'
		exp = exp[1:]
		if len(exp) == 0 {
			return 0, false
		}
	}
	if !ValidDigits(exp) {
		return 0, false
	}
	return accumulateExponentDigits(exp, negativeExp, base), true
}

func accumulateExponentDigits[T Literal](exp T, negativeExp bool, base int64) int64 {
	exp = exp[ZeroSpan(exp):]
	var magnitude int64
	for i := range len(exp) {
		if magnitude > ScanSaturation/10 {
			magnitude = ScanSaturation
			break
		}
		magnitude = magnitude*10 + int64(exp[i]-'0')
	}
	magnitude = min(magnitude, ScanSaturation)
	if negativeExp {
		magnitude = -magnitude
	}
	return min(max(magnitude+base, -ScanSaturation), ScanSaturation)
}
