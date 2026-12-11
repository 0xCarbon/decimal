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
	if len(b) >= 32 {
		if len(b) >= 64 && HasAVX512() {
			return DigitSpanAVX512(b)
		}
		if HasAVX2() {
			return DigitSpanAVX2(b)
		}
		if HasAVX() {
			return DigitSpanAVX(b)
		}
	}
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

// ZeroSpan returns the length of the leading run of ASCII '0' bytes in b,
// dispatching at runtime to the widest supported x86-64 SIMD tier
// (AVX-512 -> AVX2 -> AVX-128 -> SWAR) with zero stack spills.
func ZeroSpan(b []byte) int {
	if len(b) >= 48 {
		if len(b) >= 64 && HasAVX512() {
			return ZeroSpanAVX512(b)
		}
		if HasAVX2() {
			return ZeroSpanAVX2(b)
		}
		if HasAVX() {
			return ZeroSpanAVX(b)
		}
	}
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

// JSONQuoteSpan returns the index of the first byte in b that is '"', '\\', or
// < 0x20, or len(b) if none, dispatching at runtime to the widest supported
// x86-64 SIMD tier (AVX-512 -> AVX2 -> AVX-128 -> SWAR).
func JSONQuoteSpan(b []byte) int {
	if len(b) >= 32 {
		if len(b) >= 64 && HasAVX512() {
			return JSONQuoteSpanAVX512(b)
		}
		if HasAVX2() {
			return JSONQuoteSpanAVX2(b)
		}
		if HasAVX() {
			return JSONQuoteSpanAVX(b)
		}
	}
	const (
		high  = 0x8080808080808080
		ones  = 0x0101010101010101
		quote = 0x2222222222222222
		slash = 0x5c5c5c5c5c5c5c5c
		space = 0x2020202020202020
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

// TrailingZeroSpan returns the count of trailing ASCII '0' bytes at the end of
// b, dispatching at runtime to the widest supported x86-64 SIMD tier
// (AVX-512 -> AVX2 -> AVX-128 -> SWAR).
func TrailingZeroSpan(b []byte) int {
	if len(b) >= 96 {
		if HasAVX512() {
			return TrailingZeroSpanAVX512(b)
		}
		if HasAVX2() {
			return TrailingZeroSpanAVX2(b)
		}
		if HasAVX() {
			return TrailingZeroSpanAVX(b)
		}
	}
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

// Parse16Digits validates and parses 16 ASCII digits from b[:16], dispatching
// at runtime to AVX2 / AVX-128 / SWAR.
func Parse16Digits(b []byte) (uint64, bool) {
	if len(b) < 16 {
		return 0, false
	}
	if HasAVX2() {
		d := archsimd.LoadUint8x16(b).Sub(archsimd.BroadcastUint8x16('0'))
		if !d.SubSaturated(archsimd.BroadcastUint8x16(9)).IsZero() {
			return 0, false
		}
		w1 := d.DotProductPairsSaturated(archsimd.BroadcastUint16x8(0x010A).ReshapeToUint8s().BitsToInt8())
		w2 := w1.DotProductPairs(archsimd.BroadcastUint32x4(0x00010064).ReshapeToUint16s().BitsToInt16())
		w3 := w2.SaturateToInt16Concat(w2)
		w4 := w3.DotProductPairs(archsimd.BroadcastUint32x4(0x00012710).ReshapeToUint16s().BitsToInt16())
		pair := w4.ToBits().ReshapeToUint64s().GetElem(0)
		return uint64(uint32(pair))*100_000_000 + (pair >> 32), true
	}
	if HasAVX() {
		return Parse16DigitsAVX(b)
	}
	return Parse16DigitsSWAR(b)
}

// Parse32Digits validates and parses 32 ASCII digits from b[:32] into two
// 16-digit values, dispatching at runtime to AVX2 / AVX-128 / SWAR.
func Parse32Digits(b []byte) (hi16, lo16 uint64, ok bool) {
	if len(b) < 32 {
		return 0, 0, false
	}
	if HasAVX2() {
		d := archsimd.LoadUint8x32(b).Sub(archsimd.BroadcastUint8x32('0'))
		if !d.SubSaturated(archsimd.BroadcastUint8x32(9)).IsZero() {
			archsimd.ClearAVXUpperBits()
			return 0, 0, false
		}
		w1 := d.DotProductPairsSaturated(archsimd.BroadcastUint16x16(0x010A).ReshapeToUint8s().BitsToInt8())
		w2 := w1.DotProductPairs(archsimd.BroadcastUint32x8(0x00010064).ReshapeToUint16s().BitsToInt16())
		w3 := w2.SaturateToInt16ConcatGrouped(w2)
		w4 := w3.DotProductPairs(archsimd.BroadcastUint32x8(0x00012710).ReshapeToUint16s().BitsToInt16())
		pHi := w4.GetLo().ToBits().ReshapeToUint64s().GetElem(0)
		pLo := w4.GetHi().ToBits().ReshapeToUint64s().GetElem(0)
		archsimd.ClearAVXUpperBits()
		return uint64(uint32(pHi))*100_000_000 + (pHi >> 32),
			uint64(uint32(pLo))*100_000_000 + (pLo >> 32),
			true
	}
	if HasAVX() {
		hi, okHi := Parse16DigitsAVX(b[:16])
		lo, okLo := Parse16DigitsAVX(b[16:32])
		if !okHi || !okLo {
			return 0, 0, false
		}
		return hi, lo, true
	}
	return Parse32DigitsSWAR(b)
}

// Format16Digits writes 16 zero-padded ASCII digits for v (< 1e16) into
// dst[:16], dispatching at runtime to AVX2 or SWAR.
func Format16Digits(dst []byte, v uint64) {
	if len(dst) < 16 {
		return
	}
	if HasAVX2() {
		hi := v / 100_000_000
		lo := v - hi*100_000_000

		var z archsimd.Uint64x2
		v64 := z.SetElem(0, hi).SetElem(1, lo)
		qHi := v64.ReshapeToUint32s().MulWidenEven(archsimd.BroadcastUint32x4(1759218605)).ShiftAllRight(44)
		qLo := v64.Sub(qHi.ReshapeToUint32s().MulWidenEven(archsimd.BroadcastUint32x4(10000)))
		v4 := qHi.Or(qLo.ShiftAllLeft(16)).ReshapeToUint32s().PermuteScalars(0, 2, 0, 2).ReshapeToUint16s()

		hi2 := v4.MulHigh(archsimd.BroadcastUint16x8(20972)).ShiftAllRight(5)
		lo2 := v4.Sub(hi2.Mul(archsimd.BroadcastUint16x8(100)))
		p := hi2.InterleaveLo(lo2)

		tens := p.MulHigh(archsimd.BroadcastUint16x8(6554))
		ones := p.Sub(tens.Mul(archsimd.BroadcastUint16x8(10)))

		ascii := tens.Or(ones.ShiftAllLeft(8)).ReshapeToUint8s().Add(archsimd.BroadcastUint8x16('0'))
		ascii.Store(dst)
		return
	}
	Format16DigitsSWAR(dst, v)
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

// JSONQuoteSpanAVX512 scans b for '"', '\\', or < 0x20 using 512-bit AVX-512
// vectors (4x unrolled at 256 bytes/iter, with an overlapping final 64B tail).
// Caller must ensure HasAVX512() is true.
func JSONQuoteSpanAVX512(b []byte) int {
	if len(b) < 64 {
		return JSONQuoteSpanSWAR(b)
	}
	quote := archsimd.BroadcastUint8x64('"')
	slash := archsimd.BroadcastUint8x64('\\')
	space := archsimd.BroadcastUint8x64(0x20)
	i := 0
	for len(b)-i >= 256 {
		c := b[i : i+256 : i+256]
		v0 := archsimd.LoadUint8x64(c)
		v1 := archsimd.LoadUint8x64(c[64:])
		v2 := archsimd.LoadUint8x64(c[128:])
		v3 := archsimd.LoadUint8x64(c[192:])
		m0 := v0.Equal(quote).Or(v0.Equal(slash)).Or(v0.Less(space))
		m1 := v1.Equal(quote).Or(v1.Equal(slash)).Or(v1.Less(space))
		m2 := v2.Equal(quote).Or(v2.Equal(slash)).Or(v2.Less(space))
		m3 := v3.Equal(quote).Or(v3.Equal(slash)).Or(v3.Less(space))
		if m0.Or(m1).Or(m2.Or(m3)).ToBits() != 0 {
			break
		}
		i += 256
	}
	for len(b)-i >= 64 {
		v := archsimd.LoadUint8x64(b[i:])
		if m := v.Equal(quote).Or(v.Equal(slash)).Or(v.Less(space)).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return i + bits.TrailingZeros64(m)
		}
		i += 64
	}
	if i < len(b) {
		last := len(b) - 64
		v := archsimd.LoadUint8x64(b[last:])
		if m := v.Equal(quote).Or(v.Equal(slash)).Or(v.Less(space)).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return last + bits.TrailingZeros64(m)
		}
	}
	archsimd.ClearAVXUpperBits()
	return len(b)
}

// JSONQuoteSpanAVX2 scans b for '"', '\\', or < 0x20 using 256-bit AVX2
// vectors (4x unrolled at 128 bytes/iter, with an overlapping final 32B tail).
// Caller must ensure HasAVX2() is true.
//
// Unsigned c < 0x20 is tested via v.Min(0x1f).Equal(v) (VPMINUB + VPCMPEQB),
// avoiding emulated unsigned comparisons and keeping register pressure low.
func JSONQuoteSpanAVX2(b []byte) int {
	if len(b) < 32 {
		return JSONQuoteSpanSWAR(b)
	}
	quote := archsimd.BroadcastUint8x32('"')
	slash := archsimd.BroadcastUint8x32('\\')
	ctrlMax := archsimd.BroadcastUint8x32(0x1f)
	i := 0
	for len(b)-i >= 128 {
		c := b[i : i+128 : i+128]
		v0 := archsimd.LoadUint8x32(c)
		v1 := archsimd.LoadUint8x32(c[32:])
		v2 := archsimd.LoadUint8x32(c[64:])
		v3 := archsimd.LoadUint8x32(c[96:])
		m0 := v0.Equal(quote).Or(v0.Equal(slash)).Or(v0.Min(ctrlMax).Equal(v0))
		m1 := v1.Equal(quote).Or(v1.Equal(slash)).Or(v1.Min(ctrlMax).Equal(v1))
		m2 := v2.Equal(quote).Or(v2.Equal(slash)).Or(v2.Min(ctrlMax).Equal(v2))
		m3 := v3.Equal(quote).Or(v3.Equal(slash)).Or(v3.Min(ctrlMax).Equal(v3))
		if m0.Or(m1).Or(m2.Or(m3)).ToBits() != 0 {
			break
		}
		i += 128
	}
	for len(b)-i >= 32 {
		v := archsimd.LoadUint8x32(b[i:])
		if m := v.Equal(quote).Or(v.Equal(slash)).Or(v.Min(ctrlMax).Equal(v)).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return i + bits.TrailingZeros32(m)
		}
		i += 32
	}
	if i < len(b) {
		last := len(b) - 32
		v := archsimd.LoadUint8x32(b[last:])
		if m := v.Equal(quote).Or(v.Equal(slash)).Or(v.Min(ctrlMax).Equal(v)).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return last + bits.TrailingZeros32(m)
		}
	}
	archsimd.ClearAVXUpperBits()
	return len(b)
}

// JSONQuoteSpanAVX scans b for '"', '\\', or < 0x20 using strictly 128-bit AVX
// instructions (no AVX2 instructions). Caller must ensure HasAVX() is true.
func JSONQuoteSpanAVX(b []byte) int {
	if len(b) < 16 {
		return JSONQuoteSpanSWAR(b)
	}
	var z archsimd.Uint32x4
	quote := z.SetElem(0, 0x22222222).PermuteScalars(0, 0, 0, 0).ReshapeToUint8s()
	slash := z.SetElem(0, 0x5c5c5c5c).PermuteScalars(0, 0, 0, 0).ReshapeToUint8s()
	ctrlMax := z.SetElem(0, 0x1f1f1f1f).PermuteScalars(0, 0, 0, 0).ReshapeToUint8s()
	i := 0
	for len(b)-i >= 16 {
		v := archsimd.LoadUint8x16(b[i:])
		if m := v.Equal(quote).Or(v.Equal(slash)).Or(v.Min(ctrlMax).Equal(v)).ToBits(); m != 0 {
			return i + bits.TrailingZeros16(m)
		}
		i += 16
	}
	if i < len(b) {
		last := len(b) - 16
		v := archsimd.LoadUint8x16(b[last:])
		if m := v.Equal(quote).Or(v.Equal(slash)).Or(v.Min(ctrlMax).Equal(v)).ToBits(); m != 0 {
			return last + bits.TrailingZeros16(m)
		}
	}
	return len(b)
}

// TrailingZeroSpanAVX512 counts trailing '0' bytes at the end of b using
// 512-bit AVX-512 vectors. Caller must ensure HasAVX512() is true.
func TrailingZeroSpanAVX512(b []byte) int {
	if len(b) < 64 {
		return TrailingZeroSpanSWAR(b)
	}
	zero := archsimd.BroadcastUint8x64('0')
	n := len(b)
	end := n
	if end >= 256 {
		var zeroBits archsimd.Uint8x64
		for end >= 256 {
			c := b[end-256 : end : end]
			d0 := archsimd.LoadUint8x64(c).Xor(zero)
			d1 := archsimd.LoadUint8x64(c[64:]).Xor(zero)
			d2 := archsimd.LoadUint8x64(c[128:]).Xor(zero)
			d3 := archsimd.LoadUint8x64(c[192:]).Xor(zero)
			if d0.Or(d1).Or(d2.Or(d3)).NotEqual(zeroBits).ToBits() != 0 {
				break
			}
			end -= 256
		}
	}
	for end >= 64 {
		if m := archsimd.LoadUint8x64(b[end-64:]).NotEqual(zero).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return (n - end) + bits.LeadingZeros64(m)
		}
		end -= 64
	}
	if end > 0 {
		if m := archsimd.LoadUint8x64(b).NotEqual(zero).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return (n - 64) + bits.LeadingZeros64(m)
		}
	}
	archsimd.ClearAVXUpperBits()
	return n
}

// TrailingZeroSpanAVX2 counts trailing '0' bytes at the end of b using
// 256-bit AVX2 vectors. Caller must ensure HasAVX2() is true.
func TrailingZeroSpanAVX2(b []byte) int {
	if len(b) < 32 {
		return TrailingZeroSpanSWAR(b)
	}
	zero := archsimd.BroadcastUint8x32('0')
	n := len(b)
	end := n
	for end >= 128 {
		c := b[end-128 : end : end]
		d0 := archsimd.LoadUint8x32(c).Xor(zero)
		d1 := archsimd.LoadUint8x32(c[32:]).Xor(zero)
		d2 := archsimd.LoadUint8x32(c[64:]).Xor(zero)
		d3 := archsimd.LoadUint8x32(c[96:]).Xor(zero)
		if !d0.Or(d1).Or(d2.Or(d3)).IsZero() {
			break
		}
		end -= 128
	}
	for end >= 32 {
		if m := ^archsimd.LoadUint8x32(b[end-32:]).Equal(zero).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return (n - end) + bits.LeadingZeros32(m)
		}
		end -= 32
	}
	if end > 0 {
		if m := ^archsimd.LoadUint8x32(b).Equal(zero).ToBits(); m != 0 {
			archsimd.ClearAVXUpperBits()
			return (n - 32) + bits.LeadingZeros32(m)
		}
	}
	archsimd.ClearAVXUpperBits()
	return n
}

// TrailingZeroSpanAVX counts trailing '0' bytes at the end of b using strictly
// 128-bit AVX instructions (no AVX2 instructions). Caller must ensure HasAVX().
func TrailingZeroSpanAVX(b []byte) int {
	if len(b) < 16 {
		return TrailingZeroSpanSWAR(b)
	}
	var z archsimd.Uint32x4
	zero := z.SetElem(0, 0x30303030).PermuteScalars(0, 0, 0, 0).ReshapeToUint8s()
	n := len(b)
	end := n
	for end >= 16 {
		if m := ^archsimd.LoadUint8x16(b[end-16:]).Equal(zero).ToBits(); m != 0 {
			return (n - end) + bits.LeadingZeros16(m)
		}
		end -= 16
	}
	if end > 0 {
		if m := ^archsimd.LoadUint8x16(b).Equal(zero).ToBits(); m != 0 {
			return (n - 16) + bits.LeadingZeros16(m)
		}
	}
	return n
}

// Parse16DigitsAVX validates and parses 16 ASCII digits from b[:16] using
// strictly 128-bit AVX instructions (VPMADDUBSW + VPMADDWD + VPACKSSDW +
// VPMADDWD) with zero upper-YMM state and zero stack-to-load stalls.
// Caller must ensure HasAVX() is true.
func Parse16DigitsAVX(b []byte) (uint64, bool) {
	if len(b) < 16 {
		return 0, false
	}
	var z archsimd.Uint32x4
	zero := z.SetElem(0, 0x30303030).PermuteScalars(0, 0, 0, 0).ReshapeToUint8s()
	nine := z.SetElem(0, 0x09090909).PermuteScalars(0, 0, 0, 0).ReshapeToUint8s()
	d := archsimd.LoadUint8x16(b).Sub(zero)
	if !d.SubSaturated(nine).IsZero() {
		return 0, false
	}
	mul10 := z.SetElem(0, 0x010A010A).PermuteScalars(0, 0, 0, 0).ReshapeToUint8s().BitsToInt8()
	mul100 := z.SetElem(0, 0x00010064).PermuteScalars(0, 0, 0, 0).ReshapeToUint16s().BitsToInt16()
	mul10000 := z.SetElem(0, 0x00012710).PermuteScalars(0, 0, 0, 0).ReshapeToUint16s().BitsToInt16()

	w1 := d.DotProductPairsSaturated(mul10)
	w2 := w1.DotProductPairs(mul100)
	w3 := w2.SaturateToInt16Concat(w2)
	w4 := w3.DotProductPairs(mul10000)
	pair := w4.ToBits().ReshapeToUint64s().GetElem(0)
	return uint64(uint32(pair))*100_000_000 + (pair >> 32), true
}

// Parse16DigitsAVX2 validates and parses 16 ASCII digits from b[:16] using
// 128-bit VPMADDUBSW + VPMADDWD + VPACKSSDW + VPMADDWD with AVX2 register
// broadcasts (zero stack stores, zero upper-YMM state).
// Caller must ensure HasAVX2() is true.
func Parse16DigitsAVX2(b []byte) (uint64, bool) {
	if len(b) < 16 {
		return 0, false
	}
	d := archsimd.LoadUint8x16(b).Sub(archsimd.BroadcastUint8x16('0'))
	if !d.SubSaturated(archsimd.BroadcastUint8x16(9)).IsZero() {
		return 0, false
	}
	w1 := d.DotProductPairsSaturated(archsimd.BroadcastUint16x8(0x010A).ReshapeToUint8s().BitsToInt8())
	w2 := w1.DotProductPairs(archsimd.BroadcastUint32x4(0x00010064).ReshapeToUint16s().BitsToInt16())
	w3 := w2.SaturateToInt16Concat(w2)
	w4 := w3.DotProductPairs(archsimd.BroadcastUint32x4(0x00012710).ReshapeToUint16s().BitsToInt16())
	pair := w4.ToBits().ReshapeToUint64s().GetElem(0)
	return uint64(uint32(pair))*100_000_000 + (pair >> 32), true
}

// Parse32DigitsAVX2 validates and parses 32 ASCII digits from b[:32] into two
// 16-digit uint64 values using a single 256-bit AVX2 VPMADDUBSW + VPMADDWD +
// VPACKSSDW + VPMADDWD pipeline with register broadcasts (zero stack stores).
// Caller must ensure HasAVX2() is true.
func Parse32DigitsAVX2(b []byte) (hi16, lo16 uint64, ok bool) {
	if len(b) < 32 {
		return 0, 0, false
	}
	d := archsimd.LoadUint8x32(b).Sub(archsimd.BroadcastUint8x32('0'))
	if !d.SubSaturated(archsimd.BroadcastUint8x32(9)).IsZero() {
		archsimd.ClearAVXUpperBits()
		return 0, 0, false
	}
	w1 := d.DotProductPairsSaturated(archsimd.BroadcastUint16x16(0x010A).ReshapeToUint8s().BitsToInt8())
	w2 := w1.DotProductPairs(archsimd.BroadcastUint32x8(0x00010064).ReshapeToUint16s().BitsToInt16())
	w3 := w2.SaturateToInt16ConcatGrouped(w2)
	w4 := w3.DotProductPairs(archsimd.BroadcastUint32x8(0x00012710).ReshapeToUint16s().BitsToInt16())
	pHi := w4.GetLo().ToBits().ReshapeToUint64s().GetElem(0)
	pLo := w4.GetHi().ToBits().ReshapeToUint64s().GetElem(0)
	archsimd.ClearAVXUpperBits()
	return uint64(uint32(pHi))*100_000_000 + (pHi >> 32),
		uint64(uint32(pLo))*100_000_000 + (pLo >> 32),
		true
}

// Format16DigitsAVX2 writes 16 zero-padded ASCII digits for v (< 1e16) into
// dst[:16] using vectorized reciprocal division (VPMULUDQ + VPMULHUW + VPMULLW
// + VPUNPCKLWD + VPSLLW + VPADDB + single 16-byte VMOVDQU store).
// Caller must ensure HasAVX2() is true.
func Format16DigitsAVX2(dst []byte, v uint64) {
	if len(dst) < 16 {
		return
	}
	hi := v / 100_000_000
	lo := v - hi*100_000_000

	// Split [hi, lo] (each < 1e8) by 10000 using VPMULUDQ:
	// floor(x / 10000) == (x * 1759218605) >> 44 for all 0 <= x < 1e8.
	var z archsimd.Uint64x2
	v64 := z.SetElem(0, hi).SetElem(1, lo)
	qHi := v64.ReshapeToUint32s().MulWidenEven(archsimd.BroadcastUint32x4(1759218605)).ShiftAllRight(44)
	qLo := v64.Sub(qHi.ReshapeToUint32s().MulWidenEven(archsimd.BroadcastUint32x4(10000)))
	// Pack [q0, q1, 0, 0, q2, q3, 0, 0] -> [q0, q1, q2, q3, q0, q1, q2, q3].
	v4 := qHi.Or(qLo.ShiftAllLeft(16)).ReshapeToUint32s().PermuteScalars(0, 2, 0, 2).ReshapeToUint16s()

	// Divide each 4-digit lane (0..9999) by 100: (x * 20972) >> 21 is exact.
	hi2 := v4.MulHigh(archsimd.BroadcastUint16x8(20972)).ShiftAllRight(5)
	lo2 := v4.Sub(hi2.Mul(archsimd.BroadcastUint16x8(100)))
	p := hi2.InterleaveLo(lo2)

	// Divide each 2-digit lane (0..99) by 10: (x * 6554) >> 16 is exact.
	tens := p.MulHigh(archsimd.BroadcastUint16x8(6554))
	ones := p.Sub(tens.Mul(archsimd.BroadcastUint16x8(10)))

	ascii := tens.Or(ones.ShiftAllLeft(8)).ReshapeToUint8s().Add(archsimd.BroadcastUint8x16('0'))
	ascii.Store(dst)
}
