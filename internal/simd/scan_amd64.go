// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && amd64

package simd

import (
	"math/bits"
	"simd/archsimd"
)

// DigitSpan returns the length of the leading run of ASCII digits ('0'..'9')
// in b, dispatching at runtime to the widest supported x86-64 SIMD tier
// (AVX-512 -> AVX2 -> AVX-128 -> SWAR) with zero stack spills.
func DigitSpan(b []byte) int {
	if len(b) < 32 {
		return DigitSpanSWAR(b)
	}
	if len(b) >= 64 && HasAVX512() {
		return DigitSpanAVX512(b)
	}
	if HasAVX2() {
		return DigitSpanAVX2(b)
	}
	if HasAVX() {
		return DigitSpanAVX(b)
	}
	return DigitSpanSWAR(b)
}

// ZeroSpan returns the length of the leading run of ASCII '0' bytes in b,
// dispatching at runtime to the widest supported x86-64 SIMD tier
// (AVX-512 -> AVX2 -> AVX-128 -> SWAR) with zero stack spills.
func ZeroSpan(b []byte) int {
	if len(b) < 32 {
		return ZeroSpanSWAR(b)
	}
	if len(b) >= 64 && HasAVX512() {
		return ZeroSpanAVX512(b)
	}
	if HasAVX2() {
		return ZeroSpanAVX2(b)
	}
	if HasAVX() {
		return ZeroSpanAVX(b)
	}
	return ZeroSpanSWAR(b)
}

// DigitSpanAVX512 scans b using 512-bit AVX-512 vectors (64 bytes/vector,
// 4x unrolled at 256 bytes/iter, with an overlapping final 64B tail load).
// Caller must ensure HasAVX512() is true.
func DigitSpanAVX512(b []byte) int {
	if len(b) < 64 {
		return DigitSpanSWAR(b)
	}
	zero := archsimd.BroadcastUint8x64('0')
	nine := archsimd.BroadcastUint8x64(9)
	i := 0
	for len(b)-i >= 256 {
		c := b[i : i+256 : i+256]
		v0 := archsimd.LoadUint8x64(c).Sub(zero)
		v1 := archsimd.LoadUint8x64(c[64:]).Sub(zero)
		v2 := archsimd.LoadUint8x64(c[128:]).Sub(zero)
		v3 := archsimd.LoadUint8x64(c[192:]).Sub(zero)
		if v0.Max(v1).Max(v2.Max(v3)).Greater(nine).ToBits() != 0 {
			break
		}
		i += 256
	}
	for len(b)-i >= 64 {
		v := archsimd.LoadUint8x64(b[i:]).Sub(zero)
		if m := v.Greater(nine).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return i + bits.TrailingZeros64(m)
		}
		i += 64
	}
	if i < len(b) {
		last := len(b) - 64
		v := archsimd.LoadUint8x64(b[last:]).Sub(zero)
		if m := v.Greater(nine).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return last + bits.TrailingZeros64(m)
		}
	}
	archsimd.ClearAVXUpperBits()
	return len(b)
}

// DigitSpanAVX2 scans b using 256-bit AVX2 vectors (32 bytes/vector,
// 4x unrolled at 128 bytes/iter, with an overlapping final 32B tail load).
// Caller must ensure HasAVX2() is true.
//
// In the single-vector loop, subtracting ('0'+128) maps ASCII '0'..'9' to
// signed int8 [-128..-119] and every non-digit to [-118..127], so a single
// hardware VPCMPGTB against -119 plus VPMOVMSKB locates the first non-digit
// with zero spills and zero unsigned-compare emulation.
func DigitSpanAVX2(b []byte) int {
	if len(b) < 32 {
		return DigitSpanSWAR(b)
	}
	i := 0
	if len(b) >= 128 {
		zero := archsimd.BroadcastUint8x32('0')
		nine := archsimd.BroadcastUint8x32(9)
		for len(b)-i >= 128 {
			c := b[i : i+128 : i+128]
			v0 := archsimd.LoadUint8x32(c).Sub(zero)
			v1 := archsimd.LoadUint8x32(c[32:]).Sub(zero)
			v2 := archsimd.LoadUint8x32(c[64:]).Sub(zero)
			v3 := archsimd.LoadUint8x32(c[96:]).Sub(zero)
			if !v0.Max(v1).Max(v2.Max(v3)).SubSaturated(nine).IsZero() {
				break
			}
			i += 128
		}
	}
	bias := archsimd.BroadcastUint8x32('0' + 128)
	limit := archsimd.BroadcastInt8x32(-119)
	for len(b)-i >= 32 {
		v := archsimd.LoadUint8x32(b[i:]).Sub(bias).BitsToInt8()
		if m := v.Greater(limit).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return i + bits.TrailingZeros32(m)
		}
		i += 32
	}
	if i < len(b) {
		last := len(b) - 32
		v := archsimd.LoadUint8x32(b[last:]).Sub(bias).BitsToInt8()
		if m := v.Greater(limit).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return last + bits.TrailingZeros32(m)
		}
	}
	archsimd.ClearAVXUpperBits()
	return len(b)
}

// DigitSpanAVX scans b using strictly 128-bit AVX instructions (16 bytes/vector,
// no AVX2 instructions, with an overlapping final 16B tail load).
// Caller must ensure HasAVX() is true.
func DigitSpanAVX(b []byte) int {
	if len(b) < 16 {
		return DigitSpanSWAR(b)
	}
	biasArr := [16]uint8{
		'0' + 128, '0' + 128, '0' + 128, '0' + 128,
		'0' + 128, '0' + 128, '0' + 128, '0' + 128,
		'0' + 128, '0' + 128, '0' + 128, '0' + 128,
		'0' + 128, '0' + 128, '0' + 128, '0' + 128,
	}
	limitArr := [16]int8{
		-119, -119, -119, -119, -119, -119, -119, -119,
		-119, -119, -119, -119, -119, -119, -119, -119,
	}
	bias := archsimd.LoadUint8x16Array(&biasArr)
	limit := archsimd.LoadInt8x16Array(&limitArr)
	i := 0
	for len(b)-i >= 16 {
		v := archsimd.LoadUint8x16(b[i:]).Sub(bias).BitsToInt8()
		if m := v.Greater(limit).ToBits(); m != 0 {
			return i + bits.TrailingZeros16(m)
		}
		i += 16
	}
	if i < len(b) {
		last := len(b) - 16
		v := archsimd.LoadUint8x16(b[last:]).Sub(bias).BitsToInt8()
		if m := v.Greater(limit).ToBits(); m != 0 {
			return last + bits.TrailingZeros16(m)
		}
	}
	return len(b)
}

// ZeroSpanAVX512 scans b for leading '0' bytes using 512-bit AVX-512 vectors.
// Caller must ensure HasAVX512() is true.
func ZeroSpanAVX512(b []byte) int {
	if len(b) < 64 {
		return ZeroSpanSWAR(b)
	}
	zero := archsimd.BroadcastUint8x64('0')
	i := 0
	if len(b) >= 256 {
		var zeroBits archsimd.Uint8x64
		for len(b)-i >= 256 {
			c := b[i : i+256 : i+256]
			d0 := archsimd.LoadUint8x64(c).Xor(zero)
			d1 := archsimd.LoadUint8x64(c[64:]).Xor(zero)
			d2 := archsimd.LoadUint8x64(c[128:]).Xor(zero)
			d3 := archsimd.LoadUint8x64(c[192:]).Xor(zero)
			if d0.Or(d1).Or(d2.Or(d3)).NotEqual(zeroBits).ToBits() != 0 {
				break
			}
			i += 256
		}
	}
	for len(b)-i >= 64 {
		if m := archsimd.LoadUint8x64(b[i:]).NotEqual(zero).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return i + bits.TrailingZeros64(m)
		}
		i += 64
	}
	if i < len(b) {
		last := len(b) - 64
		if m := archsimd.LoadUint8x64(b[last:]).NotEqual(zero).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return last + bits.TrailingZeros64(m)
		}
	}
	archsimd.ClearAVXUpperBits()
	return len(b)
}

// ZeroSpanAVX2 scans b for leading '0' bytes using 256-bit AVX2 vectors.
// Caller must ensure HasAVX2() is true.
func ZeroSpanAVX2(b []byte) int {
	if len(b) < 32 {
		return ZeroSpanSWAR(b)
	}
	zero := archsimd.BroadcastUint8x32('0')
	i := 0
	for len(b)-i >= 128 {
		c := b[i : i+128 : i+128]
		d0 := archsimd.LoadUint8x32(c).Xor(zero)
		d1 := archsimd.LoadUint8x32(c[32:]).Xor(zero)
		d2 := archsimd.LoadUint8x32(c[64:]).Xor(zero)
		d3 := archsimd.LoadUint8x32(c[96:]).Xor(zero)
		if !d0.Or(d1).Or(d2.Or(d3)).IsZero() {
			break
		}
		i += 128
	}
	for len(b)-i >= 32 {
		if m := ^archsimd.LoadUint8x32(b[i:]).Equal(zero).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return i + bits.TrailingZeros32(m)
		}
		i += 32
	}
	if i < len(b) {
		last := len(b) - 32
		if m := ^archsimd.LoadUint8x32(b[last:]).Equal(zero).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return last + bits.TrailingZeros32(m)
		}
	}
	archsimd.ClearAVXUpperBits()
	return len(b)
}

// ZeroSpanAVX scans b for leading '0' bytes using strictly 128-bit AVX
// instructions (no AVX2 instructions). Caller must ensure HasAVX() is true.
func ZeroSpanAVX(b []byte) int {
	if len(b) < 16 {
		return ZeroSpanSWAR(b)
	}
	zeroArr := [16]uint8{
		'0', '0', '0', '0', '0', '0', '0', '0',
		'0', '0', '0', '0', '0', '0', '0', '0',
	}
	zero := archsimd.LoadUint8x16Array(&zeroArr)
	i := 0
	for len(b)-i >= 16 {
		if m := ^archsimd.LoadUint8x16(b[i:]).Equal(zero).ToBits(); m != 0 {
			return i + bits.TrailingZeros16(m)
		}
		i += 16
	}
	if i < len(b) {
		last := len(b) - 16
		if m := ^archsimd.LoadUint8x16(b[last:]).Equal(zero).ToBits(); m != 0 {
			return last + bits.TrailingZeros16(m)
		}
	}
	return len(b)
}
