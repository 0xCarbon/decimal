// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd && arm64

package simd

import (
	"math/bits"
	"simd/archsimd"
)

// DigitSpan returns the length of the leading run of ASCII digits ('0'..'9')
// in b using baseline 128-bit arm64 NEON vectors with zero stack spills.
func DigitSpan(b []byte) int {
	if len(b) < 16 {
		return DigitSpanSWAR(b)
	}
	zero := archsimd.BroadcastUint8x16('0')
	nine := archsimd.BroadcastUint8x16(9)
	i := 0
	for len(b)-i >= 64 {
		c := b[i : i+64 : i+64]
		v0 := archsimd.LoadUint8x16(c).Sub(zero)
		v1 := archsimd.LoadUint8x16(c[16:]).Sub(zero)
		v2 := archsimd.LoadUint8x16(c[32:]).Sub(zero)
		v3 := archsimd.LoadUint8x16(c[48:]).Sub(zero)
		if v0.Max(v1).Max(v2.Max(v3)).ReduceMax() > 9 {
			break
		}
		i += 64
	}
	for len(b)-i >= 16 {
		v := archsimd.LoadUint8x16(b[i:]).Sub(zero)
		if v.ReduceMax() > 9 {
			lanes := v.Greater(nine).ToInt8x16().ToBits().ReshapeToUint64s()
			if lo := lanes.GetElem(0); lo != 0 {
				return i + bits.TrailingZeros64(lo)>>3
			}
			return i + 8 + bits.TrailingZeros64(lanes.GetElem(1))>>3
		}
		i += 16
	}
	return i + DigitSpanSWAR(b[i:])
}

// ZeroSpan returns the length of the leading run of ASCII '0' bytes in b using
// baseline 128-bit arm64 NEON vectors with zero stack spills.
func ZeroSpan(b []byte) int {
	if len(b) < 16 {
		return ZeroSpanSWAR(b)
	}
	zero := archsimd.BroadcastUint8x16('0')
	i := 0
	for len(b)-i >= 64 {
		c := b[i : i+64 : i+64]
		d0 := archsimd.LoadUint8x16(c).Xor(zero)
		d1 := archsimd.LoadUint8x16(c[16:]).Xor(zero)
		d2 := archsimd.LoadUint8x16(c[32:]).Xor(zero)
		d3 := archsimd.LoadUint8x16(c[48:]).Xor(zero)
		if d0.Or(d1).Or(d2.Or(d3)).ReduceMax() != 0 {
			break
		}
		i += 64
	}
	for len(b)-i >= 16 {
		d := archsimd.LoadUint8x16(b[i:]).Xor(zero)
		if d.ReduceMax() != 0 {
			lanes := d.ReshapeToUint64s()
			if lo := lanes.GetElem(0); lo != 0 {
				return i + bits.TrailingZeros64(lo)>>3
			}
			return i + 8 + bits.TrailingZeros64(lanes.GetElem(1))>>3
		}
		i += 16
	}
	return i + ZeroSpanSWAR(b[i:])
}
