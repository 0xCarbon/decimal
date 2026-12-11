// SPDX-License-Identifier: Apache-2.0

package simd

import (
	"math/bits"

	"github.com/0xCarbon/decimal/internal/unsafeutil"
)

// DigitSpanSWAR returns the length of the leading run of ASCII digits ('0'..'9')
// in b using a 5-op SWAR loop over 8-byte little-endian words.
//
// For each byte c with its high bit cleared, (c|0x80)-0x30 keeps the high bit
// iff c >= '0', and c+0x46 sets the high bit iff c > '9'; neither step carries
// across byte lanes. Bytes with the high bit set are never ASCII digits.
func DigitSpanSWAR(b []byte) int {
	const high = 0x8080808080808080
	i := 0
	for ; len(b)-i >= 8; i += 8 {
		x := load64Bytes(b[i : i+8])
		low := x &^ high
		atLeastZero := (low | high) - 0x3030303030303030
		aboveNine := low + 0x4646464646464646
		if other := (^atLeastZero | aboveNine | x) & high; other != 0 {
			return i + bits.TrailingZeros64(other)>>3
		}
	}
	for ; i < len(b); i++ {
		if b[i]-'0' > 9 {
			return i
		}
	}
	return i
}

// ZeroSpanSWAR returns the length of the leading run of ASCII '0' bytes in b,
// scanning 8 bytes per iteration.
func ZeroSpanSWAR(b []byte) int {
	const zeros = 0x3030303030303030
	i := 0
	for ; len(b)-i >= 8; i += 8 {
		if other := load64Bytes(b[i:i+8]) ^ zeros; other != 0 {
			return i + bits.TrailingZeros64(other)>>3
		}
	}
	for ; i < len(b); i++ {
		if b[i] != '0' {
			return i
		}
	}
	return i
}

// JSONQuoteSpanSWAR returns the index of the first byte in b that is '"', '\\',
// or an ASCII control byte (< 0x20), or len(b) if none is present.
//
// Each 8-byte little-endian word is tested with Mycroft zero-byte detection for
// '"' and '\\' combined with unsigned < 0x20 detection ((x - 0x20..20) &^ x & high).
// High-bit UTF-8 bytes (0x80..0xFF) have their MSB set and never trigger a stop.
func JSONQuoteSpanSWAR(b []byte) int {
	const (
		high  = 0x8080808080808080
		ones  = 0x0101010101010101
		quote = 0x2222222222222222 // '"'
		slash = 0x5c5c5c5c5c5c5c5c // '\\'
		space = 0x2020202020202020 // 0x20
	)
	i := 0
	for ; len(b)-i >= 8; i += 8 {
		x := load64Bytes(b[i : i+8])
		zq := x ^ quote
		zs := x ^ slash
		mQuote := (zq - ones) &^ zq
		mSlash := (zs - ones) &^ zs
		mCtrl := (x - space) &^ x
		if m := (mQuote | mSlash | mCtrl) & high; m != 0 {
			return i + bits.TrailingZeros64(m)>>3
		}
	}
	for ; i < len(b); i++ {
		c := b[i]
		if c < 0x20 || c == '"' || c == '\\' {
			return i
		}
	}
	return i
}

// TrailingZeroSpanSWAR returns the count of trailing ASCII '0' bytes at the
// end of b (0..len(b)), scanning 8 bytes per iteration from the end.
func TrailingZeroSpanSWAR(b []byte) int {
	const zeros = 0x3030303030303030
	n := len(b)
	end := n
	for end >= 8 {
		if other := load64Bytes(b[end-8:end]) ^ zeros; other != 0 {
			return (n - end) + bits.LeadingZeros64(other)>>3
		}
		end -= 8
	}
	for end > 0 {
		if b[end-1] != '0' {
			return n - end
		}
		end--
	}
	return n
}

// Parse16DigitsSWAR validates that b[:16] consists solely of ASCII digits
// ('0'..'9') and returns their decimal value in [0, 10^16-1].
// Returns (0, false) if len(b) < 16 or any byte in b[:16] is not a digit.
func Parse16DigitsSWAR(b []byte) (uint64, bool) {
	if len(b) < 16 {
		return 0, false
	}
	return parse16DigitsWords(load64Bytes(b[0:8]), load64Bytes(b[8:16]))
}

// Parse32DigitsSWAR validates that b[:32] consists solely of ASCII digits
// ('0'..'9') and returns the high and low 16-digit decimal values in [0, 10^16-1].
// Returns (0, 0, false) if len(b) < 32 or any byte in b[:32] is not a digit.
func Parse32DigitsSWAR(b []byte) (hi16, lo16 uint64, ok bool) {
	if len(b) < 32 {
		return 0, 0, false
	}
	hi, okHi := parse16DigitsWords(load64Bytes(b[0:8]), load64Bytes(b[8:16]))
	lo, okLo := parse16DigitsWords(load64Bytes(b[16:24]), load64Bytes(b[24:32]))
	if !okHi || !okLo {
		return 0, 0, false
	}
	return hi, lo, true
}

// parse16DigitsWords validates and converts two little-endian 8-byte ASCII words
// representing a 16-digit decimal integer.
func parse16DigitsWords(x0, x1 uint64) (uint64, bool) {
	const (
		maskF0 = 0xF0F0F0F0F0F0F0F0
		ascii0 = 0x3030303030303030
		six    = 0x0606060606060606
	)
	bad := ((x0 & maskF0) ^ ascii0) | (((x0 + six) & maskF0) ^ ascii0) |
		((x1 & maskF0) ^ ascii0) | (((x1 + six) & maskF0) ^ ascii0)
	if bad != 0 {
		return 0, false
	}
	d0 := x0 - ascii0
	d0 = ((d0 & 0x0F000F000F000F00) >> 8) + ((d0 & 0x000F000F000F000F) * 10)
	d0 = ((d0 & 0x00FF000000FF0000) >> 16) + ((d0 & 0x000000FF000000FF) * 100)
	hi := (d0 >> 32) + (uint64(uint32(d0)) * 10000)

	d1 := x1 - ascii0
	d1 = ((d1 & 0x0F000F000F000F00) >> 8) + ((d1 & 0x000F000F000F000F) * 10)
	d1 = ((d1 & 0x00FF000000FF0000) >> 16) + ((d1 & 0x000000FF000000FF) * 100)
	lo := (d1 >> 32) + (uint64(uint32(d1)) * 10000)

	return hi*100_000_000 + lo, true
}

const digits100 = "00010203040506070809" +
	"10111213141516171819" +
	"20212223242526272829" +
	"30313233343536373839" +
	"40414243444546474849" +
	"50515253545556575859" +
	"60616263646566676869" +
	"70717273747576777879" +
	"80818283848586878889" +
	"90919293949596979899"

// Format16DigitsSWAR writes exactly 16 zero-padded ASCII digit bytes for v
// (v < 1e16) into dst[:16]. Does nothing if len(dst) < 16.
func Format16DigitsSWAR(dst []byte, v uint64) {
	if len(dst) < 16 {
		return
	}
	_ = dst[15]
	hi := v / 100_000_000
	lo := v - hi*100_000_000

	h0 := uint32(hi) / 10000
	h1 := uint32(hi) - h0*10000
	l0 := uint32(lo) / 10000
	l1 := uint32(lo) - l0*10000

	p0 := h0 / 100
	p1 := h0 - p0*100
	p2 := h1 / 100
	p3 := h1 - p2*100
	p4 := l0 / 100
	p5 := l0 - p4*100
	p6 := l1 / 100
	p7 := l1 - p6*100

	dst[0], dst[1] = digits100[p0*2], digits100[p0*2+1]
	dst[2], dst[3] = digits100[p1*2], digits100[p1*2+1]
	dst[4], dst[5] = digits100[p2*2], digits100[p2*2+1]
	dst[6], dst[7] = digits100[p3*2], digits100[p3*2+1]
	dst[8], dst[9] = digits100[p4*2], digits100[p4*2+1]
	dst[10], dst[11] = digits100[p5*2], digits100[p5*2+1]
	dst[12], dst[13] = digits100[p6*2], digits100[p6*2+1]
	dst[14], dst[15] = digits100[p7*2], digits100[p7*2+1]
}

// DigitSpanString returns the length of the leading run of ASCII digits in s.
// Under default (!purego) builds, strings of at least 16 bytes share the SIMD
// path via a zero-copy read-only view; under purego builds, strings stay on
// the zero-allocation SWAR loop.
func DigitSpanString(s string) int {
	if unsafeutil.PureGo || len(s) < 16 {
		return digitSpanStringSWAR(s)
	}
	return DigitSpan(unsafeutil.StringBytes(s))
}

// ZeroSpanString returns the length of the leading run of ASCII '0' bytes in s.
// Under default (!purego) builds, strings of at least 16 bytes share the SIMD
// path via a zero-copy read-only view; under purego builds, strings stay on
// the zero-allocation SWAR loop.
func ZeroSpanString(s string) int {
	if unsafeutil.PureGo || len(s) < 16 {
		return zeroSpanStringSWAR(s)
	}
	return ZeroSpan(unsafeutil.StringBytes(s))
}

// JSONQuoteSpanString returns the index of the first byte in s that is '"',
// '\\', or an ASCII control byte (< 0x20), or len(s) if none is present.
func JSONQuoteSpanString(s string) int {
	if unsafeutil.PureGo || len(s) < 16 {
		return jsonQuoteSpanStringSWAR(s)
	}
	return JSONQuoteSpan(unsafeutil.StringBytes(s))
}

// Parse16DigitsString validates that s[:16] consists solely of ASCII digits
// ('0'..'9') and returns their decimal value in [0, 10^16-1].
func Parse16DigitsString(s string) (uint64, bool) {
	if unsafeutil.PureGo {
		return parse16DigitsStringPure(s)
	}
	return Parse16Digits(unsafeutil.StringBytes(s))
}

// Parse32DigitsString validates that s[:32] consists solely of ASCII digits
// ('0'..'9') and returns the high and low 16-digit decimal values in [0, 10^16-1].
func Parse32DigitsString(s string) (hi16, lo16 uint64, ok bool) {
	if unsafeutil.PureGo {
		return parse32DigitsStringPure(s)
	}
	return Parse32Digits(unsafeutil.StringBytes(s))
}

func parse16DigitsStringPure(s string) (uint64, bool) {
	if len(s) < 16 {
		return 0, false
	}
	return parse16DigitsWords(load64String(s[0:8]), load64String(s[8:16]))
}

func parse32DigitsStringPure(s string) (hi16, lo16 uint64, ok bool) {
	if len(s) < 32 {
		return 0, 0, false
	}
	hi, okHi := parse16DigitsWords(load64String(s[0:8]), load64String(s[8:16]))
	lo, okLo := parse16DigitsWords(load64String(s[16:24]), load64String(s[24:32]))
	if !okHi || !okLo {
		return 0, 0, false
	}
	return hi, lo, true
}

func jsonQuoteSpanStringSWAR(s string) int {
	const (
		high  = 0x8080808080808080
		ones  = 0x0101010101010101
		quote = 0x2222222222222222 // '"'
		slash = 0x5c5c5c5c5c5c5c5c // '\\'
		space = 0x2020202020202020 // 0x20
	)
	i := 0
	for ; len(s)-i >= 8; i += 8 {
		x := load64String(s[i : i+8])
		zq := x ^ quote
		zs := x ^ slash
		mQuote := (zq - ones) &^ zq
		mSlash := (zs - ones) &^ zs
		mCtrl := (x - space) &^ x
		if m := (mQuote | mSlash | mCtrl) & high; m != 0 {
			return i + bits.TrailingZeros64(m)>>3
		}
	}
	for ; i < len(s); i++ {
		c := s[i]
		if c < 0x20 || c == '"' || c == '\\' {
			return i
		}
	}
	return i
}

func digitSpanStringSWAR(s string) int {
	const high = 0x8080808080808080
	i := 0
	for ; len(s)-i >= 8; i += 8 {
		x := load64String(s[i : i+8])
		low := x &^ high
		atLeastZero := (low | high) - 0x3030303030303030
		aboveNine := low + 0x4646464646464646
		if other := (^atLeastZero | aboveNine | x) & high; other != 0 {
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

func zeroSpanStringSWAR(s string) int {
	const zeros = 0x3030303030303030
	i := 0
	for ; len(s)-i >= 8; i += 8 {
		if other := load64String(s[i:i+8]) ^ zeros; other != 0 {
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

// load64Bytes reads eight bytes little-endian; the compiler fuses it into one load.
func load64Bytes(t []byte) uint64 {
	_ = t[7]
	return uint64(t[0]) | uint64(t[1])<<8 | uint64(t[2])<<16 | uint64(t[3])<<24 |
		uint64(t[4])<<32 | uint64(t[5])<<40 | uint64(t[6])<<48 | uint64(t[7])<<56
}

// load64String reads eight bytes little-endian from a string.
func load64String(t string) uint64 {
	_ = t[7]
	return uint64(t[0]) | uint64(t[1])<<8 | uint64(t[2])<<16 | uint64(t[3])<<24 |
		uint64(t[4])<<32 | uint64(t[5])<<40 | uint64(t[6])<<48 | uint64(t[7])<<56
}
