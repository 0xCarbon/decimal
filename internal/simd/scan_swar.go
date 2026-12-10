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
