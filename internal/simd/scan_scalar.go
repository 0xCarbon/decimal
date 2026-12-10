// SPDX-License-Identifier: Apache-2.0

//go:build !goexperiment.simd || (!amd64 && !arm64)

package simd

// DigitSpan returns the length of the leading run of ASCII digits ('0'..'9')
// in b using the portable 5-op SWAR kernel.
func DigitSpan(b []byte) int { return DigitSpanSWAR(b) }

// ZeroSpan returns the length of the leading run of ASCII '0' bytes in b using
// the portable SWAR kernel.
func ZeroSpan(b []byte) int { return ZeroSpanSWAR(b) }
