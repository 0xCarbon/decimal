// SPDX-License-Identifier: Apache-2.0

package limbs

import "math/bits"

const mulTopThreshold = 22

// MulTopScratch returns the minimum scratch length in uint64 limbs required by
// MulTop(dst[:k], a[:na], b[:nb], scratch) for zero heap allocations.
func MulTopScratch(na, nb, k int) int {
	if na <= 0 || nb <= 0 || k <= 0 {
		return 0
	}
	if k >= na+nb {
		return MulScratch(na, nb)
	}
	m := k + 1
	if na < m && nb < m {
		return na + nb + MulScratch(na, nb)
	}
	if na >= m && nb >= m {
		return m + mulHighSquareScratch(m)
	}
	// One operand is shorter than m, the other >= m.
	short := min(na, nb)
	sMul := MulScratch(short, m-short)
	sHigh := short + mulHighSquareScratch(short)
	return m + max(sMul, sHigh)
}

func mulHighSquareScratch(m int) int {
	if m <= mulTopThreshold {
		return 0
	}
	h := (7*m + 5) / 10
	l := m - h
	sFull := 2*h + mulSquareScratch(h)
	sRec := l + mulHighSquareScratch(l)
	return max(sFull, sRec)
}

// MulHigh is an alias for MulTop.
func MulHigh(dst, a, b, scratch []uint64) (maxErr uint64) {
	return MulTop(dst, a, b, scratch)
}

// MulTop computes an approximation to the top k = len(dst) base-10^18 limbs of
// a * b, i.e., floor((a * b) / Base^(len(a)+len(b)-k)), writing the k
// little-endian limbs into dst[:k] using Mulders' short-product algorithm.
//
// If k >= len(a)+len(b), the exact full product is written into
// dst[:len(a)+len(b)] (higher limbs zeroed) and maxErr == 0 is returned.
//
// Otherwise, let exact = floor((a * b) / Base^(len(a)+len(b)-k)). MulTop
// guarantees 0 <= exact - dst <= maxErr <= 2 (returning maxErr == 0 when exact,
// or maxErr == 1 for the Mulders short-product approximation).
func MulTop(dst, a, b, scratch []uint64) (maxErr uint64) {
	k := len(dst)
	if k == 0 {
		return 0
	}
	na, nb := len(a), len(b)
	if na == 0 || nb == 0 {
		clear(dst)
		return 0
	}
	if k >= na+nb {
		MulWithScratch(dst[:na+nb], a, b, scratch)
		if k > na+nb {
			clear(dst[na+nb:])
		}
		return 0
	}

	m := k + 1
	// When both operands are shorter than m, we need >= 50% of the product;
	// full subquadratic multiply gives an exact result (0 ULP error).
	if na < m && nb < m {
		need := na + nb + MulScratch(na, nb)
		var buf []uint64
		if len(scratch) >= need {
			buf = scratch[:need]
		} else if need <= mulStackScratch {
			var stack [mulStackScratch]uint64
			buf = stack[:need]
		} else {
			buf = make([]uint64, need)
		}
		full := buf[:na+nb]
		MulWithScratch(full, a, b, buf[na+nb:])
		copy(dst, full[na+nb-k:na+nb])
		return 0
	}

	need := MulTopScratch(na, nb, k)
	var work []uint64
	if len(scratch) >= need {
		work = scratch[:need]
	} else if need <= mulStackScratch {
		var stack [mulStackScratch]uint64
		work = stack[:need]
	} else {
		work = make([]uint64, need)
	}

	res := work[:m]
	sub := work[m:]

	if na >= m && nb >= m {
		mulHighSquare(res, a[na-m:], b[nb-m:], sub)
		copy(dst, res[1:m])
		return 1
	}

	// Ensure a is the shorter operand (len(a) < m <= len(b)).
	if na > nb {
		a, b = b, a
		na, nb = nb, na
	}
	bHi := b[nb-m:]
	bBot := bHi[:na]
	bTop := bHi[na:] // length m - na

	// Exact top part: a * bTop has length m.
	MulWithScratch(res, a, bTop, sub)
	// Short-product bottom contribution: floor(a * bBot / Base^na) has length na.
	t := sub[:na]
	mulHighSquare(t, a, bBot, sub[na:])
	addInPlaceShort(res, t)

	copy(dst, res[1:m])
	return 1
}

// mulHighSquare writes an approximation to floor((a * b) / Base^m) into dst[:m]
// for len(a) == len(b) == m >= 1, with error in [0, 4*m) ULPs.
func mulHighSquare(dst, a, b, work []uint64) {
	m := len(a)
	if m <= mulTopThreshold {
		mulHighComba(dst[:m], a, b)
		return
	}
	h := (7*m + 5) / 10
	l := m - h
	a0, a1 := a[:l], a[l:]
	b0, b1 := b[:l], b[l:]

	// 1. Full high product P = a1 * b1 (2*h limbs), take top m limbs P[h-l : 2*h].
	p := work[:2*h]
	mulSquare(p, a1, b1, work[2*h:])
	copy(dst[:m], p[h-l:2*h])

	// 2. Recursive short products on cross terms (l limbs each), reusing work[:l].
	t := work[:l]
	sub := work[l:]
	mulHighSquare(t, a1[h-l:], b0, sub)
	addInPlaceShort(dst[:m], t)

	mulHighSquare(t, a0, b1[h-l:], sub)
	addInPlaceShort(dst[:m], t)
}

// mulHighComba computes floor((a * b) / Base^m) into dst[:m] for
// len(a) == len(b) == m <= mulTopThreshold by summing upper-triangle columns
// starting at max(0, m-2), guaranteeing error <= 1 ULP.
func mulHighComba(dst, a, b []uint64) {
	m := len(a)
	dst = dst[:m]
	if m == 1 {
		hi, lo := bits.Mul64(a[0], b[0])
		q, _ := divBase128Fast(hi, lo)
		dst[0] = q
		return
	}
	startCol := m - 2
	if m <= 18 {
		var carry uint64
		for k := startCol; k < 2*m-1; k++ {
			start := max(0, k-m+1)
			end := min(k, m-1)
			cnt := end - start + 1
			as := a[start : start+cnt]
			bs := b[k-end : k-end+cnt]
			bs = bs[:len(as)]
			t0, t1 := carry, uint64(0)
			for j, av := range as {
				hi, lo := bits.Mul64(av, bs[len(bs)-1-j])
				var c uint64
				t0, c = bits.Add64(t0, lo, 0)
				t1, _ = bits.Add64(t1, hi, c)
			}
			var r uint64
			carry, r = DivBase128(t1, t0)
			if k >= m {
				dst[k-m] = r
			}
		}
		dst[m-1] = carry
		return
	}
	var t0, t1, t2 uint64
	for k := startCol; k < 2*m-1; k++ {
		start := max(0, k-m+1)
		end := min(k, m-1)
		cnt := end - start + 1
		as := a[start : start+cnt]
		bs := b[k-end : k-end+cnt]
		bs = bs[:len(as)]
		for j, av := range as {
			hi, lo := bits.Mul64(av, bs[len(bs)-1-j])
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1, c = bits.Add64(t1, hi, c)
			t2, _ = bits.Add64(t2, 0, c)
		}
		var r uint64
		t2, t1, t0, r = DivBase192(t2, t1, t0)
		if k >= m {
			dst[k-m] = r
		}
	}
	dst[m-1] = t0
}
