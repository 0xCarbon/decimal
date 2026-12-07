// SPDX-License-Identifier: Apache-2.0

//go:build goexperiment.simd

package decimal

import "simd"

// vectorSpanMin is one eight-vector chunk at the minimum 16-byte portable
// width. Shorter spans skip the dispatch entirely: SWAR is faster there.
const vectorSpanMin = 8 * 16

// vectorDigitSpanBytes scans byte input with the Go 1.27 portable SIMD
// kernel once it holds a full eight-vector chunk at the actual width;
// emulated targets use the SWAR kernel.
func vectorDigitSpanBytes(b []byte) int {
	if simd.Emulated() || len(b) < 8*simd.BroadcastUint8s(0).Len() {
		return swarDigitSpan(b)
	}
	return vectorDigitSpan(b)
}

// vectorDigitSpan subtracts '0' from every byte, so digits become 0..9 and
// every other byte wraps above 9. A balanced 3-deep unsigned-max tree over
// eight vectors is reduced once per chunk without spilling vector constants
// across a call; a failing chunk halves to four vectors and finishes full
// single vectors before SWAR locates the exact byte within the last vector.
func vectorDigitSpan(b []byte) int {
	zero := simd.BroadcastUint8s('0')
	nine := simd.BroadcastUint8s(9)
	n := zero.Len()
	stride := 8 * n
	var lanes [8]uint64 // 512 bits, the widest portable vector
	i := 0
	for len(b)-i >= stride {
		c := b[i : i+stride : i+stride]
		v0 := simd.LoadUint8s(c).Sub(zero)
		v1 := simd.LoadUint8s(c[n:]).Sub(zero)
		v2 := simd.LoadUint8s(c[2*n:]).Sub(zero)
		v3 := simd.LoadUint8s(c[3*n:]).Sub(zero)
		lo := v0.Max(v1).Max(v2.Max(v3))
		v4 := simd.LoadUint8s(c[4*n:]).Sub(zero)
		v5 := simd.LoadUint8s(c[5*n:]).Sub(zero)
		v6 := simd.LoadUint8s(c[6*n:]).Sub(zero)
		v7 := simd.LoadUint8s(c[7*n:]).Sub(zero)
		hi := v4.Max(v5).Max(v6.Max(v7))
		acc := lo.Max(hi)
		count := acc.SubSaturated(nine).ReshapeToUint64s().StorePart(lanes[:])
		var over uint64
		for j := range count {
			over |= lanes[j]
		}
		if over != 0 {
			countLo := lo.SubSaturated(nine).ReshapeToUint64s().StorePart(lanes[:])
			var overLo uint64
			for j := range countLo {
				overLo |= lanes[j]
			}
			if overLo == 0 {
				i += 4 * n
			}
			break
		}
		i += stride
	}
	for len(b)-i >= n {
		v := simd.LoadUint8s(b[i:]).Sub(zero)
		count := v.SubSaturated(nine).ReshapeToUint64s().StorePart(lanes[:])
		var over uint64
		for j := range count {
			over |= lanes[j]
		}
		if over != 0 {
			break
		}
		i += n
	}
	return i + swarDigitSpan(b[i:])
}
