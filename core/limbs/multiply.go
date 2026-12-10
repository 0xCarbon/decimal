// SPDX-License-Identifier: Apache-2.0

package limbs

import "math/bits"

const karatsubaThreshold = 18

// Mul writes the base-10^18 product of a and b into out, which must be zeroed
// and hold at least len(a)+len(b)-1 limbs (len(a)+len(b) guarantees no carry
// overflow). It returns false if the product exceeds len(out).
func Mul(out, a, b []uint64) bool {
	na, nb := len(a), len(b)
	if na == 0 || nb == 0 {
		return true
	}
	if min(na, nb) < karatsubaThreshold {
		return combaLimbs18(out, a, b)
	}
	if len(out) >= na+nb {
		if na <= 64 && nb <= 64 {
			if na == nb {
				karatsuba64Square(out[:na+nb], a, b)
				return true
			}
			karatsuba64Rect(out[:na+nb], a, b)
			return true
		}
		if na <= 512 && nb <= 512 {
			if na == nb {
				karatsubaWideSquare(out[:na+nb], a, b)
				return true
			}
			karatsubaWideRect(out[:na+nb], a, b)
			return true
		}
	}
	return Comba(out, a, b)
}

// MulScalar is single-buffer base-10^18 schoolbook multiplication into zeroed out.
func MulScalar(out, a, b []uint64) bool {
	nb := len(b)
	if len(a) == 0 || nb == 0 {
		return true
	}
	for i, ai := range a {
		if ai == 0 {
			continue
		}
		var carry uint64
		row := out[i : i+nb]
		for j, bj := range b {
			hi, lo := bits.Mul64(ai, bj)
			var c1, c2 uint64
			lo, c1 = bits.Add64(lo, row[j], 0)
			lo, c2 = bits.Add64(lo, carry, 0)
			hi += c1 + c2
			carry, row[j] = DivBase128(hi, lo)
		}
		for index := i + nb; carry != 0 && index < len(out); index++ {
			sum := out[index] + carry
			if sum >= Base {
				out[index] = sum - Base
				carry = 1
			} else {
				out[index] = sum
				carry = 0
			}
		}
		if carry != 0 {
			return false
		}
	}
	return true
}

// Comba writes the normalized base-10^18 product of a and b into out.
// It returns false if a nonzero limb falls past len(out).
func Comba(out, a, b []uint64) bool {
	na, nb := len(a), len(b)
	if na == 0 || nb == 0 {
		return true
	}
	if min(na, nb) <= 18 {
		return combaLimbs18(out, a, b)
	}
	var t0, t1, t2 uint64
	k := 0
	for ; k < na+nb-1; k++ {
		i, end := max(0, k-nb+1), min(k, na-1)
		_ = a[end]
		_ = b[k-i]
		for ; i <= end; i++ {
			hi, lo := bits.Mul64(a[i], b[k-i])
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1, c = bits.Add64(t1, hi, c)
			t2 += c
		}
		var r uint64
		t2, t1, t0, r = DivBase192(t2, t1, t0)
		if k < len(out) {
			out[k] = r
		} else if r != 0 {
			return false
		}
	}
	for ; t0|t1|t2 != 0; k++ {
		var r uint64
		t2, t1, t0, r = DivBase192(t2, t1, t0)
		if k < len(out) {
			out[k] = r
		} else if r != 0 {
			return false
		}
	}
	if k < len(out) {
		clear(out[k:])
	}
	return true
}

// combaLimbs18 writes the Comba product of a and b into out when
// min(len(a), len(b)) <= 18. Each column sum stays below 18*10^36 + 2^64 < 10^18*2^64,
// so a 128-bit accumulator and one DivBase128 suffice per column.
func combaLimbs18(out, a, b []uint64) bool {
	na, nb := len(a), len(b)
	var carry uint64
	for k := range na + nb - 1 {
		i, end := max(0, k-nb+1), min(k, na-1)
		_ = a[end]
		_ = b[k-i]
		t0, t1 := carry, uint64(0)
		for ; i <= end; i++ {
			hi, lo := bits.Mul64(a[i], b[k-i])
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1 += hi + c
		}
		var r uint64
		carry, r = DivBase128(t1, t0)
		if k < len(out) {
			out[k] = r
		} else if r != 0 {
			return false
		}
	}
	if carry != 0 {
		if na+nb-1 < len(out) {
			out[na+nb-1] = carry
		} else {
			return false
		}
	} else if na+nb-1 < len(out) {
		out[na+nb-1] = 0
	}
	if na+nb < len(out) {
		clear(out[na+nb:])
	}
	return true
}

func combaFull18(dst, a, b []uint64) {
	na, nb := len(a), len(b)
	var carry uint64
	for k := range na + nb - 1 {
		i, end := max(0, k-nb+1), min(k, na-1)
		_ = a[end]
		_ = b[k-i]
		t0, t1 := carry, uint64(0)
		for ; i <= end; i++ {
			hi, lo := bits.Mul64(a[i], b[k-i])
			var c uint64
			t0, c = bits.Add64(t0, lo, 0)
			t1 += hi + c
		}
		carry, dst[k] = DivBase128(t1, t0)
	}
	dst[na+nb-1] = carry
}

// Karatsuba computes dst[:2*n] = a * b in base 10^18 for len(a)==len(b)==n
// using caller-provided scratch work (len(work) >= 4*n + 4*bits.Len(uint(n))).
func Karatsuba(dst, a, b, work []uint64) {
	n := len(a)
	if n < karatsubaThreshold {
		combaFull18(dst[:2*n], a, b)
		return
	}
	m := n / 2
	hiLen := n - m
	a0, a1 := a[:m], a[m:]
	b0, b1 := b[:m], b[m:]
	z0 := dst[:2*m]
	z2 := dst[2*m : 2*n]
	Karatsuba(z0, a0, b0, work)
	Karatsuba(z2, a1, b1, work)

	sa := work[:hiLen]
	sb := work[hiLen : 2*hiLen]
	p := work[2*hiLen : 4*hiLen+1]
	subWork := work[4*hiLen+1:]

	var ca uint64
	for i := range m {
		s := a0[i] + a1[i] + ca
		if s >= Base {
			s -= Base
			ca = 1
		} else {
			ca = 0
		}
		sa[i] = s
	}
	if hiLen > m {
		s := a1[m] + ca
		if s >= Base {
			s -= Base
			ca = 1
		} else {
			ca = 0
		}
		sa[m] = s
	}

	var cb uint64
	for i := range m {
		s := b0[i] + b1[i] + cb
		if s >= Base {
			s -= Base
			cb = 1
		} else {
			cb = 0
		}
		sb[i] = s
	}
	if hiLen > m {
		s := b1[m] + cb
		if s >= Base {
			s -= Base
			cb = 1
		} else {
			cb = 0
		}
		sb[m] = s
	}

	Karatsuba(p[:2*hiLen], sa, sb, subWork)
	p[2*hiLen] = 0
	if ca != 0 {
		var c uint64
		for i := range hiLen {
			s := p[hiLen+i] + sb[i] + c
			if s >= Base {
				s -= Base
				c = 1
			} else {
				c = 0
			}
			p[hiLen+i] = s
		}
		p[2*hiLen] += c
	}
	if cb != 0 {
		var c uint64
		for i := range hiLen {
			s := p[hiLen+i] + sa[i] + c
			if s >= Base {
				s -= Base
				c = 1
			} else {
				c = 0
			}
			p[hiLen+i] = s
		}
		p[2*hiLen] += c
	}
	if ca != 0 && cb != 0 {
		p[2*hiLen]++
	}
	var borrow uint64
	for i := range 2 * m {
		if p[i] < z0[i]+borrow {
			p[i] = p[i] + Base - z0[i] - borrow
			borrow = 1
		} else {
			p[i] = p[i] - z0[i] - borrow
			borrow = 0
		}
	}
	for i := 2 * m; borrow != 0; i++ {
		if p[i] == 0 {
			p[i] = Base - 1
		} else {
			p[i]--
			borrow = 0
		}
	}
	borrow = 0
	for i := range 2 * hiLen {
		if p[i] < z2[i]+borrow {
			p[i] = p[i] + Base - z2[i] - borrow
			borrow = 1
		} else {
			p[i] = p[i] - z2[i] - borrow
			borrow = 0
		}
	}
	p[2*hiLen] -= borrow
	var c uint64
	for i := range 2*hiLen + 1 {
		s := dst[m+i] + p[i] + c
		if s >= Base {
			s -= Base
			c = 1
		} else {
			c = 0
		}
		dst[m+i] = s
	}
	for i := m + 2*hiLen + 1; c != 0; i++ {
		s := dst[i] + c
		if s >= Base {
			dst[i] = s - Base
		} else {
			dst[i] = s
			c = 0
		}
	}
}

func multiplyRect(res, a, b, tmp, work []uint64) {
	if len(a) > len(b) {
		a, b = b, a
	}
	na, nb := len(a), len(b)
	if na == nb {
		Karatsuba(res[:2*na], a, b, work)
		return
	}
	clear(res[:na+nb])
	off := 0
	for ; off+na <= nb; off += na {
		Karatsuba(tmp[:2*na], a, b[off:off+na], work)
		var c uint64
		for i := range 2 * na {
			s := res[off+i] + tmp[i] + c
			if s >= Base {
				s -= Base
				c = 1
			} else {
				c = 0
			}
			res[off+i] = s
		}
		for i := off + 2*na; c != 0; i++ {
			s := res[i] + c
			if s >= Base {
				res[i] = s - Base
			} else {
				res[i] = s
				c = 0
			}
		}
	}
	if rem := nb - off; rem > 0 {
		Comba(tmp[:na+rem], a, b[off:])
		var c uint64
		for i := range na + rem {
			s := res[off+i] + tmp[i] + c
			if s >= Base {
				s -= Base
				c = 1
			} else {
				c = 0
			}
			res[off+i] = s
		}
	}
}

//go:noinline
func karatsuba64Square(out, a, b []uint64) {
	var work [280]uint64
	Karatsuba(out, a, b, work[:])
}

//go:noinline
func karatsuba64Rect(out, a, b []uint64) {
	var tmp [128]uint64
	var work [280]uint64
	multiplyRect(out, a, b, tmp[:], work[:])
}

//go:noinline
func karatsubaWideSquare(out, a, b []uint64) {
	var work [2100]uint64
	Karatsuba(out, a, b, work[:])
}

//go:noinline
func karatsubaWideRect(out, a, b []uint64) {
	var tmp [1024]uint64
	var work [2100]uint64
	multiplyRect(out, a, b, tmp[:], work[:])
}
