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

// JSONQuoteSpan returns the index of the first byte in b that is '"', '\\',
// or < 0x20, or len(b) if none, using baseline 128-bit arm64 NEON vectors.
func JSONQuoteSpan(b []byte) int {
	if len(b) < 16 {
		return JSONQuoteSpanSWAR(b)
	}
	quote := archsimd.BroadcastUint8x16('"')
	slash := archsimd.BroadcastUint8x16('\\')
	space := archsimd.BroadcastUint8x16(0x20)
	i := 0
	for len(b)-i >= 64 {
		c := b[i : i+64 : i+64]
		v0 := archsimd.LoadUint8x16(c)
		v1 := archsimd.LoadUint8x16(c[16:])
		v2 := archsimd.LoadUint8x16(c[32:])
		v3 := archsimd.LoadUint8x16(c[48:])
		m0 := v0.Equal(quote).Or(v0.Equal(slash)).Or(v0.Less(space)).ToInt8x16().ToBits()
		m1 := v1.Equal(quote).Or(v1.Equal(slash)).Or(v1.Less(space)).ToInt8x16().ToBits()
		m2 := v2.Equal(quote).Or(v2.Equal(slash)).Or(v2.Less(space)).ToInt8x16().ToBits()
		m3 := v3.Equal(quote).Or(v3.Equal(slash)).Or(v3.Less(space)).ToInt8x16().ToBits()
		if m0.Or(m1).Or(m2.Or(m3)).ReduceMax() != 0 {
			break
		}
		i += 64
	}
	for len(b)-i >= 16 {
		v := archsimd.LoadUint8x16(b[i:])
		m := v.Equal(quote).Or(v.Equal(slash)).Or(v.Less(space)).ToInt8x16().ToBits()
		if m.ReduceMax() != 0 {
			lanes := m.ReshapeToUint64s()
			if lo := lanes.GetElem(0); lo != 0 {
				return i + bits.TrailingZeros64(lo)>>3
			}
			return i + 8 + bits.TrailingZeros64(lanes.GetElem(1))>>3
		}
		i += 16
	}
	return i + JSONQuoteSpanSWAR(b[i:])
}

// TrailingZeroSpan returns the count of trailing ASCII '0' bytes at the end of
// b using baseline 128-bit arm64 NEON vectors.
func TrailingZeroSpan(b []byte) int {
	if len(b) < 16 {
		return TrailingZeroSpanSWAR(b)
	}
	zero := archsimd.BroadcastUint8x16('0')
	n := len(b)
	end := n
	for end >= 64 {
		c := b[end-64 : end : end]
		d0 := archsimd.LoadUint8x16(c).Xor(zero)
		d1 := archsimd.LoadUint8x16(c[16:]).Xor(zero)
		d2 := archsimd.LoadUint8x16(c[32:]).Xor(zero)
		d3 := archsimd.LoadUint8x16(c[48:]).Xor(zero)
		if d0.Or(d1).Or(d2.Or(d3)).ReduceMax() != 0 {
			break
		}
		end -= 64
	}
	for end >= 16 {
		d := archsimd.LoadUint8x16(b[end-16:]).Xor(zero)
		if d.ReduceMax() != 0 {
			lanes := d.ReshapeToUint64s()
			if hi := lanes.GetElem(1); hi != 0 {
				return (n - end) + bits.LeadingZeros64(hi)>>3
			}
			return (n - end) + 8 + bits.LeadingZeros64(lanes.GetElem(0))>>3
		}
		end -= 16
	}
	return (n - end) + TrailingZeroSpanSWAR(b[:end])
}

// Parse16Digits validates and parses 16 ASCII digits from b[:16] using arm64
// NEON multiply-add and widening instructions.
func Parse16Digits(b []byte) (uint64, bool) {
	if len(b) < 16 {
		return 0, false
	}
	d := archsimd.LoadUint8x16(b).Sub(archsimd.BroadcastUint8x16('0'))
	if d.ReduceMax() > 9 {
		return 0, false
	}
	even := d.ConcatEven(d)
	odd := d.ConcatOdd(d)
	pairs := even.MulAdd(archsimd.BroadcastUint8x16(10), odd)

	pEven := pairs.ConcatEven(pairs)
	pOdd := pairs.ConcatOdd(pairs)
	quads := pEven.MulWidenLo(archsimd.BroadcastUint8x16(100)).Add(pOdd.ExtendLo8ToUint16())

	qEven := quads.ConcatEven(quads)
	qOdd := quads.ConcatOdd(quads)
	octs := qEven.MulWidenLo(archsimd.BroadcastUint16x8(10000)).Add(qOdd.ExtendLo4ToUint32())

	pair := octs.ReshapeToUint64s().GetElem(0)
	return uint64(uint32(pair))*100_000_000 + (pair >> 32), true
}

// Parse32Digits validates and parses 32 ASCII digits from b[:32] into two
// 16-digit values using a single 128-bit arm64 NEON pipeline.
func Parse32Digits(b []byte) (hi16, lo16 uint64, ok bool) {
	if len(b) < 32 {
		return 0, 0, false
	}
	zero := archsimd.BroadcastUint8x16('0')
	d0 := archsimd.LoadUint8x16(b).Sub(zero)
	d1 := archsimd.LoadUint8x16(b[16:]).Sub(zero)
	if d0.Max(d1).ReduceMax() > 9 {
		return 0, 0, false
	}
	even := d0.ConcatEven(d1)
	odd := d0.ConcatOdd(d1)
	pairs := even.MulAdd(archsimd.BroadcastUint8x16(10), odd)

	pEven := pairs.ConcatEven(pairs)
	pOdd := pairs.ConcatOdd(pairs)
	quads := pEven.MulWidenLo(archsimd.BroadcastUint8x16(100)).Add(pOdd.ExtendLo8ToUint16())

	qEven := quads.ConcatEven(quads)
	qOdd := quads.ConcatOdd(quads)
	octs := qEven.MulWidenLo(archsimd.BroadcastUint16x8(10000)).Add(qOdd.ExtendLo4ToUint32())

	u64 := octs.ReshapeToUint64s()
	pHi := u64.GetElem(0)
	pLo := u64.GetElem(1)
	return uint64(uint32(pHi))*100_000_000 + (pHi >> 32),
		uint64(uint32(pLo))*100_000_000 + (pLo >> 32),
		true
}

// Format16Digits writes 16 zero-padded ASCII digits for v (< 1e16) into
// dst[:16] using arm64 NEON vectorized reciprocal multiplication.
func Format16Digits(dst []byte, v uint64) {
	if len(dst) < 16 {
		return
	}
	hi := v / 100_000_000
	lo := v - hi*100_000_000

	q0 := uint32(hi) / 10000
	q1 := uint32(hi) - q0*10000
	q2 := uint32(lo) / 10000
	q3 := uint32(lo) - q2*10000

	packed := uint64(q0) | uint64(q1)<<16 | uint64(q2)<<32 | uint64(q3)<<48
	var z archsimd.Uint64x2
	v4 := z.SetElem(0, packed).ReshapeToUint16s()

	// Divide each 4-digit lane (0..9999) by 100: (x * 20972) >> 21 is exact.
	hi2 := v4.MulWidenLo(archsimd.BroadcastUint16x8(20972)).ShiftAllRight(21).TruncToUint16()
	lo2 := v4.Sub(hi2.Mul(archsimd.BroadcastUint16x8(100)))
	p := hi2.InterleaveLo(lo2)

	// Divide each 2-digit lane (0..99) by 10: (x * 205) >> 11 is exact in 16 bits.
	tens := p.Mul(archsimd.BroadcastUint16x8(205)).ShiftAllRight(11)
	ones := p.Sub(tens.Mul(archsimd.BroadcastUint16x8(10)))

	ascii := tens.Or(ones.ShiftAllLeft(8)).ReshapeToUint8s().Add(archsimd.BroadcastUint8x16('0'))
	ascii.Store(dst)
}
