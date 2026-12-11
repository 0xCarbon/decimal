// SPDX-License-Identifier: Apache-2.0

package arith

import (
	"math"
	"math/bits"
)

const (
	// MaxPow10Word is the largest k such that 10^k fits in uint64.
	MaxPow10Word = 19
	// MaxPow10Uint128 is the largest k such that 10^k fits in Uint128.
	MaxPow10Uint128 = 38
	// MaxPow10Uint256 is the largest k such that 10^k fits in Uint256.
	MaxPow10Uint256 = 77
)

// pow10Words holds 10^0 through 10^19, padded to 32 entries so masked
// indexing eliminates bounds checks on hot paths.
var pow10Words = [32]uint64{
	1, 10, 100, 1_000, 10_000, 100_000, 1_000_000, 10_000_000, 100_000_000,
	1_000_000_000, 10_000_000_000, 100_000_000_000, 1_000_000_000_000,
	10_000_000_000_000, 100_000_000_000_000, 1_000_000_000_000_000,
	10_000_000_000_000_000, 100_000_000_000_000_000,
	1_000_000_000_000_000_000, 10_000_000_000_000_000_000,
}

// pow10Reciprocal holds exact unsigned reciprocal constants for dividing by
// 10^k (1 <= k <= 19) without hardware DIVQ:
//   - single word: q = mulhi(x>>k, mul) >> shift (exact for all uint64 x);
//   - multi-word: Möller–Granlund normalized 2-by-1 step for norm = 10^k<<lz
//     with inv = floor((2^128-1)/norm) - 2^64.
type pow10Reciprocal struct {
	mul   uint64
	norm  uint64
	inv   uint64
	shift uint8
	lz    uint8
}

// pow10Reciprocals is padded to 32 entries so masked indexing avoids bounds checks.
var pow10Reciprocals = [32]pow10Reciprocal{
	1:  {0xcccccccccccccccd, 0xa000000000000000, 0x9999999999999999, 2, 60},
	2:  {0xa3d70a3d70a3d70b, 0xc800000000000000, 0x47ae147ae147ae14, 4, 57},
	3:  {0x83126e978d4fdf3c, 0xfa00000000000000, 0x0624dd2f1a9fbe76, 6, 54},
	4:  {0xd1b71758e219652c, 0x9c40000000000000, 0xa36e2eb1c432ca57, 9, 50},
	5:  {0xa7c5ac471b478424, 0xc350000000000000, 0x4f8b588e368f0846, 11, 47},
	6:  {0x8637bd05af6c69b6, 0xf424000000000000, 0x0c6f7a0b5ed8d36b, 13, 44},
	7:  {0xd6bf94d5e57a42bd, 0x9896800000000000, 0xad7f29abcaf48578, 16, 40},
	8:  {0xabcc77118461cefd, 0xbebc200000000000, 0x5798ee2308c39df9, 18, 37},
	9:  {0x89705f4136b4a598, 0xee6b280000000000, 0x12e0be826d694b2e, 20, 34},
	10: {0xdbe6fecebdedd5bf, 0x9502f90000000000, 0xb7cdfd9d7bdbab7d, 23, 30},
	11: {0xafebff0bcb24aaff, 0xba43b74000000000, 0x5fd7fe17964955fd, 25, 27},
	12: {0x8cbccc096f5088cc, 0xe8d4a51000000000, 0x19799812dea11197, 27, 24},
	13: {0xe12e13424bb40e14, 0x9184e72a00000000, 0xc25c268497681c26, 30, 20},
	14: {0xb424dc35095cd810, 0xb5e620f480000000, 0x6849b86a12b9b01e, 32, 17},
	15: {0x901d7cf73ab0acda, 0xe35fa931a0000000, 0x203af9ee756159b2, 34, 14},
	16: {0xe69594bec44de15c, 0x8e1bc9bf04000000, 0xcd2b297d889bc2b6, 37, 10},
	17: {0xb877aa3236a4b44a, 0xb1a2bc2ec5000000, 0x70ef54646d496892, 39, 7},
	18: {0x9392ee8e921d5d08, 0xde0b6b3a76400000, 0x2725dd1d243aba0e, 41, 4},
	19: {0xec1e4a7db69561a6, 0x8ac7230489e80000, 0xd83c94fb6d2ac34a, 44, 0},
}

// Uint128 is an unsigned 128-bit integer, low word first so both words travel
// in registers across hot paths.
type Uint128 struct {
	Lo, Hi uint64
}

// pow10Uint128Table holds 10^0 through 10^38, padded to 64 entries.
var pow10Uint128Table = func() (table [64]Uint128) {
	table[0] = Uint128{Lo: 1}
	for k := 1; k <= MaxPow10Uint128; k++ {
		hi, lo := bits.Mul64(table[k-1].Lo, 10)
		table[k] = Uint128{Lo: lo, Hi: table[k-1].Hi*10 + hi}
	}
	return table
}()

// Uint128From64 converts v to a Uint128.
func Uint128From64(v uint64) Uint128 {
	return Uint128{Lo: v}
}

// Mul64x64 returns the exact 128-bit product a * b.
func Mul64x64(a, b uint64) Uint128 {
	hi, lo := bits.Mul64(a, b)
	return Uint128{Lo: lo, Hi: hi}
}

// IsZero reports whether u == 0.
func (u Uint128) IsZero() bool {
	return u.Lo|u.Hi == 0
}

// Cmp returns -1 if u < o, 0 if u == o, and +1 if u > o.
func (u Uint128) Cmp(o Uint128) int {
	if u.Hi != o.Hi {
		if u.Hi < o.Hi {
			return -1
		}
		return 1
	}
	if u.Lo < o.Lo {
		return -1
	}
	if u.Lo > o.Lo {
		return 1
	}
	return 0
}

// Add returns u + o and the carry out (0 or 1).
func (u Uint128) Add(o Uint128) (Uint128, uint64) {
	lo, c := bits.Add64(u.Lo, o.Lo, 0)
	hi, c := bits.Add64(u.Hi, o.Hi, c)
	return Uint128{Lo: lo, Hi: hi}, c
}

// Sub returns u - o and the borrow out (0 or 1).
func (u Uint128) Sub(o Uint128) (Uint128, uint64) {
	lo, b := bits.Sub64(u.Lo, o.Lo, 0)
	hi, b := bits.Sub64(u.Hi, o.Hi, b)
	return Uint128{Lo: lo, Hi: hi}, b
}

// Add64 returns u + v and the carry out (0 or 1).
func (u Uint128) Add64(v uint64) (Uint128, uint64) {
	lo, c := bits.Add64(u.Lo, v, 0)
	hi, c := bits.Add64(u.Hi, 0, c)
	return Uint128{Lo: lo, Hi: hi}, c
}

// Sub64 returns u - v and the borrow out (0 or 1).
func (u Uint128) Sub64(v uint64) (Uint128, uint64) {
	lo, b := bits.Sub64(u.Lo, v, 0)
	hi, b := bits.Sub64(u.Hi, 0, b)
	return Uint128{Lo: lo, Hi: hi}, b
}

// Mul64 returns the low 128 bits of u * m and the high 64-bit carry.
// The product fits in Uint128 exactly when carry == 0.
func (u Uint128) Mul64(m uint64) (Uint128, uint64) {
	c0, lo := bits.Mul64(u.Lo, m)
	c1, hi := bits.Mul64(u.Hi, m)
	hi, c2 := bits.Add64(hi, c0, 0)
	return Uint128{Lo: lo, Hi: hi}, c1 + c2
}

// Mul10 returns the low 128 bits of u * 10 and the high 64-bit carry (0..9).
func (u Uint128) Mul10() (Uint128, uint64) {
	c0, lo := bits.Mul64(u.Lo, 10)
	c1, hi := bits.Mul64(u.Hi, 10)
	hi, c2 := bits.Add64(hi, c0, 0)
	return Uint128{Lo: lo, Hi: hi}, c1 + c2
}

// Digits10 returns the decimal digit count of u (1 for 0, up to 39 for 2^128-1).
func (u Uint128) Digits10() int {
	if u.Hi == 0 {
		n := bits.Len64(u.Lo) * 1233 >> 12
		if u.Lo >= pow10Words[n&31] {
			n++
		}
		return max(n, 1)
	}
	n := (bits.Len64(u.Hi) + 64) * 1233 >> 12
	p := pow10Uint128Table[n&63]
	if u.Hi > p.Hi || u.Hi == p.Hi && u.Lo >= p.Lo {
		n++
	}
	return n
}

// ScalePow10 returns u * 10^k when k >= 0 and the product stays below 2^128.
func (u Uint128) ScalePow10(k int) (Uint128, bool) {
	if k < 0 {
		return Uint128{}, false
	}
	if u.Lo|u.Hi == 0 || k == 0 {
		return u, true
	}
	if k > MaxPow10Uint128 {
		return u, false
	}
	if u.Hi == 0 {
		if k <= MaxPow10Word {
			hi, lo := bits.Mul64(u.Lo, pow10Words[k&31])
			return Uint128{Lo: lo, Hi: hi}, true
		}
		p := pow10Uint128Table[k&63]
		carry, low := bits.Mul64(u.Lo, p.Lo)
		overflow, high := bits.Mul64(u.Lo, p.Hi)
		high, c := bits.Add64(high, carry, 0)
		if overflow|c != 0 {
			return u, false
		}
		return Uint128{Lo: low, Hi: high}, true
	}
	if k > MaxPow10Word {
		return u, false
	}
	prod, carry := u.Mul64(pow10Words[k&31])
	return prod, carry == 0
}

// Pow10Word returns 10^k for 0 <= k <= 19, or 0 if k is out of range.
func Pow10Word(k int) uint64 {
	if uint(k) <= MaxPow10Word {
		return pow10Words[k&31]
	}
	return 0
}

// Pow10Uint128 returns 10^k for 0 <= k <= 38, or zero if k is out of range.
func Pow10Uint128(k int) Uint128 {
	if uint(k) <= MaxPow10Uint128 {
		return pow10Uint128Table[k&63]
	}
	return Uint128{}
}

// Digits10Word returns the decimal digit count of w (1 for 0, up to 20 for MaxUint64).
func Digits10Word(w uint64) int {
	w |= 1
	n := bits.Len64(w) * 1233 >> 12
	if w >= pow10Words[n&31] {
		n++
	}
	return n
}

// DivPow10Word divides x by 10^k (0 <= k <= 19) without hardware DIVQ,
// returning the quotient q and remainder r. For k out of [0, 19] it returns (0, 0).
func DivPow10Word(x uint64, k int) (q, r uint64) {
	if k == 0 {
		return x, 0
	}
	if uint(k) > MaxPow10Word {
		return 0, 0
	}
	e := pow10Reciprocals[k&31]
	q, _ = bits.Mul64(x>>uint(k), e.mul)
	q >>= e.shift
	return q, x - q*pow10Words[k&31]
}

// DivMod2By1 executes Möller–Granlund Algorithm 4 for a normalized divisor
// d >= 2^63 with precomputed reciprocal inv = floor((2^128-1)/d) - 2^64 and
// high dividend word u1 < d. It returns exact (q, r) for (u1*2^64 + u0) / d.
func DivMod2By1(u1, u0, d, inv uint64) (q, r uint64) {
	q1, q0 := bits.Mul64(inv, u1)
	var c uint64
	q0, c = bits.Add64(q0, u0, 0)
	q1, _ = bits.Add64(q1, u1, c)
	q1++
	r = u0 - q1*d
	if r > q0 {
		q1--
		r += d
	}
	if r >= d {
		q1++
		r -= d
	}
	return q1, r
}

// DivPow10Uint128 divides x by 10^k (0 <= k <= 19) using Möller–Granlund
// reciprocal multiplication without hardware DIVQ, returning quotient q and
// remainder r. For k out of [0, 19] it returns (Uint128{}, 0).
func DivPow10Uint128(x Uint128, k int) (q Uint128, r uint64) {
	if k == 0 {
		return x, 0
	}
	if uint(k) > MaxPow10Word {
		return Uint128{}, 0
	}
	e := pow10Reciprocals[k&31]
	d := pow10Words[k&31]
	if x.Hi == 0 {
		q.Lo, _ = bits.Mul64(x.Lo>>uint(k), e.mul)
		q.Lo >>= e.shift
		return q, x.Lo - q.Lo*d
	}
	q.Hi, _ = bits.Mul64(x.Hi>>uint(k), e.mul)
	q.Hi >>= e.shift
	r1 := x.Hi - q.Hi*d
	lz := uint(e.lz)
	q.Lo, r = DivMod2By1(r1<<lz|x.Lo>>(64-lz), x.Lo<<lz, e.norm, e.inv)
	return q, r >> lz
}

// Exact odd-factor modular inverses mod 2^64 for 5^k. For an integer w
// divisible by 2^k, (w>>k)*inv5PowK <= floor((2^64-1)/10^k) holds iff 10^k
// divides w, and equals w/10^k.
const (
	inv5Pow1  = uint64(0xcccccccccccccccd)
	inv5Pow2  = uint64(0x8f5c28f5c28f5c29)
	inv5Pow4  = uint64(0xd288ce703afb7e91)
	inv5Pow8  = uint64(0xc767074b22e90e21)
	inv5Pow16 = uint64(0xe4a4d1417cd9a041)
	maxDiv10  = math.MaxUint64 / 10
)

// TrailingZeros10Word returns the number of trailing decimal zeros in w
// (in [0, 19]). Returns 0 for w == 0 or odd w.
func TrailingZeros10Word(w uint64) int {
	if w&1 != 0 {
		return 0
	}
	_, stripped := stripTrailingZeros10Word(w, MaxPow10Word)
	return stripped
}

// StripTrailingZeros10Word divides w by 10^m where m = min(tz10(w), maxStrip),
// returning the reduced word and m. For w == 0 or maxStrip <= 0 it returns (w, 0).
func StripTrailingZeros10Word(w uint64, maxStrip int) (uint64, int) {
	if w&1 != 0 {
		return w, 0
	}
	return stripTrailingZeros10Word(w, maxStrip)
}

func stripTrailingZeros10Word(w uint64, limit int) (uint64, int) {
	if w == 0 || limit <= 0 {
		return w, 0
	}
	stripped := 0
	tz := bits.TrailingZeros64(w)
	if tz >= 4 {
		if tz >= 16 && limit >= 16 {
			if q := (w >> 16) * inv5Pow16; q <= math.MaxUint64/10_000_000_000_000_000 {
				w, limit, tz, stripped = q, limit-16, tz-16, stripped+16
			}
		}
		if tz >= 8 && limit >= 8 {
			if q := (w >> 8) * inv5Pow8; q <= math.MaxUint64/100_000_000 {
				w, limit, tz, stripped = q, limit-8, tz-8, stripped+8
			}
		}
		if tz >= 4 && limit >= 4 {
			if q := (w >> 4) * inv5Pow4; q <= math.MaxUint64/10_000 {
				w, limit, tz, stripped = q, limit-4, tz-4, stripped+4
			}
		}
	}
	if tz >= 2 && limit >= 2 {
		if q := (w >> 2) * inv5Pow2; q <= math.MaxUint64/100 {
			w, limit, tz, stripped = q, limit-2, tz-2, stripped+2
		}
	}
	if tz >= 1 && limit >= 1 {
		if q := (w >> 1) * inv5Pow1; q <= maxDiv10 {
			w, stripped = q, stripped+1
		}
	}
	return w, stripped
}

// Uint256 is an unsigned 256-bit integer stored least-significant word first.
type Uint256 [4]uint64

// pow10Uint256Table holds 10^0 through 10^77, padded to 128 entries.
var pow10Uint256Table = func() (table [128]Uint256) {
	table[0][0] = 1
	for k := 1; k <= MaxPow10Uint256; k++ {
		table[k] = table[k-1]
		table[k].Mul64InPlace(10)
	}
	return table
}()

// Pow10Uint256 returns 10^k for 0 <= k <= 77, or zero if k is out of range.
func Pow10Uint256(k int) Uint256 {
	if uint(k) <= MaxPow10Uint256 {
		return pow10Uint256Table[k&127]
	}
	return Uint256{}
}

// IsZero reports whether z == 0.
func (z Uint256) IsZero() bool {
	return z[0]|z[1]|z[2]|z[3] == 0
}

// Cmp returns -1 if z < o, 0 if z == o, and +1 if z > o.
func (z Uint256) Cmp(o Uint256) int {
	for i := 3; i >= 0; i-- {
		if z[i] != o[i] {
			if z[i] < o[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// AtLeast reports whether z >= o.
func (z Uint256) AtLeast(o Uint256) bool {
	for i := 3; i >= 0; i-- {
		if z[i] != o[i] {
			return z[i] > o[i]
		}
	}
	return true
}

// Add returns z + o and the carry out (0 or 1).
func (z Uint256) Add(o Uint256) (sum Uint256, carry uint64) {
	sum[0], carry = bits.Add64(z[0], o[0], 0)
	sum[1], carry = bits.Add64(z[1], o[1], carry)
	sum[2], carry = bits.Add64(z[2], o[2], carry)
	sum[3], carry = bits.Add64(z[3], o[3], carry)
	return sum, carry
}

// Sub returns z - o and the borrow out (0 or 1).
func (z Uint256) Sub(o Uint256) (diff Uint256, borrow uint64) {
	diff[0], borrow = bits.Sub64(z[0], o[0], 0)
	diff[1], borrow = bits.Sub64(z[1], o[1], borrow)
	diff[2], borrow = bits.Sub64(z[2], o[2], borrow)
	diff[3], borrow = bits.Sub64(z[3], o[3], borrow)
	return diff, borrow
}

// Mul128 returns the exact 256-bit product a * b.
func Mul128(a, b Uint128) (z Uint256) {
	h00, l00 := bits.Mul64(a.Lo, b.Lo)
	h01, l01 := bits.Mul64(a.Lo, b.Hi)
	h10, l10 := bits.Mul64(a.Hi, b.Lo)
	h11, l11 := bits.Mul64(a.Hi, b.Hi)
	z[0] = l00
	t, c1 := bits.Add64(h00, l01, 0)
	z[1], t = bits.Add64(t, l10, 0)
	c1 += t
	t, c2 := bits.Add64(h01, h10, 0)
	t, c3 := bits.Add64(t, l11, 0)
	z[2], t = bits.Add64(t, c1, 0)
	z[3] = h11 + c2 + c3 + t
	return z
}

// Sqr128 returns the exact 256-bit square a * a using three 64x64 multiplies.
func Sqr128(a Uint128) (z Uint256) {
	h00, l00 := bits.Mul64(a.Lo, a.Lo)
	h01, l01 := bits.Mul64(a.Lo, a.Hi)
	h11, l11 := bits.Mul64(a.Hi, a.Hi)
	c2 := h01 >> 63
	h01 = h01<<1 | l01>>63
	l01 <<= 1
	z[0] = l00
	var c1, c3 uint64
	z[1], c1 = bits.Add64(h00, l01, 0)
	z[2], c3 = bits.Add64(l11, h01, c1)
	z[3] = h11 + c2 + c3
	return z
}

// Mul64InPlace multiplies z by m in place and returns the high carry out.
func (z *Uint256) Mul64InPlace(m uint64) uint64 {
	var carry uint64
	for i := range z {
		hi, lo := bits.Mul64(z[i], m)
		var c uint64
		z[i], c = bits.Add64(lo, carry, 0)
		carry = hi + c
	}
	return carry
}

// Mul128InPlace multiplies z by m in place and reports whether the product
// stays below 2^256 (z is unspecified when it overflows).
func (z *Uint256) Mul128InPlace(m Uint128) bool {
	var low, high Uint256
	var carryLow, carryHigh uint64
	for i := range z {
		hi, lo := bits.Mul64(z[i], m.Lo)
		var c uint64
		low[i], c = bits.Add64(lo, carryLow, 0)
		carryLow = hi + c
		hi, lo = bits.Mul64(z[i], m.Hi)
		high[i], c = bits.Add64(lo, carryHigh, 0)
		carryHigh = hi + c
	}
	var carry uint64
	low[1], carry = bits.Add64(low[1], high[0], 0)
	low[2], carry = bits.Add64(low[2], high[1], carry)
	low[3], carry = bits.Add64(low[3], high[2], carry)
	*z = low
	return carryLow|carryHigh|high[3]|carry == 0
}

// DivPow10 divides z in place by 10^k (1 <= k <= 19) using Möller–Granlund
// reciprocal division and returns the remainder. For k == 0 it leaves z
// unchanged and returns 0.
func (z *Uint256) DivPow10(k int) uint64 {
	if k == 0 || uint(k) > MaxPow10Word {
		return 0
	}
	if z[3]|z[2] == 0 {
		q, r := DivPow10Uint128(Uint128{Lo: z[0], Hi: z[1]}, k)
		z[0], z[1] = q.Lo, q.Hi
		return r
	}
	e := pow10Reciprocals[k&31]
	if e.lz == 0 {
		var r uint64
		if z[3] != 0 {
			if z[3] >= e.norm {
				r = z[3] - e.norm
				z[3] = 1
			} else {
				r = z[3]
				z[3] = 0
			}
		}
		z[2], r = DivMod2By1(r, z[2], e.norm, e.inv)
		z[1], r = DivMod2By1(r, z[1], e.norm, e.inv)
		z[0], r = DivMod2By1(r, z[0], e.norm, e.inv)
		return r
	}
	lz := uint(e.lz)
	var r uint64
	if z[3] != 0 {
		r = z[3] >> (64 - lz)
		z[3], r = DivMod2By1(r, z[3]<<lz|z[2]>>(64-lz), e.norm, e.inv)
	} else {
		r = z[2] >> (64 - lz)
	}
	z[2], r = DivMod2By1(r, z[2]<<lz|z[1]>>(64-lz), e.norm, e.inv)
	z[1], r = DivMod2By1(r, z[1]<<lz|z[0]>>(64-lz), e.norm, e.inv)
	z[0], r = DivMod2By1(r, z[0]<<lz, e.norm, e.inv)
	return r >> lz
}

// Div64 divides z in place by a nonzero d and returns the remainder.
func (z *Uint256) Div64(d uint64) (r uint64) {
	for i := 3; i >= 0; i-- {
		z[i], r = bits.Div64(r, z[i], d)
	}
	return r
}

// Digits10 returns the decimal digit count of z (1 for 0, up to 78 for 2^256-1).
func (z Uint256) Digits10() int {
	top := 3
	for top > 0 && z[top] == 0 {
		top--
	}
	if top == 0 {
		return Digits10Word(z[0])
	}
	n := (top*64 + bits.Len64(z[top])) * 1233 >> 12
	if z.AtLeast(pow10Uint256Table[n&127]) {
		n++
	}
	return n
}
