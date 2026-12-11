// SPDX-License-Identifier: Apache-2.0

//go:build !goexperiment.simd || (!amd64 && !arm64)

package simd

// DigitSpan returns the length of the leading run of ASCII digits ('0'..'9')
// in b using the portable 5-op SWAR kernel.
func DigitSpan(b []byte) int { return DigitSpanSWAR(b) }

// ZeroSpan returns the length of the leading run of ASCII '0' bytes in b using
// the portable SWAR kernel.
func ZeroSpan(b []byte) int { return ZeroSpanSWAR(b) }

// JSONQuoteSpan returns the index of the first byte in b that is '"', '\\', or
// < 0x20, or len(b) if none, using the portable SWAR kernel.
func JSONQuoteSpan(b []byte) int { return JSONQuoteSpanSWAR(b) }

// TrailingZeroSpan returns the count of trailing ASCII '0' bytes at the end of
// b using the portable SWAR kernel.
func TrailingZeroSpan(b []byte) int { return TrailingZeroSpanSWAR(b) }

// Parse16Digits validates and parses 16 ASCII digits from b[:16] using the
// portable SWAR kernel.
func Parse16Digits(b []byte) (uint64, bool) { return Parse16DigitsSWAR(b) }

// Parse32Digits validates and parses 32 ASCII digits from b[:32] into two
// 16-digit values using the portable SWAR kernel.
func Parse32Digits(b []byte) (hi16, lo16 uint64, ok bool) { return Parse32DigitsSWAR(b) }

// Format16Digits writes 16 zero-padded ASCII digits for v (< 1e16) into
// dst[:16] using the portable SWAR kernel.
func Format16Digits(dst []byte, v uint64) { Format16DigitsSWAR(dst, v) }
